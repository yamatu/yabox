package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"yabox/internal/config"
	"yabox/internal/migrate"
	"yabox/internal/model"
	"yabox/internal/protocol"
)

// v2bxCompatibleConfig mirrors the exact JSON struct tags used by unmodified V2bX
// (api/panel/node.go) so any schema drift is caught immediately in unit tests.
type v2bxTestRoute struct {
	ID          int    `json:"id"`
	Match       any    `json:"match"`
	Action      string `json:"action"`
	ActionValue string `json:"action_value"`
}

type v2bxTestBaseConfig struct {
	PushInterval any `json:"push_interval"`
	PullInterval any `json:"pull_interval"`
}

type v2bxTestECH struct {
	Enabled         bool   `json:"enabled"`
	Config          string `json:"config"`
	ConfigList      string `json:"config_list"`
	QueryServerName string `json:"query_server_name"`
	PrivateKey      string `json:"private_key"`
	ServerKeys      string `json:"server_keys"`
}

type v2bxTestTLSSettings struct {
	ServerName string      `json:"server_name"`
	Dest       string      `json:"dest"`
	ServerPort string      `json:"server_port"`
	ShortID    string      `json:"short_id"`
	PrivateKey string      `json:"private_key"`
	Xver       uint64      `json:"xver,string"`
	ECH        v2bxTestECH `json:"ech"`
}

type v2bxTestNodeResponse struct {
	Protocol              string              `json:"protocol"`
	Host                  string              `json:"host"`
	ServerPort            int                 `json:"server_port"`
	ServerName            string              `json:"server_name"`
	TLS                   int                 `json:"tls"`
	TLSSettings           v2bxTestTLSSettings `json:"tls_settings"`
	Network               string              `json:"network"`
	NetworkSettings       json.RawMessage     `json:"network_settings"`
	NetworkSettingsCamel  json.RawMessage     `json:"networkSettings"`
	Flow                  string              `json:"flow"`
	Encryption            string              `json:"encryption"`
	Decryption            string              `json:"decryption"`
	Cipher                string              `json:"cipher"`
	ServerKey             string              `json:"server_key"`
	UpMbps                int                 `json:"up_mbps"`
	DownMbps              int                 `json:"down_mbps"`
	Obfs                  string              `json:"obfs"`
	ObfsPassword          string              `json:"obfs-password"`
	IgnoreClientBandwidth bool                `json:"ignore_client_bandwidth"`
	CongestionControl     string              `json:"congestion_control"`
	ZeroRTTHandshake      bool                `json:"zero_rtt_handshake"`
	PaddingScheme         json.RawMessage     `json:"padding_scheme"`
	Routes                []v2bxTestRoute     `json:"routes"`
	BaseConfig            *v2bxTestBaseConfig `json:"base_config"`
}

func TestV2bXStealthPrefixedRoutesAndZeroFOFALeaks(t *testing.T) {
	env := setupTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.NodePrefix = "/nd8"
		cfg.LegacyBridge.NodeBridge.Enabled = false
	})

	// Baseline unknown path 404 for byte-for-byte stealth parity checks.
	baseline := httptest.NewRecorder()
	env.router.ServeHTTP(baseline, httptest.NewRequest(http.MethodGet, "/nonexistent-random-probe", nil))
	if baseline.Code != http.StatusNotFound {
		t.Fatalf("expected 404 baseline, got %d", baseline.Code)
	}

	const validToken = "edge-secret-token-123"

	// 1. ALL unauthenticated / wrong-token / root-path probes MUST return byte-for-byte neutral 404.
	stealthProbes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/nd8/api/v1/server/UniProxy/config"},
		{http.MethodGet, "/nd8/api/v1/server/UniProxy/config?token=wrong&node_id=1&node_type=shadowsocks"},
		{http.MethodGet, "/nd8/api/v1/server/UniProxy/config?token=" + validToken + "&node_id=999&node_type=shadowsocks"},
		{http.MethodGet, "/nd8/api/v1/server/UniProxy/config?token=" + validToken + "&node_id=1&node_type=vless"},
		{http.MethodGet, "/nd8/api/v1/server/UniProxy/user"},
		{http.MethodPost, "/nd8/api/v1/server/UniProxy/push"},
		{http.MethodPost, "/nd8/api/v1/server/UniProxy/alive"},
		{http.MethodGet, "/nd8/api/v1/server/UniProxy/alivelist"},
		{http.MethodPost, "/nd8/api/v1/server/UniProxy/status"},
		{http.MethodGet, "/nd8/api/v2/server/config"},
		{http.MethodPost, "/nd8/api/v2/server/report"},
		{http.MethodGet, "/nd8/ws"},
		// Root legacy paths MUST remain 404 even with a valid token when LegacyBridge is disabled!
		{http.MethodGet, "/api/v1/server/UniProxy/config?token=" + validToken + "&node_id=1&node_type=shadowsocks"},
		{http.MethodGet, "/api/v1/server/UniProxy/user?token=" + validToken + "&node_id=1&node_type=shadowsocks"},
		{http.MethodPost, "/api/v1/server/UniProxy/push?token=" + validToken + "&node_id=1&node_type=shadowsocks"},
		{http.MethodGet, "/api/v2/server/config?token=" + validToken + "&node_id=1"},
		{http.MethodGet, "/ws?token=" + validToken + "&node_id=1"},
	}

	for _, tc := range stealthProbes {
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s: expected 404, got %d body=%q", tc.method, tc.path, w.Code, w.Body.String())
		}
		if w.Body.String() != baseline.Body.String() {
			t.Errorf("%s %s: 404 body diverged from neutral baseline (fingerprint leak!)", tc.method, tc.path)
		}
	}

	// 2. Authenticated V2bX UniProxy V1 lifecycle under stealth /nd8 prefix.
	qs := fmt.Sprintf("?node_id=%d&node_type=shadowsocks&token=%s", env.node.ID, validToken)

	// GET /config + ETag -> 304 Not Modified
	wCfg := httptest.NewRecorder()
	env.router.ServeHTTP(wCfg, httptest.NewRequest(http.MethodGet, "/nd8/api/v1/server/UniProxy/config"+qs, nil))
	if wCfg.Code != http.StatusOK {
		t.Fatalf("GET /nd8/.../config: expected 200, got %d body=%q", wCfg.Code, wCfg.Body.String())
	}
	cfgETag := wCfg.Header().Get("ETag")
	if cfgETag == "" {
		t.Fatalf("GET /nd8/.../config: missing ETag")
	}
	reqCfg304 := httptest.NewRequest(http.MethodGet, "/nd8/api/v1/server/UniProxy/config"+qs, nil)
	reqCfg304.Header.Set("If-None-Match", cfgETag)
	wCfg304 := httptest.NewRecorder()
	env.router.ServeHTTP(wCfg304, reqCfg304)
	if wCfg304.Code != http.StatusNotModified {
		t.Fatalf("GET /nd8/.../config with matching ETag: expected 304, got %d", wCfg304.Code)
	}

	// GET /user + ETag -> 304 Not Modified
	wUser := httptest.NewRecorder()
	env.router.ServeHTTP(wUser, httptest.NewRequest(http.MethodGet, "/nd8/api/v1/server/UniProxy/user"+qs, nil))
	if wUser.Code != http.StatusOK {
		t.Fatalf("GET /nd8/.../user: expected 200, got %d", wUser.Code)
	}
	var userList struct {
		Users []struct {
			ID          int    `json:"id"`
			UUID        string `json:"uuid"`
			SpeedLimit  int    `json:"speed_limit"`
			DeviceLimit int    `json:"device_limit"`
		} `json:"users"`
	}
	if err := json.Unmarshal(wUser.Body.Bytes(), &userList); err != nil {
		t.Fatalf("unmarshal /user into V2bX struct failed: %v", err)
	}
	if len(userList.Users) != 1 || userList.Users[0].UUID != env.user.UUID || userList.Users[0].DeviceLimit != 2 {
		t.Fatalf("unexpected /user payload: %+v", userList.Users)
	}
	reqUser304 := httptest.NewRequest(http.MethodGet, "/nd8/api/v1/server/UniProxy/user"+qs, nil)
	reqUser304.Header.Set("If-None-Match", wUser.Header().Get("ETag"))
	wUser304 := httptest.NewRecorder()
	env.router.ServeHTTP(wUser304, reqUser304)
	if wUser304.Code != http.StatusNotModified {
		t.Fatalf("GET /nd8/.../user with matching ETag: expected 304, got %d", wUser304.Code)
	}

	// POST /push with positive bytes for user 1 AND zero-traffic [0, 0] online user 99
	// -> RecordNodePush records online_count=2 while TrafficRecorder enqueues only positive user 1!
	pushPayload := fmt.Sprintf(`{"%d":[1024,2048],"99":[0,0]}`, env.user.ID)
	wPush := httptest.NewRecorder()
	env.router.ServeHTTP(wPush, httptest.NewRequest(http.MethodPost, "/nd8/api/v1/server/UniProxy/push"+qs, strings.NewReader(pushPayload)))
	if wPush.Code != http.StatusOK || !strings.Contains(wPush.Body.String(), `"data":true`) {
		t.Fatalf("POST /nd8/.../push failed: %d %s", wPush.Code, wPush.Body.String())
	}
	env.traffic.mu.Lock()
	if len(env.traffic.records) != 1 || len(env.traffic.records[0].Deltas) != 1 || env.traffic.records[0].Deltas[env.user.ID] != [2]int64{1024, 2048} {
		t.Fatalf("unexpected traffic enqueue: %+v", env.traffic.records)
	}
	env.traffic.mu.Unlock()
	stAfterPush := env.serverSvc.GetNodeStatus(context.Background(), env.node.ID)
	if stAfterPush.OnlineCount != 2 {
		t.Fatalf("expected node online_count=2 (including [0,0] online user), got %d", stAfterPush.OnlineCount)
	}

	// POST /alive (with IPs) -> GET /alivelist -> POST /alive (explicit offline clear {"uid":[]})
	alivePayload := fmt.Sprintf(`{"%d":["198.51.100.1","203.0.113.2"]}`, env.user.ID)
	wAlive := httptest.NewRecorder()
	env.router.ServeHTTP(wAlive, httptest.NewRequest(http.MethodPost, "/nd8/api/v1/server/UniProxy/alive"+qs, strings.NewReader(alivePayload)))
	if wAlive.Code != http.StatusOK {
		t.Fatalf("POST /nd8/.../alive failed: %d %s", wAlive.Code, wAlive.Body.String())
	}
	wAliveList := httptest.NewRecorder()
	env.router.ServeHTTP(wAliveList, httptest.NewRequest(http.MethodGet, "/nd8/api/v1/server/UniProxy/alivelist"+qs, nil))
	if wAliveList.Code != http.StatusOK {
		t.Fatalf("GET /nd8/.../alivelist failed: %d", wAliveList.Code)
	}
	var aliveResp struct {
		Alive map[string]int `json:"alive"`
	}
	if err := json.Unmarshal(wAliveList.Body.Bytes(), &aliveResp); err != nil {
		t.Fatalf("unmarshal /alivelist: %v", err)
	}
	if aliveResp.Alive[strconv.FormatInt(env.user.ID, 10)] != 2 {
		t.Fatalf("expected alive count 2, got %+v", aliveResp.Alive)
	}

	// Explicit empty-list offline transition (V2bX trackOnlineTransition)
	clearPayload := fmt.Sprintf(`{"%d":[]}`, env.user.ID)
	wClear := httptest.NewRecorder()
	env.router.ServeHTTP(wClear, httptest.NewRequest(http.MethodPost, "/nd8/api/v1/server/UniProxy/alive"+qs, strings.NewReader(clearPayload)))
	if wClear.Code != http.StatusOK {
		t.Fatalf("POST /nd8/.../alive clear failed: %d", wClear.Code)
	}
	wAliveList2 := httptest.NewRecorder()
	env.router.ServeHTTP(wAliveList2, httptest.NewRequest(http.MethodGet, "/nd8/api/v1/server/UniProxy/alivelist"+qs, nil))
	if strings.Contains(wAliveList2.Body.String(), fmt.Sprintf(`"%d":`, env.user.ID)) {
		t.Fatalf("expected user %d cleared from /alivelist, got %s", env.user.ID, wAliveList2.Body.String())
	}

	// POST /status (exact V2bX NodeStatus payload)
	statusBody := `{"cpu":18.4,"mem":{"total":8589934592,"used":2147483648},"swap":{"total":2147483648,"used":0},"disk":{"total":53687091200,"used":10737418240}}`
	wStatus := httptest.NewRecorder()
	env.router.ServeHTTP(wStatus, httptest.NewRequest(http.MethodPost, "/nd8/api/v1/server/UniProxy/status"+qs, strings.NewReader(statusBody)))
	if wStatus.Code != http.StatusOK || !strings.Contains(wStatus.Body.String(), `"data":true`) {
		t.Fatalf("POST /nd8/.../status failed: %d %s", wStatus.Code, wStatus.Body.String())
	}
	stAfterStatus := env.serverSvc.GetNodeStatus(context.Background(), env.node.ID)
	if !stAfterStatus.IsOnline || stAfterStatus.Load == nil || stAfterStatus.Load["cpu"] != 18.4 {
		t.Fatalf("expected live online status & cpu=18.4, got %+v", stAfterStatus)
	}

	// 3. Also verify V2bX fallback V2 endpoints under /nd8/api/v2/server/*
	wV2Report := httptest.NewRecorder()
	env.router.ServeHTTP(wV2Report, httptest.NewRequest(
		http.MethodPost,
		"/nd8/api/v2/server/report"+qs,
		bytes.NewBufferString(fmt.Sprintf(`{"alive":{"%d":["198.51.100.77"]}}`, env.user.ID)),
	))
	if wV2Report.Code != http.StatusOK {
		t.Fatalf("POST /nd8/api/v2/server/report failed: %d %s", wV2Report.Code, wV2Report.Body.String())
	}
	wV2HS := httptest.NewRecorder()
	env.router.ServeHTTP(wV2HS, httptest.NewRequest(http.MethodGet, "/nd8/api/v2/server/handshake"+qs, nil))
	if wV2HS.Code != http.StatusOK || !strings.Contains(wV2HS.Body.String(), "/nd8/stream") {
		t.Fatalf("GET /nd8/api/v2/server/handshake failed: %d %s", wV2HS.Code, wV2HS.Body.String())
	}
}

func TestV2bXProtocolConfigParityAllSupportedProtocols(t *testing.T) {
	env := setupTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.NodePrefix = "/nd8"
	})
	ctx := context.Background()

	strPtr := func(s string) *string { return &s }
	intPtr := func(i int) *int { return &i }
	boolPtr := func(b bool) *bool { return &b }

	// Seed a route with nil Match (must serialize as [] never null) and an empty-match dns route (must be skipped).
	rBlock, err := env.serverSvc.SaveRoute(ctx, &model.ServerRoute{
		Remarks: "Block Ads",
		Match:   model.StringSlice{"ads.example.com", "protocol:bittorrent"},
		Action:  "block",
	})
	if err != nil {
		t.Fatalf("SaveRoute block: %v", err)
	}
	rNilMatch, err := env.serverSvc.SaveRoute(ctx, &model.ServerRoute{
		Remarks: "Empty Block",
		Match:   model.StringSlice{},
		Action:  "block",
	})
	if err != nil {
		t.Fatalf("SaveRoute empty block: %v", err)
	}
	rEmptyDNS, err := env.serverSvc.SaveRoute(ctx, &model.ServerRoute{
		Remarks: "Empty DNS",
		Match:   model.StringSlice{},
		Action:  "dns",
	})
	if err != nil {
		t.Fatalf("SaveRoute empty dns: %v", err)
	}

	// Also verify direct BuildNodeConfig nil-match guard (for migrated DBs where match could be nil).
	directCfg := protocol.BuildNodeConfig(&model.Server{Type: model.ProtocolVMess, ServerPort: 443}, protocol.BuildNodeConfigOptions{
		Routes: []model.ServerRoute{
			{ID: 1, Match: nil, Action: "block"},
			{ID: 2, Match: nil, Action: "dns"},
		},
	})
	directBytes, _ := json.Marshal(directCfg)
	if strings.Contains(string(directBytes), `"match":null`) {
		t.Fatalf("BuildNodeConfig emitted null match (would panic V2bX): %s", string(directBytes))
	}
	var directParsed v2bxTestNodeResponse
	if err := json.Unmarshal(directBytes, &directParsed); err != nil || len(directParsed.Routes) != 1 || directParsed.Routes[0].Match == nil {
		t.Fatalf("expected 1 non-nil route after skipping empty dns, got %+v (err=%v)", directParsed.Routes, err)
	}

	routeIDs := model.Int64Slice{rBlock.ID, rNilMatch.ID, rEmptyDNS.ID}
	ts := model.NewFlexibleTime(time.Unix(1700000000, 0).UTC())

	cases := []struct {
		name      string
		queryType string // exact NodeType V2bX sends in query string
		server    model.Server
		check     func(t *testing.T, raw []byte, parsed v2bxTestNodeResponse)
	}{
		{
			name:      "shadowsocks-2022-aes128",
			queryType: "shadowsocks",
			server: model.Server{
				Type: model.ProtocolShadowsocks, Name: "ss2022", Host: "ss.example.com", ServerPort: 8388,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs, CreatedAt: &ts,
				ProtocolSettings: &model.ProtocolSettings{Cipher: strPtr("2022-blake3-aes-128-gcm")},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.Cipher != "2022-blake3-aes-128-gcm" || p.ServerKey == "" {
					t.Fatalf("ss2022 missing cipher/server_key: %+v", p)
				}
				if strings.Contains(string(raw), `"networkSettings":null`) {
					t.Fatalf("must not emit null networkSettings: %s", string(raw))
				}
			},
		},
		{
			name:      "vmess-default-tcp-no-null-netsettings-alias-v2ray",
			queryType: "v2ray",
			server: model.Server{
				Type: model.ProtocolVMess, Name: "vmess", Host: "vm.example.com", ServerPort: 10086,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					TLSMode: intPtr(1),
					TLSSettings: &model.TLSSettings{
						ServerName: strPtr("vm.example.com"),
						ECH: &model.ECHSettings{
							Enabled: true,
							Config:  strPtr("ECH_CFG_B64"),
							Key:     strPtr("ECH_SERVER_KEY_B64"),
						},
					},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.Network != "tcp" {
					t.Fatalf("vmess with omitted network must default to tcp, got %q", p.Network)
				}
				if len(p.NetworkSettings) != 0 || len(p.NetworkSettingsCamel) != 0 {
					t.Fatalf("empty network_settings must be omitted (not null), got %s / %s", p.NetworkSettings, p.NetworkSettingsCamel)
				}
				if !p.TLSSettings.ECH.Enabled || p.TLSSettings.ECH.ServerKeys != "ECH_SERVER_KEY_B64" || p.TLSSettings.ECH.PrivateKey != "ECH_SERVER_KEY_B64" || p.TLSSettings.ECH.ConfigList != "ECH_CFG_B64" {
					t.Fatalf("vmess ECH aliases missing for V2bX: %+v", p.TLSSettings.ECH)
				}
			},
		},
		{
			name:      "vless-xhttp-reality-encryption-xver",
			queryType: "vless",
			server: model.Server{
				Type: model.ProtocolVLESS, Name: "vless-xhttp", Host: "vl.example.com", ServerPort: 443,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					TLSMode:         intPtr(2),
					Network:         strPtr("xhttp"),
					NetworkSettings: model.JSONMap{"path": "/xh", "mode": "auto"},
					Flow:            strPtr("xtls-rprx-vision"),
					Encryption: &model.VLESSEncryptionSettings{
						Enabled:    true,
						Encryption: strPtr("pub-enc-key"),
						Decryption: strPtr("priv-dec-key"),
					},
					RealitySettings: &model.RealitySettings{
						ServerName: strPtr("www.microsoft.com"),
						PrivateKey: strPtr("priv-reality"),
						PublicKey:  strPtr("pub-reality"),
						ShortID:    strPtr("aabbccdd"),
					},
					Extra: map[string]any{"xver": 1, "dest": "www.microsoft.com:443"},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.TLS != 2 || p.Network != "xhttp" || p.Encryption != "pub-enc-key" || p.Decryption != "priv-dec-key" {
					t.Fatalf("vless xhttp/encryption mismatch: %+v", p)
				}
				if p.TLSSettings.ServerPort != "443" || p.TLSSettings.Xver != 1 || p.TLSSettings.Dest != "www.microsoft.com:443" {
					t.Fatalf("vless reality defaults/xver mismatch: %+v", p.TLSSettings)
				}
				if len(p.NetworkSettings) == 0 || len(p.NetworkSettingsCamel) == 0 {
					t.Fatalf("expected both network_settings and networkSettings when populated")
				}
			},
		},
		{
			name:      "trojan-grpc-tls",
			queryType: "trojan",
			server: model.Server{
				Type: model.ProtocolTrojan, Name: "trojan", Host: "tr.example.com", ServerPort: 443,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					TLSMode:         intPtr(1),
					Network:         strPtr("grpc"),
					NetworkSettings: model.JSONMap{"serviceName": "trsvc"},
					TLSSettings:     &model.TLSSettings{ServerName: strPtr("tr.example.com")},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.Network != "grpc" || len(p.NetworkSettings) == 0 || len(p.NetworkSettingsCamel) == 0 {
					t.Fatalf("trojan grpc mismatch: %+v", p)
				}
			},
		},
		{
			name:      "hysteria2-alias-obfs-ignore-client-bw",
			queryType: "hysteria2",
			server: model.Server{
				Type: model.ProtocolHysteria, Name: "hy2", Host: "hy2.example.com", ServerPort: 8443,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					Version:      intPtr(2),
					Bandwidth:    &model.HysteriaBandwidth{Up: intPtr(100), Down: intPtr(500)},
					HysteriaObfs: &model.HysteriaObfs{Open: true, Type: "salamander", Password: strPtr("salpw")},
					Extra:        map[string]any{"ignore_client_bandwidth": true},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.Obfs != "salamander" || p.ObfsPassword != "salpw" || p.UpMbps != 100 || p.DownMbps != 500 || !p.IgnoreClientBandwidth {
					t.Fatalf("hy2 mismatch: %+v", p)
				}
			},
		},
		{
			name:      "tuic-v5-zero-rtt",
			queryType: "tuic",
			server: model.Server{
				Type: model.ProtocolTUIC, Name: "tuic", Host: "tuic.example.com", ServerPort: 8444,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					Version:           intPtr(5),
					CongestionControl: strPtr("bbr"),
					Extra:             map[string]any{"zero_rtt_handshake": true},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.CongestionControl != "bbr" || !p.ZeroRTTHandshake {
					t.Fatalf("tuic mismatch: %+v", p)
				}
			},
		},
		{
			name:      "anytls-tls-default-and-padding",
			queryType: "anytls",
			server: model.Server{
				Type: model.ProtocolAnyTLS, Name: "anytls-tls", Host: "at.example.com", ServerPort: 8445,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					TLS: &model.TLSSettings{ServerName: strPtr("at.example.com")},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.TLS != 1 {
					t.Fatalf("anytls MUST emit tls=1 for V2bX sing-box TLS security, got %d", p.TLS)
				}
				var pad []string
				if err := json.Unmarshal(p.PaddingScheme, &pad); err != nil || len(pad) != 9 {
					t.Fatalf("anytls expected 9-line padding_scheme, got %s (err=%v)", p.PaddingScheme, err)
				}
			},
		},
		{
			name:      "anytls-reality",
			queryType: "anytls",
			server: model.Server{
				Type: model.ProtocolAnyTLS, Name: "anytls-real", Host: "atr.example.com", ServerPort: 8446,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					TLSMode: intPtr(2),
					RealitySettings: &model.RealitySettings{
						ServerName: strPtr("www.apple.com"),
						PrivateKey: strPtr("priv-at"),
						ShortID:    strPtr("11223344"),
					},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.TLS != 2 || p.TLSSettings.ServerPort != "443" || p.TLSSettings.PrivateKey != "priv-at" {
					t.Fatalf("anytls reality mismatch: %+v", p)
				}
			},
		},
		{
			name:      "naive-tls-default",
			queryType: "naive",
			server: model.Server{
				Type: model.ProtocolNaive, Name: "naive", Host: "nv.example.com", ServerPort: 8447,
				GroupIDs: model.StringIDSlice{"1"}, RouteIDs: routeIDs,
				ProtocolSettings: &model.ProtocolSettings{
					TLSSettings: &model.TLSSettings{ServerName: strPtr("nv.example.com")},
				},
			},
			check: func(t *testing.T, raw []byte, p v2bxTestNodeResponse) {
				if p.TLS != 1 || p.Network != "" {
					t.Fatalf("naive expected tls=1 and empty network (tcp+udp), got tls=%d network=%q", p.TLS, p.Network)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srvCopy := tc.server
			srvCopy.Enabled = boolPtr(true)
			created, err := env.serverSvc.CreateNode(ctx, &srvCopy)
			if err != nil {
				t.Fatalf("CreateNode(%s): %v", tc.name, err)
			}

			url := fmt.Sprintf("/nd8/api/v1/server/UniProxy/config?node_id=%d&node_type=%s&token=edge-secret-token-123", created.ID, tc.queryType)
			w := httptest.NewRecorder()
			env.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s failed: %d %s", url, w.Code, w.Body.String())
			}

			var parsed v2bxTestNodeResponse
			if err := json.Unmarshal(w.Body.Bytes(), &parsed); err != nil {
				t.Fatalf("V2bX struct unmarshal failed for %s: %v\nraw=%s", tc.name, err, w.Body.String())
			}

			// Verify routes are panic-safe for V2bX (non-nil match array, empty-match dns skipped).
			if len(parsed.Routes) != 2 {
				t.Fatalf("expected 2 routes (empty-match dns skipped), got %d: %+v", len(parsed.Routes), parsed.Routes)
			}
			for _, r := range parsed.Routes {
				if r.Match == nil {
					t.Fatalf("route %d has nil match (would panic V2bX!)", r.ID)
				}
			}
			if parsed.BaseConfig == nil {
				t.Fatalf("expected base_config on HTTP /config response")
			}

			tc.check(t, w.Body.Bytes(), parsed)
		})
	}
}

func TestV2bXNodeGenSchemaCoresCertsAndApiKey(t *testing.T) {
	cfg := config.Default()
	cfg.Routes.NodePrefix = "/nd8"

	intPtr := func(i int) *int { return &i }
	strPtr := func(s string) *string { return &s }

	vlessNode := model.Server{
		ID: 10, Type: protocol.ProtocolVLESS, Name: "VLESS-XHTTP", Host: "vl.example.com", ServerPort: 443,
		ProtocolSettings: &model.ProtocolSettings{TLSMode: intPtr(2), Network: strPtr("xhttp")},
	}
	hy2Node := model.Server{
		ID: 11, Type: protocol.ProtocolHysteria, Name: "Hy2", Host: "hy2.example.com", ServerPort: 8443,
		ProtocolSettings: &model.ProtocolSettings{Version: intPtr(2)},
	}
	machine := &model.ServerMachine{ID: 7, Name: "Host-A", Token: "machine-only-token", IsActive: true}

	// JSON generation with machine + mixed xray/sing nodes
	genJSON, err := migrate.GenerateNodeConfig(migrate.NodeConfigRequest{
		Format:      migrate.NodeFormatV2bX,
		Mode:        migrate.NodeSyncModeNative,
		PanelURL:    "https://panel.example.com",
		ServerToken: "panel-server-token",
		Config:      cfg,
		Machine:     machine,
		Nodes:       []model.Server{vlessNode, hy2Node},
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig v2bx json: %v", err)
	}

	var doc struct {
		Log   struct{ Level string } `json:"Log"`
		Cores []struct {
			Type string `json:"Type"`
		} `json:"Cores"`
		Nodes []struct {
			Name       string `json:"Name"`
			Core       string `json:"Core"`
			ApiHost    string `json:"ApiHost"`
			ApiKey     string `json:"ApiKey"`
			NodeID     int64  `json:"NodeID"`
			NodeType   string `json:"NodeType"`
			CertConfig *struct {
				CertMode   string `json:"CertMode"`
				CertDomain string `json:"CertDomain"`
			} `json:"CertConfig"`
			LimitConfig *struct {
				EnableRealtime bool `json:"EnableRealtime"`
				OnlineTimeout  int  `json:"OnlineTimeout"`
			} `json:"LimitConfig"`
		} `json:"Nodes"`
	}
	if err := json.Unmarshal([]byte(genJSON.Content), &doc); err != nil {
		t.Fatalf("invalid v2bx json: %v\n%s", err, genJSON.Content)
	}
	if len(doc.Cores) != 2 || doc.Cores[0].Type != "xray" || doc.Cores[1].Type != "sing" {
		t.Fatalf("expected [xray, sing] cores for mixed fleet, got %+v", doc.Cores)
	}
	if len(doc.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(doc.Nodes))
	}
	// Stock V2bX MUST receive server_token (NOT machine.Token) as ApiKey!
	if doc.Nodes[0].ApiKey != "panel-server-token" || doc.Nodes[0].ApiHost != "https://panel.example.com/nd8" {
		t.Fatalf("unexpected vless ApiHost/ApiKey: %+v", doc.Nodes[0])
	}
	if doc.Nodes[0].Core != "xray" || doc.Nodes[0].CertConfig == nil || doc.Nodes[0].CertConfig.CertMode != "none" {
		t.Fatalf("expected xray + CertMode=none for VLESS Reality, got %+v", doc.Nodes[0])
	}
	if doc.Nodes[1].Core != "sing" || doc.Nodes[1].NodeType != "hysteria2" || doc.Nodes[1].CertConfig == nil || doc.Nodes[1].CertConfig.CertMode != "self" {
		t.Fatalf("expected sing + hysteria2 + CertMode=self for Hy2 without explicit CertConfig, got %+v", doc.Nodes[1])
	}
	if doc.Nodes[0].LimitConfig == nil || !doc.Nodes[0].LimitConfig.EnableRealtime || doc.Nodes[0].LimitConfig.OnlineTimeout != 300 {
		t.Fatalf("expected LimitConfig defaults, got %+v", doc.Nodes[0].LimitConfig)
	}

	// YAML generation also valid
	genYAML, err := migrate.GenerateNodeConfig(migrate.NodeConfigRequest{
		Format:      migrate.NodeFormatV2bXYAML,
		Mode:        migrate.NodeSyncModeNative,
		PanelURL:    "https://panel.example.com",
		ServerToken: "panel-server-token",
		Config:      cfg,
		Node:        &hy2Node,
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig v2bx-yaml: %v", err)
	}
	var yamlMap map[string]any
	if err := yaml.Unmarshal([]byte(genYAML.Content), &yamlMap); err != nil {
		t.Fatalf("invalid v2bx yaml: %v", err)
	}
}
