package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/internal/payment"
)

// PeriodMonths maps canonical periodic billing keys to their month counts.
var PeriodMonths = map[string]int{
	model.PeriodMonthly:     1,
	model.PeriodQuarterly:   3,
	model.PeriodHalfYearly:  6,
	model.PeriodYearly:      12,
	model.PeriodTwoYearly:   24,
	model.PeriodThreeYearly: 36,
}

// OrderQueryConfig defines strict allowlisted columns for Admin order filtering and sorting.
func OrderQueryConfig() database.QueryConfig {
	return database.QueryConfig{
		AllowedFilters: map[string]string{
			"id":                "id",
			"trade_no":          "trade_no",
			"callback_no":       "callback_no",
			"user_id":           "user_id",
			"plan_id":           "plan_id",
			"coupon_id":         "coupon_id",
			"payment_id":        "payment_id",
			"type":              "type",
			"period":            "period",
			"status":            "status",
			"commission_status": "commission_status",
			"invite_user_id":    "invite_user_id",
			"total_amount":      "total_amount",
			"paid_at":           "paid_at",
			"created_at":        "created_at",
		},
		AllowedSorts: map[string]string{
			"id":                 "id",
			"total_amount":       "total_amount",
			"status":             "status",
			"commission_status":  "commission_status",
			"commission_balance": "commission_balance",
			"paid_at":            "paid_at",
			"created_at":         "created_at",
			"updated_at":         "updated_at",
		},
		SearchColumns:  []string{"trade_no", "callback_no"},
		DefaultSort:    "id DESC",
		DefaultPerPage: database.DefaultPerPage,
		MaxPerPage:     database.AdminMaxPerPage,
	}
}

// CheckoutResult matches API_SPEC.md POST /me/orders/:tradeNo/pay response.
type CheckoutResult struct {
	Type           int    `json:"type"` // -1 settled, 0 qr, 1 redirect
	Mode           string `json:"mode"` // "settled" | "qr" | "redirect"
	Payload        any    `json:"payload"`
	HandlingAmount int64  `json:"handling_amount"`
}

// OrderDetailDTO bundles an order with its related plan, payment method, and surplus orders.
type OrderDetailDTO struct {
	model.Order
	Plan          *PlanDTO                  `json:"plan,omitempty"`
	Gateway       *payment.GatewayPublicDTO `json:"gateway,omitempty"`
	UserEmail     string                    `json:"user_email,omitempty"`
	SurplusOrders []model.Order             `json:"surplus_orders,omitempty"`
}

// AssignOrderInput holds parameters for admin manual order creation.
type AssignOrderInput struct {
	Email       string `json:"email"`
	UserID      int64  `json:"user_id"`
	PlanID      int64  `json:"plan_id"`
	Period      string `json:"period"`
	TotalAmount int64  `json:"total_amount"` // cents
}

// OrderService manages the full order lifecycle, upgrade surplus calculation, discount clamping,
// balance deductions/refunds, checkout, idempotent payment settlement, plan provisioning, and
// 3-tier affiliate commission distribution.
type OrderService struct {
	db           *gorm.DB
	settings     *SettingService
	plans        *PlanService
	coupons      *CouponService
	payments     *payment.GatewayService
	trafficReset *TrafficResetService
	nodeSync     NodeSyncNotifier
	dispatcher   AsyncDispatcher
	onPaidNotify func(ctx context.Context, order *model.Order)
}

// NewOrderService constructs an OrderService.
func NewOrderService(
	db *gorm.DB,
	settings *SettingService,
	plans *PlanService,
	coupons *CouponService,
	payments *payment.GatewayService,
	trafficReset *TrafficResetService,
) *OrderService {
	return &OrderService{
		db:           db,
		settings:     settings,
		plans:        plans,
		coupons:      coupons,
		payments:     payments,
		trafficReset: trafficReset,
		nodeSync:     NoopNodeSyncNotifier{},
		dispatcher:   NoopAsyncDispatcher{},
	}
}

func (s *OrderService) SetNodeSync(n NodeSyncNotifier) {
	if n != nil {
		s.nodeSync = n
	}
}

func (s *OrderService) SetAsyncDispatcher(d AsyncDispatcher) {
	if d != nil {
		s.dispatcher = d
	}
}

func (s *OrderService) SetPaidHook(fn func(ctx context.Context, order *model.Order)) {
	s.onPaidNotify = fn
}

// CreateOrder creates an order transactionally with row locks, enforcing pending-order uniqueness,
// coupon + VIP discount clamping to [0, subtotal], upgrade surplus deduction, balance auto-deduction,
// commission calculation, and immediate auto-open for free (0-cent) orders.
func (s *OrderService) CreateOrder(ctx context.Context, userID, planID int64, period, couponCode string) (*model.Order, error) {
	normPeriod := model.NormalizePeriodKey(period)
	plan, err := s.plans.GetByID(ctx, planID)
	if err != nil {
		return nil, err
	}

	// Warm settings snapshot before opening DB transaction (safe for SQLite MaxOpenConns=1).
	_, _ = s.settings.All(ctx)

	var created model.Order
	autoSettle := false

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("User not found")
			}
			return err
		}
		if user.Banned {
			return ErrAccountDisabled("Account is disabled")
		}

		// Guard: reject if user already has a pending or processing order.
		var openCount int64
		if err := tx.Model(&model.Order{}).
			Where("user_id = ? AND status IN ?", user.ID, []int{model.OrderStatusPending, model.OrderStatusProcessing}).
			Count(&openCount).Error; err != nil {
			return err
		}
		if openCount > 0 {
			return ErrOrderStateInvalid("You already have an unpaid or processing order")
		}

		if err := s.plans.ValidatePurchaseTx(ctx, tx, &user, plan, normPeriod); err != nil {
			return err
		}

		basePrice, ok := plan.PriceInCents(normPeriod)
		if !ok || basePrice < 0 {
			return ErrInvalidInput("Selected billing period is unavailable")
		}

		// 1. Apply coupon under row lock.
		var (
			couponID       *int64
			couponDiscount int64
		)
		if strings.TrimSpace(couponCode) != "" {
			coupon, err := s.coupons.ValidateForOrderTx(ctx, tx, user.ID, couponCode, plan.ID, normPeriod)
			if err != nil {
				return err
			}
			couponDiscount = CalcCouponDiscount(coupon, basePrice)
			cid := coupon.ID
			couponID = &cid

			if coupon.LimitUse != nil {
				res := tx.Model(&model.Coupon{}).
					Where("id = ? AND limit_use > 0", coupon.ID).
					UpdateColumn("limit_use", gorm.Expr("limit_use - 1"))
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return ErrCouponInvalid("Coupon usage limit reached")
				}
			}
		}

		// 2. Apply VIP user discount and clamp combined (coupon + VIP) discount to [0, basePrice].
		// BUG FIX: Prevents negative total_amount when coupon + VIP discount exceed 100%!
		var vipDiscount int64
		if user.Discount != nil && *user.Discount > 0 {
			vipDiscount = basePrice * int64(*user.Discount) / 100
		}
		totalDiscount := couponDiscount + vipDiscount
		if totalDiscount < 0 {
			totalDiscount = 0
		}
		if totalDiscount > basePrice {
			totalDiscount = basePrice
		}
		remaining := basePrice - totalDiscount

		// 3. Determine order type.
		now := time.Now().UTC()
		nowUnix := now.Unix()
		orderType := model.OrderTypeNewPurchase
		hasActivePlan := user.PlanID != nil && (user.ExpiredAt == nil || *user.ExpiredAt > nowUnix)

		switch {
		case normPeriod == model.PeriodResetTraffic:
			orderType = model.OrderTypeResetTraffic
		case hasActivePlan && *user.PlanID != plan.ID:
			orderType = model.OrderTypeUpgrade
		case hasActivePlan && *user.PlanID == plan.ID:
			orderType = model.OrderTypeRenewal
		default:
			orderType = model.OrderTypeNewPurchase
		}

		// 4. Calculate upgrade surplus if upgrading and surplus_enable is active.
		var (
			surplusAmount   *int64
			surplusCredit   *int64
			surplusOrderIDs model.Int64Slice
		)
		if orderType == model.OrderTypeUpgrade && s.settings.GetBool(ctx, "surplus_enable", true) {
			surplus, ids, err := s.calcUpgradeSurplusTx(ctx, tx, &user, now)
			if err != nil {
				return err
			}
			if surplus > 0 {
				sVal := surplus
				surplusAmount = &sVal
				surplusOrderIDs = ids
				if surplus >= remaining {
					credit := surplus - remaining
					if credit > 0 {
						surplusCredit = &credit
					}
					remaining = 0
				} else {
					remaining -= surplus
				}
			}
		}

		// 5. Auto-deduct from user.Balance atomically if available and remaining > 0.
		var balanceUsed *int64
		if user.Balance > 0 && remaining > 0 {
			use := user.Balance
			if use > remaining {
				use = remaining
			}
			res := tx.Model(&model.User{}).
				Where("id = ? AND balance >= ?", user.ID, use).
				Updates(map[string]any{
					"balance":    gorm.Expr("balance - ?", use),
					"updated_at": nowUnix,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrInsufficientBalance("Account balance changed concurrently; please retry")
			}
			user.Balance -= use
			balanceUsed = &use
			remaining -= use
		}

		// 6. Compute invite commission (only on positive remaining cash amount).
		var (
			inviteUserID      *int64
			commissionBalance int64
		)
		if remaining > 0 && user.InviteUserID != nil && *user.InviteUserID > 0 {
			invID, comm, err := s.calcOrderCommissionTx(ctx, tx, &user, remaining)
			if err != nil {
				return err
			}
			inviteUserID = invID
			commissionBalance = comm
		}

		tradeNo, err := GenerateTradeNo()
		if err != nil {
			return err
		}

		var discountPtr *int64
		if totalDiscount > 0 {
			discountPtr = &totalDiscount
		}

		order := model.Order{
			InviteUserID:      inviteUserID,
			UserID:            user.ID,
			PlanID:            plan.ID,
			CouponID:          couponID,
			Type:              orderType,
			Period:            normPeriod,
			TradeNo:           tradeNo,
			TotalAmount:       remaining,
			DiscountAmount:    discountPtr,
			SurplusAmount:     surplusAmount,
			SurplusCredit:     surplusCredit,
			BalanceAmount:     balanceUsed,
			SurplusOrderIDs:   surplusOrderIDs,
			Status:            model.OrderStatusPending,
			CommissionStatus:  model.CommissionStatusPending,
			CommissionBalance: commissionBalance,
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		// Post-insert uniqueness guard: prevents concurrent requests on SQLite (where FOR UPDATE is a no-op)
		// from committing two simultaneous pending/processing orders for the same user.
		var postOpenCount int64
		if err := tx.Model(&model.Order{}).
			Where("user_id = ? AND status IN ?", user.ID, []int{model.OrderStatusPending, model.OrderStatusProcessing}).
			Count(&postOpenCount).Error; err != nil {
			return err
		}
		if postOpenCount > 1 {
			return ErrOrderStateInvalid("You already have an unpaid or processing order")
		}
		created = order
		autoSettle = (order.TotalAmount == 0)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Auto-open free / fully covered orders immediately (with brief retry on transient SQLite lock contention).
	if autoSettle {
		var paidErr error
		for attempt := 0; attempt < 5; attempt++ {
			paidErr = s.Paid(ctx, created.TradeNo, "free")
			if paidErr == nil {
				break
			}
			lower := strings.ToLower(paidErr.Error())
			if !strings.Contains(lower, "locked") && !strings.Contains(lower, "busy") {
				break
			}
			time.Sleep(time.Duration(25*(attempt+1)) * time.Millisecond)
		}
		if paidErr != nil {
			return nil, paidErr
		}
		if refreshed, err := s.GetByTradeNo(ctx, created.TradeNo, nil); err == nil {
			return refreshed, nil
		}
	}

	return &created, nil
}

// Checkout settles a 0-cent order or invokes the selected payment gateway driver (adding handling fees).
func (s *OrderService) Checkout(ctx context.Context, userID int64, tradeNo string, gatewayID int64, returnURL, notifyBaseURL, hookPrefix, clientIP string) (*CheckoutResult, error) {
	order, err := s.GetByTradeNo(ctx, tradeNo, &userID)
	if err != nil {
		return nil, err
	}
	if order.TotalAmount < 0 {
		return nil, ErrOrderStateInvalid("Order amount cannot be negative")
	}

	// Handle free or already auto-settled 0-cent order cleanly.
	if order.TotalAmount == 0 {
		if order.Status == model.OrderStatusPending {
			if err := s.Paid(ctx, order.TradeNo, "free"); err != nil {
				return nil, err
			}
		} else if order.Status != model.OrderStatusCompleted && order.Status != model.OrderStatusProcessing {
			return nil, ErrOrderStateInvalid("Order cannot be checked out in its current state")
		}
		return &CheckoutResult{
			Type:           payment.PayTypeFree,
			Mode:           payment.PayModeSettled,
			Payload:        true,
			HandlingAmount: 0,
		}, nil
	}

	if order.Status != model.OrderStatusPending {
		return nil, ErrOrderStateInvalid("Order is not awaiting payment")
	}

	gw, err := s.payments.GetByID(ctx, gatewayID)
	if err != nil {
		return nil, ErrNotFound("Payment gateway not found")
	}
	if !gw.Enable {
		return nil, ErrInvalidInput("Selected payment gateway is disabled")
	}
	driver, ok := s.payments.Registry().Get(gw.Payment)
	if !ok {
		return nil, ErrInvalidInput("Unsupported payment driver")
	}

	handlingFee := payment.CalcHandlingFee(gw, order.TotalAmount)
	gwID := gw.ID
	var feePtr *int64
	if handlingFee > 0 {
		feePtr = &handlingFee
	}
	if err := s.db.WithContext(ctx).Model(&model.Order{}).
		Where("id = ? AND status = ?", order.ID, model.OrderStatusPending).
		Updates(map[string]any{
			"payment_id":      gwID,
			"handling_amount": feePtr,
			"updated_at":      time.Now().Unix(),
		}).Error; err != nil {
		return nil, err
	}

	baseNotify := ""
	forceHTTPS := false
	portalPrefix := ""
	if s.settings != nil {
		baseNotify = strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, "app_url", "")), "/")
		forceHTTPS = s.settings.GetBool(ctx, "force_https", false)
		portalPrefix = s.settings.PortalPrefix()
	}
	if baseNotify == "" {
		baseNotify = strings.TrimRight(strings.TrimSpace(notifyBaseURL), "/")
	}
	if forceHTTPS {
		baseNotify = strings.TrimRight(UpgradeURLToHTTPS(baseNotify), "/")
	}
	notifyURL := payment.BuildNotifyURL(gw, baseNotify, hookPrefix)
	if forceHTTPS {
		notifyURL = UpgradeURLToHTTPS(notifyURL)
	}
	returnURL = sanitizeCheckoutReturnURL(returnURL, baseNotify, portalPrefix, order.TradeNo)

	payRes, err := driver.Pay(ctx, map[string]any(gw.Config), payment.PayOrder{
		TradeNo:     order.TradeNo,
		TotalAmount: order.TotalAmount + handlingFee,
		UserID:      order.UserID,
		Subject:     s.settings.EffectiveBrandName(ctx) + " - " + order.TradeNo,
		ReturnURL:   returnURL,
		NotifyURL:   notifyURL,
		ClientIP:    clientIP,
		Currency:    s.settings.GetString(ctx, "currency", "CNY"),
	})
	if err != nil {
		return nil, newAppError(502, "UPSTREAM_ERROR", "Payment gateway error: "+err.Error())
	}

	return &CheckoutResult{
		Type:           payRes.Type,
		Mode:           payRes.Mode,
		Payload:        payRes.Data,
		HandlingAmount: handlingFee,
	}, nil
}

// Paid idempotently marks a pending order as processing, sets callback_no & paid_at,
// then immediately provisions the plan via Open().
func (s *OrderService) Paid(ctx context.Context, tradeNo, callbackNo string) error {
	var (
		transitioned bool
		paidOrder    model.Order
	)

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := lockForUpdate(tx).Where("trade_no = ?", strings.TrimSpace(tradeNo)).First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("Order not found")
			}
			return err
		}
		if order.Status == model.OrderStatusCompleted {
			return nil // idempotent
		}
		if order.Status == model.OrderStatusProcessing {
			transitioned = true
			paidOrder = order
			return nil
		}
		if order.Status != model.OrderStatusPending {
			return ErrOrderStateInvalid("Order cannot be marked paid in its current state")
		}

		nowUnix := time.Now().Unix()
		cb := strings.TrimSpace(callbackNo)
		var cbPtr *string
		if cb != "" {
			cbPtr = &cb
		}
		res := tx.Model(&model.Order{}).
			Where("id = ? AND status = ?", order.ID, model.OrderStatusPending).
			Updates(map[string]any{
				"status":      model.OrderStatusProcessing,
				"paid_at":     nowUnix,
				"callback_no": cbPtr,
				"updated_at":  nowUnix,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil // raced with concurrent settlement or cancellation
		}
		order.Status = model.OrderStatusProcessing
		order.PaidAt = &nowUnix
		order.CallbackNo = cbPtr
		paidOrder = order
		transitioned = true
		return nil
	})
	if err != nil {
		return err
	}
	if !transitioned {
		return nil
	}

	if err := s.Open(ctx, tradeNo); err != nil {
		return err
	}

	if s.onPaidNotify != nil {
		s.onPaidNotify(ctx, &paidOrder)
	}
	return nil
}

// Open atomically provisions a processing order onto the user's account, credits surplus_credit,
// discounts replaced orders, sets plan/group/quota/expiry/next_reset_at, tracks didResetTraffic
// to prevent upstream's new_order_event_id=1 double-reset bug, and notifies connected nodes.
func (s *OrderService) Open(ctx context.Context, tradeNo string) error {
	var (
		opened     bool
		userID     int64
		oldGroupID *int64
	)

	now := time.Now().UTC()
	nowUnix := now.Unix()
	_, _ = s.settings.All(ctx)

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Atomically claim the processing order first so concurrent Open() calls
		// cannot double-provision or double-credit surplus_credit even on SQLite.
		claimRes := tx.Model(&model.Order{}).
			Where("trade_no = ? AND status = ?", strings.TrimSpace(tradeNo), model.OrderStatusProcessing).
			Updates(map[string]any{
				"status":     model.OrderStatusCompleted,
				"updated_at": nowUnix,
			})
		if claimRes.Error != nil {
			return claimRes.Error
		}
		if claimRes.RowsAffected == 0 {
			return nil // already opened or not in processing state (idempotent)
		}

		var order model.Order
		if err := lockForUpdate(tx).
			Where("trade_no = ?", strings.TrimSpace(tradeNo)).
			First(&order).Error; err != nil {
			return err
		}

		var user model.User
		if err := lockForUpdate(tx).First(&user, order.UserID).Error; err != nil {
			return err
		}
		if user.GroupID != nil {
			g := *user.GroupID
			oldGroupID = &g
		}
		userID = user.ID

		var plan model.Plan
		if err := tx.First(&plan, order.PlanID).Error; err != nil {
			return err
		}

		// Credit excess upgrade surplus back to user's balance atomically.
		var surplusCreditDelta int64
		if order.SurplusCredit != nil && *order.SurplusCredit > 0 {
			surplusCreditDelta = *order.SurplusCredit
		}

		// Mark offset orders as STATUS_DISCOUNTED (4).
		if len(order.SurplusOrderIDs) > 0 {
			if err := tx.Model(&model.Order{}).
				Where("id IN ? AND user_id = ?", []int64(order.SurplusOrderIDs), user.ID).
				Updates(map[string]any{
					"status":     model.OrderStatusDiscounted,
					"updated_at": nowUnix,
				}).Error; err != nil {
				return err
			}
		}

		// Track whether traffic was already reset during plan provisioning to prevent double-reset bug!
		didResetTraffic := false
		resetMeta := map[string]any{"trade_no": order.TradeNo, "order_type": order.Type}

		normPeriod := model.NormalizePeriodKey(order.Period)
		switch normPeriod {
		case model.PeriodResetTraffic:
			if s.trafficReset != nil {
				if _, err := s.trafficReset.PerformResetTx(ctx, tx, &user, &plan, model.ResetTypePurchase, model.ResetSourceOrder, resetMeta, now); err != nil {
					return err
				}
			} else {
				user.U, user.D = 0, 0
			}
			didResetTraffic = true

		case model.PeriodOnetime:
			user.PlanID = &plan.ID
			user.GroupID = plan.GroupID
			user.TransferEnable = plan.TransferEnableBytes()
			user.ExpiredAt = nil // permanent
			user.SpeedLimit = plan.SpeedLimit
			user.DeviceLimit = plan.DeviceLimit
			if s.trafficReset != nil {
				if _, err := s.trafficReset.PerformResetTx(ctx, tx, &user, &plan, model.ResetTypePurchase, model.ResetSourceOrder, resetMeta, now); err != nil {
					return err
				}
			} else {
				user.U, user.D = 0, 0
			}
			didResetTraffic = true

		default:
			months := PeriodMonths[normPeriod]
			if months <= 0 {
				months = 1
			}
			wasOnetime := user.PlanID != nil && user.ExpiredAt == nil

			baseTime := now
			if order.Type != model.OrderTypeUpgrade && user.ExpiredAt != nil && *user.ExpiredAt > nowUnix {
				baseTime = time.Unix(*user.ExpiredAt, 0).UTC()
			}
			newExp := addMonthsClamped(baseTime, months).Unix()

			user.PlanID = &plan.ID
			user.GroupID = plan.GroupID
			user.TransferEnable = plan.TransferEnableBytes()
			user.ExpiredAt = &newExp
			user.SpeedLimit = plan.SpeedLimit
			user.DeviceLimit = plan.DeviceLimit

			if wasOnetime || order.Type == model.OrderTypeNewPurchase {
				if s.trafficReset != nil {
					if _, err := s.trafficReset.PerformResetTx(ctx, tx, &user, &plan, model.ResetTypePurchase, model.ResetSourceOrder, resetMeta, now); err != nil {
						return err
					}
				} else {
					user.U, user.D = 0, 0
				}
				didResetTraffic = true
			}
		}

		// Order-event traffic reset hook (new_order_event_id / renew_order_event_id / change_order_event_id == 1).
		// BUG FIX: Guarded by !didResetTraffic so TYPE_NEW_PURCHASE + new_order_event_id=1 NEVER double-resets!
		if !didResetTraffic {
			shouldEventReset := false
			switch order.Type {
			case model.OrderTypeNewPurchase:
				shouldEventReset = s.settings.GetInt(ctx, "new_order_event_id", 0) == 1
			case model.OrderTypeRenewal:
				shouldEventReset = s.settings.GetInt(ctx, "renew_order_event_id", 0) == 1
			case model.OrderTypeUpgrade:
				shouldEventReset = s.settings.GetInt(ctx, "change_order_event_id", 0) == 1
			}
			if shouldEventReset {
				if s.trafficReset != nil {
					if _, err := s.trafficReset.PerformResetTx(ctx, tx, &user, &plan, model.ResetTypePurchase, model.ResetSourceOrder, resetMeta, now); err != nil {
						return err
					}
				} else {
					user.U, user.D = 0, 0
				}
				didResetTraffic = true
			}
		}

		// Always compute fresh next_reset_at after all plan & expiry mutations.
		if s.trafficReset != nil {
			user.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, &user, &plan, now)
		}

		userUpdates := map[string]any{
			"plan_id":         user.PlanID,
			"group_id":        user.GroupID,
			"transfer_enable": user.TransferEnable,
			"expired_at":      user.ExpiredAt,
			"speed_limit":     user.SpeedLimit,
			"device_limit":    user.DeviceLimit,
			"next_reset_at":   user.NextResetAt,
			"u":               user.U,
			"d":               user.D,
			"updated_at":      nowUnix,
		}
		if surplusCreditDelta > 0 {
			userUpdates["balance"] = gorm.Expr("balance + ?", surplusCreditDelta)
		}
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(userUpdates).Error; err != nil {
			return err
		}

		opened = true
		return nil
	})
	if err != nil {
		return err
	}

	if opened {
		s.nodeSync.NotifyUserDelta(ctx, userID, "update", oldGroupID)
	}
	return nil
}

// Cancel atomically cancels a pending order, refunds any balance_amount back to the user,
// and releases the consumed coupon limit_use back to the coupon pool.
func (s *OrderService) Cancel(ctx context.Context, tradeNo string, userID *int64) (int64, error) {
	var refunded int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := lockForUpdate(tx).Where("trade_no = ?", strings.TrimSpace(tradeNo))
		if userID != nil && *userID > 0 {
			q = q.Where("user_id = ?", *userID)
		}
		var order model.Order
		if err := q.First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("Order not found")
			}
			return err
		}
		if order.Status != model.OrderStatusPending {
			return ErrOrderStateInvalid("Only pending orders can be cancelled")
		}

		nowUnix := time.Now().Unix()
		// Atomically claim the cancellation so concurrent Cancel calls cannot double-refund balance or coupons.
		cancelRes := tx.Model(&model.Order{}).
			Where("id = ? AND status = ?", order.ID, model.OrderStatusPending).
			Updates(map[string]any{
				"status":     model.OrderStatusCancelled,
				"updated_at": nowUnix,
			})
		if cancelRes.Error != nil {
			return cancelRes.Error
		}
		if cancelRes.RowsAffected == 0 {
			return ErrOrderStateInvalid("Only pending orders can be cancelled")
		}

		// Refund deducted balance atomically.
		if order.BalanceAmount != nil && *order.BalanceAmount > 0 {
			refunded = *order.BalanceAmount
			if err := tx.Model(&model.User{}).Where("id = ?", order.UserID).Updates(map[string]any{
				"balance":    gorm.Expr("balance + ?", refunded),
				"updated_at": nowUnix,
			}).Error; err != nil {
				return err
			}
		}

		// Release coupon usage back atomically if coupon had a finite limit_use.
		if order.CouponID != nil && *order.CouponID > 0 {
			if err := tx.Model(&model.Coupon{}).
				Where("id = ? AND limit_use IS NOT NULL", *order.CouponID).
				UpdateColumn("limit_use", gorm.Expr("limit_use + 1")).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return refunded, err
}

// AssignManualOrder allows an administrator to manually assign an order to a user.
func (s *OrderService) AssignManualOrder(ctx context.Context, input AssignOrderInput) (*model.Order, error) {
	if input.TotalAmount < 0 {
		return nil, ErrValidation("Total amount cannot be negative", map[string]string{"total_amount": "must be >= 0"})
	}
	normPeriod := model.NormalizePeriodKey(input.Period)
	if normPeriod == "" {
		return nil, ErrValidation("Billing period is required", map[string]string{"period": "required"})
	}
	plan, err := s.plans.GetByID(ctx, input.PlanID)
	if err != nil {
		return nil, err
	}

	var user model.User
	if input.UserID > 0 {
		if err := s.db.WithContext(ctx).First(&user, input.UserID).Error; err != nil {
			return nil, ErrNotFound("User not found")
		}
	} else if strings.TrimSpace(input.Email) != "" {
		if err := s.db.WithContext(ctx).Where("LOWER(email) = ?", strings.ToLower(strings.TrimSpace(input.Email))).First(&user).Error; err != nil {
			return nil, ErrNotFound("User not found")
		}
	} else {
		return nil, ErrValidation("User email or ID is required", map[string]string{"email": "required"})
	}

	tradeNo, err := GenerateTradeNo()
	if err != nil {
		return nil, err
	}

	nowUnix := time.Now().Unix()
	orderType := model.OrderTypeNewPurchase
	hasActive := user.PlanID != nil && (user.ExpiredAt == nil || *user.ExpiredAt > nowUnix)
	switch {
	case normPeriod == model.PeriodResetTraffic:
		orderType = model.OrderTypeResetTraffic
	case hasActive && *user.PlanID != plan.ID:
		orderType = model.OrderTypeUpgrade
	case hasActive && *user.PlanID == plan.ID:
		orderType = model.OrderTypeRenewal
	}

	order := model.Order{
		UserID:      user.ID,
		PlanID:      plan.ID,
		Type:        orderType,
		Period:      normPeriod,
		TradeNo:     tradeNo,
		TotalAmount: input.TotalAmount,
		Status:      model.OrderStatusPending,
	}
	if err := s.db.WithContext(ctx).Create(&order).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// UpdateCommissionStatus updates an order's commission_status (0..3) from Operator Console.
func (s *OrderService) UpdateCommissionStatus(ctx context.Context, tradeNo string, status int) error {
	if status < model.CommissionStatusPending || status > model.CommissionStatusInvalid {
		return ErrInvalidInput("Invalid commission_status")
	}
	res := s.db.WithContext(ctx).Model(&model.Order{}).
		Where("trade_no = ?", strings.TrimSpace(tradeNo)).
		Updates(map[string]any{
			"commission_status": status,
			"updated_at":        time.Now().Unix(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Order not found")
	}
	return nil
}

// ProcessPendingCommissions runs the two-phase affiliate commission pipeline:
//  1. Auto-confirm (0 -> 1) completed orders older than confirmAge when commission_auto_check_enable=true.
//  2. Distribute (1 -> 2) across up to 3 inviter tiers, writing v2_commission_log and crediting balances.
func (s *OrderService) ProcessPendingCommissions(ctx context.Context, confirmAge time.Duration) (int, error) {
	if confirmAge <= 0 {
		confirmAge = 72 * time.Hour
	}
	nowUnix := time.Now().Unix()

	// Phase 1: Auto-confirm pending commissions after confirmation delay.
	if s.settings.GetBool(ctx, "commission_auto_check_enable", true) {
		cutoff := nowUnix - int64(confirmAge.Seconds())
		if err := s.db.WithContext(ctx).Model(&model.Order{}).
			Where("status = ? AND commission_status = ? AND commission_balance > 0 AND invite_user_id IS NOT NULL AND updated_at <= ?",
				model.OrderStatusCompleted, model.CommissionStatusPending, cutoff).
			Updates(map[string]any{
				"commission_status": model.CommissionStatusDistributing,
				"updated_at":        nowUnix,
			}).Error; err != nil {
			return 0, err
		}
	}

	// Phase 2: Pay out all orders in CommissionStatusDistributing (1).
	var orderIDs []int64
	if err := s.db.WithContext(ctx).Model(&model.Order{}).
		Where("status = ? AND commission_status = ? AND commission_balance > 0 AND invite_user_id IS NOT NULL",
			model.OrderStatusCompleted, model.CommissionStatusDistributing).
		Pluck("id", &orderIDs).Error; err != nil {
		return 0, err
	}

	multiTier := s.settings.GetBool(ctx, "commission_distribution_enable", false)
	withdrawClosed := s.settings.GetBool(ctx, "withdraw_close_enable", false)

	var tierPercents []float64
	if multiTier {
		tierPercents = []float64{
			s.settings.GetFloat64(ctx, "commission_distribution_l1", 100),
			s.settings.GetFloat64(ctx, "commission_distribution_l2", 0),
			s.settings.GetFloat64(ctx, "commission_distribution_l3", 0),
		}
	} else {
		tierPercents = []float64{100}
	}

	paidCount := 0
	for _, oid := range orderIDs {
		distributed := false
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Atomically claim the order for commission distribution to prevent concurrent double payout.
			claimRes := tx.Model(&model.Order{}).
				Where("id = ? AND status = ? AND commission_status = ?", oid, model.OrderStatusCompleted, model.CommissionStatusDistributing).
				Updates(map[string]any{
					"commission_status": model.CommissionStatusValid,
					"updated_at":        nowUnix,
				})
			if claimRes.Error != nil {
				return claimRes.Error
			}
			if claimRes.RowsAffected == 0 {
				return nil
			}

			var order model.Order
			if err := lockForUpdate(tx).First(&order, oid).Error; err != nil {
				return err
			}
			if order.InviteUserID == nil || order.CommissionBalance <= 0 {
				return tx.Model(&model.Order{}).Where("id = ?", order.ID).Update("commission_status", model.CommissionStatusInvalid).Error
			}

			var totalPaid int64
			curInviterID := order.InviteUserID
			visited := map[int64]bool{order.UserID: true}

			for _, pct := range tierPercents {
				if curInviterID == nil || *curInviterID <= 0 {
					break
				}
				if visited[*curInviterID] {
					break // guard against any corrupted cycles
				}
				visited[*curInviterID] = true

				var inviter model.User
				if err := lockForUpdate(tx).First(&inviter, *curInviterID).Error; err != nil {
					break
				}

				if pct > 0 {
					share := int64(math.Floor(float64(order.CommissionBalance) * (pct / 100.0)))
					if share > 0 {
						creditCol := "commission_balance"
						if withdrawClosed {
							creditCol = "balance"
						}
						if err := tx.Model(&model.User{}).Where("id = ?", inviter.ID).Updates(map[string]any{
							creditCol:    gorm.Expr(creditCol+" + ?", share),
							"updated_at": nowUnix,
						}).Error; err != nil {
							return err
						}
						logRow := model.CommissionLog{
							InviteUserID: inviter.ID,
							UserID:       order.UserID,
							TradeNo:      order.TradeNo,
							OrderAmount:  order.TotalAmount,
							GetAmount:    share,
						}
						if err := tx.Create(&logRow).Error; err != nil {
							return err
						}
						totalPaid += share
					}
				}
				curInviterID = inviter.InviteUserID
			}

			if err := tx.Model(&model.Order{}).Where("id = ?", order.ID).Updates(map[string]any{
				"actual_commission_balance": totalPaid,
				"updated_at":                nowUnix,
			}).Error; err != nil {
				return err
			}
			distributed = true
			return nil
		})
		if err == nil && distributed {
			paidCount++
		}
	}
	return paidCount, nil
}

// CancelExpiredOrders cancels all pending orders older than maxAge (default 2 hours),
// refunding any balance_amount and releasing coupons.
func (s *OrderService) CancelExpiredOrders(ctx context.Context, maxAge time.Duration) (int, error) {
	if maxAge <= 0 {
		maxAge = 2 * time.Hour
	}
	cutoff := time.Now().Unix() - int64(maxAge.Seconds())
	var tradeNos []string
	if err := s.db.WithContext(ctx).Model(&model.Order{}).
		Where("status = ? AND created_at <= ?", model.OrderStatusPending, cutoff).
		Pluck("trade_no", &tradeNos).Error; err != nil {
		return 0, err
	}
	cancelled := 0
	for _, tn := range tradeNos {
		if _, err := s.Cancel(ctx, tn, nil); err == nil {
			cancelled++
		}
	}
	return cancelled, nil
}

// OpenStuckProcessingOrders retries Open() on any orders left in STATUS_PROCESSING.
func (s *OrderService) OpenStuckProcessingOrders(ctx context.Context) (int, error) {
	var tradeNos []string
	if err := s.db.WithContext(ctx).Model(&model.Order{}).
		Where("status = ?", model.OrderStatusProcessing).
		Pluck("trade_no", &tradeNos).Error; err != nil {
		return 0, err
	}
	opened := 0
	for _, tn := range tradeNos {
		if err := s.Open(ctx, tn); err == nil {
			opened++
		}
	}
	return opened, nil
}

// List returns paginated orders for Operator Console with allowlisted filter/sort.
func (s *OrderService) List(ctx context.Context, params database.PageParams, commissionOnly bool) ([]model.Order, int64, error) {
	if commissionOnly {
		params.Filters = append(params.Filters, database.FilterRule{
			Field: "invite_user_id",
			Op:    "notnull",
		})
	}
	items, total, err := database.Paginate[model.Order](s.db.WithContext(ctx), params, OrderQueryConfig())
	if err != nil {
		return nil, 0, ErrInvalidInput(err.Error())
	}
	return items, total, nil
}

// ListForUser returns paginated orders owned by userID.
func (s *OrderService) ListForUser(ctx context.Context, userID int64, status *int, page, perPage int) ([]model.Order, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = database.DefaultPerPage
	}
	if perPage > database.DefaultMaxPerPage {
		perPage = database.DefaultMaxPerPage
	}
	q := s.db.WithContext(ctx).Model(&model.Order{}).Where("user_id = ?", userID)
	if status != nil {
		q = q.Where("status = ?", *status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.Order
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// GetByTradeNo fetches an order by trade_no, optionally verifying ownership by userID.
func (s *OrderService) GetByTradeNo(ctx context.Context, tradeNo string, userID *int64) (*model.Order, error) {
	q := s.db.WithContext(ctx).Where("trade_no = ?", strings.TrimSpace(tradeNo))
	if userID != nil && *userID > 0 {
		q = q.Where("user_id = ?", *userID)
	}
	var order model.Order
	if err := q.First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Order not found")
		}
		return nil, err
	}
	return &order, nil
}

// GetDetail returns an enriched OrderDetailDTO (by tradeNo or numeric ID).
func (s *OrderService) GetDetail(ctx context.Context, id *int64, tradeNo string, userID *int64) (*OrderDetailDTO, error) {
	q := s.db.WithContext(ctx)
	if id != nil && *id > 0 {
		q = q.Where("id = ?", *id)
	} else {
		q = q.Where("trade_no = ?", strings.TrimSpace(tradeNo))
	}
	if userID != nil && *userID > 0 {
		q = q.Where("user_id = ?", *userID)
	}
	var order model.Order
	if err := q.First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Order not found")
		}
		return nil, err
	}

	dto := &OrderDetailDTO{Order: order}
	if planDTO, err := s.plans.GetDTOByID(ctx, order.PlanID, false); err == nil {
		dto.Plan = planDTO
	}
	if order.PaymentID != nil && *order.PaymentID > 0 {
		if gw, err := s.payments.GetByID(ctx, *order.PaymentID); err == nil {
			dto.Gateway = &payment.GatewayPublicDTO{
				ID:                 gw.ID,
				Name:               gw.Name,
				Driver:             gw.Payment,
				Icon:               gw.Icon,
				HandlingFeeFixed:   gw.HandlingFeeFixed,
				HandlingFeePercent: gw.HandlingFeePercent,
			}
		}
	}
	var user model.User
	if err := s.db.WithContext(ctx).Select("email").First(&user, order.UserID).Error; err == nil {
		dto.UserEmail = user.Email
	}
	if len(order.SurplusOrderIDs) > 0 {
		var surplus []model.Order
		_ = s.db.WithContext(ctx).
			Where("id IN ? AND user_id = ?", []int64(order.SurplusOrderIDs), order.UserID).
			Find(&surplus).Error
		dto.SurplusOrders = surplus
	}
	return dto, nil
}

func (s *OrderService) calcUpgradeSurplusTx(ctx context.Context, tx *gorm.DB, user *model.User, now time.Time) (int64, model.Int64Slice, error) {
	if user.PlanID == nil {
		return 0, nil, nil
	}
	var oldPlan model.Plan
	if err := tx.First(&oldPlan, *user.PlanID).Error; err != nil {
		return 0, nil, nil
	}

	var completed []model.Order
	if err := tx.Where("user_id = ? AND status = ? AND period <> ?",
		user.ID, model.OrderStatusCompleted, model.PeriodResetTraffic).
		Order("id ASC").
		Find(&completed).Error; err != nil {
		return 0, nil, err
	}
	if len(completed) == 0 {
		return 0, nil, nil
	}

	ids := make(model.Int64Slice, 0, len(completed))
	for _, o := range completed {
		ids = append(ids, o.ID)
	}

	// Case A: One-time plan (expired_at == nil) -> pro-rate by remaining traffic ratio.
	if user.ExpiredAt == nil {
		var latestOnetime *model.Order
		for i := len(completed) - 1; i >= 0; i-- {
			if model.NormalizePeriodKey(completed[i].Period) == model.PeriodOnetime {
				latestOnetime = &completed[i]
				break
			}
		}
		if latestOnetime == nil || user.TransferEnable <= 0 {
			return 0, nil, nil
		}
		paidTotal := latestOnetime.TotalAmount + ptrInt64Val(latestOnetime.BalanceAmount)
		remBytes := user.RemainingTraffic()
		if paidTotal <= 0 || remBytes <= 0 {
			return 0, nil, nil
		}
		ratio := float64(remBytes) / float64(user.TransferEnable)
		if ratio > 1 {
			ratio = 1
		}
		return int64(math.Floor(float64(paidTotal) * ratio)), ids, nil
	}

	// Case B: Periodic plan -> pro-rate by remaining cycle ratio (and optionally traffic ratio).
	var (
		orderAmountSum int64
		orderMonthSum  int
		firstOrderAt   int64
	)
	for _, o := range completed {
		months := PeriodMonths[model.NormalizePeriodKey(o.Period)]
		if months <= 0 {
			continue
		}
		netPaid := o.TotalAmount + ptrInt64Val(o.BalanceAmount) + ptrInt64Val(o.SurplusAmount) - ptrInt64Val(o.SurplusCredit)
		if netPaid > 0 {
			orderAmountSum += netPaid
		}
		orderMonthSum += months
		if firstOrderAt == 0 || o.CreatedAt < firstOrderAt {
			firstOrderAt = o.CreatedAt
		}
	}
	if orderAmountSum <= 0 || orderMonthSum <= 0 || firstOrderAt <= 0 {
		return 0, nil, nil
	}

	nowUnix := now.Unix()
	cycleEnd := addMonthsClamped(time.Unix(firstOrderAt, 0).UTC(), orderMonthSum).Unix()
	// Also respect user's actual expired_at if longer/shorter.
	if *user.ExpiredAt > 0 && *user.ExpiredAt < cycleEnd {
		cycleEnd = *user.ExpiredAt
	}
	totalSpan := cycleEnd - firstOrderAt
	if totalSpan <= 0 || cycleEnd <= nowUnix {
		return 0, nil, nil
	}

	cycleRatio := float64(cycleEnd-nowUnix) / float64(totalSpan)
	if cycleRatio < 0 {
		cycleRatio = 0
	}
	if cycleRatio > 1 {
		cycleRatio = 1
	}

	ratio := cycleRatio
	if s.settings.GetInt(ctx, "change_order_event_id", 0) == 1 && oldPlan.TransferEnableBytes() > 0 {
		totalQuota := float64(oldPlan.TransferEnableBytes()) * float64(orderMonthSum)
		used := float64(user.U + user.D)
		trafficRatio := (totalQuota - used) / totalQuota
		if trafficRatio < 0 {
			trafficRatio = 0
		}
		if trafficRatio > 1 {
			trafficRatio = 1
		}
		if trafficRatio < ratio {
			ratio = trafficRatio
		}
	}

	surplus := int64(math.Floor(float64(orderAmountSum) * ratio))
	if surplus < 0 {
		surplus = 0
	}
	return surplus, ids, nil
}

func (s *OrderService) calcOrderCommissionTx(ctx context.Context, tx *gorm.DB, user *model.User, payable int64) (*int64, int64, error) {
	if payable <= 0 || user.InviteUserID == nil || *user.InviteUserID <= 0 {
		return nil, 0, nil
	}
	var inviter model.User
	if err := tx.First(&inviter, *user.InviteUserID).Error; err != nil {
		return nil, 0, nil
	}

	firstTimeOnly := false
	switch inviter.CommissionType {
	case model.CommissionTypeOnetime:
		firstTimeOnly = true
	case model.CommissionTypePeriod:
		firstTimeOnly = false
	default:
		firstTimeOnly = s.settings.GetBool(ctx, "commission_first_time_enable", true)
	}

	if firstTimeOnly {
		var prevPaid int64
		if err := tx.Model(&model.Order{}).
			Where("user_id = ? AND status = ? AND total_amount > 0", user.ID, model.OrderStatusCompleted).
			Count(&prevPaid).Error; err != nil {
			return nil, 0, err
		}
		if prevPaid > 0 {
			return nil, 0, nil
		}
	}

	rate := s.settings.GetInt(ctx, "invite_commission", 10)
	if inviter.CommissionRate != nil && *inviter.CommissionRate >= 0 {
		rate = *inviter.CommissionRate
	}
	if rate <= 0 {
		return nil, 0, nil
	}

	invID := inviter.ID
	commission := payable * int64(rate) / 100
	return &invID, commission, nil
}

// GenerateTradeNo builds a unique 25-char numeric trade number matching Xboard's format.
func GenerateTradeNo() (string, error) {
	now := time.Now().UTC()
	micro := now.Nanosecond() / 1000
	n, err := rand.Int(rand.Reader, big.NewInt(90000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%06d%05d", now.Format("20060102150405"), micro, 10000+n.Int64()), nil
}

func ptrInt64Val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// sanitizeCheckoutReturnURL prevents Open Redirect / javascript: injection in gateway return_url.
// Allows safe single-slash local paths or HTTP(S) URLs matching baseNotify's origin, and honors routes.portal_prefix.
func sanitizeCheckoutReturnURL(raw, baseNotify, portalPrefix, tradeNo string) string {
	prefix := strings.TrimRight(strings.TrimSpace(portalPrefix), "/")
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	fallback := strings.TrimRight(baseNotify, "/") + prefix + "/orders/" + tradeNo
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	if safePath, err := ValidateLocalRedirect(s); err == nil && safePath != "" {
		return strings.TrimRight(baseNotify, "/") + safePath
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f || s[i] == '\\' {
			return fallback
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fallback
	}
	base, err := url.Parse(strings.TrimSpace(baseNotify))
	if err != nil || base.Host == "" {
		return fallback
	}
	if !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return fallback
	}
	return s
}
