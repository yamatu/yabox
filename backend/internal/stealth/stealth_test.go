package stealth_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestSPACustomAssetPrefixRewritesBundleAndCSS(t *testing.T) {
	rawIndex := `<!doctype html><html><head><title>Portal</title><link rel="stylesheet" href="/static/a-4wKiOr4m.css" /><link rel='modulepreload' href='/static/c-DxmGWIRO.js' /><script type="module" src="/static/e-bGtUq01Y.js"></script></head><body><div id="root"></div></body></html>`
	rawJS := `const __vite__mapDeps=(i,m=__vite__mapDeps,d=(m.f||(m.f=["static/c-DAxv-v9Z.js","static/e-bGtUq01Y.js","static/a-4wKiOr4m.css"])))=>i.map(i=>d[i]);const a="/static/logo.png",b='/static/icon.svg',c=` + "`/static/${n}.png`" + `,d='static/extra.js',e=` + "`static/${m}.js`" + `,api="__APP_API_PREFIX__",ctl="__APP_CONSOLE_PREFIX__",hdr="__APP_AUTH_HEADER__",keep="/other/static/keep.js";`
	rawMJS := `export const deps=["static/helper.mjs","/static/data.json"];`
	rawCSS := `@font-face{font-family:Inter;src:url(/static/font.woff2) format("woff2");}.hero{background:url("/static/hero.png");}.card{background:url('/static/card.webp');}`
	rawBin := []byte{0x77, 0x4f, 0x46, 0x32, '"', '/', 's', 't', 'a', 't', 'i', 'c', '/', 'x', '"'}

	distFS := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte(rawIndex)},
		"static/c-DxmGWIRO.js": &fstest.MapFile{Data: []byte(rawJS)},
		"static/worker.mjs":   &fstest.MapFile{Data: []byte(rawMJS)},
		"static/a-4wKiOr4m.css": &fstest.MapFile{Data: []byte(rawCSS)},
		"static/font.woff2":   &fstest.MapFile{Data: append([]byte(nil), rawBin...)},
	}

	cfg := config.Default()
	cfg.Routes.APIPrefix = "/e839c229"
	cfg.Routes.ConsolePrefix = "/8bd2944f"
	cfg.Routes.AssetPrefix = "/fd4524bb"
	cfg.Auth.HeaderName = "X-Session-Token"
	cfg.Stealth.DecoyMode = "nginx404"

	responder := stealth.NewResponder(cfg)
	spa, err := stealth.NewSPAHandlerFromFS(cfg, responder, nil, distFS, nil)
	if err != nil {
		t.Fatalf("NewSPAHandlerFromFS failed: %v", err)
	}

	r := gin.New()
	r.Use(responder.HeadersMiddleware())
	r.GET(cfg.Routes.AssetPrefix+"/*filepath", spa.ServeAsset)
	r.HEAD(cfg.Routes.AssetPrefix+"/*filepath", spa.ServeAsset)
	r.GET(cfg.Routes.ConsolePrefix, spa.ServeConsole)
	r.GET(cfg.Routes.ConsolePrefix+"/*path", spa.ServeConsole)
	r.NoRoute(spa.HandleNoRoute)

	// 1. index.html rewrites /static/... -> /fd4524bb/... on both portal and lazy console routes
	for _, route := range []string{"/", "/8bd2944f/releases"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", route, w.Code)
		}
		body := w.Body.String()
		for _, want := range []string{
			`href="/fd4524bb/a-4wKiOr4m.css"`,
			`href='/fd4524bb/c-DxmGWIRO.js'`,
			`src="/fd4524bb/e-bGtUq01Y.js"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing %q in HTML: %s", route, want, body)
			}
		}
		if strings.Contains(body, "/static/") {
			t.Errorf("GET %s leaked unrewritten /static/ in HTML: %s", route, body)
		}
	}

	// 2. Compiled JS chunk rewrites __vite__mapDeps ("static/...") and quoted "/static/..." while serving under /fd4524bb/...
	wJS := httptest.NewRecorder()
	r.ServeHTTP(wJS, httptest.NewRequest(http.MethodGet, "/fd4524bb/c-DxmGWIRO.js", nil))
	if wJS.Code != http.StatusOK {
		t.Fatalf("GET /fd4524bb/c-DxmGWIRO.js status = %d, want 200", wJS.Code)
	}
	if ct := wJS.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("JS Content-Type = %q, want application/javascript; charset=utf-8", ct)
	}
	jsBody := wJS.Body.String()
	wantJS := `const __vite__mapDeps=(i,m=__vite__mapDeps,d=(m.f||(m.f=["fd4524bb/c-DAxv-v9Z.js","fd4524bb/e-bGtUq01Y.js","fd4524bb/a-4wKiOr4m.css"])))=>i.map(i=>d[i]);const a="/fd4524bb/logo.png",b='/fd4524bb/icon.svg',c=` + "`/fd4524bb/${n}.png`" + `,d='fd4524bb/extra.js',e=` + "`fd4524bb/${m}.js`" + `,api="/e839c229",ctl="/8bd2944f",hdr="X-Session-Token",keep="/other/static/keep.js";`
	if jsBody != wantJS {
		t.Fatalf("rewritten JS mismatch:\n got: %s\nwant: %s", jsBody, wantJS)
	}
	if wJS.Body.Len() != len(wantJS) {
		t.Fatalf("served JS length = %d, want rewritten length %d", wJS.Body.Len(), len(wantJS))
	}
	etag := wJS.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on rewritten JS asset")
	}
	// Matching ETag returns 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, "/fd4524bb/c-DxmGWIRO.js", nil)
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	r.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("conditional JS GET status = %d, want 304", w304.Code)
	}

	// 3. .mjs bundle is also rewritten cleanly
	wMJS := httptest.NewRecorder()
	r.ServeHTTP(wMJS, httptest.NewRequest(http.MethodGet, "/fd4524bb/worker.mjs", nil))
	if wMJS.Code != http.StatusOK {
		t.Fatalf("GET /fd4524bb/worker.mjs status = %d, want 200", wMJS.Code)
	}
	wantMJS := `export const deps=["fd4524bb/helper.mjs","/fd4524bb/data.json"];`
	if wMJS.Body.String() != wantMJS {
		t.Fatalf("rewritten MJS = %q, want %q", wMJS.Body.String(), wantMJS)
	}

	// 4. CSS url(/static/...) / url("/static/...") / url('/static/...') are rewritten cleanly
	wCSS := httptest.NewRecorder()
	r.ServeHTTP(wCSS, httptest.NewRequest(http.MethodGet, "/fd4524bb/a-4wKiOr4m.css", nil))
	if wCSS.Code != http.StatusOK {
		t.Fatalf("GET /fd4524bb/a-4wKiOr4m.css status = %d, want 200", wCSS.Code)
	}
	if ct := wCSS.Header().Get("Content-Type"); ct != "text/css; charset=utf-8" {
		t.Fatalf("CSS Content-Type = %q, want text/css; charset=utf-8", ct)
	}
	wantCSS := `@font-face{font-family:Inter;src:url(/fd4524bb/font.woff2) format("woff2");}.hero{background:url("/fd4524bb/hero.png");}.card{background:url('/fd4524bb/card.webp');}`
	if wCSS.Body.String() != wantCSS {
		t.Fatalf("rewritten CSS mismatch:\n got: %s\nwant: %s", wCSS.Body.String(), wantCSS)
	}

	// 5. Binary assets under /fd4524bb/... are served unmodified
	wBin := httptest.NewRecorder()
	r.ServeHTTP(wBin, httptest.NewRequest(http.MethodGet, "/fd4524bb/font.woff2", nil))
	if wBin.Code != http.StatusOK || !bytes.Equal(wBin.Body.Bytes(), rawBin) {
		t.Fatalf("binary asset corrupted: code=%d got=%x want=%x", wBin.Code, wBin.Body.Bytes(), rawBin)
	}

	// 6. Stealth invariant: requests to /static/... MUST still return identical neutral 404 when AssetPrefix != "/static"
	wUnknown := httptest.NewRecorder()
	r.ServeHTTP(wUnknown, httptest.NewRequest(http.MethodGet, "/nonexistent-probe-xyz", nil))
	if wUnknown.Code != http.StatusNotFound {
		t.Fatalf("probe status = %d, want 404", wUnknown.Code)
	}
	for _, legacyStatic := range []string{
		"/static/c-DxmGWIRO.js",
		"/static/c-DAxv-v9Z.js",
		"/static/a-4wKiOr4m.css",
		"/static/font.woff2",
		"/fd4524bb/does-not-exist.js",
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, legacyStatic, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404 NeutralNotFound", legacyStatic, w.Code)
		}
		if w.Body.String() != wUnknown.Body.String() {
			t.Errorf("GET %s 404 body differs from neutral 404", legacyStatic)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("GET %s leaked CORS header on 404", legacyStatic)
		}
	}

	// 7. Unnormalized AssetPrefix (missing leading slash / trailing slash) normalizes identically,
	// and default "/static" preserves original asset references with a distinct ETag.
	cfgUnnorm := config.Default()
	cfgUnnorm.Routes.APIPrefix = cfg.Routes.APIPrefix
	cfgUnnorm.Routes.ConsolePrefix = cfg.Routes.ConsolePrefix
	cfgUnnorm.Routes.AssetPrefix = "fd4524bb/"
	cfgUnnorm.Auth.HeaderName = cfg.Auth.HeaderName
	spaUnnorm, err := stealth.NewSPAHandlerFromFS(cfgUnnorm, stealth.NewResponder(cfgUnnorm), nil, distFS, nil)
	if err != nil {
		t.Fatalf("NewSPAHandlerFromFS(unnormalized) failed: %v", err)
	}
	if gotBytes, _, ok := spaUnnorm.Asset("/fd4524bb/c-DxmGWIRO.js"); !ok || string(gotBytes) != wantJS {
		t.Fatalf("unnormalized asset prefix did not produce identical JS: ok=%v got=%q", ok, string(gotBytes))
	}

	cfgDefault := config.Default()
	cfgDefault.Routes.APIPrefix = cfg.Routes.APIPrefix
	cfgDefault.Routes.ConsolePrefix = cfg.Routes.ConsolePrefix
	cfgDefault.Auth.HeaderName = cfg.Auth.HeaderName
	spaDefault, err := stealth.NewSPAHandlerFromFS(cfgDefault, stealth.NewResponder(cfgDefault), nil, distFS, nil)
	if err != nil {
		t.Fatalf("NewSPAHandlerFromFS(default) failed: %v", err)
	}
	rDef := gin.New()
	rDef.GET("/static/*filepath", spaDefault.ServeAsset)
	wDefJS := httptest.NewRecorder()
	rDef.ServeHTTP(wDefJS, httptest.NewRequest(http.MethodGet, "/static/c-DxmGWIRO.js", nil))
	if wDefJS.Code != http.StatusOK {
		t.Fatalf("default /static JS status = %d, want 200", wDefJS.Code)
	}
	if !strings.Contains(wDefJS.Body.String(), `"static/c-DAxv-v9Z.js"`) || !strings.Contains(wDefJS.Body.String(), `"/static/logo.png"`) {
		t.Fatalf("default /static unexpectedly rewrote JS: %s", wDefJS.Body.String())
	}
	if wDefJS.Header().Get("ETag") == etag {
		t.Fatalf("expected rewritten asset ETag %s to differ from default /static ETag", etag)
	}
}

type mapFaviconSettings map[string]string

func (m mapFaviconSettings) GetString(_ context.Context, key, def string) string {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

func makeMinimalPNG() []byte {
	// Valid 1x1 transparent PNG
	b, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
	return b
}

func TestFaviconLiveHotReloadValidationConcurrencyAndSPA(t *testing.T) {
	cfg := config.Default()
	cfg.Stealth.FaviconSeed = "initial-seed-001"
	fav := stealth.NewFaviconHandler(cfg)

	initState := fav.State()
	initSVG := fav.SVGBytes()
	initICO := fav.ICOBytes()
	if initState.Mode != stealth.FaviconModeGenerated || !initState.SeedSet || initState.Version == "" || initState.ETag == "" {
		t.Fatalf("unexpected initial state: %+v", initState)
	}
	if initState.FaviconURL != "/favicon.svg?v="+initState.Version || initState.ICOURL != "/favicon.ico?v="+initState.Version {
		t.Fatalf("unexpected initial URLs: %+v", initState)
	}

	// 1. Live RegenerateSeed changes SVG, ICO, Version, ETag, and IconHash immediately
	regenState := fav.RegenerateSeed("")
	if regenState.Mode != stealth.FaviconModeGenerated || regenState.Version == initState.Version || regenState.ETag == initState.ETag {
		t.Fatalf("RegenerateSeed did not change version/etag: init=%+v regen=%+v", initState, regenState)
	}
	if bytes.Equal(fav.SVGBytes(), initSVG) || bytes.Equal(fav.ICOBytes(), initICO) {
		t.Fatal("RegenerateSeed did not update SVG/ICO bytes")
	}

	// 2. Malicious and invalid custom uploads MUST be rejected without mutating live state
	badPayloads := []struct {
		name string
		data []byte
		mime string
	}{
		{"empty", nil, "image/png"},
		{"oversized", bytes.Repeat([]byte("A"), stealth.MaxCustomFaviconBytes+1), "image/png"},
		{"svg-script", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "image/svg+xml"},
		{"svg-onload", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><circle r="5"/></svg>`), "image/svg+xml"},
		{"svg-javascript-href", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><a href="javascript:alert(1)"><rect width="10" height="10"/></a></svg>`), "image/svg+xml"},
		{"svg-foreignObject", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><body>x</body></foreignObject></svg>`), "image/svg+xml"},
		{"fake-png", []byte("not-a-real-png-file"), "image/png"},
		{"html-doc", []byte("<html><body>nope</body></html>"), "text/html"},
	}
	for _, tc := range badPayloads {
		if err := fav.SetCustom(tc.data, tc.mime); err == nil {
			t.Errorf("SetCustom(%s) unexpectedly succeeded", tc.name)
		}
	}
	if fav.State().Version != regenState.Version {
		t.Fatal("failed SetCustom mutated live favicon state")
	}

	// 3. Valid custom PNG upload serves with image/png on BOTH /favicon.svg and /favicon.ico
	pngData := makeMinimalPNG()
	if err := fav.SetCustom(pngData, "image/png"); err != nil {
		t.Fatalf("SetCustom(png) failed: %v", err)
	}
	customState := fav.State()
	if customState.Mode != stealth.FaviconModeCustom || customState.ContentType != "image/png" {
		t.Fatalf("unexpected custom PNG state: %+v", customState)
	}

	r := gin.New()
	r.GET("/favicon.svg", fav.ServeSVG)
	r.GET("/favicon.ico", fav.ServeICO)

	wSVG := httptest.NewRecorder()
	r.ServeHTTP(wSVG, httptest.NewRequest(http.MethodGet, customState.FaviconURL, nil))
	if wSVG.Code != http.StatusOK || wSVG.Header().Get("Content-Type") != "image/png" || !bytes.Equal(wSVG.Body.Bytes(), pngData) {
		t.Fatalf("GET /favicon.svg custom PNG failed: code=%d ct=%q len=%d", wSVG.Code, wSVG.Header().Get("Content-Type"), wSVG.Body.Len())
	}
	if cc := wSVG.Header().Get("Cache-Control"); cc != "public, max-age=300, must-revalidate" {
		t.Fatalf("unexpected Cache-Control: %q", cc)
	}

	wICO := httptest.NewRecorder()
	r.ServeHTTP(wICO, httptest.NewRequest(http.MethodGet, customState.ICOURL, nil))
	if wICO.Code != http.StatusOK || wICO.Header().Get("Content-Type") != "image/png" || !bytes.Equal(wICO.Body.Bytes(), pngData) {
		t.Fatalf("GET /favicon.ico custom PNG failed: code=%d ct=%q len=%d", wICO.Code, wICO.Header().Get("Content-Type"), wICO.Body.Len())
	}

	// Mismatched ?v= query triggers no-cache; matching ETag returns 304 Not Modified
	wStaleV := httptest.NewRecorder()
	r.ServeHTTP(wStaleV, httptest.NewRequest(http.MethodGet, "/favicon.svg?v=stale-old-ver", nil))
	if wStaleV.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected Cache-Control: no-cache on stale ?v=, got %q", wStaleV.Header().Get("Cache-Control"))
	}

	req304 := httptest.NewRequest(http.MethodGet, "/favicon.svg", nil)
	req304.Header.Set("If-None-Match", customState.ETag)
	w304 := httptest.NewRecorder()
	r.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", w304.Code)
	}

	// 4. SPAHandler dynamically reflects live favicon URL and MIME type in RenderIndexHTML
	responder := stealth.NewResponder(cfg)
	distFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(`<!doctype html><html><head><title>Portal</title></head><body></body></html>`)},
	}
	spa, err := stealth.NewSPAHandlerFromFS(cfg, responder, nil, distFS, nil)
	if err != nil {
		t.Fatalf("NewSPAHandlerFromFS: %v", err)
	}
	spa.SetFaviconHandler(fav)
	htmlCustom := string(spa.RenderIndexHTML())
	if !strings.Contains(htmlCustom, `type="image/png"`) || !strings.Contains(htmlCustom, customState.FaviconURL) {
		t.Fatalf("expected live custom PNG favicon link in RenderIndexHTML, got: %s", htmlCustom)
	}

	// 5. LoadFromSettings restores persisted custom PNG & generated seed into a fresh handler
	freshCustom := stealth.NewFaviconHandler(cfg)
	if err := freshCustom.LoadFromSettings(context.Background(), mapFaviconSettings{
		stealth.SettingKeyFaviconMode: stealth.FaviconModeCustom,
		stealth.SettingKeyFaviconData: base64.StdEncoding.EncodeToString(pngData),
		stealth.SettingKeyFaviconMIME: "image/png",
	}); err != nil {
		t.Fatalf("LoadFromSettings(custom): %v", err)
	}
	if !bytes.Equal(freshCustom.SVGBytes(), pngData) || freshCustom.State().Version != customState.Version {
		t.Fatalf("reloaded custom favicon mismatch: got %+v want %+v", freshCustom.State(), customState)
	}

	// 6. ResetToGenerated restores deterministic seed cleanly
	resetState := fav.ResetToGenerated("deterministic-reset-seed")
	if resetState.Mode != stealth.FaviconModeGenerated || !strings.HasPrefix(string(fav.SVGBytes()), "<svg ") {
		t.Fatalf("ResetToGenerated failed: %+v", resetState)
	}
	htmlGen := string(spa.RenderIndexHTML())
	if !strings.Contains(htmlGen, `type="image/svg+xml"`) || !strings.Contains(htmlGen, resetState.FaviconURL) {
		t.Fatalf("expected live generated SVG favicon link in RenderIndexHTML, got: %s", htmlGen)
	}

	// 7. Concurrent reads & writes must remain data-race free
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = fav.State()
				_ = fav.SVGBytes()
				_ = fav.ICOBytes()
			}
		}()
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if (idx+j)%2 == 0 {
					fav.RegenerateSeed("")
				} else {
					_ = fav.SetCustom(pngData, "image/png")
				}
			}
		}(i)
	}
	wg.Wait()
}
