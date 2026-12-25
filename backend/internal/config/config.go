package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"gopkg.in/yaml.v3"

	"yabox/pkg/crypto"
)

const (
	defaultJWTSecretPlaceholder   = "CHANGE_ME_TO_64_CHAR_RANDOM_HEX"
	defaultFaviconSeedPlaceholder = "CHANGE_ME_PER_DEPLOYMENT"
)

// Config holds the complete runtime configuration for Yabox.
type Config struct {
	Server       ServerConfig       `yaml:"server"`
	Database     DatabaseConfig     `yaml:"database"`
	Storage      StorageConfig      `yaml:"storage"`
	Redis        RedisConfig        `yaml:"redis"`
	Cache        CacheConfig        `yaml:"cache"`
	Auth         AuthConfig         `yaml:"auth"`
	Routes       RoutesConfig       `yaml:"routes"`
	Stealth      StealthConfig      `yaml:"stealth"`
	LegacyBridge LegacyBridgeConfig `yaml:"legacy_bridge"`
}

// StorageConfig configures persistent local file storage directories.
type StorageConfig struct {
	ReleasesDir string `yaml:"releases_dir"`
}

type ServerConfig struct {
	Listen         string   `yaml:"listen"`
	TrustedProxies []string `yaml:"trusted_proxies"`
	FrontendDist   string   `yaml:"frontend_dist"`
	LogLevel       string   `yaml:"log_level"`
	ReadTimeoutSec int      `yaml:"read_timeout_sec"`
	WriteTimeoutSec int     `yaml:"write_timeout_sec"`
}

type DatabaseConfig struct {
	Driver      string `yaml:"driver"`       // mysql, postgres, sqlite
	DSN         string `yaml:"dsn"`          // driver-specific DSN or sqlite path
	TablePrefix string `yaml:"table_prefix"` // defaults to "v2_" for drop-in Xboard compatibility
	Timezone    string `yaml:"timezone"`     // IANA timezone for naive DATETIME/TIMESTAMP columns (defaults to "Asia/Shanghai" matching Xboard)
	MaxOpen     int    `yaml:"max_open"`
	MaxIdle     int    `yaml:"max_idle"`
	LogLevel    string `yaml:"log_level"`    // silent, error, warn, info
}

type RedisConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	Prefix   string `yaml:"prefix"`
}

// CacheConfig provides an optional unified cache configuration block synchronized with RedisConfig.
type CacheConfig struct {
	Driver   string `yaml:"driver"`   // "memory" | "redis"
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	Prefix   string `yaml:"prefix"`
}

type AuthConfig struct {
	JWTSecret           string `yaml:"jwt_secret"`
	CookieName          string `yaml:"cookie_name"`           // neutral cookie name, e.g. "sid"
	HeaderName          string `yaml:"header_name"`           // neutral auth header, e.g. "X-Session-Token"
	AccessTTLSec        int    `yaml:"access_ttl_sec"`
	RefreshTTLSec       int    `yaml:"refresh_ttl_sec"`
	AcceptLegacySanctum bool   `yaml:"accept_legacy_sanctum"` // optional read-compat for existing Xboard Sanctum sessions
}

type RoutesConfig struct {
	APIPrefix     string `yaml:"api_prefix"`     // e.g. "/gw" (configurable / randomizable)
	ConsolePrefix string `yaml:"console_prefix"` // operator console URL & API slug, e.g. "/ops"
	PortalPrefix  string `yaml:"portal_prefix"`  // optional separate portal prefix when decoy_mode == "static"
	SubPrefix     string `yaml:"sub_prefix"`     // subscription fetch prefix, e.g. "/feed"
	NodePrefix    string `yaml:"node_prefix"`    // node sync prefix, e.g. "/edge"
	ClientPrefix  string `yaml:"client_prefix"`  // optional stealth Xboard V1 client compatibility prefix (default "" disabled; e.g. "/c8x2")
	HookPrefix    string `yaml:"hook_prefix"`    // payment & bot webhook prefix, e.g. "/cb"
	AssetPrefix   string `yaml:"asset_prefix"`   // hashed static bundle prefix, e.g. "/static"
}

type StealthConfig struct {
	ServerHeader       string            `yaml:"server_header"`        // empty to suppress or "nginx"
	CustomHeaders      map[string]string `yaml:"custom_headers"`       // optional extra response headers
	CORSAllowedOrigins []string          `yaml:"cors_allowed_origins"` // strict same-origin when empty
	HideConsoleAs404   bool              `yaml:"hide_console_as_404"`  // return neutral 404 for unauth console probes
	ConsoleIPAllowlist []string          `yaml:"console_ip_allowlist"` // optional CIDRs allowed to access console
	NeutralNotFound    bool              `yaml:"neutral_not_found"`    // return plain generic 404 on unknown & legacy paths
	DecoyMode          string            `yaml:"decoy_mode"`           // "none", "nginx404", "static"
	DecoyDir           string            `yaml:"decoy_dir"`            // directory served when decoy_mode == "static"
	BrandTitle         string            `yaml:"brand_title"`          // neutral fallback HTML <title>
	FaviconPath        string            `yaml:"favicon_path"`         // custom favicon file path
	FaviconSeed        string            `yaml:"favicon_seed"`         // unique per-instance generated favicon seed
	DisableLegacyHint  bool              `yaml:"disable_legacy_hint"`
}

// LegacyBridgeConfig controls optional opt-in transition bridges for live Xboard cutovers.
// ALL bridges are disabled by default to maintain zero fingerprint exposure.
type LegacyBridgeConfig struct {
	NodeBridge   LegacyNodeBridgeConfig   `yaml:"node_bridge"`
	SubBridge    LegacySubBridgeConfig    `yaml:"sub_bridge"`
	ClientBridge LegacyClientBridgeConfig `yaml:"client_bridge"`
}

// LegacyClientBridgeConfig controls the opt-in bare-origin Xboard V1 client compatibility bridge.
// Disabled by default; every gate mismatch returns byte-for-byte stealth.NeutralNotFound.
type LegacyClientBridgeConfig struct {
	Enabled           bool     `yaml:"enabled"`
	AllowedHosts      []string `yaml:"allowed_hosts"`
	AllowedCIDRs      []string `yaml:"allowed_cidrs"`
	AllowedUserAgents []string `yaml:"allowed_user_agents"`
	RequireHeader     string   `yaml:"require_header"`
	RequireValue      string   `yaml:"require_value"`
	SunsetAt          string   `yaml:"sunset_at"` // optional RFC3339 automatic shutoff time
}

// ClientBridgeConfig is an alias for LegacyClientBridgeConfig.
type ClientBridgeConfig = LegacyClientBridgeConfig

type LegacyNodeBridgeConfig struct {
	Enabled          bool     `yaml:"enabled"`
	AllowedHosts     []string `yaml:"allowed_hosts"`
	AllowedCIDRs     []string `yaml:"allowed_cidrs"`
	RequireHeader    string   `yaml:"require_header"`
	RequireValue     string   `yaml:"require_value"`
	EnableV1UniProxy bool     `yaml:"enable_v1_uniproxy"`
	EnableV1Tidalab  bool     `yaml:"enable_v1_tidalab"`
	EnableV2Server   bool     `yaml:"enable_v2_server"`
	EnableLegacyWS   bool     `yaml:"enable_legacy_ws"`
	SunsetAt         string   `yaml:"sunset_at"` // optional RFC3339 automatic shutoff time
}

type LegacySubBridgeConfig struct {
	Enabled      bool     `yaml:"enabled"`
	LegacyPaths  []string `yaml:"legacy_paths"`
	AllowedHosts []string `yaml:"allowed_hosts"`
	RequireQuery string   `yaml:"require_query"`
	SunsetAt     string   `yaml:"sunset_at"` // optional RFC3339 automatic shutoff time
}

// Default returns a baseline configuration matching ARCHITECTURE.md and API_SPEC.md.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Listen:          ":8080",
			FrontendDist:    "./web",
			LogLevel:        "info",
			ReadTimeoutSec:  30,
			WriteTimeoutSec: 60,
		},
		Database: DatabaseConfig{
			Driver:      "sqlite",
			DSN:         "./yabox.db",
			TablePrefix: "v2_",
			Timezone:    "Asia/Shanghai",
			MaxOpen:     50,
			MaxIdle:     10,
			LogLevel:    "warn",
		},
		Redis: RedisConfig{
			Enabled: false,
			Addr:    "127.0.0.1:6379",
			Prefix:  "yb:",
		},
		Cache: CacheConfig{
			Driver: "memory",
			Addr:   "127.0.0.1:6379",
			Prefix: "yb:",
		},
		Auth: AuthConfig{
			CookieName:    "sid",
			HeaderName:    "X-Session-Token",
			AccessTTLSec:  86400,
			RefreshTTLSec: 2592000,
		},
		Routes: RoutesConfig{
			APIPrefix:     "/gw",
			ConsolePrefix: "/ops",
			PortalPrefix:  "",
			SubPrefix:     "/feed",
			NodePrefix:    "/edge",
			ClientPrefix:  "",
			HookPrefix:    "/cb",
			AssetPrefix:   "/static",
		},
		Stealth: StealthConfig{
			ServerHeader:      "",
			HideConsoleAs404:  true,
			NeutralNotFound:   true,
			DecoyMode:         "nginx404",
			BrandTitle:        "Portal",
			DisableLegacyHint: true,
			CustomHeaders:     map[string]string{},
		},
		LegacyBridge: LegacyBridgeConfig{
			NodeBridge: LegacyNodeBridgeConfig{
				Enabled:          false,
				EnableV1UniProxy: true,
				EnableV2Server:   true,
			},
			SubBridge: LegacySubBridgeConfig{
				Enabled:     false,
				LegacyPaths: []string{"/s", "/api/v1/client/subscribe"},
			},
			ClientBridge: LegacyClientBridgeConfig{
				Enabled: false,
			},
		},
	}
}

// Load reads YAML configuration from path (if present), applies YABOX_* ENV overrides,
// normalizes defaults & auto-generated secrets, and validates the configuration.
func Load(path string) (*Config, error) {
	cfg := Default()
	if strings.TrimSpace(path) != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read config %q: %w", path, err)
			}
		} else {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parse config %q: %w", path, err)
			}
		}
	}

	cfg.applyEnv()
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoadBytes parses YAML configuration from raw bytes, applies ENV overrides, normalizes, and validates.
func LoadBytes(data []byte) (*Config, error) {
	cfg := Default()
	if len(data) > 0 {
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse config bytes: %w", err)
		}
	}
	cfg.applyEnv()
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ConsoleAPIPrefix returns the mounted Console API route prefix (e.g. "/gw/ops").
func (c *Config) ConsoleAPIPrefix() string {
	return c.Routes.APIPrefix + c.Routes.ConsolePrefix
}

// ResolveReleasesDir determines the persistent directory used to store uploaded client
// application release packages:
//  1. explicit storage.releases_dir (or YABOX_RELEASES_DIR)
//  2. filepath.Join(filepath.Dir(dsn), "releases") when SQLite DSN points to a file path
//  3. "/data/releases" when "/data" exists and is writable
//  4. "./data/releases" fallback
func (c *Config) ResolveReleasesDir() string {
	if c != nil {
		if explicit := strings.TrimSpace(c.Storage.ReleasesDir); explicit != "" {
			return filepath.Clean(explicit)
		}
		driver := strings.ToLower(strings.TrimSpace(c.Database.Driver))
		if driver == "" || driver == "sqlite" || driver == "sqlite3" {
			if dbPath, ok := sqliteFilePath(c.Database.DSN); ok {
				return filepath.Join(filepath.Dir(dbPath), "releases")
			}
		}
	}
	if isDirWritable("/data") {
		return "/data/releases"
	}
	return filepath.Join(".", "data", "releases")
}

// EnsureReleasesDir resolves the releases directory and creates it with 0o755 permissions.
func (c *Config) EnsureReleasesDir() (string, error) {
	dir := c.ResolveReleasesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return dir, fmt.Errorf("create releases directory %q: %w", dir, err)
	}
	return dir, nil
}

func sqliteFilePath(dsn string) (string, bool) {
	s := strings.TrimSpace(dsn)
	if s == "" || s == ":memory:" {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(s), "file:") {
		rest := s[5:]
		if idx := strings.IndexByte(rest, '?'); idx >= 0 {
			query := strings.ToLower(rest[idx+1:])
			if strings.Contains(query, "mode=memory") {
				return "", false
			}
			rest = rest[:idx]
		}
		rest = strings.TrimSpace(rest)
		if rest == "" || rest == ":memory:" {
			return "", false
		}
		return filepath.Clean(rest), true
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		query := strings.ToLower(s[idx+1:])
		if strings.Contains(query, "mode=memory") {
			return "", false
		}
		s = strings.TrimSpace(s[:idx])
	}
	if s == "" || s == ":memory:" {
		return "", false
	}
	return filepath.Clean(s), true
}

func isDirWritable(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	f, err := os.CreateTemp(dir, ".yabox-write-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// IsNodeBridgeActive reports whether legacy node bridge is enabled and not past sunset_at.
func (c *Config) IsNodeBridgeActive(now time.Time) bool {
	if !c.LegacyBridge.NodeBridge.Enabled {
		return false
	}
	return !isPastSunset(c.LegacyBridge.NodeBridge.SunsetAt, now)
}

// IsSubBridgeActive reports whether legacy subscription bridge is enabled and not past sunset_at.
func (c *Config) IsSubBridgeActive(now time.Time) bool {
	if !c.LegacyBridge.SubBridge.Enabled {
		return false
	}
	return !isPastSunset(c.LegacyBridge.SubBridge.SunsetAt, now)
}

// IsClientBridgeActive reports whether legacy client bridge is enabled and not past sunset_at.
func (c *Config) IsClientBridgeActive(now time.Time) bool {
	if !c.LegacyBridge.ClientBridge.Enabled {
		return false
	}
	return !isPastSunset(c.LegacyBridge.ClientBridge.SunsetAt, now)
}

// ParsedConsoleAllowlist parses Stealth.ConsoleIPAllowlist into net.IPNet entries.
func (c *Config) ParsedConsoleAllowlist() ([]*net.IPNet, error) {
	return parseCIDRs(c.Stealth.ConsoleIPAllowlist)
}

// ParsedNodeBridgeCIDRs parses LegacyBridge.NodeBridge.AllowedCIDRs into net.IPNet entries.
func (c *Config) ParsedNodeBridgeCIDRs() ([]*net.IPNet, error) {
	return parseCIDRs(c.LegacyBridge.NodeBridge.AllowedCIDRs)
}

// ParsedClientBridgeCIDRs parses LegacyBridge.ClientBridge.AllowedCIDRs into net.IPNet entries.
func (c *Config) ParsedClientBridgeCIDRs() ([]*net.IPNet, error) {
	return parseCIDRs(c.LegacyBridge.ClientBridge.AllowedCIDRs)
}

// Normalize canonicalizes prefixes, driver names, cache/redis sync, and auto-generates
// cryptographic random jwt_secret and favicon_seed when blank or placeholder.
func (c *Config) Normalize() error {
	// Server defaults
	if strings.TrimSpace(c.Server.Listen) == "" {
		c.Server.Listen = ":8080"
	}
	if strings.TrimSpace(c.Server.LogLevel) == "" {
		c.Server.LogLevel = "info"
	}
	if c.Server.ReadTimeoutSec <= 0 {
		c.Server.ReadTimeoutSec = 30
	}
	if c.Server.WriteTimeoutSec <= 0 {
		c.Server.WriteTimeoutSec = 60
	}

	// Database normalization
	driver := strings.ToLower(strings.TrimSpace(c.Database.Driver))
	switch driver {
	case "", "sqlite", "sqlite3":
		c.Database.Driver = "sqlite"
	case "mysql", "mariadb":
		c.Database.Driver = "mysql"
	case "postgres", "postgresql", "pg":
		c.Database.Driver = "postgres"
	default:
		c.Database.Driver = driver
	}
	if c.Database.TablePrefix == "" {
		c.Database.TablePrefix = "v2_"
	}
	if strings.TrimSpace(c.Database.Timezone) == "" {
		c.Database.Timezone = "Asia/Shanghai"
	} else {
		c.Database.Timezone = strings.TrimSpace(c.Database.Timezone)
	}
	if c.Database.MaxOpen <= 0 {
		c.Database.MaxOpen = 50
	}
	if c.Database.MaxIdle <= 0 {
		c.Database.MaxIdle = 10
	}

	// Sync Cache <-> Redis config cleanly
	cacheDriver := strings.ToLower(strings.TrimSpace(c.Cache.Driver))
	if cacheDriver == "redis" && !c.Redis.Enabled {
		c.Redis.Enabled = true
	}
	if c.Redis.Enabled {
		c.Cache.Driver = "redis"
		if c.Redis.Addr == "" && c.Cache.Addr != "" {
			c.Redis.Addr = c.Cache.Addr
		}
		if c.Cache.Addr == "" {
			c.Cache.Addr = c.Redis.Addr
		}
		if c.Redis.Password == "" && c.Cache.Password != "" {
			c.Redis.Password = c.Cache.Password
		}
		if c.Cache.Password == "" {
			c.Cache.Password = c.Redis.Password
		}
		if c.Redis.DB == 0 && c.Cache.DB != 0 {
			c.Redis.DB = c.Cache.DB
		}
		if c.Cache.DB == 0 {
			c.Cache.DB = c.Redis.DB
		}
		if c.Redis.Prefix == "" && c.Cache.Prefix != "" {
			c.Redis.Prefix = c.Cache.Prefix
		}
		if c.Cache.Prefix == "" {
			c.Cache.Prefix = c.Redis.Prefix
		}
	} else {
		if cacheDriver == "" {
			c.Cache.Driver = "memory"
		} else {
			c.Cache.Driver = cacheDriver
		}
	}

	// Auth normalization + auto-generated JWT secret
	if strings.TrimSpace(c.Auth.CookieName) == "" {
		c.Auth.CookieName = "sid"
	}
	if strings.TrimSpace(c.Auth.HeaderName) == "" {
		c.Auth.HeaderName = "X-Session-Token"
	}
	if c.Auth.AccessTTLSec <= 0 {
		c.Auth.AccessTTLSec = 86400
	}
	if c.Auth.RefreshTTLSec <= 0 {
		c.Auth.RefreshTTLSec = 2592000
	}
	if isBlankOrPlaceholder(c.Auth.JWTSecret, defaultJWTSecretPlaceholder) {
		secret, err := crypto.RandomHex(32)
		if err != nil {
			return fmt.Errorf("generate jwt_secret: %w", err)
		}
		c.Auth.JWTSecret = secret
	}

	// Routes normalization
	c.Routes.APIPrefix = normalizeRoutePrefix(c.Routes.APIPrefix, "/gw")
	c.Routes.ConsolePrefix = normalizeRoutePrefix(c.Routes.ConsolePrefix, "/ops")
	if strings.TrimSpace(c.Routes.PortalPrefix) != "" {
		c.Routes.PortalPrefix = normalizeRoutePrefix(c.Routes.PortalPrefix, "")
	} else {
		c.Routes.PortalPrefix = ""
	}
	c.Routes.SubPrefix = normalizeRoutePrefix(c.Routes.SubPrefix, "/feed")
	c.Routes.NodePrefix = normalizeRoutePrefix(c.Routes.NodePrefix, "/edge")
	if strings.TrimSpace(c.Routes.ClientPrefix) != "" {
		c.Routes.ClientPrefix = normalizeRoutePrefix(c.Routes.ClientPrefix, "")
	} else {
		c.Routes.ClientPrefix = ""
	}
	c.Routes.HookPrefix = normalizeRoutePrefix(c.Routes.HookPrefix, "/cb")
	c.Routes.AssetPrefix = normalizeRoutePrefix(c.Routes.AssetPrefix, "/static")

	// Stealth normalization + auto-generated favicon_seed
	c.Stealth.DecoyMode = strings.ToLower(strings.TrimSpace(c.Stealth.DecoyMode))
	if c.Stealth.DecoyMode == "" {
		c.Stealth.DecoyMode = "nginx404"
	}
	if strings.TrimSpace(c.Stealth.BrandTitle) == "" {
		c.Stealth.BrandTitle = "Portal"
	}
	if isBlankOrPlaceholder(c.Stealth.FaviconSeed, defaultFaviconSeedPlaceholder) {
		seed, err := crypto.RandomHex(16)
		if err != nil {
			return fmt.Errorf("generate favicon_seed: %w", err)
		}
		c.Stealth.FaviconSeed = seed
	}
	if c.Stealth.CustomHeaders == nil {
		c.Stealth.CustomHeaders = map[string]string{}
	}

	return nil
}

// Validate checks configuration invariants and rejects malformed settings.
func (c *Config) Validate() error {
	switch c.Database.Driver {
	case "sqlite", "mysql", "postgres":
	default:
		return fmt.Errorf("unsupported database.driver %q (expected sqlite, mysql, or postgres)", c.Database.Driver)
	}
	if strings.TrimSpace(c.Database.DSN) == "" {
		return errors.New("database.dsn must not be empty")
	}
	if _, err := time.LoadLocation(c.Database.Timezone); err != nil {
		return fmt.Errorf("invalid database.timezone %q: %w", c.Database.Timezone, err)
	}

	switch c.Cache.Driver {
	case "memory", "redis":
	default:
		return fmt.Errorf("unsupported cache.driver %q (expected memory or redis)", c.Cache.Driver)
	}

	switch c.Stealth.DecoyMode {
	case "none", "nginx404", "static":
	default:
		return fmt.Errorf("unsupported stealth.decoy_mode %q (expected none, nginx404, or static)", c.Stealth.DecoyMode)
	}

	// Ensure core route prefixes do not collide.
	seen := make(map[string]string)
	prefixes := map[string]string{
		"routes.api_prefix":     c.Routes.APIPrefix,
		"routes.console_prefix": c.Routes.ConsolePrefix,
		"routes.sub_prefix":     c.Routes.SubPrefix,
		"routes.node_prefix":    c.Routes.NodePrefix,
		"routes.hook_prefix":    c.Routes.HookPrefix,
		"routes.asset_prefix":   c.Routes.AssetPrefix,
	}
	if c.Routes.PortalPrefix != "" {
		prefixes["routes.portal_prefix"] = c.Routes.PortalPrefix
	}
	if c.Routes.ClientPrefix != "" {
		prefixes["routes.client_prefix"] = c.Routes.ClientPrefix
	}
	for name, p := range prefixes {
		if p == "" || p == "/" {
			return fmt.Errorf("%s must be a non-root path prefix", name)
		}
		if prev, exists := seen[p]; exists {
			return fmt.Errorf("route prefix collision: %s and %s both use %q", prev, name, p)
		}
		seen[p] = name
	}

	if _, err := parseCIDRs(c.Stealth.ConsoleIPAllowlist); err != nil {
		return fmt.Errorf("invalid stealth.console_ip_allowlist: %w", err)
	}
	if err := validateTrustedProxies(c.Server.TrustedProxies); err != nil {
		return fmt.Errorf("invalid server.trusted_proxies: %w", err)
	}
	if _, err := parseCIDRs(c.LegacyBridge.NodeBridge.AllowedCIDRs); err != nil {
		return fmt.Errorf("invalid legacy_bridge.node_bridge.allowed_cidrs: %w", err)
	}
	if _, err := parseCIDRs(c.LegacyBridge.ClientBridge.AllowedCIDRs); err != nil {
		return fmt.Errorf("invalid legacy_bridge.client_bridge.allowed_cidrs: %w", err)
	}
	if err := validateOptionalRFC3339("legacy_bridge.node_bridge.sunset_at", c.LegacyBridge.NodeBridge.SunsetAt); err != nil {
		return err
	}
	if err := validateOptionalRFC3339("legacy_bridge.sub_bridge.sunset_at", c.LegacyBridge.SubBridge.SunsetAt); err != nil {
		return err
	}
	if err := validateOptionalRFC3339("legacy_bridge.client_bridge.sunset_at", c.LegacyBridge.ClientBridge.SunsetAt); err != nil {
		return err
	}

	return nil
}

func (c *Config) applyEnv() {
	setStr := func(key string, dst *string) {
		if v, ok := os.LookupEnv(key); ok {
			*dst = v
		}
	}
	setBool := func(key string, dst *bool) {
		if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
			if parsed, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
				*dst = parsed
			}
		}
	}
	setInt := func(key string, dst *int) {
		if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
			if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				*dst = parsed
			}
		}
	}
	setList := func(key string, dst *[]string) {
		if v, ok := os.LookupEnv(key); ok {
			parts := strings.Split(v, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					out = append(out, trimmed)
				}
			}
			*dst = out
		}
	}

	// Server
	setStr("YABOX_SERVER_LISTEN", &c.Server.Listen)
	setStr("YABOX_SERVER_FRONTEND_DIST", &c.Server.FrontendDist)
	setStr("YABOX_SERVER_LOG_LEVEL", &c.Server.LogLevel)
	setList("YABOX_SERVER_TRUSTED_PROXIES", &c.Server.TrustedProxies)

	// Database
	setStr("YABOX_DB_DRIVER", &c.Database.Driver)
	setStr("YABOX_DB_DSN", &c.Database.DSN)
	setStr("YABOX_DB_TABLE_PREFIX", &c.Database.TablePrefix)
	setStr("YABOX_DB_TIMEZONE", &c.Database.Timezone)
	setInt("YABOX_DB_MAX_OPEN", &c.Database.MaxOpen)
	setInt("YABOX_DB_MAX_IDLE", &c.Database.MaxIdle)

	// Storage
	setStr("YABOX_RELEASES_DIR", &c.Storage.ReleasesDir)

	// Redis / Cache
	setBool("YABOX_REDIS_ENABLED", &c.Redis.Enabled)
	setStr("YABOX_REDIS_ADDR", &c.Redis.Addr)
	setStr("YABOX_REDIS_PASSWORD", &c.Redis.Password)
	setInt("YABOX_REDIS_DB", &c.Redis.DB)
	setStr("YABOX_REDIS_PREFIX", &c.Redis.Prefix)
	setStr("YABOX_CACHE_DRIVER", &c.Cache.Driver)
	setStr("YABOX_CACHE_ADDR", &c.Cache.Addr)
	setStr("YABOX_CACHE_PASSWORD", &c.Cache.Password)
	setInt("YABOX_CACHE_DB", &c.Cache.DB)
	setStr("YABOX_CACHE_PREFIX", &c.Cache.Prefix)

	// Auth
	setStr("YABOX_AUTH_JWT_SECRET", &c.Auth.JWTSecret)
	setStr("YABOX_AUTH_COOKIE_NAME", &c.Auth.CookieName)
	setStr("YABOX_AUTH_HEADER_NAME", &c.Auth.HeaderName)
	setInt("YABOX_AUTH_ACCESS_TTL_SEC", &c.Auth.AccessTTLSec)
	setInt("YABOX_AUTH_REFRESH_TTL_SEC", &c.Auth.RefreshTTLSec)
	setBool("YABOX_AUTH_ACCEPT_LEGACY_SANCTUM", &c.Auth.AcceptLegacySanctum)

	// Routes
	setStr("YABOX_ROUTES_API_PREFIX", &c.Routes.APIPrefix)
	setStr("YABOX_ROUTES_CONSOLE_PREFIX", &c.Routes.ConsolePrefix)
	setStr("YABOX_ROUTES_PORTAL_PREFIX", &c.Routes.PortalPrefix)
	setStr("YABOX_ROUTES_SUB_PREFIX", &c.Routes.SubPrefix)
	setStr("YABOX_ROUTES_NODE_PREFIX", &c.Routes.NodePrefix)
	setStr("YABOX_ROUTES_CLIENT_PREFIX", &c.Routes.ClientPrefix)
	setStr("YABOX_ROUTES_HOOK_PREFIX", &c.Routes.HookPrefix)
	setStr("YABOX_ROUTES_ASSET_PREFIX", &c.Routes.AssetPrefix)

	// Legacy Client Bridge (optional ENV overrides)
	setBool("YABOX_LEGACY_CLIENT_BRIDGE_ENABLED", &c.LegacyBridge.ClientBridge.Enabled)
	setList("YABOX_LEGACY_CLIENT_BRIDGE_ALLOWED_HOSTS", &c.LegacyBridge.ClientBridge.AllowedHosts)
	setList("YABOX_LEGACY_CLIENT_BRIDGE_ALLOWED_CIDRS", &c.LegacyBridge.ClientBridge.AllowedCIDRs)
	setList("YABOX_LEGACY_CLIENT_BRIDGE_ALLOWED_USER_AGENTS", &c.LegacyBridge.ClientBridge.AllowedUserAgents)
	setStr("YABOX_LEGACY_CLIENT_BRIDGE_REQUIRE_HEADER", &c.LegacyBridge.ClientBridge.RequireHeader)
	setStr("YABOX_LEGACY_CLIENT_BRIDGE_REQUIRE_VALUE", &c.LegacyBridge.ClientBridge.RequireValue)
	setStr("YABOX_LEGACY_CLIENT_BRIDGE_SUNSET_AT", &c.LegacyBridge.ClientBridge.SunsetAt)

	// Stealth
	setStr("YABOX_STEALTH_SERVER_HEADER", &c.Stealth.ServerHeader)
	setBool("YABOX_STEALTH_HIDE_CONSOLE_AS_404", &c.Stealth.HideConsoleAs404)
	setBool("YABOX_STEALTH_NEUTRAL_NOT_FOUND", &c.Stealth.NeutralNotFound)
	setStr("YABOX_STEALTH_DECOY_MODE", &c.Stealth.DecoyMode)
	setStr("YABOX_STEALTH_DECOY_DIR", &c.Stealth.DecoyDir)
	setStr("YABOX_STEALTH_BRAND_TITLE", &c.Stealth.BrandTitle)
	setStr("YABOX_STEALTH_FAVICON_PATH", &c.Stealth.FaviconPath)
	setStr("YABOX_STEALTH_FAVICON_SEED", &c.Stealth.FaviconSeed)
	setList("YABOX_STEALTH_CORS_ALLOWED_ORIGINS", &c.Stealth.CORSAllowedOrigins)
	setList("YABOX_STEALTH_CONSOLE_IP_ALLOWLIST", &c.Stealth.ConsoleIPAllowlist)
}

func normalizeRoutePrefix(val, fallback string) string {
	s := strings.TrimSpace(val)
	if s == "" {
		s = fallback
	}
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	s = strings.TrimRight(s, "/")
	if s == "" {
		return "/"
	}
	return s
}

func isBlankOrPlaceholder(val, placeholder string) bool {
	trimmed := strings.TrimSpace(val)
	return trimmed == "" || trimmed == placeholder
}

func validateTrustedProxies(entries []string) error {
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if s == "*" || s == "0.0.0.0/0" || s == "::/0" {
			return fmt.Errorf("wildcard trusted proxy %q is disallowed (would allow X-Forwarded-For spoofing)", raw)
		}
	}
	nets, err := parseCIDRs(entries)
	if err != nil {
		return err
	}
	for _, n := range nets {
		ones, _ := n.Mask.Size()
		if ones == 0 {
			return fmt.Errorf("overly broad CIDR %q is disallowed in trusted_proxies", n.String())
		}
	}
	return nil
}

func parseCIDRs(entries []string) ([]*net.IPNet, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	out := make([]*net.IPNet, 0, len(entries))
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			ip := net.ParseIP(s)
			if ip == nil {
				return nil, fmt.Errorf("invalid IP or CIDR %q", raw)
			}
			if ip.To4() != nil {
				s += "/32"
			} else {
				s += "/128"
			}
		}
		_, ipNet, err := net.ParseCIDR(s)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", raw, err)
		}
		out = append(out, ipNet)
	}
	return out, nil
}

func validateOptionalRFC3339(field, val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, trimmed); err != nil {
		return fmt.Errorf("invalid %s (expected RFC3339): %w", field, err)
	}
	return nil
}

func isPastSunset(sunset string, now time.Time) bool {
	trimmed := strings.TrimSpace(sunset)
	if trimmed == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return true
	}
	return !now.Before(t)
}
