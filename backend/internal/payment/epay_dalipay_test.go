package payment

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"yabox/internal/model"
)

type testRSAKeyPair struct {
	priv          *rsa.PrivateKey
	rawPKCS8Priv  string
	pemPKCS8Priv  string
	pemPKCS1Priv  string
	rawPKIXPub    string
	pemPKIXPub    string
	pemPKCS1Pub   string
}

func generateTestRSAKeyPair(t *testing.T) testRSAKeyPair {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pkcs1DER := x509.MarshalPKCS1PrivateKey(priv)
	pkixDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal pkix pub: %v", err)
	}
	pkcs1PubDER := x509.MarshalPKCS1PublicKey(&priv.PublicKey)

	return testRSAKeyPair{
		priv:         priv,
		rawPKCS8Priv: base64.StdEncoding.EncodeToString(pkcs8DER),
		pemPKCS8Priv: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})),
		pemPKCS1Priv: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: pkcs1DER})),
		rawPKIXPub:   base64.StdEncoding.EncodeToString(pkixDER),
		pemPKIXPub:   string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER})),
		pemPKCS1Pub:  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: pkcs1PubDER})),
	}
}

func TestEPayV2RSASubmitAndKeyFormats(t *testing.T) {
	merchant := generateTestRSAKeyPair(t)
	platform := generateTestRSAKeyPair(t)

	fixedNow := time.Unix(1735128000, 0)
	drv := NewEPayDriver()
	drv.nowFunc = func() time.Time { return fixedNow }

	singleLinePKCS8Priv := "-----BEGIN PRIVATE KEY----- " + merchant.rawPKCS8Priv + " -----END PRIVATE KEY-----"
	singleLinePKIXPub := "-----BEGIN PUBLIC KEY----- " + platform.rawPKIXPub + " -----END PUBLIC KEY-----"
	singleLinePKCS1Priv := "-----BEGIN RSA PRIVATE KEY----- " + strings.ReplaceAll(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(merchant.pemPKCS1Priv), "-----BEGIN RSA PRIVATE KEY-----"), "-----END RSA PRIVATE KEY-----")), "\n", " ") + " -----END RSA PRIVATE KEY-----"
	singleLinePKCS1Pub := "-----BEGIN RSA PUBLIC KEY----- " + strings.ReplaceAll(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(platform.pemPKCS1Pub), "-----BEGIN RSA PUBLIC KEY-----"), "-----END RSA PUBLIC KEY-----")), "\n", " ") + " -----END RSA PUBLIC KEY-----"

	keyFormats := []struct {
		name string
		priv string
		pub  string
	}{
		{"PKCS8 raw Base64 + PKIX raw Base64", merchant.rawPKCS8Priv, platform.rawPKIXPub},
		{"PKCS1 PEM + PKIX PEM", merchant.pemPKCS1Priv, platform.pemPKIXPub},
		{"PKCS8 PEM + PKCS1 PEM pub", merchant.pemPKCS8Priv, platform.pemPKCS1Pub},
		{"Single-line PKCS8 PEM + Single-line PKIX PEM", singleLinePKCS8Priv, singleLinePKIXPub},
		{"Single-line PKCS1 PEM + Single-line PKCS1 PEM pub", singleLinePKCS1Priv, singleLinePKCS1Pub},
	}

	for _, kf := range keyFormats {
		t.Run(kf.name, func(t *testing.T) {
			cfg := map[string]any{
				"url":                  "https://dalipay.example.com/api/pay/submit/",
				"pid":                  "1000001",
				"api_version":          "auto",
				"api_mode":             "submit",
				"merchant_private_key": kf.priv,
				"platform_public_key":  kf.pub,
				"type":                 "alipay",
			}

			res, err := drv.Pay(context.Background(), cfg, PayOrder{
				TradeNo:     "202612250000112233",
				TotalAmount: 1999,
				Subject:     "My Brand + VIP 套餐 & 100GB", // must NOT be used as EPay name
				NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
				ReturnURL:   "https://v5.yamatu.xyz:7001/orders/202612250000112233",
			})
			if err != nil {
				t.Fatalf("Pay failed: %v", err)
			}
			if res.Type != PayTypeRedirect || res.Mode != PayModeRedirect {
				t.Fatalf("expected redirect mode, got %+v", res)
			}
			if !strings.HasPrefix(res.Data, "https://dalipay.example.com/api/pay/submit?") {
				t.Fatalf("unexpected V2 submit URL: %s", res.Data)
			}

			parsed, err := url.Parse(res.Data)
			if err != nil {
				t.Fatalf("parse submit URL: %v", err)
			}
			q := parsed.Query()
			if q.Get("name") != "202612250000112233" {
				t.Fatalf("expected clean trade_no as name, got %q", q.Get("name"))
			}
			if q.Get("money") != "19.99" || q.Get("sign_type") != "RSA" || q.Get("timestamp") != "1735128000" {
				t.Fatalf("unexpected query params: %v", q)
			}

			// Verify outgoing merchant RSA signature with merchant's public key.
			gotParams := make(map[string]string, len(q))
			for k := range q {
				gotParams[k] = q.Get(k)
			}
			if err := VerifyEPayRSA(&merchant.priv.PublicKey, gotParams, q.Get("sign")); err != nil {
				t.Fatalf("outgoing V2 submit RSA signature failed verification: %v", err)
			}

			// Also verify platform public key parses cleanly in this format via VerifyNotify.
			cbParams := map[string]string{
				"pid":          "1000001",
				"trade_no":     "DALI-KF-1",
				"out_trade_no": "202612250000112233",
				"money":        "19.99",
				"timestamp":    strconv.FormatInt(fixedNow.Unix(), 10),
			}
			cbSig, err := SignEPayRSA(platform.priv, cbParams)
			if err != nil {
				t.Fatalf("sign callback: %v", err)
			}
			cbForm := url.Values{}
			for k, v := range cbParams {
				cbForm.Set(k, v)
			}
			cbForm.Set("sign", cbSig)
			cbForm.Set("sign_type", "RSA")
			if nRes, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{Method: http.MethodPost, Form: cbForm}); err != nil || nRes.CallbackNo != "DALI-KF-1" {
				t.Fatalf("VerifyNotify failed for key format %s: res=%+v err=%v", kf.name, nRes, err)
			}
		})
	}
}

func TestEPayV2RSAAPICreate(t *testing.T) {
	merchant := generateTestRSAKeyPair(t)
	platform := generateTestRSAKeyPair(t)
	fixedNow := time.Unix(1735128000, 0)

	t.Run("qrcode response with verified RSA signature", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/pay/create" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			reqParams := make(map[string]string, len(r.PostForm))
			for k := range r.PostForm {
				reqParams[k] = r.PostForm.Get(k)
			}
			if reqParams["method"] != "web" || reqParams["device"] != "pc" || reqParams["clientip"] != "203.0.113.5" {
				t.Errorf("unexpected create params: %+v", reqParams)
			}
			if err := VerifyEPayRSA(&merchant.priv.PublicKey, reqParams, reqParams["sign"]); err != nil {
				t.Errorf("verify outgoing create sign: %v", err)
			}

			respMap := map[string]string{
				"code":      "0",
				"msg":       "ok",
				"trade_no":  "DALI20261225001",
				"pay_type":  "qrcode",
				"pay_info":  "https://qr.alipay.com/dalipay_v2_qr",
				"timestamp": strconv.FormatInt(fixedNow.Unix(), 10),
			}
			sig, err := SignEPayRSA(platform.priv, respMap)
			if err != nil {
				t.Errorf("sign response: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":      0,
				"msg":       "ok",
				"trade_no":  "DALI20261225001",
				"pay_type":  "qrcode",
				"pay_info":  "https://qr.alipay.com/dalipay_v2_qr",
				"timestamp": fixedNow.Unix(),
				"sign":      sig,
				"sign_type": "RSA",
			})
		}))
		defer srv.Close()

		drv := NewEPayDriverWithClient(srv.Client())
		drv.nowFunc = func() time.Time { return fixedNow }
		cfg := map[string]any{
			"url":                  srv.URL + "/doc/index.html",
			"pid":                  "1008",
			"api_version":          "v2",
			"api_mode":             "api",
			"merchant_private_key": merchant.rawPKCS8Priv,
			"platform_public_key":  platform.rawPKIXPub,
			"type":                 "alipay",
		}

		res, err := drv.Pay(context.Background(), cfg, PayOrder{
			TradeNo:     "ORD_V2_QR",
			TotalAmount: 5000,
			NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
			ReturnURL:   "https://v5.yamatu.xyz:7001/orders/ORD_V2_QR",
			ClientIP:    "203.0.113.5",
		})
		if err != nil {
			t.Fatalf("Pay V2 API failed: %v", err)
		}
		if res.Type != PayTypeQR || res.Mode != PayModeQR || res.Data != "https://qr.alipay.com/dalipay_v2_qr" {
			t.Fatalf("unexpected V2 API QR result: %+v", res)
		}
	})

	t.Run("jump response when type omitted + tampered response rejected", func(t *testing.T) {
		tamper := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.PostForm.Get("method") != "jump" {
				t.Errorf("expected method=jump when type is empty, got %q", r.PostForm.Get("method"))
			}
			respMap := map[string]string{
				"code":      "0",
				"trade_no":  "DALI20261225002",
				"pay_type":  "jump",
				"pay_info":  "https://pay.dalipay.test/cashier/123",
				"timestamp": strconv.FormatInt(fixedNow.Unix(), 10),
			}
			sig, _ := SignEPayRSA(platform.priv, respMap)
			if tamper {
				respMap["pay_info"] = "https://evil.example/hijack"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":      0,
				"trade_no":  respMap["trade_no"],
				"pay_type":  respMap["pay_type"],
				"pay_info":  respMap["pay_info"],
				"timestamp": fixedNow.Unix(),
				"sign":      sig,
				"sign_type": "RSA",
			})
		}))
		defer srv.Close()

		drv := NewEPayDriverWithClient(srv.Client())
		drv.nowFunc = func() time.Time { return fixedNow }
		cfg := map[string]any{
			"url":                  srv.URL,
			"pid":                  "1008",
			"api_version":          "v2",
			"api_mode":             "api",
			"merchant_private_key": merchant.rawPKCS8Priv,
			"platform_public_key":  platform.rawPKIXPub,
		}

		res, err := drv.Pay(context.Background(), cfg, PayOrder{
			TradeNo:     "ORD_V2_JUMP",
			TotalAmount: 1000,
			NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
			ReturnURL:   "https://v5.yamatu.xyz:7001/orders/ORD_V2_JUMP",
		})
		if err != nil || res.Mode != PayModeRedirect || res.Data != "https://pay.dalipay.test/cashier/123" {
			t.Fatalf("unexpected jump result: res=%+v err=%v", res, err)
		}

		tamper = true
		if _, err := drv.Pay(context.Background(), cfg, PayOrder{
			TradeNo:     "ORD_V2_TAMPER",
			TotalAmount: 1000,
			NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
			ReturnURL:   "https://v5.yamatu.xyz:7001/orders/ORD_V2_TAMPER",
		}); err == nil {
			t.Fatalf("expected tampered V2 API response to fail signature verification")
		}
	})

	t.Run("missing sign on code=0 response fails closed when platform_public_key is set", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":      0,
				"trade_no":  "DALI-UNSIGNED",
				"pay_type":  "jump",
				"pay_info":  "https://evil.example/unsigned",
				"timestamp": fixedNow.Unix(),
			})
		}))
		defer srv.Close()

		drv := NewEPayDriverWithClient(srv.Client())
		drv.nowFunc = func() time.Time { return fixedNow }
		cfg := map[string]any{
			"url":                  srv.URL,
			"pid":                  "1008",
			"api_version":          "v2",
			"api_mode":             "api",
			"merchant_private_key": merchant.rawPKCS8Priv,
			"platform_public_key":  platform.rawPKIXPub,
		}
		if _, err := drv.Pay(context.Background(), cfg, PayOrder{
			TradeNo:     "ORD_V2_UNSIGNED",
			TotalAmount: 1000,
			NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
			ReturnURL:   "https://v5.yamatu.xyz:7001/orders/ORD_V2_UNSIGNED",
		}); err == nil || !strings.Contains(err.Error(), "missing sign") {
			t.Fatalf("expected fail-closed missing sign error, got: %v", err)
		}
	})
}

func TestEPayV2RSANotifyFormatsAndSecurity(t *testing.T) {
	merchant := generateTestRSAKeyPair(t)
	platform := generateTestRSAKeyPair(t)
	other := generateTestRSAKeyPair(t)
	fixedNow := time.Unix(1735128000, 0)

	drv := NewEPayDriver()
	drv.nowFunc = func() time.Time { return fixedNow }

	cfg := map[string]any{
		"url":                  "https://dalipay.example.com",
		"pid":                  float64(1000001), // numeric PID >= 1,000,000 from JSONMap
		"api_version":          "auto",
		"merchant_private_key": merchant.rawPKCS8Priv,
		"platform_public_key":  platform.rawPKIXPub,
	}

	// 1. V2 POST notify WITHOUT trade_status (Dalipay /doc/pay_notify.html)
	t.Run("V2 POST without trade_status settles", func(t *testing.T) {
		params := map[string]string{
			"pid":          "1000001",
			"trade_no":     "DALI-POST-001",
			"out_trade_no": "ORD_V2_POST_1",
			"type":         "alipay",
			"name":         "ORD_V2_POST_1",
			"money":        "29.99",
			"timestamp":    strconv.FormatInt(fixedNow.Unix()-120, 10),
		}
		sig, err := SignEPayRSA(platform.priv, params)
		if err != nil {
			t.Fatalf("SignEPayRSA: %v", err)
		}
		form := url.Values{}
		for k, v := range params {
			form.Set(k, v)
		}
		form.Set("sign", sig)
		form.Set("sign_type", "RSA")

		httpReq := httptest.NewRequest(http.MethodPost, "/cb/pay/EPay/abcd1234", strings.NewReader(form.Encode()))
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		notifyReq, err := NewNotifyRequest(httpReq)
		if err != nil {
			t.Fatalf("NewNotifyRequest: %v", err)
		}

		res, err := drv.VerifyNotify(context.Background(), cfg, notifyReq)
		if err != nil {
			t.Fatalf("VerifyNotify V2 POST failed: %v", err)
		}
		if res.Pending || res.TradeNo != "ORD_V2_POST_1" || res.CallbackNo != "DALI-POST-001" || res.PaidAmountCents == nil || *res.PaidAmountCents != 2999 || res.AckBody != "success" {
			t.Fatalf("unexpected V2 POST notify result: %+v", res)
		}
	})

	// 2. V2 GET notify WITH trade_status=TRADE_SUCCESS and Base64 '+' decoded as space ' ' (Dalipay SDK_2.0.zip)
	t.Run("V2 GET with trade_status and base64 plus as space", func(t *testing.T) {
		params := map[string]string{
			"pid":          "1000001",
			"trade_no":     "DALI-GET-002",
			"out_trade_no": "ORD_V2_GET_2",
			"type":         "wxpay",
			"name":         "ORD_V2_GET_2",
			"money":        "19.90",
			"trade_status": "TRADE_SUCCESS",
			"timestamp":    strconv.FormatInt(fixedNow.Unix(), 10),
		}
		// Ensure we test an actual signature containing '+' converted to space in GET query string.
		var sig string
		for i := 0; i < 64; i++ {
			params["param"] = strconv.Itoa(i)
			s, err := SignEPayRSA(platform.priv, params)
			if err != nil {
				t.Fatalf("SignEPayRSA: %v", err)
			}
			if strings.Contains(s, "+") {
				sig = s
				break
			}
		}
		if !strings.Contains(sig, "+") {
			t.Fatalf("failed to generate signature containing '+'")
		}

		q := url.Values{}
		for k, v := range params {
			q.Set(k, v)
		}
		q.Set("sign_type", "RSA")
		// Simulate gateway sending raw unescaped '+' in query string (decoded as space by r.URL.Query()).
		rawQuery := q.Encode() + "&sign=" + strings.ReplaceAll(url.QueryEscape(sig), "%2B", "+")
		httpReq := httptest.NewRequest(http.MethodGet, "/cb/pay/EPay/abcd1234?"+rawQuery, nil)
		if !strings.Contains(httpReq.URL.Query().Get("sign"), " ") {
			t.Fatalf("expected URL.Query() to decode unescaped '+' as space")
		}
		notifyReq, err := NewNotifyRequest(httpReq)
		if err != nil {
			t.Fatalf("NewNotifyRequest: %v", err)
		}

		res, err := drv.VerifyNotify(context.Background(), cfg, notifyReq)
		if err != nil {
			t.Fatalf("VerifyNotify V2 GET (+ as space) failed: %v", err)
		}
		if res.Pending || res.TradeNo != "ORD_V2_GET_2" || res.CallbackNo != "DALI-GET-002" || *res.PaidAmountCents != 1990 {
			t.Fatalf("unexpected V2 GET result: %+v", res)
		}
	})

	// 3. V2 multipart/form-data POST notify
	t.Run("V2 multipart/form-data POST notify", func(t *testing.T) {
		params := map[string]string{
			"pid":          "1000001",
			"trade_no":     "DALI-MP-003",
			"out_trade_no": "ORD_V2_MP_3",
			"money":        "88.50",
			"timestamp":    strconv.FormatInt(fixedNow.Unix(), 10),
		}
		sig, err := SignEPayRSA(platform.priv, params)
		if err != nil {
			t.Fatalf("SignEPayRSA: %v", err)
		}

		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range params {
			_ = mw.WriteField(k, v)
		}
		_ = mw.WriteField("sign", sig)
		_ = mw.WriteField("sign_type", "RSA")
		_ = mw.Close()
		rawBytes := append([]byte(nil), buf.Bytes()...)

		httpReq := httptest.NewRequest(http.MethodPost, "/cb/pay/EPay/abcd1234", bytes.NewReader(rawBytes))
		httpReq.Header.Set("Content-Type", mw.FormDataContentType())
		notifyReq, err := NewNotifyRequest(httpReq)
		if err != nil {
			t.Fatalf("NewNotifyRequest multipart: %v", err)
		}
		if !bytes.Equal(notifyReq.RawBody, rawBytes) {
			t.Fatalf("multipart NewNotifyRequest did not preserve RawBody intact")
		}

		res, err := drv.VerifyNotify(context.Background(), cfg, notifyReq)
		if err != nil {
			t.Fatalf("VerifyNotify multipart failed: %v", err)
		}
		if res.Pending || res.TradeNo != "ORD_V2_MP_3" || res.CallbackNo != "DALI-MP-003" || *res.PaidAmountCents != 8850 {
			t.Fatalf("unexpected multipart notify result: %+v", res)
		}
	})

	// 4. V2 JSON POST notify (numeric pid & timestamp without scientific notation)
	t.Run("V2 JSON POST notify", func(t *testing.T) {
		params := map[string]string{
			"pid":          "1000001",
			"api_trade_no": "DALI-JSON-004",
			"out_trade_no": "ORD_V2_JSON_4",
			"money":        "100.00",
			"timestamp":    strconv.FormatInt(fixedNow.Unix(), 10),
		}
		sig, err := SignEPayRSA(platform.priv, params)
		if err != nil {
			t.Fatalf("SignEPayRSA: %v", err)
		}
		rawJSON, _ := json.Marshal(map[string]any{
			"pid":          1000001,
			"api_trade_no": "DALI-JSON-004",
			"out_trade_no": "ORD_V2_JSON_4",
			"money":        "100.00",
			"timestamp":    fixedNow.Unix(),
			"sign":         sig,
			"sign_type":    "RSA",
		})

		httpReq := httptest.NewRequest(http.MethodPost, "/cb/pay/EPay/abcd1234", bytes.NewReader(rawJSON))
		httpReq.Header.Set("Content-Type", "application/json")
		notifyReq, err := NewNotifyRequest(httpReq)
		if err != nil {
			t.Fatalf("NewNotifyRequest json: %v", err)
		}
		if !bytes.Equal(notifyReq.RawBody, rawJSON) {
			t.Fatalf("JSON NewNotifyRequest did not preserve RawBody intact")
		}

		res, err := drv.VerifyNotify(context.Background(), cfg, notifyReq)
		if err != nil {
			t.Fatalf("VerifyNotify JSON failed: %v", err)
		}
		if res.Pending || res.TradeNo != "ORD_V2_JSON_4" || res.CallbackNo != "DALI-JSON-004" || *res.PaidAmountCents != 10000 {
			t.Fatalf("unexpected JSON notify result: %+v", res)
		}
	})

	// 5. Expired timestamp (>600s) rejected
	t.Run("V2 expired timestamp rejected", func(t *testing.T) {
		params := map[string]string{
			"pid":          "1000001",
			"trade_no":     "DALI-OLD",
			"out_trade_no": "ORD_OLD",
			"money":        "10.00",
			"timestamp":    strconv.FormatInt(fixedNow.Unix()-601, 10),
		}
		sig, _ := SignEPayRSA(platform.priv, params)
		form := url.Values{}
		for k, v := range params {
			form.Set(k, v)
		}
		form.Set("sign", sig)
		form.Set("sign_type", "RSA")

		if _, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{Method: http.MethodPost, Form: form}); err == nil {
			t.Fatalf("expected expired timestamp (>600s) to be rejected")
		}
	})

	// 6. Invalid RSA signature (signed by wrong key) rejected
	t.Run("V2 invalid RSA signature rejected", func(t *testing.T) {
		params := map[string]string{
			"pid":          "1000001",
			"trade_no":     "DALI-BAD",
			"out_trade_no": "ORD_BAD",
			"money":        "10.00",
			"timestamp":    strconv.FormatInt(fixedNow.Unix(), 10),
		}
		badSig, _ := SignEPayRSA(other.priv, params)
		form := url.Values{}
		for k, v := range params {
			form.Set(k, v)
		}
		form.Set("sign", badSig)
		form.Set("sign_type", "RSA")

		if _, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{Method: http.MethodPost, Form: form}); err == nil {
			t.Fatalf("expected invalid RSA signature to be rejected")
		}
	})
}

func TestEPayV1MD5SubmitMAPIAndNumericPID(t *testing.T) {
	// 1. Legacy Xboard config with numeric float64 pid >= 1,000,000 and accidentally pasted /submit.php
	cfg := map[string]any{
		"url":  "https://v1pay.example.com/submit.php",
		"pid":  float64(1000001),
		"key":  "legacy_xboard_md5_secret",
		"type": "wxpay",
	}
	drv := NewEPayDriver()
	payRes, err := drv.Pay(context.Background(), cfg, PayOrder{
		TradeNo:     "ORD_V1_LEGACY",
		TotalAmount: 1999,
		Subject:     "Space & UTF8 套餐",
		NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
		ReturnURL:   "https://v5.yamatu.xyz:7001/orders/ORD_V1_LEGACY",
	})
	if err != nil {
		t.Fatalf("V1 legacy Pay failed: %v", err)
	}
	if !strings.HasPrefix(payRes.Data, "https://v1pay.example.com/submit.php?") {
		t.Fatalf("URL normalization failed: %s", payRes.Data)
	}
	u, _ := url.Parse(payRes.Data)
	if u.Query().Get("pid") != "1000001" {
		t.Fatalf("numeric pid corrupted: got %q, want 1000001", u.Query().Get("pid"))
	}
	if u.Query().Get("name") != "ORD_V1_LEGACY" {
		t.Fatalf("expected clean trade_no as name, got %q", u.Query().Get("name"))
	}

	// 2. V1 GET notify with omitted sign_type & uppercase hex MD5 sign
	v1Params := map[string]string{
		"pid":          "1000001",
		"trade_no":     "V1-TXN-999",
		"out_trade_no": "ORD_V1_LEGACY",
		"type":         "wxpay",
		"money":        "19.99",
		"trade_status": "TRADE_SUCCESS",
	}
	q := url.Values{}
	for k, v := range v1Params {
		q.Set(k, v)
	}
	q.Set("sign", strings.ToUpper(SignEPayMD5(v1Params, "legacy_xboard_md5_secret")))
	// sign_type intentionally omitted!
	res, err := drv.VerifyNotify(context.Background(), cfg, &NotifyRequest{Method: http.MethodGet, Query: q})
	if err != nil {
		t.Fatalf("V1 VerifyNotify with omitted sign_type failed: %v", err)
	}
	if res.Pending || res.TradeNo != "ORD_V1_LEGACY" || res.CallbackNo != "V1-TXN-999" || *res.PaidAmountCents != 1999 {
		t.Fatalf("unexpected V1 notify result: %+v", res)
	}

	// 3. V1 mapi.php API mode via httptest.Server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/mapi.php" {
			t.Errorf("unexpected mapi request %s %s", r.Method, r.URL.Path)
		}
		_ = r.ParseForm()
		if r.PostForm.Get("clientip") != "127.0.0.1" || r.PostForm.Get("sign_type") != "MD5" {
			t.Errorf("unexpected mapi form: %v", r.PostForm)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":   1,
			"qrcode": "weixin://wxpay/bizpayurl?pr=test123",
		})
	}))
	defer srv.Close()

	apiDrv := NewEPayDriverWithClient(srv.Client())
	apiCfg := map[string]any{
		"url":         srv.URL + "/mapi.php",
		"pid":         "1000001",
		"key":         "legacy_xboard_md5_secret",
		"api_version": "v1",
		"api_mode":    "api",
		"type":        "wxpay",
	}
	apiRes, err := apiDrv.Pay(context.Background(), apiCfg, PayOrder{
		TradeNo:     "ORD_V1_MAPI",
		TotalAmount: 2500,
		NotifyURL:   "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234",
		ReturnURL:   "https://v5.yamatu.xyz:7001/orders/ORD_V1_MAPI",
	})
	if err != nil || apiRes.Type != PayTypeQR || apiRes.Data != "weixin://wxpay/bizpayurl?pr=test123" {
		t.Fatalf("V1 mapi Pay failed: res=%+v err=%v", apiRes, err)
	}
}

func TestEPayProtocolDowngradeProtection(t *testing.T) {
	merchant := generateTestRSAKeyPair(t)
	platform := generateTestRSAKeyPair(t)
	fixedNow := time.Unix(1735128000, 0)
	drv := NewEPayDriver()
	drv.nowFunc = func() time.Time { return fixedNow }

	md5Key := "real_md5_key_123"

	// Build a valid V1 MD5 callback
	v1Params := map[string]string{
		"pid":          "2002",
		"trade_no":     "TX-MD5",
		"out_trade_no": "ORD_DOWNGRADE",
		"money":        "10.00",
		"trade_status": "TRADE_SUCCESS",
	}
	v1Form := url.Values{}
	for k, v := range v1Params {
		v1Form.Set(k, v)
	}
	v1Form.Set("sign", SignEPayMD5(v1Params, md5Key))
	v1Form.Set("sign_type", "MD5")

	// Build a valid V2 RSA callback
	v2Params := map[string]string{
		"pid":          "2002",
		"trade_no":     "TX-RSA",
		"out_trade_no": "ORD_DOWNGRADE",
		"money":        "10.00",
		"timestamp":    strconv.FormatInt(fixedNow.Unix(), 10),
	}
	v2Sig, _ := SignEPayRSA(platform.priv, v2Params)
	v2Form := url.Values{}
	for k, v := range v2Params {
		v2Form.Set(k, v)
	}
	v2Form.Set("sign", v2Sig)
	v2Form.Set("sign_type", "RSA")

	// 1. V2-only gateway (auto) MUST reject MD5 callback!
	v2OnlyCfg := map[string]any{
		"url":                  "https://dalipay.example.com",
		"pid":                  "2002",
		"merchant_private_key": merchant.rawPKCS8Priv,
		"platform_public_key":  platform.rawPKIXPub,
	}
	if _, err := drv.VerifyNotify(context.Background(), v2OnlyCfg, &NotifyRequest{Method: http.MethodPost, Form: v1Form}); err == nil {
		t.Fatalf("DOWNGRADE VULNERABILITY: V2-only gateway accepted V1 MD5 callback")
	}

	// 2. V1-only gateway (auto) MUST reject RSA callback!
	v1OnlyCfg := map[string]any{
		"url": "https://epay.example.com",
		"pid": "2002",
		"key": md5Key,
	}
	if _, err := drv.VerifyNotify(context.Background(), v1OnlyCfg, &NotifyRequest{Method: http.MethodPost, Form: v2Form}); err == nil {
		t.Fatalf("PROTOCOL MISMATCH: V1-only gateway accepted V2 RSA callback")
	}

	// 3. Dual-configured gateway with explicit api_version=v2 MUST reject MD5 even with real key!
	dualV2Cfg := map[string]any{
		"url":                  "https://dalipay.example.com",
		"pid":                  "2002",
		"api_version":          "v2",
		"key":                  md5Key,
		"merchant_private_key": merchant.rawPKCS8Priv,
		"platform_public_key":  platform.rawPKIXPub,
	}
	if _, err := drv.VerifyNotify(context.Background(), dualV2Cfg, &NotifyRequest{Method: http.MethodPost, Form: v1Form}); err == nil {
		t.Fatalf("DOWNGRADE VULNERABILITY: explicit api_version=v2 accepted MD5 callback")
	}

	// 4. Dual-configured gateway with explicit api_version=v1 MUST reject RSA even with real platform_public_key!
	dualV1Cfg := map[string]any{
		"url":                  "https://dalipay.example.com",
		"pid":                  "2002",
		"api_version":          "v1",
		"key":                  md5Key,
		"merchant_private_key": merchant.rawPKCS8Priv,
		"platform_public_key":  platform.rawPKIXPub,
	}
	if _, err := drv.VerifyNotify(context.Background(), dualV1Cfg, &NotifyRequest{Method: http.MethodPost, Form: v2Form}); err == nil {
		t.Fatalf("PROTOCOL MISMATCH: explicit api_version=v1 accepted RSA callback")
	}

	// 5. Dual-configured gateway with api_version=auto accepts valid V2 RSA AND valid V1 MD5
	dualAutoCfg := map[string]any{
		"url":                  "https://dalipay.example.com",
		"pid":                  "2002",
		"api_version":          "auto",
		"key":                  md5Key,
		"merchant_private_key": merchant.rawPKCS8Priv,
		"platform_public_key":  platform.rawPKIXPub,
	}
	if res, err := drv.VerifyNotify(context.Background(), dualAutoCfg, &NotifyRequest{Method: http.MethodPost, Form: v2Form}); err != nil || res.CallbackNo != "TX-RSA" {
		t.Fatalf("dual auto failed valid V2 RSA: res=%+v err=%v", res, err)
	}
	if res, err := drv.VerifyNotify(context.Background(), dualAutoCfg, &NotifyRequest{Method: http.MethodPost, Form: v1Form}); err != nil || res.CallbackNo != "TX-MD5" {
		t.Fatalf("dual auto failed valid V1 MD5: res=%+v err=%v", res, err)
	}
}

func TestEPayURLNormalizationExactMoneyAndBuildNotifyURL(t *testing.T) {
	// URL normalization cases
	urlCases := map[string]string{
		"https://dalipay.gxftqd.com/":                   "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/submit.php":         "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/mapi.php":           "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/api/pay/submit":     "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/api/pay/create/":    "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/api.php":            "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/doc/index.html":     "https://dalipay.gxftqd.com",
		"https://dalipay.gxftqd.com/doc.html":           "https://dalipay.gxftqd.com",
		"https://pay.example.com/sub/submit.php?foo=1":  "https://pay.example.com/sub",
	}
	for in, want := range urlCases {
		if got := normalizeEPayBaseURL(in); got != want {
			t.Fatalf("normalizeEPayBaseURL(%q) = %q, want %q", in, got, want)
		}
	}

	// Exact decimal-to-cents parsing (no float64 drift)
	moneyCases := []struct {
		raw  string
		want int64
		ok   bool
	}{
		{"0.00", 0, true},
		{"0.29", 29, true},
		{"1.15", 115, true},
		{"18.99", 1899, true},
		{"19.99", 1999, true},
		{"19.9", 1990, true},
		{"19.9900", 1999, true},
		{"999999.99", 99999999, true},
		{"-1.00", 0, false},
		{"abc", 0, false},
		{"1.2.3", 0, false},
	}
	for _, tc := range moneyCases {
		got, ok := parseMajorAmountToCents(tc.raw)
		if ok != tc.ok {
			t.Fatalf("parseMajorAmountToCents(%q) ok=%v, want %v", tc.raw, ok, tc.ok)
		}
		if ok && (got == nil || *got != tc.want) {
			t.Fatalf("parseMajorAmountToCents(%q) = %v, want %d", tc.raw, got, tc.want)
		}
	}

	// BuildNotifyURL bare host normalization + path stripping + custom port preservation
	bare := "v5.yamatu.xyz:7001"
	withPath := "https://cb.yamatu.xyz:7001/cb/pay/EPay/old?x=1"
	bareWithPath := "cb2.yamatu.xyz:7001/some/path"

	gw1 := &model.Payment{Payment: "EPay", UUID: "abcd1234", NotifyDomain: &bare}
	if got := BuildNotifyURL(gw1, "", "/cb"); got != "https://v5.yamatu.xyz:7001/cb/pay/EPay/abcd1234" {
		t.Fatalf("BuildNotifyURL bare domain = %q", got)
	}

	gw2 := &model.Payment{Payment: "EPay", UUID: "abcd1234", NotifyDomain: &withPath}
	if got := BuildNotifyURL(gw2, "https://panel.example.com", "/cb"); got != "https://cb.yamatu.xyz:7001/cb/pay/EPay/abcd1234" {
		t.Fatalf("BuildNotifyURL with path = %q", got)
	}

	gw3 := &model.Payment{Payment: "EPay", UUID: "abcd1234", NotifyDomain: &bareWithPath}
	if got := BuildNotifyURL(gw3, "https://panel.example.com", "/cb"); got != "https://cb2.yamatu.xyz:7001/cb/pay/EPay/abcd1234" {
		t.Fatalf("BuildNotifyURL bare with path = %q", got)
	}
}
