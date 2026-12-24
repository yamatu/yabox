package model_test

import (
	"encoding/json"
	"testing"

	"yabox/internal/model"
)

func TestAll11ProtocolSettingsRoundTrip(t *testing.T) {
	samples := map[string]string{
		model.ProtocolShadowsocks: `{"cipher":"2022-blake3-aes-128-gcm","obfs":"http","obfs_settings":{"host":"a.com","path":"/"},"plugin":"obfs-local","plugin_opts":"obfs=http"}`,
		model.ProtocolVMess:       `{"tls":1,"network":"ws","network_settings":{"path":"/ws"},"tls_settings":{"server_name":"vm.example.com","allow_insecure":false},"multiplex":{"enabled":true,"protocol":"yamux","brutal":{"enabled":true,"up_mbps":100,"down_mbps":200}},"utls":{"enabled":true,"fingerprint":"chrome"}}`,
		model.ProtocolVLESS:       `{"tls":2,"flow":"xtls-rprx-vision","encryption":{"enabled":true,"encryption":"mlkem768","decryption":"mlkem768"},"network":"tcp","reality_settings":{"server_name":"www.apple.com","server_port":"443","public_key":"pub","private_key":"priv","short_id":"a1b2","allow_insecure":false},"utls":{"enabled":true,"fingerprint":"random"}}`,
		model.ProtocolTrojan:      `{"tls":1,"network":"grpc","network_settings":{"serviceName":"tr"},"tls_settings":{"server_name":"tr.example.com","allow_insecure":true}}`,
		model.ProtocolHysteria:    `{"version":2,"bandwidth":{"up":100,"down":200},"obfs":{"open":true,"type":"salamander","password":"pw"},"tls":{"server_name":"hy.example.com","allow_insecure":false,"ech":{"enabled":true,"config":"cfg"}},"hop_interval":30}`,
		model.ProtocolTUIC:        `{"version":5,"congestion_control":"bbr","alpn":["h3"],"udp_relay_mode":"native","tls":{"server_name":"tuic.example.com","allow_insecure":false}}`,
		model.ProtocolAnyTLS:      `{"padding_scheme":["stop=8","0=30-30"],"tls":{"server_name":"any.example.com","allow_insecure":false}}`,
		model.ProtocolSocks:       `{"tls":1,"tls_settings":{"server_name":"socks.example.com","allow_insecure":false}}`,
		model.ProtocolNaive:       `{"tls":1,"tls_settings":{"server_name":"naive.example.com","allow_insecure":false}}`,
		model.ProtocolHTTP:        `{"tls":0,"tls_settings":{"server_name":"http.example.com","allow_insecure":false}}`,
		model.ProtocolMieru:       `{"transport":"TCP","traffic_pattern":"default","multiplex":{"enabled":true,"protocol":"smux","padding":true}}`,
	}

	if len(samples) != len(model.ValidServerTypes) {
		t.Fatalf("expected %d protocols, tested %d", len(model.ValidServerTypes), len(samples))
	}

	for proto, raw := range samples {
		if !model.IsValidServerType(proto) {
			t.Fatalf("protocol %q should be valid", proto)
		}
		var ps model.ProtocolSettings
		if err := json.Unmarshal([]byte(raw), &ps); err != nil {
			t.Fatalf("%s unmarshal failed: %v", proto, err)
		}
		out, err := json.Marshal(ps)
		if err != nil {
			t.Fatalf("%s marshal failed: %v", proto, err)
		}
		var ps2 model.ProtocolSettings
		if err := json.Unmarshal(out, &ps2); err != nil {
			t.Fatalf("%s re-unmarshal failed: %v", proto, err)
		}

		// Protocol-specific structural assertions
		switch proto {
		case model.ProtocolShadowsocks:
			if ps2.Obfs == nil || *ps2.Obfs != "http" || ps2.HysteriaObfs != nil {
				t.Fatalf("shadowsocks polymorphic obfs failed: %+v", ps2)
			}
		case model.ProtocolHysteria:
			if ps2.HysteriaObfs == nil || !ps2.HysteriaObfs.Open || ps2.TLS == nil || ps2.TLSMode != nil {
				t.Fatalf("hysteria polymorphic tls/obfs failed: %+v", ps2)
			}
		case model.ProtocolVLESS:
			if ps2.TLSModeInt() != 2 || ps2.RealitySettings == nil || ps2.Encryption == nil || !ps2.Encryption.Enabled {
				t.Fatalf("vless reality/encryption failed: %+v", ps2)
			}
		case model.ProtocolAnyTLS:
			if len(ps2.PaddingScheme) != 2 || ps2.TLS == nil {
				t.Fatalf("anytls round-trip failed: %+v", ps2)
			}
		}
	}

	if model.NormalizeServerType("v2ray") != model.ProtocolVMess || model.NormalizeServerType("hysteria2") != model.ProtocolHysteria {
		t.Fatal("protocol alias normalization failed")
	}
}

func TestProtocolSettingsFrontendCompatibility(t *testing.T) {
	// 1. VLESS Reality payload matching frontend NodeEditorDrawer:
	//    numeric server_port (443), reality_settings.fingerprint ("chrome"), nested tls_settings.utls
	vlessPayload := `{
		"tls": 2,
		"tls_settings": {
			"server_name": "example.com",
			"allow_insecure": false,
			"utls": {"enabled": true, "fingerprint": "firefox"}
		},
		"reality_settings": {
			"server_name": "www.apple.com",
			"server_port": 443,
			"fingerprint": "chrome",
			"public_key": "pub123",
			"private_key": "priv456",
			"short_id": "abcd"
		},
		"network": "tcp",
		"flow": "xtls-rprx-vision"
	}`
	var ps model.ProtocolSettings
	if err := json.Unmarshal([]byte(vlessPayload), &ps); err != nil {
		t.Fatalf("unmarshal frontend VLESS Reality payload failed: %v", err)
	}
	if ps.RealitySettings == nil || ps.RealitySettings.ServerPort == nil || *ps.RealitySettings.ServerPort != "443" {
		t.Fatalf("expected RealitySettings.ServerPort == \"443\", got %+v", ps.RealitySettings)
	}
	if ps.RealitySettings.Fingerprint == nil || *ps.RealitySettings.Fingerprint != "chrome" {
		t.Fatalf("expected RealitySettings.Fingerprint == \"chrome\", got %+v", ps.RealitySettings)
	}
	if ps.TLSSettings == nil || ps.TLSSettings.UTLS == nil || !ps.TLSSettings.UTLS.Enabled || ps.TLSSettings.UTLS.Fingerprint != "firefox" {
		t.Fatalf("expected TLSSettings.UTLS preserved, got %+v", ps.TLSSettings)
	}
	if ps.UTLS == nil || !ps.UTLS.Enabled || ps.UTLS.Fingerprint != "firefox" {
		t.Fatalf("expected nested tls_settings.utls mirrored to top-level UTLS, got %+v", ps.UTLS)
	}

	// Verify round-trip preserves fingerprint and tls_settings.utls
	encoded, err := json.Marshal(ps)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var psRound model.ProtocolSettings
	if err := json.Unmarshal(encoded, &psRound); err != nil {
		t.Fatalf("re-unmarshal failed: %v", err)
	}
	if psRound.RealitySettings.Fingerprint == nil || *psRound.RealitySettings.Fingerprint != "chrome" {
		t.Fatalf("fingerprint lost on round-trip: %+v", psRound.RealitySettings)
	}

	// 2. Hysteria payload with single-string alpn ("h3") vs TUIC array alpn (["h3", "h2"])
	hyPayload := `{"version":2,"alpn":"h3","obfs":{"open":false,"type":"salamander","password":""},"tls":{"allow_insecure":false}}`
	var hyPS model.ProtocolSettings
	if err := json.Unmarshal([]byte(hyPayload), &hyPS); err != nil {
		t.Fatalf("unmarshal hysteria string alpn failed: %v", err)
	}
	if len(hyPS.ALPN) != 1 || hyPS.ALPN[0] != "h3" {
		t.Fatalf("expected ALPN=[\"h3\"], got %+v", hyPS.ALPN)
	}

	// 3. CertConfig polymorphic dns_env (string vs map)
	var cc model.CertConfig
	if err := json.Unmarshal([]byte(`{"cert_mode":"dns","dns_env":"CF_API_KEY=secret\nCF_EMAIL=a@b.com"}`), &cc); err != nil {
		t.Fatalf("unmarshal CertConfig string dns_env failed: %v", err)
	}
	if cc.DNSEnv["CF_API_KEY"] != "secret" || cc.DNSEnv["CF_EMAIL"] != "a@b.com" {
		t.Fatalf("unexpected CertConfig.DNSEnv: %+v", cc.DNSEnv)
	}
}

func TestFlexibleTimeAndUserHelpers(t *testing.T) {
	// Default DBLocation is Asia/Shanghai (UTC+8) matching upstream Xboard.
	if model.DBLocation().String() != model.DefaultDBTimezone {
		t.Fatalf("default DBLocation = %q, want %q", model.DBLocation().String(), model.DefaultDBTimezone)
	}

	var ft model.FlexibleTime
	// 2026-04-18 12:30:45 UTC == 2026-04-18 20:30:45 Asia/Shanghai == Unix 1776515445
	for _, sample := range []any{
		"2026-04-18 20:30:45",
		"2026-04-18T12:30:45Z",
		int64(1776515445),
		[]byte("2026-04-18 12:30:45+00:00"),
		[]byte("2026-04-18 20:30:45+08:00"),
	} {
		if err := ft.Scan(sample); err != nil {
			t.Fatalf("FlexibleTime.Scan(%v) failed: %v", sample, err)
		}
		if ft.Unix() != 1776515445 {
			t.Fatalf("FlexibleTime.Scan(%v).Unix() = %d, want 1776515445", sample, ft.Unix())
		}
	}

	// Verify Value() writes naive wall-clock string in DBLocation (Asia/Shanghai).
	val, err := ft.Value()
	if err != nil {
		t.Fatalf("FlexibleTime.Value() failed: %v", err)
	}
	if s, ok := val.(string); !ok || s != "2026-04-18 20:30:45" {
		t.Fatalf("FlexibleTime.Value() = %#v, want \"2026-04-18 20:30:45\"", val)
	}

	planID := int64(3)
	future := int64(2000000000)
	resetAt := int64(1000)
	u := model.User{
		PlanID:         &planID,
		ExpiredAt:      &future,
		TransferEnable: 1000,
		U:              200,
		D:              300,
		NextResetAt:    &resetAt,
	}
	if !u.IsActive(1500) || !u.IsAvailable(1500) || !u.ShouldResetTraffic(1500) || u.RemainingTraffic() != 500 {
		t.Fatalf("unexpected User helper results for %+v", u)
	}
	u.Banned = true
	if u.IsActive(1500) {
		t.Fatal("banned user must not be active")
	}
}
