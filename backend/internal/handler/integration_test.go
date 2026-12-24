package handler_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/handler"
	"yabox/internal/migrate"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/scheduler"
	"yabox/internal/service"
	"yabox/internal/stealth"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
)

type testEnv struct {
	t          *testing.T
	cfg        *config.Config
	db         *gorm.DB
	store      cache.Store
	services   *service.Container
	serverSvc  *nodesvc.ServerService
	machineSvc *nodesvc.MachineService
	deviceSvc  *nodesvc.DeviceStateService
	syncSvc    *nodesvc.NodeSyncService
	workers    *scheduler.WorkerPool
	sched      *scheduler.Scheduler
	router     *gin.Engine
}

func newFullTestEnv(t *testing.T, customCfg func(*config.Config)) *testEnv {
	t.Helper()

	cfg := config.Default()
	cfg.Database.Driver = "sqlite"
	cfg.Database.DSN = filepath.Join(t.TempDir(), "test.db")
	cfg.Database.LogLevel = "silent"
	cfg.Stealth.BrandTitle = "CloudMesh"
	cfg.Stealth.FaviconSeed = "integration-test-seed-01"
	if customCfg != nil {
		customCfg(cfg)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("cfg.Normalize: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}

	db, err := database.Open(cfg.Database)
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close(db) })

	if err := database.Migrate(db); err != nil {
		t.Fatalf("database.Migrate: %v", err)
	}

	store := cache.NewMemoryStore(cfg.Cache.Prefix)
	t.Cleanup(func() { _ = store.Close() })

	services := service.NewContainer(db, store, cfg, nil)
	if err := services.PluginExt.EnsureDefaults(context.Background()); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}

	tplStore := protocol.NewTemplateStore(db, store)
	subEngine := protocol.NewSubEngine(db, services.Setting, tplStore, cfg.Stealth.BrandTitle)

	deviceSvc := nodesvc.NewDeviceStateService(db, store)
	serverSvc := nodesvc.NewServerService(db, store, services.Setting, nil)
	machineSvc := nodesvc.NewMachineService(db, store, nil)
	syncSvc := nodesvc.NewNodeSyncService(db, store, serverSvc, machineSvc, deviceSvc, nil)
	serverSvc.SetNotifier(syncSvc)
	machineSvc.SetNotifier(syncSvc)
	machineSvc.SetServerService(serverSvc)
	services.SetNodeSync(syncSvc)

	workers := scheduler.NewWorkerPool(db, store, services, scheduler.DefaultWorkerPoolConfig())
	services.SetAsyncDispatcher(workers)
	syncSvc.SetTrafficRecorder(workers)
	sched := scheduler.NewScheduler(db, store, services, workers)

	// Fake compiled Vite SPA bundle with runtime tokens for full stealth verification.
	distFS := fstest.MapFS{
		"index.html": {
			Data: []byte(`<!doctype html><html><head><title>Portal</title><script type="module" src="/static/e-main.js"></script></head><body><div id="root"></div></body></html>`),
		},
		"static/e-main.js": {
			Data: []byte(`export const cfg={api:"__APP_API_PREFIX__",console:"__APP_CONSOLE_PREFIX__",hdr:"__APP_AUTH_HEADER__"};`),
		},
		"static/a-style.css": {
			Data: []byte(`body{margin:0}`),
		},
	}

	responder := stealth.NewResponder(cfg)
	favicon := stealth.NewFaviconHandler(cfg)
	spa, err := stealth.NewSPAHandlerFromFS(cfg, responder, func() string {
		return services.Setting.EffectiveBrandName(context.Background())
	}, distFS, nil)
	if err != nil {
		t.Fatalf("NewSPAHandlerFromFS: %v", err)
	}

	router := handler.NewRouter(handler.Dependencies{
		Config:        cfg,
		DB:            db,
		Cache:         store,
		Services:      services,
		ServerSvc:     serverSvc,
		MachineSvc:    machineSvc,
		DeviceSvc:     deviceSvc,
		SyncSvc:       syncSvc,
		SubEngine:     subEngine,
		TemplateStore: tplStore,
		Workers:       workers,
		Scheduler:     sched,
		Inspector:     migrate.NewInspector(),
		Importer:      migrate.NewImporter(),
		Responder:     responder,
		Favicon:       favicon,
		SPA:           spa,
	})

	return &testEnv{
		t:          t,
		cfg:        cfg,
		db:         db,
		store:      store,
		services:   services,
		serverSvc:  serverSvc,
		machineSvc: machineSvc,
		deviceSvc:  deviceSvc,
		syncSvc:    syncSvc,
		workers:    workers,
		sched:      sched,
		router:     router,
	}
}

func (e *testEnv) createAdmin(email, password string) string {
	e.t.Helper()
	hash, err := crypto.HashPassword(password)
	if err != nil {
		e.t.Fatalf("HashPassword: %v", err)
	}
	subTok, _ := crypto.GenerateSubToken()
	zeroExp := int64(0)
	admin := model.User{
		Email:         email,
		Password:      hash,
		UUID:          crypto.GenerateUUID(),
		Token:         subTok,
		IsAdmin:       true,
		IsStaff:       true,
		RemindExpire:  true,
		RemindTraffic: true,
		ExpiredAt:     &zeroExp,
	}
	if err := e.db.Create(&admin).Error; err != nil {
		e.t.Fatalf("create admin: %v", err)
	}

	w, body := e.doJSON(http.MethodPost, e.cfg.Routes.APIPrefix+"/session/signin", "", map[string]any{
		"email":    email,
		"password": password,
	})
	if w.Code != http.StatusOK {
		e.t.Fatalf("admin signin failed: %d %s", w.Code, w.Body.String())
	}
	data := mustMap(e.t, body["data"])
	return data["access_token"].(string)
}

func (e *testEnv) doJSON(method, path, token string, payload any) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	var reqBody *bytes.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			e.t.Fatalf("marshal payload: %v", err)
		}
		reqBody = bytes.NewReader(b)
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reqBody)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(e.cfg.Auth.HeaderName, token)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	var decoded map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &decoded)
	return w, decoded
}

func (e *testEnv) doRaw(method, path string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func mustMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T (%v)", v, v)
	}
	return m
}

func mustOK(t *testing.T, w *httptest.ResponseRecorder, body map[string]any, label string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%s: expected 200, got %d: %s", label, w.Code, w.Body.String())
	}
	if body == nil || body["ok"] != true {
		t.Fatalf("%s: expected ok=true envelope, got: %s", label, w.Body.String())
	}
}

func signEPayParams(params map[string]string, md5Key string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if k == "sign" || k == "sign_type" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	sum := md5.Sum([]byte(strings.Join(parts, "&") + md5Key))
	return hex.EncodeToString(sum[:])
}

func TestIntegration_FullUserAndAdminLifecycle(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := env.cfg.ConsoleAPIPrefix()

	adminTok := env.createAdmin("admin@cloudmesh.example", "AdminPass!1234")

	// -------------------------------------------------------------------------
	// 1. Admin Provisions Infrastructure, Plan, Voucher, Gateway, Gift Card, Bulletin, Doc
	// -------------------------------------------------------------------------

	// Group
	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "Pro Nodes"})
	mustOK(t, w, body, "create group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	// Route rule
	w, body = env.doJSON(http.MethodPost, console+"/routes", adminTok, map[string]any{
		"remarks": "Block Ads",
		"match":   []string{"ads.example.com"},
		"action":  "block",
	})
	mustOK(t, w, body, "create route")
	routeID := int64(mustMap(t, body["data"])["id"].(float64))

	// Reality & ECH Keygen
	w, body = env.doJSON(http.MethodPost, console+"/nodes/keygen/reality", adminTok, nil)
	mustOK(t, w, body, "keygen reality")
	realityData := mustMap(t, body["data"])
	if realityData["private_key"] == "" || realityData["public_key"] == "" || realityData["short_id"] == "" {
		t.Fatalf("incomplete reality keypair: %+v", realityData)
	}

	w, body = env.doJSON(http.MethodPost, console+"/nodes/keygen/ech", adminTok, map[string]any{"public_name": "cloudflare-ech.com"})
	mustOK(t, w, body, "keygen ech")
	echData := mustMap(t, body["data"])
	if echData["config"] == "" || echData["key"] == "" {
		t.Fatalf("incomplete ech keypair: %+v", echData)
	}

	// Host Machine
	w, body = env.doJSON(http.MethodPost, console+"/hosts", adminTok, map[string]any{
		"name":      "Tokyo-Host-01",
		"is_active": true,
	})
	mustOK(t, w, body, "create host")
	hostID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodGet, fmt.Sprintf("%s/hosts/%d/token", console, hostID), adminTok, nil)
	mustOK(t, w, body, "get host token")
	if len(mustMap(t, body["data"])["token"].(string)) != 64 {
		t.Fatalf("expected 64-hex host token")
	}

	// Create 2 Nodes: VLESS Reality + Shadowsocks 2022
	w, body = env.doJSON(http.MethodPost, console+"/nodes", adminTok, map[string]any{
		"type":        "vless",
		"name":        "Tokyo VLESS Reality",
		"host":        "jp1.edge.example",
		"port":        "443",
		"server_port": 443,
		"group_ids":   []int64{groupID},
		"route_ids":   []int64{routeID},
		"machine_id":  hostID,
		"rate":        1.0,
		"show":        true,
		"enabled":     true,
		"protocol_settings": map[string]any{
			"tls":     2,
			"network": "tcp",
			"flow":    "xtls-rprx-vision",
			"reality_settings": map[string]any{
				"server_name": "www.microsoft.com",
				"server_port": "443",
				"private_key": realityData["private_key"],
				"public_key":  realityData["public_key"],
				"short_id":    realityData["short_id"],
			},
			"utls": map[string]any{"enabled": true, "fingerprint": "chrome"},
		},
	})
	mustOK(t, w, body, "create vless node")
	vlessNodeID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/nodes", adminTok, map[string]any{
		"type":        "shadowsocks",
		"name":        "SG SS2022",
		"host":        "sg1.edge.example",
		"port":        "8388",
		"server_port": 8388,
		"group_ids":   []int64{groupID},
		"rate":        1.5,
		"show":        true,
		"enabled":     true,
		"protocol_settings": map[string]any{
			"cipher": "2022-blake3-aes-128-gcm",
		},
	})
	mustOK(t, w, body, "create ss2022 node")

	// Agent config generation
	w, body = env.doJSON(http.MethodGet, fmt.Sprintf("%s/nodes/%d/agent-config?format=v2bx&mode=native", console, vlessNodeID), adminTok, nil)
	mustOK(t, w, body, "node agent-config")
	if !strings.Contains(mustMap(t, body["data"])["content"].(string), "/edge") {
		t.Fatalf("expected native /edge prefix in generated agent config")
	}

	// Create Plan (prices in cents, transfer_enable in GiB)
	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"group_id":        groupID,
		"name":            "Starter Monthly",
		"content":         "Includes {{transfer}} high-speed access",
		"transfer_enable": 100,
		"show":            true,
		"sell":            true,
		"renew":           true,
		"prices": map[string]any{
			"monthly": 2000, // 20.00
			"yearly":  20000,
		},
	})
	mustOK(t, w, body, "create plan")
	planData := mustMap(t, body["data"])
	planID := int64(planData["id"].(float64))
	if int64(planData["transfer_enable"].(float64)) != 100 {
		t.Fatalf("expected transfer_enable=100, got %v", planData["transfer_enable"])
	}

	// Create 20% Coupon
	nowUnix := time.Now().Unix()
	w, body = env.doJSON(http.MethodPost, console+"/vouchers", adminTok, map[string]any{
		"code":       "SAVE20",
		"name":       "Launch 20% Off",
		"type":       2,
		"value":      20,
		"show":       true,
		"started_at": nowUnix - 60,
		"ended_at":   nowUnix + 86400,
	})
	mustOK(t, w, body, "create voucher")

	// Create EPay Payment Gateway
	const epayKey = "epay-test-secret-key-999"
	w, body = env.doJSON(http.MethodPost, console+"/gateways", adminTok, map[string]any{
		"name":   "FastPay",
		"driver": "EPay",
		"enable": true,
		"config": map[string]any{
			"url": "https://epay.example.test",
			"pid": "1001",
			"key": epayKey,
		},
	})
	mustOK(t, w, body, "create gateway")
	gwData := mustMap(t, body["data"])
	gwID := int64(gwData["id"].(float64))
	gwUUID := gwData["uuid"].(string)

	// Create Gift Card Template + Generate 1 Code (+500 cents balance)
	w, body = env.doJSON(http.MethodPost, console+"/cards/templates", adminTok, map[string]any{
		"name":    "Welcome Bonus",
		"type":    1,
		"status":  true,
		"rewards": map[string]any{"balance": 500},
	})
	mustOK(t, w, body, "create gift card template")
	gcTplID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/cards/codes/generate", adminTok, map[string]any{
		"template_id": gcTplID,
		"count":       1,
		"prefix":      "GIFT",
	})
	mustOK(t, w, body, "generate gift card code")
	gcCodes := mustMap(t, body["data"])["codes"].([]any)
	giftCode := gcCodes[0].(string)

	// Create Bulletin & Knowledge Doc
	w, body = env.doJSON(http.MethodPost, console+"/bulletins", adminTok, map[string]any{
		"title":   "System Launch",
		"content": "Welcome to CloudMesh!",
		"tags":    []string{"popup"},
		"show":    true,
	})
	mustOK(t, w, body, "create bulletin")

	w, body = env.doJSON(http.MethodPost, console+"/docs", adminTok, map[string]any{
		"title":    "Quick Setup",
		"category": "Getting Started",
		"language": "en-US",
		"body":     "Hello {{site_name}}! <!--access start-->URL={{subscribe_url}}<!--access end-->",
		"show":     true,
	})
	mustOK(t, w, body, "create doc")
	docID := int64(mustMap(t, body["data"])["id"].(float64))

	// -------------------------------------------------------------------------
	// 2. Public Endpoints + User Signup / Signin / Portal Flow
	// -------------------------------------------------------------------------
	w, body = env.doJSON(http.MethodGet, api+"/pub/bootstrap", "", nil)
	mustOK(t, w, body, "pub bootstrap")
	bootData := mustMap(t, body["data"])
	if mustMap(t, bootData["brand"])["name"] != "CloudMesh" {
		t.Fatalf("expected brand name CloudMesh, got %v", bootData["brand"])
	}

	w, body = env.doJSON(http.MethodGet, api+"/pub/catalog", "", nil)
	mustOK(t, w, body, "pub catalog")
	if len(body["data"].([]any)) != 1 {
		t.Fatalf("expected 1 public plan")
	}

	// User Signup
	w, body = env.doJSON(http.MethodPost, api+"/session/signup", "", map[string]any{
		"email":    "alice@example.com",
		"password": "AlicePassword!123",
	})
	mustOK(t, w, body, "user signup")
	signupData := mustMap(t, body["data"])
	userTok := signupData["access_token"].(string)
	subToken := signupData["sub_token"].(string)
	if signupData["role"] != "user" {
		t.Fatalf("expected role=user, got %v", signupData["role"])
	}
	// Verify HttpOnly session cookie was set using cfg.Auth.CookieName.
	var foundCookie bool
	for _, ck := range w.Result().Cookies() {
		if ck.Name == env.cfg.Auth.CookieName && ck.HttpOnly && ck.Value == userTok {
			foundCookie = true
		}
	}
	if !foundCookie {
		t.Fatalf("expected HttpOnly %q cookie to be set on signup", env.cfg.Auth.CookieName)
	}

	// Signin again to test second session (for session revocation test later).
	w, body = env.doJSON(http.MethodPost, api+"/session/signin", "", map[string]any{
		"email":    "alice@example.com",
		"password": "AlicePassword!123",
	})
	mustOK(t, w, body, "user signin")
	secondTok := mustMap(t, body["data"])["access_token"].(string)

	// Verify 404 masking: regular user & unauthenticated probes hitting Console API receive neutral 404!
	unauthConsole := env.doRaw(http.MethodGet, console+"/settings", nil)
	userConsole := env.doRaw(http.MethodGet, console+"/users", map[string]string{env.cfg.Auth.HeaderName: userTok})
	random404 := env.doRaw(http.MethodGet, "/definitely-nonexistent-path", nil)
	if unauthConsole.Code != http.StatusNotFound || userConsole.Code != http.StatusNotFound {
		t.Fatalf("expected 404 masking on console routes: unauth=%d user=%d", unauthConsole.Code, userConsole.Code)
	}
	if unauthConsole.Body.String() != random404.Body.String() || userConsole.Body.String() != random404.Body.String() {
		t.Fatalf("console 404 body must be byte-for-byte identical to unknown path 404")
	}

	// Profile + Prefs + Summary + Plans + Voucher verify
	w, body = env.doJSON(http.MethodGet, api+"/me/profile", userTok, nil)
	mustOK(t, w, body, "me profile")
	if mustMap(t, body["data"])["email"] != "alice@example.com" {
		t.Fatalf("unexpected profile email: %v", body["data"])
	}

	w, body = env.doJSON(http.MethodPost, api+"/me/vouchers/verify", userTok, map[string]any{
		"code":    "SAVE20",
		"plan_id": planID,
		"period":  "monthly",
	})
	mustOK(t, w, body, "verify voucher")
	if int64(mustMap(t, body["data"])["discount_preview_cents"].(float64)) != 400 {
		t.Fatalf("expected 400 cents discount preview (20%% of 2000), got %v", body["data"])
	}

	// Create Order -> Checkout -> Simulate EPay Webhook -> Verify Paid & Active Subscription!
	w, body = env.doJSON(http.MethodPost, api+"/me/orders", userTok, map[string]any{
		"plan_id":      planID,
		"period":       "monthly",
		"voucher_code": "SAVE20",
	})
	mustOK(t, w, body, "create order")
	orderData := mustMap(t, body["data"])
	tradeNo := orderData["trade_no"].(string)
	if int64(orderData["total_amount"].(float64)) != 1600 {
		t.Fatalf("expected total_amount=1600, got %v", orderData["total_amount"])
	}

	w, body = env.doJSON(http.MethodPost, api+"/me/orders/"+tradeNo+"/pay", userTok, map[string]any{
		"gateway_id": gwID,
	})
	mustOK(t, w, body, "pay order")
	payData := mustMap(t, body["data"])
	if payData["mode"] != "redirect" || !strings.Contains(payData["payload"].(string), "epay.example.test") {
		t.Fatalf("unexpected checkout response: %+v", payData)
	}

	// Trigger signed EPay notify callback on {hook}/pay/EPay/:uuid
	notifyParams := map[string]string{
		"pid":          "1001",
		"trade_no":     "EPAY-CB-778899",
		"out_trade_no": tradeNo,
		"type":         "alipay",
		"name":         "CloudMesh",
		"money":        "16.00",
		"trade_status": "TRADE_SUCCESS",
	}
	notifyParams["sign"] = signEPayParams(notifyParams, epayKey)
	notifyParams["sign_type"] = "MD5"
	q := url.Values{}
	for k, v := range notifyParams {
		q.Set(k, v)
	}
	hookW := env.doRaw(http.MethodGet, fmt.Sprintf("%s/pay/EPay/%s?%s", env.cfg.Routes.HookPrefix, gwUUID, q.Encode()), nil)
	if hookW.Code != http.StatusOK || hookW.Body.String() != "success" {
		t.Fatalf("EPay webhook failed: %d %q", hookW.Code, hookW.Body.String())
	}

	// Verify order status transitioned to Completed (3)
	w, body = env.doJSON(http.MethodGet, api+"/me/orders/"+tradeNo+"/state", userTok, nil)
	mustOK(t, w, body, "order state")
	if int(mustMap(t, body["data"])["status"].(float64)) != model.OrderStatusCompleted {
		t.Fatalf("expected completed order status 3, got %v", body["data"])
	}

	// Verify /me/access + /me/endpoints (with ETag/304)
	w, body = env.doJSON(http.MethodGet, api+"/me/access", userTok, nil)
	mustOK(t, w, body, "me access")
	accessData := mustMap(t, body["data"])
	if int64(accessData["plan_id"].(float64)) != planID {
		t.Fatalf("expected active plan_id=%d, got %v", planID, accessData["plan_id"])
	}

	epW := env.doRaw(http.MethodGet, api+"/me/endpoints", map[string]string{env.cfg.Auth.HeaderName: userTok})
	if epW.Code != http.StatusOK {
		t.Fatalf("me endpoints failed: %d %s", epW.Code, epW.Body.String())
	}
	etag := epW.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header on /me/endpoints")
	}
	ep304 := env.doRaw(http.MethodGet, api+"/me/endpoints", map[string]string{
		env.cfg.Auth.HeaderName: userTok,
		"If-None-Match":         etag,
	})
	if ep304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on matching ETag, got %d", ep304.Code)
	}

	// Verify Subscription Feeds across ClashMeta, SingBox, and General
	subBase := env.cfg.Routes.SubPrefix + "/" + subToken

	subClash := env.doRaw(http.MethodGet, subBase+"?flag=clashmeta", nil)
	if subClash.Code != http.StatusOK || !strings.Contains(subClash.Body.String(), "Tokyo VLESS Reality") {
		t.Fatalf("clashmeta subscription failed: %d %s", subClash.Code, subClash.Body.String())
	}
	if subClash.Header().Get("Subscription-Userinfo") == "" {
		t.Fatalf("missing Subscription-Userinfo header")
	}
	if strings.Contains(strings.ToLower(subClash.Header().Get("Content-Disposition")), "xboard") {
		t.Fatalf("brand leak in Content-Disposition: %s", subClash.Header().Get("Content-Disposition"))
	}

	subSing := env.doRaw(http.MethodGet, subBase+"?flag=singbox", nil)
	if subSing.Code != http.StatusOK || !strings.Contains(subSing.Body.String(), "SG SS2022") {
		t.Fatalf("singbox subscription failed: %d %s", subSing.Code, subSing.Body.String())
	}

	subGen := env.doRaw(http.MethodGet, subBase+"?flag=general", nil)
	if subGen.Code != http.StatusOK {
		t.Fatalf("general subscription failed: %d", subGen.Code)
	}
	decodedGen, err := base64.StdEncoding.DecodeString(strings.TrimSpace(subGen.Body.String()))
	if err != nil || !strings.Contains(string(decodedGen), "vless://") {
		t.Fatalf("expected base64 vless URI in general sub, got err=%v body=%q", err, string(decodedGen))
	}

	// Invalid subscription token -> neutral 404
	badSub := env.doRaw(http.MethodGet, env.cfg.Routes.SubPrefix+"/00000000000000000000000000000000", nil)
	if badSub.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid sub token, got %d", badSub.Code)
	}

	// Gift Card Preview -> Redeem -> History
	w, body = env.doJSON(http.MethodPost, api+"/me/cards/preview", userTok, map[string]any{"code": giftCode})
	mustOK(t, w, body, "card preview")
	if mustMap(t, body["data"])["can_redeem"] != true {
		t.Fatalf("expected can_redeem=true, got %v", body["data"])
	}

	w, body = env.doJSON(http.MethodPost, api+"/me/cards/redeem", userTok, map[string]any{"code": giftCode})
	mustOK(t, w, body, "card redeem")

	w, body = env.doJSON(http.MethodGet, api+"/me/profile", userTok, nil)
	mustOK(t, w, body, "profile after redeem")
	if int64(mustMap(t, body["data"])["balance"].(float64)) != 500 {
		t.Fatalf("expected balance=500 after gift card redeem, got %v", body["data"])
	}

	// Ticket Create -> User Reply -> Admin Reply -> Close
	w, body = env.doJSON(http.MethodPost, api+"/me/cases", userTok, map[string]any{
		"subject": "Need help",
		"level":   1,
		"message": "How do I configure Sing-box?",
	})
	mustOK(t, w, body, "create case")
	caseID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, fmt.Sprintf("%s/cases/%d/messages", console, caseID), adminTok, map[string]any{
		"message": "Use the one-click import link from your dashboard.",
	})
	mustOK(t, w, body, "admin reply case")

	// Verify Console case detail marks staff reply as is_mine=true
	w, body = env.doJSON(http.MethodGet, fmt.Sprintf("%s/cases/%d", console, caseID), adminTok, nil)
	mustOK(t, w, body, "console case detail")
	caseMsgs := mustMap(t, body["data"])["messages"].([]any)
	if len(caseMsgs) != 2 || mustMap(t, caseMsgs[1])["is_mine"] != true {
		t.Fatalf("expected admin reply to have is_mine=true in console view, got %+v", caseMsgs)
	}

	w, body = env.doJSON(http.MethodPost, fmt.Sprintf("%s/me/cases/%d/close", api, caseID), userTok, nil)
	mustOK(t, w, body, "close case")

	// Docs with active-plan access block & variable rendering
	w, body = env.doJSON(http.MethodGet, api+"/me/docs/categories", userTok, nil)
	mustOK(t, w, body, "doc categories")

	w, body = env.doJSON(http.MethodGet, fmt.Sprintf("%s/me/docs/%d", api, docID), userTok, nil)
	mustOK(t, w, body, "doc detail")
	docBody := mustMap(t, body["data"])["body"].(string)
	if !strings.Contains(docBody, "CloudMesh") || !strings.Contains(docBody, subToken) {
		t.Fatalf("expected rendered brand and subscribe_url in doc body, got %q", docBody)
	}

	// Active Sessions: list & revoke the second session, then verify second token fails with 401
	w, body = env.doJSON(http.MethodGet, api+"/me/sessions", userTok, nil)
	mustOK(t, w, body, "list sessions")
	sessions := body["data"].([]any)
	if len(sessions) < 2 {
		t.Fatalf("expected at least 2 active sessions, got %d", len(sessions))
	}
	var otherSessID int64
	for _, rawS := range sessions {
		s := mustMap(t, rawS)
		if s["is_current"] == false {
			otherSessID = int64(s["id"].(float64))
			break
		}
	}
	w, body = env.doJSON(http.MethodDelete, fmt.Sprintf("%s/me/sessions/%d", api, otherSessID), userTok, nil)
	mustOK(t, w, body, "revoke session")

	w, _ = env.doJSON(http.MethodGet, api+"/me/status", secondTok, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked session token to get 401, got %d", w.Code)
	}

	// -------------------------------------------------------------------------
	// 3. Console Ops, Metrics, Audit Logs & Migration Inspector
	// -------------------------------------------------------------------------
	w, body = env.doJSON(http.MethodGet, console+"/metrics/overview", adminTok, nil)
	mustOK(t, w, body, "metrics overview")
	if int64(mustMap(t, body["data"])["today_income"].(float64)) != 1600 {
		t.Fatalf("expected today_income=1600, got %v", body["data"])
	}

	w, body = env.doJSON(http.MethodGet, console+"/ops/status", adminTok, nil)
	mustOK(t, w, body, "ops status")

	w, body = env.doJSON(http.MethodGet, console+"/ops/queues", adminTok, nil)
	mustOK(t, w, body, "ops queues")

	w, body = env.doJSON(http.MethodGet, console+"/ops/audit-logs", adminTok, nil)
	mustOK(t, w, body, "ops audit-logs")
	if len(body["data"].([]any)) == 0 {
		t.Fatalf("expected mutating admin requests to be recorded in v2_admin_audit_log")
	}

	// Inspect our own sqlite DB through the Migration Inspector API
	w, body = env.doJSON(http.MethodPost, console+"/migration/inspect", adminTok, map[string]any{
		"driver":       "sqlite",
		"dsn":          env.cfg.Database.DSN,
		"table_prefix": "v2_",
	})
	mustOK(t, w, body, "migration inspect")
	if mustMap(t, body["data"])["ready"] != true {
		t.Fatalf("expected migration inspect ready=true, got %+v", body["data"])
	}
}

func TestIntegration_TwelveVectorStealthVerification(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.APIPrefix = "/a9k"
		cfg.Routes.ConsolePrefix = "/m7q"
		cfg.Routes.SubPrefix = "/f4z"
		cfg.Routes.NodePrefix = "/e2p"
		cfg.Routes.HookPrefix = "/h6v"
		cfg.Routes.AssetPrefix = "/s8d"
		cfg.Auth.HeaderName = "X-Custom-Token"
		cfg.Auth.CookieName = "app_sid"
		cfg.Stealth.ServerHeader = ""
		cfg.Stealth.DecoyMode = "nginx404"
		cfg.Stealth.CORSAllowedOrigins = nil // strict same-origin
		cfg.Stealth.BrandTitle = "Nimbus"
		cfg.Stealth.FaviconSeed = "unique-stealth-deployment-seed"
	})

	// 1. All legacy Xboard/V2Board/scanner paths + unknown paths must return identical neutral 404
	baseline := env.doRaw(http.MethodGet, "/non-existent-random-probe", nil)
	if baseline.Code != http.StatusNotFound {
		t.Fatalf("expected 404 baseline, got %d", baseline.Code)
	}

	legacyProbes := []string{
		"/api/v1/guest/comm/config",
		"/api/v1/server/UniProxy/config",
		"/api/v2/server/config",
		"/assets/admin/.git",
		"/assets/admin/index.html",
		"/theme/Xboard/config.json",
		"/ws",
		"/horizon",
		"/s/0123456789abcdef0123456789abcdef",
		"/s8d/missing.js",
		"/healthz",
		"/a9k/m7q/settings",
		"/e2p/profile",
		"/e2p/stream",
		"/h6v/tg/invalid-secret",
	}

	for _, p := range legacyProbes {
		w := env.doRaw(http.MethodGet, p, map[string]string{"Origin": "https://scanner.evil"})
		if w.Code != http.StatusNotFound {
			t.Errorf("probe %q: expected 404, got %d (body=%q)", p, w.Code, w.Body.String())
		}
		if w.Body.String() != baseline.Body.String() {
			t.Errorf("probe %q: body diverges from baseline 404 (fingerprint oracle!)", p)
		}
		// Zero identifying headers or CORS reflection
		for _, forbidden := range []string{"X-Powered-By", "Via", "Access-Control-Allow-Origin"} {
			if val := w.Header().Get(forbidden); val != "" {
				t.Errorf("probe %q leaked header %s: %q", p, forbidden, val)
			}
		}
		if srv := w.Header().Get("Server"); srv != "" {
			t.Errorf("probe %q leaked Server header: %q", p, srv)
		}
	}

	// 2. Favicon returns 200 valid binary ICO & SVG (zero missing-favicon 404 fingerprint)
	icoW := env.doRaw(http.MethodGet, "/favicon.ico", nil)
	if icoW.Code != http.StatusOK {
		t.Fatalf("expected 200 on /favicon.ico, got %d", icoW.Code)
	}
	icoBytes := icoW.Body.Bytes()
	if len(icoBytes) < 22 || icoBytes[0] != 0 || icoBytes[1] != 0 || icoBytes[2] != 1 || icoBytes[3] != 0 {
		t.Fatalf("invalid ICO magic bytes on /favicon.ico (len=%d)", len(icoBytes))
	}

	svgW := env.doRaw(http.MethodGet, "/favicon.svg", nil)
	if svgW.Code != http.StatusOK || !strings.Contains(svgW.Body.String(), "<svg") {
		t.Fatalf("expected valid SVG on /favicon.svg, got %d", svgW.Code)
	}

	// 3. Root SPA HTML serves neutral title with zero inline config or legacy markers
	rootW := env.doRaw(http.MethodGet, "/", nil)
	if rootW.Code != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", rootW.Code)
	}
	rootHTML := rootW.Body.String()
	if !strings.Contains(rootHTML, "<title>Nimbus</title>") {
		t.Fatalf("expected neutral title Nimbus, got %q", rootHTML)
	}
	if !strings.Contains(rootHTML, `"/s8d/e-main.js"`) {
		t.Fatalf("expected rewritten custom asset prefix /s8d/e-main.js in index.html, got %q", rootHTML)
	}
	lowerHTML := strings.ToLower(rootHTML)
	for _, leak := range []string{"xboard", "v2board", "yabox", "window.settings", "routerbase"} {
		if strings.Contains(lowerHTML, leak) {
			t.Errorf("root HTML leaked forbidden token %q", leak)
		}
	}

	// 4. Static JS bundle has runtime tokens substituted cleanly to custom prefixes
	jsW := env.doRaw(http.MethodGet, "/s8d/e-main.js", nil)
	if jsW.Code != http.StatusOK {
		t.Fatalf("expected 200 on /s8d/e-main.js, got %d", jsW.Code)
	}
	jsBody := jsW.Body.String()
	if strings.Contains(jsBody, "__APP_") {
		t.Fatalf("unreplaced runtime token left in JS bundle: %s", jsBody)
	}
	if !strings.Contains(jsBody, `"/a9k"`) || !strings.Contains(jsBody, `"/m7q"`) || !strings.Contains(jsBody, `"X-Custom-Token"`) {
		t.Fatalf("runtime tokens not replaced properly: %s", jsBody)
	}

	// 5. Migrated stock Xboard settings (app_name="XBoard", app_description="Xboard is best") must NEVER leak on /pub/bootstrap!
	if err := env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"app_name":        "XBoard",
		"app_description": "Xboard is best",
	}); err != nil {
		t.Fatalf("seed legacy Xboard brand settings: %v", err)
	}
	bootW, bootBody := env.doJSON(http.MethodGet, "/a9k/pub/bootstrap", "", nil)
	mustOK(t, bootW, bootBody, "pub bootstrap with migrated xboard settings")
	bootRaw := strings.ToLower(bootW.Body.String())
	for _, leak := range []string{"xboard", "v2board", "yabox"} {
		if strings.Contains(bootRaw, leak) {
			t.Errorf("/pub/bootstrap leaked forbidden brand %q: %s", leak, bootW.Body.String())
		}
	}
	brandMap := mustMap(t, mustMap(t, bootBody["data"])["brand"])
	if brandMap["name"] != "Nimbus" || brandMap["tagline"] != "" {
		t.Errorf("expected sanitized brand {name:Nimbus, tagline:''}, got %+v", brandMap)
	}
}
