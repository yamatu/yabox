package middleware_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/stealth"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
	"yabox/pkg/resp"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func setupMiddlewareDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.Open(config.DatabaseConfig{
		Driver:      "sqlite",
		DSN:         filepath.Join(t.TempDir(), "mw.db"),
		TablePrefix: "v2_",
		LogLevel:    "silent",
	})
	if err != nil {
		t.Fatalf("open db failed: %v", err)
	}
	t.Cleanup(func() { _ = database.Close(db) })
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	return db
}

func issueToken(t *testing.T, db *gorm.DB, userID int64, expiresAt *model.FlexibleTime) (string, uint64) {
	t.Helper()
	plain, hash, err := crypto.GenerateSessionToken()
	if err != nil {
		t.Fatalf("gen token: %v", err)
	}
	pat := model.PersonalAccessToken{
		TokenableType: model.TokenableTypeUser,
		TokenableID:   userID,
		Name:          "test-session",
		Token:         hash,
		ExpiresAt:     expiresAt,
	}
	if err := db.Create(&pat).Error; err != nil {
		t.Fatalf("create pat: %v", err)
	}
	return plain, pat.ID
}

func TestAuthAnd404MaskedConsoleAndAudit(t *testing.T) {
	db := setupMiddlewareDB(t)
	cfg := config.Default()
	cfg.Auth.JWTSecret = "test-jwt-secret-1234567890"
	cfg.Auth.AcceptLegacySanctum = true
	cfg.Stealth.HideConsoleAs404 = true
	cfg.Stealth.DecoyMode = "nginx404"

	responder := stealth.NewResponder(cfg)
	authMW, err := middleware.NewAuthMiddleware(db, cfg, responder)
	if err != nil {
		t.Fatalf("NewAuthMiddleware failed: %v", err)
	}

	normalUser := model.User{Email: "user@example.com", Password: "h", UUID: "u1", Token: "t1"}
	adminUser := model.User{Email: "admin@example.com", Password: "h", UUID: "u2", Token: "t2", IsAdmin: true}
	bannedUser := model.User{Email: "banned@example.com", Password: "h", UUID: "u3", Token: "t3", Banned: true}
	for _, u := range []*model.User{&normalUser, &adminUser, &bannedUser} {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("create user failed: %v", err)
		}
	}

	userTok, userPatID := issueToken(t, db, normalUser.ID, nil)
	adminTok, _ := issueToken(t, db, adminUser.ID, nil)
	bannedTok, _ := issueToken(t, db, bannedUser.ID, nil)
	past := model.NewFlexibleTime(time.Now().Add(-time.Hour))
	expiredTok, _ := issueToken(t, db, normalUser.ID, &past)

	r := gin.New()
	r.Use(responder.HeadersMiddleware())
	r.GET("/gw/me/profile", authMW.UserAuth(), func(c *gin.Context) {
		resp.OK(c, gin.H{"uid": middleware.UserID(c), "tid": middleware.CurrentTokenID(c)})
	})
	r.POST("/gw/ops/settings", authMW.AdminAuth(), middleware.AdminAudit(db), func(c *gin.Context) {
		var body map[string]any
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "bad json")
			return
		}
		resp.OK(c, gin.H{"received_keys": len(body)})
	})
	r.NoRoute(responder.NeutralNotFound)

	// 1. UserAuth via custom header
	req := httptest.NewRequest(http.MethodGet, "/gw/me/profile", nil)
	req.Header.Set("X-Session-Token", userTok)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"uid":1`) {
		t.Fatalf("UserAuth custom header failed: code=%d body=%s", w.Code, w.Body.String())
	}

	// 2. UserAuth via HttpOnly cookie + Sanctum {id}|token format
	reqCookie := httptest.NewRequest(http.MethodGet, "/gw/me/profile", nil)
	reqCookie.AddCookie(&http.Cookie{Name: "sid", Value: "1|" + userTok})
	if userPatID != 1 {
		reqCookie = httptest.NewRequest(http.MethodGet, "/gw/me/profile", nil)
		reqCookie.AddCookie(&http.Cookie{Name: "sid", Value: userTok})
	}
	wCookie := httptest.NewRecorder()
	r.ServeHTTP(wCookie, reqCookie)
	if wCookie.Code != http.StatusOK {
		t.Fatalf("UserAuth cookie failed: code=%d body=%s", wCookie.Code, wCookie.Body.String())
	}

	// 3. Expired token -> 401; Banned user -> 403 ACCOUNT_DISABLED
	reqExp := httptest.NewRequest(http.MethodGet, "/gw/me/profile", nil)
	reqExp.Header.Set("Authorization", "Bearer "+expiredTok)
	wExp := httptest.NewRecorder()
	r.ServeHTTP(wExp, reqExp)
	if wExp.Code != http.StatusUnauthorized {
		t.Fatalf("expired token got %d, want 401", wExp.Code)
	}

	reqBan := httptest.NewRequest(http.MethodGet, "/gw/me/profile", nil)
	reqBan.Header.Set("X-Session-Token", bannedTok)
	wBan := httptest.NewRecorder()
	r.ServeHTTP(wBan, reqBan)
	if wBan.Code != http.StatusForbidden || !strings.Contains(wBan.Body.String(), resp.CodeAccountDisabled) {
		t.Fatalf("banned user got code=%d body=%s", wBan.Code, wBan.Body.String())
	}

	// 4. Console 404 masking: unauthenticated & non-admin match NoRoute byte-for-byte!
	wBaseline := httptest.NewRecorder()
	r.ServeHTTP(wBaseline, httptest.NewRequest(http.MethodPost, "/gw/nonexistent-console/settings", nil))

	wUnauth := httptest.NewRecorder()
	r.ServeHTTP(wUnauth, httptest.NewRequest(http.MethodPost, "/gw/ops/settings", nil))
	if wUnauth.Code != http.StatusNotFound || wUnauth.Body.String() != wBaseline.Body.String() {
		t.Fatalf("unauth console probe leaked oracle: code=%d body=%q", wUnauth.Code, wUnauth.Body.String())
	}

	reqNonAdmin := httptest.NewRequest(http.MethodPost, "/gw/ops/settings", nil)
	reqNonAdmin.Header.Set("X-Session-Token", userTok)
	wNonAdmin := httptest.NewRecorder()
	r.ServeHTTP(wNonAdmin, reqNonAdmin)
	if wNonAdmin.Code != http.StatusNotFound || wNonAdmin.Body.String() != wBaseline.Body.String() {
		t.Fatalf("non-admin console probe leaked oracle: code=%d", wNonAdmin.Code)
	}

	// 5. Admin mutation succeeds AND logs redacted payload into v2_admin_audit_log
	payload := `{"app_name":"Acme","email_password":"my-smtp-secret","nested":{"private_key":"-----BEGIN KEY-----","safe":"ok"}}`
	reqAdmin := httptest.NewRequest(http.MethodPost, "/gw/ops/settings?token=leakme", bytes.NewBufferString(payload))
	reqAdmin.Header.Set("X-Session-Token", adminTok)
	reqAdmin.Header.Set("Content-Type", "application/json")
	wAdmin := httptest.NewRecorder()
	r.ServeHTTP(wAdmin, reqAdmin)
	if wAdmin.Code != http.StatusOK || !strings.Contains(wAdmin.Body.String(), `"received_keys":3`) {
		t.Fatalf("admin mutation failed: code=%d body=%s", wAdmin.Code, wAdmin.Body.String())
	}

	var auditLog model.AdminAuditLog
	if err := db.First(&auditLog).Error; err != nil {
		t.Fatalf("expected audit log row, err=%v", err)
	}
	if auditLog.AdminID != adminUser.ID || auditLog.RequestData == nil {
		t.Fatalf("unexpected audit log: %+v", auditLog)
	}
	if strings.Contains(*auditLog.RequestData, "my-smtp-secret") || strings.Contains(*auditLog.RequestData, "BEGIN KEY") {
		t.Fatalf("audit log leaked secrets: %s", *auditLog.RequestData)
	}
	if strings.Contains(auditLog.URI, "leakme") {
		t.Fatalf("audit log URI leaked query token: %s", auditLog.URI)
	}
	var parsedAudit map[string]any
	if err := json.Unmarshal([]byte(*auditLog.RequestData), &parsedAudit); err != nil {
		t.Fatalf("redacted audit payload is not valid JSON: %v", err)
	}
	if parsedAudit["email_password"] != "[REDACTED]" || parsedAudit["app_name"] != "Acme" {
		t.Fatalf("unexpected redacted audit payload: %+v", parsedAudit)
	}
}

type staticSettings map[string]string

func (s staticSettings) GetString(_ context.Context, key, def string) string {
	if v, ok := s[key]; ok {
		return v
	}
	return def
}
func (s staticSettings) GetBool(_ context.Context, _ string, def bool) bool { return def }
func (s staticSettings) GetInt(_ context.Context, _ string, def int) int    { return def }

func TestNodeAuthBeforeValidationAndLegacyBridgeGates(t *testing.T) {
	db := setupMiddlewareDB(t)
	cfg := config.Default()
	cfg.LegacyBridge.NodeBridge = config.LegacyNodeBridgeConfig{
		Enabled:       true,
		AllowedHosts:  []string{"sync.internal.example"},
		AllowedCIDRs:  []string{"10.20.0.0/16"},
		RequireHeader: "X-Sync-Gate",
		RequireValue:  "gate-secret",
	}

	responder := stealth.NewResponder(cfg)
	settings := staticSettings{"server_token": "shared-node-secret-123456"}
	nodeMW, err := middleware.NewNodeAuthMiddleware(db, cfg, settings, responder)
	if err != nil {
		t.Fatalf("NewNodeAuthMiddleware failed: %v", err)
	}

	machine := model.ServerMachine{Name: "vps-1", Token: "machine-secret-999", IsActive: true}
	if err := db.Create(&machine).Error; err != nil {
		t.Fatalf("create machine: %v", err)
	}
	srv := model.Server{
		Type:       model.ProtocolVLESS,
		Name:       "Node 1",
		MachineID:  &machine.ID,
		Rate:       1.0,
		Host:       "n1.example.com",
		Port:       "443",
		ServerPort: 443,
		Show:       true,
	}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatalf("create server: %v", err)
	}

	r := gin.New()
	r.GET("/edge/profile", nodeMW.EdgeAuth(middleware.NodeAuthOptions{}), func(c *gin.Context) {
		resp.OK(c, gin.H{
			"node_id": middleware.CurrentNode(c).ID,
			"mode":    middleware.NodeAuthMode(c),
		})
	})
	r.GET("/api/v1/server/UniProxy/config",
		nodeMW.LegacyNodeBridgeGate("legacy_v1_uniproxy"),
		nodeMW.EdgeAuth(middleware.NodeAuthOptions{}),
		func(c *gin.Context) {
			resp.OK(c, gin.H{"channel": middleware.NodeSyncChannel(c)})
		},
	)

	// 1. Missing token -> neutral 404 (never 422!)
	wNoAuth := httptest.NewRecorder()
	r.ServeHTTP(wNoAuth, httptest.NewRequest(http.MethodGet, "/edge/profile", nil))
	if wNoAuth.Code != http.StatusNotFound {
		t.Fatalf("unauthenticated node call returned %d, want 404", wNoAuth.Code)
	}

	// 2. Single-node auth succeeds
	reqSingle := httptest.NewRequest(http.MethodGet, "/edge/profile?node_id=1", nil)
	reqSingle.Header.Set("X-Edge-Token", "shared-node-secret-123456")
	wSingle := httptest.NewRecorder()
	r.ServeHTTP(wSingle, reqSingle)
	if wSingle.Code != http.StatusOK || !strings.Contains(wSingle.Body.String(), `"mode":"single"`) {
		t.Fatalf("single-node auth failed: code=%d body=%s", wSingle.Code, wSingle.Body.String())
	}

	// 3. Machine-mode auth succeeds
	reqMach := httptest.NewRequest(http.MethodGet, "/edge/profile?machine_id=1&node_id=1", nil)
	reqMach.Header.Set("X-Edge-Token", "machine-secret-999")
	wMach := httptest.NewRecorder()
	r.ServeHTTP(wMach, reqMach)
	if wMach.Code != http.StatusOK || !strings.Contains(wMach.Body.String(), `"mode":"machine"`) {
		t.Fatalf("machine-mode auth failed: code=%d body=%s", wMach.Code, wMach.Body.String())
	}

	// 4. Legacy bridge rejects wrong host / wrong IP / missing gate header with neutral 404
	reqBadHost := httptest.NewRequest(http.MethodGet, "/api/v1/server/UniProxy/config?node_id=1&token=shared-node-secret-123456", nil)
	reqBadHost.Host = "public.panel.example"
	reqBadHost.RemoteAddr = "10.20.1.5:5555"
	reqBadHost.Header.Set("X-Sync-Gate", "gate-secret")
	wBadHost := httptest.NewRecorder()
	r.ServeHTTP(wBadHost, reqBadHost)
	if wBadHost.Code != http.StatusNotFound {
		t.Fatalf("legacy bridge with wrong host got %d, want 404", wBadHost.Code)
	}

	// 5. Legacy bridge succeeds when ALL gates + token match
	reqGoodBridge := httptest.NewRequest(http.MethodGet, "/api/v1/server/UniProxy/config?node_id=1&token=shared-node-secret-123456", nil)
	reqGoodBridge.Host = "sync.internal.example:443"
	reqGoodBridge.RemoteAddr = "10.20.1.5:5555"
	reqGoodBridge.Header.Set("X-Sync-Gate", "gate-secret")
	wGoodBridge := httptest.NewRecorder()
	r.ServeHTTP(wGoodBridge, reqGoodBridge)
	if wGoodBridge.Code != http.StatusOK || !strings.Contains(wGoodBridge.Body.String(), `"legacy_v1_uniproxy"`) {
		t.Fatalf("legacy bridge valid request failed: code=%d body=%s", wGoodBridge.Code, wGoodBridge.Body.String())
	}
}

func TestRateLimiterStrictCORSAndLocale(t *testing.T) {
	store := cache.NewMemoryStore("rltest:")
	defer store.Close()

	rl := middleware.NewRateLimiter(store)
	cfgDefault := config.Default()

	r := gin.New()
	r.Use(middleware.StrictCORS(cfgDefault), middleware.LanguageNegotiation())
	r.GET("/limited", rl.ByIP("test", 2, time.Minute), func(c *gin.Context) {
		resp.OK(c, gin.H{"locale": middleware.CurrentLocale(c)})
	})

	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/limited", nil)
		req.RemoteAddr = "198.51.100.42:1234"
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Accept-Language", "zh-CN,en;q=0.8")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("default StrictCORS must omit ACAO header")
		}
		if i <= 2 {
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"zh-CN"`) {
				t.Fatalf("req %d failed: code=%d body=%s", i, w.Code, w.Body.String())
			}
		} else {
			if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
				t.Fatalf("req 3 should be rate limited (429 + Retry-After), got code=%d", w.Code)
			}
		}
	}

	// Explicit allowlist CORS emits headers only for matching Origin.
	cfgAllow := config.Default()
	cfgAllow.Stealth.CORSAllowedOrigins = []string{"https://app.example.com"}
	rCORS := gin.New()
	rCORS.Use(middleware.StrictCORS(cfgAllow))
	rCORS.GET("/ping", func(c *gin.Context) { resp.OK(c, true) })

	reqMatch := httptest.NewRequest(http.MethodOptions, "/ping", nil)
	reqMatch.Header.Set("Origin", "https://app.example.com")
	wMatch := httptest.NewRecorder()
	rCORS.ServeHTTP(wMatch, reqMatch)
	if wMatch.Code != http.StatusNoContent || wMatch.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("matching CORS origin failed: code=%d acao=%q", wMatch.Code, wMatch.Header().Get("Access-Control-Allow-Origin"))
	}
}
