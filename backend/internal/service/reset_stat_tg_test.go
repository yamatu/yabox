package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"yabox/internal/model"
)

func TestTrafficResetMonthEndClampingAndMetadataPersistence(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()
	c.TrafficReset.SetLocation(time.UTC)

	// 1. Jan 31 -> Feb 28 (non-leap year 2025) and Feb 29 (leap year 2024)!
	monthlyMethod := model.ResetMethodMonthly
	planMonthly := &model.Plan{ID: 1, ResetTrafficMethod: &monthlyMethod}

	// Non-leap year: expired_at on May 31, 2025 12:00:00 UTC; current time = Jan 31, 2025 13:00:00 UTC
	exp2025 := time.Date(2025, time.May, 31, 12, 0, 0, 0, time.UTC).Unix()
	nowJan31NonLeap := time.Date(2025, time.January, 31, 13, 0, 0, 0, time.UTC)
	u2025 := &model.User{PlanID: &planMonthly.ID, ExpiredAt: &exp2025}

	next2025 := c.TrafficReset.CalcNextResetAt(ctx, u2025, planMonthly, nowJan31NonLeap)
	if next2025 == nil {
		t.Fatalf("expected next reset for 2025")
	}
	got2025 := time.Unix(*next2025, 0).UTC()
	want2025 := time.Date(2025, time.February, 28, 12, 0, 0, 0, time.UTC)
	if !got2025.Equal(want2025) {
		t.Fatalf("non-leap month-end clamping failed: got %s, want %s", got2025, want2025)
	}

	// Leap year: expired_at on May 31, 2024 12:00:00 UTC; current time = Jan 31, 2024 13:00:00 UTC
	exp2024 := time.Date(2024, time.May, 31, 12, 0, 0, 0, time.UTC).Unix()
	nowJan31Leap := time.Date(2024, time.January, 31, 13, 0, 0, 0, time.UTC)
	u2024 := &model.User{PlanID: &planMonthly.ID, ExpiredAt: &exp2024}

	next2024 := c.TrafficReset.CalcNextResetAt(ctx, u2024, planMonthly, nowJan31Leap)
	if next2024 == nil {
		t.Fatalf("expected next reset for 2024")
	}
	got2024 := time.Unix(*next2024, 0).UTC()
	want2024 := time.Date(2024, time.February, 29, 12, 0, 0, 0, time.UTC)
	if !got2024.Equal(want2024) {
		t.Fatalf("leap-year month-end clamping failed: got %s, want %s", got2024, want2024)
	}

	// 2. Yearly anniversary Feb 29 (2024) -> Feb 28 (2025) clamping.
	yearlyMethod := model.ResetMethodYearly
	planYearly := &model.Plan{ID: 2, ResetTrafficMethod: &yearlyMethod}
	exp2028 := time.Date(2028, time.February, 29, 8, 30, 0, 0, time.UTC).Unix()
	nowMid2024 := time.Date(2024, time.March, 1, 0, 0, 0, 0, time.UTC)
	uYearly := &model.User{PlanID: &planYearly.ID, ExpiredAt: &exp2028}
	nextY := c.TrafficReset.CalcNextResetAt(ctx, uYearly, planYearly, nowMid2024)
	if nextY == nil {
		t.Fatalf("expected yearly reset")
	}
	gotY := time.Unix(*nextY, 0).UTC()
	wantY := time.Date(2025, time.February, 28, 8, 30, 0, 0, time.UTC)
	if !gotY.Equal(wantY) {
		t.Fatalf("yearly leap clamping failed: got %s, want %s", gotY, wantY)
	}

	// 3. ManualResetUser MUST persist metadata (reason & admin_id)!
	plan := seedPlan(t, db, "Std", 1, 100, map[string]int64{model.PeriodMonthly: 1000})
	u := seedUser(t, db, "resetme@example.com", "pass12345")
	futureExp := time.Now().Add(30 * 24 * time.Hour).Unix()
	db.Model(&model.User{}).Where("id = ?", u.ID).Updates(map[string]any{
		"plan_id": plan.ID, "u": int64(5000), "d": int64(7000), "expired_at": futureExp,
	})

	logRow, err := c.TrafficReset.ManualResetUser(ctx, u.ID, 99, "VIP goodwill reset")
	if err != nil {
		t.Fatalf("ManualResetUser failed: %v", err)
	}
	if logRow.OldTotal != 12000 || logRow.NewTotal != 0 {
		t.Fatalf("expected OldTotal=12000 NewTotal=0, got %+v", logRow)
	}
	var reloadedLog model.TrafficResetLog
	db.First(&reloadedLog, logRow.ID)
	if reloadedLog.Metadata == nil || reloadedLog.Metadata["reason"] != "VIP goodwill reset" {
		t.Fatalf("BUG REGRESSION: manual reset metadata was not persisted: %+v", reloadedLog.Metadata)
	}

	// Verify FlexibleTime WHERE comparisons in ListResetLogs and ResetStats work cleanly with DB timezone.
	nowUnix := time.Now().Unix()
	start := nowUnix - 60
	end := nowUnix + 60
	filteredLogs, total, err := c.TrafficReset.ListResetLogs(ctx, ResetLogFilter{
		UserID: &u.ID, StartTime: &start, EndTime: &end, Page: 1, PerPage: 10,
	})
	if err != nil || total != 1 || len(filteredLogs) != 1 {
		t.Fatalf("ListResetLogs date filter failed: total=%d len=%d err=%v", total, len(filteredLogs), err)
	}
	stats, err := c.TrafficReset.ResetStats(ctx)
	if err != nil || stats.TotalResets != 1 || stats.TodayResets != 1 || stats.MonthResets != 1 {
		t.Fatalf("ResetStats unexpected result: %+v (err=%v)", stats, err)
	}
}

func TestTelegramTicketReplyRejectsNonAdminAndAllowsAdmin(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	// Mock Telegram Bot API server so SendMessage succeeds cleanly.
	tgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer tgServer.Close()

	c.Telegram.SetHTTPClient(tgServer.Client(), tgServer.URL)
	_ = c.Setting.SaveBatch(ctx, map[string]any{
		"telegram_bot_enable": true,
		"telegram_bot_token":  "777:TG_TEST_TOKEN",
	})

	ticketOwner := seedUser(t, db, "owner@example.com", "pass12345")
	regularAttacker := seedUser(t, db, "attacker@example.com", "pass12345")
	adminUser := seedUser(t, db, "admin@example.com", "pass12345")

	attackerTG := int64(111111)
	adminTG := int64(222222)
	db.Model(&model.User{}).Where("id = ?", regularAttacker.ID).Update("telegram_id", attackerTG)
	db.Model(&model.User{}).Where("id = ?", adminUser.ID).Updates(map[string]any{"telegram_id": adminTG, "is_admin": true})

	ticket, err := c.Ticket.Create(ctx, ticketOwner.ID, "Need help", model.TicketLevelMedium, "Please assist")
	if err != nil {
		t.Fatalf("Ticket.Create failed: %v", err)
	}

	// 1. Regular user replying to a ticket alert via Telegram MUST BE REJECTED!
	attackerUpdate := &TelegramUpdate{
		Message: &TelegramMessage{
			From: &TelegramUser{ID: attackerTG},
			Chat: TelegramChat{ID: attackerTG, Type: "private"},
			Text: "Fake admin reply from regular user!",
			ReplyToMessage: &TelegramMessage{
				Text: "📮 Ticket #1\nSubject: Need help",
			},
		},
	}
	if err := c.Telegram.HandleWebhook(ctx, attackerUpdate); err == nil {
		t.Fatalf("CRITICAL SECURITY FAILURE: non-admin Telegram user was allowed to reply to ticket!")
	}
	var msgCount int64
	db.Model(&model.TicketMessage{}).Where("ticket_id = ?", ticket.ID).Count(&msgCount)
	if msgCount != 1 {
		t.Fatalf("expected ticket message count still 1 after rejected attacker reply, got %d", msgCount)
	}

	// 2. Admin replying to the ticket alert MUST succeed!
	adminUpdate := &TelegramUpdate{
		Message: &TelegramMessage{
			From: &TelegramUser{ID: adminTG},
			Chat: TelegramChat{ID: adminTG, Type: "private"},
			Text: "Official admin resolution",
			ReplyToMessage: &TelegramMessage{
				Text: "📮 Ticket #1\nSubject: Need help",
			},
		},
	}
	if err := c.Telegram.HandleWebhook(ctx, adminUpdate); err != nil {
		t.Fatalf("admin Telegram ticket reply failed: %v", err)
	}
	detail, err := c.Ticket.GetDetail(ctx, ticket.ID, nil)
	if err != nil || len(detail.Messages) != 2 || detail.ReplyStatus != model.TicketReplyReplied {
		t.Fatalf("expected 2 messages and ReplyStatus=1 after admin reply, got %+v (err=%v)", detail, err)
	}
}

func TestStatDateWindowFilteredServerAndUserTrafficRank(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	u := seedUser(t, db, "heavy@example.com", "pass12345")
	srv := &model.Server{
		Type: model.ProtocolVLESS, Name: "Tokyo-1", Rate: 1.0, Host: "jp.example.com", Port: "443", ServerPort: 443,
	}
	if err := db.Create(srv).Error; err != nil {
		t.Fatalf("create server: %v", err)
	}

	oldDay := time.Now().AddDate(0, 0, -20).Unix()
	today := time.Now().Unix()

	// Insert huge historical traffic 20 days ago, and small traffic today.
	_ = db.Create(&model.StatServer{ServerID: srv.ID, ServerType: srv.Type, U: 999999999, D: 999999999, RecordType: "d", RecordAt: oldDay}).Error
	_ = db.Create(&model.StatServer{ServerID: srv.ID, ServerType: srv.Type, U: 1000, D: 2000, RecordType: "d", RecordAt: today}).Error

	_ = db.Create(&model.StatUser{UserID: u.ID, ServerRate: 1.0, U: 888888888, D: 888888888, RecordType: "d", RecordAt: oldDay}).Error
	_ = db.Create(&model.StatUser{UserID: u.ID, ServerRate: 1.0, U: 300, D: 700, RecordType: "d", RecordAt: today}).Error

	// Query strictly within last 24 hours: MUST return ONLY today's traffic (3000 for server, 1000 for user)!
	srvRank, err := c.Stat.GetServerTrafficRank(ctx, today-3600, today+3600, 10)
	if err != nil || len(srvRank) != 1 || srvRank[0].Total != 3000 {
		t.Fatalf("BUG REGRESSION: server traffic rank did not filter sum by date window: %+v (err=%v)", srvRank, err)
	}
	userRank, err := c.Stat.GetUserTrafficRank(ctx, today-3600, today+3600, 10)
	if err != nil || len(userRank) != 1 || userRank[0].Total != 1000 {
		t.Fatalf("user traffic rank did not filter sum by date window: %+v (err=%v)", userRank, err)
	}

	// Daily v2_stat rollup check
	rollup, err := c.Stat.RollupDailyStats(ctx, time.Now().UTC())
	if err != nil || rollup.TransferUsedTotal != "3000" {
		t.Fatalf("RollupDailyStats unexpected result: %+v (err=%v)", rollup, err)
	}
}

func TestSignUpMagicLinkTicketWaitReplyInviteAndTelegramCommands(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	// 1. Plan Save with CapacityLimit=nil (unlimited) vs 1 (enforced).
	trialPlan, err := c.Plan.Save(ctx, SavePlanInput{
		Name: "Trial", TransferGB: 10, Prices: map[string]int64{model.PeriodMonthly: 500},
		Sell: true, Show: true, Renew: true, CapacityLimit: nil,
	})
	if err != nil || trialPlan.CapacityLimit != nil {
		t.Fatalf("expected CapacityLimit=nil persisted as SQL NULL, got %+v (err=%v)", trialPlan, err)
	}

	// 2. SignUp with Gmail alias check, whitelist, OTP, invite code, and trial plan!
	inviter := seedUser(t, db, "ref@gmail.com", "pass12345")
	invCode, err := c.Invite.CreateCode(ctx, inviter.ID)
	if err != nil {
		t.Fatalf("CreateCode: %v", err)
	}
	_ = c.Invite.RecordVisit(ctx, invCode.Code)

	_ = c.Setting.SaveBatch(ctx, map[string]any{
		"email_gmail_limit_enable": true,
		"email_whitelist_enable":   true,
		"email_whitelist_suffix":   []string{"gmail.com"},
		"email_verify":             true,
		"invite_force":             true,
		"try_out_plan_id":          trialPlan.ID,
		"try_out_hour":             2,
		"login_with_mail_link_enable": true,
	})

	// Reject Gmail '+' alias
	if _, err := c.Auth.SignUp(ctx, SignUpInput{Email: "alice+tag@gmail.com", Password: "password123", InviteCode: invCode.Code}); err == nil {
		t.Fatalf("expected Gmail '+' alias rejected")
	}
	// Reject non-whitelisted domain
	if _, err := c.Auth.SignUp(ctx, SignUpInput{Email: "alice@other.org", Password: "password123", InviteCode: invCode.Code}); err == nil {
		t.Fatalf("expected non-whitelisted domain rejected")
	}

	// Send OTP and complete valid SignUp
	if _, err := c.Auth.SendOTP(ctx, SendOTPInput{Email: "alice@gmail.com", Purpose: "signup"}); err != nil {
		t.Fatalf("SendOTP signup: %v", err)
	}
	otp, _, _ := c.Cache.Get(ctx, "EMAIL_VERIFY_CODE_alice@gmail.com")
	authRes, err := c.Auth.SignUp(ctx, SignUpInput{
		Email: "alice@gmail.com", Password: "password123", InviteCode: invCode.Code, OTPCode: otp, ClientIP: "10.0.0.1",
	})
	if err != nil {
		t.Fatalf("SignUp valid failed: %v", err)
	}
	signedUser, _ := c.User.GetByID(ctx, authRes.UserID)
	if signedUser.PlanID == nil || *signedUser.PlanID != trialPlan.ID || signedUser.InviteUserID == nil || *signedUser.InviteUserID != inviter.ID {
		t.Fatalf("expected trial plan & inviter assigned on signup, got %+v", signedUser)
	}

	// 3. Magic link + ExchangeTempToken rejects banned user!
	if err := c.Auth.SendMagicLink(ctx, "alice@gmail.com", "/dashboard", "https://panel.example.com"); err != nil {
		t.Fatalf("SendMagicLink: %v", err)
	}
	ql, err := c.Auth.CreateQuickLoginURL(ctx, signedUser.ID, authRes.TokenID, "/dashboard", "https://panel.example.com")
	if err != nil || ql.Code == "" {
		t.Fatalf("CreateQuickLoginURL: %v", err)
	}
	// Ban user before redeeming temp token -> MUST fail!
	_ = c.User.Ban(ctx, signedUser.ID, true)
	if _, err := c.Auth.ExchangeTempToken(ctx, ql.Code, "127.0.0.1", "ua"); err == nil {
		t.Fatalf("expected ExchangeTempToken to reject banned user")
	}
	_ = c.User.Ban(ctx, signedUser.ID, false)

	// 4. Ticket wait-reply rule + AutoCloseInactive.
	_ = c.Setting.Set(ctx, "ticket_must_wait_reply", true)
	tkt, err := c.Ticket.Create(ctx, signedUser.ID, "Question", model.TicketLevelLow, "First msg")
	if err != nil {
		t.Fatalf("Ticket.Create: %v", err)
	}
	if err := c.Ticket.ReplyByUser(ctx, signedUser.ID, tkt.ID, "Second msg before admin"); err == nil {
		t.Fatalf("expected ticket_must_wait_reply to block consecutive user message")
	}
	if err := c.Ticket.ReplyByAdmin(ctx, inviter.ID, tkt.ID, "Admin reply"); err != nil {
		t.Fatalf("ReplyByAdmin: %v", err)
	}
	db.Model(&model.Ticket{}).Where("id = ?", tkt.ID).Update("updated_at", time.Now().Add(-30*time.Hour).Unix())
	closedCnt, err := c.Ticket.AutoCloseInactive(ctx, 24*time.Hour)
	if err != nil || closedCnt != 1 {
		t.Fatalf("expected 1 inactive ticket auto-closed, got %d (err=%v)", closedCnt, err)
	}

	// 5. Invite commission transfer & withdraw ticket.
	db.Model(&model.User{}).Where("id = ?", inviter.ID).Update("commission_balance", int64(20000))
	bals, err := c.Invite.TransferToBalance(ctx, inviter.ID, 5000)
	if err != nil || bals.Balance != 5000 || bals.CommissionBalance != 15000 {
		t.Fatalf("TransferToBalance failed: %+v (err=%v)", bals, err)
	}
	withdrawCaseID, err := c.Invite.RequestWithdraw(ctx, inviter.ID, "USDT", "TRC20_ADDR_123")
	if err != nil || withdrawCaseID <= 0 {
		t.Fatalf("RequestWithdraw failed: id=%d err=%v", withdrawCaseID, err)
	}

	// 6. Telegram /bind, /traffic, chat_join_request gate, and webhook secret verification.
	var tgCalls []string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tgCalls = append(tgCalls, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer tgSrv.Close()
	c.Telegram.SetHTTPClient(tgSrv.Client(), tgSrv.URL)
	_ = c.Setting.SaveBatch(ctx, map[string]any{"telegram_bot_enable": true, "telegram_bot_token": "888:BOT_TOK"})

	if !c.Telegram.VerifyWebhookSecret(ctx, c.Telegram.WebhookSecret(ctx)) {
		t.Fatalf("expected HMAC webhook secret to verify")
	}
	if c.Telegram.VerifyWebhookSecret(ctx, "wrong-secret") {
		t.Fatalf("expected wrong webhook secret rejected")
	}

	// /bind via subscribe URL
	bindUpdate := &TelegramUpdate{
		Message: &TelegramMessage{
			From: &TelegramUser{ID: 555666},
			Chat: TelegramChat{ID: 555666, Type: "private"},
			Text: "/bind https://panel.example.com/feed/" + signedUser.Token,
		},
	}
	if err := c.Telegram.HandleWebhook(ctx, bindUpdate); err != nil {
		t.Fatalf("Telegram /bind failed: %v", err)
	}
	rebound, _ := c.User.GetByID(ctx, signedUser.ID)
	if rebound.TelegramID == nil || *rebound.TelegramID != 555666 {
		t.Fatalf("expected user bound to telegram_id 555666, got %v", rebound.TelegramID)
	}

	// chat_join_request for active user -> approveChatJoinRequest; for unbound user -> declineChatJoinRequest!
	_ = c.Telegram.HandleWebhook(ctx, &TelegramUpdate{
		ChatJoinRequest: &TelegramChatJoinRequest{Chat: TelegramChat{ID: -1001}, From: TelegramUser{ID: 555666}},
	})
	_ = c.Telegram.HandleWebhook(ctx, &TelegramUpdate{
		ChatJoinRequest: &TelegramChatJoinRequest{Chat: TelegramChat{ID: -1001}, From: TelegramUser{ID: 999999}},
	})
	foundApprove, foundDecline := false, false
	for _, p := range tgCalls {
		if len(p) >= 22 && p[len(p)-22:] == "approveChatJoinRequest" {
			foundApprove = true
		}
		if len(p) >= 22 && p[len(p)-22:] == "declineChatJoinRequest" {
			foundDecline = true
		}
	}
	if !foundApprove || !foundDecline {
		t.Fatalf("expected both approveChatJoinRequest and declineChatJoinRequest called, got %+v", tgCalls)
	}
}
