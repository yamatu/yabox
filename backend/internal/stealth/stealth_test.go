package stealth_test

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/stealth"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestStealthHeaderStrippingAndNeutral404(t *testing.T) {
	cfg := config.Default()
	cfg.Stealth.ServerHeader = ""
	cfg.Stealth.DecoyMode = "nginx404"
	responder := stealth.NewResponder(cfg)

	r := gin.New()
	r.Use(responder.HeadersMiddleware(), responder.Recovery())
	r.GET("/ok", func(c *gin.Context) {
		c.Header("X-Powered-By", "PHP/8.2")
		c.Header("Via", "1.1 Caddy")
		c.Header("Server", "swoole-http-server")
		c.String(http.StatusOK, "hello")
	})
	r.GET("/panic", func(c *gin.Context) {
		panic("boom sensitive stack")
	})
	r.NoRoute(responder.NeutralNotFound)
	r.NoMethod(responder.NoMethod)

	// 1. Header sanitizer strips X-Powered-By, Via, and Server
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if w.Header().Get("X-Powered-By") != "" || w.Header().Get("Via") != "" || w.Header().Get("Server") != "" {
		t.Fatalf("identifying headers were not stripped: %+v", w.Header())
	}

	// 2. Neutral 404 has identical body across arbitrary paths and zero CORS headers
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/guest/comm/config", nil))
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/random-unknown-path-999", nil))
	if w1.Code != http.StatusNotFound || w2.Code != http.StatusNotFound {
		t.Fatalf("codes = %d, %d; want 404", w1.Code, w2.Code)
	}
	if w1.Body.String() != w2.Body.String() {
		t.Fatal("expected identical 404 body for legacy and unknown paths")
	}
	if !strings.Contains(w1.Body.String(), "404 Not Found") || strings.Contains(w1.Body.String(), "guest/comm/config") {
		t.Fatalf("unexpected nginx404 body: %q", w1.Body.String())
	}
	if w1.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("NeutralNotFound must not emit CORS headers")
	}

	// 3. Recovery hides stack traces and panic messages
	wp := httptest.NewRecorder()
	r.ServeHTTP(wp, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if wp.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", wp.Code)
	}
	if strings.Contains(wp.Body.String(), "boom sensitive stack") {
		t.Fatal("Recovery leaked panic text to client")
	}
}

func TestFaviconUniquenessAndValidICO(t *testing.T) {
	cfgA := config.Default()
	cfgA.Stealth.FaviconSeed = "deployment-seed-alpha"
	favA := stealth.NewFaviconHandler(cfgA)

	cfgB := config.Default()
	cfgB.Stealth.FaviconSeed = "deployment-seed-beta"
	favB := stealth.NewFaviconHandler(cfgB)

	if bytes.Equal(favA.SVGBytes(), favB.SVGBytes()) {
		t.Fatal("different seeds must generate distinct SVGs")
	}
	if bytes.Equal(favA.ICOBytes(), favB.ICOBytes()) {
		t.Fatal("different seeds must generate distinct ICOs")
	}
	if !strings.HasPrefix(string(favA.SVGBytes()), "<svg ") {
		t.Fatal("invalid SVG output")
	}

	// Validate ICO binary header (ICONDIR + ICONDIRENTRY + BITMAPINFOHEADER)
	ico := favA.ICOBytes()
	if len(ico) != 6+16+40+(16*16*4)+(16*4) {
		t.Fatalf("unexpected ICO size: %d", len(ico))
	}
	if binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 || binary.LittleEndian.Uint16(ico[4:6]) != 1 {
		t.Fatal("invalid ICONDIR header")
	}
	if ico[6] != 16 || ico[7] != 16 {
		t.Fatalf("expected 16x16 ICO dimensions, got %dx%d", ico[6], ico[7])
	}

	// Custom favicon path override
	customPath := filepath.Join(t.TempDir(), "custom.svg")
	customSVG := `<svg xmlns="http://www.w3.org/2000/svg"><circle r="10"/></svg>`
	if err := os.WriteFile(customPath, []byte(customSVG), 0o600); err != nil {
		t.Fatalf("write custom svg failed: %v", err)
	}
	cfgCustom := config.Default()
	cfgCustom.Stealth.FaviconPath = customPath
	favCustom := stealth.NewFaviconHandler(cfgCustom)
	if string(favCustom.SVGBytes()) != customSVG {
		t.Fatal("expected custom favicon_path SVG to be served")
	}
}

func TestSPATokenReplacementTitleGuardAndRouteIsolation(t *testing.T) {
	cfg := config.Default()
	cfg.Routes.APIPrefix = "/x9api"
	cfg.Routes.ConsolePrefix = "/x9ctrl"
	cfg.Routes.AssetPrefix = "/bundle"
	cfg.Auth.HeaderName = "X-Custom-Auth"
	cfg.Stealth.BrandTitle = "Cloud Portal"
	cfg.Stealth.ConsoleIPAllowlist = []string{"127.0.0.1/32"}

	distFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte(`<!doctype html><html><head><title>Portal</title><script type="module" src="/static/e-abc123.js"></script></head><body><div id="root"></div></body></html>`),
		},
		"static/e-abc123.js": &fstest.MapFile{
			Data: []byte(`const a="__APP_API_PREFIX__",b="__APP_CONSOLE_PREFIX__",c="__APP_AUTH_HEADER__";`),
		},
		".git": &fstest.MapFile{
			Data: []byte(`gitdir: leak`),
		},
	}

	// Simulate an Xboard DB whose app_name is still "XBoard" -> must be blocked and fall back to BrandTitle!
	liveTitle := "XBoard"
	responder := stealth.NewResponder(cfg)
	spa, err := stealth.NewSPAHandlerFromFS(cfg, responder, func() string { return liveTitle }, distFS, nil)
	if err != nil {
		t.Fatalf("NewSPAHandlerFromFS failed: %v", err)
	}

	r := gin.New()
	r.Use(responder.HeadersMiddleware())
	r.GET(cfg.Routes.AssetPrefix+"/*filepath", spa.ServeAsset)
	r.NoRoute(spa.HandleNoRoute)

	// 1. JS entry bundle has runtime tokens substituted and served under remapped AssetPrefix
	wJS := httptest.NewRecorder()
	r.ServeHTTP(wJS, httptest.NewRequest(http.MethodGet, "/bundle/e-abc123.js", nil))
	if wJS.Code != http.StatusOK {
		t.Fatalf("JS asset status = %d, want 200", wJS.Code)
	}
	jsBody := wJS.Body.String()
	if !strings.Contains(jsBody, `"/x9api"`) || !strings.Contains(jsBody, `"/x9ctrl"`) || !strings.Contains(jsBody, `"X-Custom-Auth"`) {
		t.Fatalf("runtime tokens not substituted in JS bundle: %s", jsBody)
	}
	if strings.Contains(jsBody, "__APP_") {
		t.Fatalf("leftover placeholder token in JS bundle: %s", jsBody)
	}

	// 2. Root index.html blocks literal "XBoard" title, rewrites /static/ -> /bundle/, injects favicon
	wRoot := httptest.NewRecorder()
	r.ServeHTTP(wRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if wRoot.Code != http.StatusOK {
		t.Fatalf("root status = %d, want 200", wRoot.Code)
	}
	htmlBody := wRoot.Body.String()
	if strings.Contains(htmlBody, "XBoard") || !strings.Contains(htmlBody, "<title>Cloud Portal</title>") {
		t.Fatalf("title safeguard failed: %s", htmlBody)
	}
	if !strings.Contains(htmlBody, `/bundle/e-abc123.js`) || !strings.Contains(htmlBody, `/favicon.svg`) {
		t.Fatalf("expected rewritten asset prefix and favicon link in HTML: %s", htmlBody)
	}

	// Live custom title takes effect dynamically
	liveTitle = "Acme Network"
	wRoot2 := httptest.NewRecorder()
	r.ServeHTTP(wRoot2, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if !strings.Contains(wRoot2.Body.String(), "<title>Acme Network</title>") {
		t.Fatalf("expected dynamic custom title, got: %s", wRoot2.Body.String())
	}

	// 3. Strict route isolation: legacy & probe paths + missing assets ALWAYS hit NeutralNotFound
	blockedPaths := []string{
		"/api/v1/guest/comm/config",
		"/api/v2/admin/config/fetch",
		"/assets/admin/.git",
		"/theme/Xboard/config.json",
		"/ws",
		"/bundle/does-not-exist.js",
		"/.git",
		"/random-nonexistent",
	}
	for _, p := range blockedPaths {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("path %q returned %d, want 404 NeutralNotFound", p, w.Code)
		}
	}

	// 4. Console IP allowlist: 127.0.0.1 allowed, 203.0.113.5 receives NeutralNotFound
	reqAllowed := httptest.NewRequest(http.MethodGet, "/x9ctrl/users", nil)
	reqAllowed.RemoteAddr = "127.0.0.1:12345"
	wAllow := httptest.NewRecorder()
	r.ServeHTTP(wAllow, reqAllowed)
	if wAllow.Code != http.StatusOK {
		t.Fatalf("allowlisted console IP got %d, want 200", wAllow.Code)
	}

	reqDenied := httptest.NewRequest(http.MethodGet, "/x9ctrl/users", nil)
	reqDenied.RemoteAddr = "203.0.113.5:12345"
	wDeny := httptest.NewRecorder()
	r.ServeHTTP(wDeny, reqDenied)
	if wDeny.Code != http.StatusNotFound {
		t.Fatalf("non-allowlisted console IP got %d, want 404", wDeny.Code)
	}
}
