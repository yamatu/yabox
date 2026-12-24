package service

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"yabox/internal/model"
	"yabox/internal/payment"
)

type capturePayDriver struct {
	lastOrder payment.PayOrder
}

func (d *capturePayDriver) Code() string                { return "CaptureMock" }
func (d *capturePayDriver) Name() string                { return "CaptureMock" }
func (d *capturePayDriver) ConfigSchema() []payment.ConfigField { return nil }
func (d *capturePayDriver) Pay(_ context.Context, _ map[string]any, order payment.PayOrder) (*payment.PayResult, error) {
	d.lastOrder = order
	return &payment.PayResult{
		Type: payment.PayTypeRedirect,
		Mode: payment.PayModeRedirect,
		Data: order.ReturnURL,
	}, nil
}
func (d *capturePayDriver) VerifyNotify(_ context.Context, _ map[string]any, _ *payment.NotifyRequest) (*payment.NotifyResult, error) {
	return nil, nil
}

func TestBuildExchangeURLPrefersConfiguredAppURLPort(t *testing.T) {
	got := buildExchangeURL("https://v5.yamatu.xyz", "https://v5.yamatu.xyz:7001/", "abc123", "/dashboard")
	if !strings.HasPrefix(got, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("expected app_url with :7001 to take priority, got %q", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("url.Parse failed: %v", err)
	}
	if u.Query().Get("code") != "abc123" || u.Query().Get("redirect") != "/dashboard" {
		t.Fatalf("unexpected query params in %q", got)
	}

	// Falls back to baseURL when app_url is blank.
	fb := buildExchangeURL("https://v5.yamatu.xyz:7001/", "", "xyz789", "/orders")
	if !strings.HasPrefix(fb, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("expected fallback baseURL with :7001, got %q", fb)
	}
}

func TestImpersonateMagicLinkAndQuickLoginPreserveCustomPort(t *testing.T) {
	c, db, mm, _ := newTestEnv(t)
	ctx := context.Background()

	u := seedUser(t, db, "portuser@example.com", "StrongPass123!")
	if err := c.Setting.SaveBatch(ctx, map[string]any{
		"app_url":                     "https://v5.yamatu.xyz:7001",
		"login_with_mail_link_enable": true,
		"email_host":                  "smtp.example.com",
		"email_from_address":          "noreply@example.com",
	}); err != nil {
		t.Fatalf("SaveBatch: %v", err)
	}

	// 1. Impersonate with stripped fallback host ("https://v5.yamatu.xyz") and empty redirect
	impRes, err := c.User.Impersonate(ctx, u.ID, "", "https://v5.yamatu.xyz")
	if err != nil {
		t.Fatalf("Impersonate failed: %v", err)
	}
	if !strings.HasPrefix(impRes.URL, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("Impersonate dropped :7001 port: got %q", impRes.URL)
	}
	parsedImp, err := url.Parse(impRes.URL)
	if err != nil {
		t.Fatalf("parse impersonate URL: %v", err)
	}
	if parsedImp.Query().Get("redirect") != "/dashboard" {
		t.Fatalf("expected default redirect=/dashboard, got %q", parsedImp.Query().Get("redirect"))
	}
	if parsedImp.Query().Get("code") == "" {
		t.Fatalf("expected non-empty code in impersonate URL: %q", impRes.URL)
	}

	// Redeem the impersonate code to verify full end-to-end validity.
	exchanged, err := c.Auth.ExchangeTempToken(ctx, parsedImp.Query().Get("code"), "127.0.0.1", "test-agent")
	if err != nil || exchanged.UserID != u.ID {
		t.Fatalf("ExchangeTempToken failed: res=%+v err=%v", exchanged, err)
	}

	// 2. CreateQuickLoginURL preserves :7001 even when caller passes port-stripped baseURL.
	qlRes, err := c.Auth.CreateQuickLoginURL(ctx, u.ID, exchanged.TokenID, "/orders", "https://v5.yamatu.xyz")
	if err != nil {
		t.Fatalf("CreateQuickLoginURL failed: %v", err)
	}
	if !strings.HasPrefix(qlRes.URL, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("CreateQuickLoginURL dropped :7001 port: got %q", qlRes.URL)
	}

	// 3. SendMagicLink preserves :7001 in dispatched email link.
	if err := c.Auth.SendMagicLink(ctx, u.Email, "/dashboard", "https://v5.yamatu.xyz"); err != nil {
		t.Fatalf("SendMagicLink failed: %v", err)
	}
	mm.mu.Lock()
	sentCount := len(mm.sent)
	var lastHTML string
	if sentCount > 0 {
		lastHTML = mm.sent[sentCount-1].HTMLBody
	}
	mm.mu.Unlock()
	if sentCount == 0 || !strings.Contains(lastHTML, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("SendMagicLink email did not preserve :7001: sent=%d body=%q", sentCount, lastHTML)
	}

	// 4. Clearing app_url falls back to caller-supplied baseURL (with port).
	if err := c.Setting.Set(ctx, "app_url", ""); err != nil {
		t.Fatalf("clear app_url: %v", err)
	}
	fbRes, err := c.User.Impersonate(ctx, u.ID, "/profile", "https://fallback.yamatu.xyz:7001")
	if err != nil {
		t.Fatalf("Impersonate fallback failed: %v", err)
	}
	if !strings.HasPrefix(fbRes.URL, "https://fallback.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("Impersonate fallback dropped :7001: got %q", fbRes.URL)
	}
}

func TestOrderCheckoutAndNotifyURLPreserveCustomPort(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	u := seedUser(t, db, "buyer@example.com", "StrongPass123!")
	plan := seedPlan(t, db, "Pro", 1, 100, map[string]int64{model.PeriodMonthly: 1999})
	if err := c.Setting.Set(ctx, "app_url", "https://v5.yamatu.xyz:7001/"); err != nil {
		t.Fatalf("set app_url: %v", err)
	}

	drv := &capturePayDriver{}
	c.PaymentRegistry.Register(drv)
	enable := true
	gw, err := c.Payment.Save(ctx, payment.SaveGatewayInput{
		Name:   "Test Pay",
		Driver: drv.Code(),
		Enable: &enable,
	})
	if err != nil {
		t.Fatalf("save gateway: %v", err)
	}

	notifyURL := payment.BuildNotifyURL(gw, "https://v5.yamatu.xyz:7001/", "/cb")
	if !strings.HasPrefix(notifyURL, "https://v5.yamatu.xyz:7001/cb/pay/CaptureMock/") {
		t.Fatalf("BuildNotifyURL dropped :7001: %q", notifyURL)
	}

	order, err := c.Order.CreateOrder(ctx, u.ID, plan.ID, model.PeriodMonthly, "")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}

	// Pass stripped host as fallback notifyBaseURL; configured app_url with :7001 MUST win!
	if _, err := c.Order.Checkout(ctx, u.ID, order.TradeNo, gw.ID, "", "https://v5.yamatu.xyz", "/cb", "127.0.0.1"); err != nil {
		t.Fatalf("Checkout: %v", err)
	}
	if !strings.HasPrefix(drv.lastOrder.NotifyURL, "https://v5.yamatu.xyz:7001/cb/pay/") {
		t.Fatalf("Checkout NotifyURL dropped :7001: %q", drv.lastOrder.NotifyURL)
	}
	if !strings.HasPrefix(drv.lastOrder.ReturnURL, "https://v5.yamatu.xyz:7001/orders/") {
		t.Fatalf("Checkout ReturnURL dropped :7001: %q", drv.lastOrder.ReturnURL)
	}
}
