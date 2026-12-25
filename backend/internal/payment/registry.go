package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/pkg/crypto"
)

const (
	PayTypeFree     = -1
	PayTypeQR       = 0
	PayTypeRedirect = 1

	PayModeSettled  = "settled"
	PayModeQR       = "qr"
	PayModeRedirect = "redirect"
)

var (
	ErrDriverNotFound  = errors.New("payment driver not found")
	ErrGatewayNotFound = errors.New("payment gateway not found")
	ErrGatewayDisabled = errors.New("payment gateway is disabled")
	ErrInvalidConfig   = errors.New("invalid payment gateway configuration")
	ErrInvalidNotify   = errors.New("invalid payment notification")
	ErrVerifyFailed    = errors.New("payment signature verification failed")
)

// FieldOption represents an option for a select field in a driver configuration schema.
type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ConfigField describes a dynamic form field for a payment driver in the Operator Console.
type ConfigField struct {
	Key         string        `json:"key"`
	Label       string        `json:"label"`
	Type        string        `json:"type"` // "text", "input", "textarea", "secret", "select", "number", "switch"
	Placeholder string        `json:"placeholder,omitempty"`
	Description string        `json:"description,omitempty"`
	Required    bool          `json:"required"`
	Options     []FieldOption `json:"options,omitempty"`
	Default     string        `json:"default,omitempty"`
}

// FieldSpec is an alias for ConfigField.
type FieldSpec = ConfigField

// DriverInfo summarizes a registered payment driver.
type DriverInfo struct {
	Code   string        `json:"code"`
	Name   string        `json:"name"`
	Schema []ConfigField `json:"schema"`
}

// PayOrder carries normalized order data into a payment driver.
// TotalAmount is always in integer minor units (cents).
type PayOrder struct {
	TradeNo     string
	TotalAmount int64
	UserID      int64
	Subject     string
	ReturnURL   string
	NotifyURL   string
	ClientIP    string
	Currency    string
}

// PayResult is returned by Driver.Pay.
type PayResult struct {
	Type int    `json:"type"` // 0 = QR, 1 = Redirect
	Mode string `json:"mode"` // "qr" | "redirect"
	Data string `json:"data"`
}

// NotifyRequest holds the parsed HTTP callback payload from an external payment gateway.
type NotifyRequest struct {
	Method  string
	Headers http.Header
	Query   url.Values
	Form    url.Values
	RawBody []byte
}

// NewNotifyRequest parses an incoming *http.Request into a NotifyRequest, preserving raw body
// bytes for HMAC verification while decoding query, x-www-form-urlencoded, multipart/form-data,
// and flat JSON payload parameters.
func NewNotifyRequest(r *http.Request) (*NotifyRequest, error) {
	if r == nil {
		return nil, ErrInvalidNotify
	}
	var raw []byte
	if r.Body != nil {
		limited := io.LimitReader(r.Body, 2<<20) // 2 MiB max webhook body
		b, err := io.ReadAll(limited)
		if err != nil {
			return nil, fmt.Errorf("read notify body: %w", err)
		}
		raw = b
	}

	query := r.URL.Query()
	bodyForm := url.Values{}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	trimmedBody := strings.TrimSpace(string(raw))

	switch {
	case strings.Contains(ct, "multipart/form-data"):
		if len(raw) > 0 {
			cloneReq := &http.Request{
				Method: r.Method,
				Header: r.Header,
				Body:   io.NopCloser(bytes.NewReader(raw)),
			}
			if err := cloneReq.ParseMultipartForm(2 << 20); err == nil && cloneReq.MultipartForm != nil {
				for k, vals := range cloneReq.MultipartForm.Value {
					for _, v := range vals {
						bodyForm.Add(k, v)
					}
				}
				_ = cloneReq.MultipartForm.RemoveAll()
			}
		}
	case strings.Contains(ct, "application/json") || (ct == "" && strings.HasPrefix(trimmedBody, "{")):
		if len(raw) > 0 {
			parseFlatJSONToValues(raw, bodyForm)
		}
	case strings.Contains(ct, "application/x-www-form-urlencoded"):
		if len(raw) > 0 {
			if parsed, err := url.ParseQuery(string(raw)); err == nil {
				bodyForm = parsed
			}
		}
	default:
		if len(raw) > 0 {
			if strings.HasPrefix(trimmedBody, "{") {
				parseFlatJSONToValues(raw, bodyForm)
			} else if parsed, err := url.ParseQuery(string(raw)); err == nil {
				bodyForm = parsed
			}
		}
	}

	// Merge query and body fields into Form (body parameters take precedence when non-empty).
	merged := url.Values{}
	for k, vals := range query {
		if len(vals) > 0 {
			merged[k] = append([]string(nil), vals...)
		}
	}
	for k, vals := range bodyForm {
		if len(vals) == 0 {
			continue
		}
		if vals[0] != "" || merged.Get(k) == "" {
			merged[k] = append([]string(nil), vals...)
		}
	}

	return &NotifyRequest{
		Method:  r.Method,
		Headers: r.Header.Clone(),
		Query:   query,
		Form:    merged,
		RawBody: raw,
	}, nil
}

func parseFlatJSONToValues(raw []byte, dst url.Values) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return
	}
	for k, v := range obj {
		if s, ok := scalarJSONToString(v); ok {
			dst.Set(k, s)
		}
	}
}

func scalarJSONToString(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	switch typed := v.(type) {
	case string:
		return typed, true
	case json.Number:
		return typed.String(), true
	case bool:
		if typed {
			return "true", true
		}
		return "false", true
	case int:
		return strconv.Itoa(typed), true
	case int64:
		return strconv.FormatInt(typed, 10), true
	case uint64:
		return strconv.FormatUint(typed, 10), true
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true
	default:
		return "", false
	}
}

// Params merges Query and Form parameters (non-empty Form values take precedence on collision).
func (n *NotifyRequest) Params() map[string]string {
	out := make(map[string]string)
	if n == nil {
		return out
	}
	for k, vals := range n.Query {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	for k, vals := range n.Form {
		if len(vals) > 0 {
			if vals[0] != "" || out[k] == "" {
				out[k] = vals[0]
			}
		}
	}
	return out
}

// NotifyResult describes the outcome of verifying a payment gateway callback.
// When Pending is true, the webhook MUST respond with AckBody (HTTP 200) WITHOUT marking the order paid.
type NotifyResult struct {
	TradeNo         string
	CallbackNo      string
	PaidAmountCents *int64 // optional verified callback amount in integer cents
	Currency        string // optional verified callback currency code (e.g. "CNY", "USD")
	Pending         bool
	AckBody         string
	AckContentType  string
}

// Driver defines the pluggable payment gateway contract.
type Driver interface {
	Code() string
	Name() string
	ConfigSchema() []ConfigField
	Pay(ctx context.Context, cfg map[string]any, order PayOrder) (*PayResult, error)
	VerifyNotify(ctx context.Context, cfg map[string]any, req *NotifyRequest) (*NotifyResult, error)
}

// Registry holds all registered payment gateway drivers with case-insensitive / alias lookup.
type Registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
	aliases map[string]string
	order   []string
}

// NewRegistry returns a Registry preloaded with all 6 built-in payment drivers.
func NewRegistry() *Registry {
	r := &Registry{
		drivers: make(map[string]Driver),
		aliases: make(map[string]string),
	}
	r.Register(NewAlipayF2FDriver(nil))
	r.Register(NewEPayDriver())
	r.Register(NewMGateDriver(nil))
	r.Register(NewBTCPayDriver(nil))
	r.Register(NewCoinbaseDriver(nil))
	r.Register(NewCoinPaymentsDriver())

	// Register legacy Xboard plugin codes & lowercase aliases for drop-in DB compatibility.
	r.RegisterAlias("alipay_f2f", "AlipayF2F")
	r.RegisterAlias("alipayf2f", "AlipayF2F")
	r.RegisterAlias("epay", "EPay")
	r.RegisterAlias("mgate", "MGate")
	r.RegisterAlias("btcpay", "BTCPay")
	r.RegisterAlias("coinbase", "Coinbase")
	r.RegisterAlias("coin_payments", "CoinPayments")
	r.RegisterAlias("coinpayments", "CoinPayments")
	return r
}

// Register adds or replaces a driver in the registry.
func (r *Registry) Register(d Driver) {
	if d == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	code := d.Code()
	norm := normalizeDriverKey(code)
	if _, exists := r.drivers[norm]; !exists {
		r.order = append(r.order, norm)
	}
	r.drivers[norm] = d
	r.aliases[norm] = norm
}

// RegisterAlias maps an alternative code (such as Xboard's snake_case code) to a canonical driver code.
func (r *Registry) RegisterAlias(alias, canonicalCode string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.aliases[normalizeDriverKey(alias)] = normalizeDriverKey(canonicalCode)
}

// Get retrieves a driver by canonical code or alias (case-insensitive).
func (r *Registry) Get(code string) (Driver, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	norm := normalizeDriverKey(code)
	if target, ok := r.aliases[norm]; ok {
		d, exists := r.drivers[target]
		return d, exists
	}
	d, exists := r.drivers[norm]
	return d, exists
}

// List returns metadata for all registered drivers in deterministic order.
func (r *Registry) List() []DriverInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]DriverInfo, 0, len(r.order))
	for _, k := range r.order {
		d := r.drivers[k]
		out = append(out, DriverInfo{
			Code:   d.Code(),
			Name:   d.Name(),
			Schema: d.ConfigSchema(),
		})
	}
	return out
}

func normalizeDriverKey(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// GatewayPublicDTO is returned to unauthenticated/portal users (never exposes Config secrets).
type GatewayPublicDTO struct {
	ID                 int64    `json:"id"`
	Name               string   `json:"name"`
	Driver             string   `json:"driver"`
	Icon               *string  `json:"icon"`
	HandlingFeeFixed   *int64   `json:"handling_fee_fixed"`
	HandlingFeePercent *float64 `json:"handling_fee_percent"`
}

// GatewayAdminDTO is returned to Operator Console admins.
type GatewayAdminDTO struct {
	ID                 int64          `json:"id"`
	UUID               string         `json:"uuid"`
	Name               string         `json:"name"`
	Driver             string         `json:"driver"`
	Icon               *string        `json:"icon"`
	Config             map[string]any `json:"config"`
	NotifyDomain       *string        `json:"notify_domain"`
	NotifyURL          string         `json:"notify_url"`
	HandlingFeeFixed   *int64         `json:"handling_fee_fixed"`
	HandlingFeePercent *float64       `json:"handling_fee_percent"`
	Enable             bool           `json:"enable"`
	Sort               *int           `json:"sort"`
	CreatedAt          int64          `json:"created_at"`
	UpdatedAt          int64          `json:"updated_at"`
}

// SaveGatewayInput carries admin create/update payload for v2_payment.
type SaveGatewayInput struct {
	ID                 *int64         `json:"id,omitempty"`
	Name               string         `json:"name"`
	Driver             string         `json:"driver"`
	Icon               *string        `json:"icon,omitempty"`
	Config             map[string]any `json:"config"`
	NotifyDomain       *string        `json:"notify_domain,omitempty"`
	HandlingFeeFixed   *int64         `json:"handling_fee_fixed,omitempty"`
	HandlingFeePercent *float64       `json:"handling_fee_percent,omitempty"`
	Enable             *bool          `json:"enable,omitempty"`
}

// GatewayService provides CRUD and fee helpers over v2_payment backed by Registry.
type GatewayService struct {
	db       *gorm.DB
	registry *Registry
}

// NewGatewayService constructs a GatewayService.
func NewGatewayService(db *gorm.DB, registry *Registry) *GatewayService {
	if registry == nil {
		registry = NewRegistry()
	}
	return &GatewayService{db: db, registry: registry}
}

// Registry returns the underlying driver registry.
func (s *GatewayService) Registry() *Registry {
	return s.registry
}

// CalcHandlingFee calculates the gateway handling fee in cents for totalAmount (cents).
func CalcHandlingFee(p *model.Payment, totalAmount int64) int64 {
	if p == nil || totalAmount <= 0 {
		return 0
	}
	var fee int64
	if p.HandlingFeePercent != nil && *p.HandlingFeePercent > 0 {
		fee += int64(math.Round(float64(totalAmount) * (*p.HandlingFeePercent / 100.0)))
	}
	if p.HandlingFeeFixed != nil && *p.HandlingFeeFixed > 0 {
		fee += *p.HandlingFeeFixed
	}
	return fee
}

// BuildNotifyURL constructs the webhook callback URL for a gateway.
// It normalizes bare notify_domain values (prepending https:// or the scheme from defaultBaseURL),
// strips accidental paths/queries on notify_domain, and preserves custom ports (e.g. :7001).
func BuildNotifyURL(p *model.Payment, defaultBaseURL, hookPrefix string) string {
	fallbackBase := strings.TrimRight(strings.TrimSpace(defaultBaseURL), "/")
	fallbackScheme := "https"
	if u, err := url.Parse(fallbackBase); err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
		fallbackScheme = strings.ToLower(u.Scheme)
	}

	base := fallbackBase
	if p != nil && p.NotifyDomain != nil && strings.TrimSpace(*p.NotifyDomain) != "" {
		base = normalizeNotifyOrigin(*p.NotifyDomain, fallbackScheme)
	}
	hp := strings.TrimSpace(hookPrefix)
	if hp == "" {
		hp = "/cb"
	}
	if !strings.HasPrefix(hp, "/") {
		hp = "/" + hp
	}
	hp = strings.TrimRight(hp, "/")
	if p == nil {
		return base + hp + "/pay"
	}
	return fmt.Sprintf("%s%s/pay/%s/%s", base, hp, p.Payment, p.UUID)
}

func normalizeNotifyOrigin(raw, fallbackScheme string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if fallbackScheme != "http" && fallbackScheme != "https" {
		fallbackScheme = "https"
	}
	if !strings.Contains(s, "://") {
		s = strings.TrimLeft(s, "/")
		s = fallbackScheme + "://" + s
	}
	u, err := url.Parse(s)
	if err == nil && u.Scheme != "" && u.Host != "" {
		return strings.ToLower(u.Scheme) + "://" + u.Host
	}
	return strings.TrimRight(s, "/")
}

// ListPublic returns enabled gateways safe for User Portal checkout.
func (s *GatewayService) ListPublic(ctx context.Context) ([]GatewayPublicDTO, error) {
	var rows []model.Payment
	if err := s.db.WithContext(ctx).
		Where("enable = ?", true).
		Order("COALESCE(sort, 0) ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]GatewayPublicDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, GatewayPublicDTO{
			ID:                 r.ID,
			Name:               r.Name,
			Driver:             r.Payment,
			Icon:               r.Icon,
			HandlingFeeFixed:   r.HandlingFeeFixed,
			HandlingFeePercent: r.HandlingFeePercent,
		})
	}
	return out, nil
}

// ListAdmin returns all configured gateways with computed notify URLs.
func (s *GatewayService) ListAdmin(ctx context.Context, baseURL, hookPrefix string) ([]GatewayAdminDTO, error) {
	var rows []model.Payment
	if err := s.db.WithContext(ctx).
		Order("COALESCE(sort, 0) ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]GatewayAdminDTO, 0, len(rows))
	for i := range rows {
		r := rows[i]
		cfgMap := map[string]any{}
		if r.Config != nil {
			cfgMap = map[string]any(r.Config)
		}
		out = append(out, GatewayAdminDTO{
			ID:                 r.ID,
			UUID:               r.UUID,
			Name:               r.Name,
			Driver:             r.Payment,
			Icon:               r.Icon,
			Config:             cfgMap,
			NotifyDomain:       r.NotifyDomain,
			NotifyURL:          BuildNotifyURL(&r, baseURL, hookPrefix),
			HandlingFeeFixed:   r.HandlingFeeFixed,
			HandlingFeePercent: r.HandlingFeePercent,
			Enable:             r.Enable,
			Sort:               r.Sort,
			CreatedAt:          r.CreatedAt,
			UpdatedAt:          r.UpdatedAt,
		})
	}
	return out, nil
}

// GetByID fetches a payment gateway by primary key.
func (s *GatewayService) GetByID(ctx context.Context, id int64) (*model.Payment, error) {
	var p model.Payment
	if err := s.db.WithContext(ctx).First(&p, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGatewayNotFound
		}
		return nil, err
	}
	return &p, nil
}

// GetByUUIDAndDriver looks up an enabled payment gateway matching uuid and driver code/alias.
func (s *GatewayService) GetByUUIDAndDriver(ctx context.Context, uuid, driverCode string) (*model.Payment, Driver, error) {
	driver, ok := s.registry.Get(driverCode)
	if !ok {
		return nil, nil, ErrDriverNotFound
	}
	var p model.Payment
	if err := s.db.WithContext(ctx).Where("uuid = ?", strings.TrimSpace(uuid)).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrGatewayNotFound
		}
		return nil, nil, err
	}
	if !p.Enable {
		return nil, nil, ErrGatewayDisabled
	}
	configuredDriver, ok := s.registry.Get(p.Payment)
	if !ok || configuredDriver.Code() != driver.Code() {
		return nil, nil, ErrGatewayNotFound
	}
	return &p, driver, nil
}

// Save creates or updates a payment gateway configuration in v2_payment.
func (s *GatewayService) Save(ctx context.Context, input SaveGatewayInput) (*model.Payment, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidConfig)
	}
	driver, ok := s.registry.Get(input.Driver)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrDriverNotFound, input.Driver)
	}
	cfg := input.Config
	if cfg == nil {
		cfg = map[string]any{}
	}

	if input.ID != nil && *input.ID > 0 {
		var existing model.Payment
		if err := s.db.WithContext(ctx).First(&existing, *input.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrGatewayNotFound
			}
			return nil, err
		}
		existing.Name = name
		existing.Payment = driver.Code()
		existing.Icon = input.Icon
		existing.Config = model.JSONMap(cfg)
		existing.NotifyDomain = input.NotifyDomain
		existing.HandlingFeeFixed = input.HandlingFeeFixed
		existing.HandlingFeePercent = input.HandlingFeePercent
		if input.Enable != nil {
			existing.Enable = *input.Enable
		}
		if err := s.db.WithContext(ctx).Save(&existing).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	}

	// Generate unique 8-character lowercase alphanumeric UUID (matching Xboard).
	gwUUID, err := s.generateUniqueUUID(ctx)
	if err != nil {
		return nil, err
	}
	enable := false
	if input.Enable != nil {
		enable = *input.Enable
	}
	p := model.Payment{
		UUID:               gwUUID,
		Payment:            driver.Code(),
		Name:               name,
		Icon:               input.Icon,
		Config:             model.JSONMap(cfg),
		NotifyDomain:       input.NotifyDomain,
		HandlingFeeFixed:   input.HandlingFeeFixed,
		HandlingFeePercent: input.HandlingFeePercent,
		Enable:             enable,
	}
	if err := s.db.WithContext(ctx).Create(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// Toggle flips the enable flag of a payment gateway.
func (s *GatewayService) Toggle(ctx context.Context, id int64) (bool, error) {
	p, err := s.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	next := !p.Enable
	if err := s.db.WithContext(ctx).Model(&model.Payment{}).Where("id = ?", id).Update("enable", next).Error; err != nil {
		return false, err
	}
	return next, nil
}

// Delete removes a payment gateway by ID.
func (s *GatewayService) Delete(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&model.Payment{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrGatewayNotFound
	}
	return nil
}

// Reorder updates sort order for the given gateway IDs.
func (s *GatewayService) Reorder(ctx context.Context, ids []int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			if err := tx.Model(&model.Payment{}).Where("id = ?", id).Update("sort", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *GatewayService) generateUniqueUUID(ctx context.Context) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	for i := 0; i < 10; i++ {
		code, err := crypto.GenerateRandomCode(8, alphabet)
		if err != nil {
			return "", err
		}
		var count int64
		if err := s.db.WithContext(ctx).Model(&model.Payment{}).Where("uuid = ?", code).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return code, nil
		}
	}
	return crypto.RandomHex(4)
}

// cfgString reads a trimmed string from a config map, trying fallback keys in order.
// Numeric values (including JSON-unmarshaled float64 >= 1,000,000) are formatted cleanly
// without scientific notation.
func cfgString(cfg map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := cfg[k]; ok && v != nil {
			switch typed := v.(type) {
			case string:
				if s := strings.TrimSpace(typed); s != "" {
					return s
				}
			case json.Number:
				if s := strings.TrimSpace(typed.String()); s != "" {
					return s
				}
			case int:
				return strconv.Itoa(typed)
			case int8:
				return strconv.FormatInt(int64(typed), 10)
			case int16:
				return strconv.FormatInt(int64(typed), 10)
			case int32:
				return strconv.FormatInt(int64(typed), 10)
			case int64:
				return strconv.FormatInt(typed, 10)
			case uint:
				return strconv.FormatUint(uint64(typed), 10)
			case uint8:
				return strconv.FormatUint(uint64(typed), 10)
			case uint16:
				return strconv.FormatUint(uint64(typed), 10)
			case uint32:
				return strconv.FormatUint(uint64(typed), 10)
			case uint64:
				return strconv.FormatUint(typed, 10)
			case float32:
				return strconv.FormatFloat(float64(typed), 'f', -1, 32)
			case float64:
				return strconv.FormatFloat(typed, 'f', -1, 64)
			default:
				if s := strings.TrimSpace(fmt.Sprint(typed)); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

// formatCentsYuan converts integer minor units (cents) into a 2-decimal major string (e.g. 1999 -> "19.99")
// using exact integer arithmetic without float64 rounding errors.
func formatCentsYuan(cents int64) string {
	if cents < 0 {
		neg := -cents
		return fmt.Sprintf("-%d.%02d", neg/100, neg%100)
	}
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// parseMajorAmountToCents parses a decimal major-unit amount string (e.g. "19.99") into exact integer cents
// without float64 rounding errors.
// Returns (nil, true) when raw is empty; (nil, false) when non-empty and invalid or negative.
func parseMajorAmountToCents(raw string) (*int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, true
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return nil, false
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return nil, false
	}
	wholeStr := parts[0]
	fracStr := ""
	if len(parts) == 2 {
		fracStr = parts[1]
	}
	if wholeStr == "" && fracStr == "" {
		return nil, false
	}

	var whole int64
	for i := 0; i < len(wholeStr); i++ {
		ch := wholeStr[i]
		if ch < '0' || ch > '9' {
			return nil, false
		}
		digit := int64(ch - '0')
		if whole > (math.MaxInt64-digit)/10 {
			return nil, false
		}
		whole = whole*10 + digit
	}
	if whole > math.MaxInt64/100 {
		return nil, false
	}

	var fracCents int64
	for i := 0; i < len(fracStr); i++ {
		ch := fracStr[i]
		if ch < '0' || ch > '9' {
			return nil, false
		}
		switch i {
		case 0:
			fracCents += int64(ch-'0') * 10
		case 1:
			fracCents += int64(ch - '0')
		case 2:
			if ch >= '5' {
				fracCents++
			}
		}
	}

	total := whole*100 + fracCents
	if total < 0 {
		return nil, false
	}
	return &total, true
}

// parseMinorCents parses an integer minor-unit amount string (e.g. "1999") into integer cents.
// Returns (nil, true) when raw is empty; (nil, false) when non-empty and invalid or negative.
func parseMinorCents(raw string) (*int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, true
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return nil, false
	}
	return &v, true
}

// sortedQueryString joins non-empty key=value pairs in ASCII key order, optionally excluding keys.
func sortedQueryString(params map[string]string, exclude map[string]bool, escape bool) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if exclude != nil && exclude[k] {
			continue
		}
		if v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		val := params[k]
		if escape {
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(val))
		} else {
			parts = append(parts, k+"="+val)
		}
	}
	return strings.Join(parts, "&")
}
