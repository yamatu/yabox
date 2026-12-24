package service

import (
	"context"
	"testing"
	"time"

	"yabox/internal/model"
)

func TestOrderDiscountClampSurplusCancelRefundNoDoubleResetAnd3TierCommission(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	// 1. Coupon + VIP discount stacking MUST clamp to [0, subtotal] (total_amount >= 0)!
	planBasic := seedPlan(t, db, "Basic", 1, 100, map[string]int64{model.PeriodMonthly: 1000})
	planPro := seedPlan(t, db, "Pro", 2, 300, map[string]int64{model.PeriodMonthly: 3000})

	buyer := seedUser(t, db, "buyer@example.com", "pass12345")
	vipDisc := 50 // 50% VIP discount
	db.Model(&model.User{}).Where("id = ?", buyer.ID).Update("discount", vipDisc)

	limitUse := 2
	nowUnix := time.Now().Unix()
	coupon, err := c.Coupon.Save(ctx, SaveCouponInput{
		Code:      "HUGE80",
		Name:      "80% Off",
		Type:      model.CouponTypePercent,
		Value:     80, // 80% + 50% VIP = 130% -> MUST clamp to 100% (total_amount == 0)!
		Show:      true,
		LimitUse:  &limitUse,
		StartedAt: nowUnix - 60,
		EndedAt:   nowUnix + 3600,
	})
	if err != nil {
		t.Fatalf("Save coupon: %v", err)
	}

	// Enable new_order_event_id=1 to verify NO double traffic reset on TYPE_NEW_PURCHASE!
	_ = c.Setting.Set(ctx, "new_order_event_id", 1)

	orderFree, err := c.Order.CreateOrder(ctx, buyer.ID, planBasic.ID, model.PeriodMonthly, coupon.Code)
	if err != nil {
		t.Fatalf("CreateOrder clamped failed: %v", err)
	}
	if orderFree.TotalAmount != 0 {
		t.Fatalf("expected clamped TotalAmount=0, got %d", orderFree.TotalAmount)
	}
	if orderFree.Status != model.OrderStatusCompleted {
		t.Fatalf("expected 0-cent order auto-opened to Completed, got status=%d", orderFree.Status)
	}

	// Verify NO double traffic reset occurred (must be exactly 1 TrafficResetLog row!).
	var resetLogs []model.TrafficResetLog
	db.Where("user_id = ?", buyer.ID).Find(&resetLogs)
	if len(resetLogs) != 1 {
		t.Fatalf("BUG REGRESSION: expected exactly 1 traffic reset log (no double reset on new_order_event_id=1), got %d", len(resetLogs))
	}

	// 2. Balance deduction + Cancel refunds balance AND releases coupon limit_use!
	userCancel := seedUser(t, db, "cancel@example.com", "pass12345")
	db.Model(&model.User{}).Where("id = ?", userCancel.ID).Update("balance", int64(400))

	limit2 := 1
	coupon2, _ := c.Coupon.Save(ctx, SaveCouponInput{
		Code:      "FLAT200",
		Name:      "2 Yuan Off",
		Type:      model.CouponTypeFixed,
		Value:     200,
		Show:      true,
		LimitUse:  &limit2,
		StartedAt: nowUnix - 60,
		EndedAt:   nowUnix + 3600,
	})
	// 1000 base - 200 coupon = 800; minus 400 balance = 400 remaining (Pending).
	pendingOrd, err := c.Order.CreateOrder(ctx, userCancel.ID, planBasic.ID, model.PeriodMonthly, coupon2.Code)
	if err != nil {
		t.Fatalf("CreateOrder pending failed: %v", err)
	}
	if pendingOrd.Status != model.OrderStatusPending || pendingOrd.TotalAmount != 400 || ptrInt64Val(pendingOrd.BalanceAmount) != 400 {
		t.Fatalf("unexpected pending order amounts: %+v", pendingOrd)
	}
	var cAfterUse model.Coupon
	db.First(&cAfterUse, coupon2.ID)
	if *cAfterUse.LimitUse != 0 {
		t.Fatalf("expected coupon limit_use decremented to 0, got %d", *cAfterUse.LimitUse)
	}

	refunded, err := c.Order.Cancel(ctx, pendingOrd.TradeNo, &userCancel.ID)
	if err != nil {
		t.Fatalf("Cancel order failed: %v", err)
	}
	if refunded != 400 {
		t.Fatalf("expected 400 balance refunded, got %d", refunded)
	}
	var userCancelReloaded model.User
	db.First(&userCancelReloaded, userCancel.ID)
	if userCancelReloaded.Balance != 400 {
		t.Fatalf("expected user balance restored to 400, got %d", userCancelReloaded.Balance)
	}
	db.First(&cAfterUse, coupon2.ID)
	if *cAfterUse.LimitUse != 1 {
		t.Fatalf("expected coupon limit_use released back to 1 on cancel, got %d", *cAfterUse.LimitUse)
	}

	// 3. Upgrade surplus calculation: pay for Basic (1000), immediately upgrade to Pro (3000) -> surplus ~ 1000 deducted!
	upUser := seedUser(t, db, "upgrade@example.com", "pass12345")
	ord1, err := c.Order.CreateOrder(ctx, upUser.ID, planBasic.ID, model.PeriodMonthly, "")
	if err != nil {
		t.Fatalf("CreateOrder basic failed: %v", err)
	}
	if err := c.Order.Paid(ctx, ord1.TradeNo, "cb_basic_1"); err != nil {
		t.Fatalf("Paid basic failed: %v", err)
	}
	ordUp, err := c.Order.CreateOrder(ctx, upUser.ID, planPro.ID, model.PeriodMonthly, "")
	if err != nil {
		t.Fatalf("CreateOrder upgrade failed: %v", err)
	}
	if ordUp.Type != model.OrderTypeUpgrade {
		t.Fatalf("expected OrderTypeUpgrade, got %d", ordUp.Type)
	}
	if ptrInt64Val(ordUp.SurplusAmount) <= 900 || ordUp.TotalAmount >= 2100 {
		t.Fatalf("expected ~1000 surplus deducted from 3000 Pro plan, got surplus=%v total=%d", ordUp.SurplusAmount, ordUp.TotalAmount)
	}
	if err := c.Order.Paid(ctx, ordUp.TradeNo, "cb_up_1"); err != nil {
		t.Fatalf("Paid upgrade failed: %v", err)
	}
	var oldOrdReloaded model.Order
	db.First(&oldOrdReloaded, ord1.ID)
	if oldOrdReloaded.Status != model.OrderStatusDiscounted {
		t.Fatalf("expected superseded order marked OrderStatusDiscounted (4), got %d", oldOrdReloaded.Status)
	}

	// 4. 3-tier affiliate commission distribution (L1=50%, L2=30%, L3=20%).
	_ = c.Setting.SaveBatch(ctx, map[string]any{
		"invite_commission":              20, // 20% of order total
		"commission_distribution_enable": true,
		"commission_distribution_l1":     50,
		"commission_distribution_l2":     30,
		"commission_distribution_l3":     20,
		"commission_auto_check_enable":   true,
	})
	inv3 := seedUser(t, db, "l3@example.com", "pass12345")
	inv2 := seedUser(t, db, "l2@example.com", "pass12345")
	inv1 := seedUser(t, db, "l1@example.com", "pass12345")
	commBuyer := seedUser(t, db, "commbuyer@example.com", "pass12345")
	db.Model(&model.User{}).Where("id = ?", inv2.ID).Update("invite_user_id", inv3.ID)
	db.Model(&model.User{}).Where("id = ?", inv1.ID).Update("invite_user_id", inv2.ID)
	db.Model(&model.User{}).Where("id = ?", commBuyer.ID).Update("invite_user_id", inv1.ID)

	ordComm, err := c.Order.CreateOrder(ctx, commBuyer.ID, planPro.ID, model.PeriodMonthly, "")
	if err != nil {
		t.Fatalf("CreateOrder commission buyer: %v", err)
	}
	// 20% of 3000 = 600 cents commission pool.
	if ordComm.CommissionBalance != 600 {
		t.Fatalf("expected CommissionBalance=600, got %d", ordComm.CommissionBalance)
	}
	if err := c.Order.Paid(ctx, ordComm.TradeNo, "cb_comm_1"); err != nil {
		t.Fatalf("Paid comm order: %v", err)
	}
	// Backdate updated_at by 4 days so auto-confirm (72h) promotes 0->1->2.
	db.Model(&model.Order{}).Where("id = ?", ordComm.ID).Update("updated_at", time.Now().Add(-96*time.Hour).Unix())
	paidCnt, err := c.Order.ProcessPendingCommissions(ctx, 72*time.Hour)
	if err != nil || paidCnt != 1 {
		t.Fatalf("ProcessPendingCommissions failed: cnt=%d err=%v", paidCnt, err)
	}

	var r1, r2, r3 model.User
	db.First(&r1, inv1.ID)
	db.First(&r2, inv2.ID)
	db.First(&r3, inv3.ID)
	if r1.CommissionBalance != 300 || r2.CommissionBalance != 180 || r3.CommissionBalance != 120 {
		t.Fatalf("expected 3-tier splits 300/180/120, got %d/%d/%d", r1.CommissionBalance, r2.CommissionBalance, r3.CommissionBalance)
	}
}

func TestGiftCardFestivalWhitelistMysteryBoxSingleRedeemAndPIIHygiene(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	// 1. Festival Bonus Whitelist Unit Check: MUST scale whitelisted quantities ONLY, NEVER plan_id or invite_reward_rate!
	scaled := ApplyFestivalBonus(map[string]any{
		"balance":            1000,
		"transfer_enable":    1024,
		"expire_days":        10,
		"device_limit":       2,
		"plan_validity_days": 30,
		"plan_id":            7,
		"invite_reward_rate": 0.2,
	}, 1.5)
	if mapInt64(scaled, "balance") != 1500 || mapInt64(scaled, "plan_validity_days") != 45 {
		t.Fatalf("expected whitelisted keys scaled by 1.5x, got %+v", scaled)
	}
	if mapInt64(scaled, "plan_id") != 7 {
		t.Fatalf("CRITICAL BUG REGRESSION: plan_id was corrupted by festival_bonus: %+v", scaled["plan_id"])
	}
	if mapFloat64(scaled, "invite_reward_rate") != 0.2 {
		t.Fatalf("CRITICAL BUG REGRESSION: invite_reward_rate was corrupted by festival_bonus: %+v", scaled["invite_reward_rate"])
	}

	// 2. Plan Gift Card + Active Festival Bonus + Single-Redeem Lock!
	plan := seedPlan(t, db, "GiftPlan", 1, 50, map[string]int64{model.PeriodMonthly: 1000})
	admin := seedUser(t, db, "admin@example.com", "pass12345")
	inviter := seedUser(t, db, "inviter@example.com", "pass12345")
	redeemer := seedUser(t, db, "redeemer@example.com", "pass12345")
	db.Model(&model.User{}).Where("id = ?", redeemer.ID).Update("invite_user_id", inviter.ID)

	nowUnix := time.Now().Unix()
	planTpl, err := c.GiftCard.SaveTemplate(ctx, admin.ID, SaveGiftCardTemplateInput{
		Name:   "Holiday Plan Card",
		Type:   model.GiftCardTypePlan,
		Status: true,
		Rewards: map[string]any{
			"plan_id":            plan.ID,
			"plan_validity_days": 10,
			"balance":            1000,
			"invite_reward_rate": 0.2,
		},
		SpecialConfig: map[string]any{
			"start_time":     nowUnix - 3600,
			"end_time":       nowUnix + 3600,
			"festival_bonus": 2.0,
		},
	})
	if err != nil {
		t.Fatalf("SaveTemplate plan card: %v", err)
	}
	_, codes, err := c.GiftCard.GenerateCodes(ctx, GenerateGiftCardCodesInput{
		TemplateID: planTpl.ID,
		Count:      1,
		Prefix:     "HOLI",
		MaxUsage:   1,
	})
	if err != nil || len(codes) != 1 {
		t.Fatalf("GenerateCodes: %v", err)
	}

	res, err := c.GiftCard.Redeem(ctx, redeemer.ID, codes[0].Code, "127.0.0.1", "test-agent")
	if err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if res.MultiplierApplied != 2.0 || mapInt64(res.RewardsGiven, "balance") != 2000 || mapInt64(res.RewardsGiven, "plan_id") != plan.ID {
		t.Fatalf("unexpected festival plan redeem result: %+v", res)
	}

	// Second redeem of the SAME single-use code MUST fail!
	if _, err := c.GiftCard.Redeem(ctx, redeemer.ID, codes[0].Code, "127.0.0.1", "test-agent"); err == nil {
		t.Fatalf("expected second redemption of single-use gift card code to fail")
	}

	// Verify inviter received 20% of 2000 = 400 cents (invite_reward_rate was NOT corrupted to 0.4!).
	var invReloaded model.User
	db.First(&invReloaded, inviter.ID)
	if invReloaded.Balance != 400 {
		t.Fatalf("expected inviter balance=400 (0.2 * 2000), got %d", invReloaded.Balance)
	}

	// Verify PII-safe ListCodes returns only BoundUser{ID, Email}.
	listedCodes, _, err := c.GiftCard.ListCodes(ctx, &planTpl.ID, "", nil, 1, 10)
	if err != nil || len(listedCodes) != 1 || listedCodes[0].BoundUser == nil || listedCodes[0].BoundUser.Email != redeemer.Email {
		t.Fatalf("expected PII-safe BoundUser{id,email}, got %+v (err=%v)", listedCodes, err)
	}

	// 3. Mystery Box weighted draw.
	mysteryTpl, err := c.GiftCard.SaveTemplate(ctx, admin.ID, SaveGiftCardTemplateInput{
		Name:   "Mystery Box",
		Type:   model.GiftCardTypeMystery,
		Status: true,
		Rewards: map[string]any{
			"random_rewards": []any{
				map[string]any{"weight": 70, "balance": 500},
				map[string]any{"weight": 30, "balance": 2000},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveTemplate mystery: %v", err)
	}
	_, mCodes, err := c.GiftCard.GenerateCodes(ctx, GenerateGiftCardCodesInput{TemplateID: mysteryTpl.ID, Count: 1, MaxUsage: 1})
	if err != nil {
		t.Fatalf("GenerateCodes mystery: %v", err)
	}
	mRes, err := c.GiftCard.Redeem(ctx, inviter.ID, mCodes[0].Code, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Redeem mystery failed: %v", err)
	}
	gotBal := mapInt64(mRes.RewardsGiven, "balance")
	if gotBal != 500 && gotBal != 2000 {
		t.Fatalf("expected Mystery Box balance 500 or 2000, got %d", gotBal)
	}
}
