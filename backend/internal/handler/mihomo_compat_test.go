package handler_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/payment"
	"yabox/internal/service"
	"yabox/pkg/crypto"
)

// doV1 performs an HTTP request against env.router with optional Authorization header, Host, User-Agent, and extra headers.
func (e *testEnv) doV1(method, target, authHeader string, payload any, extraHeaders map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	var bodyReader *bytes.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			e.t.Fatalf("marshal payload: %v", err)
		}
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}

	req := httptest.NewRequest(method, target, bodyReader)
	req.RemoteAddr = "127.0.0.1:45678"
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	for k, v := range extraHeaders {
		if strings.EqualFold(k, "Host") {
			req.Host = v
		} else if strings.EqualFold(k, "RemoteAddr") {
			req.RemoteAddr = v
		} else {
			req.Header.Set(k, v)
		}
	}

	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	var parsed map[string]any
	if len(w.Body.Bytes()) > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &parsed)
	}
	return w, parsed
}

func assertV1Envelope(t *testing.T, label string, w *httptest.ResponseRecorder, body map[string]any) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%s: expected HTTP 200, got %d body=%s", label, w.Code, w.Body.String())
	}
	if body == nil {
		t.Fatalf("%s: response is not valid JSON: %s", label, w.Body.String())
	}
	if got, _ := body["status"].(string); got != "success" {
		t.Fatalf("%s: expected status=success, got %#v (body=%s)", label, body["status"], w.Body.String())
	}
	if _, hasErr := body["error"]; !hasErr || body["error"] != nil {
		t.Fatalf("%s: expected error=null, got %#v", label, body["error"])
	}
}

func strPtrTest(s string) *string { return &s }
func intPtrTest(i int) *int       { return &i }
func int64PtrTest(i int64) *int64 { return &i }
func boolPtrTest(b bool) *bool    { return &b }

// TestMihomoCompatFullLifecycleStealthPrefix verifies ALL 31 Xboard V1 endpoints + 5 V2Board aliases +
// ecosystem endpoints under routes.client_prefix="/c8x2", asserting EVERY strict Dart/Flutter JSON contract
// documented in docs/audit-xboard-mihomo.md.
func TestMihomoCompatFullLifecycleStealthPrefix(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
		cfg.Routes.SubPrefix = "/feed"
		cfg.LegacyBridge.ClientBridge.Enabled = false
		cfg.LegacyBridge.NodeBridge.Enabled = false
		cfg.LegacyBridge.SubBridge.Enabled = false
	})

	ctx := context.Background()
	const pfx = "/c8x2"

	// Configure realistic panel settings (intentionally test brand sanitization on app_description too).
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"app_name":             "CloudMesh",
		"app_description":      "Fast encrypted network",
		"email_verify":         false,
		"invite_force":         false,
		"windows_version":      "4.0.19",
		"windows_download_url": "https://dl.example.com/win.exe",
		"macos_version":        "4.0.19",
		"android_version":      "4.0.19",
	}); err != nil {
		t.Fatalf("SaveBatch settings: %v", err)
	}

	// Seed server group, visible sellable plan, coupon with limit_plan_ids, EPay gateway, notice, knowledge, and inviter.
	grp, err := env.serverSvc.SaveGroup(ctx, 0, "Global")
	if err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	planDesc := "100GB monthly plan"
	plan, err := env.services.Plan.Save(ctx, service.SavePlanInput{
		GroupID:    &grp.ID,
		TransferGB: 100,
		Name:       "Pro Monthly",
		Prices: map[string]int64{
			model.PeriodMonthly: 1999,
			model.PeriodYearly:  19999,
		},
		Sell:        true,
		Show:        true,
		Renew:       true,
		Content:     &planDesc,
		Tags:        []string{"IPLC", "Streaming"},
		SpeedLimit:  intPtrTest(500),
		DeviceLimit: intPtrTest(5),
	})
	if err != nil {
		t.Fatalf("Plan.Save: %v", err)
	}

	nowUnix := time.Now().Unix()
	coupon, err := env.services.Coupon.Save(ctx, service.SaveCouponInput{
		Code:         "SAVE500",
		Name:         "Launch 5 Yuan Off",
		Type:         model.CouponTypeFixed,
		Value:        500,
		Show:         true,
		LimitPlanIDs: []string{strconv.FormatInt(plan.ID, 10)},
		LimitPeriod:  []string{model.PeriodMonthly},
		StartedAt:    nowUnix - 3600,
		EndedAt:      nowUnix + 86400,
	})
	if err != nil {
		t.Fatalf("Coupon.Save: %v", err)
	}

	epayGW, err := env.services.Payment.Save(ctx, payment.SaveGatewayInput{
		Name:   "Alipay EPay",
		Driver: "EPay",
		Enable: boolPtrTest(true),
		Config: map[string]any{"url": "https://pay.example.test", "pid": "1001", "key": "secretkey123", "type": "alipay"},
	})
	if err != nil {
		t.Fatalf("Payment.Save: %v", err)
	}

	if _, err := env.services.Content.SaveNotice(ctx, service.SaveNoticeInput{
		Title:   "Maintenance Notice",
		Content: "All nodes operational",
		Show:    true,
		Tags:    []string{"popup"},
	}); err != nil {
		t.Fatalf("SaveNotice: %v", err)
	}
	kbDoc, err := env.services.Content.SaveKnowledge(ctx, service.SaveKnowledgeInput{
		Language: "zh-CN",
		Category: "Getting Started",
		Title:    "Mihomo Setup",
		Body:     "Subscribe at {{subscribe_url}}",
		Show:     true,
	})
	if err != nil {
		t.Fatalf("SaveKnowledge: %v", err)
	}

	// Create an admin user for ticket admin reply test and inviter test.
	_ = env.createAdmin("admin@example.test", "AdminPass!123")
	var adminUser model.User
	if err := env.db.Where("email = ?", "admin@example.test").First(&adminUser).Error; err != nil {
		t.Fatalf("load admin: %v", err)
	}
	invCode, err := env.services.Invite.CreateCode(ctx, adminUser.ID)
	if err != nil {
		t.Fatalf("CreateCode inviter: %v", err)
	}

	// -------------------------------------------------------------------------
	// 1. Guest Endpoints (DomainRacingService probe + Guest Plan)
	// -------------------------------------------------------------------------
	wGuest, bodyGuest := env.doV1(http.MethodGet, pfx+"/api/v1/guest/comm/config", "", nil, map[string]string{
		"User-Agent": "FlClash/1.0 (Domain Racing Test)",
		"Host":       "v5.yamatu.xyz:7001",
	})
	assertV1Envelope(t, "guest/comm/config", wGuest, bodyGuest)
	guestData := bodyGuest["data"].(map[string]any)
	if guestData["app_description"] != "Fast encrypted network" {
		t.Fatalf("unexpected app_description: %#v", guestData["app_description"])
	}
	if guestData["is_email_verify"].(float64) != 0 || guestData["is_invite_force"].(float64) != 0 {
		t.Fatalf("unexpected guest flags: %#v", guestData)
	}
	if guestData["recaptcha_v3_score_threshold"].(float64) != 0.5 {
		t.Fatalf("unexpected recaptcha_v3_score_threshold: %#v", guestData["recaptcha_v3_score_threshold"])
	}

	wGuestPlans, bodyGuestPlans := env.doV1(http.MethodGet, pfx+"/api/v1/guest/plan/fetch", "", nil, nil)
	assertV1Envelope(t, "guest/plan/fetch", wGuestPlans, bodyGuestPlans)
	if list, ok := bodyGuestPlans["data"].([]any); !ok || len(list) != 1 {
		t.Fatalf("guest/plan/fetch expected 1 plan, got %#v", bodyGuestPlans["data"])
	}

	// -------------------------------------------------------------------------
	// 2. Passport Auth Flow: sendEmailVerify, pv, register, forget, login, quickLogin, token2Login
	// -------------------------------------------------------------------------
	const userEmail = "mihomo.user@example.test"
	const initialPass = "Password123!"
	const newPass = "NewPass456!"

	// POST /passport/comm/pv
	wPV, bodyPV := env.doV1(http.MethodPost, pfx+"/api/v1/passport/comm/pv", "", map[string]any{
		"invite_code": invCode.Code,
	}, nil)
	assertV1Envelope(t, "passport/comm/pv", wPV, bodyPV)
	if okVal, isBool := bodyPV["data"].(bool); !isBool || !okVal {
		t.Fatalf("passport/comm/pv expected bool true, got %#v", bodyPV["data"])
	}

	// POST /passport/comm/sendEmailVerify -> STRICT bool true
	wOTP, bodyOTP := env.doV1(http.MethodPost, pfx+"/api/v1/passport/comm/sendEmailVerify", "", map[string]any{
		"email": userEmail,
	}, nil)
	assertV1Envelope(t, "passport/comm/sendEmailVerify", wOTP, bodyOTP)
	if okVal, isBool := bodyOTP["data"].(bool); !isBool || !okVal {
		t.Fatalf("sendEmailVerify MUST return strict JSON bool true, got %T %#v", bodyOTP["data"], bodyOTP["data"])
	}

	// POST /passport/auth/register
	wReg, bodyReg := env.doV1(http.MethodPost, pfx+"/api/v1/passport/auth/register", "", map[string]any{
		"email":       userEmail,
		"password":    initialPass,
		"invite_code": invCode.Code,
	}, nil)
	assertV1Envelope(t, "passport/auth/register", wReg, bodyReg)
	regData := bodyReg["data"].(map[string]any)
	if !strings.HasPrefix(regData["auth_data"].(string), "Bearer ") || len(regData["token"].(string)) != 32 {
		t.Fatalf("register returned invalid auth_data/token: %#v", regData)
	}

	// POST /passport/auth/forget -> read OTP from cache, recover password, STRICT bool true
	otpCode, ok, err := env.store.Get(ctx, "EMAIL_VERIFY_CODE_"+userEmail)
	if err != nil || !ok || len(otpCode) != 6 {
		t.Fatalf("expected 6-digit OTP in cache, got (%q, %v, %v)", otpCode, ok, err)
	}
	wForget, bodyForget := env.doV1(http.MethodPost, pfx+"/api/v1/passport/auth/forget", "", map[string]any{
		"email":      userEmail,
		"password":   newPass,
		"email_code": otpCode,
	}, nil)
	assertV1Envelope(t, "passport/auth/forget", wForget, bodyForget)
	if okVal, isBool := bodyForget["data"].(bool); !isBool || !okVal {
		t.Fatalf("forget MUST return strict JSON bool true, got %T %#v", bodyForget["data"], bodyForget["data"])
	}

	// POST /passport/auth/login with wrong password -> HTTP 400 status="fail"
	wBadLogin, bodyBadLogin := env.doV1(http.MethodPost, pfx+"/api/v1/passport/auth/login", "", map[string]any{
		"email":    userEmail,
		"password": "WrongPassword999",
	}, nil)
	if wBadLogin.Code != http.StatusBadRequest || bodyBadLogin["status"] != "fail" {
		t.Fatalf("wrong login expected 400 status=fail, got %d %s", wBadLogin.Code, wBadLogin.Body.String())
	}

	// POST /passport/auth/login with recovered password -> long-lived Remember:true token!
	wLogin, bodyLogin := env.doV1(http.MethodPost, pfx+"/api/v1/passport/auth/login", "", map[string]any{
		"email":    userEmail,
		"password": newPass,
	}, nil)
	assertV1Envelope(t, "passport/auth/login", wLogin, bodyLogin)
	loginData := bodyLogin["data"].(map[string]any)
	bearerAuth := loginData["auth_data"].(string)
	rawToken := strings.TrimPrefix(bearerAuth, "Bearer ")
	if bearerAuth == rawToken || rawToken == "" {
		t.Fatalf("expected auth_data to have 'Bearer ' prefix, got %q", bearerAuth)
	}
	if isAdm, ok := loginData["is_admin"].(bool); !ok || isAdm {
		t.Fatalf("expected is_admin=false bool, got %#v", loginData["is_admin"])
	}

	// Verify Remember:true produced a long-lived (~30d) personal_access_tokens expiry
	var pat model.PersonalAccessToken
	if err := env.db.Where("token = ?", crypto.HashToken(rawToken)).First(&pat).Error; err != nil {
		t.Fatalf("lookup PAT: %v", err)
	}
	if pat.ExpiresAt == nil || pat.ExpiresAt.Sub(time.Now().UTC()) < 25*24*time.Hour {
		t.Fatalf("login token should be long-lived (Remember:true), got expires_at=%v", pat.ExpiresAt)
	}

	// POST /passport/auth/getQuickLoginUrl + POST /passport/auth/token2Login
	wQL, bodyQL := env.doV1(http.MethodPost, pfx+"/api/v1/passport/auth/getQuickLoginUrl", "", map[string]any{
		"auth_data": bearerAuth,
		"redirect":  "/dashboard",
	}, nil)
	assertV1Envelope(t, "passport/auth/getQuickLoginUrl", wQL, bodyQL)
	qlURL, _ := bodyQL["data"].(string)
	parsedQL, err := url.Parse(qlURL)
	if err != nil || parsedQL.Query().Get("code") == "" {
		t.Fatalf("unexpected quick login URL: %q", qlURL)
	}
	wT2L, bodyT2L := env.doV1(http.MethodPost, pfx+"/api/v1/passport/auth/token2Login", "", map[string]any{
		"verify": parsedQL.Query().Get("code"),
	}, nil)
	assertV1Envelope(t, "passport/auth/token2Login", wT2L, bodyT2L)
	if t2Data := bodyT2L["data"].(map[string]any); !strings.HasPrefix(t2Data["auth_data"].(string), "Bearer ") {
		t.Fatalf("token2Login missing Bearer auth_data: %#v", t2Data)
	}

	// -------------------------------------------------------------------------
	// 3. Auth Header Dual Support (Bearer + Raw) & Unauthenticated 401
	// -------------------------------------------------------------------------
	wUnauth, bodyUnauth := env.doV1(http.MethodGet, pfx+"/api/v1/user/info", "", nil, nil)
	if wUnauth.Code != http.StatusUnauthorized || bodyUnauth["status"] != "fail" {
		t.Fatalf("unauthenticated /user/info expected 401 status=fail, got %d %s", wUnauth.Code, wUnauth.Body.String())
	}

	// Raw Authorization: <token> without "Bearer " prefix MUST succeed!
	wInfoRaw, bodyInfoRaw := env.doV1(http.MethodGet, pfx+"/api/v1/user/info", rawToken, nil, nil)
	assertV1Envelope(t, "user/info (raw token)", wInfoRaw, bodyInfoRaw)

	// Authorization: Bearer <token> MUST succeed and return expired_at: null (NOT 0!)
	wInfo, bodyInfo := env.doV1(http.MethodGet, pfx+"/api/v1/user/info", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/info (Bearer)", wInfo, bodyInfo)
	infoData := bodyInfo["data"].(map[string]any)
	if infoData["email"] != userEmail || infoData["uuid"].(string) == "" {
		t.Fatalf("unexpected user/info email/uuid: %#v", infoData)
	}
	if expVal, exists := infoData["expired_at"]; !exists || expVal != nil {
		t.Fatalf("new user expired_at MUST be JSON null (not 0), got exists=%v val=%#v", exists, expVal)
	}
	if infoData["avatar_url"] != "" {
		t.Fatalf("expected empty neutral avatar_url, got %#v", infoData["avatar_url"])
	}

	// GET /user/checkLogin (anonymous vs authenticated)
	wCLAnon, bodyCLAnon := env.doV1(http.MethodGet, pfx+"/api/v1/user/checkLogin", "", nil, nil)
	assertV1Envelope(t, "user/checkLogin anon", wCLAnon, bodyCLAnon)
	if bodyCLAnon["data"].(map[string]any)["is_login"] != false {
		t.Fatalf("anon checkLogin expected is_login=false, got %#v", bodyCLAnon["data"])
	}
	wCLAuth, bodyCLAuth := env.doV1(http.MethodGet, pfx+"/api/v1/user/checkLogin", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/checkLogin auth", wCLAuth, bodyCLAuth)
	if bodyCLAuth["data"].(map[string]any)["is_login"] != true {
		t.Fatalf("auth checkLogin expected is_login=true, got %#v", bodyCLAuth["data"])
	}

	// GET /user/getSubscribe -> returns stealth /feed/<token> URL and expired_at: null
	wSub, bodySub := env.doV1(http.MethodGet, pfx+"/api/v1/user/getSubscribe", bearerAuth, nil, map[string]string{
		"Host": "v5.yamatu.xyz:7001",
	})
	assertV1Envelope(t, "user/getSubscribe", wSub, bodySub)
	subData := bodySub["data"].(map[string]any)
	subURL, _ := subData["subscribe_url"].(string)
	if !strings.Contains(subURL, "/feed/") || strings.Contains(subURL, "/api/v1/client/subscribe") || strings.Contains(subURL, "/s/") {
		t.Fatalf("subscribe_url MUST use stealth /feed/<token>, got %q", subURL)
	}
	if subData["expired_at"] != nil {
		t.Fatalf("getSubscribe expired_at MUST be null when <=0, got %#v", subData["expired_at"])
	}

	// GET /user/resetSecurity -> raw string subscribe_url with rotated token
	oldSubToken := subData["token"].(string)
	wReset, bodyReset := env.doV1(http.MethodGet, pfx+"/api/v1/user/resetSecurity", bearerAuth, nil, map[string]string{
		"Host": "v5.yamatu.xyz:7001",
	})
	assertV1Envelope(t, "user/resetSecurity", wReset, bodyReset)
	newSubURL, ok := bodyReset["data"].(string)
	if !ok || !strings.Contains(newSubURL, "/feed/") || strings.HasSuffix(newSubURL, oldSubToken) {
		t.Fatalf("resetSecurity expected rotated subscribe_url string, got %#v", bodyReset["data"])
	}

	// POST /user/update with integer 0/1 (flexBool!) AND boolean true/false
	wUpdInt, bodyUpdInt := env.doV1(http.MethodPost, pfx+"/api/v1/user/update", bearerAuth, map[string]any{
		"remind_traffic": 0,
		"remind_expire":  0,
	}, nil)
	assertV1Envelope(t, "user/update (int 0/1)", wUpdInt, bodyUpdInt)
	var usr model.User
	_ = env.db.Where("email = ?", userEmail).First(&usr).Error
	if usr.RemindTraffic || usr.RemindExpire {
		t.Fatalf("expected remind flags to become false via int 0, got traffic=%v expire=%v", usr.RemindTraffic, usr.RemindExpire)
	}
	wUpdBool, bodyUpdBool := env.doV1(http.MethodPost, pfx+"/api/v1/user/update", bearerAuth, map[string]any{
		"remind_traffic": true,
		"remind_expire":  1,
	}, nil)
	assertV1Envelope(t, "user/update (bool/int)", wUpdBool, bodyUpdBool)
	_ = env.db.Where("email = ?", userEmail).First(&usr).Error
	if !usr.RemindTraffic || !usr.RemindExpire {
		t.Fatalf("expected remind flags to become true, got traffic=%v expire=%v", usr.RemindTraffic, usr.RemindExpire)
	}

	// POST /user/changePassword & POST /user/getQuickLoginUrl
	wChPw, bodyChPw := env.doV1(http.MethodPost, pfx+"/api/v1/user/changePassword", bearerAuth, map[string]any{
		"old_password": newPass,
		"new_password": "FinalPass789!",
	}, nil)
	assertV1Envelope(t, "user/changePassword", wChPw, bodyChPw)

	wUQL, bodyUQL := env.doV1(http.MethodPost, pfx+"/api/v1/user/getQuickLoginUrl", bearerAuth, map[string]any{
		"redirect": "/orders",
	}, nil)
	assertV1Envelope(t, "user/getQuickLoginUrl", wUQL, bodyUQL)
	if u, _ := bodyUQL["data"].(string); !strings.Contains(u, "code=") {
		t.Fatalf("user/getQuickLoginUrl unexpected url: %#v", bodyUQL["data"])
	}

	// GET /user/getStat & GET /user/comm/config
	wStat, bodyStat := env.doV1(http.MethodGet, pfx+"/api/v1/user/getStat", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/getStat", wStat, bodyStat)
	if statArr, ok := bodyStat["data"].([]any); !ok || len(statArr) != 3 {
		t.Fatalf("user/getStat expected 3-element array, got %#v", bodyStat["data"])
	}

	wCommCfg, bodyCommCfg := env.doV1(http.MethodGet, pfx+"/api/v1/user/comm/config", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/comm/config", wCommCfg, bodyCommCfg)
	if bodyCommCfg["data"].(map[string]any)["currency"] != "CNY" {
		t.Fatalf("unexpected user/comm/config: %#v", bodyCommCfg["data"])
	}

	// -------------------------------------------------------------------------
	// 4. Plans & Coupons (Legacy Cent Fields + GiB + String limit_plan_ids!)
	// -------------------------------------------------------------------------
	wPlans, bodyPlans := env.doV1(http.MethodGet, pfx+"/api/v1/user/plan/fetch", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/plan/fetch", wPlans, bodyPlans)
	plansArr := bodyPlans["data"].([]any)
	if len(plansArr) != 1 {
		t.Fatalf("expected 1 plan, got %d", len(plansArr))
	}
	p0 := plansArr[0].(map[string]any)
	if p0["transfer_enable"].(float64) != 100 {
		t.Fatalf("Plan.transfer_enable must be GiB (100), got %#v", p0["transfer_enable"])
	}
	if p0["month_price"].(float64) != 1999 || p0["year_price"].(float64) != 19999 {
		t.Fatalf("Plan legacy cent prices mismatch: month=%#v year=%#v", p0["month_price"], p0["year_price"])
	}
	if p0["onetime_price"] != nil || p0["quarter_price"] != nil {
		t.Fatalf("disabled plan periods MUST be null (not 0): onetime=%#v quarter=%#v", p0["onetime_price"], p0["quarter_price"])
	}

	// POST /user/coupon/check -> limit_plan_ids MUST be []string (NEVER []int!)
	wCoupon, bodyCoupon := env.doV1(http.MethodPost, pfx+"/api/v1/user/coupon/check", bearerAuth, map[string]any{
		"code":    coupon.Code,
		"plan_id": plan.ID,
	}, nil)
	assertV1Envelope(t, "user/coupon/check", wCoupon, bodyCoupon)
	cData := bodyCoupon["data"].(map[string]any)
	lpIDs, ok := cData["limit_plan_ids"].([]any)
	if !ok || len(lpIDs) != 1 {
		t.Fatalf("coupon limit_plan_ids expected 1-item array, got %#v", cData["limit_plan_ids"])
	}
	if s, isStr := lpIDs[0].(string); !isStr || s != strconv.FormatInt(plan.ID, 10) {
		t.Fatalf("coupon limit_plan_ids elements MUST be JSON strings (Dart `e as String`), got %T %#v", lpIDs[0], lpIDs[0])
	}

	// -------------------------------------------------------------------------
	// 5. Orders & Checkout (String "method":"1" + RAW {"type","data"} NO "status"!)
	// -------------------------------------------------------------------------
	wPM, bodyPM := env.doV1(http.MethodGet, pfx+"/api/v1/user/order/getPaymentMethod", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/order/getPaymentMethod", wPM, bodyPM)
	pmList := bodyPM["data"].([]any)
	if len(pmList) != 1 || int64(pmList[0].(map[string]any)["id"].(float64)) != epayGW.ID {
		t.Fatalf("unexpected payment methods: %#v", pmList)
	}

	// POST /user/order/save -> raw trade_no string
	wOrderSave, bodyOrderSave := env.doV1(http.MethodPost, pfx+"/api/v1/user/order/save", bearerAuth, map[string]any{
		"plan_id":     plan.ID,
		"period":      "month_price",
		"coupon_code": coupon.Code,
	}, nil)
	assertV1Envelope(t, "user/order/save", wOrderSave, bodyOrderSave)
	tradeNo, ok := bodyOrderSave["data"].(string)
	if !ok || tradeNo == "" {
		t.Fatalf("order/save MUST return raw trade_no string in data, got %T %#v", bodyOrderSave["data"], bodyOrderSave["data"])
	}

	// GET /user/order/fetch & GET /user/order/detail
	wOrderFetch, bodyOrderFetch := env.doV1(http.MethodGet, pfx+"/api/v1/user/order/fetch", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/order/fetch", wOrderFetch, bodyOrderFetch)
	ordersArr := bodyOrderFetch["data"].([]any)
	if len(ordersArr) != 1 || ordersArr[0].(map[string]any)["period"] != "month_price" {
		t.Fatalf("order/fetch expected legacy period=month_price, got %#v", ordersArr)
	}

	wOrderDet, bodyOrderDet := env.doV1(http.MethodGet, pfx+"/api/v1/user/order/detail?trade_no="+tradeNo, bearerAuth, nil, nil)
	assertV1Envelope(t, "user/order/detail", wOrderDet, bodyOrderDet)
	ordDet := bodyOrderDet["data"].(map[string]any)
	if ordDet["total_amount"].(float64) != 1499 { // 1999 - 500 coupon
		t.Fatalf("expected discounted total_amount=1499, got %#v", ordDet["total_amount"])
	}
	if ordDet["plan"].(map[string]any)["name"] != "Pro Monthly" {
		t.Fatalf("order/detail missing hydrated plan: %#v", ordDet["plan"])
	}

	// POST /user/order/checkout with STRING "method" -> MUST return raw {"type":1,"data":"https://..."} WITHOUT "status"!
	wCheckout, bodyCheckout := env.doV1(http.MethodPost, pfx+"/api/v1/user/order/checkout", bearerAuth, map[string]any{
		"trade_no": tradeNo,
		"method":   strconv.FormatInt(epayGW.ID, 10), // Dart sends JSON string!
	}, map[string]string{"Host": "v5.yamatu.xyz:7001"})
	if wCheckout.Code != http.StatusOK {
		t.Fatalf("order/checkout failed: %d %s", wCheckout.Code, wCheckout.Body.String())
	}
	if _, hasStatus := bodyCheckout["status"]; hasStatus {
		t.Fatalf("order/checkout MUST NOT emit top-level 'status' key (breaks Dart HttpService._normalizeResponse!), got %s", wCheckout.Body.String())
	}
	if int(bodyCheckout["type"].(float64)) != payment.PayTypeRedirect {
		t.Fatalf("expected checkout type=1 (redirect), got %#v", bodyCheckout["type"])
	}
	if payURL, ok := bodyCheckout["data"].(string); !ok || !strings.HasPrefix(payURL, "https://pay.example.test/submit.php?") {
		t.Fatalf("expected EPay redirect URL in checkout data, got %#v", bodyCheckout["data"])
	}

	// GET /user/order/check & GET /user/order/status (pending)
	wCheck, bodyCheck := env.doV1(http.MethodGet, pfx+"/api/v1/user/order/check?trade_no="+tradeNo, bearerAuth, nil, nil)
	assertV1Envelope(t, "user/order/check", wCheck, bodyCheck)
	if int(bodyCheck["data"].(float64)) != model.OrderStatusPending {
		t.Fatalf("order/check expected 0 (pending), got %#v", bodyCheck["data"])
	}
	wOrdSt, bodyOrdSt := env.doV1(http.MethodGet, pfx+"/api/v1/user/order/status?trade_no="+tradeNo, bearerAuth, nil, nil)
	assertV1Envelope(t, "user/order/status", wOrdSt, bodyOrdSt)
	stObj := bodyOrdSt["data"].(map[string]any)
	if stObj["isPending"] != true || stObj["isSuccess"] != false || stObj["isCanceled"] != false {
		t.Fatalf("unexpected order/status for pending order: %#v", stObj)
	}

	// POST /user/order/cancel
	wCancel, bodyCancel := env.doV1(http.MethodPost, pfx+"/api/v1/user/order/cancel", bearerAuth, map[string]any{
		"trade_no": tradeNo,
	}, nil)
	assertV1Envelope(t, "user/order/cancel", wCancel, bodyCancel)
	wOrdSt2, bodyOrdSt2 := env.doV1(http.MethodGet, pfx+"/api/v1/user/order/status?trade_no="+tradeNo, bearerAuth, nil, nil)
	assertV1Envelope(t, "user/order/status cancelled", wOrdSt2, bodyOrdSt2)
	if bodyOrdSt2["data"].(map[string]any)["isCanceled"] != true {
		t.Fatalf("expected isCanceled=true after cancel, got %#v", bodyOrdSt2["data"])
	}

	// Free / Balance-covered checkout -> raw {"type": -1, "data": true} WITHOUT "status"!
	if err := env.db.Model(&model.User{}).Where("id = ?", usr.ID).Update("balance", 5000).Error; err != nil {
		t.Fatalf("credit balance: %v", err)
	}
	wFreeSave, bodyFreeSave := env.doV1(http.MethodPost, pfx+"/api/v1/user/order/save", bearerAuth, map[string]any{
		"plan_id": plan.ID,
		"period":  "month_price",
	}, nil)
	assertV1Envelope(t, "free order/save", wFreeSave, bodyFreeSave)
	freeTradeNo := bodyFreeSave["data"].(string)

	wFreeCO, bodyFreeCO := env.doV1(http.MethodPost, pfx+"/api/v1/user/order/checkout", bearerAuth, map[string]any{
		"trade_no": freeTradeNo,
		"method":   strconv.FormatInt(epayGW.ID, 10),
	}, nil)
	if wFreeCO.Code != http.StatusOK {
		t.Fatalf("free order/checkout failed: %d %s", wFreeCO.Code, wFreeCO.Body.String())
	}
	if _, hasStatus := bodyFreeCO["status"]; hasStatus {
		t.Fatalf("free order/checkout MUST NOT emit top-level 'status', got %s", wFreeCO.Body.String())
	}
	if int(bodyFreeCO["type"].(float64)) != -1 || bodyFreeCO["data"] != true {
		t.Fatalf("free order/checkout expected {type:-1, data:true}, got %s", wFreeCO.Body.String())
	}

	// Confirm getSubscribe now has active plan hydrated & expired_at > 0!
	wSubAct, bodySubAct := env.doV1(http.MethodGet, pfx+"/api/v1/user/getSubscribe", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/getSubscribe active", wSubAct, bodySubAct)
	subAct := bodySubAct["data"].(map[string]any)
	if subAct["plan"].(map[string]any)["name"] != "Pro Monthly" || subAct["expired_at"].(float64) <= float64(nowUnix) {
		t.Fatalf("expected active plan & future expired_at in getSubscribe, got %#v", subAct)
	}

	// -------------------------------------------------------------------------
	// 6. Invite, Commission & V2Board Aliases (Strict bool status + 5-int stat)
	// -------------------------------------------------------------------------
	// XBoard GET /user/invite/save -> bool true
	wInvSaveGet, bodyInvSaveGet := env.doV1(http.MethodGet, pfx+"/api/v1/user/invite/save", bearerAuth, nil, nil)
	assertV1Envelope(t, "GET user/invite/save", wInvSaveGet, bodyInvSaveGet)
	if okVal, isBool := bodyInvSaveGet["data"].(bool); !isBool || !okVal {
		t.Fatalf("GET invite/save expected bool true, got %#v", bodyInvSaveGet["data"])
	}

	// V2Board alias POST /user/invite/save -> InviteCode object with bool status=false
	wInvSavePost, bodyInvSavePost := env.doV1(http.MethodPost, pfx+"/api/v1/user/invite/save", bearerAuth, nil, nil)
	assertV1Envelope(t, "POST user/invite/save (v2board alias)", wInvSavePost, bodyInvSavePost)
	invPostObj := bodyInvSavePost["data"].(map[string]any)
	if stBool, isBool := invPostObj["status"].(bool); !isBool || stBool {
		t.Fatalf("POST invite/save status MUST be JSON bool false, got %T %#v", invPostObj["status"], invPostObj["status"])
	}

	// GET /user/invite/fetch -> codes[*].status strict JSON bool + stat 5-element int array
	wInvFetch, bodyInvFetch := env.doV1(http.MethodGet, pfx+"/api/v1/user/invite/fetch", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/invite/fetch", wInvFetch, bodyInvFetch)
	invData := bodyInvFetch["data"].(map[string]any)
	codesArr := invData["codes"].([]any)
	if len(codesArr) != 2 {
		t.Fatalf("expected 2 invite codes, got %d", len(codesArr))
	}
	c0 := codesArr[0].(map[string]any)
	if stBool, isBool := c0["status"].(bool); !isBool || stBool {
		t.Fatalf("InviteCode.status MUST be strict JSON bool false, got %T %#v", c0["status"], c0["status"])
	}
	statArr, ok := invData["stat"].([]any)
	if !ok || len(statArr) != 5 {
		t.Fatalf("InviteInfo.stat MUST be 5-element int array, got %#v", invData["stat"])
	}

	// Seed CommissionLog + commission_balance -> test invite/details, comm/fetch, transfer, comm/transfer, withdraw, comm/withdraw
	if err := env.db.Create(&model.CommissionLog{
		InviteUserID: usr.ID,
		UserID:       adminUser.ID,
		TradeNo:      "COMM_TEST_001",
		OrderAmount:  1999,
		GetAmount:    200,
	}).Error; err != nil {
		t.Fatalf("seed CommissionLog: %v", err)
	}
	if err := env.db.Model(&model.User{}).Where("id = ?", usr.ID).Update("commission_balance", 25000).Error; err != nil {
		t.Fatalf("credit commission_balance: %v", err)
	}

	for _, detailsPath := range []string{"/api/v1/user/invite/details?current=1&page_size=10", "/api/v1/user/comm/fetch?current=1&page_size=10"} {
		wDet, bodyDet := env.doV1(http.MethodGet, pfx+detailsPath, bearerAuth, nil, nil)
		assertV1Envelope(t, detailsPath, wDet, bodyDet)
		if int(bodyDet["total"].(float64)) != 1 {
			t.Fatalf("%s expected top-level total=1, got %#v", detailsPath, bodyDet["total"])
		}
		items := bodyDet["data"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["trade_no"] != "COMM_TEST_001" {
			t.Fatalf("%s unexpected items: %#v", detailsPath, items)
		}
	}

	for _, trPath := range []string{"/api/v1/user/transfer", "/api/v1/user/comm/transfer"} {
		wTr, bodyTr := env.doV1(http.MethodPost, pfx+trPath, bearerAuth, map[string]any{
			"transfer_amount": 500,
		}, nil)
		assertV1Envelope(t, trPath, wTr, bodyTr)
		if bodyTr["data"] != true {
			t.Fatalf("%s expected data=true, got %#v", trPath, bodyTr["data"])
		}
	}

	for _, wdPath := range []string{"/api/v1/user/ticket/withdraw", "/api/v1/user/comm/withdraw"} {
		wWd, bodyWd := env.doV1(http.MethodPost, pfx+wdPath, bearerAuth, map[string]any{
			"withdraw_method":  "Alipay",
			"withdraw_account": "payout@example.test",
		}, nil)
		assertV1Envelope(t, wdPath, wWd, bodyWd)
		if bodyWd["data"] != true {
			t.Fatalf("%s expected data=true, got %#v", wdPath, bodyWd["data"])
		}
		// Close the open withdrawal ticket so next ticket test isn't blocked by max-1-open-ticket guard.
		var openTickets []model.Ticket
		_ = env.db.Where("user_id = ? AND status = ?", usr.ID, model.TicketStatusOpen).Find(&openTickets).Error
		for _, ot := range openTickets {
			_ = env.services.Ticket.Close(ctx, ot.ID, &usr.ID)
		}
	}

	// -------------------------------------------------------------------------
	// 7. Notices, Tickets (is_me bool + inverted reply_status!), Knowledge, Servers, Traffic & App
	// -------------------------------------------------------------------------
	wNotice, bodyNotice := env.doV1(http.MethodGet, pfx+"/api/v1/user/notice/fetch?current=1", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/notice/fetch", wNotice, bodyNotice)
	if int(bodyNotice["total"].(float64)) != 1 || len(bodyNotice["data"].([]any)) != 1 {
		t.Fatalf("notice/fetch expected total=1 & 1 item, got total=%#v data=%#v", bodyNotice["total"], bodyNotice["data"])
	}

	// POST /user/ticket/save -> created ticket with reply_status=1 (legacy waiting!)
	wTkSave, bodyTkSave := env.doV1(http.MethodPost, pfx+"/api/v1/user/ticket/save", bearerAuth, map[string]any{
		"subject": "Connection help",
		"level":   1,
		"message": "Need help connecting",
	}, nil)
	assertV1Envelope(t, "user/ticket/save", wTkSave, bodyTkSave)
	tkObj := bodyTkSave["data"].(map[string]any)
	ticketID := int64(tkObj["id"].(float64))
	if int(tkObj["reply_status"].(float64)) != 1 {
		t.Fatalf("new ticket reply_status MUST be 1 (legacy waiting polarity), got %#v", tkObj["reply_status"])
	}

	// GET /user/ticket/fetch (list)
	wTkList, bodyTkList := env.doV1(http.MethodGet, pfx+"/api/v1/user/ticket/fetch", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/ticket/fetch list", wTkList, bodyTkList)
	if len(bodyTkList["data"].([]any)) < 1 {
		t.Fatalf("ticket/fetch list expected >=1 ticket")
	}

	// Admin replies -> reply_status flips to 0 (legacy replied!) and detail messages have strict bool is_me!
	if err := env.services.Ticket.ReplyByAdmin(ctx, adminUser.ID, ticketID, "Try switching node"); err != nil {
		t.Fatalf("ReplyByAdmin: %v", err)
	}
	wTkDet, bodyTkDet := env.doV1(http.MethodGet, fmt.Sprintf("%s/api/v1/user/ticket/fetch?id=%d", pfx, ticketID), bearerAuth, nil, nil)
	assertV1Envelope(t, "user/ticket/fetch detail", wTkDet, bodyTkDet)
	tkDet := bodyTkDet["data"].(map[string]any)
	if int(tkDet["reply_status"].(float64)) != 0 {
		t.Fatalf("replied ticket reply_status MUST be 0 (legacy replied polarity), got %#v", tkDet["reply_status"])
	}
	msgs := tkDet["message"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 ticket messages, got %d", len(msgs))
	}
	m0 := msgs[0].(map[string]any)
	m1 := msgs[1].(map[string]any)
	if b0, ok0 := m0["is_me"].(bool); !ok0 || !b0 {
		t.Fatalf("user message is_me MUST be strict JSON bool true, got %T %#v", m0["is_me"], m0["is_me"])
	}
	if b1, ok1 := m1["is_me"].(bool); !ok1 || b1 {
		t.Fatalf("admin message is_me MUST be strict JSON bool false, got %T %#v", m1["is_me"], m1["is_me"])
	}

	// POST /user/ticket/reply & POST /user/ticket/close
	wTkReply, bodyTkReply := env.doV1(http.MethodPost, pfx+"/api/v1/user/ticket/reply", bearerAuth, map[string]any{
		"id":      ticketID,
		"message": "Thanks, works now!",
	}, nil)
	assertV1Envelope(t, "user/ticket/reply", wTkReply, bodyTkReply)

	wTkClose, bodyTkClose := env.doV1(http.MethodPost, pfx+"/api/v1/user/ticket/close", bearerAuth, map[string]any{
		"id": ticketID,
	}, nil)
	assertV1Envelope(t, "user/ticket/close", wTkClose, bodyTkClose)

	// Knowledge, Traffic Log, Servers & Dedicated App endpoints (+ V2Board alias /app/info)
	wKBCats, bodyKBCats := env.doV1(http.MethodGet, pfx+"/api/v1/user/knowledge/getCategory?language=zh-CN", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/knowledge/getCategory", wKBCats, bodyKBCats)
	if cats := bodyKBCats["data"].([]any); len(cats) != 1 || cats[0] != "Getting Started" {
		t.Fatalf("unexpected knowledge categories: %#v", cats)
	}
	wKBList, bodyKBList := env.doV1(http.MethodGet, pfx+"/api/v1/user/knowledge/fetch?language=zh-CN", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/knowledge/fetch", wKBList, bodyKBList)
	if grpMap := bodyKBList["data"].(map[string]any); len(grpMap["Getting Started"].([]any)) != 1 {
		t.Fatalf("unexpected grouped knowledge: %#v", grpMap)
	}
	wKBDet, bodyKBDet := env.doV1(http.MethodGet, fmt.Sprintf("%s/api/v1/user/knowledge/fetch?id=%d", pfx, kbDoc.ID), bearerAuth, nil, nil)
	assertV1Envelope(t, "user/knowledge/fetch?id=", wKBDet, bodyKBDet)
	if !strings.Contains(bodyKBDet["data"].(map[string]any)["body"].(string), "/feed/") {
		t.Fatalf("knowledge body failed to interpolate subscribe_url: %#v", bodyKBDet["data"])
	}

	wTraffic, bodyTraffic := env.doV1(http.MethodGet, pfx+"/api/v1/user/stat/getTrafficLog", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/stat/getTrafficLog", wTraffic, bodyTraffic)

	wSrv, bodySrv := env.doV1(http.MethodGet, pfx+"/api/v1/user/server/fetch", bearerAuth, nil, nil)
	assertV1Envelope(t, "user/server/fetch", wSrv, bodySrv)

	for _, appEndpoint := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/user/app/fetch"},
		{http.MethodGet, "/api/v1/user/app/info"},
		{http.MethodPost, "/api/v1/user/app/generate"},
		{http.MethodGet, "/api/v1/user/app/getConfig"},
		{http.MethodGet, "/api/v1/user/app/getVersion"},
	} {
		wApp, bodyApp := env.doV1(appEndpoint.method, pfx+appEndpoint.path, bearerAuth, nil, nil)
		assertV1Envelope(t, appEndpoint.method+" "+appEndpoint.path, wApp, bodyApp)
	}
}

// TestMihomoSubscriptionClashMetaAndZeroNodePruning verifies:
//  1. Populated multi-protocol subscription (including vless+xhttp & anytls) via /feed/<token> (UA: FlClash)
//     and via {client_prefix}/api/v1/client/subscribe (UA: v2rayN/6.45) + {client_prefix}/s/<token>.
//  2. Content-Disposition emits BOTH ASCII filename="..." AND filename*=UTF-8''... matching SubscriptionDownloader's regex.
//  3. 0-node ClashMeta subscription cleanly prunes dropped Auto/Fallback group references so Mihomo's
//     validateImportedRawConfig never sees dangling group names!
func TestMihomoSubscriptionClashMetaAndZeroNodePruning(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
		cfg.Routes.SubPrefix = "/feed"
		cfg.Stealth.BrandTitle = "CloudMesh"
	})

	ctx := context.Background()
	grpPopulated, err := env.serverSvc.SaveGroup(ctx, 0, "Populated")
	if err != nil {
		t.Fatalf("SaveGroup populated: %v", err)
	}
	grpEmpty, err := env.serverSvc.SaveGroup(ctx, 0, "Empty")
	if err != nil {
		t.Fatalf("SaveGroup empty: %v", err)
	}

	// Create 3 diverse nodes in grpPopulated: vless+xhttp, anytls, shadowsocks
	if _, err := env.serverSvc.CreateNode(ctx, &model.Server{
		Type:       "vless",
		Name:       "HK-VLESS-XHTTP",
		Host:       "hk-xhttp.example.net",
		Port:       "443",
		ServerPort: 443,
		Rate:       1.0,
		Show:       true,
		GroupIDs:   model.StringIDSlice{strconv.FormatInt(grpPopulated.ID, 10)},
		ProtocolSettings: &model.ProtocolSettings{
			TLSMode: intPtrTest(1),
			Network: strPtrTest("xhttp"),
			NetworkSettings: model.JSONMap{
				"path": "/xh",
				"host": "hk-xhttp.example.net",
				"mode": "auto",
			},
			TLSSettings: &model.TLSSettings{ServerName: strPtrTest("hk-xhttp.example.net")},
		},
	}); err != nil {
		t.Fatalf("CreateNode vless+xhttp: %v", err)
	}
	if _, err := env.serverSvc.CreateNode(ctx, &model.Server{
		Type:       "anytls",
		Name:       "SG-AnyTLS",
		Host:       "sg-anytls.example.net",
		Port:       "8443",
		ServerPort: 8443,
		Rate:       1.0,
		Show:       true,
		GroupIDs:   model.StringIDSlice{strconv.FormatInt(grpPopulated.ID, 10)},
		ProtocolSettings: &model.ProtocolSettings{
			TLS: &model.TLSSettings{ServerName: strPtrTest("sg-anytls.example.net")},
		},
	}); err != nil {
		t.Fatalf("CreateNode anytls: %v", err)
	}
	if _, err := env.serverSvc.CreateNode(ctx, &model.Server{
		Type:       "shadowsocks",
		Name:       "JP-SS",
		Host:       "jp-ss.example.net",
		Port:       "8388",
		ServerPort: 8388,
		Rate:       1.0,
		Show:       true,
		GroupIDs:   model.StringIDSlice{strconv.FormatInt(grpPopulated.ID, 10)},
		ProtocolSettings: &model.ProtocolSettings{
			Cipher: strPtrTest("aes-256-gcm"),
		},
	}); err != nil {
		t.Fatalf("CreateNode ss: %v", err)
	}

	exp := time.Now().Add(30 * 24 * time.Hour).Unix()
	makeSubUser := func(email string, gid int64) *model.User {
		tok, _ := crypto.GenerateSubToken()
		u := &model.User{
			Email:          email,
			Password:       "x",
			UUID:           crypto.GenerateUUID(),
			Token:          tok,
			GroupID:        int64PtrTest(gid),
			TransferEnable: 100 * (1 << 30),
			U:              1024,
			D:              2048,
			ExpiredAt:      &exp,
		}
		if err := env.db.Create(u).Error; err != nil {
			t.Fatalf("create sub user %s: %v", email, err)
		}
		return u
	}

	uPop := makeSubUser("sub-pop@example.test", grpPopulated.ID)
	uEmpty := makeSubUser("sub-empty@example.test", grpEmpty.ID)

	// 1. Populated subscription via native stealth /feed/<token> with User-Agent: FlClash
	reqPop := httptest.NewRequest(http.MethodGet, "/feed/"+uPop.Token, nil)
	reqPop.Host = "v5.yamatu.xyz:7001"
	reqPop.Header.Set("User-Agent", "FlClash")
	wPop := httptest.NewRecorder()
	env.router.ServeHTTP(wPop, reqPop)
	if wPop.Code != http.StatusOK {
		t.Fatalf("GET /feed/<token> status=%d body=%s", wPop.Code, wPop.Body.String())
	}

	// Verify Subscription-Userinfo & Content-Disposition filename= regex used by Xboard-Mihomo SubscriptionDownloader
	if ui := wPop.Header().Get("Subscription-Userinfo"); !strings.Contains(ui, "upload=1024; download=2048;") {
		t.Fatalf("unexpected Subscription-Userinfo: %q", ui)
	}
	cd := wPop.Header().Get("Content-Disposition")
	reMihomoFilename := regexp.MustCompile(`filename="?([^";\n]+)"?`)
	m := reMihomoFilename.FindStringSubmatch(cd)
	if len(m) < 2 || m[1] != "CloudMesh" || !strings.Contains(cd, "filename*=UTF-8''CloudMesh") {
		t.Fatalf("Content-Disposition must emit both ASCII filename and filename*=UTF-8'', got %q", cd)
	}

	var docPop map[string]any
	if err := yaml.Unmarshal(wPop.Body.Bytes(), &docPop); err != nil {
		t.Fatalf("invalid ClashMeta YAML: %v\n%s", err, wPop.Body.String())
	}
	proxiesPop := docPop["proxies"].([]any)
	if len(proxiesPop) != 3 {
		t.Fatalf("expected 3 proxies (vless+xhttp, anytls, ss), got %d", len(proxiesPop))
	}
	foundXHTTP, foundAnyTLS := false, false
	for _, rawP := range proxiesPop {
		pm := rawP.(map[string]any)
		if pm["type"] == "vless" && pm["network"] == "xhttp" {
			if _, ok := pm["xhttp-opts"].(map[string]any); ok {
				foundXHTTP = true
			}
		}
		if pm["type"] == "anytls" {
			foundAnyTLS = true
		}
	}
	if !foundXHTTP || !foundAnyTLS {
		t.Fatalf("ClashMeta YAML missing vless+xhttp (%v) or anytls (%v):\n%s", foundXHTTP, foundAnyTLS, wPop.Body.String())
	}

	// 2. Client prefix subscription aliases: /c8x2/api/v1/client/subscribe?token= (UA: v2rayN/6.45) & /c8x2/s/<token>
	reqV2Ray := httptest.NewRequest(http.MethodGet, "/c8x2/api/v1/client/subscribe?token="+uPop.Token, nil)
	reqV2Ray.Header.Set("User-Agent", "v2rayN/6.45")
	wV2Ray := httptest.NewRecorder()
	env.router.ServeHTTP(wV2Ray, reqV2Ray)
	if wV2Ray.Code != http.StatusOK {
		t.Fatalf("/c8x2/api/v1/client/subscribe status=%d", wV2Ray.Code)
	}
	decodedURIs, err := base64.StdEncoding.DecodeString(strings.TrimSpace(wV2Ray.Body.String()))
	if err != nil || !strings.Contains(string(decodedURIs), "ss://") || !strings.Contains(string(decodedURIs), "vless://") {
		t.Fatalf("expected base64 share URIs, got err=%v decoded=%q", err, string(decodedURIs))
	}

	reqShort := httptest.NewRequest(http.MethodGet, "/c8x2/s/"+uPop.Token, nil)
	reqShort.Header.Set("User-Agent", "FlClash")
	wShort := httptest.NewRecorder()
	env.router.ServeHTTP(wShort, reqShort)
	if wShort.Code != http.StatusOK || !strings.Contains(wShort.Body.String(), "anytls") {
		t.Fatalf("/c8x2/s/<token> failed: status=%d", wShort.Code)
	}

	// 3. 0-Node ClashMeta Subscription -> ZERO dangling group references (passes Mihomo validateImportedRawConfig!)
	reqEmpty := httptest.NewRequest(http.MethodGet, "/feed/"+uEmpty.Token, nil)
	reqEmpty.Header.Set("User-Agent", "FlClash")
	wEmpty := httptest.NewRecorder()
	env.router.ServeHTTP(wEmpty, reqEmpty)
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("0-node GET /feed/<token> status=%d", wEmpty.Code)
	}

	var docEmpty map[string]any
	if err := yaml.Unmarshal(wEmpty.Body.Bytes(), &docEmpty); err != nil {
		t.Fatalf("0-node invalid YAML: %v", err)
	}
	if pList, ok := docEmpty["proxies"].([]any); ok && len(pList) != 0 {
		t.Fatalf("0-node expected empty proxies, got %d", len(pList))
	}

	validTargets := map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true}
	groupsEmpty := docEmpty["proxy-groups"].([]any)
	for _, g := range groupsEmpty {
		gm := g.(map[string]any)
		if name, ok := gm["name"].(string); ok {
			validTargets[name] = true
		}
	}
	if len(groupsEmpty) == 0 {
		t.Fatalf("0-node expected at least the select proxy group with DIRECT fallback")
	}
	for _, g := range groupsEmpty {
		gm := g.(map[string]any)
		pRefs := gm["proxies"].([]any)
		if len(pRefs) == 0 {
			t.Fatalf("0-node group %q has empty proxies list", gm["name"])
		}
		for _, ref := range pRefs {
			refStr := ref.(string)
			if !validTargets[refStr] {
				t.Fatalf("0-node group %q has dangling reference %q (would fail Mihomo validateImportedRawConfig!)\nYAML:\n%s",
					gm["name"], refStr, wEmpty.Body.String())
			}
		}
	}

	// 4. Non-ASCII brand name Content-Disposition fallback test
	_ = env.services.Setting.SaveBatch(ctx, map[string]any{"app_name": "云端网络"})
	reqCN := httptest.NewRequest(http.MethodGet, "/feed/"+uPop.Token, nil)
	reqCN.Header.Set("User-Agent", "FlClash")
	wCN := httptest.NewRecorder()
	env.router.ServeHTTP(wCN, reqCN)
	cdCN := wCN.Header().Get("Content-Disposition")
	if !strings.Contains(cdCN, `filename="Profile"`) || !strings.Contains(cdCN, "filename*=UTF-8''") {
		t.Fatalf("non-ASCII brand Content-Disposition fallback mismatch: %q", cdCN)
	}
}

// TestMihomoDualModeStealthAndCombinedBridges verifies:
//  1. Mode A (routes.client_prefix="/c8x2", client_bridge.enabled=false):
//     /c8x2/api/v1/* works, unmatched /c8x2/* returns NeutralNotFound (never SPA HTML),
//     and ALL root /api/v1/* and /s/* paths return byte-for-byte identical NeutralNotFound!
//  2. Mode B (legacy_bridge.client_bridge.enabled=true with host/CIDR/UA/header/sunset gates):
//     Matching Xboard-Mihomo requests succeed (200), while scanner UAs / wrong host / wrong IP / missing header
//     receive byte-for-byte identical NeutralNotFound!
//  3. Combined test with node_bridge + sub_bridge + client_bridge + client_prefix ALL enabled simultaneously:
//     ZERO Gin route registration panic and every bridge works concurrently!
func TestMihomoDualModeStealthAndCombinedBridges(t *testing.T) {
	// --- Mode A: Stealth Prefix Only (0/12 FOFA on root) ---
	t.Run("mode_a_stealth_prefix_zero_root_exposure", func(t *testing.T) {
		env := newFullTestEnv(t, func(cfg *config.Config) {
			cfg.Routes.ClientPrefix = "/c8x2"
			cfg.LegacyBridge.ClientBridge.Enabled = false
			cfg.LegacyBridge.NodeBridge.Enabled = false
			cfg.LegacyBridge.SubBridge.Enabled = false
		})

		baseline := httptest.NewRecorder()
		env.router.ServeHTTP(baseline, httptest.NewRequest(http.MethodGet, "/totally-random-probe-404", nil))
		if baseline.Code != http.StatusNotFound {
			t.Fatalf("expected 404 baseline, got %d", baseline.Code)
		}

		// Stealth prefix works
		wOK, bodyOK := env.doV1(http.MethodGet, "/c8x2/api/v1/guest/comm/config", "", nil, nil)
		assertV1Envelope(t, "Mode A /c8x2/api/v1/guest/comm/config", wOK, bodyOK)

		// Unmatched path under client_prefix MUST return NeutralNotFound (NEVER SPA index.html!)
		wUnmatched := httptest.NewRecorder()
		env.router.ServeHTTP(wUnmatched, httptest.NewRequest(http.MethodGet, "/c8x2/does-not-exist", nil))
		if wUnmatched.Code != http.StatusNotFound || wUnmatched.Body.String() != baseline.Body.String() {
			t.Fatalf("unmatched client_prefix path leaked non-404 response: code=%d body=%q", wUnmatched.Code, wUnmatched.Body.String())
		}

		// ALL root legacy paths MUST return byte-for-byte NeutralNotFound
		rootProbes := []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/v1/guest/comm/config"},
			{http.MethodPost, "/api/v1/passport/auth/login"},
			{http.MethodGet, "/api/v1/user/info"},
			{http.MethodGet, "/api/v1/client/subscribe?token=0123456789abcdef0123456789abcdef"},
			{http.MethodGet, "/s/0123456789abcdef0123456789abcdef"},
		}
		for _, tc := range rootProbes {
			w := httptest.NewRecorder()
			env.router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
			if w.Code != http.StatusNotFound || w.Body.String() != baseline.Body.String() {
				t.Errorf("root probe %s %s leaked: code=%d body=%q", tc.method, tc.path, w.Code, w.Body.String())
			}
		}
	})

	// --- Mode B: Opt-In Bare-Origin Client Bridge with Full Stealth Gates ---
	t.Run("mode_b_bare_origin_client_bridge_gates", func(t *testing.T) {
		const secretUA = "Mozilla/5.0 (compatible; MIHOMO_SECRET_9942)"
		const racingUA = "FlClash/1.0 (Domain Racing Test)"

		env := newFullTestEnv(t, func(cfg *config.Config) {
			cfg.Routes.ClientPrefix = ""
			cfg.LegacyBridge.ClientBridge = config.ClientBridgeConfig{
				Enabled:           true,
				AllowedHosts:      []string{"v5.yamatu.xyz"},
				AllowedCIDRs:      []string{"127.0.0.1/32", "10.0.0.0/8"},
				AllowedUserAgents: []string{secretUA, racingUA},
				RequireHeader:     "X-Client-Gate",
				RequireValue:      "gate-secret-xyz",
				SunsetAt:          "2099-01-01T00:00:00Z",
			}
		})

		baseline := httptest.NewRecorder()
		env.router.ServeHTTP(baseline, httptest.NewRequest(http.MethodGet, "/random-unknown-baseline", nil))

		// Matching Xboard-Mihomo requests succeed (both racingUA and secretUA)
		for _, ua := range []string{racingUA, secretUA} {
			w, body := env.doV1(http.MethodGet, "/api/v1/guest/comm/config", "", nil, map[string]string{
				"Host":          "v5.yamatu.xyz:7001",
				"User-Agent":    ua,
				"X-Client-Gate": "gate-secret-xyz",
				"RemoteAddr":    "127.0.0.1:44444",
			})
			assertV1Envelope(t, "Mode B valid UA="+ua, w, body)
		}

		// Every single gate violation MUST return byte-for-byte NeutralNotFound (404)
		deniedCases := []struct {
			name    string
			headers map[string]string
		}{
			{
				name: "scanner_curl_ua",
				headers: map[string]string{
					"Host": "v5.yamatu.xyz:7001", "User-Agent": "curl/8.4.0", "X-Client-Gate": "gate-secret-xyz", "RemoteAddr": "127.0.0.1:1234",
				},
			},
			{
				name: "generic_mozilla_ua",
				headers: map[string]string{
					"Host": "v5.yamatu.xyz:7001", "User-Agent": "Mozilla/5.0", "X-Client-Gate": "gate-secret-xyz", "RemoteAddr": "127.0.0.1:1234",
				},
			},
			{
				name: "wrong_host",
				headers: map[string]string{
					"Host": "scanner.example.org", "User-Agent": secretUA, "X-Client-Gate": "gate-secret-xyz", "RemoteAddr": "127.0.0.1:1234",
				},
			},
			{
				name: "wrong_cidr_ip",
				headers: map[string]string{
					"Host": "v5.yamatu.xyz:7001", "User-Agent": secretUA, "X-Client-Gate": "gate-secret-xyz", "RemoteAddr": "203.0.113.55:1234",
				},
			},
			{
				name: "missing_gate_header",
				headers: map[string]string{
					"Host": "v5.yamatu.xyz:7001", "User-Agent": secretUA, "RemoteAddr": "127.0.0.1:1234",
				},
			},
			{
				name: "wrong_gate_header_value",
				headers: map[string]string{
					"Host": "v5.yamatu.xyz:7001", "User-Agent": secretUA, "X-Client-Gate": "wrong-secret", "RemoteAddr": "127.0.0.1:1234",
				},
			},
		}
		for _, tc := range deniedCases {
			w, _ := env.doV1(http.MethodGet, "/api/v1/guest/comm/config", "", nil, tc.headers)
			if w.Code != http.StatusNotFound || w.Body.String() != baseline.Body.String() {
				t.Errorf("denied case %s expected byte-for-byte NeutralNotFound, got code=%d body=%q", tc.name, w.Code, w.Body.String())
			}
		}

		// Past sunset_at MUST automatically shut off bridge with NeutralNotFound!
		envExpired := newFullTestEnv(t, func(cfg *config.Config) {
			cfg.LegacyBridge.ClientBridge = config.ClientBridgeConfig{
				Enabled:  true,
				SunsetAt: "2020-01-01T00:00:00Z",
			}
		})
		wExp, _ := envExpired.doV1(http.MethodGet, "/api/v1/guest/comm/config", "", nil, nil)
		if wExp.Code != http.StatusNotFound || wExp.Body.String() != baseline.Body.String() {
			t.Fatalf("expired sunset_at client_bridge expected NeutralNotFound, got %d %q", wExp.Code, wExp.Body.String())
		}
	})

	// --- Combined Test: ALL 3 Legacy Bridges + Stealth ClientPrefix Enabled Simultaneously ---
	t.Run("all_three_bridges_enabled_zero_gin_panic", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("NewRouter panicked when node_bridge + sub_bridge + client_bridge all enabled: %v", r)
			}
		}()

		env := newFullTestEnv(t, func(cfg *config.Config) {
			cfg.Routes.ClientPrefix = "/c8x2"
			cfg.LegacyBridge.NodeBridge = config.LegacyNodeBridgeConfig{
				Enabled:          true,
				EnableV1UniProxy: true,
				EnableV1Tidalab:  true,
				EnableV2Server:   true,
				EnableLegacyWS:   true,
			}
			cfg.LegacyBridge.SubBridge = config.LegacySubBridgeConfig{
				Enabled:      true,
				LegacyPaths:  []string{"/s", "/api/v1/client/subscribe"},
				AllowedHosts: []string{"sub.example.test"},
			}
			cfg.LegacyBridge.ClientBridge = config.ClientBridgeConfig{
				Enabled:           true,
				AllowedHosts:      []string{"v5.yamatu.xyz"},
				AllowedUserAgents: []string{"FlClash"},
			}
		})

		// Seed node + user for live verification across all bridges simultaneously
		ctx := context.Background()
		_ = env.services.Setting.SaveBatch(ctx, map[string]any{"server_token": "bridge-tok-999"})
		grp, _ := env.serverSvc.SaveGroup(ctx, 0, "G1")
		srv, _ := env.serverSvc.CreateNode(ctx, &model.Server{
			Type:       "shadowsocks",
			Name:       "Node1",
			Host:       "n1.example.test",
			Port:       "8388",
			ServerPort: 8388,
			Rate:       1.0,
			Show:       true,
			GroupIDs:   model.StringIDSlice{strconv.FormatInt(grp.ID, 10)},
			ProtocolSettings: &model.ProtocolSettings{Cipher: strPtrTest("aes-256-gcm")},
		})
		exp := time.Now().Add(24 * time.Hour).Unix()
		tok, _ := crypto.GenerateSubToken()
		_ = env.db.Create(&model.User{
			Email:          "combo@example.test",
			Password:       "x",
			UUID:           crypto.GenerateUUID(),
			Token:          tok,
			GroupID:        &grp.ID,
			TransferEnable: 10 << 30,
			ExpiredAt:      &exp,
		}).Error

		// 1. Node bridge works
		wNode := httptest.NewRecorder()
		env.router.ServeHTTP(wNode, httptest.NewRequest(http.MethodGet,
			fmt.Sprintf("/api/v1/server/UniProxy/config?token=bridge-tok-999&node_id=%d&node_type=shadowsocks", srv.ID), nil))
		if wNode.Code != http.StatusOK {
			t.Fatalf("combined node_bridge failed: %d %s", wNode.Code, wNode.Body.String())
		}

		// 2. Sub bridge host works on shared /api/v1/client/subscribe AND /s/:token
		reqSub := httptest.NewRequest(http.MethodGet, "/api/v1/client/subscribe?token="+tok, nil)
		reqSub.Host = "sub.example.test"
		reqSub.Header.Set("User-Agent", "v2rayN/6.45")
		wSub := httptest.NewRecorder()
		env.router.ServeHTTP(wSub, reqSub)
		if wSub.Code != http.StatusOK {
			t.Fatalf("combined sub_bridge failed: %d", wSub.Code)
		}

		// 3. Client bridge UA+host works on /api/v1/guest/comm/config AND shared /s/:token
		wCli, bodyCli := env.doV1(http.MethodGet, "/api/v1/guest/comm/config", "", nil, map[string]string{
			"Host":       "v5.yamatu.xyz:7001",
			"User-Agent": "FlClash/1.0 (Domain Racing Test)",
		})
		assertV1Envelope(t, "combined client_bridge", wCli, bodyCli)

		reqCliSub := httptest.NewRequest(http.MethodGet, "/s/"+tok, nil)
		reqCliSub.Host = "v5.yamatu.xyz:7001"
		reqCliSub.Header.Set("User-Agent", "FlClash")
		wCliSub := httptest.NewRecorder()
		env.router.ServeHTTP(wCliSub, reqCliSub)
		if wCliSub.Code != http.StatusOK {
			t.Fatalf("combined client_bridge /s/:token failed: %d", wCliSub.Code)
		}

		// 4. Scanner failing BOTH sub_bridge and client_bridge on /s/:token gets NeutralNotFound (404)
		reqScan := httptest.NewRequest(http.MethodGet, "/s/"+tok, nil)
		reqScan.Host = "evil.example.org"
		reqScan.Header.Set("User-Agent", "curl/8.0")
		wScan := httptest.NewRecorder()
		env.router.ServeHTTP(wScan, reqScan)
		if wScan.Code != http.StatusNotFound {
			t.Fatalf("scanner failing both bridges on /s/:token expected 404, got %d", wScan.Code)
		}

		// 5. Stealth client_prefix works simultaneously
		wPfx, bodyPfx := env.doV1(http.MethodGet, "/c8x2/api/v1/guest/comm/config", "", nil, nil)
		assertV1Envelope(t, "combined stealth /c8x2", wPfx, bodyPfx)
	})
}
