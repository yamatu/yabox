package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/internal/payment"
	"yabox/pkg/cache"
)

const (
	PluginTypeFeature = "feature"
	PluginTypePayment = "payment"

	cacheKeyPluginConfigPrefix = "plugin_config_"
	pluginConfigCacheTTL       = time.Hour
)

// PluginDescriptor describes a built-in native Go extension registered in Yabox.
type PluginDescriptor struct {
	Code         string                `json:"code"`
	Name         string                `json:"name"`
	Type         string                `json:"type"` // "feature" | "payment"
	Version      string                `json:"version"`
	Description  string                `json:"description"`
	Protected    bool                  `json:"protected"`
	ConfigSchema []payment.ConfigField `json:"config_schema"`
	Docs         string                `json:"docs"`
}

// PluginDTO combines DB state in v2_plugins with native Go descriptor metadata.
type PluginDTO struct {
	Code         string                `json:"code"`
	Name         string                `json:"name"`
	Type         string                `json:"type"`
	Version      string                `json:"version"`
	Description  string                `json:"description"`
	Protected    bool                  `json:"protected"`
	Installed    bool                  `json:"installed"`
	IsEnabled    bool                  `json:"is_enabled"`
	Config       map[string]any        `json:"config"`
	ConfigSchema []payment.ConfigField `json:"config_schema"`
	Docs         string                `json:"docs"`
	InstalledAt  int64                 `json:"installed_at"`
}

// PluginExtService manages native Go extensions and v2_plugins rows with proper cache invalidation.
type PluginExtService struct {
	db       *gorm.DB
	cache    cache.Store
	registry map[string]PluginDescriptor
	order    []string
}

// NewPluginExtService constructs a PluginExtService pre-populated with all 7 built-in extensions.
func NewPluginExtService(db *gorm.DB, cacheStore cache.Store, payReg *payment.Registry) *PluginExtService {
	if payReg == nil {
		payReg = payment.NewRegistry()
	}
	svc := &PluginExtService{
		db:       db,
		cache:    cacheStore,
		registry: make(map[string]PluginDescriptor),
	}

	// Register the 6 core payment drivers as protected payment extensions.
	paymentCodeMap := []struct {
		pluginCode string
		driverCode string
		desc       string
		docs       string
	}{
		{"alipay_f2f", "AlipayF2F", "Alipay Face-to-Face QR code checkout with RSA2 signatures.", "Configure App ID, RSA2 private key (PKCS#1/PKCS#8 PEM or raw base64), and Alipay public key."},
		{"epay", "EPay", "EPay V1 (MD5) & V2 (SHA256WithRSA) checkout gateway.", "Configure Gateway URL, Merchant PID, and either V1 MD5 Key or V2 RSA Merchant Private Key + Platform Public Key."},
		{"mgate", "MGate", "MGate MD5 checkout gateway.", "Configure MGate API URL, App ID, and App Secret."},
		{"btcpay", "BTCPay", "BTCPay Server Greenfield invoices with InvoiceSettled webhook verification.", "Configure Server URL, Store ID, API Key, and Webhook Secret."},
		{"coinbase", "Coinbase", "Coinbase Commerce charges with charge:confirmed webhook verification.", "Configure API Key and Webhook Shared Secret."},
		{"coin_payments", "CoinPayments", "CoinPayments crypto checkout with HMAC-SHA512 IPN verification.", "Configure Merchant ID, IPN Secret, and currency."},
	}
	for _, item := range paymentCodeMap {
		var schema []payment.ConfigField
		name := item.driverCode
		if drv, ok := payReg.Get(item.driverCode); ok {
			schema = drv.ConfigSchema()
			name = drv.Name()
		}
		svc.Register(PluginDescriptor{
			Code:         item.pluginCode,
			Name:         name,
			Type:         PluginTypePayment,
			Version:      "1.0.0",
			Description:  item.desc,
			Protected:    true,
			ConfigSchema: schema,
			Docs:         item.docs,
		})
	}

	// Register built-in Telegram feature extension.
	svc.Register(PluginDescriptor{
		Code:        "telegram",
		Name:        "Telegram Bot",
		Type:        PluginTypeFeature,
		Version:     "1.0.0",
		Description: "Bot notifications, account binding, subscription-gated group joins, and admin ticket replies.",
		Protected:   true,
		ConfigSchema: []payment.ConfigField{
			{Key: "notify_order_paid", Label: "Notify Paid Orders", Type: "input", Default: "true", Description: "Send Telegram alerts to admins when an order is paid"},
			{Key: "notify_ticket_new", Label: "Notify New Tickets", Type: "input", Default: "true", Description: "Send Telegram alerts to admins on new tickets & replies"},
		},
		Docs: "Configure bot token under System Settings -> Telegram, then register the webhook.",
	})

	return svc
}

// Register registers a native Go extension descriptor.
func (s *PluginExtService) Register(desc PluginDescriptor) {
	code := strings.ToLower(strings.TrimSpace(desc.Code))
	if code == "" {
		return
	}
	desc.Code = code
	if _, exists := s.registry[code]; !exists {
		s.order = append(s.order, code)
	}
	s.registry[code] = desc
}

// EnsureDefaults idempotently seeds missing built-in plugins into v2_plugins.
func (s *PluginExtService) EnsureDefaults(ctx context.Context) error {
	now := model.NowFlexibleTimePtr()
	for _, code := range s.order {
		desc := s.registry[code]
		var count int64
		if err := s.db.WithContext(ctx).Model(&model.Plugin{}).Where("code = ?", code).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		row := model.Plugin{
			Name:        desc.Name,
			Code:        desc.Code,
			Type:        desc.Type,
			Version:     desc.Version,
			IsEnabled:   true,
			Config:      model.JSONMap{},
			InstalledAt: now,
		}
		if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// ListTypes returns supported plugin categories.
func (s *PluginExtService) ListTypes() []map[string]string {
	return []map[string]string{
		{"value": PluginTypeFeature, "label": "Feature"},
		{"value": PluginTypePayment, "label": "Payment"},
	}
}

// List merges native descriptors with DB v2_plugins rows, optionally filtered by type.
func (s *PluginExtService) List(ctx context.Context, pluginType string) ([]PluginDTO, error) {
	var dbRows []model.Plugin
	if err := s.db.WithContext(ctx).Find(&dbRows).Error; err != nil {
		return nil, err
	}
	dbMap := make(map[string]model.Plugin, len(dbRows))
	for _, r := range dbRows {
		dbMap[strings.ToLower(r.Code)] = r
	}

	filterType := strings.ToLower(strings.TrimSpace(pluginType))
	seen := make(map[string]bool)
	out := make([]PluginDTO, 0, len(s.order)+len(dbRows))

	for _, code := range s.order {
		desc := s.registry[code]
		if filterType != "" && desc.Type != filterType {
			continue
		}
		seen[code] = true
		dto := PluginDTO{
			Code:         desc.Code,
			Name:         desc.Name,
			Type:         desc.Type,
			Version:      desc.Version,
			Description:  desc.Description,
			Protected:    desc.Protected,
			Config:       map[string]any{},
			ConfigSchema: desc.ConfigSchema,
			Docs:         desc.Docs,
		}
		if row, ok := dbMap[code]; ok {
			dto.Installed = true
			dto.IsEnabled = row.IsEnabled
			if row.Config != nil {
				dto.Config = map[string]any(row.Config)
			}
			if row.InstalledAt != nil && !row.InstalledAt.IsZero() {
				dto.InstalledAt = row.InstalledAt.Unix()
			}
		}
		out = append(out, dto)
	}

	// Include any extra rows existing in a migrated Xboard v2_plugins table.
	for _, row := range dbRows {
		code := strings.ToLower(row.Code)
		if seen[code] {
			continue
		}
		if filterType != "" && strings.ToLower(row.Type) != filterType {
			continue
		}
		cfgMap := map[string]any{}
		if row.Config != nil {
			cfgMap = map[string]any(row.Config)
		}
		var instAt int64
		if row.InstalledAt != nil && !row.InstalledAt.IsZero() {
			instAt = row.InstalledAt.Unix()
		}
		out = append(out, PluginDTO{
			Code:        row.Code,
			Name:        row.Name,
			Type:        row.Type,
			Version:     row.Version,
			Installed:   true,
			IsEnabled:   row.IsEnabled,
			Config:      cfgMap,
			InstalledAt: instAt,
		})
	}
	return out, nil
}

// GetConfig returns a plugin's config (using cache) along with its JSON schema and docs.
func (s *PluginExtService) GetConfig(ctx context.Context, code string) (*PluginDTO, error) {
	norm := strings.ToLower(strings.TrimSpace(code))
	desc, hasDesc := s.registry[norm]

	var row model.Plugin
	err := s.db.WithContext(ctx).Where("LOWER(code) = ?", norm).First(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) && !hasDesc {
		return nil, ErrNotFound("Plugin not found")
	}

	cfgMap := map[string]any{}
	cacheKey := cacheKeyPluginConfigPrefix + norm
	cachedHit := false
	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, cacheKey); err == nil && ok && raw != "" {
			if json.Unmarshal([]byte(raw), &cfgMap) == nil {
				cachedHit = true
			}
		}
	}
	if !cachedHit && row.Config != nil {
		cfgMap = map[string]any(row.Config)
		if s.cache != nil {
			if b, err := json.Marshal(cfgMap); err == nil {
				_ = s.cache.Set(ctx, cacheKey, string(b), pluginConfigCacheTTL)
			}
		}
	}

	dto := &PluginDTO{
		Code:   norm,
		Config: cfgMap,
	}
	if hasDesc {
		dto.Name = desc.Name
		dto.Type = desc.Type
		dto.Version = desc.Version
		dto.Description = desc.Description
		dto.Protected = desc.Protected
		dto.ConfigSchema = desc.ConfigSchema
		dto.Docs = desc.Docs
	}
	if row.ID > 0 {
		dto.Installed = true
		dto.IsEnabled = row.IsEnabled
		if dto.Name == "" {
			dto.Name = row.Name
			dto.Type = row.Type
			dto.Version = row.Version
		}
		if row.InstalledAt != nil && !row.InstalledAt.IsZero() {
			dto.InstalledAt = row.InstalledAt.Unix()
		}
	}
	return dto, nil
}

// SaveConfig saves a plugin's config JSON into v2_plugins AND immediately invalidates plugin_config_{code} cache
// (fixing upstream PluginConfigService cache staleness bug!).
func (s *PluginExtService) SaveConfig(ctx context.Context, code string, cfg map[string]any) error {
	norm := strings.ToLower(strings.TrimSpace(code))
	if cfg == nil {
		cfg = map[string]any{}
	}
	var row model.Plugin
	err := s.db.WithContext(ctx).Where("LOWER(code) = ?", norm).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			desc, ok := s.registry[norm]
			if !ok {
				return ErrNotFound("Plugin not found")
			}
			row = model.Plugin{
				Name:        desc.Name,
				Code:        desc.Code,
				Type:        desc.Type,
				Version:     desc.Version,
				IsEnabled:   true,
				Config:      model.JSONMap(cfg),
				InstalledAt: model.NowFlexibleTimePtr(),
			}
			if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
				return err
			}
		} else {
			return err
		}
	} else {
		row.Config = model.JSONMap(cfg)
		if err := s.db.WithContext(ctx).Save(&row).Error; err != nil {
			return err
		}
	}

	// BUG FIX: Immediately invalidate cached plugin config!
	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeyPluginConfigPrefix+norm)
	}
	return nil
}

// Install installs a registered extension into v2_plugins.
func (s *PluginExtService) Install(ctx context.Context, code string) error {
	norm := strings.ToLower(strings.TrimSpace(code))
	desc, ok := s.registry[norm]
	if !ok {
		return ErrNotFound("Plugin not found in registry")
	}
	var existing model.Plugin
	if err := s.db.WithContext(ctx).Where("LOWER(code) = ?", norm).First(&existing).Error; err == nil {
		return nil // already installed
	}
	row := model.Plugin{
		Name:        desc.Name,
		Code:        desc.Code,
		Type:        desc.Type,
		Version:     desc.Version,
		IsEnabled:   true,
		Config:      model.JSONMap{},
		InstalledAt: model.NowFlexibleTimePtr(),
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

// Uninstall removes a non-protected extension from v2_plugins.
func (s *PluginExtService) Uninstall(ctx context.Context, code string) error {
	norm := strings.ToLower(strings.TrimSpace(code))
	if desc, ok := s.registry[norm]; ok && desc.Protected {
		return ErrForbidden("Protected core extensions cannot be uninstalled")
	}
	res := s.db.WithContext(ctx).Where("LOWER(code) = ?", norm).Delete(&model.Plugin{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Plugin not found")
	}
	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeyPluginConfigPrefix+norm)
	}
	return nil
}

// SetEnabled enables or disables an installed extension.
func (s *PluginExtService) SetEnabled(ctx context.Context, code string, enabled bool) error {
	norm := strings.ToLower(strings.TrimSpace(code))
	res := s.db.WithContext(ctx).Model(&model.Plugin{}).Where("LOWER(code) = ?", norm).Update("is_enabled", enabled)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if _, ok := s.registry[norm]; ok {
			if err := s.Install(ctx, norm); err != nil {
				return err
			}
			return s.db.WithContext(ctx).Model(&model.Plugin{}).Where("LOWER(code) = ?", norm).Update("is_enabled", enabled).Error
		}
		return ErrNotFound("Plugin not found")
	}
	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeyPluginConfigPrefix+norm)
	}
	return nil
}
