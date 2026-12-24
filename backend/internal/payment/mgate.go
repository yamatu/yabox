package payment

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"yabox/pkg/crypto"
)

// MGateDriver implements the MGate MD5 payment gateway API and callback verification.
type MGateDriver struct {
	client *http.Client
}

func NewMGateDriver(client *http.Client) *MGateDriver {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &MGateDriver{client: client}
}

func (d *MGateDriver) Code() string { return "MGate" }
func (d *MGateDriver) Name() string { return "MGate" }

func (d *MGateDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{Key: "mgate_url", Label: "API URL", Type: "input", Required: true, Description: "MGate API base URL"},
		{Key: "mgate_app_id", Label: "App ID", Type: "input", Required: true, Description: "MGate application ID"},
		{Key: "mgate_app_secret", Label: "App Secret", Type: "secret", Required: true, Description: "MGate MD5 signing secret"},
		{Key: "mgate_source_currency", Label: "Source Currency", Type: "input", Required: false, Description: "Optional currency code (e.g. CNY)"},
	}
}

func (d *MGateDriver) Pay(ctx context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	baseURL := strings.TrimRight(cfgString(cfg, "mgate_url"), "/")
	appID := cfgString(cfg, "mgate_app_id")
	appSecret := cfgString(cfg, "mgate_app_secret")
	if baseURL == "" || appID == "" || appSecret == "" {
		return nil, fmt.Errorf("%w: mgate_url, mgate_app_id, and mgate_app_secret are required", ErrInvalidConfig)
	}

	params := map[string]string{
		"app_id":       appID,
		"out_trade_no": order.TradeNo,
		"total_amount": strconv.FormatInt(order.TotalAmount, 10), // MGate uses cents
		"notify_url":   order.NotifyURL,
		"return_url":   order.ReturnURL,
	}
	if cur := cfgString(cfg, "mgate_source_currency"); cur != "" {
		params["source_currency"] = cur
	}

	params["sign"] = SignMGateMD5(params, appSecret)

	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/gateway/fetch", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mgate fetch failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read mgate response: %w", err)
	}

	var parsed struct {
		Data struct {
			PayURL string `json:"pay_url"`
		} `json:"data"`
		Errors  any    `json:"errors"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode mgate response: %w", err)
	}
	if parsed.Data.PayURL == "" {
		return nil, fmt.Errorf("mgate returned empty pay_url: %s", parsed.Message)
	}

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: parsed.Data.PayURL,
	}, nil
}

func (d *MGateDriver) VerifyNotify(_ context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	appSecret := cfgString(cfg, "mgate_app_secret")
	if appSecret == "" {
		return nil, fmt.Errorf("%w: mgate_app_secret is required", ErrInvalidConfig)
	}

	params := req.Params()
	gotSign := strings.ToLower(strings.TrimSpace(params["sign"]))
	if gotSign == "" {
		return nil, fmt.Errorf("%w: missing sign", ErrVerifyFailed)
	}

	expected := SignMGateMD5(params, appSecret)
	if !crypto.ConstantTimeEqual(gotSign, expected) {
		return nil, fmt.Errorf("%w: mgate signature mismatch", ErrVerifyFailed)
	}

	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	tradeNo := strings.TrimSpace(params["trade_no"])
	if outTradeNo == "" {
		return nil, fmt.Errorf("%w: missing out_trade_no", ErrInvalidNotify)
	}
	paidCents, ok := parseMinorCents(params["total_amount"])
	if !ok {
		return nil, fmt.Errorf("%w: invalid total_amount %q", ErrInvalidNotify, params["total_amount"])
	}
	currency := strings.ToUpper(strings.TrimSpace(params["currency"]))
	if currency == "" {
		currency = strings.ToUpper(strings.TrimSpace(params["source_currency"]))
	}

	return &NotifyResult{
		TradeNo:         outTradeNo,
		CallbackNo:      tradeNo,
		PaidAmountCents: paidCents,
		Currency:        currency,
		Pending:         false,
		AckBody:         "success",
		AckContentType:  "text/plain",
	}, nil
}

// SignMGateMD5 computes lowercase MD5(url_encoded_sorted_params + secret) excluding sign.
func SignMGateMD5(params map[string]string, secret string) string {
	unsigned := sortedQueryString(params, map[string]bool{"sign": true}, true)
	sum := md5.Sum([]byte(unsigned + secret))
	return hex.EncodeToString(sum[:])
}
