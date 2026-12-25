package handler_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/payment"
)

func generateHandlerTestRSAKeys(t *testing.T) (*rsa.PrivateKey, string, *rsa.PrivateKey, string) {
	t.Helper()
	mPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate merchant key: %v", err)
	}
	pPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate platform key: %v", err)
	}
	mDER, err := x509.MarshalPKCS8PrivateKey(mPriv)
	if err != nil {
		t.Fatalf("marshal merchant pkcs8: %v", err)
	}
	pDER, err := x509.MarshalPKIXPublicKey(&pPriv.PublicKey)
	if err != nil {
		t.Fatalf("marshal platform pkix: %v", err)
	}
	return mPriv, base64.StdEncoding.EncodeToString(mDER), pPriv, base64.StdEncoding.EncodeToString(pDER)
}

func TestHTTPEPayDriverSchemaContract(t *testing.T) {
	env := newFullTestEnv(t, nil)
	adminTok := env.createAdmin("admin-schema@example.com", "AdminPass123!")
	console := env.cfg.Routes.APIPrefix + env.cfg.Routes.ConsolePrefix

	w, body := env.doJSON(http.MethodGet, console+"/gateways/drivers/EPay/schema", adminTok, nil)
	mustOK(t, w, body, "get EPay schema")

	fieldsRaw, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("expected schema slice, got %T", body["data"])
	}
	byKey := make(map[string]map[string]any, len(fieldsRaw))
	for _, item := range fieldsRaw {
		m := mustMap(t, item)
		byKey[m["key"].(string)] = m
	}

	wantTypes := map[string]struct {
		typ      string
		required bool
		def      string
	}{
		"url":                  {"text", true, ""},
		"pid":                  {"text", true, ""},
		"api_version":          {"select", false, "auto"},
		"api_mode":             {"select", false, "submit"},
		"key":                  {"secret", false, ""},
		"merchant_private_key": {"textarea", false, ""},
		"platform_public_key":  {"textarea", false, ""},
		"type":                 {"text", false, ""},
	}
	for k, spec := range wantTypes {
		f, exists := byKey[k]
		if !exists {
			t.Fatalf("EPay schema missing required key %q", k)
		}
		if f["type"] != spec.typ {
			t.Fatalf("field %q type=%v, want %q", k, f["type"], spec.typ)
		}
		if f["required"] != spec.required {
			t.Fatalf("field %q required=%v, want %v", k, f["required"], spec.required)
		}
		if spec.def != "" && f["default"] != spec.def {
			t.Fatalf("field %q default=%v, want %q", k, f["default"], spec.def)
		}
	}

	// Verify select options values
	apiVerOpts := byKey["api_version"]["options"].([]any)
	if len(apiVerOpts) != 3 {
		t.Fatalf("expected 3 api_version options, got %d", len(apiVerOpts))
	}
	apiModeOpts := byKey["api_mode"]["options"].([]any)
	if len(apiModeOpts) != 2 {
		t.Fatalf("expected 2 api_mode options, got %d", len(apiModeOpts))
	}
}

func TestHTTPEPayV2RSAWebhookEndToEndAndTerminalStates(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.PortalPrefix = "/portal"
	})
	ctx := context.Background()
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix

	adminTok := env.createAdmin("admin-epayv2@example.com", "AdminPass123!")
	user, userTok, _ := env.seedUserAndLogin("buyer-epayv2@example.com", "UserPass123!", false, false)

	// Enable force_https with http:// app_url on custom port :7001
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"app_url":     "http://v5.yamatu.xyz:7001",
		"force_https": true,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	// Seed group + plan
	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "EPayV2-Group"})
	mustOK(t, w, body, "group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"name": "EPayV2-Plan", "group_id": groupID, "transfer_enable": 100, "show": true, "sell": true, "renew": true,
		"prices": map[string]any{"monthly": 1999},
	})
	mustOK(t, w, body, "plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	_, mPrivRaw, pPriv, pPubRaw := generateHandlerTestRSAKeys(t)

	// Create EPay V2 RSA gateway with bare notify_domain containing custom port + accidental path
	w, body = env.doJSON(http.MethodPost, console+"/gateways", adminTok, map[string]any{
		"name":          "Dalipay V2",
		"driver":        "EPay",
		"notify_domain": "cb.yamatu.xyz:7001/accidental/path",
		"enable":        true,
		"config": map[string]any{
			"url":                  "https://dalipay.gxftqd.com/api/pay/submit",
			"pid":                  "1000001",
			"api_version":          "auto",
			"api_mode":             "submit",
			"merchant_private_key": mPrivRaw,
			"platform_public_key":  pPubRaw,
		},
	})
	mustOK(t, w, body, "create EPay V2 gateway")
	gwData := mustMap(t, body["data"])
	gwID := int64(gwData["id"].(float64))
	gwUUID := gwData["uuid"].(string)
	wantNotifyURL := fmt.Sprintf("https://cb.yamatu.xyz:7001%s/pay/EPay/%s", env.cfg.Routes.HookPrefix, gwUUID)
	if gwData["notify_url"] != wantNotifyURL {
		t.Fatalf("gateway notify_url = %q, want %q", gwData["notify_url"], wantNotifyURL)
	}

	// 1. Order #1: Checkout + V2 POST webhook WITHOUT trade_status (Dalipay /doc/pay_notify.html)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", userTok, map[string]any{"plan_id": planID, "period": "monthly"})
	mustOK(t, w, body, "create order 1")
	tradeNo1 := mustMap(t, body["data"])["trade_no"].(string)

	w, body = env.doJSON(http.MethodPost, api+"/me/orders/"+tradeNo1+"/pay", userTok, map[string]any{"gateway_id": gwID})
	mustOK(t, w, body, "checkout order 1")
	payURL1 := mustMap(t, body["data"])["payload"].(string)
	parsedPay1, err := url.Parse(payURL1)
	if err != nil {
		t.Fatalf("parse payURL1: %v", err)
	}
	if parsedPay1.Query().Get("notify_url") != wantNotifyURL {
		t.Fatalf("checkout notify_url = %q, want %q", parsedPay1.Query().Get("notify_url"), wantNotifyURL)
	}
	// Verify force_https upgraded http://v5.yamatu.xyz:7001 -> https://v5.yamatu.xyz:7001 AND honored portal_prefix=/portal!
	wantReturnURL1 := "https://v5.yamatu.xyz:7001/portal/orders/" + tradeNo1
	if parsedPay1.Query().Get("return_url") != wantReturnURL1 {
		t.Fatalf("checkout return_url = %q, want %q", parsedPay1.Query().Get("return_url"), wantReturnURL1)
	}

	nowStr := strconv.FormatInt(time.Now().Unix(), 10)
	v2PostParams := map[string]string{
		"pid":          "1000001",
		"trade_no":     "DALI20261225990001",
		"out_trade_no": tradeNo1,
		"type":         "alipay",
		"name":         tradeNo1,
		"money":        "19.99",
		"timestamp":    nowStr,
	}
	sig1, err := payment.SignEPayRSA(pPriv, v2PostParams)
	if err != nil {
		t.Fatalf("SignEPayRSA: %v", err)
	}
	postForm := url.Values{}
	for k, v := range v2PostParams {
		postForm.Set(k, v)
	}
	postForm.Set("sign", sig1)
	postForm.Set("sign_type", "RSA")

	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s/pay/EPay/%s", env.cfg.Routes.HookPrefix, gwUUID), strings.NewReader(postForm.Encode()))
	req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec1 := httptest.NewRecorder()
	env.router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || rec1.Body.String() != "success" {
		t.Fatalf("V2 POST webhook failed: status=%d body=%q", rec1.Code, rec1.Body.String())
	}

	// Prove order settled with REAL gateway callback_no (NOT "manual_payment")!
	var settledOrder1 model.Order
	if err := env.db.Where("trade_no = ?", tradeNo1).First(&settledOrder1).Error; err != nil {
		t.Fatalf("load settled order 1: %v", err)
	}
	if settledOrder1.Status != model.OrderStatusCompleted {
		t.Fatalf("expected order 1 status=%d, got %d", model.OrderStatusCompleted, settledOrder1.Status)
	}
	if settledOrder1.CallbackNo == nil || *settledOrder1.CallbackNo != "DALI20261225990001" || *settledOrder1.CallbackNo == "manual_payment" {
		t.Fatalf("expected real gateway callback_no DALI20261225990001, got %v", settledOrder1.CallbackNo)
	}

	// 2. Order #2: V2 multipart/form-data POST webhook settles cleanly!
	_, userTok2, _ := env.seedUserAndLogin("buyer2-epayv2@example.com", "UserPass123!", false, false)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", userTok2, map[string]any{"plan_id": planID, "period": "monthly"})
	mustOK(t, w, body, "create order 2")
	tradeNo2 := mustMap(t, body["data"])["trade_no"].(string)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders/"+tradeNo2+"/pay", userTok2, map[string]any{"gateway_id": gwID})
	mustOK(t, w, body, "checkout order 2")

	mpParams := map[string]string{
		"pid":          "1000001",
		"trade_no":     "DALI20261225990002",
		"out_trade_no": tradeNo2,
		"money":        "19.99",
		"timestamp":    strconv.FormatInt(time.Now().Unix(), 10),
	}
	sig2, _ := payment.SignEPayRSA(pPriv, mpParams)
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	for k, v := range mpParams {
		_ = mw.WriteField(k, v)
	}
	_ = mw.WriteField("sign", sig2)
	_ = mw.WriteField("sign_type", "RSA")
	_ = mw.Close()

	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s/pay/EPay/%s", env.cfg.Routes.HookPrefix, gwUUID), bytes.NewReader(mpBuf.Bytes()))
	req2.Header.Set("Content-Type", mw.FormDataContentType())
	rec2 := httptest.NewRecorder()
	env.router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Body.String() != "success" {
		t.Fatalf("V2 multipart webhook failed: status=%d body=%q", rec2.Code, rec2.Body.String())
	}
	var settledOrder2 model.Order
	env.db.Where("trade_no = ?", tradeNo2).First(&settledOrder2)
	if settledOrder2.Status != model.OrderStatusCompleted || settledOrder2.CallbackNo == nil || *settledOrder2.CallbackNo != "DALI20261225990002" {
		t.Fatalf("order 2 not settled properly: status=%d cb=%v", settledOrder2.Status, settledOrder2.CallbackNo)
	}

	// 3. Cancelled order receiving valid webhook MUST return HTTP 400 "fail" (NOT HTTP 500!)
	_, userTok3, _ := env.seedUserAndLogin("buyer3-epayv2@example.com", "UserPass123!", false, false)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", userTok3, map[string]any{"plan_id": planID, "period": "monthly"})
	mustOK(t, w, body, "create order 3")
	tradeNo3 := mustMap(t, body["data"])["trade_no"].(string)
	w, body = env.doJSON(http.MethodPost, api+"/me/orders/"+tradeNo3+"/cancel", userTok3, nil)
	mustOK(t, w, body, "cancel order 3")

	cancelParams := map[string]string{
		"pid":          "1000001",
		"trade_no":     "DALI-LATE-003",
		"out_trade_no": tradeNo3,
		"money":        "19.99",
		"timestamp":    strconv.FormatInt(time.Now().Unix(), 10),
	}
	sig3, _ := payment.SignEPayRSA(pPriv, cancelParams)
	form3 := url.Values{}
	for k, v := range cancelParams {
		form3.Set(k, v)
	}
	form3.Set("sign", sig3)
	form3.Set("sign_type", "RSA")
	req3 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s/pay/EPay/%s", env.cfg.Routes.HookPrefix, gwUUID), strings.NewReader(form3.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec3 := httptest.NewRecorder()
	env.router.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest || rec3.Body.String() != "fail" {
		t.Fatalf("cancelled order webhook expected 400 'fail', got %d %q", rec3.Code, rec3.Body.String())
	}

	// 4. Discounted order receiving valid replayed webhook MUST return idempotent HTTP 200 "success"
	env.db.Model(&model.Order{}).Where("trade_no = ?", tradeNo1).Update("status", model.OrderStatusDiscounted)
	req4 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s/pay/EPay/%s", env.cfg.Routes.HookPrefix, gwUUID), strings.NewReader(postForm.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec4 := httptest.NewRecorder()
	env.router.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK || rec4.Body.String() != "success" {
		t.Fatalf("discounted order webhook expected idempotent 200 'success', got %d %q", rec4.Code, rec4.Body.String())
	}

	// 5. Verify user 1 actually received the plan after webhook settlement
	var refreshedUser model.User
	env.db.First(&refreshedUser, user.ID)
	if refreshedUser.PlanID == nil || *refreshedUser.PlanID != planID {
		t.Fatalf("expected user 1 to have active plan_id=%d, got %v", planID, refreshedUser.PlanID)
	}
}

func TestHTTPForceHTTPSPreservesCustomPortWithoutAppURL(t *testing.T) {
	env := newFullTestEnv(t, nil)
	ctx := context.Background()
	adminTok := env.createAdmin("admin-https@example.com", "AdminPass123!")
	console := env.cfg.Routes.APIPrefix + env.cfg.Routes.ConsolePrefix

	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"app_url":     "",
		"force_https": true,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	// Create gateway without notify_domain; proxy omitted X-Forwarded-Proto so request appears http:// on :7001
	w, body := env.doJSONWithHeaders(
		http.MethodPost,
		console+"/gateways",
		adminTok,
		map[string]any{
			"name":   "EPay ForceHTTPS",
			"driver": "EPay",
			"enable": true,
			"config": map[string]any{"url": "https://epay.example.com", "pid": "1001", "key": "secret"},
		},
		"v5.yamatu.xyz:7001",
		nil,
	)
	mustOK(t, w, body, "create gateway with force_https")
	notifyURL := mustMap(t, body["data"])["notify_url"].(string)
	if !strings.HasPrefix(notifyURL, "https://v5.yamatu.xyz:7001"+env.cfg.Routes.HookPrefix+"/pay/EPay/") {
		t.Fatalf("force_https failed to upgrade origin while preserving :7001: got %q", notifyURL)
	}
}
