package config_test

import (
	"testing"
	"time"

	"yabox/internal/config"
)

func TestConfigLoadDefaultsAutoSecretsAndEnv(t *testing.T) {
	t.Setenv("YABOX_ROUTES_API_PREFIX", "custom-api/")
	t.Setenv("YABOX_ROUTES_CONSOLE_PREFIX", "/admin-slug/")
	t.Setenv("YABOX_DB_DRIVER", "mariadb")
	t.Setenv("YABOX_DB_DSN", "user:pass@tcp(127.0.0.1:3306)/yabox")

	yamlData := []byte(`
auth:
  jwt_secret: "CHANGE_ME_TO_64_CHAR_RANDOM_HEX"
stealth:
  favicon_seed: ""
  console_ip_allowlist:
    - "127.0.0.1"
    - "10.0.0.0/8"
legacy_bridge:
  node_bridge:
    enabled: true
    sunset_at: "2099-01-01T00:00:00Z"
`)

	cfg, err := config.LoadBytes(yamlData)
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	if cfg.Routes.APIPrefix != "/custom-api" {
		t.Fatalf("APIPrefix = %q, want /custom-api", cfg.Routes.APIPrefix)
	}
	if cfg.ConsoleAPIPrefix() != "/custom-api/admin-slug" {
		t.Fatalf("ConsoleAPIPrefix = %q, want /custom-api/admin-slug", cfg.ConsoleAPIPrefix())
	}
	if cfg.Database.Driver != "mysql" {
		t.Fatalf("Database.Driver = %q, want mysql (from mariadb alias)", cfg.Database.Driver)
	}
	if cfg.Database.Timezone != "Asia/Shanghai" {
		t.Fatalf("Database.Timezone = %q, want Asia/Shanghai", cfg.Database.Timezone)
	}
	if len(cfg.Auth.JWTSecret) != 64 || cfg.Auth.JWTSecret == "CHANGE_ME_TO_64_CHAR_RANDOM_HEX" {
		t.Fatalf("expected auto-generated 64-char random jwt_secret, got %q", cfg.Auth.JWTSecret)
	}
	if len(cfg.Stealth.FaviconSeed) != 32 {
		t.Fatalf("expected auto-generated 32-char random favicon_seed, got %q", cfg.Stealth.FaviconSeed)
	}
	if !cfg.IsNodeBridgeActive(time.Now().UTC()) {
		t.Fatal("expected node bridge with future sunset_at to be active")
	}
	if cfg.IsNodeBridgeActive(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("expected node bridge after sunset_at to be inactive")
	}
}

func TestConfigValidationRejectsCollisionsAndInvalidCIDRs(t *testing.T) {
	_, err := config.LoadBytes([]byte(`
routes:
  api_prefix: "/same"
  node_prefix: "/same"
`))
	if err == nil {
		t.Fatal("expected route prefix collision to fail validation")
	}

	_, err = config.LoadBytes([]byte(`
stealth:
  console_ip_allowlist:
    - "not-a-valid-ip"
`))
	if err == nil {
		t.Fatal("expected invalid CIDR to fail validation")
	}

	_, err = config.LoadBytes([]byte(`
stealth:
  decoy_mode: "bogus"
`))
	if err == nil {
		t.Fatal("expected invalid decoy_mode to fail validation")
	}

	_, err = config.LoadBytes([]byte(`
database:
  timezone: "Mars/Olympus_Mons"
`))
	if err == nil {
		t.Fatal("expected invalid database.timezone to fail validation")
	}
}

func TestClientPrefixAndClientBridgeConfig(t *testing.T) {
	// Default: both routes.client_prefix and legacy_bridge.client_bridge are disabled (0/12 FOFA).
	defCfg, err := config.LoadBytes(nil)
	if err != nil {
		t.Fatalf("LoadBytes(nil) failed: %v", err)
	}
	if defCfg.Routes.ClientPrefix != "" {
		t.Fatalf("default ClientPrefix = %q, want empty", defCfg.Routes.ClientPrefix)
	}
	if defCfg.LegacyBridge.ClientBridge.Enabled || defCfg.IsClientBridgeActive(time.Now().UTC()) {
		t.Fatal("default ClientBridge must be disabled")
	}

	// ENV override + normalization + ClientBridge CIDRs & sunset_at
	t.Run("env_override", func(t *testing.T) {
		t.Setenv("YABOX_ROUTES_CLIENT_PREFIX", "c8x2/")
		cfg, err := config.LoadBytes([]byte(`
legacy_bridge:
  client_bridge:
    enabled: true
    allowed_hosts: ["v5.yamatu.xyz"]
    allowed_cidrs: ["127.0.0.1", "10.10.0.0/16"]
    allowed_user_agents: ["FlClash/1.0 (Domain Racing Test)"]
    require_header: "X-Client-Gate"
    require_value: "secret-123"
    sunset_at: "2099-06-01T00:00:00Z"
`))
		if err != nil {
			t.Fatalf("LoadBytes failed: %v", err)
		}
		if cfg.Routes.ClientPrefix != "/c8x2" {
			t.Fatalf("ClientPrefix = %q, want /c8x2", cfg.Routes.ClientPrefix)
		}
		if !cfg.IsClientBridgeActive(time.Now().UTC()) {
			t.Fatal("expected client bridge with future sunset_at to be active")
		}
		if cfg.IsClientBridgeActive(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Fatal("expected client bridge past sunset_at to be inactive")
		}
		cidrs, err := cfg.ParsedClientBridgeCIDRs()
		if err != nil || len(cidrs) != 2 {
			t.Fatalf("ParsedClientBridgeCIDRs = (%d, %v), want (2, nil)", len(cidrs), err)
		}
	})

	// Reject collisions with other prefixes, root "/", invalid CIDRs, and invalid sunset_at
	badCases := []string{
		"routes:\n  client_prefix: \"/gw\"\n",
		"routes:\n  client_prefix: \"/\"\n",
		"legacy_bridge:\n  client_bridge:\n    enabled: true\n    allowed_cidrs: [\"bad-cidr\"]\n",
		"legacy_bridge:\n  client_bridge:\n    enabled: true\n    sunset_at: \"not-a-timestamp\"\n",
	}
	for i, raw := range badCases {
		if _, err := config.LoadBytes([]byte(raw)); err == nil {
			t.Errorf("badCase[%d] expected validation error, got nil", i)
		}
	}
}
