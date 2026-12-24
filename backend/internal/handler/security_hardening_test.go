package handler_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/migrate"
	"yabox/internal/model"
	"yabox/internal/payment"
	"yabox/internal/stealth"
	"yabox/pkg/crypto"
	"yabox/pkg/mailer"
)

// helper to seed a user and sign in (returns user row, access token, session cookie).
func (e *testEnv) seedUserAndLogin(email, password string, isAdmin, isStaff bool) (*model.User, string, *http.Cookie) {
	e.t.Helper()
	hash, err := crypto.HashPassword(password)
	if err != nil {
		e.t.Fatalf("HashPassword: %v", err)
	}
	subTok, _ := crypto.GenerateSubToken()
	zeroExp := int64(0)
	u := model.User{
		Email:         email,
		Password:      hash,
		UUID:          crypto.GenerateUUID(),
		Token:         subTok,
		IsAdmin:       isAdmin,
		IsStaff:       isStaff,
		RemindExpire:  true,
		RemindTraffic: true,
		ExpiredAt:     &zeroExp,
	}
	if err := e.db.Create(&u).Error; err != nil {
		e.t.Fatalf("create user %s: %v", email, err)
	}
	w, body := e.doJSON(http.MethodPost, e.cfg.Routes.APIPrefix+"/session/signin", "", map[string]any{
		"email":    email,
		"password": password,
	})
	if w.Code != http.StatusOK {
		e.t.Fatalf("signin %s failed: %d %s", email, w.Code, w.Body.String())
	}
	data := mustMap(e.t, body["data"])
	var cookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == e.cfg.Auth.CookieName {
			cookie = ck
			break
		}
	}
	return &u, data["access_token"].(string), cookie
}

// 1. IDOR / BOLA across both Portal ({api}/me/*) and ClientV1 ({client_prefix}/api/v1/user/*)
func TestSecurity_IDOR_BOLA_PortalAndClientV1(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
	})
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	v1 := "/c8x2/api/v1"

	adminTok := env.createAdmin("admin-idor@example.com", "AdminPass123!")
	userA, tokA, _ := env.seedUserAndLogin("usera-idor@example.com", "UserAPass123!", false, false)
	_, tokB, _ := env.seedUserAndLogin("userb-idor@example.com", "UserBPass123!", false, false)

	// Create group + plan
	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "IDOR-Group"})
	mustOK(t, w, body, "create group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"name": "IDOR-Plan", "group_id": groupID, "transfer_enable": 100, "show": true, "sell": true, "renew": true,
		"prices": map[string]any{"monthly": 1500},
	})
	mustOK(t, w, body, "create plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	// User A creates an order, a ticket, a gift card redemption, and holds a session
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", tokA, map[string]any{"plan_id": planID, "period": "monthly"})
	mustOK(t, w, body, "userA order")
	tradeNoA := mustMap(t, body["data"])["trade_no"].(string)

	w, body = env.doJSON(http.MethodPost, api+"/me/cases", tokA, map[string]any{"subject": "Private Case", "level": 1, "message": "secret"})
	mustOK(t, w, body, "userA ticket")
	caseID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodGet, api+"/me/sessions", tokA, nil)
	mustOK(t, w, body, "userA sessions")
	sessionsA := body["data"].([]any)
	sessionIDA := uint64(mustMap(t, sessionsA[0])["id"].(float64))

	// Create and redeem a gift card as User A
	w, body = env.doJSON(http.MethodPost, console+"/cards/templates", adminTok, map[string]any{
		"name": "IDOR-GC", "type": 1, "status": true, "rewards": map[string]any{"balance": 500},
	})
	mustOK(t, w, body, "gc tpl")
	tplID := int64(mustMap(t, body["data"])["id"].(float64))
	w, body = env.doJSON(http.MethodPost, console+"/cards/codes/generate", adminTok, map[string]any{"template_id": tplID, "count": 1})
	mustOK(t, w, body, "gc gen")
	codes := mustMap(t, body["data"])["codes"].([]any)
	gcCode := codes[0].(string)
	w, body = env.doJSON(http.MethodPost, api+"/me/cards/redeem", tokA, map[string]any{"code": gcCode})
	mustOK(t, w, body, "userA redeem gc")
	w, body = env.doJSON(http.MethodGet, api+"/me/cards/history", tokA, nil)
	mustOK(t, w, body, "userA gc history")
	usageIDA := int64(mustMap(t, body["data"].([]any)[0])["id"].(float64))

	// User B attempts IDOR across Portal APIs
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, api + "/me/orders/" + tradeNoA, nil},
		{http.MethodGet, api + "/me/orders/" + tradeNoA + "/state", nil},
		{http.MethodPost, api + "/me/orders/" + tradeNoA + "/cancel", nil},
		{http.MethodGet, fmt.Sprintf("%s/me/cases/%d", api, caseID), nil},
		{http.MethodPost, fmt.Sprintf("%s/me/cases/%d/messages", api, caseID), map[string]any{"message": "hijack"}},
		{http.MethodPost, fmt.Sprintf("%s/me/cases/%d/close", api, caseID), nil},
		{http.MethodDelete, fmt.Sprintf("%s/me/sessions/%d", api, sessionIDA), nil},
		{http.MethodGet, fmt.Sprintf("%s/me/cards/history/%d", api, usageIDA), nil},
	} {
		respW, _ := env.doJSON(tc.method, tc.path, tokB, tc.body)
		if respW.Code != http.StatusNotFound && respW.Code != http.StatusForbidden {
			t.Fatalf("IDOR FAILURE on %s %s: expected 404/403, got %d (%s)", tc.method, tc.path, respW.Code, respW.Body.String())
		}
	}

	// User B attempts IDOR across ClientV1 APIs
	v1Req := func(method, path string, payload any) *httptest.ResponseRecorder {
		var r io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			r = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("Authorization", "Bearer "+tokB)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, v1 + "/user/order/detail?trade_no=" + tradeNoA, nil},
		{http.MethodGet, v1 + "/user/order/check?trade_no=" + tradeNoA, nil},
		{http.MethodPost, v1 + "/user/order/cancel", map[string]any{"trade_no": tradeNoA}},
		{http.MethodGet, fmt.Sprintf("%s/user/ticket/fetch?id=%d", v1, caseID), nil},
		{http.MethodPost, v1 + "/user/ticket/reply", map[string]any{"id": caseID, "message": "hijack"}},
		{http.MethodPost, v1 + "/user/ticket/close", map[string]any{"id": caseID}},
		{http.MethodPost, v1 + "/user/removeActiveSession", map[string]any{"session_id": sessionIDA}},
	} {
		rec := v1Req(tc.method, tc.path, tc.body)
		if rec.Code == http.StatusOK {
			t.Fatalf("ClientV1 IDOR FAILURE on %s %s: expected denial, got 200 (%s)", tc.method, tc.path, rec.Body.String())
		}
	}

	// Confirm User A's session still works after User B's revoke attempt
	w, _ = env.doJSON(http.MethodGet, api+"/me/profile", tokA, nil)
	if w.Code != http.StatusOK || userA.ID == 0 {
		t.Fatalf("User A session unexpectedly revoked: %d", w.Code)
	}
}

// 2. Staff vs Admin Privilege Escalation & Self-Lockout Prevention
func TestSecurity_StaffVsAdmin_RBAC_AndSelfLockout(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix

	admin, adminTok, _ := env.seedUserAndLogin("admin-rbac@example.com", "AdminPass123!", true, true)
	staff, staffTok, _ := env.seedUserAndLogin("staff-only@example.com", "StaffPass123!", false, true)

	// Baseline neutral 404 for unknown route
	baseline404 := env.doRaw(http.MethodGet, "/definitely-not-a-route", nil)

	// Staff-only MUST NOT reach ANY console endpoint (returns byte-for-byte 404 mask)
	sensitiveEndpoints := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, console + "/users", nil},
		{http.MethodPost, console + "/users", map[string]any{"email": "pwn@example.com"}},
		{http.MethodPut, fmt.Sprintf("%s/users/%d", console, staff.ID), map[string]any{"is_admin": true}},
		{http.MethodPut, fmt.Sprintf("%s/users/%d", console, admin.ID), map[string]any{"password": "HackedPassword123!"}},
		{http.MethodGet, console + "/settings", nil},
		{http.MethodPut, console + "/settings", map[string]any{"app_name": "Pwned"}},
		{http.MethodGet, console + "/gateways", nil},
		{http.MethodPost, console + "/migration/inspect", map[string]any{"driver": "sqlite", "dsn": "/etc/passwd"}},
		{http.MethodPut, console + "/migration/bridge", map[string]any{"node_bridge_enabled": true}},
	}
	for _, tc := range sensitiveEndpoints {
		w, _ := env.doJSON(tc.method, tc.path, staffTok, tc.body)
		if w.Code != http.StatusNotFound || w.Body.String() != baseline404.Body.String() {
			t.Fatalf("STAFF ESCALATION LEAK on %s %s: expected neutral 404, got %d %q", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Verify RequireAdminOnly middleware directly blocks staff even when behind StaffOrAdminAuth
	authMW, err := middleware.NewAuthMiddleware(env.db, env.cfg, stealth.NewResponder(env.cfg))
	if err != nil {
		t.Fatalf("NewAuthMiddleware: %v", err)
	}
	mini := gin.New()
	mini.GET("/admin-only", authMW.StaffOrAdminAuth(), authMW.RequireAdminOnly(), func(c *gin.Context) {
		c.String(http.StatusOK, "secret")
	})
	reqStaff := httptest.NewRequest(http.MethodGet, "/admin-only", nil)
	reqStaff.Header.Set(env.cfg.Auth.HeaderName, staffTok)
	wStaff := httptest.NewRecorder()
	mini.ServeHTTP(wStaff, reqStaff)
	if wStaff.Code != http.StatusNotFound {
		t.Fatalf("RequireAdminOnly failed to block staff: got %d", wStaff.Code)
	}
	reqAdmin := httptest.NewRequest(http.MethodGet, "/admin-only", nil)
	reqAdmin.Header.Set(env.cfg.Auth.HeaderName, adminTok)
	wAdmin := httptest.NewRecorder()
	mini.ServeHTTP(wAdmin, reqAdmin)
	if wAdmin.Code != http.StatusOK {
		t.Fatalf("RequireAdminOnly unexpectedly blocked admin: got %d", wAdmin.Code)
	}

	// Admin cannot self-demote, self-ban, self-delete, or batch-ban self
	w, _ := env.doJSON(http.MethodPut, fmt.Sprintf("%s/users/%d", console, admin.ID), adminTok, map[string]any{"is_admin": false})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on admin self-demote, got %d", w.Code)
	}
	w, _ = env.doJSON(http.MethodPut, fmt.Sprintf("%s/users/%d", console, admin.ID), adminTok, map[string]any{"banned": true})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on admin self-ban, got %d", w.Code)
	}
	w, _ = env.doJSON(http.MethodDelete, fmt.Sprintf("%s/users/%d", console, admin.ID), adminTok, nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on admin self-delete, got %d", w.Code)
	}
	w, _ = env.doJSON(http.MethodPost, console+"/users/batch-ban", adminTok, map[string]any{"ids": []int64{admin.ID}, "banned": true})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on admin self batch-ban, got %d", w.Code)
	}
}

// 3. Open Redirect rejection across MagicLink, Handoff, Exchange, Impersonate, ClientV1, and Checkout returnURL
func TestSecurity_OpenRedirectRejection(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
	})
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	v1 := "/c8x2/api/v1"

	_ = env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"login_with_mail_link_enable": true,
		"app_url":                     "https://panel.example.com:7001",
	})

	_, adminTok, _ := env.seedUserAndLogin("admin-redir@example.com", "AdminPass123!", true, true)
	user, userTok, _ := env.seedUserAndLogin("user-redir@example.com", "UserPass123!", false, false)

	maliciousRedirects := []string{
		"//evil.com",
		`/\evil.com`,
		"https://evil.com/phish",
		"http://evil.com/phish",
		"javascript:alert(1)",
		"///evil.com",
		"/ok\r\nLocation: https://evil.com",
		"evil.com/dashboard",
	}

	for _, bad := range maliciousRedirects {
		if w, _ := env.doJSON(http.MethodPost, api+"/session/magic-link", "", map[string]any{"email": user.Email, "redirect": bad}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("magic-link accepted open redirect %q: status=%d body=%s", bad, w.Code, w.Body.String())
		}
		if w, _ := env.doJSON(http.MethodPost, api+"/session/handoff", userTok, map[string]any{"redirect": bad}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("session/handoff accepted open redirect %q: status=%d", bad, w.Code)
		}
		if w, _ := env.doJSON(http.MethodPost, api+"/me/handoff", userTok, map[string]any{"redirect": bad}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("me/handoff accepted open redirect %q: status=%d", bad, w.Code)
		}
		if w, _ := env.doJSON(http.MethodPost, fmt.Sprintf("%s/users/%d/impersonate", console, user.ID), adminTok, map[string]any{"redirect": bad}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("impersonate accepted open redirect %q: status=%d", bad, w.Code)
		}
		q := url.Values{}
		q.Set("code", "dummy")
		q.Set("redirect", bad)
		if w := env.doRaw(http.MethodGet, api+"/session/exchange?"+q.Encode(), nil); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("exchange accepted open redirect %q: status=%d", bad, w.Code)
		}

		// ClientV1 getQuickLoginUrl & token2Login
		b, _ := json.Marshal(map[string]any{"redirect": bad})
		req := httptest.NewRequest(http.MethodPost, v1+"/user/getQuickLoginUrl", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+userTok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("clientV1 getQuickLoginUrl accepted open redirect %q: %s", bad, rec.Body.String())
		}

		req2 := httptest.NewRequest(http.MethodPost, v1+"/passport/auth/token2Login", bytes.NewReader(b))
		req2.Header.Set("Content-Type", "application/json")
		rec2 := httptest.NewRecorder()
		env.router.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusUnprocessableEntity {
			t.Fatalf("clientV1 token2Login accepted open redirect %q: got %d", bad, rec2.Code)
		}
	}

	// Valid single-leading-slash relative path MUST succeed
	w, body := env.doJSON(http.MethodPost, api+"/me/handoff", userTok, map[string]any{"redirect": "/dashboard?tab=billing"})
	mustOK(t, w, body, "valid local handoff redirect")
	handoffURL := mustMap(t, body["data"])["url"].(string)
	if !strings.HasPrefix(handoffURL, "https://panel.example.com:7001/auth/exchange?") {
		t.Fatalf("unexpected handoff URL: %s", handoffURL)
	}
}

// 4. Atomic Single-Use Token & OTP TOCTOU Race Protection
func TestSecurity_SingleUseTokenAtomicRace(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	_, userTok, _ := env.seedUserAndLogin("race-tok@example.com", "UserPass123!", false, false)

	w, body := env.doJSON(http.MethodPost, api+"/me/handoff", userTok, map[string]any{"redirect": "/dashboard"})
	mustOK(t, w, body, "handoff")
	u, err := url.Parse(mustMap(t, body["data"])["url"].(string))
	if err != nil {
		t.Fatalf("parse handoff url: %v", err)
	}
	code := u.Query().Get("code")

	const workers = 12
	var okCount atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := env.doRaw(http.MethodGet, api+"/session/exchange?code="+url.QueryEscape(code), nil)
			if rec.Code == http.StatusOK {
				okCount.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := okCount.Load(); got != 1 {
		t.Fatalf("TOCTOU RACE: expected exactly 1 successful single-use token exchange, got %d", got)
	}

	// Atomic OTP compare-and-delete race
	_ = env.store.Set(context.Background(), "EMAIL_VERIFY_CODE_race-tok@example.com", "654321", 5*time.Minute)
	var otpOK atomic.Int32
	start2 := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start2
			rec, _ := env.doJSON(http.MethodPost, api+"/session/recover", "", map[string]any{
				"email":        "race-tok@example.com",
				"otp_code":     "654321",
				"new_password": fmt.Sprintf("NewSecurePass%02d!", idx),
			})
			if rec.Code == http.StatusOK {
				otpOK.Add(1)
			}
		}(i)
	}
	close(start2)
	wg.Wait()

	if got := otpOK.Load(); got != 1 {
		t.Fatalf("OTP TOCTOU RACE: expected exactly 1 successful password recovery, got %d", got)
	}
}

// 5. Concurrent Financial Races (Balance, Cancel Refund, Commission Transfer, Gift Card, Limited Coupon)
func TestSecurity_ConcurrentFinancialRaces(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	adminTok := env.createAdmin("admin-fin@example.com", "AdminPass123!")

	// Seed group + 2000-cent plan
	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "Fin-Group"})
	mustOK(t, w, body, "group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"name": "Fin-Plan", "group_id": groupID, "transfer_enable": 50, "show": true, "sell": true, "renew": true,
		"prices": map[string]any{"monthly": 2000},
	})
	mustOK(t, w, body, "plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	// A. Concurrent Commission Transfer Race (commission_balance=1000, 10 goroutines transfer 1000)
	uComm, tokComm, _ := env.seedUserAndLogin("comm-race@example.com", "UserPass123!", false, false)
	env.db.Model(&model.User{}).Where("id = ?", uComm.ID).Update("commission_balance", 1000)

	var commOK atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec, _ := env.doJSON(http.MethodPost, api+"/me/wallet/transfer", tokComm, map[string]any{"amount_cents": 1000})
			if rec.Code == http.StatusOK {
				commOK.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	var afterComm model.User
	env.db.First(&afterComm, uComm.ID)
	if commOK.Load() != 1 || afterComm.CommissionBalance != 0 || afterComm.Balance != 1000 {
		t.Fatalf("COMMISSION RACE FAILURE: ok=%d comm=%d bal=%d", commOK.Load(), afterComm.CommissionBalance, afterComm.Balance)
	}

	// B. Concurrent Order Cancel Double-Refund Race
	uCancel, tokCancel, _ := env.seedUserAndLogin("cancel-race@example.com", "UserPass123!", false, false)
	env.db.Model(&model.User{}).Where("id = ?", uCancel.ID).Update("balance", 1000)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", tokCancel, map[string]any{"plan_id": planID, "period": "monthly"})
	mustOK(t, w, body, "order with 1000 balance")
	tradeNoCancel := mustMap(t, body["data"])["trade_no"].(string)

	var cancelOK atomic.Int32
	start2 := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start2
			rec, _ := env.doJSON(http.MethodPost, api+"/me/orders/"+tradeNoCancel+"/cancel", tokCancel, nil)
			if rec.Code == http.StatusOK {
				cancelOK.Add(1)
			}
		}()
	}
	close(start2)
	wg.Wait()
	var afterCancel model.User
	env.db.First(&afterCancel, uCancel.ID)
	if cancelOK.Load() != 1 || afterCancel.Balance != 1000 {
		t.Fatalf("CANCEL DOUBLE-REFUND FAILURE: ok=%d bal=%d (expected 1000)", cancelOK.Load(), afterCancel.Balance)
	}

	// C. Concurrent Gift Card Double-Redeem Race (single-use 500 cents)
	uGC, tokGC, _ := env.seedUserAndLogin("gc-race@example.com", "UserPass123!", false, false)
	w, body = env.doJSON(http.MethodPost, console+"/cards/templates", adminTok, map[string]any{
		"name": "Race-GC", "type": 1, "status": true, "rewards": map[string]any{"balance": 500},
	})
	mustOK(t, w, body, "gc tpl")
	tplID := int64(mustMap(t, body["data"])["id"].(float64))
	w, body = env.doJSON(http.MethodPost, console+"/cards/codes/generate", adminTok, map[string]any{"template_id": tplID, "count": 1, "max_usage": 1})
	mustOK(t, w, body, "gc gen")
	gcCode := mustMap(t, body["data"])["codes"].([]any)[0].(string)

	var gcOK atomic.Int32
	start3 := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start3
			rec, _ := env.doJSON(http.MethodPost, api+"/me/cards/redeem", tokGC, map[string]any{"code": gcCode})
			if rec.Code == http.StatusOK {
				gcOK.Add(1)
			}
		}()
	}
	close(start3)
	wg.Wait()
	var afterGC model.User
	env.db.First(&afterGC, uGC.ID)
	if gcOK.Load() != 1 || afterGC.Balance != 500 {
		t.Fatalf("GIFT CARD DOUBLE-REDEEM FAILURE: ok=%d bal=%d (expected 500)", gcOK.Load(), afterGC.Balance)
	}

	// D. Concurrent Limited Coupon (limit_use=1) Race across 8 users
	nowUnix := time.Now().Unix()
	w, body = env.doJSON(http.MethodPost, console+"/vouchers", adminTok, map[string]any{
		"name": "OneShot", "code": "ONESHOT50", "type": 2, "value": 50,
		"limit_use": 1, "started_at": nowUnix - 60, "ended_at": nowUnix + 3600, "show": true,
	})
	mustOK(t, w, body, "create limited coupon")

	tokens := make([]string, 8)
	for i := 0; i < 8; i++ {
		_, tok, _ := env.seedUserAndLogin(fmt.Sprintf("cpn-user-%d@example.com", i), "UserPass123!", false, false)
		tokens[i] = tok
	}
	var cpnOK atomic.Int32
	start4 := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(tok string) {
			defer wg.Done()
			<-start4
			rec, _ := env.doJSON(http.MethodPost, api+"/me/orders", tok, map[string]any{
				"plan_id": planID, "period": "monthly", "voucher_code": "ONESHOT50",
			})
			if rec.Code == http.StatusOK {
				cpnOK.Add(1)
			}
		}(tokens[i])
	}
	close(start4)
	wg.Wait()
	if cpnOK.Load() != 1 {
		t.Fatalf("LIMITED COUPON RACE FAILURE: expected exactly 1 redemption, got %d", cpnOK.Load())
	}

	// E. Concurrent Balance Spend Race on CreateOrder (both partial-balance pending & full-balance auto-settle)
	// E1: Partial balance (1500 on 2000-cent plan -> stays Pending, so strictly 1 order succeeds and bal==0)
	uBal, tokBal, _ := env.seedUserAndLogin("bal-race@example.com", "UserPass123!", false, false)
	env.db.Model(&model.User{}).Where("id = ?", uBal.ID).Update("balance", 1500)
	var balOK atomic.Int32
	start5 := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start5
			rec, _ := env.doJSON(http.MethodPost, api+"/me/orders", tokBal, map[string]any{"plan_id": planID, "period": "monthly"})
			if rec.Code == http.StatusOK {
				balOK.Add(1)
			}
		}()
	}
	close(start5)
	wg.Wait()
	var afterBal model.User
	env.db.First(&afterBal, uBal.ID)
	var totalBalUsed int64
	env.db.Model(&model.Order{}).Select("COALESCE(SUM(balance_amount), 0)").Where("user_id = ?", uBal.ID).Scan(&totalBalUsed)
	if balOK.Load() != 1 || afterBal.Balance != 0 || totalBalUsed != 1500 {
		t.Fatalf("BALANCE DOUBLE-SPEND FAILURE (partial): ok=%d bal=%d used=%d", balOK.Load(), afterBal.Balance, totalBalUsed)
	}

	// E2: Full balance (2000 on 2000-cent plan -> auto-settles immediately; verify total balance_amount across ALL orders == 2000 and only 1 completed order!)
	uBalFull, tokBalFull, _ := env.seedUserAndLogin("bal-full-race@example.com", "UserPass123!", false, false)
	env.db.Model(&model.User{}).Where("id = ?", uBalFull.ID).Update("balance", 2000)
	start6 := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start6
			_, _ = env.doJSON(http.MethodPost, api+"/me/orders", tokBalFull, map[string]any{"plan_id": planID, "period": "monthly"})
		}()
	}
	close(start6)
	wg.Wait()
	var afterBalFull model.User
	env.db.First(&afterBalFull, uBalFull.ID)
	var fullBalUsed, completedCnt int64
	env.db.Model(&model.Order{}).Select("COALESCE(SUM(balance_amount), 0)").Where("user_id = ?", uBalFull.ID).Scan(&fullBalUsed)
	env.db.Model(&model.Order{}).Where("user_id = ? AND status = ?", uBalFull.ID, model.OrderStatusCompleted).Count(&completedCnt)
	if afterBalFull.Balance != 0 || fullBalUsed != 2000 || completedCnt != 1 {
		t.Fatalf("BALANCE DOUBLE-SPEND FAILURE (auto-settle): bal=%d used=%d completed=%d", afterBalFull.Balance, fullBalUsed, completedCnt)
	}
}

// 6. Payment Webhook Amount, Currency, Gateway Binding & Replay Verification
func TestSecurity_PaymentWebhookVerification(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	adminTok := env.createAdmin("admin-pay@example.com", "AdminPass123!")
	_, userTok, _ := env.seedUserAndLogin("user-pay@example.com", "UserPass123!", false, false)

	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "Pay-Group"})
	mustOK(t, w, body, "group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"name": "Pay-Plan", "group_id": groupID, "transfer_enable": 100, "show": true, "sell": true, "renew": true,
		"prices": map[string]any{"monthly": 2000},
	})
	mustOK(t, w, body, "plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	const epayKey = "epay-sec-key-123"
	w, body = env.doJSON(http.MethodPost, console+"/gateways", adminTok, map[string]any{
		"name": "EPaySec", "driver": "EPay", "enable": true,
		"config": map[string]any{"url": "https://epay.example.test", "pid": "2001", "key": epayKey},
	})
	mustOK(t, w, body, "epay gw")
	gwID := int64(mustMap(t, body["data"])["id"].(float64))
	gwUUID := mustMap(t, body["data"])["uuid"].(string)

	// Create a second MGate gateway for currency mismatch + cross-gateway test
	const mgSecret = "mgate-sec-key-456"
	w, body = env.doJSON(http.MethodPost, console+"/gateways", adminTok, map[string]any{
		"name": "MGateSec", "driver": "MGate", "enable": true,
		"config": map[string]any{"mgate_url": "https://mg.example.test", "mgate_app_id": "app1", "mgate_app_secret": mgSecret, "mgate_source_currency": "CNY"},
	})
	mustOK(t, w, body, "mgate gw")
	mgUUID := mustMap(t, body["data"])["uuid"].(string)

	// Create order + checkout with EPay (also test Checkout sanitizes evil return_url!)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", userTok, map[string]any{"plan_id": planID, "period": "monthly"})
	mustOK(t, w, body, "order")
	tradeNo := mustMap(t, body["data"])["trade_no"].(string)

	w, body = env.doJSON(http.MethodPost, api+"/me/orders/"+tradeNo+"/pay", userTok, map[string]any{
		"gateway_id": gwID,
		"return_url": "https://evil.example/steal",
	})
	mustOK(t, w, body, "checkout")
	payURL := mustMap(t, body["data"])["payload"].(string)
	if strings.Contains(payURL, "evil.example") {
		t.Fatalf("Checkout leaked untrusted return_url into gateway URL: %s", payURL)
	}

	// 1. Underpayment callback (money=1.00 instead of 20.00) MUST be rejected!
	underParams := map[string]string{
		"pid": "2001", "trade_no": "CB-UNDER", "out_trade_no": tradeNo, "money": "1.00", "trade_status": "TRADE_SUCCESS",
	}
	underParams["sign"] = signEPayParams(underParams, epayKey)
	underParams["sign_type"] = "MD5"
	q := url.Values{}
	for k, v := range underParams {
		q.Set(k, v)
	}
	hw := env.doRaw(http.MethodGet, fmt.Sprintf("%s/pay/EPay/%s?%s", env.cfg.Routes.HookPrefix, gwUUID, q.Encode()), nil)
	if hw.Code != http.StatusBadRequest {
		t.Fatalf("UNDERPAYMENT ACCEPTED: expected 400, got %d %s", hw.Code, hw.Body.String())
	}

	// 2. Cross-gateway / currency-mismatch callback via MGate MUST be rejected!
	mgParams := map[string]string{
		"out_trade_no": tradeNo, "trade_no": "MG-BAD", "total_amount": "2000", "currency": "USD",
	}
	mgParams["sign"] = payment.SignMGateMD5(mgParams, mgSecret)
	mq := url.Values{}
	for k, v := range mgParams {
		mq.Set(k, v)
	}
	hw = env.doRaw(http.MethodGet, fmt.Sprintf("%s/pay/MGate/%s?%s", env.cfg.Routes.HookPrefix, mgUUID, mq.Encode()), nil)
	if hw.Code != http.StatusBadRequest {
		t.Fatalf("CROSS-GATEWAY / CURRENCY MISMATCH ACCEPTED: expected 400, got %d", hw.Code)
	}

	// 3. Exact amount callback succeeds -> 200 "success"
	exactParams := map[string]string{
		"pid": "2001", "trade_no": "CB-OK", "out_trade_no": tradeNo, "money": "20.00", "trade_status": "TRADE_SUCCESS",
	}
	exactParams["sign"] = signEPayParams(exactParams, epayKey)
	exactParams["sign_type"] = "MD5"
	eq := url.Values{}
	for k, v := range exactParams {
		eq.Set(k, v)
	}
	hw = env.doRaw(http.MethodGet, fmt.Sprintf("%s/pay/EPay/%s?%s", env.cfg.Routes.HookPrefix, gwUUID, eq.Encode()), nil)
	if hw.Code != http.StatusOK || hw.Body.String() != "success" {
		t.Fatalf("valid webhook failed: %d %s", hw.Code, hw.Body.String())
	}

	// 4. Replayed identical webhook returns idempotent 200 "success"
	hw2 := env.doRaw(http.MethodGet, fmt.Sprintf("%s/pay/EPay/%s?%s", env.cfg.Routes.HookPrefix, gwUUID, eq.Encode()), nil)
	if hw2.Code != http.StatusOK || hw2.Body.String() != "success" {
		t.Fatalf("idempotent webhook replay failed: %d %s", hw2.Code, hw2.Body.String())
	}
}

// 7. Gzip Bomb Protection & Migration DSN Safety
func TestSecurity_GzipBombAndMigrationDSNSafety(t *testing.T) {
	env := newFullTestEnv(t, nil)

	// Build a highly compressible gzip bomb (2 MiB of zeros compresses to ~2 KiB) and test tight cap (64 KiB)
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	chunk := bytes.Repeat([]byte("A"), 64*1024)
	for i := 0; i < 32; i++ {
		_, _ = gw.Write(chunk)
	}
	_ = gw.Close()

	_, err := migrate.ImportArchive(context.Background(), env.db, bytes.NewReader(gzBuf.Bytes()), migrate.ArchiveImportOptions{
		DryRun:               true,
		MaxDecompressedBytes: 64 * 1024,
		MaxLineBytes:         16 * 1024,
	})
	if err == nil || (!strings.Contains(err.Error(), "exceeds") && !strings.Contains(err.Error(), "maximum")) {
		t.Fatalf("expected gzip bomb rejection error, got: %v", err)
	}

	// Migration DSN validation checks
	badDSNs := []struct {
		driver string
		dsn    string
	}{
		{"sqlite", "file:/tmp/evil.db?_pragma=load_extension(1)"},
		{"sqlite", "../../../etc/passwd"},
		{"sqlite", ":memory:"},
		{"sqlite", filepath.Join(t.TempDir(), "does-not-exist-yet.db")},
		{"sqlite", "test.db?mode=rwc"},
		{"mysql", "user:pass@tcp(127.0.0.1:3306)/db?allowAllFiles=true"},
		{"mysql", "user:pass@tcp(127.0.0.1:3306)/db?multiStatements=true"},
	}
	for _, tc := range badDSNs {
		if _, _, err := migrate.ValidateMigrationDSN(tc.driver, tc.dsn); err == nil {
			t.Fatalf("ValidateMigrationDSN(%q, %q) unexpectedly succeeded", tc.driver, tc.dsn)
		}
	}

	// Existing regular SQLite file passes validation cleanly
	validDB := filepath.Join(t.TempDir(), "valid.db")
	if err := os.WriteFile(validDB, []byte{}, 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if _, _, err := migrate.ValidateMigrationDSN("sqlite", validDB); err != nil {
		t.Fatalf("ValidateMigrationDSN rejected valid sqlite file: %v", err)
	}
}

// 8. Oversized JSON Body 413 Payload Too Large (both Content-Length and streamed/chunked)
func TestSecurity_OversizedRequestBody413(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix

	oversized := `{"email":"a@b.com","password":"` + strings.Repeat("x", int(middleware.DefaultAPIBodyLimit)+4096) + `"}`

	// Case A: Known Content-Length -> immediate 413
	req1 := httptest.NewRequest(http.MethodPost, api+"/session/signin", strings.NewReader(oversized))
	req1.Header.Set("Content-Type", "application/json")
	w1 := httptest.NewRecorder()
	env.router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized Content-Length body, got %d: %s", w1.Code, w1.Body.String())
	}

	// Case B: Unknown Content-Length (-1, chunked transfer) -> MaxBytesReader triggers 413
	req2 := httptest.NewRequest(http.MethodPost, api+"/session/signin", io.NopCloser(strings.NewReader(oversized)))
	req2.ContentLength = -1
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	env.router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized chunked body, got %d: %s", w2.Code, w2.Body.String())
	}
}

// 9. Cookie-Only CSRF Defense (blocks cross-origin cookies, allows same-origin cookies & header-auth API clients)
func TestSecurity_CookieCSRFDefense(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
	})
	api := env.cfg.Routes.APIPrefix
	_, tok, cookie := env.seedUserAndLogin("csrf-user@example.com", "UserPass123!", false, false)
	if cookie == nil {
		t.Fatalf("expected session cookie on signin")
	}

	sendPatch := func(useCookie, useHeader bool, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, api+"/me/profile", strings.NewReader(`{"remind_expire":false}`))
		req.Host = "panel.example.com"
		req.Header.Set("Content-Type", "application/json")
		if useCookie {
			req.AddCookie(cookie)
		}
		if useHeader {
			req.Header.Set(env.cfg.Auth.HeaderName, tok)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		return w
	}

	// Cross-origin cookie requests MUST fail with 403
	if w := sendPatch(true, false, map[string]string{"Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin cookie Origin not blocked: got %d", w.Code)
	}
	if w := sendPatch(true, false, map[string]string{"Origin": "null"}); w.Code != http.StatusForbidden {
		t.Fatalf("null-origin cookie not blocked: got %d", w.Code)
	}
	if w := sendPatch(true, false, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site Sec-Fetch-Site cookie not blocked: got %d", w.Code)
	}
	if w := sendPatch(true, false, map[string]string{"Referer": "https://evil.example/form"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin Referer cookie not blocked: got %d", w.Code)
	}

	// Same-origin cookie MUST pass
	if w := sendPatch(true, false, map[string]string{"Origin": "http://panel.example.com", "Sec-Fetch-Site": "same-origin"}); w.Code != http.StatusOK {
		t.Fatalf("same-origin cookie blocked unexpectedly: got %d %s", w.Code, w.Body.String())
	}

	// Header-auth API client MUST pass regardless of browser Origin/Sec-Fetch-Site
	if w := sendPatch(false, true, map[string]string{"Origin": "https://mobile-client.example", "Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusOK {
		t.Fatalf("header-auth API client blocked unexpectedly: got %d %s", w.Code, w.Body.String())
	}

	// ClientV1 cookie-only cross-origin POST also blocked
	v1Req := httptest.NewRequest(http.MethodPost, "/c8x2/api/v1/user/update", strings.NewReader(`{"remind_expire":0}`))
	v1Req.Host = "panel.example.com"
	v1Req.Header.Set("Content-Type", "application/json")
	v1Req.Header.Set("Origin", "https://evil.example")
	v1Req.AddCookie(cookie)
	v1W := httptest.NewRecorder()
	env.router.ServeHTTP(v1W, v1Req)
	if v1W.Code != http.StatusForbidden {
		t.Fatalf("ClientV1 cross-origin cookie CSRF not blocked: got %d", v1W.Code)
	}
}

// 10. CRLF / Header Injection Protection in SubEngine & Mailer
func TestSecurity_CRLFAndHeaderInjection(t *testing.T) {
	env := newFullTestEnv(t, nil)
	user, _, _ := env.seedUserAndLogin("crlf-user@example.com", "UserPass123!", false, false)
	_ = env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"app_name": "GoodBrand\r\nX-Injected-Header",
		"app_url":  "https://panel.example.com\r\nSet-Cookie: evil=1",
	})
	// Grant active quota so /feed/:token renders headers
	exp := time.Now().Add(24 * time.Hour).Unix()
	env.db.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"transfer_enable": int64(10 << 30),
		"expired_at":      exp,
	})

	w := env.doRaw(http.MethodGet, env.cfg.Routes.SubPrefix+"/"+user.Token+"?flag=clash", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("subscribe failed: %d", w.Code)
	}
	if cd := w.Header().Get("Content-Disposition"); cd == "" || strings.ContainsAny(cd, "\r\n") {
		t.Fatalf("expected sanitized Content-Disposition header, got %q", cd)
	}
	if pwu := w.Header().Get("Profile-Web-Page-Url"); pwu == "" || strings.ContainsAny(pwu, "\r\n") {
		t.Fatalf("expected sanitized Profile-Web-Page-Url header, got %q", pwu)
	}
	for k, vals := range w.Header() {
		if strings.EqualFold(k, "X-Injected") {
			t.Fatalf("CRLF HEADER INJECTION SUCCEEDED: header %s present!", k)
		}
		for _, v := range vals {
			if strings.ContainsAny(v, "\r\n") {
				t.Fatalf("header %s contains raw CRLF: %q", k, v)
			}
		}
	}

	// Mailer CRLF rejection in Send + scrubbing in BuildMessage
	m := mailer.NewSMTPMailer()
	err := m.Send(context.Background(), mailer.Config{
		Host: "127.0.0.1", Port: 2525, FromAddress: "noreply@example.com",
		FromName: "Admin\r\nBcc: attacker@evil.com",
	}, mailer.Message{To: []string{"victim@example.com"}, Subject: "Hello", TextBody: "Hi"})
	if err == nil || (!strings.Contains(err.Error(), "control characters") && !strings.Contains(err.Error(), "CRLF")) {
		t.Fatalf("expected mailer.Send to reject CRLF in FromName, got: %v", err)
	}

	rawMsg := string(mailer.BuildMessage("noreply@example.com", "Admin\r\nBcc: evil@attacker.com", []string{"victim@example.com"}, mailer.Message{
		To: []string{"victim@example.com"}, Subject: "Subj\r\nX-Evil: 1", TextBody: "Body",
	}))
	if strings.Contains(rawMsg, "\r\nBcc:") || strings.Contains(rawMsg, "\r\nX-Evil:") {
		t.Fatalf("mailer.BuildMessage allowed CRLF header injection:\n%s", rawMsg)
	}
}

// 11. SVG XSS Bypass Resistance & Sandbox CSP Header
func TestSecurity_SVG_XSS_BypassResistance(t *testing.T) {
	maliciousSVGs := []struct {
		name string
		svg  string
	}{
		{"animate", `<svg xmlns="http://www.w3.org/2000/svg"><animate onbegin="alert(1)" attributeName="x"/></svg>`},
		{"set", `<svg xmlns="http://www.w3.org/2000/svg"><set attributeName="onmouseover" to="alert(1)"/></svg>`},
		{"use_external", `<svg xmlns="http://www.w3.org/2000/svg"><use href="https://evil.com/x.svg#xss"/></svg>`},
		{"style_tag", `<svg xmlns="http://www.w3.org/2000/svg"><style>@import url(https://evil.com/x.css);</style></svg>`},
		{"xlink_js", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><rect xlink:href="javascript:alert(1)"/></svg>`},
		{"entity_obfuscation", `<svg xmlns="http://www.w3.org/2000/svg"><rect href="&#x6a;avascript:alert(1)"/></svg>`},
		{"doctype_entity", `<!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},
		{"xml_stylesheet_pi", `<?xml-stylesheet type="text/xsl" href="https://evil.com/x.xsl"?><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},
		{"foreign_object", `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><html><body onload="alert(1)"/></html></foreignObject></svg>`},
		{"mixed_case_event", `<svg xmlns="http://www.w3.org/2000/svg" OnLoAd="alert(1)"><circle cx="8" cy="8" r="8"/></svg>`},
	}
	for _, tc := range maliciousSVGs {
		if _, err := stealth.ValidateCustomFavicon([]byte(tc.svg), "image/svg+xml"); err == nil {
			t.Fatalf("SVG XSS BYPASS (%s): ValidateCustomFavicon unexpectedly accepted payload!", tc.name)
		}
	}

	// Clean safe SVG MUST be accepted and served with strict sandbox CSP
	cleanSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="6" fill="#2563eb"/><circle cx="16" cy="16" r="7" fill="#ffffff"/></svg>`
	mimeType, err := stealth.ValidateCustomFavicon([]byte(cleanSVG), "image/svg+xml")
	if err != nil || !strings.HasPrefix(mimeType, "image/svg+xml") {
		t.Fatalf("clean SVG rejected: mime=%q err=%v", mimeType, err)
	}

	env := newFullTestEnv(t, nil)
	w := env.doRaw(http.MethodGet, "/favicon.svg", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /favicon.svg failed: %d", w.Code)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("expected sandbox CSP header on /favicon.svg, got %q", csp)
	}
}

// 12. WebSocket 1 MiB Read Limit & Machine-Mode Cross-Node IDOR Protection
func TestSecurity_WebSocketReadLimitAndMachineIDOR(t *testing.T) {
	env := newFullTestEnv(t, nil)
	ctx := context.Background()

	// Seed machine A with bound node 1, and an unrelated node 2 NOT bound to machine A
	machineA, err := env.machineSvc.CreateMachine(ctx, "host-a", nil, true)
	if err != nil {
		t.Fatalf("CreateMachine: %v", err)
	}
	srvBound := &model.Server{
		Name: "Bound-Node", Type: model.ProtocolVLESS, Host: "1.1.1.1", Port: "443", ServerPort: 443,
		MachineID: &machineA.ID, GroupIDs: model.StringIDSlice{"1"}, Show: true,
	}
	srvUnbound := &model.Server{
		Name: "Secret-Unbound-Node", Type: model.ProtocolVLESS, Host: "2.2.2.2", Port: "8443", ServerPort: 8443,
		GroupIDs: model.StringIDSlice{"1"}, Show: true,
	}
	if err := env.db.Create(srvBound).Error; err != nil {
		t.Fatalf("create bound node: %v", err)
	}
	if err := env.db.Create(srvUnbound).Error; err != nil {
		t.Fatalf("create unbound node: %v", err)
	}

	ts := httptest.NewServer(env.router)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + env.cfg.Routes.NodePrefix + fmt.Sprintf("/stream?machine_id=%d", machineA.ID)
	headers := http.Header{}
	headers.Set("X-Edge-Token", machineA.Token)

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("WS dial failed: %v", err)
	}
	defer conn.Close()

	// Drain initial auth.success + sync.nodes + sync.config + sync.users frames
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for i := 0; i < 4; i++ {
		if _, _, err := conn.ReadMessage(); err != nil {
			t.Fatalf("read initial frame %d: %v", i, err)
		}
	}

	// Attempt cross-node IDOR: ask machine A's WS for unbound node's config!
	idorReq, _ := json.Marshal(map[string]any{
		"event": "sync.config",
		"data":  map[string]any{"node_id": srvUnbound.ID},
	})
	if err := conn.WriteMessage(websocket.TextMessage, idorReq); err != nil {
		t.Fatalf("write idor frame: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, respRaw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read idor response: %v", err)
	}
	var envFrame struct {
		Event string         `json:"event"`
		Data  map[string]any `json:"data"`
	}
	_ = json.Unmarshal(respRaw, &envFrame)
	if envFrame.Event != "error" {
		t.Fatalf("MACHINE WS IDOR FAILURE: expected 'error' frame, got event=%q payload=%s", envFrame.Event, string(respRaw))
	}

	// Send oversized >1 MiB WS frame -> server MUST close connection immediately via SetReadLimit(1 MiB)
	hugeFrame := bytes.Repeat([]byte("X"), 1*1024*1024+4096)
	_ = conn.WriteMessage(websocket.TextMessage, hugeFrame)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatalf("WS READ LIMIT FAILURE: expected connection termination after >1 MiB frame")
	}
}

// 13. Session Hygiene & Revocation (password change, recover, admin reset-password, admin demotion, cookie flags)
func TestSecurity_SessionHygieneAndRevocation(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix

	_, adminTok, _ := env.seedUserAndLogin("admin-hyg@example.com", "AdminPass123!", true, true)
	target, tok1, _ := env.seedUserAndLogin("target-hyg@example.com", "OldPass1234!", true, true)

	// Sign in a second session over HTTPS proxy header and verify cookie security flags!
	req := httptest.NewRequest(http.MethodPost, api+"/session/signin", strings.NewReader(`{"email":"target-hyg@example.com","password":"OldPass1234!"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("second signin failed: %d", w.Code)
	}
	var body2 map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body2)
	tok2 := mustMap(t, body2["data"])["access_token"].(string)

	var foundCookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == env.cfg.Auth.CookieName {
			foundCookie = ck
		}
	}
	if foundCookie == nil || !foundCookie.HttpOnly || !foundCookie.Secure || foundCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie missing required flags (HttpOnly/Secure/SameSite=Lax): %+v", foundCookie)
	}

	// 1. User changes password via tok2 -> tok1 MUST be revoked, tok2 stays active
	w, _ = env.doJSON(http.MethodPost, api+"/me/password", tok2, map[string]any{
		"old_password": "OldPass1234!",
		"new_password": "NewPass1234!",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("change password failed: %d %s", w.Code, w.Body.String())
	}
	if w, _ := env.doJSON(http.MethodGet, api+"/me/profile", tok1, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected old session tok1 to be revoked after password change, got %d", w.Code)
	}
	if w, _ := env.doJSON(http.MethodGet, api+"/me/profile", tok2, nil); w.Code != http.StatusOK {
		t.Fatalf("expected current session tok2 to stay valid, got %d", w.Code)
	}

	// 2. Admin resets target's password -> tok2 MUST be revoked immediately!
	w, _ = env.doJSON(http.MethodPut, fmt.Sprintf("%s/users/%d", console, target.ID), adminTok, map[string]any{
		"password": "AdminResetPass123!",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("admin reset password failed: %d %s", w.Code, w.Body.String())
	}
	if w, _ := env.doJSON(http.MethodGet, api+"/me/profile", tok2, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected session tok2 to be revoked after admin password reset, got %d", w.Code)
	}

	// 3. Target signs in again, then admin demotes target (is_admin=false) -> session MUST be revoked!
	w, body3 := env.doJSON(http.MethodPost, api+"/session/signin", "", map[string]any{
		"email": target.Email, "password": "AdminResetPass123!",
	})
	mustOK(t, w, body3, "re-signin")
	tok3 := mustMap(t, body3["data"])["access_token"].(string)

	w, _ = env.doJSON(http.MethodPut, fmt.Sprintf("%s/users/%d", console, target.ID), adminTok, map[string]any{
		"is_admin": false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("admin demotion failed: %d", w.Code)
	}
	if w, _ := env.doJSON(http.MethodGet, api+"/me/profile", tok3, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected session tok3 to be revoked after admin demotion, got %d", w.Code)
	}
}

// 14. Auth Rate Limiting, X-Forwarded-For Spoof Immunity & TrustedProxies Validation
func TestSecurity_RateLimitingAndTrustedProxies(t *testing.T) {
	// Config.Validate must reject unsafe/wildcard trusted_proxies
	for _, bad := range [][]string{{"*"}, {"0.0.0.0/0"}, {"::/0"}, {"10.0.0.0/0"}, {"not-an-ip"}} {
		cfg := config.Default()
		cfg.Server.TrustedProxies = bad
		_ = cfg.Normalize()
		if err := cfg.Validate(); err == nil {
			t.Fatalf("Config.Validate unexpectedly accepted unsafe trusted_proxies=%v", bad)
		}
	}
	validCfg := config.Default()
	validCfg.Server.TrustedProxies = []string{"127.0.0.1", "10.0.0.0/8"}
	_ = validCfg.Normalize()
	if err := validCfg.Validate(); err != nil {
		t.Fatalf("Config.Validate rejected valid trusted_proxies: %v", err)
	}

	// Verify IP signin rate limiter fires 429 + Retry-After past 30/min and ignores spoofed X-Forwarded-For when TrustedProxies is nil
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	hit429 := false
	for i := 0; i < 35; i++ {
		// Distinct emails avoid hitting the 5-try per-account lockout so we specifically verify the IP RateLimiter!
		payload := fmt.Sprintf(`{"email":"probe-%d@example.com","password":"wrong"}`, i)
		req := httptest.NewRequest(http.MethodPost, api+"/session/signin", strings.NewReader(payload))
		req.RemoteAddr = "198.51.100.42:54321"
		// Spoof a different X-Forwarded-For on every attempt — MUST be ignored!
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code == http.StatusTooManyRequests {
			if w.Header().Get("Retry-After") == "" {
				t.Fatalf("expected Retry-After header on IP rate-limit 429 response")
			}
			hit429 = true
			break
		}
	}
	if !hit429 {
		t.Fatalf("RATE LIMIT FAILURE: 35 rapid signin attempts (with spoofed XFF) never triggered 429!")
	}
}

// 15. Standard Neutral Security Headers Preserved Alongside 0/12 FOFA Stealth
func TestSecurity_NeutralHeadersAndZeroFOFA(t *testing.T) {
	env := newFullTestEnv(t, nil)

	for _, path := range []string{"/", env.cfg.Routes.APIPrefix + "/pub/bootstrap", "/nonexistent-probe"} {
		w := env.doRaw(http.MethodGet, path, nil)
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s missing X-Content-Type-Options: nosniff (got %q)", path, got)
		}
		if got := w.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
			t.Fatalf("%s missing X-Frame-Options: SAMEORIGIN (got %q)", path, got)
		}
		if got := w.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
			t.Fatalf("%s missing Referrer-Policy: strict-origin-when-cross-origin (got %q)", path, got)
		}
		for _, forbidden := range []string{"Server", "X-Powered-By", "Via", "X-AspNet-Version", "X-Runtime"} {
			if v := w.Header().Get(forbidden); v != "" {
				t.Fatalf("%s leaked fingerprint header %s=%q", path, forbidden, v)
			}
		}
	}
}

// 15b. Cloudflare Turnstile Resolution, Legacy Fallback & No-Store Bootstrap
func TestSecurity_TurnstileResolutionAndBootstrap(t *testing.T) {
	env := newFullTestEnv(t, nil)
	ctx := context.Background()

	// Scenario 1: legacy DB has captcha_type="recaptcha" (empty recaptcha keys) + Turnstile keys saved without changing dropdown.
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"captcha_enable":       true,
		"captcha_type":         "recaptcha",
		"turnstile_site_key":   "0x4AAAAAAATestTurnstileKey",
		"turnstile_secret_key": "0x4AAAAAAATestTurnstileSecret",
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	w := env.doRaw(http.MethodGet, env.cfg.Routes.APIPrefix+"/pub/bootstrap", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("bootstrap status=%d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on bootstrap, got %q", cc)
	}
	var payload struct {
		OK   bool `json:"ok"`
		Data struct {
			Auth struct {
				Captcha struct {
					Enabled  bool    `json:"enabled"`
					Provider string  `json:"provider"`
					SiteKey  *string `json:"site_key"`
				} `json:"captcha"`
			} `json:"auth"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if !payload.Data.Auth.Captcha.Enabled || payload.Data.Auth.Captcha.Provider != "turnstile" || payload.Data.Auth.Captcha.SiteKey == nil || *payload.Data.Auth.Captcha.SiteKey != "0x4AAAAAAATestTurnstileKey" {
		t.Fatalf("expected resolved turnstile config, got %+v", payload.Data.Auth.Captcha)
	}

	// Scenario 2: disabling captcha_enable clears legacy recaptcha_enable too.
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"recaptcha_enable": true,
		"captcha_enable":   false,
	}); err != nil {
		t.Fatalf("disable captcha: %v", err)
	}
	if env.services.Setting.ResolveCaptchaConfig(ctx).Enabled {
		t.Fatalf("expected captcha disabled when captcha_enable=false even if legacy recaptcha_enable was true")
	}
}

// 16. ClientV1 PassportForget Captcha Enforcement (fixes bypass when captcha field omitted)
func TestSecurity_ClientV1_ForgetCaptchaEnforced(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
	})
	_ = env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"captcha_enable":       true,
		"captcha_type":         "turnstile",
		"turnstile_secret_key": "test-secret",
	})
	env.seedUserAndLogin("forget-cap@example.com", "OldPass1234!", false, false)
	_ = env.store.Set(context.Background(), "EMAIL_VERIFY_CODE_forget-cap@example.com", "112233", 5*time.Minute)

	// Omitting captcha token MUST be rejected!
	req := httptest.NewRequest(http.MethodPost, "/c8x2/api/v1/passport/auth/forget", strings.NewReader(`{
		"email": "forget-cap@example.com",
		"email_code": "112233",
		"password": "NewPassword123!"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	if w.Code == http.StatusOK {
		t.Fatalf("CAPTCHA BYPASS: PassportForget succeeded without captcha token when captcha_enable=true!")
	}
}

// 17. Quick Single User Creation (POST {api}{console}/users) + Custom Port :7001 Subscribe URL
func TestSecurity_QuickCreateUserAndCustomPortSubURL(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	adminTok := env.createAdmin("admin-create@example.com", "AdminPass123!")

	_ = env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"app_url": "https://panel.example.com:7001",
	})

	// Create group & plan
	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "Quick-Group"})
	mustOK(t, w, body, "group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"name": "Quick-Plan", "group_id": groupID, "transfer_enable": 200, "show": true, "sell": true, "renew": true,
		"prices": map[string]any{"monthly": 1000},
	})
	mustOK(t, w, body, "plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	// Create single user without password -> auto-generates strong initial_password & hydrates subscribe_url with :7001
	w, body = env.doJSON(http.MethodPost, console+"/users", adminTok, map[string]any{
		"email":   "quick-user@example.com",
		"plan_id": planID,
		"balance": 500,
		"remarks": "VIP test",
	})
	mustOK(t, w, body, "create single user")
	dto := mustMap(t, body["data"])
	initPass, _ := dto["initial_password"].(string)
	if len(initPass) < 10 {
		t.Fatalf("expected auto-generated initial_password >= 10 chars, got %q", initPass)
	}
	subURL, _ := dto["subscribe_url"].(string)
	tok, _ := dto["token"].(string)
	if !strings.HasPrefix(subURL, "https://panel.example.com:7001/feed/") || tok == "" || dto["uuid"] == "" {
		t.Fatalf("expected custom-port :7001 subscribe_url, token, and uuid; got subURL=%q token=%q uuid=%v", subURL, tok, dto["uuid"])
	}
	// Verify plan transfer_enable=200 GiB converted once (NOT double-multiplied!) -> 200 * 1073741824 bytes
	if int64(dto["transfer_enable"].(float64)) != 200*(1<<30) {
		t.Fatalf("expected transfer_enable = 200 GiB in bytes (%d), got %v", int64(200*(1<<30)), dto["transfer_enable"])
	}

	// Duplicate email returns 409 Conflict
	w, _ = env.doJSON(http.MethodPost, console+"/users", adminTok, map[string]any{"email": "quick-user@example.com"})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate email, got %d", w.Code)
	}

	// Newly created user can sign in with returned initial_password
	w, loginBody := env.doJSON(http.MethodPost, api+"/session/signin", "", map[string]any{
		"email": "quick-user@example.com", "password": initPass,
	})
	mustOK(t, w, loginBody, "signin with auto-generated password")
}
