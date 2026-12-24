package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

// UserQueryConfig defines the strict 16-field allowlist for Admin User filtering, sorting, and search.
func UserQueryConfig() database.QueryConfig {
	return database.QueryConfig{
		AllowedFilters: map[string]string{
			"id":                 "id",
			"email":              "email",
			"plan_id":            "plan_id",
			"group_id":           "group_id",
			"transfer_enable":    "transfer_enable",
			"total_used":         "(u + d)",
			"online_count":       "online_count",
			"expired_at":         "expired_at",
			"uuid":               "uuid",
			"token":              "token",
			"banned":             "banned",
			"remarks":            "remarks",
			"invite_user_id":     "invite_user_id",
			"is_admin":           "is_admin",
			"is_staff":           "is_staff",
			"balance":            "balance",
			"commission_balance": "commission_balance",
		},
		AllowedSorts: map[string]string{
			"id":                 "id",
			"email":              "email",
			"plan_id":            "plan_id",
			"group_id":           "group_id",
			"transfer_enable":    "transfer_enable",
			"total_used":         "(u + d)",
			"online_count":       "online_count",
			"expired_at":         "expired_at",
			"banned":             "banned",
			"balance":            "balance",
			"commission_balance": "commission_balance",
			"t":                  "t",
			"created_at":         "created_at",
		},
		SearchColumns:  []string{"email", "uuid", "token", "remarks"},
		DefaultSort:    "id DESC",
		DefaultPerPage: database.DefaultPerPage,
		MaxPerPage:     database.AdminMaxPerPage,
	}
}

// UserSummaryDTO maps to GET {api}/me/summary.
type UserSummaryDTO struct {
	PendingOrders int64 `json:"pending_orders"`
	OpenCases     int64 `json:"open_cases"`
	InvitedUsers  int64 `json:"invited_users"`
}

// CredentialsDTO maps to POST {api}/me/credentials/rotate.
type CredentialsDTO struct {
	UUID         string `json:"uuid"`
	SubToken     string `json:"sub_token"`
	SubscribeURL string `json:"subscribe_url"`
}

// AdminUserUpdateInput carries partial pointer updates so omitted fields (including invite_user_id!)
// are NEVER accidentally cleared (fixing upstream UserController::update bug).
type AdminUserUpdateInput struct {
	Email             *string `json:"email,omitempty"`
	Password          *string `json:"password,omitempty"`
	Balance           *int64  `json:"balance,omitempty"`
	CommissionBalance *int64  `json:"commission_balance,omitempty"`
	Discount          *int    `json:"discount,omitempty"`
	CommissionType    *int    `json:"commission_type,omitempty"`
	CommissionRate    *int    `json:"commission_rate,omitempty"`
	TransferEnable    *int64  `json:"transfer_enable,omitempty"`
	U                 *int64  `json:"u,omitempty"`
	D                 *int64  `json:"d,omitempty"`
	Banned            *bool   `json:"banned,omitempty"`
	IsAdmin           *bool   `json:"is_admin,omitempty"`
	IsStaff           *bool   `json:"is_staff,omitempty"`
	GroupID           *int64  `json:"group_id,omitempty"`
	PlanID            *int64  `json:"plan_id,omitempty"`
	ClearPlan         bool    `json:"clear_plan,omitempty"`
	SpeedLimit        *int    `json:"speed_limit,omitempty"`
	DeviceLimit       *int    `json:"device_limit,omitempty"`
	ExpiredAt         *int64  `json:"expired_at,omitempty"`
	ClearExpiredAt    bool    `json:"clear_expired_at,omitempty"`
	RemindExpire      *bool   `json:"remind_expire,omitempty"`
	RemindTraffic     *bool   `json:"remind_traffic,omitempty"`
	Remarks           *string `json:"remarks,omitempty"`
	InviteUserID      *int64  `json:"invite_user_id,omitempty"`
	ClearInviteUser   bool    `json:"clear_invite_user,omitempty"`
	InviteUserEmail   *string `json:"invite_user_email,omitempty"`
	TelegramID        *int64  `json:"telegram_id,omitempty"`
	ClearTelegramID   bool    `json:"clear_telegram_id,omitempty"`
}

// AdminCreateUserInput carries parameters for single-user creation from the Operator Console.
type AdminCreateUserInput struct {
	Email          string  `json:"email"`
	Password       string  `json:"password,omitempty"`
	PlanID         *int64  `json:"plan_id,omitempty"`
	GroupID        *int64  `json:"group_id,omitempty"`
	TransferEnable *int64  `json:"transfer_enable,omitempty"` // bytes
	ExpiredAt      *int64  `json:"expired_at,omitempty"`
	Balance        *int64  `json:"balance,omitempty"` // cents
	SpeedLimit     *int    `json:"speed_limit,omitempty"`
	DeviceLimit    *int    `json:"device_limit,omitempty"`
	Remarks        *string `json:"remarks,omitempty"`
	IsAdmin        bool    `json:"is_admin,omitempty"`
	IsStaff        bool    `json:"is_staff,omitempty"`
}

// BatchGenerateInput holds parameters for Admin batch user generation.
type BatchGenerateInput struct {
	Email          string `json:"email,omitempty"` // optional direct email when count == 1
	EmailPrefix    string `json:"email_prefix"`
	EmailSuffix    string `json:"email_suffix"`
	Password       string `json:"password"`
	Count          int    `json:"count"`
	PlanID         *int64 `json:"plan_id"`
	ExpiredAt      *int64 `json:"expired_at"`
	TransferEnable *int64 `json:"transfer_enable,omitempty"` // optional override in bytes
	Balance        *int64 `json:"balance,omitempty"`         // optional initial balance in cents
	Remarks        string `json:"remarks"`
}

// GeneratedUserDTO holds newly generated user details returned to admin / CSV.
type GeneratedUserDTO struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	UUID         string `json:"uuid"`
	Token        string `json:"token"`
	SubscribeURL string `json:"subscribe_url"`
	ExpiredAt    *int64 `json:"expired_at"`
}

// UserService handles User Portal profile operations and full Operator Console user management.
type UserService struct {
	db           *gorm.DB
	settings     *SettingService
	auth         *AuthService
	trafficReset *TrafficResetService
	nodeSync     NodeSyncNotifier
	dispatcher   AsyncDispatcher
}

// NewUserService constructs a UserService.
func NewUserService(
	db *gorm.DB,
	settings *SettingService,
	auth *AuthService,
	trafficReset *TrafficResetService,
) *UserService {
	return &UserService{
		db:           db,
		settings:     settings,
		auth:         auth,
		trafficReset: trafficReset,
		nodeSync:     NoopNodeSyncNotifier{},
		dispatcher:   NoopAsyncDispatcher{},
	}
}

func (s *UserService) SetNodeSync(n NodeSyncNotifier) {
	if n != nil {
		s.nodeSync = n
	}
}

func (s *UserService) SetAsyncDispatcher(d AsyncDispatcher) {
	if d != nil {
		s.dispatcher = d
	}
}

// List returns paginated users applying 16-field allowlisted filters (including inviter_email resolution).
func (s *UserService) List(ctx context.Context, params database.PageParams) ([]model.User, int64, error) {
	rewritten, emptyResult, err := s.preprocessFilters(ctx, params.Filters)
	if err != nil {
		return nil, 0, ErrInvalidInput(err.Error())
	}
	if emptyResult {
		return []model.User{}, 0, nil
	}
	params.Filters = rewritten

	users, total, err := database.Paginate[model.User](s.db.WithContext(ctx), params, UserQueryConfig())
	if err != nil {
		return nil, 0, ErrInvalidInput(err.Error())
	}
	return users, total, nil
}

// GetByID fetches a single user by primary key.
func (s *UserService) GetByID(ctx context.Context, id int64) (*model.User, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("User not found")
		}
		return nil, err
	}
	return &user, nil
}

// UpdatePreferences updates user-controlled notification toggles.
func (s *UserService) UpdatePreferences(ctx context.Context, userID int64, remindExpire, remindTraffic *bool) error {
	updates := map[string]any{"updated_at": time.Now().Unix()}
	if remindExpire != nil {
		updates["remind_expire"] = *remindExpire
	}
	if remindTraffic != nil {
		updates["remind_traffic"] = *remindTraffic
	}
	if len(updates) == 1 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Updates(updates).Error
}

// GetSummary returns pending orders, open tickets, and invited users counts for GET /me/summary.
func (s *UserService) GetSummary(ctx context.Context, userID int64) (*UserSummaryDTO, error) {
	var dto UserSummaryDTO
	_ = s.db.WithContext(ctx).Model(&model.Order{}).
		Where("user_id = ? AND status = ?", userID, model.OrderStatusPending).
		Count(&dto.PendingOrders).Error
	_ = s.db.WithContext(ctx).Model(&model.Ticket{}).
		Where("user_id = ? AND status = ?", userID, model.TicketStatusOpen).
		Count(&dto.OpenCases).Error
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Where("invite_user_id = ?", userID).
		Count(&dto.InvitedUsers).Error
	return &dto, nil
}

// AdminUpdate updates a user with strict partial semantics (preserving invite_user_id unless explicitly changed),
// revoking sessions on ban, password change, or privilege demotion, recalculating next_reset_at on plan/expiry changes, and notifying nodes.
func (s *UserService) AdminUpdate(ctx context.Context, id int64, input AdminUserUpdateInput) (*model.User, error) {
	var (
		updated         model.User
		oldGroupID      *int64
		notifyNode      bool
		becameBanned    bool
		passwordChanged bool
		demoted         bool
	)
	if s.settings != nil {
		_, _ = s.settings.All(ctx)
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("User not found")
			}
			return err
		}
		wasAdmin := user.IsAdmin
		wasStaff := user.IsStaff
		if user.GroupID != nil {
			g := *user.GroupID
			oldGroupID = &g
		}

		recalcReset := false

		if input.Email != nil && strings.TrimSpace(*input.Email) != "" {
			normEmail, err := crypto.NormalizeEmail(*input.Email)
			if err != nil || len(normEmail) > 64 {
				return ErrValidation("Invalid email", map[string]string{"email": "invalid email format"})
			}
			if normEmail != user.Email {
				var dup int64
				if err := tx.Model(&model.User{}).Where("email = ? AND id <> ?", normEmail, id).Count(&dup).Error; err != nil {
					return err
				}
				if dup > 0 {
					return ErrConflict("Email already in use")
				}
				user.Email = normEmail
			}
		}

		if input.Password != nil && *input.Password != "" {
			if len(*input.Password) < 8 || len(*input.Password) > 72 {
				return ErrValidation("Invalid password", map[string]string{"password": "must be between 8 and 72 characters"})
			}
			h, err := crypto.HashPassword(*input.Password)
			if err != nil {
				return ErrInvalidInput(err.Error())
			}
			user.Password = h
			user.PasswordAlgo = nil
			user.PasswordSalt = nil
			passwordChanged = true
		}

		if input.Balance != nil {
			user.Balance = *input.Balance
		}
		if input.CommissionBalance != nil {
			user.CommissionBalance = *input.CommissionBalance
		}
		if input.Discount != nil {
			user.Discount = input.Discount
		}
		if input.CommissionType != nil {
			user.CommissionType = *input.CommissionType
		}
		if input.CommissionRate != nil {
			user.CommissionRate = input.CommissionRate
		}
		if input.TransferEnable != nil {
			if *input.TransferEnable < 0 {
				return ErrValidation("Invalid traffic quota", map[string]string{"transfer_enable": "must be >= 0"})
			}
			user.TransferEnable = *input.TransferEnable
			notifyNode = true
		}
		if input.U != nil {
			if *input.U < 0 {
				return ErrValidation("Invalid upload counter", map[string]string{"u": "must be >= 0"})
			}
			user.U = *input.U
			notifyNode = true
		}
		if input.D != nil {
			if *input.D < 0 {
				return ErrValidation("Invalid download counter", map[string]string{"d": "must be >= 0"})
			}
			user.D = *input.D
			notifyNode = true
		}
		if input.Banned != nil {
			if *input.Banned && !user.Banned {
				becameBanned = true
			}
			if *input.Banned != user.Banned {
				notifyNode = true
			}
			user.Banned = *input.Banned
		}
		if input.IsAdmin != nil {
			user.IsAdmin = *input.IsAdmin
		}
		if input.IsStaff != nil {
			user.IsStaff = *input.IsStaff
		}
		if (wasAdmin && !user.IsAdmin) || (wasStaff && !user.IsStaff) {
			demoted = true
		}
		if input.GroupID != nil {
			user.GroupID = input.GroupID
			notifyNode = true
		}
		if input.ClearPlan {
			user.PlanID = nil
			recalcReset = true
			notifyNode = true
		} else if input.PlanID != nil {
			var plan model.Plan
			if err := tx.First(&plan, *input.PlanID).Error; err != nil {
				return ErrNotFound("Plan not found")
			}
			user.PlanID = &plan.ID
			if input.GroupID == nil {
				user.GroupID = plan.GroupID
			}
			recalcReset = true
			notifyNode = true
		}
		if input.SpeedLimit != nil {
			user.SpeedLimit = input.SpeedLimit
			notifyNode = true
		}
		if input.DeviceLimit != nil {
			user.DeviceLimit = input.DeviceLimit
			notifyNode = true
		}
		if input.ClearExpiredAt {
			user.ExpiredAt = nil
			recalcReset = true
			notifyNode = true
		} else if input.ExpiredAt != nil {
			user.ExpiredAt = input.ExpiredAt
			recalcReset = true
			notifyNode = true
		}
		if input.RemindExpire != nil {
			user.RemindExpire = *input.RemindExpire
		}
		if input.RemindTraffic != nil {
			user.RemindTraffic = *input.RemindTraffic
		}
		if input.Remarks != nil {
			user.Remarks = input.Remarks
		}
		if input.ClearTelegramID {
			user.TelegramID = nil
		} else if input.TelegramID != nil {
			user.TelegramID = input.TelegramID
		}

		// Explicitly handle inviter updates with cycle protection; NEVER clear unless explicitly requested!
		if input.ClearInviteUser {
			user.InviteUserID = nil
		} else if input.InviteUserID != nil {
			if err := s.checkInviterCycleTx(tx, id, *input.InviteUserID); err != nil {
				return err
			}
			user.InviteUserID = input.InviteUserID
		} else if input.InviteUserEmail != nil && strings.TrimSpace(*input.InviteUserEmail) != "" {
			normInv, err := crypto.NormalizeEmail(*input.InviteUserEmail)
			if err != nil {
				return ErrInvalidInput("Invalid inviter email")
			}
			var inv model.User
			if err := tx.Where("email = ?", normInv).First(&inv).Error; err != nil {
				return ErrNotFound("Inviter user not found")
			}
			if err := s.checkInviterCycleTx(tx, id, inv.ID); err != nil {
				return err
			}
			invID := inv.ID
			user.InviteUserID = &invID
		}

		if recalcReset && s.trafficReset != nil {
			var plan *model.Plan
			if user.PlanID != nil {
				var p model.Plan
				if err := tx.First(&p, *user.PlanID).Error; err == nil {
					plan = &p
				}
			}
			user.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, &user, plan, time.Now().UTC())
		}

		if err := tx.Save(&user).Error; err != nil {
			return err
		}

		// Revoke ALL active sessions when a user is banned, has their password reset by admin, or loses admin/staff role.
		if becameBanned || passwordChanged || demoted {
			if err := tx.Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, user.ID).
				Delete(&model.PersonalAccessToken{}).Error; err != nil {
				return err
			}
		}

		updated = user
		return nil
	})
	if err != nil {
		return nil, err
	}

	if notifyNode {
		action := "update"
		if updated.Banned {
			action = "remove"
		}
		s.nodeSync.NotifyUserDelta(ctx, updated.ID, action, oldGroupID)
	}
	return &updated, nil
}

// SetInviter sets or clears a user's invite_user_id with full ancestor cycle detection.
func (s *UserService) SetInviter(ctx context.Context, userID int64, inviterID *int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("User not found")
			}
			return err
		}
		if inviterID == nil || *inviterID <= 0 {
			return tx.Model(&model.User{}).Where("id = ?", userID).Update("invite_user_id", nil).Error
		}
		if err := s.checkInviterCycleTx(tx, userID, *inviterID); err != nil {
			return err
		}
		return tx.Model(&model.User{}).Where("id = ?", userID).Update("invite_user_id", *inviterID).Error
	})
}

func (s *UserService) checkInviterCycleTx(tx *gorm.DB, userID, targetInviterID int64) error {
	if userID == targetInviterID {
		return ErrConflict("User cannot invite themselves")
	}
	var inviter model.User
	if err := tx.Select("id, invite_user_id").First(&inviter, targetInviterID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound("Inviter user not found")
		}
		return err
	}
	visited := map[int64]bool{userID: true, targetInviterID: true}
	cur := inviter.InviteUserID
	for depth := 0; cur != nil && depth < 100; depth++ {
		if *cur == userID || visited[*cur] {
			return ErrConflict("Circular invite relationship detected")
		}
		visited[*cur] = true
		var next model.User
		if err := tx.Select("id, invite_user_id").First(&next, *cur).Error; err != nil {
			break
		}
		cur = next.InviteUserID
	}
	return nil
}

// Ban toggles banned status on a single user, revoking all sessions on ban and notifying nodes.
func (s *UserService) Ban(ctx context.Context, userID int64, banned bool) error {
	var oldGroupID *int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("User not found")
			}
			return err
		}
		oldGroupID = user.GroupID
		if err := tx.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
			"banned":     banned,
			"updated_at": time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		if banned {
			return tx.Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, userID).
				Delete(&model.PersonalAccessToken{}).Error
		}
		return nil
	})
	if err != nil {
		return err
	}

	action := "update"
	if banned {
		action = "remove"
	}
	s.nodeSync.NotifyUserDelta(ctx, userID, action, oldGroupID)
	return nil
}

// BatchBan bans or unbans explicit userIDs or users matching params, revoking sessions & notifying nodes.
func (s *UserService) BatchBan(ctx context.Context, userIDs []int64, params *database.PageParams, banned bool) (int64, error) {
	users, err := s.resolveScopeUsers(ctx, userIDs, params)
	if err != nil {
		return 0, err
	}
	if len(users) == 0 {
		return 0, nil
	}

	ids := make([]int64, 0, len(users))
	for _, u := range users {
		ids = append(ids, u.ID)
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id IN ?", ids).Updates(map[string]any{
			"banned":     banned,
			"updated_at": time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		if banned {
			return tx.Where("tokenable_type = ? AND tokenable_id IN ?", model.TokenableTypeUser, ids).
				Delete(&model.PersonalAccessToken{}).Error
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	action := "update"
	if banned {
		action = "remove"
	}
	for _, u := range users {
		s.nodeSync.NotifyUserDelta(ctx, u.ID, action, u.GroupID)
	}
	return int64(len(ids)), nil
}

// RotateCredentials rotates a user's proxy UUID and 32-hex subscription token and triggers node sync.
func (s *UserService) RotateCredentials(ctx context.Context, userID int64) (*CredentialsDTO, error) {
	newUUID := crypto.GenerateUUID()
	newToken, err := crypto.GenerateSubToken()
	if err != nil {
		return nil, err
	}

	var groupID *int64
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("User not found")
			}
			return err
		}
		groupID = user.GroupID
		return tx.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
			"uuid":       newUUID,
			"token":      newToken,
			"updated_at": time.Now().Unix(),
		}).Error
	})
	if err != nil {
		return nil, err
	}

	s.nodeSync.NotifyUserDelta(ctx, userID, "update", groupID)
	return &CredentialsDTO{
		UUID:         newUUID,
		SubToken:     newToken,
		SubscribeURL: s.settings.SubscribeURL(ctx, newToken),
	}, nil
}

// CreateSingleUser cleanly creates one user from Operator Console with optional plan, quota,
// balance, expiry, and auto-generated strong password (returned as generatedPassword when auto-generated).
func (s *UserService) CreateSingleUser(ctx context.Context, input AdminCreateUserInput) (*model.User, string, error) {
	normEmail, err := crypto.NormalizeEmail(input.Email)
	if err != nil || len(normEmail) > 64 {
		return nil, "", ErrValidation("Invalid email address", map[string]string{"email": "invalid email format"})
	}

	rawPass := input.Password
	generatedPass := ""
	if rawPass == "" {
		gen, err := crypto.GenerateRandomCode(12, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789")
		if err != nil {
			return nil, "", err
		}
		rawPass = gen
		generatedPass = gen
	} else if len(rawPass) < 8 || len(rawPass) > 72 {
		return nil, "", ErrValidation("Invalid password", map[string]string{"password": "must be between 8 and 72 characters"})
	}

	if input.TransferEnable != nil && *input.TransferEnable < 0 {
		return nil, "", ErrValidation("Invalid traffic quota", map[string]string{"transfer_enable": "must be >= 0"})
	}
	if input.SpeedLimit != nil && *input.SpeedLimit < 0 {
		return nil, "", ErrValidation("Invalid speed limit", map[string]string{"speed_limit": "must be >= 0"})
	}
	if input.DeviceLimit != nil && *input.DeviceLimit < 0 {
		return nil, "", ErrValidation("Invalid device limit", map[string]string{"device_limit": "must be >= 0"})
	}

	var plan *model.Plan
	if input.PlanID != nil && *input.PlanID > 0 {
		var p model.Plan
		if err := s.db.WithContext(ctx).First(&p, *input.PlanID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, "", ErrNotFound("Plan not found")
			}
			return nil, "", err
		}
		plan = &p
	}

	hashed, err := crypto.HashPassword(rawPass)
	if err != nil {
		return nil, "", ErrInvalidInput(err.Error())
	}
	subTok, err := crypto.GenerateSubToken()
	if err != nil {
		return nil, "", err
	}

	now := time.Now().UTC()
	if s.settings != nil {
		_, _ = s.settings.All(ctx)
	}

	var created model.User
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dup int64
		if err := tx.Model(&model.User{}).Where("email = ?", normEmail).Count(&dup).Error; err != nil {
			return err
		}
		if dup > 0 {
			return ErrConflict("Email address is already registered")
		}

		u := model.User{
			Email:         normEmail,
			Password:      hashed,
			UUID:          crypto.GenerateUUID(),
			Token:         subTok,
			RemindExpire:  s.settings.GetBool(ctx, "default_remind_expire", true),
			RemindTraffic: s.settings.GetBool(ctx, "default_remind_traffic", true),
			ExpiredAt:     input.ExpiredAt,
			IsAdmin:       input.IsAdmin,
			IsStaff:       input.IsStaff,
		}
		if input.Remarks != nil && strings.TrimSpace(*input.Remarks) != "" {
			r := strings.TrimSpace(*input.Remarks)
			u.Remarks = &r
		}
		if plan != nil {
			u.PlanID = &plan.ID
			u.GroupID = plan.GroupID
			u.TransferEnable = plan.TransferEnableBytes()
			u.SpeedLimit = plan.SpeedLimit
			u.DeviceLimit = plan.DeviceLimit
		}
		if input.GroupID != nil {
			u.GroupID = input.GroupID
		}
		if input.TransferEnable != nil {
			u.TransferEnable = *input.TransferEnable
		}
		if input.Balance != nil {
			u.Balance = *input.Balance
		}
		if input.SpeedLimit != nil {
			u.SpeedLimit = input.SpeedLimit
		}
		if input.DeviceLimit != nil {
			u.DeviceLimit = input.DeviceLimit
		}
		if plan != nil && s.trafficReset != nil {
			u.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, &u, plan, now)
		}
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		created = u
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	if created.PlanID != nil || created.TransferEnable > 0 {
		s.nodeSync.NotifyUserDelta(ctx, created.ID, "add", nil)
	}
	return &created, generatedPass, nil
}

// BatchGenerate creates 1..500 users in a single batch and returns their credentials.
func (s *UserService) BatchGenerate(ctx context.Context, input BatchGenerateInput) ([]GeneratedUserDTO, error) {
	count := input.Count
	if count <= 0 {
		count = 1
	}
	if count > 500 {
		return nil, ErrInvalidInput("count must be between 1 and 500")
	}
	if input.TransferEnable != nil && *input.TransferEnable < 0 {
		return nil, ErrValidation("Invalid traffic quota", map[string]string{"transfer_enable": "must be >= 0"})
	}
	directEmail := strings.TrimSpace(input.Email)
	suffix := strings.TrimSpace(strings.TrimPrefix(input.EmailSuffix, "@"))
	if !(count == 1 && directEmail != "") && suffix == "" {
		return nil, ErrInvalidInput("email_suffix is required")
	}

	var plan *model.Plan
	if input.PlanID != nil && *input.PlanID > 0 {
		var p model.Plan
		if err := s.db.WithContext(ctx).First(&p, *input.PlanID).Error; err != nil {
			return nil, ErrNotFound("Plan not found")
		}
		plan = &p
	}

	now := time.Now().UTC()
	if s.settings != nil {
		_, _ = s.settings.All(ctx)
	}
	out := make([]GeneratedUserDTO, 0, count)
	var remarksPtr *string
	if strings.TrimSpace(input.Remarks) != "" {
		r := strings.TrimSpace(input.Remarks)
		remarksPtr = &r
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i := 0; i < count; i++ {
			var candidateEmail string
			if count == 1 && directEmail != "" {
				candidateEmail = directEmail
			} else {
				local := strings.TrimSpace(input.EmailPrefix)
				if count > 1 || local == "" {
					randPart, err := crypto.RandomHex(4)
					if err != nil {
						return err
					}
					if local == "" {
						local = randPart
					} else {
						local = local + "_" + randPart
					}
				}
				candidateEmail = local + "@" + suffix
			}
			normEmail, err := crypto.NormalizeEmail(candidateEmail)
			if err != nil || len(normEmail) > 64 {
				return ErrInvalidInput("Generated email is invalid")
			}

			var dup int64
			if err := tx.Model(&model.User{}).Where("email = ?", normEmail).Count(&dup).Error; err != nil {
				return err
			}
			if dup > 0 {
				return ErrConflict("Email address is already registered")
			}

			rawPass := input.Password
			if rawPass == "" {
				gen, err := crypto.GenerateRandomCode(12, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789")
				if err != nil {
					return err
				}
				rawPass = gen
			} else if len(rawPass) < 8 || len(rawPass) > 72 {
				return ErrValidation("Invalid password", map[string]string{"password": "must be between 8 and 72 characters"})
			}
			hashed, err := crypto.HashPassword(rawPass)
			if err != nil {
				return ErrInvalidInput(err.Error())
			}
			subTok, err := crypto.GenerateSubToken()
			if err != nil {
				return err
			}

			u := model.User{
				Email:         normEmail,
				Password:      hashed,
				UUID:          crypto.GenerateUUID(),
				Token:         subTok,
				RemindExpire:  s.settings.GetBool(ctx, "default_remind_expire", true),
				RemindTraffic: s.settings.GetBool(ctx, "default_remind_traffic", true),
				ExpiredAt:     input.ExpiredAt,
				Remarks:       remarksPtr,
			}
			if plan != nil {
				u.PlanID = &plan.ID
				u.GroupID = plan.GroupID
				u.TransferEnable = plan.TransferEnableBytes()
				u.SpeedLimit = plan.SpeedLimit
				u.DeviceLimit = plan.DeviceLimit
				if s.trafficReset != nil {
					u.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, &u, plan, now)
				}
			}
			if input.TransferEnable != nil {
				u.TransferEnable = *input.TransferEnable
			}
			if input.Balance != nil {
				u.Balance = *input.Balance
			}
			if err := tx.Create(&u).Error; err != nil {
				return err
			}
			out = append(out, GeneratedUserDTO{
				ID:           u.ID,
				Email:        u.Email,
				Password:     rawPass,
				UUID:         u.UUID,
				Token:        u.Token,
				SubscribeURL: s.settings.SubscribeURL(ctx, u.Token),
				ExpiredAt:    u.ExpiredAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if plan != nil || (input.TransferEnable != nil && *input.TransferEnable > 0) {
		for _, g := range out {
			s.nodeSync.NotifyUserDelta(ctx, g.ID, "add", nil)
		}
	}
	return out, nil
}

// ExportCSV renders matching users into a UTF-8 BOM CSV byte slice.
func (s *UserService) ExportCSV(ctx context.Context, userIDs []int64, params *database.PageParams) ([]byte, error) {
	users, err := s.resolveScopeUsers(ctx, userIDs, params)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel compatibility
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"id", "email", "balance_cents", "commission_balance_cents",
		"plan_id", "transfer_enable_bytes", "used_bytes", "expired_at",
		"banned", "uuid", "subscribe_url", "created_at",
	})
	for _, u := range users {
		planIDStr := ""
		if u.PlanID != nil {
			planIDStr = strconv.FormatInt(*u.PlanID, 10)
		}
		expStr := ""
		if u.ExpiredAt != nil {
			expStr = strconv.FormatInt(*u.ExpiredAt, 10)
		}
		_ = w.Write([]string{
			strconv.FormatInt(u.ID, 10),
			u.Email,
			strconv.FormatInt(u.Balance, 10),
			strconv.FormatInt(u.CommissionBalance, 10),
			planIDStr,
			strconv.FormatInt(u.TransferEnable, 10),
			strconv.FormatInt(u.U+u.D, 10),
			expStr,
			strconv.FormatBool(u.Banned),
			u.UUID,
			s.settings.SubscribeURL(ctx, u.Token),
			strconv.FormatInt(u.CreatedAt, 10),
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// BatchSendMail enqueues a notification email to all targeted users.
func (s *UserService) BatchSendMail(ctx context.Context, subject, content string, userIDs []int64, params *database.PageParams) (int, error) {
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(content) == "" {
		return 0, ErrInvalidInput("subject and content are required")
	}
	users, err := s.resolveScopeUsers(ctx, userIDs, params)
	if err != nil {
		return 0, err
	}
	for _, u := range users {
		s.dispatcher.EnqueueEmail(ctx, u.Email, subject, MailTemplateNotify, map[string]any{
			"content": content,
		})
	}
	return len(users), nil
}

// AdjustBalanceTx atomically adds deltaCents to user.Balance inside tx (rejecting negative balance on debit).
// Uses an atomic conditional SQL update so concurrent debits cannot double-spend even on SQLite.
func (s *UserService) AdjustBalanceTx(ctx context.Context, tx *gorm.DB, userID int64, deltaCents int64) (int64, error) {
	q := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID)
	if deltaCents < 0 {
		q = q.Where("balance + ? >= 0", deltaCents)
	}
	res := q.Updates(map[string]any{
		"balance":    gorm.Expr("balance + ?", deltaCents),
		"updated_at": time.Now().Unix(),
	})
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected == 0 {
		var cnt int64
		if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Count(&cnt).Error; err != nil {
			return 0, err
		}
		if cnt == 0 {
			return 0, ErrNotFound("User not found")
		}
		return 0, ErrInsufficientBalance("Insufficient account balance")
	}
	var user model.User
	if err := tx.WithContext(ctx).Select("balance").First(&user, userID).Error; err != nil {
		return 0, err
	}
	return user.Balance, nil
}

// AdjustCommissionBalanceTx atomically adds deltaCents to user.CommissionBalance inside tx.
// Uses an atomic conditional SQL update so concurrent debits cannot double-spend even on SQLite.
func (s *UserService) AdjustCommissionBalanceTx(ctx context.Context, tx *gorm.DB, userID int64, deltaCents int64) (int64, error) {
	q := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID)
	if deltaCents < 0 {
		q = q.Where("commission_balance + ? >= 0", deltaCents)
	}
	res := q.Updates(map[string]any{
		"commission_balance": gorm.Expr("commission_balance + ?", deltaCents),
		"updated_at":         time.Now().Unix(),
	})
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected == 0 {
		var cnt int64
		if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Count(&cnt).Error; err != nil {
			return 0, err
		}
		if cnt == 0 {
			return 0, ErrNotFound("User not found")
		}
		return 0, ErrInsufficientBalance("Insufficient commission balance")
	}
	var user model.User
	if err := tx.WithContext(ctx).Select("commission_balance").First(&user, userID).Error; err != nil {
		return 0, err
	}
	return user.CommissionBalance, nil
}

// Impersonate creates a 60s quick-login handoff URL for targetUserID (admin action).
func (s *UserService) Impersonate(ctx context.Context, targetUserID int64, redirect, baseURL string) (*QuickLoginResult, error) {
	if s.auth == nil {
		return nil, ErrInvalidInput("auth service not initialized")
	}
	targetRedirect := strings.TrimSpace(redirect)
	if targetRedirect == "" {
		targetRedirect = "/dashboard"
	}
	return s.auth.CreateQuickLoginURL(ctx, targetUserID, 0, targetRedirect, baseURL)
}

// Delete removes a user and associated records transactionally and notifies nodes.
func (s *UserService) Delete(ctx context.Context, userID int64) error {
	var oldGroupID *int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("User not found")
			}
			return err
		}
		oldGroupID = user.GroupID

		var ticketIDs []int64
		_ = tx.Model(&model.Ticket{}).Where("user_id = ?", userID).Pluck("id", &ticketIDs).Error
		if len(ticketIDs) > 0 {
			_ = tx.Where("ticket_id IN ?", ticketIDs).Delete(&model.TicketMessage{}).Error
			_ = tx.Where("id IN ?", ticketIDs).Delete(&model.Ticket{}).Error
		}
		_ = tx.Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, userID).Delete(&model.PersonalAccessToken{}).Error
		_ = tx.Where("user_id = ?", userID).Delete(&model.Order{}).Error
		_ = tx.Where("user_id = ?", userID).Delete(&model.InviteCode{}).Error
		_ = tx.Where("user_id = ?", userID).Delete(&model.StatUser{}).Error
		_ = tx.Where("user_id = ?", userID).Delete(&model.TrafficResetLog{}).Error
		return tx.Delete(&model.User{}, userID).Error
	})
	if err != nil {
		return err
	}
	s.nodeSync.NotifyUserDelta(ctx, userID, "remove", oldGroupID)
	return nil
}

func (s *UserService) preprocessFilters(ctx context.Context, rules []database.FilterRule) ([]database.FilterRule, bool, error) {
	if len(rules) == 0 {
		return nil, false, nil
	}
	out := make([]database.FilterRule, 0, len(rules))
	for _, r := range rules {
		switch r.Field {
		case "inviter_email":
			pattern := strings.TrimSpace(fmt.Sprint(r.Value))
			var invIDs []int64
			q := s.db.WithContext(ctx).Model(&model.User{})
			if strings.EqualFold(r.Op, "eq") {
				if norm, err := crypto.NormalizeEmail(pattern); err == nil {
					q = q.Where("email = ?", norm)
				} else {
					q = q.Where("LOWER(email) = ?", strings.ToLower(pattern))
				}
			} else {
				expr, args := database.CaseInsensitiveLike(s.db, "email", "%"+pattern+"%")
				q = q.Where(expr, args...)
			}
			if err := q.Pluck("id", &invIDs).Error; err != nil {
				return nil, false, err
			}
			if len(invIDs) == 0 {
				if strings.EqualFold(r.Logic, "or") {
					continue
				}
				return nil, true, nil
			}
			vals := make([]any, len(invIDs))
			for i, id := range invIDs {
				vals[i] = id
			}
			out = append(out, database.FilterRule{
				Field: "invite_user_id",
				Op:    "in",
				Value: vals,
				Logic: r.Logic,
			})
		case "email":
			if strings.EqualFold(r.Op, "eq") && r.Value != nil {
				if norm, err := crypto.NormalizeEmail(fmt.Sprint(r.Value)); err == nil {
					r.Value = norm
				}
			}
			out = append(out, r)
		default:
			out = append(out, r)
		}
	}
	return out, false, nil
}

func (s *UserService) resolveScopeUsers(ctx context.Context, userIDs []int64, params *database.PageParams) ([]model.User, error) {
	if len(userIDs) > 0 {
		var users []model.User
		if err := s.db.WithContext(ctx).Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, err
		}
		return users, nil
	}
	q := s.db.WithContext(ctx).Model(&model.User{})
	cfg := UserQueryConfig()
	if params != nil {
		rewritten, emptyResult, err := s.preprocessFilters(ctx, params.Filters)
		if err != nil {
			return nil, ErrInvalidInput(err.Error())
		}
		if emptyResult {
			return []model.User{}, nil
		}
		q = database.ApplySearch(q, params.Query, cfg.SearchColumns)
		q, err = database.ApplyFilters(q, rewritten, cfg.AllowedFilters)
		if err != nil {
			return nil, ErrInvalidInput(err.Error())
		}
		q, err = database.ApplySort(q, params.Sort, cfg.AllowedSorts, cfg.DefaultSort)
		if err != nil {
			return nil, ErrInvalidInput(err.Error())
		}
	} else {
		q = q.Order("id DESC")
	}
	var users []model.User
	if err := q.Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}
