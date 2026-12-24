package protocol

import (
	"context"
	"crypto/ecdh"
	"crypto/md5"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"yabox/internal/model"
)

type stubSettings struct {
	vals map[string]any
}

func (s *stubSettings) GetString(_ context.Context, key, def string) string {
	if s == nil || s.vals == nil {
		return def
	}
	if v, ok := s.vals[key].(string); ok {
		return v
	}
	return def
}
func (s *stubSettings) GetInt(_ context.Context, key string, def int) int {
	if s == nil || s.vals == nil {
		return def
	}
	if v, ok := s.vals[key].(int); ok {
		return v
	}
	return def
}
func (s *stubSettings) GetInt64(_ context.Context, key string, def int64) int64 {
	if s == nil || s.vals == nil {
		return def
	}
	if v, ok := s.vals[key].(int64); ok {
		return v
	}
	return def
}
func (s *stubSettings) GetFloat64(_ context.Context, key string, def float64) float64 {
	if s == nil || s.vals == nil {
		return def
	}
	if v, ok := s.vals[key].(float64); ok {
		return v
	}
	return def
}
func (s *stubSettings) GetBool(_ context.Context, key string, def bool) bool {
	if s == nil || s.vals == nil {
		return def
	}
	if v, ok := s.vals[key].(bool); ok {
		return v
	}
	return def
}
func (s *stubSettings) GetJSON(_ context.Context, _ string, _ any) bool { return false }

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
func int64Ptr(i int64) *int64 { return &i }
func boolPtr(b bool) *bool    { return &b }

func TestSS2022ServerKeyDerivationAndParentInheritance(t *testing.T) {
	parentTS := int64(1700000000)
	childTS := int64(1711111111)
	parentTime := model.NewFlexibleTime(time.Unix(parentTS, 0).UTC())
	childTime := model.NewFlexibleTime(time.Unix(childTS, 0).UTC())

	expectedKey := func(ts int64, keyLen int) string {
		sum := md5.Sum([]byte(strconv.FormatInt(ts, 10)))
		h := hex.EncodeToString(sum[:])
		return base64.StdEncoding.EncodeToString([]byte(h[:keyLen]))
	}

	user := &model.User{
		ID:   42,
		UUID: "12345678-1234-4123-8123-123456789abc",
	}

	cases := []struct {
		name       string
		cipher     string
		wantKeyLen int
		isSS2022   bool
	}{
		{"aes-128-gcm-2022", "2022-blake3-aes-128-gcm", 16, true},
		{"aes-256-gcm-2022", "2022-blake3-aes-256-gcm", 32, true},
		{"chacha20-poly1305-2022", "2022-blake3-chacha20-poly1305", 32, true},
		{"classic-aead", "aes-256-gcm", 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := &model.Server{
				ID:        1,
				Type:      ProtocolShadowsocks,
				CreatedAt: &parentTime,
				ProtocolSettings: &model.ProtocolSettings{
					Cipher: strPtr(tc.cipher),
				},
			}
			child := &model.Server{
				ID:        2,
				Type:      ProtocolShadowsocks,
				ParentID:  int64Ptr(1),
				CreatedAt: &childTime,
				ProtocolSettings: &model.ProtocolSettings{
					Cipher: strPtr(tc.cipher),
				},
			}

			standaloneKey := DeriveSS2022ServerKeyForServer(child, nil)
			inheritedKey := DeriveSS2022ServerKeyForServer(child, parent)

			if !tc.isSS2022 {
				if standaloneKey != "" || inheritedKey != "" {
					t.Fatalf("expected empty server_key for %s, got %q / %q", tc.cipher, standaloneKey, inheritedKey)
				}
				if got := GenerateServerPassword(child, parent, user); got != user.UUID {
					t.Fatalf("expected plain UUID for classic cipher, got %q", got)
				}
				return
			}

			wantStandalone := expectedKey(childTS, tc.wantKeyLen)
			wantInherited := expectedKey(parentTS, tc.wantKeyLen)

			if standaloneKey != wantStandalone {
				t.Fatalf("standalone key mismatch: got %q, want %q", standaloneKey, wantStandalone)
			}
			if inheritedKey != wantInherited {
				t.Fatalf("parent-inherited key mismatch: got %q, want %q", inheritedKey, wantInherited)
			}
			if inheritedKey == standaloneKey {
				t.Fatalf("expected parent key to differ from child key")
			}

			decoded, err := base64.StdEncoding.DecodeString(inheritedKey)
			if err != nil {
				t.Fatalf("invalid base64 server_key: %v", err)
			}
			if len(decoded) != tc.wantKeyLen {
				t.Fatalf("decoded key len = %d, want %d", len(decoded), tc.wantKeyLen)
			}

			pwd := GenerateServerPassword(child, parent, user)
			parts := strings.Split(pwd, ":")
			if len(parts) != 2 {
				t.Fatalf("expected <serverKey>:<userKey>, got %q", pwd)
			}
			if parts[0] != wantInherited {
				t.Fatalf("password serverKey = %q, want %q", parts[0], wantInherited)
			}
			userBytes, err := base64.StdEncoding.DecodeString(parts[1])
			if err != nil || len(userBytes) != tc.wantKeyLen {
				t.Fatalf("invalid user key component %q (len=%d, err=%v)", parts[1], len(userBytes), err)
			}
		})
	}
}

func TestRealityKeygenAndECHKeygen(t *testing.T) {
	kp, err := GenerateRealityKeyPair()
	if err != nil {
		t.Fatalf("GenerateRealityKeyPair failed: %v", err)
	}
	privBytes, err := base64.RawURLEncoding.DecodeString(kp.PrivateKey)
	if err != nil || len(privBytes) != 32 {
		t.Fatalf("expected 32-byte RawURL private key, got len=%d err=%v", len(privBytes), err)
	}
	pubBytes, err := base64.RawURLEncoding.DecodeString(kp.PublicKey)
	if err != nil || len(pubBytes) != 32 {
		t.Fatalf("expected 32-byte RawURL public key, got len=%d err=%v", len(pubBytes), err)
	}
	derivedPub, err := DeriveRealityPublicKey(kp.PrivateKey)
	if err != nil || derivedPub != kp.PublicKey {
		t.Fatalf("derived public key mismatch: got %q, want %q (err=%v)", derivedPub, kp.PublicKey, err)
	}
	if len(kp.ShortID) != 16 {
		t.Fatalf("expected 16-char hex short_id, got %q", kp.ShortID)
	}
	if _, err := hex.DecodeString(kp.ShortID); err != nil {
		t.Fatalf("short_id is not valid hex: %v", err)
	}

	ech, err := GenerateECHKeyPair("edge.example.com")
	if err != nil {
		t.Fatalf("GenerateECHKeyPair failed: %v", err)
	}
	if !strings.Contains(ech.ConfigPEM, "BEGIN ECH CONFIGS") {
		t.Fatalf("missing ECH CONFIGS PEM header")
	}
	if !strings.Contains(ech.KeyPEM, "BEGIN PRIVATE KEY") {
		t.Fatalf("missing PRIVATE KEY PEM header")
	}

	keyBlock, _ := pem.Decode([]byte(ech.KeyPEM))
	if keyBlock == nil {
		t.Fatalf("failed to decode ECH KeyPEM")
	}
	parsedAny, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatalf("x509.ParsePKCS8PrivateKey failed: %v", err)
	}
	ecdhPriv, ok := parsedAny.(*ecdh.PrivateKey)
	if !ok {
		t.Fatalf("expected *ecdh.PrivateKey, got %T", parsedAny)
	}

	cfgBytes, err := base64.StdEncoding.DecodeString(ech.Config)
	if err != nil {
		t.Fatalf("base64 decode ECH config: %v", err)
	}
	// Verify RFC 9460 ECHConfigList wire header:
	// [0:2] list len, [2:4] version (0xfe0d), [4:6] contents len, [6] config_id,
	// [7:9] kem_id (0x0020), [9:11] pubkey len (32), [11:43] x25519 pubkey
	if len(cfgBytes) < 43 {
		t.Fatalf("ECHConfigList too short: %d", len(cfgBytes))
	}
	if got := binary.BigEndian.Uint16(cfgBytes[0:2]); int(got) != len(cfgBytes)-2 {
		t.Fatalf("ECHConfigList length mismatch: header=%d actual=%d", got, len(cfgBytes)-2)
	}
	if ver := binary.BigEndian.Uint16(cfgBytes[2:4]); ver != 0xfe0d {
		t.Fatalf("ECH version = 0x%x, want 0xfe0d", ver)
	}
	if kem := binary.BigEndian.Uint16(cfgBytes[7:9]); kem != 0x0020 {
		t.Fatalf("ECH KEM = 0x%x, want 0x0020", kem)
	}
	embeddedPub := cfgBytes[11:43]
	if string(embeddedPub) != string(ecdhPriv.PublicKey().Bytes()) {
		t.Fatalf("embedded ECH public key does not match private key")
	}
	if !strings.Contains(string(cfgBytes), "edge.example.com") {
		t.Fatalf("embedded public_name missing from ECHConfigList")
	}
}

func TestOvernightRateTimeRangesAndPortHopping(t *testing.T) {
	srv := &model.Server{
		Rate:           1.0,
		RateTimeEnable: true,
		RateTimeRanges: model.RateTimeRanges{
			{Start: "23:00", End: "06:00", Rate: 0.2},
			{Start: "19:00", End: "22:30", Rate: 1.5},
		},
	}

	at := func(h, m int) time.Time {
		return time.Date(2026, 6, 15, h, m, 0, 0, time.UTC)
	}

	tests := []struct {
		h, m int
		want float64
	}{
		{23, 0, 0.2},  // overnight start inclusive
		{23, 45, 0.2}, // before midnight
		{0, 0, 0.2},   // midnight
		{3, 30, 0.2},  // early morning
		{6, 0, 0.2},   // overnight end inclusive
		{6, 1, 1.0},   // just after overnight -> base rate
		{12, 0, 1.0},  // midday -> base rate
		{19, 30, 1.5}, // evening peak
		{22, 59, 1.0}, // gap between evening and overnight -> base rate
	}
	for _, tc := range tests {
		got := ResolveCurrentRate(srv, at(tc.h, tc.m))
		if got != tc.want {
			t.Errorf("ResolveCurrentRate(%02d:%02d) = %v, want %v", tc.h, tc.m, got, tc.want)
		}
	}

	// Port hopping parser
	spec := ParsePortSpec("20000-20010,25000", 443)
	if !spec.IsHopping || spec.Ports != "20000-20010,25000" {
		t.Fatalf("unexpected port spec: %+v", spec)
	}
	if !((spec.Primary >= 20000 && spec.Primary <= 20010) || spec.Primary == 25000) {
		t.Fatalf("picked port %d outside parsed ranges", spec.Primary)
	}
	sbPorts := NormalizeHopPortsForSingBox(spec.Ports)
	if len(sbPorts) != 2 || sbPorts[0] != "20000:20010" || sbPorts[1] != "25000:25000" {
		t.Fatalf("unexpected sing-box ports: %v", sbPorts)
	}
}

func TestBuildNodeConfigAll11Protocols(t *testing.T) {
	ts := model.NewFlexibleTime(time.Unix(1700000000, 0).UTC())
	routes := []model.ServerRoute{
		{ID: 7, Remarks: "block ads", Match: model.StringSlice{"ads.example.com"}, Action: "block"},
	}

	servers := []*model.Server{
		{
			ID: 1, Type: ProtocolShadowsocks, Name: "ss2022", Host: "ss.example.com", ServerPort: 8388, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{Cipher: strPtr("2022-blake3-chacha20-poly1305"), Plugin: strPtr("obfs-local"), PluginOpts: strPtr("obfs=http")},
		},
		{
			ID: 2, Type: ProtocolVMess, Name: "vmess", Host: "vm.example.com", ServerPort: 443, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{
				TLSMode: intPtr(1), Network: strPtr("ws"), NetworkSettings: model.JSONMap{"path": "/ws"},
				TLSSettings: &model.TLSSettings{ServerName: strPtr("vm.example.com")},
				Multiplex:   &model.MultiplexSettings{Enabled: true, Protocol: "h2mux"},
			},
		},
		{
			ID: 3, Type: ProtocolVLESS, Name: "vless", Host: "vl.example.com", ServerPort: 443, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{
				TLSMode: intPtr(2), Flow: strPtr("xtls-rprx-vision"), Network: strPtr("tcp"),
				RealitySettings: &model.RealitySettings{ServerName: strPtr("www.microsoft.com"), PublicKey: strPtr("pub"), PrivateKey: strPtr("priv"), ShortID: strPtr("a1b2")},
				Encryption:      &model.VLESSEncryptionSettings{Enabled: true, Encryption: strPtr("enc"), Decryption: strPtr("dec")},
			},
		},
		{
			ID: 4, Type: ProtocolTrojan, Name: "trojan", Host: "tr.example.com", ServerPort: 443, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{
				TLSMode: intPtr(1), Network: strPtr("grpc"), NetworkSettings: model.JSONMap{"serviceName": "tr"},
				TLSSettings: &model.TLSSettings{ServerName: strPtr("tr.example.com")},
			},
		},
		{
			ID: 5, Type: ProtocolHysteria, Name: "hy2", Host: "hy.example.com", ServerPort: 8443, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{
				Version: intPtr(2), TLS: &model.TLSSettings{ServerName: strPtr("hy.example.com")},
				Bandwidth:    &model.HysteriaBandwidth{Up: intPtr(100), Down: intPtr(500)},
				HysteriaObfs: &model.HysteriaObfs{Open: true, Type: "salamander", Password: strPtr("obfspw")},
			},
		},
		{
			ID: 6, Type: ProtocolTUIC, Name: "tuic", Host: "tu.example.com", ServerPort: 8444, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{
				Version: intPtr(5), CongestionControl: strPtr("bbr"), TLS: &model.TLSSettings{ServerName: strPtr("tu.example.com")},
			},
		},
		{
			ID: 7, Type: ProtocolAnyTLS, Name: "anytls", Host: "at.example.com", ServerPort: 8445, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{TLS: &model.TLSSettings{ServerName: strPtr("at.example.com")}},
		},
		{
			ID: 8, Type: ProtocolSocks, Name: "socks", Host: "sk.example.com", ServerPort: 1080, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{TLSMode: intPtr(0)},
		},
		{
			ID: 9, Type: ProtocolNaive, Name: "naive", Host: "nv.example.com", ServerPort: 443, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{TLSMode: intPtr(1), TLSSettings: &model.TLSSettings{ServerName: strPtr("nv.example.com")}},
		},
		{
			ID: 10, Type: ProtocolHTTP, Name: "http", Host: "ht.example.com", ServerPort: 8080, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{TLSMode: intPtr(1)},
		},
		{
			ID: 11, Type: ProtocolMieru, Name: "mieru", Host: "mr.example.com", ServerPort: 9000, CreatedAt: &ts,
			ProtocolSettings: &model.ProtocolSettings{Transport: strPtr("UDP"), TrafficPattern: strPtr("standard")},
		},
	}

	for _, srv := range servers {
		srv.CertConfig = &model.CertConfig{Mode: "dns", CertDomain: srv.Host, Provider: "cloudflare"}
		srv.CustomOutbounds = model.JSONArray{{"tag": "direct", "protocol": "freedom"}}
		srv.CustomRoutes = model.JSONArray{{"type": "field", "outboundTag": "direct"}}

		cfg := BuildNodeConfig(srv, BuildNodeConfigOptions{
			Routes:            routes,
			IncludeBaseConfig: true,
			PushInterval:      45,
			PullInterval:      30,
		})

		if cfg["protocol"] != srv.Type {
			t.Errorf("%s: protocol=%v", srv.Type, cfg["protocol"])
		}
		if cfg["server_port"] != srv.ServerPort {
			t.Errorf("%s: server_port=%v", srv.Type, cfg["server_port"])
		}
		if _, ok := cfg["routes"]; !ok {
			t.Errorf("%s: missing routes", srv.Type)
		}
		if _, ok := cfg["custom_outbounds"]; !ok {
			t.Errorf("%s: missing custom_outbounds", srv.Type)
		}
		if _, ok := cfg["custom_routes"]; !ok {
			t.Errorf("%s: missing custom_routes", srv.Type)
		}
		cc, ok := cfg["cert_config"].(map[string]any)
		if !ok || cc["cert_mode"] != "dns" {
			t.Errorf("%s: cert_config not normalized: %#v", srv.Type, cfg["cert_config"])
		}
		if _, hasOldMode := cc["mode"]; hasOldMode {
			t.Errorf("%s: legacy mode key should be normalized away", srv.Type)
		}
		bc, ok := cfg["base_config"].(map[string]any)
		if !ok || bc["push_interval"] != 45 || bc["pull_interval"] != 30 {
			t.Errorf("%s: bad base_config: %#v", srv.Type, cfg["base_config"])
		}

		switch srv.Type {
		case ProtocolShadowsocks:
			if cfg["server_key"] == nil || cfg["server_key"] == "" {
				t.Errorf("ss2022 chacha20 must produce non-empty 32B server_key")
			}
		case ProtocolVLESS:
			if cfg["decryption"] != "dec" || cfg["flow"] != "xtls-rprx-vision" {
				t.Errorf("vless fields mismatch: %#v", cfg)
			}
		case ProtocolHysteria:
			if cfg["obfs"] != "salamander" || cfg["obfs-password"] != "obfspw" {
				t.Errorf("hy2 obfs mismatch: %#v", cfg)
			}
		case ProtocolAnyTLS:
			ps, ok := cfg["padding_scheme"].([]string)
			if !ok || len(ps) != 9 {
				t.Errorf("anytls expected default 9-line padding scheme, got %#v", cfg["padding_scheme"])
			}
		case ProtocolMieru:
			if cfg["transport"] != "UDP" {
				t.Errorf("mieru transport mismatch: %#v", cfg["transport"])
			}
		}

		// Verify WS mode omits base_config and cert_mode=="none" omits cert_config
		srv.CertConfig = &model.CertConfig{CertMode: "none"}
		wsCfg := BuildNodeConfig(srv, BuildNodeConfigOptions{IncludeBaseConfig: false})
		if _, hasBC := wsCfg["base_config"]; hasBC {
			t.Errorf("%s: WS config must omit base_config", srv.Type)
		}
		if _, hasCC := wsCfg["cert_config"]; hasCC {
			t.Errorf("%s: cert_mode=none must omit cert_config", srv.Type)
		}
	}
}

func TestQueryFilterAndCapabilityVersionMatrix(t *testing.T) {
	nodes := []*ResolvedNode{
		{ID: 1, Type: ProtocolVLESS, Name: "US-VLESS-H2", Host: "us.example.com", Port: 443, ProtocolSettings: &model.ProtocolSettings{
			TLSMode: intPtr(1), Network: strPtr("h2"),
			TLSSettings: &model.TLSSettings{ServerName: strPtr("us.example.com")},
		}},
		{ID: 2, Type: ProtocolTrojan, Name: "JP-Trojan-ECH", Host: "jp.example.com", Port: 443, ProtocolSettings: &model.ProtocolSettings{
			TLSMode: intPtr(1), Network: strPtr("tcp"),
			TLSSettings: &model.TLSSettings{
				ServerName: strPtr("jp.example.com"),
				ECH:        &model.ECHSettings{Enabled: true, Config: strPtr("QUFB")},
			},
		}},
		{ID: 3, Type: ProtocolAnyTLS, Name: "SG-AnyTLS", Host: "sg.example.com", Port: 443, ProtocolSettings: &model.ProtocolSettings{
			TLS: &model.TLSSettings{ServerName: strPtr("sg.example.com")},
		}},
	}

	// Upstream bug fix: invalid ?types= MUST return empty, NOT unfiltered!
	emptyRes, excluded := FilterByQuery(nodes, "nonexistent_proto", "")
	if len(emptyRes) != 0 || excluded != len(nodes) {
		t.Fatalf("expected 0 nodes for invalid ?types=, got %d (excluded=%d)", len(emptyRes), excluded)
	}

	// Valid ?types= and ?filter= (<=20 chars)
	filtered, excluded := FilterByQuery(nodes, "vless|trojan", "JP")
	if len(filtered) != 1 || filtered[0].ID != 2 || excluded != 2 {
		t.Fatalf("expected only JP-Trojan-ECH, got %+v (excluded=%d)", filtered, excluded)
	}

	// >20 rune ?filter= safely ignored
	unfiltered, _ := FilterByQuery(nodes, "", "this-filter-string-is-longer-than-twenty-chars")
	if len(unfiltered) != 3 {
		t.Fatalf("expected >20-char filter to be ignored, got %d nodes", len(unfiltered))
	}

	// SingBox version capability checks: honors base_version, boolean ech.enabled, AND VLESS h2!
	sb109 := ParseClientInfo("", "sing-box/1.9.5")
	got109 := FilterCompatibleNodes(sb109, nodes)
	if len(got109) != 1 || got109[0].ID != 1 {
		t.Fatalf("sing-box 1.9.5 should keep only VLESS h2 (drop ECH & AnyTLS), got %d nodes", len(got109))
	}

	sb110 := ParseClientInfo("", "sing-box/1.10.2")
	got110 := FilterCompatibleNodes(sb110, nodes)
	if len(got110) != 2 {
		t.Fatalf("sing-box 1.10.2 should keep VLESS h2 + ECH (drop AnyTLS < 1.12), got %d nodes", len(got110))
	}

	sb112 := ParseClientInfo("", "sing-box/1.12.0")
	got112 := FilterCompatibleNodes(sb112, nodes)
	if len(got112) != 3 {
		t.Fatalf("sing-box 1.12.0 should allow VLESS h2 + ECH + AnyTLS, got %d nodes", len(got112))
	}
}

func TestSubscriptionRenderingAndZeroBrandLeaks(t *testing.T) {
	exp := time.Now().Add(30 * 24 * time.Hour).Unix()
	user := &model.User{
		ID:             1,
		UUID:           "11111111-2222-4333-8444-555555555555",
		Token:          "0123456789abcdef0123456789abcdef",
		U:              1024 * 1024 * 50,
		D:              1024 * 1024 * 250,
		TransferEnable: 100 * 1024 * 1024 * 1024,
		ExpiredAt:      &exp,
	}

	// Deliberately configure polluted legacy app_name ("XBoard") and fallback ("Yabox")
	// to prove NeutralBrandName strips ALL fingerprints to "Profile"!
	settings := &stubSettings{vals: map[string]any{
		"app_name":                       "XBoard",
		"show_info_to_server_enable":     true,
		"show_protocol_to_server_enable": false,
	}}
	engine := NewSubEngine(nil, settings, NewTemplateStore(nil, nil), "Yabox")

	nodes := []*ResolvedNode{
		{
			ID: 1, Type: ProtocolShadowsocks, Name: "HK-SS", Host: "hk.example.net", Port: 8388,
			Password: "secret-password", Rate: 1.0,
			ProtocolSettings: &model.ProtocolSettings{Cipher: strPtr("aes-256-gcm")},
		},
		{
			ID: 2, Type: ProtocolVLESS, Name: "US-VLESS-H2", Host: "us.example.net", Port: 443,
			Password: user.UUID, Rate: 1.0,
			ProtocolSettings: &model.ProtocolSettings{
				TLSMode: intPtr(1), Network: strPtr("h2"),
				NetworkSettings: model.JSONMap{"path": "/h2", "host": "us.example.net"},
				TLSSettings:     &model.TLSSettings{ServerName: strPtr("us.example.net")},
				UTLS:            &model.UTLSSettings{Enabled: true, Fingerprint: "chrome"},
			},
		},
		{
			ID: 3, Type: ProtocolHysteria, Name: "JP-Hy2", Host: "jp.example.net", Port: 20500, Ports: "20000-21000",
			Password: user.UUID, Rate: 1.0,
			ProtocolSettings: &model.ProtocolSettings{
				Version: intPtr(2), HopInterval: intPtr(30),
				TLS:          &model.TLSSettings{ServerName: strPtr("jp.example.net")},
				Bandwidth:    &model.HysteriaBandwidth{Up: intPtr(50), Down: intPtr(200)},
				HysteriaObfs: &model.HysteriaObfs{Open: true, Type: "salamander", Password: strPtr("salamander-pw")},
			},
		},
		{
			ID: 4, Type: ProtocolTrojan, Name: "DE-Trojan", Host: "de.example.net", Port: 443,
			Password: user.UUID, Rate: 1.0,
			ProtocolSettings: &model.ProtocolSettings{
				TLSMode: intPtr(1), Network: strPtr("ws"),
				NetworkSettings: model.JSONMap{"path": "/tr", "host": "de.example.net"},
				TLSSettings:     &model.TLSSettings{ServerName: strPtr("de.example.net")},
			},
		},
		{
			ID: 5, Type: ProtocolAnyTLS, Name: "SG-AnyTLS", Host: "sg.example.net", Port: 443,
			Password: user.UUID, Rate: 1.0,
			ProtocolSettings: &model.ProtocolSettings{
				TLS: &model.TLSSettings{ServerName: strPtr("sg.example.net")},
			},
		},
	}

	forbiddenLeaks := []string{"xboard", "v2board", "yabox"}
	assertNoLeaks := func(t *testing.T, label string, res *SubResponse) {
		t.Helper()
		lowerBody := strings.ToLower(string(res.Body))
		// Also decode base64 payloads so encoded leaks cannot hide!
		if dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(res.Body))); err == nil {
			lowerBody += "\n" + strings.ToLower(string(dec))
		}
		for _, leak := range forbiddenLeaks {
			if strings.Contains(lowerBody, leak) {
				t.Errorf("%s body leaked forbidden identifier %q:\n%s", label, leak, string(res.Body))
			}
			for hk, hv := range res.Headers {
				if strings.Contains(strings.ToLower(hk+":"+hv), leak) {
					t.Errorf("%s header %s=%q leaked forbidden identifier %q", label, hk, hv, leak)
				}
			}
		}
	}

	// 1. ClashMeta YAML
	resMeta, err := engine.Render(context.Background(), SubRequest{
		User: user, Nodes: nodes, UserAgent: "ClashMeta/1.19.12", RequestHost: "feed.example.net",
	})
	if err != nil {
		t.Fatalf("ClashMeta render failed: %v", err)
	}
	assertNoLeaks(t, "ClashMeta", resMeta)
	if !strings.Contains(resMeta.Headers["Content-Disposition"], "Profile") {
		t.Fatalf("expected neutral Profile in Content-Disposition, got %q", resMeta.Headers["Content-Disposition"])
	}
	var metaYAML map[string]any
	if err := yaml.Unmarshal(resMeta.Body, &metaYAML); err != nil {
		t.Fatalf("invalid ClashMeta YAML: %v", err)
	}
	if proxies, ok := metaYAML["proxies"].([]any); !ok || len(proxies) < 5 {
		t.Fatalf("expected >=5 proxies in ClashMeta output, got %d", len(proxies))
	}

	// 2. SingBox across 1.10, 1.11, 1.12, 1.13 including VLESS h2 & version adaptation!
	for _, ver := range []string{"1.10.5", "1.11.4", "1.12.0", "1.13.0"} {
		resSB, err := engine.Render(context.Background(), SubRequest{
			User: user, Nodes: nodes, UserAgent: "sing-box/" + ver,
		})
		if err != nil {
			t.Fatalf("SingBox %s render failed: %v", ver, err)
		}
		assertNoLeaks(t, "SingBox-"+ver, resSB)
		var doc map[string]any
		if err := json.Unmarshal(resSB.Body, &doc); err != nil {
			t.Fatalf("invalid SingBox %s JSON: %v", ver, err)
		}

		// Confirm VLESS h2 outbound is present with transport.type == "http"
		foundVLESSH2 := false
		foundHy2Ports := false
		hasLegacyDNSOut := false
		for _, item := range doc["outbounds"].([]any) {
			m := item.(map[string]any)
			if m["type"] == "vless" && m["tag"] == "US-VLESS-H2" {
				if tr, ok := m["transport"].(map[string]any); ok && tr["type"] == "http" {
					foundVLESSH2 = true
				}
			}
			if m["type"] == "hysteria2" && m["tag"] == "JP-Hy2" {
				if sp, ok := m["server_ports"].([]any); ok && len(sp) > 0 && sp[0] == "20000:21000" {
					foundHy2Ports = true
				}
			}
			if m["type"] == "dns" {
				hasLegacyDNSOut = true
			}
		}
		if !foundVLESSH2 {
			t.Errorf("SingBox %s missing VLESS h2 outbound with http transport", ver)
		}
		if CompareSemver(ver, "1.11.0") >= 0 && !foundHy2Ports {
			t.Errorf("SingBox %s expected Hysteria2 server_ports 20000:21000", ver)
		}
		if CompareSemver(ver, "1.11.0") < 0 && !hasLegacyDNSOut {
			t.Errorf("SingBox %s expected legacy dns-out outbound", ver)
		}
		if CompareSemver(ver, "1.13.0") >= 0 && hasLegacyDNSOut {
			t.Errorf("SingBox %s must not include deprecated dns outbound", ver)
		}

		dnsServers := doc["dns"].(map[string]any)["servers"].([]any)
		firstDNS := dnsServers[0].(map[string]any)
		if CompareSemver(ver, "1.12.0") < 0 {
			if _, ok := firstDNS["address"]; !ok {
				t.Errorf("SingBox %s expected legacy dns address field, got %#v", ver, firstDNS)
			}
		} else {
			if _, ok := firstDNS["server"]; !ok {
				t.Errorf("SingBox %s expected modern dns server field, got %#v", ver, firstDNS)
			}
		}
	}

	// 3. Remaining clients: General/Base64, Shadowrocket, Surge, Surfboard, Loon, QuantumultX, Clash, Stash, Shadowsocks SIP008
	clientFlags := []string{
		"v2rayN/6.40",
		"Shadowrocket/2.2",
		"Surge/5.0",
		"Surfboard/2.20",
		"Loon/3.2",
		"Quantumult%20X/1.4",
		"Clash/1.18",
		"Stash/2.5",
		"Shadowsocks/1.0",
	}
	for _, ua := range clientFlags {
		res, err := engine.Render(context.Background(), SubRequest{
			User: user, Nodes: nodes, UserAgent: ua,
			RequestURL: "https://feed.example.net/feed/" + user.Token, RequestHost: "feed.example.net",
		})
		if err != nil {
			t.Fatalf("render %s failed: %v", ua, err)
		}
		if len(res.Body) == 0 {
			t.Fatalf("render %s returned empty body", ua)
		}
		assertNoLeaks(t, ua, res)
	}
}
