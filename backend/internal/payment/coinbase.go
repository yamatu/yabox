package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"yabox/pkg/crypto"
)

const defaultCoinbaseURL = "https://api.commerce.coinbase.com"

// CoinbaseDriver implements Coinbase Commerce Charges API and HMAC-SHA256 webhooks.
// SECURITY FIX: strictly requires event.Type == "charge:confirmed" before settling orders.
type CoinbaseDriver struct {
	client *http.Client
}

func NewCoinbaseDriver(client *http.Client) *CoinbaseDriver {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &CoinbaseDriver{client: client}
}

func (d *CoinbaseDriver) Code() string { return "Coinbase" }
func (d *CoinbaseDriver) Name() string { return "Coinbase Commerce" }

func (d *CoinbaseDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{Key: "coinbase_url", Label: "API URL", Type: "input", Required: false, Default: defaultCoinbaseURL, Description: "Coinbase Commerce API URL"},
		{Key: "coinbase_api_key", Label: "API Key", Type: "secret", Required: true, Description: "Coinbase Commerce API key"},
		{Key: "coinbase_webhook_key", Label: "Webhook Shared Secret", Type: "secret", Required: true, Description: "Webhook HMAC-SHA256 shared secret"},
		{Key: "coinbase_currency", Label: "Currency", Type: "input", Required: false, Default: "CNY", Description: "Local pricing currency (default CNY)"},
	}
}

func (d *CoinbaseDriver) Pay(ctx context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	baseURL := strings.TrimRight(cfgString(cfg, "coinbase_url"), "/")
	if baseURL == "" {
		baseURL = defaultCoinbaseURL
	}
	apiKey := cfgString(cfg, "coinbase_api_key")
	if apiKey == "" {
		return nil, fmt.Errorf("%w: coinbase_api_key is required", ErrInvalidConfig)
	}

	currency := cfgString(cfg, "coinbase_currency")
	if currency == "" {
		currency = order.Currency
	}
	if currency == "" {
		currency = "CNY"
	}

	name := order.Subject
	if name == "" {
		name = "Order " + order.TradeNo
	}

	payload := map[string]any{
		"name":         name,
		"description":  "Order " + order.TradeNo,
		"pricing_type": "fixed_price",
		"local_price": map[string]string{
			"amount":   formatCentsYuan(order.TotalAmount),
			"currency": currency,
		},
		"metadata": map[string]any{
			"out_trade_no": order.TradeNo,
			"trade_no":     order.TradeNo,
			"user_id":      order.UserID,
		},
		"redirect_url": order.ReturnURL,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/charges", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CC-Api-Key", apiKey)
	req.Header.Set("X-CC-Version", "2018-03-22")

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("coinbase create charge failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("coinbase create charge status %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Data struct {
			HostedURL string `json:"hosted_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode coinbase response: %w", err)
	}
	if parsed.Data.HostedURL == "" {
		return nil, fmt.Errorf("coinbase returned empty hosted_url")
	}

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: parsed.Data.HostedURL,
	}, nil
}

func (d *CoinbaseDriver) VerifyNotify(_ context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	webhookKey := cfgString(cfg, "coinbase_webhook_key")
	if webhookKey == "" {
		return nil, fmt.Errorf("%w: coinbase_webhook_key is required", ErrInvalidConfig)
	}
	if req == nil || len(req.RawBody) == 0 {
		return nil, fmt.Errorf("%w: empty webhook body", ErrInvalidNotify)
	}

	gotSig := strings.ToLower(strings.TrimSpace(req.Headers.Get("X-Cc-Webhook-Signature")))
	if gotSig == "" {
		return nil, fmt.Errorf("%w: missing X-Cc-Webhook-Signature header", ErrVerifyFailed)
	}
	expected := SignHMACSHA256Hex(req.RawBody, webhookKey)
	if !crypto.ConstantTimeEqual(gotSig, expected) {
		return nil, fmt.Errorf("%w: coinbase hmac mismatch", ErrVerifyFailed)
	}

	var payload struct {
		Event struct {
			Type string `json:"type"`
			Data struct {
				ID       string `json:"id"`
				Code     string `json:"code"`
				Metadata struct {
					OutTradeNo string `json:"out_trade_no"`
					TradeNo    string `json:"trade_no"`
				} `json:"metadata"`
				Pricing struct {
					Local struct {
						Amount   string `json:"amount"`
						Currency string `json:"currency"`
					} `json:"local"`
				} `json:"pricing"`
			} `json:"data"`
		} `json:"event"`
	}
	if err := json.Unmarshal(req.RawBody, &payload); err != nil {
		return nil, fmt.Errorf("%w: invalid json: %v", ErrInvalidNotify, err)
	}

	tradeNo := strings.TrimSpace(payload.Event.Data.Metadata.OutTradeNo)
	if tradeNo == "" {
		tradeNo = strings.TrimSpace(payload.Event.Data.Metadata.TradeNo)
	}
	callbackNo := strings.TrimSpace(payload.Event.Data.Code)
	if callbackNo == "" {
		callbackNo = strings.TrimSpace(payload.Event.Data.ID)
	}

	// CRITICAL SECURITY FIX: Only settle on charge:confirmed; safely ignore charge:created,
	// charge:pending, charge:failed, charge:delayed, etc.
	if payload.Event.Type != "charge:confirmed" {
		return &NotifyResult{
			TradeNo:        tradeNo,
			CallbackNo:     callbackNo,
			Pending:        true,
			AckBody:        "ignored",
			AckContentType: "text/plain",
		}, nil
	}

	if tradeNo == "" {
		return nil, fmt.Errorf("%w: missing trade_no in charge:confirmed metadata", ErrInvalidNotify)
	}
	paidCents, ok := parseMajorAmountToCents(payload.Event.Data.Pricing.Local.Amount)
	if !ok {
		return nil, fmt.Errorf("%w: invalid local pricing amount %q", ErrInvalidNotify, payload.Event.Data.Pricing.Local.Amount)
	}

	return &NotifyResult{
		TradeNo:         tradeNo,
		CallbackNo:      callbackNo,
		PaidAmountCents: paidCents,
		Currency:        strings.ToUpper(strings.TrimSpace(payload.Event.Data.Pricing.Local.Currency)),
		Pending:         false,
		AckBody:         "success",
		AckContentType:  "text/plain",
	}, nil
}
