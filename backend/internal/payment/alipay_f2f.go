package payment

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const defaultAlipayGateway = "https://openapi.alipay.com/gateway.do"

var pemArmorMarkerRE = regexp.MustCompile(`-----+(?:BEGIN|END)[^-\r\n]+-----+`)

// AlipayF2FDriver implements Alipay Face-to-Face (alipay.trade.precreate) with RSA2 signing
// and hardened PEM/raw-base64 PKCS#1/PKCS#8 key parsing (fixing upstream multi-line PEM bug).
type AlipayF2FDriver struct {
	client *http.Client
}

// NewAlipayF2FDriver constructs an AlipayF2FDriver.
func NewAlipayF2FDriver(client *http.Client) *AlipayF2FDriver {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &AlipayF2FDriver{client: client}
}

func (d *AlipayF2FDriver) Code() string { return "AlipayF2F" }
func (d *AlipayF2FDriver) Name() string { return "Alipay Face-to-Face" }

func (d *AlipayF2FDriver) ConfigSchema() []ConfigField {
	return []ConfigField{
		{Key: "app_id", Label: "App ID", Type: "input", Required: true, Description: "Alipay application ID"},
		{Key: "private_key", Label: "App Private Key", Type: "textarea", Required: true, Description: "RSA2 private key (PEM PKCS#1/PKCS#8 or raw base64)"},
		{Key: "alipay_public_key", Label: "Alipay Public Key", Type: "textarea", Required: true, Description: "Alipay RSA2 public key (PEM or raw base64)"},
		{Key: "product_name", Label: "Order Subject Prefix", Type: "input", Required: false, Description: "Optional custom order subject"},
	}
}

func (d *AlipayF2FDriver) Pay(ctx context.Context, cfg map[string]any, order PayOrder) (*PayResult, error) {
	appID := cfgString(cfg, "app_id")
	privRaw := cfgString(cfg, "private_key")
	if appID == "" || privRaw == "" {
		return nil, fmt.Errorf("%w: app_id and private_key are required", ErrInvalidConfig)
	}

	privKey, err := ParseRSAPrivateKey(privRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: parse private_key: %v", ErrInvalidConfig, err)
	}

	subject := cfgString(cfg, "product_name")
	if subject == "" {
		subject = order.Subject
	}
	if subject == "" {
		subject = "Order " + order.TradeNo
	}

	bizContentBytes, err := json.Marshal(map[string]string{
		"out_trade_no": order.TradeNo,
		"total_amount": formatCentsYuan(order.TotalAmount),
		"subject":      subject,
	})
	if err != nil {
		return nil, err
	}

	params := map[string]string{
		"app_id":      appID,
		"method":      "alipay.trade.precreate",
		"format":      "JSON",
		"charset":     "utf-8",
		"sign_type":   "RSA2",
		"timestamp":   time.Now().UTC().Add(8 * time.Hour).Format("2006-01-02 15:04:05"),
		"version":     "1.0",
		"notify_url":  order.NotifyURL,
		"biz_content": string(bizContentBytes),
	}

	sign, err := SignAlipayRSA2(privKey, params)
	if err != nil {
		return nil, fmt.Errorf("sign alipay request: %w", err)
	}
	params["sign"] = sign

	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}

	gateway := cfgString(cfg, "gateway_url")
	if gateway == "" {
		gateway = defaultAlipayGateway
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gateway, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("alipay precreate request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read alipay response: %w", err)
	}

	var parsed struct {
		Response struct {
			Code    string `json:"code"`
			Msg     string `json:"msg"`
			SubCode string `json:"sub_code"`
			SubMsg  string `json:"sub_msg"`
			QRCode  string `json:"qr_code"`
		} `json:"alipay_trade_precreate_response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode alipay response: %w", err)
	}
	if parsed.Response.Code != "10000" || parsed.Response.QRCode == "" {
		return nil, fmt.Errorf("alipay precreate failed: %s %s (%s)", parsed.Response.Code, parsed.Response.Msg, parsed.Response.SubMsg)
	}

	return &PayResult{
		Type: PayTypeQR,
		Mode: PayModeQR,
		Data: parsed.Response.QRCode,
	}, nil
}

func (d *AlipayF2FDriver) VerifyNotify(_ context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error) {
	pubRaw := cfgString(cfg, "alipay_public_key", "public_key")
	if pubRaw == "" {
		return nil, fmt.Errorf("%w: alipay_public_key is required", ErrInvalidConfig)
	}
	pubKey, err := ParseRSAPublicKey(pubRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: parse alipay_public_key: %v", ErrInvalidConfig, err)
	}

	params := req.Params()
	sign := strings.TrimSpace(params["sign"])
	if sign == "" {
		return nil, fmt.Errorf("%w: missing sign", ErrVerifyFailed)
	}
	signType := strings.ToUpper(strings.TrimSpace(params["sign_type"]))
	if signType != "" && signType != "RSA2" {
		return nil, fmt.Errorf("%w: unsupported sign_type %q", ErrVerifyFailed, signType)
	}

	if err := VerifyAlipayRSA2(pubKey, params, sign); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrVerifyFailed, err)
	}

	if expectedAppID := cfgString(cfg, "app_id"); expectedAppID != "" {
		if gotAppID := strings.TrimSpace(params["app_id"]); gotAppID != "" && gotAppID != expectedAppID {
			return nil, fmt.Errorf("%w: app_id mismatch", ErrVerifyFailed)
		}
	}

	tradeStatus := strings.TrimSpace(params["trade_status"])
	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	tradeNo := strings.TrimSpace(params["trade_no"])

	if tradeStatus != "TRADE_SUCCESS" && tradeStatus != "TRADE_FINISHED" {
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
	amtRaw := strings.TrimSpace(params["total_amount"])
	if amtRaw == "" {
		amtRaw = strings.TrimSpace(params["receipt_amount"])
	}
	paidCents, ok := parseMajorAmountToCents(amtRaw)
	if !ok {
		return nil, fmt.Errorf("%w: invalid total_amount %q", ErrInvalidNotify, amtRaw)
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

// SignAlipayRSA2 computes the Base64 RSA-SHA256 signature for Alipay OpenAPI parameters.
func SignAlipayRSA2(priv *rsa.PrivateKey, params map[string]string) (string, error) {
	if priv == nil {
		return "", errors.New("nil rsa private key")
	}
	unsigned := sortedQueryString(params, map[string]bool{"sign": true}, false)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyAlipayRSA2 verifies an Alipay RSA2 webhook signature.
func VerifyAlipayRSA2(pub *rsa.PublicKey, params map[string]string, signB64 string) error {
	if pub == nil {
		return errors.New("nil rsa public key")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(signB64, " ", "+"))
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	unsigned := sortedQueryString(params, map[string]bool{"sign": true, "sign_type": true}, false)
	digest := sha256.Sum256([]byte(unsigned))
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig)
}

// ParseRSAPrivateKey parses multi-line PEM (PKCS#1 or PKCS#8), single-line PEM,
// or raw unwrapped base64 RSA private keys cleanly.
func ParseRSAPrivateKey(raw string) (*rsa.PrivateKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty private key")
	}

	// 1. Try standard PEM decoding directly.
	if block, _ := pem.Decode([]byte(s)); block != nil {
		return parseRSAPrivateKeyDER(block.Bytes)
	}

	// 2. Strip any malformed PEM headers/footers and whitespace, then decode raw base64 DER.
	cleaned := stripPEMArmor(s)
	der, err := decodeBase64Flexible(cleaned)
	if err != nil {
		return nil, fmt.Errorf("base64 decode private key: %w", err)
	}
	return parseRSAPrivateKeyDER(der)
}

func parseRSAPrivateKeyDER(der []byte) (*rsa.PrivateKey, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if rsaKey, ok := k.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errors.New("pkcs8 key is not RSA")
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	return nil, errors.New("failed to parse RSA private key as PKCS#8 or PKCS#1")
}

// ParseRSAPublicKey parses multi-line PEM (PKIX, PKCS#1, or X.509 certificate)
// or raw unwrapped base64 RSA public keys cleanly.
func ParseRSAPublicKey(raw string) (*rsa.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty public key")
	}

	if block, _ := pem.Decode([]byte(s)); block != nil {
		return parseRSAPublicKeyDER(block.Bytes)
	}

	cleaned := stripPEMArmor(s)
	der, err := decodeBase64Flexible(cleaned)
	if err != nil {
		return nil, fmt.Errorf("base64 decode public key: %w", err)
	}
	return parseRSAPublicKeyDER(der)
}

func parseRSAPublicKeyDER(der []byte) (*rsa.PublicKey, error) {
	if pub, err := x509.ParsePKIXPublicKey(der); err == nil {
		if rsaPub, ok := pub.(*rsa.PublicKey); ok {
			return rsaPub, nil
		}
		return nil, errors.New("pkix public key is not RSA")
	}
	if rsaPub, err := x509.ParsePKCS1PublicKey(der); err == nil {
		return rsaPub, nil
	}
	if cert, err := x509.ParseCertificate(der); err == nil {
		if rsaPub, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			return rsaPub, nil
		}
		return nil, errors.New("certificate public key is not RSA")
	}
	return nil, errors.New("failed to parse RSA public key")
}

func decodeBase64Flexible(cleaned string) ([]byte, error) {
	if der, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return der, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "="))
}

func stripPEMArmor(raw string) string {
	stripped := pemArmorMarkerRE.ReplaceAllString(raw, "")
	return strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(stripped)
}
