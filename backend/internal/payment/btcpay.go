package payment

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"yabox/pkg/crypto"
)

// BTCPayDriver implements BTCPay Server Greenfield Invoice API and HMAC-SHA256 webhooks.
// SECURITY FIX: strictly requires event.Type == "InvoiceSettled" before marking orders paid.
type BTCPayDriver struct {
	client *http.Client
}

func NewBTCPayDriver(client *http.Client) *BTCPayDriver {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &BTCPayDriver{client: client}
}

func (d *BTCPayDriver) Code() string { return "BTCPay" }
func (d *BTCPayDriver) Name() string { return "BTCPay Server" }

func (d *BTCPayDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{Key: "btcpay_url", Label: "Server URL", Type: "input", Required: true, Description: "BTCPay Server URL (e.g. https://btcpay.example.com)"},
		{Key: "btcpay_storeId", Label: "Store ID", Type: "input", Required: true, Description: "BTCPay Store ID"},
		{Key: "btcpay_api_key", Label: "API Key", Type: "secret", Required: true, Description: "Greenfield API Key"},
		{Key: "btcpay_webhook_key", Label: "Webhook Secret", Type: "secret", Required: true, Description: "Webhook HMAC-SHA256 signing secret"},
		{Key: "btcpay_currency", Label: "Currency", Type: "input", Required: false, Default: "CNY", Description: "Invoice fiat currency (default CNY)"},
	}
}

func (d *BTCPayDriver) Pay(ctx context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	baseURL := strings.TrimRight(cfgString(cfg, "btcpay_url"), "/")
	storeID := cfgString(cfg, "btcpay_storeId", "btcpay_store_id")
	apiKey := cfgString(cfg, "btcpay_api_key")
	if baseURL == "" || storeID == "" || apiKey == "" {
		return nil, fmt.Errorf("%w: btcpay_url, btcpay_storeId, and btcpay_api_key are required", ErrInvalidConfig)
	}

	currency := cfgString(cfg, "btcpay_currency")
	if currency == "" {
		currency = order.Currency
	}
	if currency == "" {
		currency = "CNY"
	}

	payload := map[string]any{
		"amount":   formatCentsYuan(order.TotalAmount),
		"currency": currency,
		"metadata": map[string]any{
			"orderId": order.TradeNo,
			"userId":  order.UserID,
		},
		"checkout": map[string]any{
			"redirectURL": order.ReturnURL,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/api/v1/stores/%s/invoices", baseURL, storeID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "token "+apiKey)

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("btcpay create invoice failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("btcpay create invoice status %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		ID           string `json:"id"`
		CheckoutLink string `json:"checkoutLink"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode btcpay response: %w", err)
	}
	if parsed.CheckoutLink == "" {
		return nil, fmt.Errorf("btcpay returned empty checkoutLink")
	}

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: parsed.CheckoutLink,
	}, nil
}

func (d *BTCPayDriver) VerifyNotify(ctx context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	webhookKey := cfgString(cfg, "btcpay_webhook_key")
	if webhookKey == "" {
		return nil, fmt.Errorf("%w: btcpay_webhook_key is required", ErrInvalidConfig)
	}
	if req == nil || len(req.RawBody) == 0 {
		return nil, fmt.Errorf("%w: empty webhook body", ErrInvalidNotify)
	}

	sigHeader := strings.TrimSpace(req.Headers.Get("Btcpay-Sig"))
	if sigHeader == "" {
		return nil, fmt.Errorf("%w: missing Btcpay-Sig header", ErrVerifyFailed)
	}
	gotHex := strings.ToLower(strings.TrimPrefix(sigHeader, "sha256="))
	expectedHex := SignHMACSHA256Hex(req.RawBody, webhookKey)
	if !crypto.ConstantTimeEqual(gotHex, expectedHex) {
		return nil, fmt.Errorf("%w: btcpay hmac mismatch", ErrVerifyFailed)
	}

	var event struct {
		Type      string `json:"type"`
		StoreID   string `json:"storeId"`
		InvoiceID string `json:"invoiceId"`
		Amount    string `json:"amount"`
		Currency  string `json:"currency"`
		Metadata  struct {
			OrderID string `json:"orderId"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(req.RawBody, &event); err != nil {
		return nil, fmt.Errorf("%w: invalid json: %v", ErrInvalidNotify, err)
	}

	// CRITICAL SECURITY FIX: Ignore all non-settled events cleanly (InvoiceCreated,
	// InvoiceReceivedPayment, InvoiceProcessing, InvoiceExpired, InvoiceInvalid, etc.).
	if event.Type != "InvoiceSettled" {
		return &NotifyResult{
			TradeNo:        event.Metadata.OrderID,
			CallbackNo:     event.InvoiceID,
			Pending:        true,
			AckBody:        "ignored",
			AckContentType: "text/plain",
		}, nil
	}

	tradeNo := strings.TrimSpace(event.Metadata.OrderID)
	amtStr := strings.TrimSpace(event.Amount)
	curStr := strings.ToUpper(strings.TrimSpace(event.Currency))
	if tradeNo == "" && event.InvoiceID != "" {
		fetchedOrderID, fetchedAmt, fetchedCur, settled, err := d.fetchInvoiceDetails(ctx, cfg, event.InvoiceID)
		if err != nil {
			return nil, err
		}
		if !settled {
			return &NotifyResult{
				TradeNo:        fetchedOrderID,
				CallbackNo:     event.InvoiceID,
				Pending:        true,
				AckBody:        "ignored",
				AckContentType: "text/plain",
			}, nil
		}
		tradeNo = fetchedOrderID
		if amtStr == "" {
			amtStr = fetchedAmt
		}
		if curStr == "" {
			curStr = fetchedCur
		}
	}

	if tradeNo == "" {
		return nil, fmt.Errorf("%w: missing orderId in InvoiceSettled event", ErrInvalidNotify)
	}
	paidCents, ok := parseMajorAmountToCents(amtStr)
	if !ok {
		return nil, fmt.Errorf("%w: invalid btcpay amount %q", ErrInvalidNotify, amtStr)
	}

	return &NotifyResult{
		TradeNo:         tradeNo,
		CallbackNo:      event.InvoiceID,
		PaidAmountCents: paidCents,
		Currency:        curStr,
		Pending:         false,
		AckBody:         "success",
		AckContentType:  "text/plain",
	}, nil
}

func (d *BTCPayDriver) fetchInvoiceDetails(ctx context.Context, cfg map[string]any, invoiceID string) (string, string, string, bool, error) {
	baseURL := strings.TrimRight(cfgString(cfg, "btcpay_url"), "/")
	storeID := cfgString(cfg, "btcpay_storeId", "btcpay_store_id")
	apiKey := cfgString(cfg, "btcpay_api_key")
	if baseURL == "" || storeID == "" || apiKey == "" {
		return "", "", "", false, fmt.Errorf("%w: missing btcpay API credentials for invoice lookup", ErrInvalidConfig)
	}

	endpoint := fmt.Sprintf("%s/api/v1/stores/%s/invoices/%s", baseURL, storeID, invoiceID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", "", false, err
	}
	req.Header.Set("Authorization", "token "+apiKey)

	resp, err := d.client.Do(req)
	if err != nil {
		return "", "", "", false, fmt.Errorf("btcpay fetch invoice failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", "", false, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", "", false, fmt.Errorf("btcpay fetch invoice status %d", resp.StatusCode)
	}

	var inv struct {
		Status   string `json:"status"`
		Amount   string `json:"amount"`
		Currency string `json:"currency"`
		Metadata struct {
			OrderID string `json:"orderId"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &inv); err != nil {
		return "", "", "", false, err
	}
	return strings.TrimSpace(inv.Metadata.OrderID), strings.TrimSpace(inv.Amount), strings.ToUpper(strings.TrimSpace(inv.Currency)), strings.EqualFold(inv.Status, "Settled"), nil
}

// SignHMACSHA256Hex returns the lowercase hex HMAC-SHA256 digest of payload under secret.
func SignHMACSHA256Hex(payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}
