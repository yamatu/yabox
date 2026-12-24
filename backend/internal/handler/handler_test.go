package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/stealth"
	"yabox/pkg/cache"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type memSettings struct {
	mu   sync.RWMutex
	vals map[string]any
}

func newMemSettings(vals map[string]any) *memSettings {
	return &memSettings{vals: vals}
}

func (s *memSettings) GetString(_ context.Context, key, def string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.vals[key].(string); ok {
		return v
	}
	return def
}
func (s *memSettings) GetInt(_ context.Context, key string, def int) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.vals[key].(int); ok {
		return v
	}
	return def
}
func (s *memSettings) GetInt64(_ context.Context, key string, def int64) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.vals[key].(int64); ok {
		return v
	}
	return def
}
func (s *memSettings) GetFloat64(_ context.Context, key string, def float64) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.vals[key].(float64); ok {
		return v
	}
	return def
}
func (s *memSettings) GetBool(_ context.Context, key string, def bool) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.vals[key].(bool); ok {
		return v
	}
	return def
}
func (s *memSettings) GetJSON(_ context.Context, _ string, _ any) bool { return false }

type captureTraffic struct {
	mu      sync.Mutex
	records []struct {
		ServerID int64
		Rate     float64
		Deltas   map[int64][2]int64
	}
}

func (c *captureTraffic) EnqueueTraffic(server *model.Server, rate float64, deltas map[int64][2]int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make(map[int64][2]int64, len(deltas))
	for k, v := range deltas {
		cp[k] = v
	}
	c.records = append(c.records, struct {
		ServerID int64
		Rate     float64
		Deltas   map[int64][2]int64
	}{ServerID: server.ID, Rate: rate, Deltas: cp})
}

type testEnv struct {
	db         *gorm.DB
	store      cache.Store
	cfg        *config.Config
	settings   *memSettings
	responder  *stealth.Responder
	nodeAuth   *middleware.NodeAuthMiddleware
	serverSvc  *nodesvc.ServerService
	machineSvc *nodesvc.MachineService
	deviceSvc  *nodesvc.DeviceStateService
	syncSvc    *nodesvc.NodeSyncService
	traffic    *captureTraffic
	subHandler *SubHandler
	nodeH      *NodeHandler
	wsH        *NodeWSHandler
	bridgeH    *LegacyBridgeHandler
	router     *gin.Engine

	user    *model.User
	node    *model.Server
	machine *model.ServerMachine
}

func setupTestEnv(t *testing.T, mutateCfg func(*config.Config)) *testEnv {
	t.Helper()
	cfg := config.Default()
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("normalize config: %v", err)
	}
	if mutateCfg != nil {
		mutateCfg(cfg)
	}

	db, err := database.Open(config.DatabaseConfig{
		Driver:      "sqlite",
		DSN:         ":memory:",
		TablePrefix: "v2_",
		LogLevel:    "silent",
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close(db) })

	store := cache.NewMemoryStore("test:")
	t.Cleanup(func() { _ = store.Close() })

	settings := newMemSettings(map[string]any{
		"server_token":         "edge-secret-token-123",
		"server_ws_enable":     true,
		"server_push_interval": 60,
		"server_pull_interval": 60,
		"app_name":             "XBoard", // intentionally dirty to verify stealth scrubbing
		"windows_version":      "1.2.3",
	})

	responder := stealth.NewResponder(cfg)
	nodeAuth, err := middleware.NewNodeAuthMiddleware(db, cfg, settings, responder)
	if err != nil {
		t.Fatalf("NewNodeAuthMiddleware: %v", err)
	}

	traffic := &captureTraffic{}
	serverSvc := nodesvc.NewServerService(db, store, settings, nil)
	machineSvc := nodesvc.NewMachineService(db, store, nil)
	deviceSvc := nodesvc.NewDeviceStateService(db, store)
	syncSvc := nodesvc.NewNodeSyncService(db, store, serverSvc, machineSvc, deviceSvc, traffic)
	serverSvc.SetNotifier(syncSvc)
	machineSvc.SetNotifier(syncSvc)

	ctx, cancel := context.WithCancel(context.Background())
	syncSvc.Start(ctx)
	t.Cleanup(func() {
		cancel()
		syncSvc.Stop()
	})

	subEngine := protocol.NewSubEngine(db, settings, protocol.NewTemplateStore(db, store), "Profile")
	subH := NewSubHandler(db, cfg, settings, subEngine, responder, store)
	nodeH := NewNodeHandler(cfg, settings, serverSvc, machineSvc, deviceSvc, syncSvc, traffic, nodeAuth, responder)
	wsH := NewNodeWSHandler(cfg, nodeAuth, syncSvc, responder)
	bridgeH := NewLegacyBridgeHandler(cfg, nodeAuth, subH, nodeH, wsH, responder)

	r := gin.New()
	r.Use(responder.HeadersMiddleware())
	r.NoRoute(responder.NeutralNotFound)
	r.NoMethod(responder.NoMethod)

	subH.RegisterRoutes(r.Group(cfg.Routes.SubPrefix))
	nodeGroup := r.Group(cfg.Routes.NodePrefix)
	nodeH.RegisterRoutes(nodeGroup)
	wsH.RegisterRoutes(nodeGroup)
	bridgeH.RegisterRoutes(r)

	// Seed machine, node, and active user
	machine, err := machineSvc.CreateMachine(ctx, "host-a", nil, true)
	if err != nil {
		t.Fatalf("CreateMachine: %v", err)
	}
	cipher := "aes-256-gcm"
	enabled := true
	node, err := serverSvc.CreateNode(ctx, &model.Server{
		Type:       model.ProtocolShadowsocks,
		Name:       "HK-Node-1",
		Host:       "hk.example.net",
		Port:       "8388",
		ServerPort: 8388,
		Rate:       2.0,
		GroupIDs:   model.StringIDSlice{"1"},
		MachineID:  &machine.ID,
		Show:       true,
		Enabled:    &enabled,
		ProtocolSettings: &model.ProtocolSettings{
			Cipher: &cipher,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}

	groupID := int64(1)
	devLimit := 2
	exp := time.Now().Add(48 * time.Hour).Unix()
	user := &model.User{
		Email:          "user1@example.com",
		Password:       "hash",
		UUID:           "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee",
		Token:          "0123456789abcdef0123456789abcdef",
		GroupID:        &groupID,
		TransferEnable: 50 << 30,
		ExpiredAt:      &exp,
		DeviceLimit:    &devLimit,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	return &testEnv{
		db: db, store: store, cfg: cfg, settings: settings, responder: responder, nodeAuth: nodeAuth,
		serverSvc: serverSvc, machineSvc: machineSvc, deviceSvc: deviceSvc, syncSvc: syncSvc,
		traffic: traffic, subHandler: subH, nodeH: nodeH, wsH: wsH, bridgeH: bridgeH, router: r,
		user: user, node: node, machine: machine,
	}
}

func TestSubHandlerStealth404AndValidRender(t *testing.T) {
	env := setupTestEnv(t, nil)

	// Invalid token MUST return neutral 404 (NEVER 403 "token is error"!)
	for _, path := range []string{
		"/feed/invalidtoken",
		"/feed/ffffffffffffffffffffffffffffffff",
		"/feed/app/config?token=bad",
		"/feed/app/version?token=bad",
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s expected 404, got %d body=%q", path, w.Code, w.Body.String())
		}
		if strings.Contains(strings.ToLower(w.Body.String()), "token is error") {
			t.Fatalf("%s leaked Xboard error message", path)
		}
	}

	// Valid token returns 200 ClashMeta YAML with neutral brand name ("Profile", never "XBoard")
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/feed/"+env.user.Token, nil)
	req.Header.Set("User-Agent", "ClashMeta/1.19.12")
	env.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%q", w.Code, w.Body.String())
	}
	if strings.Contains(strings.ToLower(w.Body.String()), "xboard") {
		t.Fatalf("subscription body leaked xboard")
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "Profile") {
		t.Fatalf("expected neutral Profile in Content-Disposition, got %q", w.Header().Get("Content-Disposition"))
	}

	// Valid app/version returns 200 JSON
	wVer := httptest.NewRecorder()
	reqVer := httptest.NewRequest(http.MethodGet, "/feed/app/version?token="+env.user.Token, nil)
	env.router.ServeHTTP(wVer, reqVer)
	if wVer.Code != http.StatusOK || !strings.Contains(wVer.Body.String(), "1.2.3") {
		t.Fatalf("app/version failed: status=%d body=%q", wVer.Code, wVer.Body.String())
	}
}

func TestNativeEdgeNodeHTTPEndpoints(t *testing.T) {
	env := setupTestEnv(t, nil)

	// Unauthenticated request returns neutral 404 BEFORE validation (never 422)
	wUnauth := httptest.NewRecorder()
	env.router.ServeHTTP(wUnauth, httptest.NewRequest(http.MethodGet, "/edge/profile", nil))
	if wUnauth.Code != http.StatusNotFound {
		t.Fatalf("unauth /edge/profile expected 404, got %d", wUnauth.Code)
	}

	authReq := func(method, path string, body []byte) *http.Request {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("X-Edge-Token", "edge-secret-token-123")
		req.Header.Set("X-Node-Id", "1")
		req.Header.Set("Content-Type", "application/json")
		return req
	}

	// /handshake
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, authReq(http.MethodGet, "/edge/handshake", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/edge/stream") {
		t.Fatalf("handshake failed: %d %s", w.Code, w.Body.String())
	}

	// /profile + ETag 304
	wProf := httptest.NewRecorder()
	env.router.ServeHTTP(wProf, authReq(http.MethodGet, "/edge/profile", nil))
	if wProf.Code != http.StatusOK || wProf.Header().Get("ETag") == "" {
		t.Fatalf("profile failed: %d etag=%q", wProf.Code, wProf.Header().Get("ETag"))
	}
	req304 := authReq(http.MethodGet, "/edge/profile", nil)
	req304.Header.Set("If-None-Match", wProf.Header().Get("ETag"))
	w304 := httptest.NewRecorder()
	env.router.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on matching ETag, got %d", w304.Code)
	}

	// /roster + ETag 304
	wRoster := httptest.NewRecorder()
	env.router.ServeHTTP(wRoster, authReq(http.MethodGet, "/edge/roster", nil))
	if wRoster.Code != http.StatusOK || !strings.Contains(wRoster.Body.String(), env.user.UUID) {
		t.Fatalf("roster failed: %d %s", wRoster.Code, wRoster.Body.String())
	}

	// /telemetry -> enqueues traffic with rate 2.0
	wTel := httptest.NewRecorder()
	env.router.ServeHTTP(wTel, authReq(http.MethodPost, "/edge/telemetry", []byte(`{"1":[1000,2000]}`)))
	if wTel.Code != http.StatusOK {
		t.Fatalf("telemetry failed: %d %s", wTel.Code, wTel.Body.String())
	}
	env.traffic.mu.Lock()
	if len(env.traffic.records) != 1 || env.traffic.records[0].Rate != 2.0 || env.traffic.records[0].Deltas[1] != [2]int64{1000, 2000} {
		t.Fatalf("unexpected traffic records: %+v", env.traffic.records)
	}
	env.traffic.mu.Unlock()

	// /presence POST + GET
	wPres := httptest.NewRecorder()
	env.router.ServeHTTP(wPres, authReq(http.MethodPost, "/edge/presence", []byte(`{"1":["203.0.113.10:1234"]}`)))
	if wPres.Code != http.StatusOK {
		t.Fatalf("presence POST failed: %d", wPres.Code)
	}
	wList := httptest.NewRecorder()
	env.router.ServeHTTP(wList, authReq(http.MethodGet, "/edge/presence", nil))
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), `"1":1`) {
		t.Fatalf("presence GET failed: %d %s", wList.Code, wList.Body.String())
	}

	// /host/nodes & /host/status (machine auth via JSON body)
	bodyJSON, _ := json.Marshal(map[string]any{"machine_id": env.machine.ID, "token": env.machine.Token})
	wHost := httptest.NewRecorder()
	env.router.ServeHTTP(wHost, httptest.NewRequest(http.MethodPost, "/edge/host/nodes", bytes.NewReader(bodyJSON)))
	if wHost.Code != http.StatusOK || !strings.Contains(wHost.Body.String(), "HK-Node-1") {
		t.Fatalf("/host/nodes failed: %d %s", wHost.Code, wHost.Body.String())
	}
}

func TestNodeWebSocketRealTimePushAndStealth404(t *testing.T) {
	env := setupTestEnv(t, nil)
	ts := httptest.NewServer(env.router)
	defer ts.Close()

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http")

	// 1. Unauthenticated WS upgrade MUST return neutral 404 (NEVER 400 workerman!)
	_, respUnauth, err := websocket.DefaultDialer.Dial(wsBase+"/edge/stream", nil)
	if err == nil {
		t.Fatalf("expected unauthenticated WS dial to fail")
	}
	if respUnauth == nil || respUnauth.StatusCode != http.StatusNotFound {
		t.Fatalf("expected neutral 404 on unauth WS upgrade, got %+v", respUnauth)
	}

	// 2. Authenticated plain HTTP GET (non-WS) MUST ALSO return neutral 404!
	plainReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/edge/stream?token=edge-secret-token-123&node_id=1", nil)
	plainResp, err := http.DefaultClient.Do(plainReq)
	if err != nil {
		t.Fatalf("plain HTTP GET failed: %v", err)
	}
	_ = plainResp.Body.Close()
	if plainResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected neutral 404 on non-WS GET /edge/stream, got %d", plainResp.StatusCode)
	}

	// 3. Authenticated single-node WebSocket connects and receives initial sync + real-time delta pushes!
	hdr := http.Header{}
	hdr.Set("X-Edge-Token", "edge-secret-token-123")
	hdr.Set("X-Node-Id", "1")
	conn, respOK, err := websocket.DefaultDialer.Dial(wsBase+"/edge/stream", hdr)
	if err != nil {
		t.Fatalf("authenticated WS dial failed: %v (resp=%+v)", err, respOK)
	}
	defer func() { _ = conn.Close() }()

	readEvent := func(wantEvent string) map[string]any {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				t.Fatalf("waiting for event %q: read error: %v", wantEvent, err)
			}
			var envFrame map[string]any
			if err := json.Unmarshal(raw, &envFrame); err != nil {
				t.Fatalf("invalid json frame: %v", err)
			}
			if envFrame["event"] == wantEvent {
				return envFrame
			}
		}
	}

	// Verify initial handshake frames: auth.success -> sync.config -> sync.users
	readEvent("auth.success")
	cfgFrame := readEvent("sync.config")
	if cfgData, ok := cfgFrame["data"].(map[string]any); !ok || cfgData["protocol"] != "shadowsocks" {
		t.Fatalf("unexpected sync.config frame: %#v", cfgFrame)
	}
	readEvent("sync.users")

	// Verify Stats() reflects active connection
	stats := env.syncSvc.Stats()
	if stats.ConnectedNodes != 1 || stats.ActiveConnections != 1 {
		t.Fatalf("expected 1 connected node & 1 active WS conn, got %+v", stats)
	}

	// Trigger live NotifyUserDelta ("add") -> client receives sync.user.delta in real time!
	env.syncSvc.NotifyUserDelta(context.Background(), env.user.ID, "add", nil)
	deltaAdd := readEvent("sync.user.delta")
	addData := deltaAdd["data"].(map[string]any)
	if addData["action"] != "add" {
		t.Fatalf("expected action=add, got %#v", addData)
	}

	// Trigger live NotifyUserDelta ("remove") -> client receives remove delta!
	env.syncSvc.NotifyUserDelta(context.Background(), env.user.ID, "remove", nil)
	deltaRem := readEvent("sync.user.delta")
	remData := deltaRem["data"].(map[string]any)
	if remData["action"] != "remove" {
		t.Fatalf("expected action=remove, got %#v", remData)
	}

	// Bidirectional ping -> pong
	if err := conn.WriteJSON(map[string]any{"event": "ping"}); err != nil {
		t.Fatalf("send ping: %v", err)
	}
	readEvent("pong")

	// Bidirectional report.traffic -> forwarded to TrafficRecorder
	if err := conn.WriteJSON(map[string]any{
		"event": "report.traffic",
		"data":  map[string]any{"1": []int64{4096, 8192}},
	}); err != nil {
		t.Fatalf("send report.traffic: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		env.traffic.mu.Lock()
		n := len(env.traffic.records)
		env.traffic.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	env.traffic.mu.Lock()
	if len(env.traffic.records) == 0 || env.traffic.records[0].Deltas[1] != [2]int64{4096, 8192} {
		t.Fatalf("WS report.traffic was not enqueued: %+v", env.traffic.records)
	}
	env.traffic.mu.Unlock()

	// 4. Machine-mode multiplexed WebSocket session
	machHdr := http.Header{}
	machHdr.Set("X-Edge-Token", env.machine.Token)
	machHdr.Set("X-Machine-Id", "1")
	mConn, _, err := websocket.DefaultDialer.Dial(wsBase+"/edge/stream", machHdr)
	if err != nil {
		t.Fatalf("machine WS dial failed: %v", err)
	}
	defer func() { _ = mConn.Close() }()

	readMachEvent := func(wantEvent string) map[string]any {
		t.Helper()
		_ = mConn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, raw, err := mConn.ReadMessage()
			if err != nil {
				t.Fatalf("machine WS waiting for %q: %v", wantEvent, err)
			}
			var f map[string]any
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatalf("invalid machine json frame: %v", err)
			}
			if f["event"] == wantEvent {
				return f
			}
		}
	}

	readMachEvent("auth.success")
	nodesFrame := readMachEvent("sync.nodes")
	if nd := nodesFrame["data"].(map[string]any)["nodes"].([]any); len(nd) != 1 {
		t.Fatalf("expected 1 node in machine sync.nodes, got %#v", nodesFrame)
	}
	mCfg := readMachEvent("sync.config")
	if mCfg["data"].(map[string]any)["node_id"] == nil {
		t.Fatalf("machine sync.config must inject node_id: %#v", mCfg)
	}
	readMachEvent("sync.users")

	mStats := env.syncSvc.Stats()
	if mStats.ConnectedMachines != 1 || mStats.ActiveConnections != 2 {
		t.Fatalf("expected 1 machine & 2 active conns, got %+v", mStats)
	}
}

func TestLegacyBridgeDisabledByDefaultAndHardenedWhenEnabled(t *testing.T) {
	// 1. Disabled by default: ALL legacy paths MUST return neutral 404!
	defEnv := setupTestEnv(t, nil)
	legacyPaths := []string{
		"/api/v1/server/UniProxy/config?token=edge-secret-token-123&node_id=1",
		"/api/v2/server/handshake?token=edge-secret-token-123&node_id=1",
		"/api/v2/server/config?token=edge-secret-token-123&node_id=1",
		"/ws?token=edge-secret-token-123&node_id=1",
		"/s/" + defEnv.user.Token,
		"/api/v1/client/subscribe?token=" + defEnv.user.Token,
	}
	for _, p := range legacyPaths {
		w := httptest.NewRecorder()
		defEnv.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("disabled legacy path %s expected 404, got %d", p, w.Code)
		}
	}

	// 2. Enabled with strict Host, CIDR, Header, and Sunset gates!
	gatedEnv := setupTestEnv(t, func(cfg *config.Config) {
		cfg.LegacyBridge.NodeBridge = config.LegacyNodeBridgeConfig{
			Enabled:          true,
			AllowedHosts:     []string{"sync.internal.example"},
			AllowedCIDRs:     []string{"192.0.2.0/24"},
			RequireHeader:    "X-Sync-Gate",
			RequireValue:     "gate-secret-999",
			EnableV1UniProxy: true,
			EnableV2Server:   true,
			EnableLegacyWS:   true,
			SunsetAt:         time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
		}
		cfg.LegacyBridge.SubBridge = config.LegacySubBridgeConfig{
			Enabled:      true,
			LegacyPaths:  []string{"/s", "/api/v1/client/subscribe"},
			AllowedHosts: []string{"sub.internal.example"},
			SunsetAt:     time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
		}
	})

	doNodeReq := func(host, remoteAddr, gateVal, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = host
		req.RemoteAddr = remoteAddr
		if gateVal != "" {
			req.Header.Set("X-Sync-Gate", gateVal)
		}
		gatedEnv.router.ServeHTTP(w, req)
		return w
	}

	v1Path := "/api/v1/server/UniProxy/config?token=edge-secret-token-123&node_id=1"
	// Wrong Host -> 404
	if w := doNodeReq("public.example.com", "192.0.2.10:1234", "gate-secret-999", v1Path); w.Code != http.StatusNotFound {
		t.Fatalf("wrong host expected 404, got %d", w.Code)
	}
	// Wrong CIDR -> 404
	if w := doNodeReq("sync.internal.example", "198.51.100.5:1234", "gate-secret-999", v1Path); w.Code != http.StatusNotFound {
		t.Fatalf("wrong CIDR expected 404, got %d", w.Code)
	}
	// Wrong Header -> 404
	if w := doNodeReq("sync.internal.example", "192.0.2.10:1234", "wrong-gate", v1Path); w.Code != http.StatusNotFound {
		t.Fatalf("wrong header expected 404, got %d", w.Code)
	}
	// All gates satisfied + valid token -> 200 OK!
	if w := doNodeReq("sync.internal.example", "192.0.2.10:1234", "gate-secret-999", v1Path); w.Code != http.StatusOK {
		t.Fatalf("valid gated V1 UniProxy expected 200, got %d body=%q", w.Code, w.Body.String())
	}
	// V2 Handshake returns /ws when EnableLegacyWS=true
	v2HS := "/api/v2/server/handshake?token=edge-secret-token-123&node_id=1"
	if w := doNodeReq("sync.internal.example", "192.0.2.10:1234", "gate-secret-999", v2HS); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/ws") {
		t.Fatalf("valid gated V2 handshake failed: %d %q", w.Code, w.Body.String())
	}

	// SubBridge: wrong host -> 404
	wSubBadHost := httptest.NewRecorder()
	reqSubBadHost := httptest.NewRequest(http.MethodGet, "/s/"+gatedEnv.user.Token, nil)
	reqSubBadHost.Host = "panel.example.com"
	gatedEnv.router.ServeHTTP(wSubBadHost, reqSubBadHost)
	if wSubBadHost.Code != http.StatusNotFound {
		t.Fatalf("sub bridge wrong host expected 404, got %d", wSubBadHost.Code)
	}

	// SubBridge: right host + invalid token -> neutral 404 (NEVER 403 "token is error"!)
	wSubBadTok := httptest.NewRecorder()
	reqSubBadTok := httptest.NewRequest(http.MethodGet, "/api/v1/client/subscribe?token=deadbeef", nil)
	reqSubBadTok.Host = "sub.internal.example"
	gatedEnv.router.ServeHTTP(wSubBadTok, reqSubBadTok)
	if wSubBadTok.Code != http.StatusNotFound {
		t.Fatalf("sub bridge bad token expected 404, got %d", wSubBadTok.Code)
	}

	// SubBridge: right host + valid token on BOTH /s/:token and /api/v1/client/subscribe -> 200 OK!
	for _, p := range []string{"/s/" + gatedEnv.user.Token, "/api/v1/client/subscribe?token=" + gatedEnv.user.Token} {
		wOK := httptest.NewRecorder()
		reqOK := httptest.NewRequest(http.MethodGet, p, nil)
		reqOK.Host = "sub.internal.example"
		gatedEnv.router.ServeHTTP(wOK, reqOK)
		if wOK.Code != http.StatusOK {
			t.Fatalf("sub bridge %s expected 200, got %d", p, wOK.Code)
		}
	}

	// 3. Auto-disable after sunset_at -> returns neutral 404!
	expiredEnv := setupTestEnv(t, func(cfg *config.Config) {
		cfg.LegacyBridge.NodeBridge = config.LegacyNodeBridgeConfig{
			Enabled:          true,
			EnableV1UniProxy: true,
			SunsetAt:         time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC3339),
		}
	})
	wExp := httptest.NewRecorder()
	expiredEnv.router.ServeHTTP(wExp, httptest.NewRequest(http.MethodGet, v1Path, nil))
	if wExp.Code != http.StatusNotFound {
		t.Fatalf("sunset-expired legacy bridge expected 404, got %d", wExp.Code)
	}
}
