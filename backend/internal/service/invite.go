package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/pkg/crypto"
)

// InviteStatsDTO summarizes a user's referral performance (all monetary values in integer cents).
type InviteStatsDTO struct {
	InvitedCount            int64 `json:"invited_count"`
	ValidCommissionCents    int64 `json:"valid_commission_cents"`
	PendingCommissionCents  int64 `json:"pending_commission_cents"`
	CommissionRate          int   `json:"commission_rate"`
	AvailableCommissionCents int64 `json:"available_commission_cents"`
}

// InviteOverviewDTO maps to GET {api}/me/referrals.
type InviteOverviewDTO struct {
	Codes []model.InviteCode `json:"codes"`
	Stats InviteStatsDTO     `json:"stats"`
}

// WalletBalancesDTO is returned after TransferToBalance.
type WalletBalancesDTO struct {
	Balance           int64 `json:"balance"`
	CommissionBalance int64 `json:"commission_balance"`
}

// InviteService manages invite codes, PV tracking, commission stats/ledger,
// commission-to-balance transfers, and cash withdrawal tickets.
type InviteService struct {
	db       *gorm.DB
	settings *SettingService
	tickets  *TicketService
}

func NewInviteService(db *gorm.DB, settings *SettingService, tickets *TicketService) *InviteService {
	return &InviteService{
		db:       db,
		settings: settings,
		tickets:  tickets,
	}
}

// GetOverview fetches a user's invite codes and referral statistics.
func (s *InviteService) GetOverview(ctx context.Context, userID int64) (*InviteOverviewDTO, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("User not found")
		}
		return nil, err
	}

	var codes []model.InviteCode
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND status = ?", userID, model.InviteCodeUnused).
		Order("id DESC").
		Find(&codes).Error; err != nil {
		return nil, err
	}

	var invitedCount int64
	_ = s.db.WithContext(ctx).Model(&model.User{}).Where("invite_user_id = ?", userID).Count(&invitedCount).Error

	var validSum int64
	_ = s.db.WithContext(ctx).Model(&model.CommissionLog{}).
		Select("COALESCE(SUM(get_amount), 0)").
		Where("invite_user_id = ?", userID).
		Scan(&validSum).Error

	var pendingSum int64
	_ = s.db.WithContext(ctx).Model(&model.Order{}).
		Select("COALESCE(SUM(commission_balance), 0)").
		Where("invite_user_id = ? AND status = ? AND commission_status IN ?",
			userID, model.OrderStatusCompleted, []int{model.CommissionStatusPending, model.CommissionStatusDistributing}).
		Scan(&pendingSum).Error

	rate := s.settings.GetInt(ctx, "invite_commission", 10)
	if user.CommissionRate != nil && *user.CommissionRate >= 0 {
		rate = *user.CommissionRate
	}

	return &InviteOverviewDTO{
		Codes: codes,
		Stats: InviteStatsDTO{
			InvitedCount:             invitedCount,
			ValidCommissionCents:     validSum,
			PendingCommissionCents:   pendingSum,
			CommissionRate:           rate,
			AvailableCommissionCents: user.CommissionBalance,
		},
	}, nil
}

// CreateCode generates a new 8-char invite code respecting invite_gen_limit.
func (s *InviteService) CreateCode(ctx context.Context, userID int64) (*model.InviteCode, error) {
	limit := s.settings.GetInt(ctx, "invite_gen_limit", 5)
	if limit <= 0 {
		limit = 5
	}

	var current int64
	if err := s.db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("user_id = ? AND status = ?", userID, model.InviteCodeUnused).
		Count(&current).Error; err != nil {
		return nil, err
	}
	if int(current) >= limit {
		return nil, ErrConflict("Maximum number of unused invite codes reached")
	}

	codeStr, err := crypto.GenerateRandomCode(8, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789")
	if err != nil {
		return nil, err
	}

	row := model.InviteCode{
		UserID: userID,
		Code:   codeStr,
		Status: model.InviteCodeUnused,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// RecordVisit increments PV for an invite code silently.
func (s *InviteService) RecordVisit(ctx context.Context, code string) error {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("code = ?", trimmed).
		UpdateColumn("pv", gorm.Expr("pv + 1")).Error
}

// GetLedger returns paginated commission payout history for userID.
func (s *InviteService) GetLedger(ctx context.Context, userID int64, page, perPage int) ([]model.CommissionLog, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	q := s.db.WithContext(ctx).Model(&model.CommissionLog{}).Where("invite_user_id = ?", userID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.CommissionLog
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// TransferToBalance atomically transfers amountCents from commission_balance to balance.
// Uses a conditional SQL update so concurrent requests cannot double-spend even on SQLite.
func (s *InviteService) TransferToBalance(ctx context.Context, userID int64, amountCents int64) (*WalletBalancesDTO, error) {
	if amountCents < 1 {
		return nil, ErrValidation("Transfer amount must be at least 1 cent", map[string]string{"amount_cents": "must be >= 1"})
	}

	var res WalletBalancesDTO
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		upd := tx.Model(&model.User{}).
			Where("id = ? AND commission_balance >= ?", userID, amountCents).
			Updates(map[string]any{
				"balance":            gorm.Expr("balance + ?", amountCents),
				"commission_balance": gorm.Expr("commission_balance - ?", amountCents),
				"updated_at":         time.Now().Unix(),
			})
		if upd.Error != nil {
			return upd.Error
		}
		if upd.RowsAffected == 0 {
			var cnt int64
			if err := tx.Model(&model.User{}).Where("id = ?", userID).Count(&cnt).Error; err != nil {
				return err
			}
			if cnt == 0 {
				return ErrNotFound("User not found")
			}
			return ErrInsufficientBalance("Insufficient commission balance")
		}
		var updated model.User
		if err := tx.Select("balance, commission_balance").First(&updated, userID).Error; err != nil {
			return err
		}
		res = WalletBalancesDTO{Balance: updated.Balance, CommissionBalance: updated.CommissionBalance}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// RequestWithdraw validates withdrawal rules (withdraw_close_enable, allowed methods, minimum limit)
// and creates a high-priority withdrawal support ticket.
func (s *InviteService) RequestWithdraw(ctx context.Context, userID int64, method, account string) (int64, error) {
	if s.settings.GetBool(ctx, "withdraw_close_enable", false) {
		return 0, ErrForbidden("Commission cash withdrawals are disabled")
	}
	method = strings.TrimSpace(method)
	account = strings.TrimSpace(account)
	if method == "" || account == "" {
		return 0, ErrValidation("Withdrawal method and account are required", map[string]string{
			"method":  "required",
			"account": "required",
		})
	}

	allowedMethods := s.WithdrawMethods(ctx)
	matched := false
	for _, m := range allowedMethods {
		if strings.EqualFold(strings.TrimSpace(m), method) {
			matched = true
			break
		}
	}
	if !matched {
		return 0, ErrInvalidInput("Selected withdrawal method is not supported")
	}

	var user model.User
	if err := s.db.WithContext(ctx).First(&user, userID).Error; err != nil {
		return 0, ErrNotFound("User not found")
	}

	minLimitMajor := s.settings.GetFloat64(ctx, "commission_withdraw_limit", 100)
	minLimitCents := int64(math.Round(minLimitMajor * 100))
	if user.CommissionBalance < minLimitCents {
		return 0, ErrInsufficientBalance(fmt.Sprintf("Minimum withdrawal threshold is %.2f", minLimitMajor))
	}

	if s.tickets == nil {
		return 0, ErrInvalidInput("ticket service not configured")
	}

	subject := fmt.Sprintf("[Withdrawal Request] %s", method)
	msg := fmt.Sprintf("Withdrawal Method: %s\nDestination Account: %s\nAvailable Commission: %.2f %s",
		method, account, float64(user.CommissionBalance)/100.0, s.settings.GetString(ctx, "currency", "CNY"))

	ticket, err := s.tickets.Create(ctx, userID, subject, model.TicketLevelHigh, msg)
	if err != nil {
		return 0, err
	}
	return ticket.ID, nil
}

// WithdrawMethods returns the configured withdrawal method names.
func (s *InviteService) WithdrawMethods(ctx context.Context) []string {
	var methods []string
	if s.settings.GetJSON(ctx, "commission_withdraw_method", &methods) && len(methods) > 0 {
		return methods
	}
	return []string{"Alipay", "USDT", "PayPal"}
}
