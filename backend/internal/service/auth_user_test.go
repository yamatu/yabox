package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

func TestAuthBcrypt2yLegacyAutoRehashOTPAndRecoveryRevokesSessions(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	// 1. Legacy md5salt user -> SignIn succeeds & transparently auto-rehashes to bcrypt!
	salt := "s1234"
	sum := md5.Sum([]byte("legacyPass123" + salt))
	legacyHash := hex.EncodeToString(sum[:])
	algo := crypto.AlgoMD5Salt
	tok, _ := crypto.GenerateSubToken()
	legacyUser := &model.User{
		Email:        "legacy@example.com",
		Password:     legacyHash,
		PasswordAlgo: &algo,
		PasswordSalt: &salt,
		UUID:         crypto.GenerateUUID(),
		Token:        tok,
	}
	if err := db.Create(legacyUser).Error; err != nil {
		t.Fatalf("seed legacy user: %v", err)
	}

	res1, err := c.Auth.SignIn(ctx, SignInInput{Email: "LEGACY@EXAMPLE.COM", Password: "legacyPass123", ClientIP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("SignIn legacy user failed: %v", err)
	}
	if res1.AccessToken == "" {
		t.Fatalf("expected access token")
	}

	var reloaded model.User
	if err := db.First(&reloaded, legacyUser.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if reloaded.PasswordAlgo != nil || reloaded.PasswordSalt != nil {
		t.Fatalf("expected legacy algo/salt cleared after auto-rehash, got algo=%v salt=%v", reloaded.PasswordAlgo, reloaded.PasswordSalt)
	}
	if !strings.HasPrefix(reloaded.Password, "$2a$") && !strings.HasPrefix(reloaded.Password, "$2b$") {
		t.Fatalf("expected bcrypt hash after auto-rehash, got %q", reloaded.Password)
	}

	// 2. PHP Laravel $2y$ bcrypt hash verification.
	rawBcrypt, _ := bcrypt.GenerateFromPassword([]byte("laravelSecret99"), bcrypt.DefaultCost)
	phpHash := "$2y$" + string(rawBcrypt[4:])
	tok2, _ := crypto.GenerateSubToken()
	phpUser := &model.User{
		Email:    "php2y@example.com",
		Password: phpHash,
		UUID:     crypto.GenerateUUID(),
		Token:    tok2,
	}
	if err := db.Create(phpUser).Error; err != nil {
		t.Fatalf("seed $2y$ user: %v", err)
	}
	if _, err := c.Auth.SignIn(ctx, SignInInput{Email: "php2y@example.com", Password: "laravelSecret99"}); err != nil {
		t.Fatalf("SignIn $2y$ user failed: %v", err)
	}

	// 3. Create a second active session on legacyUser, then run SendOTP + RecoverPassword -> ALL sessions MUST be revoked!
	if _, err := c.Auth.SignIn(ctx, SignInInput{Email: "legacy@example.com", Password: "legacyPass123"}); err != nil {
		t.Fatalf("second SignIn failed: %v", err)
	}
	sessions, err := c.Auth.ListSessions(ctx, legacyUser.ID, res1.TokenID)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("expected 2 active sessions before recovery, got %d (err=%v)", len(sessions), err)
	}

	if _, err := c.Auth.SendOTP(ctx, SendOTPInput{Email: "legacy@example.com", Purpose: "recover"}); err != nil {
		t.Fatalf("SendOTP failed: %v", err)
	}
	otp, ok, _ := c.Cache.Get(ctx, "EMAIL_VERIFY_CODE_legacy@example.com")
	if !ok || len(otp) != 6 {
		t.Fatalf("expected 6-digit OTP cached, got %q", otp)
	}

	if err := c.Auth.RecoverPassword(ctx, RecoverInput{
		Email:       "legacy@example.com",
		OTPCode:     otp,
		NewPassword: "brandNewPassword123",
	}); err != nil {
		t.Fatalf("RecoverPassword failed: %v", err)
	}

	sessionsAfter, err := c.Auth.ListSessions(ctx, legacyUser.ID, 0)
	if err != nil {
		t.Fatalf("ListSessions after recovery: %v", err)
	}
	if len(sessionsAfter) != 0 {
		t.Fatalf("CRITICAL SECURITY FAILURE: expected 0 sessions after password recovery, got %d", len(sessionsAfter))
	}

	// Verify old password fails and new password works.
	if _, err := c.Auth.SignIn(ctx, SignInInput{Email: "legacy@example.com", Password: "legacyPass123"}); err == nil {
		t.Fatalf("expected old password to fail after recovery")
	}
	resNew, err := c.Auth.SignIn(ctx, SignInInput{Email: "legacy@example.com", Password: "brandNewPassword123"})
	if err != nil {
		t.Fatalf("expected new password to succeed: %v", err)
	}

	// 4. Telegram Login Widget HMAC verification (fresh vs stale).
	_ = c.Setting.SaveBatch(ctx, map[string]any{
		"telegram_bot_enable": true,
		"telegram_bot_token":  "123456:TEST_BOT_TOKEN",
	})
	tgID := int64(88990011)
	db.Model(&model.User{}).Where("id = ?", legacyUser.ID).Update("telegram_id", tgID)
	tgPayload := TelegramAuthPayload{
		ID:        tgID,
		FirstName: "Alice",
		Username:  "alice_tg",
		AuthDate:  time.Now().Unix(),
	}
	tgPayload.Hash = ComputeTelegramLoginHash("123456:TEST_BOT_TOKEN", tgPayload)
	if _, err := c.Auth.TelegramLogin(ctx, tgPayload, "127.0.0.1", "test"); err != nil {
		t.Fatalf("TelegramLogin valid failed: %v", err)
	}
	tgPayload.AuthDate = time.Now().Unix() - 600 // stale > 300s
	tgPayload.Hash = ComputeTelegramLoginHash("123456:TEST_BOT_TOKEN", tgPayload)
	if _, err := c.Auth.TelegramLogin(ctx, tgPayload, "127.0.0.1", "test"); err == nil {
		t.Fatalf("expected stale TelegramLogin auth_date > 300s to be rejected")
	}

	// 5. ChangePassword revokes OTHER sessions while keeping current session.
	if err := c.Auth.ChangePassword(ctx, legacyUser.ID, resNew.TokenID, "brandNewPassword123", "changedPass456"); err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}
	remSessions, _ := c.Auth.ListSessions(ctx, legacyUser.ID, resNew.TokenID)
	if len(remSessions) != 1 || remSessions[0].ID != resNew.TokenID {
		t.Fatalf("expected only current session kept after ChangePassword, got %+v", remSessions)
	}
}

func TestSettingsRedactionCacheInvalidationAndMailNoPasswordLeak(t *testing.T) {
	c, _, mm, _ := newTestEnv(t)
	ctx := context.Background()

	if err := c.Setting.SaveBatch(ctx, map[string]any{
		"app_name":           "AcmeCloud",
		"email_host":         "smtp.example.com",
		"email_port":         587,
		"email_username":     "noreply@example.com",
		"email_password":     "ULTRA_SECRET_SMTP_PASS",
		"telegram_bot_token": "999:SUPER_SECRET_TG",
	}); err != nil {
		t.Fatalf("SaveBatch failed: %v", err)
	}

	// Redacted admin read must NEVER return email_password or telegram_bot_token!
	emailGrp, err := c.Setting.GetGroup(ctx, "email", true)
	if err != nil {
		t.Fatalf("GetGroup email: %v", err)
	}
	if emailGrp["email_password"] != "" || emailGrp["has_email_password"] != true {
		t.Fatalf("expected redacted email_password, got %+v", emailGrp)
	}

	// Saving blank/sentinel secret must NOT overwrite stored secret.
	if err := c.Setting.SaveBatch(ctx, map[string]any{
		"email_password": redactedSecretSentinel,
		"app_name":       "AcmeCloudV2",
	}); err != nil {
		t.Fatalf("SaveBatch preserve secret: %v", err)
	}
	if got := c.Setting.GetString(ctx, "email_password", ""); got != "ULTRA_SECRET_SMTP_PASS" {
		t.Fatalf("expected stored secret preserved, got %q", got)
	}
	if got := c.Setting.GetString(ctx, "app_name", ""); got != "AcmeCloudV2" {
		t.Fatalf("expected cache invalidated immediately, got %q", got)
	}

	// MailTemplate SendTestMail must scrub SMTP password from errors and MailLog!
	mm.failErr = errors.New("535 auth failed for password ULTRA_SECRET_SMTP_PASS")
	res, err := c.MailTemplate.SendTestMail(ctx, "admin@example.com", MailTemplateNotify)
	if err != nil {
		t.Fatalf("SendTestMail returned unexpected top-level err: %v", err)
	}
	if res.Sent || strings.Contains(res.Error, "ULTRA_SECRET_SMTP_PASS") {
		t.Fatalf("CRITICAL SECURITY FAILURE: SMTP password leaked in TestMailResult: %+v", res)
	}
}

func TestUserInviterCyclePlanForceUpdateContentAndPluginCache(t *testing.T) {
	c, db, _, ns := newTestEnv(t)
	ctx := context.Background()

	u1 := seedUser(t, db, "u1@example.com", "pass12345")
	u2 := seedUser(t, db, "u2@example.com", "pass12345")
	u3 := seedUser(t, db, "u3@example.com", "pass12345")

	// Chain: u2 invited by u1, u3 invited by u2 -> setting u1's inviter to u3 MUST fail (cycle)!
	if err := c.User.SetInviter(ctx, u2.ID, &u1.ID); err != nil {
		t.Fatalf("u2->u1 failed: %v", err)
	}
	if err := c.User.SetInviter(ctx, u3.ID, &u2.ID); err != nil {
		t.Fatalf("u3->u2 failed: %v", err)
	}
	if err := c.User.SetInviter(ctx, u1.ID, &u3.ID); err == nil {
		t.Fatalf("expected cycle detection to reject u1->u3")
	}

	// Non-allowlisted filter field must be rejected by UserService.List!
	if _, _, err := c.User.List(ctx, database.PageParams{
		Page: 1, PerPage: 10,
		Filters: []database.FilterRule{{Field: "password", Op: "eq", Value: "x"}},
	}); err == nil {
		t.Fatalf("expected non-allowlisted column 'password' to be rejected")
	}

	// Plan ForceUpdateUsers propagates group & transfer and fires node sync.
	plan := seedPlan(t, db, "Pro", 2, 200, map[string]int64{model.PeriodMonthly: 2000})
	db.Model(&model.User{}).Where("id = ?", u1.ID).Update("plan_id", plan.ID)
	updated, err := c.Plan.ForceUpdateUsers(ctx, plan.ID)
	if err != nil || updated != 1 {
		t.Fatalf("ForceUpdateUsers failed: updated=%d err=%v", updated, err)
	}
	if len(ns.events) == 0 {
		t.Fatalf("expected node sync delta event after ForceUpdateUsers")
	}

	// Content Knowledge Base access-tag filtering & variable rendering.
	exp := time.Now().Add(24 * time.Hour).Unix()
	u1.PlanID = &plan.ID
	u1.ExpiredAt = &exp
	rawDoc := "Site: {{site_name}} <!--access start-->Secret: {{subscribe_url}}<!--access end-->"
	activeOut := c.Content.RenderKnowledgeBody(ctx, rawDoc, u1)
	if !strings.Contains(activeOut, u1.Token) || !strings.Contains(activeOut, "Secret:") {
		t.Fatalf("expected active user to see access block & subscribe_url, got %q", activeOut)
	}
	inactiveOut := c.Content.RenderKnowledgeBody(ctx, rawDoc, u2)
	if strings.Contains(inactiveOut, "Secret:") {
		t.Fatalf("expected inactive user NOT to see access block, got %q", inactiveOut)
	}

	// PluginExt cache invalidation on SaveConfig.
	if err := c.PluginExt.EnsureDefaults(ctx); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}
	if _, err := c.PluginExt.GetConfig(ctx, "telegram"); err != nil {
		t.Fatalf("GetConfig telegram: %v", err)
	}
	if err := c.PluginExt.SaveConfig(ctx, "telegram", map[string]any{"notify_order_paid": "false"}); err != nil {
		t.Fatalf("SaveConfig telegram: %v", err)
	}
	cfgAfter, err := c.PluginExt.GetConfig(ctx, "telegram")
	if err != nil || cfgAfter.Config["notify_order_paid"] != "false" {
		t.Fatalf("expected updated plugin config immediately (cache invalidated), got %+v", cfgAfter)
	}
}
