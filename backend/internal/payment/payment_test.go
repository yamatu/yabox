package payment

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yabox/internal/config"
	"yabox/internal/database"
)

func TestAlipayF2FPEMAndRawBase64ParsingAndVerify(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	// 1. Multi-line PKCS#1 PEM
	pkcs1DER := x509.MarshalPKCS1PrivateKey(priv)
	pkcs1PEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: pkcs1DER}))
	if _, err := ParseRSAPrivateKey(pkcs1PEM); err != nil {
		t.Fatalf("ParseRSAPrivateKey(PKCS#1 PEM) failed: %v", err)
	}

	// 2. Multi-line PKCS#8 PEM
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER}))
	if _, err := ParseRSAPrivateKey(pkcs8PEM); err != nil {
		t.Fatalf("ParseRSAPrivateKey(PKCS#8 PEM) failed: %v", err)
	}

	// 3. Raw unwrapped base64 (PKCS#8 and PKCS#1)
	rawPKCS8 := base64.StdEncoding.EncodeToString(pkcs8DER)
	if _, err := ParseRSAPrivateKey(rawPKCS8); err != nil {
		t.Fatalf("ParseRSAPrivateKey(raw PKCS#8) failed: %v", err)
	}
	rawPKCS1 := base64.StdEncoding.EncodeToString(pkcs1DER)
	if _, err := ParseRSAPrivateKey(rawPKCS1); err != nil {
		t.Fatalf("ParseRSAPrivateKey(raw PKCS#1) failed: %v", err)
	}

	// Public key: PKIX PEM and raw base64
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal pkix pub: %v", err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	rawPub := base64.StdEncoding.EncodeToString(pubDER)
	if _, err := ParseRSAPublicKey(pubPEM); err != nil {
		t.Fatalf("ParseRSAPublicKey(PEM) failed: %v", err)
	}
	if _, err := ParseRSAPublicKey(rawPub); err != nil {
		t.Fatalf("ParseRSAPublicKey(raw) failed: %v", err)
	}

	// Mock Alipay precreate server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("sign_type") != "RSA2" || r.FormValue("sign") == "" {
			t.Errorf("expected RSA2 signature on precreate request")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"alipay_trade_precreate_response": map[string]any{
				"code":    "10000",
				"msg":     "Success",
				"qr_code": "https://qr.alipay.com/test123",
			},
		})
	}))
	defer srv.Close()

	drv := NewAlipayF2FDriver(srv.Client())
	cfg := map[string]any{
		"app_id":            "20260001",
		"private_key":       pkcs8PEM, // multi-line PEM!
		"alipay_public_key": pubPEM,
		"gateway_url":       srv.URL,
	}

	payRes, err := drv.Pay(context.Background(), cfg, PayOrder{
		TradeNo:     "ORD_ALIPAY_1",
		TotalAmount: 1999,
		NotifyURL:   "https://panel.example.com/cb/pay/AlipayF2F/abcd1234",
	})
	if err != nil {
		t.Fatalf("Alipay Pay failed: %v", err)
	}
	if payRes.Mode != PayModeQR || payRes.Data != "https://qr.alipay.com/test123" {
		t.Fatalf("unexpected payRes: %+v", payRes)
	}

	// Build signed webhook callback (note Alipay excludes sign & sign_type when verifying notify).
	notifyParams := map[string]string{
		"app_id":       "20260001",
		"out_trade_no": "ORD_ALIPAY_1",
		"trade_no":     "2026122400001",
		"trade_status": "TRADE_SUCCESS",
		"total_amount": "19.99",
	}
	sig, err := SignAlipayRSA2(priv, notifyParams)
	if err != nil {
		t.Fatalf("SignAlipayRSA2 failed: %v", err)
	}
	form := url.Values{}
	for k, v := range notifyParams {
		form.Set(k, v)
	}
	form.Set("sign_type", "RSA2")
	form.Set("sign", sig)

	res, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method: http.MethodPost,
		Form:   form,
	})
	if err != nil {
		t.Fatalf("VerifyNotify failed: %v", err)
	}
	if res.Pending || res.TradeNo != "ORD_ALIPAY_1" || res.CallbackNo != "2026122400001" {
		t.Fatalf("unexpected notify result: %+v", res)
	}
}

func TestBTCPayWebhookStrictSettlement(t *testing.T) {
	drv := NewBTCPayDriver(nil)
	secret := "btcpay_webhook_secret_123"
	cfg := map[string]any{
		"btcpay_webhook_key": secret,
	}

	// 1. Non-settled event (InvoiceCreated / InvoiceReceivedPayment) MUST be ignored cleanly (Pending=true).
	unsettledBody := []byte(`{"type":"InvoiceReceivedPayment","invoiceId":"inv_001","metadata":{"orderId":"ORD_BTC_1"}}`)
	unsettledSig := "sha256=" + SignHMACSHA256Hex(unsettledBody, secret)
	res, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"Btcpay-Sig": []string{unsettledSig}},
		RawBody: unsettledBody,
	})
	if err != nil {
		t.Fatalf("non-settled BTCPay event should not error: %v", err)
	}
	if !res.Pending {
		t.Fatalf("CRITICAL SECURITY FAILURE: InvoiceReceivedPayment must NOT be treated as settled!")
	}

	// 2. Forged signature must fail.
	if _, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"Btcpay-Sig": []string{"sha256=deadbeef"}},
		RawBody: unsettledBody,
	}); err == nil {
		t.Fatalf("expected error on bad BTCPay signature")
	}

	// 3. Valid InvoiceSettled event succeeds and marks Pending=false.
	settledBody := []byte(`{"type":"InvoiceSettled","invoiceId":"inv_001","metadata":{"orderId":"ORD_BTC_1"}}`)
	settledSig := "sha256=" + SignHMACSHA256Hex(settledBody, secret)
	res, err = drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"Btcpay-Sig": []string{settledSig}},
		RawBody: settledBody,
	})
	if err != nil {
		t.Fatalf("settled BTCPay event failed: %v", err)
	}
	if res.Pending || res.TradeNo != "ORD_BTC_1" || res.CallbackNo != "inv_001" {
		t.Fatalf("unexpected settled BTCPay result: %+v", res)
	}
}

func TestCoinbaseWebhookStrictConfirmed(t *testing.T) {
	drv := NewCoinbaseDriver(nil)
	secret := "coinbase_shared_secret"
	cfg := map[string]any{
		"coinbase_webhook_key": secret,
	}

	// 1. charge:pending MUST be ignored (Pending=true).
	pendingBody := []byte(`{"event":{"type":"charge:pending","data":{"id":"chg_1","code":"CODE1","metadata":{"out_trade_no":"ORD_CB_1"}}}}`)
	pendingSig := SignHMACSHA256Hex(pendingBody, secret)
	res, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"X-Cc-Webhook-Signature": []string{pendingSig}},
		RawBody: pendingBody,
	})
	if err != nil {
		t.Fatalf("charge:pending should not error: %v", err)
	}
	if !res.Pending {
		t.Fatalf("CRITICAL SECURITY FAILURE: charge:pending must NOT mark order paid!")
	}

	// 2. charge:confirmed succeeds with Pending=false.
	confirmedBody := []byte(`{"event":{"type":"charge:confirmed","data":{"id":"chg_1","code":"CODE1","metadata":{"out_trade_no":"ORD_CB_1"}}}}`)
	confirmedSig := SignHMACSHA256Hex(confirmedBody, secret)
	res, err = drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"X-Cc-Webhook-Signature": []string{confirmedSig}},
		RawBody: confirmedBody,
	})
	if err != nil {
		t.Fatalf("charge:confirmed failed: %v", err)
	}
	if res.Pending || res.TradeNo != "ORD_CB_1" || res.CallbackNo != "CODE1" {
		t.Fatalf("unexpected coinbase confirmed result: %+v", res)
	}
}

func TestCoinPaymentsPendingAndSettledIPN(t *testing.T) {
	drv := NewCoinPaymentsDriver()
	merchant := "merch_999"
	ipnSecret := "super_ipn_secret"
	cfg := map[string]any{
		"coinpayments_merchant_id": merchant,
		"coinpayments_ipn_secret":  ipnSecret,
		"coinpayments_currency":    "USD",
	}

	// 1. Pending IPN (status=1, 0 <= status < 100 && status != 2) returns Pending=true, AckBody="IPN OK", err=nil!
	pendingForm := url.Values{
		"ipn_mode": []string{"hmac"},
		"merchant": []string{merchant},
		"status":   []string{"1"},
		"invoice":  []string{"ORD_CP_1"},
		"txn_id":   []string{"CPTXN1"},
	}
	rawPending := []byte(pendingForm.Encode())
	hmacPending := SignHMACSHA512Hex(rawPending, ipnSecret)

	res, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"Hmac": []string{hmacPending}},
		Form:    pendingForm,
		RawBody: rawPending,
	})
	if err != nil {
		t.Fatalf("pending CoinPayments IPN must not error: %v", err)
	}
	if !res.Pending || res.AckBody != "IPN OK" {
		t.Fatalf("expected Pending=true and AckBody='IPN OK', got %+v", res)
	}

	// 2. Settled IPN (status=100) returns Pending=false.
	settledForm := url.Values{
		"ipn_mode": []string{"hmac"},
		"merchant": []string{merchant},
		"status":   []string{"100"},
		"invoice":  []string{"ORD_CP_1"},
		"txn_id":   []string{"CPTXN1"},
	}
	rawSettled := []byte(settledForm.Encode())
	hmacSettled := SignHMACSHA512Hex(rawSettled, ipnSecret)

	res, err = drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{
		Method:  http.MethodPost,
		Headers: http.Header{"Hmac": []string{hmacSettled}},
		Form:    settledForm,
		RawBody: rawSettled,
	})
	if err != nil {
		t.Fatalf("settled CoinPayments IPN failed: %v", err)
	}
	if res.Pending || res.TradeNo != "ORD_CP_1" || res.CallbackNo != "CPTXN1" {
		t.Fatalf("unexpected settled CoinPayments result: %+v", res)
	}
}

func TestEPayAndMGateDriversAndGatewayCRUD(t *testing.T) {
	// EPay round-trip
	epay := NewEPayDriver()
	epayCfg := map[string]any{"url": "https://epay.example.com", "pid": "1001", "key": "epay_secret"}
	payRes, err := epay.Pay(context.Background(), epayCfg, PayOrder{
		TradeNo: "ORD_EPAY_1", TotalAmount: 2500, NotifyURL: "https://cb/notify", ReturnURL: "https://cb/ret",
	})
	if err != nil || !strings.HasPrefix(payRes.Data, "https://epay.example.com/submit.php?") {
		t.Fatalf("EPay Pay failed: %v, %+v", err, payRes)
	}
	epayParams := map[string]string{
		"pid": "1001", "out_trade_no": "ORD_EPAY_1", "trade_no": "EP99", "trade_status": "TRADE_SUCCESS", "money": "25.00",
	}
	epayQ := url.Values{}
	for k, v := range epayParams {
		epayQ.Set(k, v)
	}
	epayQ.Set("sign_type", "MD5")
	epayQ.Set("sign", SignEPayMD5(epayParams, "epay_secret"))
	nRes, err := epay.VerifyNotify(context.Background(), epayCfg, &NotifyRequest{Method: http.MethodGet, Query: epayQ})
	if err != nil || nRes.Pending || nRes.TradeNo != "ORD_EPAY_1" {
		t.Fatalf("EPay VerifyNotify failed: %v, %+v", err, nRes)
	}

	// MGate VerifyNotify
	mgate := NewMGateDriver(nil)
	mgateCfg := map[string]any{"mgate_app_secret": "mg_secret"}
	mgParams := map[string]string{"out_trade_no": "ORD_MG_1", "trade_no": "MG88", "total_amount": "1999"}
	mgForm := url.Values{}
	for k, v := range mgParams {
		mgForm.Set(k, v)
	}
	mgForm.Set("sign", SignMGateMD5(mgParams, "mg_secret"))
	mRes, err := mgate.VerifyNotify(context.Background(), mgateCfg, &NotifyRequest{Method: http.MethodPost, Form: mgForm})
	if err != nil || mRes.Pending || mRes.TradeNo != "ORD_MG_1" {
		t.Fatalf("MGate VerifyNotify failed: %v, %+v", err, mRes)
	}

	// GatewayService CRUD + fee calculation + alias lookup
	db, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: ":memory:", TablePrefix: "v2_", LogLevel: "silent"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer database.Close(db)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	gwSvc := NewGatewayService(db, NewRegistry())
	fixedFee := int64(50)
	pctFee := 2.5
	en := true
	created, err := gwSvc.Save(context.Background(), SaveGatewayInput{
		Name:               "Primary EPay",
		Driver:             "epay", // lowercase alias
		Config:             epayCfg,
		HandlingFeeFixed:   &fixedFee,
		HandlingFeePercent: &pctFee,
		Enable:             &en,
	})
	if err != nil {
		t.Fatalf("Save gateway: %v", err)
	}
	if len(created.UUID) != 8 || created.Payment != "EPay" {
		t.Fatalf("expected 8-char UUID and canonical EPay driver, got uuid=%q payment=%q", created.UUID, created.Payment)
	}
	if fee := CalcHandlingFee(created, 2000); fee != 100 { // 2.5% of 2000 = 50 + 50 fixed = 100
		t.Fatalf("expected handling fee 100, got %d", fee)
	}
	gotGW, gotDrv, err := gwSvc.GetByUUIDAndDriver(context.Background(), created.UUID, "epay")
	if err != nil || gotGW.ID != created.ID || gotDrv.Code() != "EPay" {
		t.Fatalf("GetByUUIDAndDriver failed: %v", err)
	}
}
