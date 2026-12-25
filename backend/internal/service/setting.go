package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
)

const (
	cacheKeyAdminSettings       = "admin_settings"
	cacheKeySubTemplatePrefix   = "subscribe_template:"
	adminSettingsCacheTTL       = 10 * time.Minute
	subscribeTemplateCacheTTL   = time.Hour
	redactedSecretSentinel      = "********"
)

// Compile-time interface assertions ensuring SettingService satisfies both B2/B3 and B1 contracts.
var (
	_ SettingReader            = (*SettingService)(nil)
	_ middleware.SettingLookup = (*SettingService)(nil)
)

// secretSettingKeys lists setting keys that must be redacted on admin read and preserved if blank/sentinel on write.
var secretSettingKeys = map[string]bool{
	"email_password":          true,
	"telegram_bot_token":      true,
	"recaptcha_key":           true,
	"recaptcha_v3_secret_key": true,
	"turnstile_secret_key":    true,
	"server_token":            true,
}

// settingGroupKeys defines all supported Operator Console setting groups matching audit-schema.md §6.
var settingGroupKeys = map[string][]string{
	"site": {
		"app_name", "app_description", "app_url", "subscribe_url", "logo", "tos_url",
		"force_https", "stop_register", "try_out_enable", "try_out_plan_id", "try_out_hour",
		"currency", "currency_symbol", "ticket_must_wait_reply",
	},
	"subscribe": {
		"plan_change_enable", "reset_traffic_method", "surplus_enable",
		"new_order_event_id", "renew_order_event_id", "change_order_event_id",
		"show_info_to_server_enable", "show_protocol_to_server_enable",
		"default_remind_expire", "default_remind_traffic", "subscribe_path",
	},
	"invite": {
		"invite_force", "invite_commission", "invite_gen_limit", "invite_never_expire",
		"commission_first_time_enable", "commission_auto_check_enable",
		"commission_withdraw_limit", "commission_withdraw_method", "withdraw_close_enable",
		"commission_distribution_enable", "commission_distribution_l1",
		"commission_distribution_l2", "commission_distribution_l3",
	},
	"server": {
		"server_token", "server_pull_interval", "server_push_interval",
		"device_limit_mode", "server_ws_enable", "server_ws_url",
	},
	"safe": {
		"email_verify", "safe_mode_enable", "secure_path",
		"email_whitelist_enable", "email_whitelist_suffix", "email_gmail_limit_enable",
		"captcha_enable", "recaptcha_enable", "captcha_type",
		"recaptcha_key", "recaptcha_site_key",
		"recaptcha_v3_secret_key", "recaptcha_v3_site_key", "recaptcha_v3_score_threshold",
		"turnstile_secret_key", "turnstile_site_key",
		"register_limit_by_ip_enable", "register_limit_count", "register_limit_expire",
		"password_limit_enable", "password_limit_count", "password_limit_expire",
		"login_with_mail_link_enable",
	},
	"email": {
		"email_host", "email_port", "email_username", "email_password",
		"email_encryption", "email_from_address", "remind_mail_enable",
	},
	"telegram": {
		"telegram_bot_enable", "telegram_bot_token", "telegram_webhook_url",
		"telegram_discuss_link", "telegram_discuss_id", "telegram_channel_id",
	},
	"frontend": {
		"frontend_theme", "frontend_theme_sidebar", "frontend_theme_header",
		"frontend_theme_color", "frontend_background_url", "frontend_primary_color",
		"frontend_custom_css", "current_theme",
	},
	"app": {
		"windows_version", "windows_download_url",
		"macos_version", "macos_download_url",
		"android_version", "android_download_url",
	},
	"stealth": {
		"stealth_brand_title", "stealth_decoy_mode", "stealth_favicon_mode",
	},
}

// defaultSettings holds neutral fallback values (zero Xboard/V2Board brand leaks!).
var defaultSettings = map[string]any{
	"app_name":                       "Portal",
	"app_description":                "",
	"app_url":                        "",
	"subscribe_url":                  "",
	"logo":                           "",
	"tos_url":                        "",
	"force_https":                    false,
	"stop_register":                  false,
	"try_out_enable":                 false,
	"try_out_plan_id":                0,
	"try_out_hour":                   1,
	"currency":                       "CNY",
	"currency_symbol":                "¥",
	"ticket_must_wait_reply":         false,
	"plan_change_enable":             true,
	"reset_traffic_method":           0,
	"surplus_enable":                 true,
	"new_order_event_id":             0,
	"renew_order_event_id":           0,
	"change_order_event_id":          0,
	"show_info_to_server_enable":     false,
	"show_protocol_to_server_enable": false,
	"default_remind_expire":          true,
	"default_remind_traffic":         true,
	"subscribe_path":                 "feed",
	"invite_force":                   false,
	"invite_commission":              10,
	"invite_gen_limit":               5,
	"invite_never_expire":            false,
	"commission_first_time_enable":   true,
	"commission_auto_check_enable":   true,
	"commission_withdraw_limit":      100,
	"commission_withdraw_method":     []string{"Alipay", "USDT", "PayPal"},
	"withdraw_close_enable":          false,
	"commission_distribution_enable": false,
	"commission_distribution_l1":     nil,
	"commission_distribution_l2":     nil,
	"commission_distribution_l3":     nil,
	"server_token":                   "",
	"server_pull_interval":           60,
	"server_push_interval":           60,
	"device_limit_mode":              0,
	"server_ws_enable":               true,
	"server_ws_url":                  "",
	"email_verify":                   false,
	"safe_mode_enable":               false,
	"secure_path":                    "",
	"email_whitelist_enable":         false,
	"email_whitelist_suffix":         crypto.DefaultEmailWhitelist,
	"email_gmail_limit_enable":       false,
	"captcha_enable":                 false,
	"recaptcha_enable":               false,
	"captcha_type":                   "turnstile",
	"recaptcha_key":                  "",
	"recaptcha_site_key":             "",
	"recaptcha_v3_secret_key":        "",
	"recaptcha_v3_site_key":          "",
	"recaptcha_v3_score_threshold":   0.5,
	"turnstile_secret_key":           "",
	"turnstile_site_key":             "",
	"register_limit_by_ip_enable":    false,
	"register_limit_count":           3,
	"register_limit_expire":          60,
	"password_limit_enable":          true,
	"password_limit_count":           5,
	"password_limit_expire":          60,
	"login_with_mail_link_enable":    false,
	"email_host":                     "",
	"email_port":                     587,
	"email_username":                 "",
	"email_password":                 "",
	"email_encryption":               "tls",
	"email_from_address":             "",
	"remind_mail_enable":             false,
	"telegram_bot_enable":            false,
	"telegram_bot_token":             "",
	"telegram_webhook_url":           "",
	"telegram_discuss_link":          "",
	"telegram_discuss_id":            "",
	"telegram_channel_id":            "",
	"frontend_theme":                 "default",
	"frontend_theme_sidebar":         "light",
	"frontend_theme_header":          "dark",
	"frontend_theme_color":           "default",
	"frontend_background_url":        "",
	"frontend_primary_color":         "#2563eb",
	"frontend_custom_css":            "",
	"current_theme":                  "default",
	"windows_version":                "",
	"windows_download_url":           "",
	"macos_version":                  "",
	"macos_download_url":             "",
	"android_version":                "",
	"android_download_url":           "",
	"stealth_brand_title":            "Portal",
	"stealth_decoy_mode":             "nginx404",
	"stealth_favicon_mode":           "seeded",
}

var validSubscribeTemplateClients = []string{
	"singbox", "clash", "clashmeta", "stash", "surge", "surfboard",
}

var numericOnlyRegex = regexp.MustCompile(`^\d+(\.\d+)?$`)
var subRangeRegex = regexp.MustCompile(`\[(\d+)-(\d+)\]`)

// SettingService provides cached, typed, grouped access to v2_settings and v2_subscribe_templates
// with guaranteed cache invalidation on write and secret redaction on read.
type SettingService struct {
	db    *gorm.DB
	cache cache.Store
	cfg   *config.Config

	mu       sync.RWMutex
	snapshot map[string]any
	loadedAt time.Time
}

// NewSettingService constructs a SettingService.
func NewSettingService(db *gorm.DB, cacheStore cache.Store, cfg *config.Config) *SettingService {
	if cfg == nil {
		cfg = config.Default()
	}
	return &SettingService{
		db:    db,
		cache: cacheStore,
		cfg:   cfg,
	}
}

// All returns the full lowercased key->decoded value map from cache/DB.
func (s *SettingService) All(ctx context.Context) (map[string]any, error) {
	s.mu.RLock()
	if s.snapshot != nil && time.Since(s.loadedAt) < 15*time.Second {
		copied := cloneAnyMap(s.snapshot)
		s.mu.RUnlock()
		return copied, nil
	}
	s.mu.RUnlock()

	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, cacheKeyAdminSettings); err == nil && ok && raw != "" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(raw), &decoded); err == nil && decoded != nil {
				s.mu.Lock()
				s.snapshot = decoded
				s.loadedAt = time.Now()
				s.mu.Unlock()
				return cloneAnyMap(decoded), nil
			}
		}
	}

	var rows []model.Setting
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}

	result := make(map[string]any, len(rows))
	for _, row := range rows {
		key := strings.ToLower(strings.TrimSpace(row.Name))
		if key == "" {
			continue
		}
		if row.Value == nil {
			result[key] = nil
			continue
		}
		result[key] = decodeSettingValue(*row.Value)
	}

	s.mu.Lock()
	s.snapshot = result
	s.loadedAt = time.Now()
	s.mu.Unlock()

	if s.cache != nil {
		if encoded, err := json.Marshal(result); err == nil {
			_ = s.cache.Set(ctx, cacheKeyAdminSettings, string(encoded), adminSettingsCacheTTL)
		}
	}

	return cloneAnyMap(result), nil
}

// GetRaw returns the raw decoded value for key, or (nil, false) if unset.
func (s *SettingService) GetRaw(ctx context.Context, key string) (any, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return nil, false
	}
	all, err := s.All(ctx)
	if err != nil {
		return nil, false
	}
	v, ok := all[k]
	return v, ok
}

func (s *SettingService) GetString(ctx context.Context, key, def string) string {
	v, ok := s.GetRaw(ctx, key)
	if !ok || v == nil {
		return def
	}
	switch typed := v.(type) {
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(typed, 10)
	case int:
		return strconv.Itoa(typed)
	case bool:
		if typed {
			return "1"
		}
		return "0"
	default:
		b, err := json.Marshal(typed)
		if err != nil {
			return def
		}
		return string(b)
	}
}

func (s *SettingService) GetInt(ctx context.Context, key string, def int) int {
	return int(s.GetInt64(ctx, key, int64(def)))
}

func (s *SettingService) GetInt64(ctx context.Context, key string, def int64) int64 {
	v, ok := s.GetRaw(ctx, key)
	if !ok || v == nil {
		return def
	}
	switch typed := v.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case bool:
		if typed {
			return 1
		}
		return 0
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return def
		}
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return int64(f)
		}
	}
	return def
}

func (s *SettingService) GetFloat64(ctx context.Context, key string, def float64) float64 {
	v, ok := s.GetRaw(ctx, key)
	if !ok || v == nil {
		return def
	}
	switch typed := v.(type) {
	case float64:
		return typed
	case int64:
		return float64(typed)
	case int:
		return float64(typed)
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return def
		}
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return f
		}
	}
	return def
}

func (s *SettingService) GetBool(ctx context.Context, key string, def bool) bool {
	v, ok := s.GetRaw(ctx, key)
	if !ok || v == nil {
		return def
	}
	switch typed := v.(type) {
	case bool:
		return typed
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off", "":
			return false
		}
	}
	return def
}

func (s *SettingService) GetJSON(ctx context.Context, key string, dst any) bool {
	v, ok := s.GetRaw(ctx, key)
	if !ok || v == nil {
		return false
	}
	if str, isStr := v.(string); isStr {
		if err := json.Unmarshal([]byte(str), dst); err == nil {
			return true
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}

// Set writes a single v2_settings entry and invalidates caches immediately.
func (s *SettingService) Set(ctx context.Context, key string, value any) error {
	return s.SaveBatch(ctx, map[string]any{key: value})
}

// SaveBatch atomically persists multiple settings (including virtual subscribe_template_* keys)
// and invalidates both local and shared caches.
func (s *SettingService) SaveBatch(ctx context.Context, values map[string]any) error {
	if len(values) == 0 {
		return nil
	}
	var updatedSubTemplates []string

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		disableLegacyRecaptcha := false
		for rawKey, val := range values {
			key := strings.ToLower(strings.TrimSpace(rawKey))
			if key == "" {
				continue
			}

			// Virtual subscribe_template_{client} keys route to v2_subscribe_templates.
			if strings.HasPrefix(key, "subscribe_template_") {
				client := strings.TrimPrefix(key, "subscribe_template_")
				content := ""
				if val != nil {
					content = fmt.Sprint(val)
				}
				tpl := model.SubscribeTemplate{
					Name:    client,
					Content: strPtr(content),
				}
				if err := database.Upsert(tx, []string{"name"}, []string{"content", "updated_at"}, &tpl); err != nil {
					return err
				}
				updatedSubTemplates = append(updatedSubTemplates, client)
				continue
			}

			// Preserve existing secret when caller sends blank or redacted sentinel.
			if secretSettingKeys[key] {
				if val == nil {
					continue
				}
				if strVal, ok := val.(string); ok {
					trimmed := strings.TrimSpace(strVal)
					if trimmed == "" || trimmed == redactedSecretSentinel {
						continue
					}
				}
			}

			// Keep frontend_theme and current_theme synchronized (fixing upstream ThemeService inconsistency).
			if key == "frontend_theme" || key == "current_theme" {
				encoded := encodeSettingValue(val)
				for _, syncKey := range []string{"frontend_theme", "current_theme"} {
					row := model.Setting{Name: syncKey, Value: encoded}
					if err := database.Upsert(tx, []string{"name"}, []string{"value", "updated_at"}, &row); err != nil {
						return err
					}
				}
				continue
			}

			// When captcha_enable is explicitly turned off, defer clearing legacy recaptcha_enable
			// until after the loop so Go map iteration order cannot re-enable it in the same batch.
			if key == "captcha_enable" {
				if b, ok := parseSettingBool(val); ok && !b {
					disableLegacyRecaptcha = true
				}
			}

			row := model.Setting{
				Name:  key,
				Value: encodeSettingValue(val),
			}
			if err := database.Upsert(tx, []string{"name"}, []string{"value", "updated_at"}, &row); err != nil {
				return err
			}
		}
		if disableLegacyRecaptcha {
			offRow := model.Setting{Name: "recaptcha_enable", Value: encodeSettingValue(false)}
			if err := database.Upsert(tx, []string{"name"}, []string{"value", "updated_at"}, &offRow); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	// Always invalidate caches immediately after DB commit (fixes upstream cache staleness bugs),
	// then warm the local snapshot outside any caller transaction so downstream tx callbacks never
	// hit the outer DB pool while holding a single-connection SQLite transaction.
	s.Invalidate(ctx)
	_, _ = s.All(ctx)
	if s.cache != nil {
		for _, client := range updatedSubTemplates {
			_ = s.cache.Del(ctx, cacheKeySubTemplatePrefix+client)
		}
	}
	return nil
}

// Invalidate drops both local memory and shared cache entries for admin_settings.
func (s *SettingService) Invalidate(ctx context.Context) {
	s.mu.Lock()
	s.snapshot = nil
	s.loadedAt = time.Time{}
	s.mu.Unlock()

	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeyAdminSettings)
	}
}

// GetGroup returns a single settings group map, redacting secret keys when redactSecrets is true.
func (s *SettingService) GetGroup(ctx context.Context, group string, redactSecrets bool) (map[string]any, error) {
	g := strings.ToLower(strings.TrimSpace(group))
	if g == "subscribe_template" {
		tpls, err := s.GetSubscribeTemplates(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(tpls))
		for k, v := range tpls {
			out["subscribe_template_"+k] = v
		}
		return out, nil
	}

	keys, ok := settingGroupKeys[g]
	if !ok {
		return nil, ErrInvalidInput("unknown settings group: " + group)
	}

	all, err := s.All(ctx)
	if err != nil {
		return nil, err
	}

	out := make(map[string]any, len(keys))
	for _, k := range keys {
		val, exists := all[k]
		if !exists {
			val = defaultSettings[k]
		}
		if redactSecrets && secretSettingKeys[k] {
			hasVal := val != nil && strings.TrimSpace(fmt.Sprint(val)) != ""
			out["has_"+k] = hasVal
			out[k] = ""
			continue
		}
		out[k] = val
	}
	return out, nil
}

// GetAllGrouped returns all admin settings groups organized by group name.
func (s *SettingService) GetAllGrouped(ctx context.Context, redactSecrets bool) (map[string]map[string]any, error) {
	all, err := s.All(ctx)
	if err != nil {
		return nil, err
	}
	grouped := make(map[string]map[string]any, len(settingGroupKeys)+1)
	for g, keys := range settingGroupKeys {
		section := make(map[string]any, len(keys))
		for _, k := range keys {
			val, exists := all[k]
			if !exists {
				val = defaultSettings[k]
			}
			if redactSecrets && secretSettingKeys[k] {
				hasVal := val != nil && strings.TrimSpace(fmt.Sprint(val)) != ""
				section["has_"+k] = hasVal
				section[k] = ""
				continue
			}
			section[k] = val
		}
		grouped[g] = section
	}

	if tpls, err := s.GetSubscribeTemplates(ctx); err == nil {
		subMap := make(map[string]any, len(tpls))
		for k, v := range tpls {
			subMap["subscribe_template_"+k] = v
		}
		grouped["subscribe_template"] = subMap
	}
	return grouped, nil
}

// GetSubscribeTemplates loads all rows from v2_subscribe_templates.
func (s *SettingService) GetSubscribeTemplates(ctx context.Context) (map[string]string, error) {
	var rows []model.SubscribeTemplate
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]string, len(validSubscribeTemplateClients))
	for _, c := range validSubscribeTemplateClients {
		out[c] = ""
	}
	for _, r := range rows {
		if r.Content != nil {
			out[strings.ToLower(r.Name)] = *r.Content
		}
	}
	return out, nil
}

// SaveSubscribeTemplate upserts a single client subscription template and clears its cache.
func (s *SettingService) SaveSubscribeTemplate(ctx context.Context, client, content string) error {
	name := strings.ToLower(strings.TrimSpace(client))
	if name == "" {
		return ErrInvalidInput("template client name is required")
	}
	tpl := model.SubscribeTemplate{
		Name:    name,
		Content: strPtr(content),
	}
	if err := database.Upsert(s.db.WithContext(ctx), []string{"name"}, []string{"content", "updated_at"}, &tpl); err != nil {
		return err
	}
	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeySubTemplatePrefix+name)
	}
	return nil
}

// EffectiveBrandName returns the operator's brand name, sanitizing upstream default strings
// so zero Xboard/V2Board/Yabox brand strings leak in HTML, emails, or subscription headers.
func (s *SettingService) EffectiveBrandName(ctx context.Context) string {
	name := strings.TrimSpace(s.GetString(ctx, "app_name", ""))
	lower := strings.ToLower(name)
	if name == "" || lower == "xboard" || lower == "v2board" || lower == "yabox" {
		if s.cfg != nil && strings.TrimSpace(s.cfg.Stealth.BrandTitle) != "" {
			return strings.TrimSpace(s.cfg.Stealth.BrandTitle)
		}
		return "Portal"
	}
	return name
}

func parseSettingBool(v any) (bool, bool) {
	switch typed := v.(type) {
	case bool:
		return typed, true
	case int:
		return typed != 0, true
	case int64:
		return typed != 0, true
	case float64:
		return typed != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "yes", "on":
			return true, true
		case "0", "false", "no", "off", "":
			return false, true
		}
	}
	return false, false
}

// CaptchaConfig holds the resolved effective CAPTCHA provider and keys.
type CaptchaConfig struct {
	Enabled     bool
	Provider    string // "turnstile" | "recaptcha" | "recaptcha-v3"
	SiteKey     string
	SecretKey   string
	V3Threshold float64
}

// ResolveCaptchaConfig returns the effective CAPTCHA configuration, cleanly handling
// migrated Xboard DBs and fresh settings where Turnstile keys are saved without manually
// re-selecting captcha_type.
func (s *SettingService) ResolveCaptchaConfig(ctx context.Context) CaptchaConfig {
	enabled := s.GetBool(ctx, "captcha_enable", false) || s.GetBool(ctx, "recaptcha_enable", false)
	threshold := s.GetFloat64(ctx, "recaptcha_v3_score_threshold", 0.5)
	if !enabled {
		return CaptchaConfig{Enabled: false, V3Threshold: threshold}
	}

	turnstileSite := strings.TrimSpace(s.GetString(ctx, "turnstile_site_key", ""))
	turnstileSecret := strings.TrimSpace(s.GetString(ctx, "turnstile_secret_key", ""))
	v3Site := strings.TrimSpace(s.GetString(ctx, "recaptcha_v3_site_key", ""))
	v3Secret := strings.TrimSpace(s.GetString(ctx, "recaptcha_v3_secret_key", ""))
	v2Site := strings.TrimSpace(s.GetString(ctx, "recaptcha_site_key", ""))
	v2Secret := strings.TrimSpace(s.GetString(ctx, "recaptcha_key", ""))

	provider := strings.ToLower(strings.TrimSpace(s.GetString(ctx, "captcha_type", "turnstile")))
	switch provider {
	case "turnstile", "recaptcha", "recaptcha-v3":
	default:
		provider = "turnstile"
	}

	hasKeys := func(p string) bool {
		switch p {
		case "turnstile":
			return turnstileSite != "" || turnstileSecret != ""
		case "recaptcha-v3":
			return v3Site != "" || v3Secret != ""
		default:
			return v2Site != "" || v2Secret != ""
		}
	}

	// Smart fallback: if selected provider has neither site nor secret key configured,
	// auto-select a provider that actually has keys configured.
	if !hasKeys(provider) {
		switch {
		case turnstileSite != "" || turnstileSecret != "":
			provider = "turnstile"
		case v3Site != "" || v3Secret != "":
			provider = "recaptcha-v3"
		case v2Site != "" || v2Secret != "":
			provider = "recaptcha"
		}
	}

	out := CaptchaConfig{
		Enabled:     true,
		Provider:    provider,
		V3Threshold: threshold,
	}
	switch provider {
	case "turnstile":
		out.SiteKey = turnstileSite
		out.SecretKey = turnstileSecret
	case "recaptcha-v3":
		out.SiteKey = v3Site
		out.SecretKey = v3Secret
	default:
		out.Provider = "recaptcha"
		out.SiteKey = v2Site
		out.SecretKey = v2Secret
	}
	return out
}

// PortalPrefix returns the normalized routes.portal_prefix (empty when mounted at root).
func (s *SettingService) PortalPrefix() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	p := strings.TrimSpace(s.cfg.Routes.PortalPrefix)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

// UpgradeURLToHTTPS upgrades an http:// URL/origin to https:// while preserving custom ports
// (e.g. :7001) and stripping default HTTP/HTTPS ports (:80, :443).
func UpgradeURLToHTTPS(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "http") || u.Host == "" {
		return s
	}
	u.Scheme = "https"
	if host, port, err := net.SplitHostPort(u.Host); err == nil && (port == "80" || port == "443") {
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			u.Host = "[" + host + "]"
		} else {
			u.Host = host
		}
	}
	return u.String()
}

// SubscribeURL builds the user's subscription URL using configured subscribe_url / app_url
// and Yabox's dynamic routes.sub_prefix, expanding [min-max] and [uuid] patterns.
func (s *SettingService) SubscribeURL(ctx context.Context, token string) string {
	rawBase := strings.TrimSpace(s.GetString(ctx, "subscribe_url", ""))
	if rawBase == "" {
		rawBase = strings.TrimSpace(s.GetString(ctx, "app_url", ""))
	}
	base := pickRandomCSVItem(rawBase)
	base = expandSubPattern(base)
	base = strings.TrimRight(base, "/")
	if s.GetBool(ctx, "force_https", false) {
		base = strings.TrimRight(UpgradeURLToHTTPS(base), "/")
	}

	subPrefix := "/feed"
	if s.cfg != nil && strings.TrimSpace(s.cfg.Routes.SubPrefix) != "" {
		subPrefix = strings.TrimRight(s.cfg.Routes.SubPrefix, "/")
	}
	return base + subPrefix + "/" + token
}

func decodeSettingValue(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Preserve purely numeric strings as numbers when appropriate or decode JSON objects/arrays/bools.
	if numericOnlyRegex.MatchString(trimmed) {
		if strings.Contains(trimmed, ".") {
			if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
				return f
			}
		} else if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return n
		}
		return trimmed
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err == nil {
		return decoded
	}
	return raw
}

func encodeSettingValue(val any) *string {
	if val == nil {
		return nil
	}
	switch typed := val.(type) {
	case string:
		return &typed
	case bool:
		if typed {
			return strPtr("1")
		}
		return strPtr("0")
	case int:
		return strPtr(strconv.Itoa(typed))
	case int64:
		return strPtr(strconv.FormatInt(typed, 10))
	case float64:
		if typed == float64(int64(typed)) {
			return strPtr(strconv.FormatInt(int64(typed), 10))
		}
		return strPtr(strconv.FormatFloat(typed, 'f', -1, 64))
	default:
		b, err := json.Marshal(typed)
		if err != nil {
			s := fmt.Sprint(typed)
			return &s
		}
		s := string(b)
		return &s
	}
}

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func pickRandomCSVItem(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, ",")
	candidates := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			candidates = append(candidates, t)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(candidates))))
	if err != nil {
		return candidates[0]
	}
	return candidates[n.Int64()]
}

func expandSubPattern(s string) string {
	if s == "" {
		return ""
	}
	if strings.Contains(s, "[uuid]") {
		s = strings.ReplaceAll(s, "[uuid]", crypto.GenerateUUID())
	}
	return subRangeRegex.ReplaceAllStringFunc(s, func(match string) string {
		groups := subRangeRegex.FindStringSubmatch(match)
		if len(groups) != 3 {
			return match
		}
		lo, err1 := strconv.ParseInt(groups[1], 10, 64)
		hi, err2 := strconv.ParseInt(groups[2], 10, 64)
		if err1 != nil || err2 != nil || hi < lo {
			return match
		}
		span := hi - lo + 1
		if span <= 1 {
			return strconv.FormatInt(lo, 10)
		}
		n, err := rand.Int(rand.Reader, big.NewInt(span))
		if err != nil {
			return strconv.FormatInt(lo, 10)
		}
		return strconv.FormatInt(lo+n.Int64(), 10)
	})
}
