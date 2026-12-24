package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"yabox/pkg/crypto"
)

const defaultCoinPaymentsURL = "https://www.coinpayments.net/index.php"

// CoinPaymentsDriver implements CoinPayments checkout redirect and HMAC-SHA512 IPN verification.
// BUG FIX: cleanly handles pending IPNs (0 <= status < 100 && status != 2) returning 200 "IPN OK"
// without crashing or marking orders paid.
type CoinPaymentsDriver struct{}

func NewCoinPaymentsDriver() *CoinPaymentsDriver { return &CoinPaymentsDriver{} }

func (d *CoinPaymentsDriver) Code() string { return "CoinPayments" }
func (d *CoinPaymentsDriver) Name() string { return "CoinPayments" }

func (d *CoinPaymentsDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{Key: "coinpayments_merchant_id", Label: "Merchant ID", Type: "input", Required: true, Description: "CoinPayments Merchant ID"},
		{Key: "coinpayments_ipn_secret", Label: "IPN Secret", Type: "secret", Required: true, Description: "CoinPayments IPN HMAC-SHA512 secret"},
		{Key: "coinpayments_currency", Label: "Currency", Type: "input", Required: false, Default: "CNY", Description: "Pricing currency (default CNY)"},
	}
}

func (d *CoinPaymentsDriver) Pay(_ context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	merchantID := cfgString(cfg, "coinpayments_merchant_id")
	if merchantID == "" {
		return nil, fmt.Errorf("%w: coinpayments_merchant_id is required", ErrInvalidConfig)
	}
	currency := cfgString(cfg, "coinpayments_currency")
	if currency == "" {
		currency = order.Currency
	}
	if currency == "" {
		currency = "CNY"
	}
	checkoutURL := cfgString(cfg, "coinpayments_url")
	if checkoutURL == "" {
		checkoutURL = defaultCoinPaymentsURL
	}

	itemName := order.Subject
	if itemName == "" {
		itemName = "Order " + order.TradeNo
	}

	q := url.Values{}
	q.Set("cmd", "_pay_simple")
	q.Set("reset", "1")
	q.Set("merchant", merchantID)
	q.Set("item_name", itemName)
	q.Set("invoice", order.TradeNo)
	q.Set("currency", currency)
	q.Set("amountf", formatCentsYuan(order.TotalAmount))
	q.Set("ipn_url", order.NotifyURL)
	q.Set("success_url", order.ReturnURL)
	q.Set("cancel_url", order.ReturnURL)

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: checkoutURL + "?" + q.Encode(),
	}, nil
}

func (d *CoinPaymentsDriver) VerifyNotify(_ context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	merchantID := cfgString(cfg, "coinpayments_merchant_id")
	ipnSecret := cfgString(cfg, "coinpayments_ipn_secret")
	if merchantID == "" || ipnSecret == "" {
		return nil, fmt.Errorf("%w: coinpayments_merchant_id and coinpayments_ipn_secret are required", ErrInvalidConfig)
	}
	if req == nil {
		return nil, fmt.Errorf("%w: nil request", ErrInvalidNotify)
	}

	params := req.Params()
	if mode := strings.TrimSpace(params["ipn_mode"]); mode != "" && !strings.EqualFold(mode, "hmac") {
		return nil, fmt.Errorf("%w: unsupported ipn_mode %q", ErrVerifyFailed, mode)
	}
	if !crypto.ConstantTimeEqual(strings.TrimSpace(params["merchant"]), merchantID) {
		return nil, fmt.Errorf("%w: merchant mismatch", ErrVerifyFailed)
	}

	gotHmac := strings.ToLower(strings.TrimSpace(req.Headers.Get("Hmac")))
	if gotHmac == "" {
		return nil, fmt.Errorf("%w: missing Hmac header", ErrVerifyFailed)
	}

	// Verify HMAC-SHA512 over raw POST body first; fall back to sorted form encoding if raw body empty.
	payload := req.RawBody
	if len(payload) == 0 {
		payload = []byte(sortedQueryString(params, nil, true))
	}
	expected := SignHMACSHA512Hex(payload, ipnSecret)
	if !crypto.ConstantTimeEqual(gotHmac, expected) {
		// Also try canonical sorted params in case upstream caller sent query/form-sorted HMAC.
		altExpected := SignHMACSHA512Hex([]byte(sortedQueryString(params, nil, true)), ipnSecret)
		if !crypto.ConstantTimeEqual(gotHmac, altExpected) {
			return nil, fmt.Errorf("%w: coinpayments hmac mismatch", ErrVerifyFailed)
		}
	}

	statusStr := strings.TrimSpace(params["status"])
	statusVal, err := strconv.Atoi(statusStr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid status %q", ErrInvalidNotify, statusStr)
	}

	tradeNo := strings.TrimSpace(params["invoice"])
	txnID := strings.TrimSpace(params["txn_id"])

	// Settled conditions per CoinPayments IPN spec: status >= 100 OR status == 2 (queued for nightly payout).
	if statusVal >= 100 || statusVal == 2 {
		if tradeNo == "" {
			return nil, fmt.Errorf("%w: missing invoice", ErrInvalidNotify)
		}
		paidCents, ok := parseMajorAmountToCents(params["amount1"])
		if !ok {
			return nil, fmt.Errorf("%w: invalid amount1 %q", ErrInvalidNotify, params["amount1"])
		}
		return &NotifyResult{
			TradeNo:         tradeNo,
			CallbackNo:      txnID,
			PaidAmountCents: paidCents,
			Currency:        strings.ToUpper(strings.TrimSpace(params["currency1"])),
			Pending:         false,
			AckBody:         "IPN OK",
			AckContentType:  "text/plain",
		}, nil
	}

	// Pending (0 <= status < 100 && status != 2) or failed/cancelled (status < 0):
	// acknowledge cleanly with 200 "IPN OK" and Pending=true so the order is NOT marked paid.
	return &NotifyResult{
		TradeNo:        tradeNo,
		CallbackNo:     txnID,
		Pending:        true,
		AckBody:        "IPN OK",
		AckContentType: "text/plain",
	}, nil
}

// SignHMACSHA512Hex returns the lowercase hex HMAC-SHA512 digest of payload under secret.
func SignHMACSHA512Hex(payload []byte, secret string) string {
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}
