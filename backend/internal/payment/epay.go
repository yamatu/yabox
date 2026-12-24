package payment

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"yabox/pkg/crypto"
)

// EPayDriver implements the EPay MD5 redirect payment gateway.
type EPayDriver struct{}

func NewEPayDriver() *EPayDriver { return &EPayDriver{} }

func (d *EPayDriver) Code() string { return "EPay" }
func (d *EPayDriver) Name() string { return "EPay" }

func (d *EPayDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{Key: "url", Label: "Gateway URL", Type: "input", Required: true, Description: "Base EPay gateway URL (e.g. https://pay.example.com)"},
		{Key: "pid", Label: "Merchant PID", Type: "input", Required: true, Description: "Merchant ID"},
		{Key: "key", Label: "Merchant Key", Type: "secret", Required: true, Description: "MD5 signing key"},
		{Key: "type", Label: "Payment Channel", Type: "input", Required: false, Description: "Optional channel (e.g. alipay, wxpay, qqpay)"},
	}
}

func (d *EPayDriver) Pay(_ context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	baseURL := strings.TrimRight(cfgString(cfg, "url"), "/")
	pid := cfgString(cfg, "pid")
	key := cfgString(cfg, "key")
	if baseURL == "" || pid == "" || key == "" {
		return nil, fmt.Errorf("%w: url, pid, and key are required", ErrInvalidConfig)
	}

	name := order.Subject
	if name == "" {
		name = order.TradeNo
	}

	params := map[string]string{
		"money":        formatCentsYuan(order.TotalAmount),
		"name":         name,
		"notify_url":   order.NotifyURL,
		"out_trade_no": order.TradeNo,
		"pid":          pid,
		"return_url":   order.ReturnURL,
	}
	if payType := cfgString(cfg, "type"); payType != "" {
		params["type"] = payType
	}

	sign := SignEPayMD5(params, key)

	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	q.Set("sign", sign)
	q.Set("sign_type", "MD5")

	return &PayResult{
		Type: PayTypeRedirect,
		Mode: PayModeRedirect,
		Data: baseURL + "/submit.php?" + q.Encode(),
	}, nil
}

func (d *EPayDriver) VerifyNotify(_ context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	pid := cfgString(cfg, "pid")
	key := cfgString(cfg, "key")
	if pid == "" || key == "" {
		return nil, fmt.Errorf("%w: pid and key are required", ErrInvalidConfig)
	}

	params := req.Params()
	if strings.TrimSpace(params["pid"]) != pid {
		return nil, fmt.Errorf("%w: pid mismatch", ErrVerifyFailed)
	}
	if signType := strings.ToUpper(strings.TrimSpace(params["sign_type"])); signType != "MD5" {
		return nil, fmt.Errorf("%w: unsupported sign_type %q", ErrVerifyFailed, signType)
	}

	gotSign := strings.ToLower(strings.TrimSpace(params["sign"]))
	if gotSign == "" {
		return nil, fmt.Errorf("%w: missing sign", ErrVerifyFailed)
	}

	expected := SignEPayMD5(params, key)
	if !crypto.ConstantTimeEqual(gotSign, expected) {
		return nil, fmt.Errorf("%w: epay signature mismatch", ErrVerifyFailed)
	}

	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	tradeNo := strings.TrimSpace(params["trade_no"])
	if strings.TrimSpace(params["trade_status"]) != "TRADE_SUCCESS" {
		return &NotifyResult{
			TradeNo:        outTradeNo,
			CallbackNo:     tradeNo,
			Pending:        true,
			AckBody:        "success",
			AckContentType: "text/plain",
		}, nil
	}
	if outTradeNo == "" {
		return nil, fmt.Errorf("%w: missing out_trade_no", ErrInvalidNotify)
	}
	paidCents, ok := parseMajorAmountToCents(params["money"])
	if !ok {
		return nil, fmt.Errorf("%w: invalid money %q", ErrInvalidNotify, params["money"])
	}

	return &NotifyResult{
		TradeNo:         outTradeNo,
		CallbackNo:      tradeNo,
		PaidAmountCents: paidCents,
		Pending:         false,
		AckBody:         "success",
		AckContentType:  "text/plain",
	}, nil
}

// SignEPayMD5 computes lowercase MD5(sorted_raw_params + key) excluding sign and sign_type.
func SignEPayMD5(params map[string]string, key string) string {
	unsigned := sortedQueryString(params, map[string]bool{"sign": true, "sign_type": true}, false)
	sum := md5.Sum([]byte(unsigned + key))
	return hex.EncodeToString(sum[:])
}
