package payment

import (
	"bytes"
	"context"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	ybcrypto "yabox/pkg/crypto"
)

const (
	epayVersionAuto = "auto"
	epayVersionV1   = "v1"
	epayVersionV2   = "v2"

	epayModeSubmit = "submit"
	epayModeAPI    = "api"

	epayV2MaxTimestampDriftSec int64 = 600
)

// EPayDriver implements both EPay V1 (MD5: /submit.php & /mapi.php) and EPay V2
// (SHA256WithRSA / Dalipay: /api/pay/submit & /api/pay/create), while preserving
// 100% zero-config backward compatibility with legacy Xboard {url, pid, key, type} rows.
type EPayDriver struct {
	client  *http.Client
	nowFunc func() time.Time
}

// NewEPayDriver constructs an EPayDriver with a default HTTP client.
func NewEPayDriver() *EPayDriver {
	return NewEPayDriverWithClient(nil)
}

// NewEPayDriverWithClient constructs an EPayDriver using a custom HTTP client (useful for testing).
func NewEPayDriverWithClient(client *http.Client) *EPayDriver {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &EPayDriver{
		client:  client,
		nowFunc: time.Now,
	}
}

// SetHTTPClient overrides the HTTP client used for server-to-server API mode calls.
func (d *EPayDriver) SetHTTPClient(client *http.Client) {
	if client != nil {
		d.client = client
	}
}

func (d *EPayDriver) httpClient() *http.Client {
	if d.client != nil {
		return d.client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (d *EPayDriver) now() time.Time {
	if d.nowFunc != nil {
		return d.nowFunc()
	}
	return time.Now()
}

func (d *EPayDriver) Code() string { return "EPay" }
func (d *EPayDriver) Name() string { return "EPay" }

func (d *EPayDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{
			Key:         "url",
			Label:       "Gateway URL",
			Type:        "text",
			Required:    true,
			Placeholder: "https://pay.example.com",
			Description: "Base EPay gateway URL (accidentally pasted endpoint/doc paths are stripped automatically)",
		},
		{
			Key:         "pid",
			Label:       "Merchant PID",
			Type:        "text",
			Required:    true,
			Placeholder: "1001",
			Description: "Merchant ID assigned by the EPay provider",
		},
		{
			Key:         "api_version",
			Label:       "API Version",
			Type:        "select",
			Required:    false,
			Default:     epayVersionAuto,
			Options: []FieldOption{
				{Value: epayVersionAuto, Label: "Auto (V2 RSA if keys configured, else V1 MD5)"},
				{Value: epayVersionV2, Label: "V2 (SHA256WithRSA)"},
				{Value: epayVersionV1, Label: "V1 (Legacy MD5)"},
			},
			Description: "Protocol version: auto uses V2 RSA when RSA keys are configured, otherwise V1 MD5",
		},
		{
			Key:         "api_mode",
			Label:       "API Mode",
			Type:        "select",
			Required:    false,
			Default:     epayModeSubmit,
			Options: []FieldOption{
				{Value: epayModeSubmit, Label: "Page Redirect (submit)"},
				{Value: epayModeAPI, Label: "Server API (api)"},
			},
			Description: "Checkout flow: submit redirects to gateway cashier; api invokes server-to-server order creation",
		},
		{
			Key:         "key",
			Label:       "Merchant Key (V1 MD5)",
			Type:        "secret",
			Required:    false,
			Placeholder: "MD5 signing secret",
			Description: "Required for V1 MD5 mode",
		},
		{
			Key:         "merchant_private_key",
			Label:       "Merchant Private Key (V2 RSA)",
			Type:        "textarea",
			Required:    false,
			Placeholder: "Raw Base64 or PEM RSA private key (PKCS#8 / PKCS#1)",
			Description: "Required for V2 RSA request signing",
		},
		{
			Key:         "platform_public_key",
			Label:       "Platform Public Key (V2 RSA)",
			Type:        "textarea",
			Required:    false,
			Placeholder: "Raw Base64 or PEM RSA public key (PKIX / PKCS#1)",
			Description: "Required for V2 RSA callback & response verification",
		},
		{
			Key:         "type",
			Label:       "Payment Channel",
			Type:        "text",
			Required:    false,
			Placeholder: "alipay / wxpay (optional)",
			Description: "Optional channel (e.g. alipay, wxpay); leave blank to prompt on the gateway cashier",
		},
	}
}

// Pay creates a checkout redirect URL or server-to-server QR/jump payment payload.
func (d *EPayDriver) Pay(ctx context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	baseURL := normalizeEPayBaseURL(cfgString(cfg, "url", "apiurl"))
	pid := cfgString(cfg, "pid")
	if baseURL == "" || pid == "" {
		return nil, fmt.Errorf("%w: url and pid are required", ErrInvalidConfig)
	}

	version, err := resolveEPayPayVersion(cfg)
	if err != nil {
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(cfgString(cfg, "api_mode")))
	if mode == "" {
		mode = epayModeSubmit
	}
	if mode != epayModeSubmit && mode != epayModeAPI {
		return nil, fmt.Errorf("%w: unsupported api_mode %q", ErrInvalidConfig, mode)
	}

	name := strings.TrimSpace(order.TradeNo)
	money := formatCentsYuan(order.TotalAmount)
	payType := cfgString(cfg, "type")

	switch version {
	case epayVersionV2:
		if mode == epayModeAPI {
			return d.payV2API(ctx, cfg, baseURL, pid, payType, name, money, order)
		}
		return d.payV2Submit(cfg, baseURL, pid, payType, name, money, order)
	default:
		if mode == epayModeAPI {
			return d.payV1API(ctx, cfg, baseURL, pid, payType, name, money, order)
		}
		return d.payV1Submit(cfg, baseURL, pid, payType, name, money, order)
	}
}

func (d *EPayDriver) payV1Submit(cfg map[string]any, baseURL, pid, payType, name, money string, order PayOrder) (*PayResult, error) {
	key := cfgString(cfg, "key")
	if key == "" {
		return nil, fmt.Errorf("%w: key is required for EPay V1", ErrInvalidConfig)
	}

	params := map[string]string{
		"money":        money,
		"name":         name,
		"notify_url":   order.NotifyURL,
		"out_trade_no": order.TradeNo,
		"pid":          pid,
		"return_url":   order.ReturnURL,
	}
	if payType != "" {
		params["type"] = payType
	}

	sign := SignEPayMD5(params, key)

	q := url.Values{}
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			q.Set(k, v)
		}
	}
	q.Set("sign", sign)
	q.Set("sign_type", "MD5")

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: baseURL + "/submit.php?" + q.Encode(),
	}, nil
}

func (d *EPayDriver) payV1API(ctx context.Context, cfg map[string]any, baseURL, pid, payType, name, money string, order PayOrder) (*PayResult, error) {
	key := cfgString(cfg, "key")
	if key == "" {
		return nil, fmt.Errorf("%w: key is required for EPay V1", ErrInvalidConfig)
	}

	clientIP := strings.TrimSpace(order.ClientIP)
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}

	params := map[string]string{
		"pid":          pid,
		"out_trade_no": order.TradeNo,
		"notify_url":   order.NotifyURL,
		"return_url":   order.ReturnURL,
		"name":         name,
		"money":        money,
		"clientip":     clientIP,
		"device":       "pc",
	}
	if payType != "" {
		params["type"] = payType
	}

	sign := SignEPayMD5(params, key)

	form := url.Values{}
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			form.Set(k, v)
		}
	}
	form.Set("sign", sign)
	form.Set("sign_type", "MD5")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/mapi.php", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := d.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("epay v1 mapi request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read epay v1 mapi response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("epay v1 mapi http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	respParams, err := decodeFlatJSONParams(body)
	if err != nil {
		return nil, fmt.Errorf("decode epay v1 mapi response: %w", err)
	}
	if strings.TrimSpace(respParams["code"]) != "1" {
		msg := strings.TrimSpace(respParams["msg"])
		if msg == "" {
			msg = "code=" + respParams["code"]
		}
		return nil, fmt.Errorf("epay v1 mapi error: %s", msg)
	}

	if qrcode := strings.TrimSpace(respParams["qrcode"]); qrcode != "" {
		return &PayResult{Type: PayTypeQR, Mode: PayModeQR, Data: qrcode}, nil
	}
	if payURL := strings.TrimSpace(respParams["payurl"]); payURL != "" {
		return &PayResult{Type: PayTypeRedirect, Mode: PayModeRedirect, Data: payURL}, nil
	}
	if scheme := strings.TrimSpace(respParams["urlscheme"]); scheme != "" {
		return &PayResult{Type: PayTypeRedirect, Mode: PayModeRedirect, Data: scheme}, nil
	}
	return nil, errors.New("epay v1 mapi response missing qrcode/payurl/urlscheme")
}

func (d *EPayDriver) payV2Submit(cfg map[string]any, baseURL, pid, payType, name, money string, order PayOrder) (*PayResult, error) {
	privRaw := cfgString(cfg, "merchant_private_key")
	if privRaw == "" {
		return nil, fmt.Errorf("%w: merchant_private_key is required for EPay V2", ErrInvalidConfig)
	}
	privKey, err := ParseRSAPrivateKey(privRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: parse merchant_private_key: %v", ErrInvalidConfig, err)
	}

	params := map[string]string{
		"pid":          pid,
		"out_trade_no": order.TradeNo,
		"notify_url":   order.NotifyURL,
		"return_url":   order.ReturnURL,
		"name":         name,
		"money":        money,
		"timestamp":    strconv.FormatInt(d.now().Unix(), 10),
	}
	if payType != "" {
		params["type"] = payType
	}

	sign, err := SignEPayRSA(privKey, params)
	if err != nil {
		return nil, fmt.Errorf("sign epay v2 submit request: %w", err)
	}

	q := url.Values{}
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			q.Set(k, v)
		}
	}
	q.Set("sign", sign)
	q.Set("sign_type", "RSA")

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: baseURL + "/api/pay/submit?" + q.Encode(),
	}, nil
}

func (d *EPayDriver) payV2API(ctx context.Context, cfg map[string]any, baseURL, pid, payType, name, money string, order PayOrder) (*PayResult, error) {
	privRaw := cfgString(cfg, "merchant_private_key")
	if privRaw == "" {
		return nil, fmt.Errorf("%w: merchant_private_key is required for EPay V2", ErrInvalidConfig)
	}
	privKey, err := ParseRSAPrivateKey(privRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: parse merchant_private_key: %v", ErrInvalidConfig, err)
	}

	clientIP := strings.TrimSpace(order.ClientIP)
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}
	method := "web"
	if payType == "" {
		method = "jump"
	}

	params := map[string]string{
		"pid":          pid,
		"method":       method,
		"device":       "pc",
		"out_trade_no": order.TradeNo,
		"notify_url":   order.NotifyURL,
		"return_url":   order.ReturnURL,
		"name":         name,
		"money":        money,
		"clientip":     clientIP,
		"timestamp":    strconv.FormatInt(d.now().Unix(), 10),
	}
	if payType != "" {
		params["type"] = payType
	}

	sign, err := SignEPayRSA(privKey, params)
	if err != nil {
		return nil, fmt.Errorf("sign epay v2 create request: %w", err)
	}

	form := url.Values{}
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			form.Set(k, v)
		}
	}
	form.Set("sign", sign)
	form.Set("sign_type", "RSA")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/pay/create", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := d.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("epay v2 create request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read epay v2 create response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("epay v2 create http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	respParams, err := decodeFlatJSONParams(body)
	if err != nil {
		return nil, fmt.Errorf("decode epay v2 create response: %w", err)
	}
	if strings.TrimSpace(respParams["code"]) != "0" {
		msg := strings.TrimSpace(respParams["msg"])
		if msg == "" {
			msg = "code=" + respParams["code"]
		}
		return nil, fmt.Errorf("epay v2 create error: %s", msg)
	}

	// Fail closed: whenever platform_public_key is configured, require and verify the response RSA signature.
	if pubRaw := cfgString(cfg, "platform_public_key"); pubRaw != "" {
		if st := strings.ToUpper(strings.TrimSpace(respParams["sign_type"])); st != "" && st != "RSA" {
			return nil, fmt.Errorf("epay v2 response unsupported sign_type %q", st)
		}
		respSign := strings.TrimSpace(respParams["sign"])
		if respSign == "" {
			return nil, errors.New("epay v2 response missing sign")
		}
		pubKey, err := ParseRSAPublicKey(pubRaw)
		if err != nil {
			return nil, fmt.Errorf("%w: parse platform_public_key: %v", ErrInvalidConfig, err)
		}
		if err := d.validateV2Timestamp(respParams["timestamp"]); err != nil {
			return nil, fmt.Errorf("epay v2 response timestamp invalid: %w", err)
		}
		if err := VerifyEPayRSA(pubKey, respParams, respSign); err != nil {
			return nil, fmt.Errorf("epay v2 response signature verification failed: %w", err)
		}
	}

	payTypeResp := strings.ToLower(strings.TrimSpace(respParams["pay_type"]))
	payInfo := strings.TrimSpace(respParams["pay_info"])
	if payInfo == "" {
		return nil, errors.New("epay v2 create response missing pay_info")
	}

	switch payTypeResp {
	case "qrcode":
		return &PayResult{Type: PayTypeQR, Mode: PayModeQR, Data: payInfo}, nil
	case "jump", "urlscheme":
		return &PayResult{Type: PayTypeRedirect, Mode: PayModeRedirect, Data: payInfo}, nil
	default:
		if strings.HasPrefix(payInfo, "http://") || strings.HasPrefix(payInfo, "https://") {
			return &PayResult{Type: PayTypeRedirect, Mode: PayModeRedirect, Data: payInfo}, nil
		}
		return nil, fmt.Errorf("unsupported epay v2 pay_type %q", payTypeResp)
	}
}

// VerifyNotify verifies both EPay V2 (SHA256WithRSA) and V1 (MD5) async callbacks
// across GET query, POST urlencoded, multipart/form-data, and JSON payloads without
// allowing protocol downgrade attacks.
func (d *EPayDriver) VerifyNotify(_ context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	if req == nil {
		return nil, fmt.Errorf("%w: nil notify request", ErrInvalidNotify)
	}
	configuredPID := cfgString(cfg, "pid")
	if configuredPID == "" {
		return nil, fmt.Errorf("%w: pid is required", ErrInvalidConfig)
	}

	params := req.Params()
	gotPID := strings.TrimSpace(params["pid"])
	if gotPID == "" || gotPID != configuredPID {
		return nil, fmt.Errorf("%w: pid mismatch", ErrVerifyFailed)
	}

	usedVersion, err := d.verifyNotifySignature(cfg, params)
	if err != nil {
		return nil, err
	}

	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	callbackNo := strings.TrimSpace(params["trade_no"])
	if callbackNo == "" {
		callbackNo = strings.TrimSpace(params["api_trade_no"])
	}

	status := strings.TrimSpace(params["trade_status"])
	if usedVersion == epayVersionV2 {
		// Dalipay V2 POST callbacks may omit trade_status; SDK_2.0 GET callbacks include trade_status=TRADE_SUCCESS.
		if status != "" && !strings.EqualFold(status, "TRADE_SUCCESS") {
			return &NotifyResult{
				TradeNo:        outTradeNo,
				CallbackNo:     callbackNo,
				Pending:        true,
				AckBody:        "success",
				AckContentType: "text/plain",
			}, nil
		}
	} else {
		if !strings.EqualFold(status, "TRADE_SUCCESS") {
			return &NotifyResult{
				TradeNo:        outTradeNo,
				CallbackNo:     callbackNo,
				Pending:        true,
				AckBody:        "success",
				AckContentType: "text/plain",
			}, nil
		}
	}

	if outTradeNo == "" {
		return nil, fmt.Errorf("%w: missing out_trade_no", ErrInvalidNotify)
	}
	if callbackNo == "" {
		return nil, fmt.Errorf("%w: missing trade_no", ErrInvalidNotify)
	}

	paidCents, ok := parseMajorAmountToCents(params["money"])
	if !ok {
		return nil, fmt.Errorf("%w: invalid money %q", ErrInvalidNotify, params["money"])
	}

	return &NotifyResult{
		TradeNo:         outTradeNo,
		CallbackNo:      callbackNo,
		PaidAmountCents: paidCents,
		Pending:         false,
		AckBody:         "success",
		AckContentType:  "text/plain",
	}, nil
}

func (d *EPayDriver) verifyNotifySignature(cfg map[string]any, params map[string]string) (string, error) {
	apiVer := strings.ToLower(strings.TrimSpace(cfgString(cfg, "api_version")))
	key := cfgString(cfg, "key")
	pubRaw := cfgString(cfg, "platform_public_key")
	privRaw := cfgString(cfg, "merchant_private_key")

	switch apiVer {
	case epayVersionV2:
		if err := d.verifyV2Notify(pubRaw, params); err != nil {
			return "", err
		}
		return epayVersionV2, nil

	case epayVersionV1:
		if err := verifyV1Notify(key, params); err != nil {
			return "", err
		}
		return epayVersionV1, nil

	case "", epayVersionAuto:
		hasV2 := pubRaw != ""
		hasV1 := key != ""
		if !hasV2 && !hasV1 {
			if privRaw != "" {
				return "", fmt.Errorf("%w: platform_public_key is required for EPay V2 verification", ErrInvalidConfig)
			}
			return "", fmt.Errorf("%w: key or platform_public_key is required", ErrInvalidConfig)
		}
		// Strict no-downgrade enforcement when only one protocol's credentials are configured.
		if hasV2 && !hasV1 {
			if err := d.verifyV2Notify(pubRaw, params); err != nil {
				return "", err
			}
			return epayVersionV2, nil
		}
		if hasV1 && !hasV2 {
			if err := verifyV1Notify(key, params); err != nil {
				return "", err
			}
			return epayVersionV1, nil
		}

		// Both V1 key and V2 platform_public_key are configured under auto: dispatch by sign_type
		// and always cryptographically verify against the configured key.
		signType := strings.ToUpper(strings.TrimSpace(params["sign_type"]))
		switch signType {
		case "RSA":
			if err := d.verifyV2Notify(pubRaw, params); err != nil {
				return "", err
			}
			return epayVersionV2, nil
		case "MD5":
			if err := verifyV1Notify(key, params); err != nil {
				return "", err
			}
			return epayVersionV1, nil
		case "":
			if err := d.verifyV2Notify(pubRaw, params); err == nil {
				return epayVersionV2, nil
			}
			if err := verifyV1Notify(key, params); err == nil {
				return epayVersionV1, nil
			}
			return "", fmt.Errorf("%w: epay signature mismatch", ErrVerifyFailed)
		default:
			return "", fmt.Errorf("%w: unsupported sign_type %q", ErrVerifyFailed, signType)
		}

	default:
		return "", fmt.Errorf("%w: unsupported api_version %q", ErrInvalidConfig, apiVer)
	}
}

func (d *EPayDriver) verifyV2Notify(pubRaw string, params map[string]string) error {
	if pubRaw == "" {
		return fmt.Errorf("%w: platform_public_key is required for EPay V2", ErrInvalidConfig)
	}
	if signType := strings.ToUpper(strings.TrimSpace(params["sign_type"])); signType != "" && signType != "RSA" {
		return fmt.Errorf("%w: unsupported sign_type %q for EPay V2", ErrVerifyFailed, signType)
	}
	gotSign := strings.TrimSpace(params["sign"])
	if gotSign == "" {
		return fmt.Errorf("%w: missing sign", ErrVerifyFailed)
	}
	if err := d.validateV2Timestamp(params["timestamp"]); err != nil {
		return err
	}
	pubKey, err := ParseRSAPublicKey(pubRaw)
	if err != nil {
		return fmt.Errorf("%w: parse platform_public_key: %v", ErrInvalidConfig, err)
	}
	if err := VerifyEPayRSA(pubKey, params, gotSign); err != nil {
		return fmt.Errorf("%w: epay v2 rsa signature mismatch: %v", ErrVerifyFailed, err)
	}
	return nil
}

func verifyV1Notify(key string, params map[string]string) error {
	if key == "" {
		return fmt.Errorf("%w: key is required for EPay V1", ErrInvalidConfig)
	}
	if signType := strings.ToUpper(strings.TrimSpace(params["sign_type"])); signType != "" && signType != "MD5" {
		return fmt.Errorf("%w: unsupported sign_type %q for EPay V1", ErrVerifyFailed, signType)
	}
	gotSign := strings.ToLower(strings.TrimSpace(params["sign"]))
	if gotSign == "" {
		return fmt.Errorf("%w: missing sign", ErrVerifyFailed)
	}
	expected := SignEPayMD5(params, key)
	if !ybcrypto.ConstantTimeEqual(gotSign, expected) {
		return fmt.Errorf("%w: epay signature mismatch", ErrVerifyFailed)
	}
	return nil
}

func (d *EPayDriver) validateV2Timestamp(tsRaw string) error {
	s := strings.TrimSpace(tsRaw)
	if s == "" {
		return nil
	}
	ts, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: invalid timestamp %q", ErrVerifyFailed, s)
	}
	diff := d.now().Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > epayV2MaxTimestampDriftSec {
		return fmt.Errorf("%w: timestamp expired (drift %ds)", ErrVerifyFailed, diff)
	}
	return nil
}

func resolveEPayPayVersion(cfg map[string]any) (string, error) {
	apiVer := strings.ToLower(strings.TrimSpace(cfgString(cfg, "api_version")))
	key := cfgString(cfg, "key")
	privRaw := cfgString(cfg, "merchant_private_key")
	pubRaw := cfgString(cfg, "platform_public_key")

	switch apiVer {
	case epayVersionV2:
		if privRaw == "" {
			return "", fmt.Errorf("%w: merchant_private_key is required for EPay V2", ErrInvalidConfig)
		}
		return epayVersionV2, nil
	case epayVersionV1:
		if key == "" {
			return "", fmt.Errorf("%w: key is required for EPay V1", ErrInvalidConfig)
		}
		return epayVersionV1, nil
	case "", epayVersionAuto:
		if privRaw != "" && pubRaw != "" {
			return epayVersionV2, nil
		}
		if key != "" {
			return epayVersionV1, nil
		}
		if privRaw != "" {
			return "", fmt.Errorf("%w: platform_public_key is required alongside merchant_private_key in auto mode", ErrInvalidConfig)
		}
		return "", fmt.Errorf("%w: key (V1) or merchant_private_key + platform_public_key (V2) is required", ErrInvalidConfig)
	default:
		return "", fmt.Errorf("%w: unsupported api_version %q", ErrInvalidConfig, apiVer)
	}
}

// normalizeEPayBaseURL strips trailing slashes and accidentally pasted endpoint/doc suffixes.
func normalizeEPayBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	suffixes := []string{
		"/api/pay/submit",
		"/api/pay/create",
		"/api/pay/query",
		"/submit.php",
		"/mapi.php",
		"/api.php",
		"/doc/index.html",
		"/doc/pay_notify.html",
		"/doc_old.html",
		"/doc.html",
	}

	if u, err := url.Parse(s); err == nil && u.Scheme != "" && u.Host != "" {
		u.RawQuery = ""
		u.Fragment = ""
		p := strings.TrimRight(u.Path, "/")
		lowerP := strings.ToLower(p)
		for _, suf := range suffixes {
			if strings.HasSuffix(lowerP, suf) {
				p = strings.TrimRight(p[:len(p)-len(suf)], "/")
				break
			}
		}
		u.Path = p
		return strings.TrimRight(u.String(), "/")
	}

	s = strings.TrimRight(s, "/")
	lowerS := strings.ToLower(s)
	for _, suf := range suffixes {
		if strings.HasSuffix(lowerS, suf) {
			s = strings.TrimRight(s[:len(s)-len(suf)], "/")
			break
		}
	}
	return s
}

func decodeFlatJSONParams(body []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		if s, ok := scalarJSONToString(v); ok {
			out[k] = s
		}
	}
	return out, nil
}

// epaySignContent builds the canonical EPay signing string:
// ASCII-sorted keys excluding sign, sign_type, and whitespace-only values, joined raw as k=v&k2=v2.
func epaySignContent(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if k == "sign" || k == "sign_type" {
			continue
		}
		if strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	return strings.Join(parts, "&")
}

// SignEPayMD5 computes lowercase MD5(sorted_raw_params + key) excluding sign, sign_type, and empty values.
func SignEPayMD5(params map[string]string, key string) string {
	unsigned := epaySignContent(params)
	sum := md5.Sum([]byte(unsigned + key))
	return hex.EncodeToString(sum[:])
}

// SignEPayRSA computes standard Base64 SHA256WithRSA (PKCS1v15) over epaySignContent(params).
func SignEPayRSA(priv *rsa.PrivateKey, params map[string]string) (string, error) {
	if priv == nil {
		return "", errors.New("nil rsa private key")
	}
	unsigned := epaySignContent(params)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyEPayRSA verifies a Base64 SHA256WithRSA (PKCS1v15) EPay V2 signature,
// normalizing spaces to '+' (for GET query string decoding) and supporting standard & raw Base64.
func VerifyEPayRSA(pub *rsa.PublicKey, params map[string]string, signB64 string) error {
	if pub == nil {
		return errors.New("nil rsa public key")
	}
	normalized := strings.NewReplacer(" ", "+", "\r", "", "\n", "").Replace(strings.TrimSpace(signB64))
	sig, err := decodeBase64Flexible(normalized)
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	unsigned := epaySignContent(params)
	digest := sha256.Sum256([]byte(unsigned))
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig)
}
