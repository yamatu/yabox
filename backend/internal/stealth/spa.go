package stealth

import (
	"bytes"
	"fmt"
	"html"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
)

const (
	TokenAPIPrefix     = "__APP_API_PREFIX__"
	TokenConsolePrefix = "__APP_CONSOLE_PREFIX__"
	TokenAuthHeader    = "__APP_AUTH_HEADER__"
)

var (
	titleTagRE    = regexp.MustCompile(`(?is)<title>.*?</title>`)
	faviconLinkRE = regexp.MustCompile(`(?is)<link\b[^>]*rel=["']icon["'][^>]*>`)

	// Forbidden / scanner-probed path prefixes that MUST always receive NeutralNotFound.
	alwaysBlockedPrefixes = []string{
		"/api/v1",
		"/api/v2",
		"/assets/admin",
		"/theme/",
		"/ws",
		"/horizon",
		"/wp-admin",
		"/wp-login",
		"/phpmyadmin",
		"/.git",
		"/.env",
	}

	// Blocked default brand names that must never leak in public HTML <title>.
	blockedBrandTitles = map[string]struct{}{
		"xboard":  {},
		"v2board": {},
		"yabox":   {},
	}

	// Known client-side portal routes served with index.html when not in separate portal_prefix mode.
	knownPortalRoutes = []string{
		"/",
		"/login",
		"/register",
		"/recover",
		"/auth",
		"/dashboard",
		"/plans",
		"/orders",
		"/nodes",
		"/traffic",
		"/referrals",
		"/gift-cards",
		"/tickets",
		"/knowledge",
		"/profile",
	}
)

// TitleResolver optionally supplies a live operator brand title (e.g. from v2_settings.app_name).
type TitleResolver func() string

type cachedAsset struct {
	data        []byte
	contentType string
	etag        string
}

// SPAHandler serves the compiled React SPA purely from memory with runtime token
// replacement, dynamic neutral <title>, strict route isolation, and optional static decoy mode.
type SPAHandler struct {
	cfg              *config.Config
	responder        *Responder
	titleFn          TitleResolver
	favicon          atomic.Pointer[FaviconHandler]
	consoleAllowlist []*net.IPNet

	indexHTML   []byte
	assets      map[string]*cachedAsset // clean slash-leading paths like "/static/e-abc.js"
	decoyFiles  map[string]*cachedAsset // clean slash-leading paths when decoy_mode == "static"
}

// SetFaviconHandler attaches the live FaviconHandler so RenderIndexHTML emits the current
// versioned favicon link (with accurate MIME type) on every fresh page load.
func (h *SPAHandler) SetFaviconHandler(f *FaviconHandler) {
	if h == nil {
		return
	}
	h.favicon.Store(f)
}

// NewSPAHandler loads frontendDist (cfg.Server.FrontendDist) and optional decoy_dir into memory.
func NewSPAHandler(cfg *config.Config, responder *Responder, titleFn TitleResolver) (*SPAHandler, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = NewResponder(cfg)
	}

	var distFS fs.FS
	if dir := strings.TrimSpace(cfg.Server.FrontendDist); dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			distFS = os.DirFS(dir)
		}
	}

	var decoyFS fs.FS
	if cfg.Stealth.DecoyMode == "static" && strings.TrimSpace(cfg.Stealth.DecoyDir) != "" {
		if info, err := os.Stat(cfg.Stealth.DecoyDir); err == nil && info.IsDir() {
			decoyFS = os.DirFS(cfg.Stealth.DecoyDir)
		}
	}

	return NewSPAHandlerFromFS(cfg, responder, titleFn, distFS, decoyFS)
}

// NewSPAHandlerFromFS loads SPA assets and optional decoy files from arbitrary fs.FS instances.
func NewSPAHandlerFromFS(cfg *config.Config, responder *Responder, titleFn TitleResolver, distFS fs.FS, decoyFS fs.FS) (*SPAHandler, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = NewResponder(cfg)
	}
	allowlist, err := cfg.ParsedConsoleAllowlist()
	if err != nil {
		return nil, err
	}

	h := &SPAHandler{
		cfg:              cfg,
		responder:        responder,
		titleFn:          titleFn,
		consoleAllowlist: allowlist,
		assets:           make(map[string]*cachedAsset),
		decoyFiles:       make(map[string]*cachedAsset),
	}

	if distFS != nil {
		if err := h.loadDistFS(distFS); err != nil {
			return nil, err
		}
	}
	if decoyFS != nil {
		if err := h.loadDecoyFS(decoyFS); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func (h *SPAHandler) loadDistFS(fsys fs.FS) error {
	assetPrefix := normalizeAssetPrefix(h.cfg.Routes.AssetPrefix)

	return fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		// Never expose hidden dotfiles (.git, .env, .DS_Store) or source maps.
		base := path.Base(rel)
		if strings.HasPrefix(base, ".") || strings.HasSuffix(base, ".map") {
			return nil
		}

		raw, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}

		cleanRel := strings.TrimPrefix(path.Clean("/"+rel), "/")
		if cleanRel == "index.html" {
			h.indexHTML = prepareIndexTemplate(raw, assetPrefix)
			return nil
		}

		// Remap Vite's default "static/*" directory to the configured Routes.AssetPrefix.
		urlPath := "/" + cleanRel
		if strings.HasPrefix(cleanRel, "static/") {
			urlPath = assetPrefix + "/" + strings.TrimPrefix(cleanRel, "static/")
		}

		data := raw
		ext := strings.ToLower(path.Ext(cleanRel))
		if assetPrefix != "" && assetPrefix != "/static" {
			data = rewriteAssetPrefix(data, ext, assetPrefix)
		}
		if ext == ".js" || ext == ".mjs" {
			data = replaceRuntimeTokens(data, h.cfg)
		}

		ct := detectContentType(cleanRel, data)
		h.assets[urlPath] = &cachedAsset{
			data:        data,
			contentType: ct,
			etag:        computeETag(data),
		}
		return nil
	})
}

func (h *SPAHandler) loadDecoyFS(fsys fs.FS) error {
	return fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		base := path.Base(rel)
		if strings.HasPrefix(base, ".") {
			return nil
		}
		raw, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		urlPath := "/" + strings.TrimPrefix(path.Clean("/"+rel), "/")
		h.decoyFiles[urlPath] = &cachedAsset{
			data:        raw,
			contentType: detectContentType(rel, raw),
			etag:        computeETag(raw),
		}
		return nil
	})
}

// ServeAsset handles GET {asset_prefix}/*filepath.
// Missing assets ALWAYS return NeutralNotFound (never index.html).
func (h *SPAHandler) ServeAsset(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		h.responder.NoMethod(c)
		return
	}
	reqPath := path.Clean(c.Request.URL.Path)
	asset, ok := h.assets[reqPath]
	if !ok {
		h.responder.NeutralNotFound(c)
		return
	}
	serveCachedBytes(c, asset.data, asset.contentType, asset.etag, "public, max-age=31536000, immutable")
}

// ServeConsole handles GET {console_prefix} and {console_prefix}/*.
// Enforces console_ip_allowlist if configured; disallowed IPs receive NeutralNotFound.
func (h *SPAHandler) ServeConsole(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		h.responder.NoMethod(c)
		return
	}
	if !IsIPAllowed(c.ClientIP(), h.consoleAllowlist) {
		h.responder.NeutralNotFound(c)
		return
	}
	h.serveIndexHTML(c)
}

// ServePortal serves the SPA index.html for valid portal routes.
func (h *SPAHandler) ServePortal(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		h.responder.NoMethod(c)
		return
	}
	h.serveIndexHTML(c)
}

// HandleNoRoute enforces strict route isolation across the entire server:
//   - Any legacy/scanner path (/api/v1/*, /assets/admin/*, /theme/*, /ws, missing /static/*, etc.) -> NeutralNotFound
//   - Configured API/Node/Sub/Hook/Asset prefixes -> NeutralNotFound
//   - Console prefix -> ServeConsole (with IP allowlist check)
//   - Portal / Decoy routes -> ServePortal or static decoy files
//   - Unknown paths -> NeutralNotFound
func (h *SPAHandler) HandleNoRoute(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		h.responder.NeutralNotFound(c)
		return
	}

	reqPath := path.Clean(c.Request.URL.Path)

	// 1. Always blackhole legacy/scanner paths and reserved backend prefixes.
	if h.isBlockedPath(reqPath) {
		h.responder.NeutralNotFound(c)
		return
	}

	// 2. Console prefix routing.
	if matchesPrefix(reqPath, h.cfg.Routes.ConsolePrefix) {
		h.ServeConsole(c)
		return
	}

	// 3. Separate portal prefix mode (used with decoy_mode: "static" or "nginx404").
	if portalPrefix := h.cfg.Routes.PortalPrefix; portalPrefix != "" {
		if matchesPrefix(reqPath, portalPrefix) {
			h.serveIndexHTML(c)
			return
		}
		if h.cfg.Stealth.DecoyMode == "static" {
			if h.tryServeDecoy(c, reqPath) {
				return
			}
		}
		h.responder.NeutralNotFound(c)
		return
	}

	// 4. Static decoy mode without a separate portal_prefix serves decoy files on "/".
	if h.cfg.Stealth.DecoyMode == "static" && len(h.decoyFiles) > 0 {
		if h.tryServeDecoy(c, reqPath) {
			return
		}
		h.responder.NeutralNotFound(c)
		return
	}

	// 5. Standard SPA portal mode: serve index.html ONLY for known SPA routes.
	if isKnownPortalRoute(reqPath) {
		h.serveIndexHTML(c)
		return
	}

	h.responder.NeutralNotFound(c)
}

// EffectiveTitle computes the safe HTML <title>, filtering out default Xboard/V2Board/Yabox names.
func (h *SPAHandler) EffectiveTitle() string {
	if h.titleFn != nil {
		if live := strings.TrimSpace(h.titleFn()); live != "" {
			if _, blocked := blockedBrandTitles[strings.ToLower(live)]; !blocked {
				return live
			}
		}
	}
	fallback := strings.TrimSpace(h.cfg.Stealth.BrandTitle)
	if fallback == "" {
		return "Portal"
	}
	return fallback
}

// RenderIndexHTML returns the current index.html bytes with dynamic title and live favicon applied.
func (h *SPAHandler) RenderIndexHTML() []byte {
	if len(h.indexHTML) == 0 {
		return nil
	}
	escaped := "<title>" + html.EscapeString(h.EffectiveTitle()) + "</title>"
	rendered := titleTagRE.ReplaceAll(h.indexHTML, []byte(escaped))
	if fav := h.favicon.Load(); fav != nil {
		st := fav.State()
		if st.FaviconURL != "" {
			cleanMIME := strings.TrimSpace(strings.Split(st.ContentType, ";")[0])
			if cleanMIME == "" {
				cleanMIME = "image/svg+xml"
			}
			link := fmt.Sprintf(`<link rel="icon" type="%s" href="%s" />`, html.EscapeString(cleanMIME), html.EscapeString(st.FaviconURL))
			if faviconLinkRE.Match(rendered) {
				rendered = faviconLinkRE.ReplaceAll(rendered, []byte(link))
			}
		}
	}
	return rendered
}

// Asset returns a loaded in-memory asset by clean URL path (useful for tests/diagnostics).
func (h *SPAHandler) Asset(urlPath string) ([]byte, string, bool) {
	a, ok := h.assets[path.Clean(urlPath)]
	if !ok {
		return nil, "", false
	}
	return append([]byte(nil), a.data...), a.contentType, true
}

func (h *SPAHandler) serveIndexHTML(c *gin.Context) {
	rendered := h.RenderIndexHTML()
	if len(rendered) == 0 {
		h.responder.NeutralNotFound(c)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", rendered)
}

func (h *SPAHandler) tryServeDecoy(c *gin.Context, reqPath string) bool {
	target := reqPath
	if target == "/" {
		target = "/index.html"
	}
	if asset, ok := h.decoyFiles[target]; ok {
		serveCachedBytes(c, asset.data, asset.contentType, asset.etag, "public, max-age=3600")
		return true
	}
	if asset, ok := h.decoyFiles[strings.TrimRight(target, "/")+"/index.html"]; ok {
		serveCachedBytes(c, asset.data, asset.contentType, asset.etag, "public, max-age=3600")
		return true
	}
	return false
}

func (h *SPAHandler) isBlockedPath(reqPath string) bool {
	lower := strings.ToLower(reqPath)
	for _, blocked := range alwaysBlockedPrefixes {
		if strings.HasSuffix(blocked, "/") {
			if strings.HasPrefix(lower, blocked) {
				return true
			}
		} else if lower == blocked || strings.HasPrefix(lower, blocked+"/") {
			return true
		}
	}
	for _, reserved := range []string{
		h.cfg.Routes.APIPrefix,
		h.cfg.Routes.NodePrefix,
		h.cfg.Routes.SubPrefix,
		h.cfg.Routes.ClientPrefix,
		h.cfg.Routes.HookPrefix,
		h.cfg.Routes.AssetPrefix,
	} {
		if matchesPrefix(reqPath, reserved) {
			return true
		}
	}
	return false
}

func matchesPrefix(reqPath, prefix string) bool {
	p := strings.TrimRight(prefix, "/")
	if p == "" {
		return false
	}
	return reqPath == p || strings.HasPrefix(reqPath, p+"/")
}

func isKnownPortalRoute(reqPath string) bool {
	for _, route := range knownPortalRoutes {
		if route == "/" {
			if reqPath == "/" {
				return true
			}
			continue
		}
		if reqPath == route || strings.HasPrefix(reqPath, route+"/") {
			return true
		}
	}
	return false
}

func replaceRuntimeTokens(data []byte, cfg *config.Config) []byte {
	out := bytes.ReplaceAll(data, []byte(TokenAPIPrefix), []byte(cfg.Routes.APIPrefix))
	out = bytes.ReplaceAll(out, []byte(TokenConsolePrefix), []byte(cfg.Routes.ConsolePrefix))
	out = bytes.ReplaceAll(out, []byte(TokenAuthHeader), []byte(cfg.Auth.HeaderName))
	return out
}

func normalizeAssetPrefix(assetPrefix string) string {
	p := strings.TrimSpace(assetPrefix)
	if p == "" {
		return "/static"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/static"
	}
	return p
}

// rewriteAssetPrefix rewrites Vite's compiled "static/" and "/static/" asset references
// inside JS/MJS bundles (such as __vite__mapDeps lazy preload arrays) and CSS url() rules
// whenever Routes.AssetPrefix is customized away from "/static".
func rewriteAssetPrefix(raw []byte, ext, assetPrefix string) []byte {
	prefix := strings.TrimSpace(assetPrefix)
	if prefix == "" {
		return raw
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	prefix = strings.TrimRight(prefix, "/")
	if prefix == "" || prefix == "/static" {
		return raw
	}
	trimmed := strings.TrimPrefix(prefix, "/")

	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".js", ".mjs":
		out := bytes.ReplaceAll(raw, []byte(`"/static/`), []byte(`"`+prefix+`/`))
		out = bytes.ReplaceAll(out, []byte(`'/static/`), []byte(`'`+prefix+`/`))
		out = bytes.ReplaceAll(out, []byte("`/static/"), []byte("`"+prefix+"/"))
		out = bytes.ReplaceAll(out, []byte(`"static/`), []byte(`"`+trimmed+`/`))
		out = bytes.ReplaceAll(out, []byte(`'static/`), []byte(`'`+trimmed+`/`))
		out = bytes.ReplaceAll(out, []byte("`static/"), []byte("`"+trimmed+"/"))
		return out
	case ".css":
		out := bytes.ReplaceAll(raw, []byte(`url(/static/`), []byte(`url(`+prefix+`/`))
		out = bytes.ReplaceAll(out, []byte(`url("/static/`), []byte(`url("`+prefix+`/`))
		out = bytes.ReplaceAll(out, []byte(`url('/static/`), []byte(`url('`+prefix+`/`))
		return out
	default:
		return raw
	}
}

func prepareIndexTemplate(raw []byte, assetPrefix string) []byte {
	out := append([]byte(nil), raw...)
	// If operator customized asset_prefix away from "/static", rewrite asset links in index.html.
	prefix := normalizeAssetPrefix(assetPrefix)
	if prefix != "/static" {
		out = bytes.ReplaceAll(out, []byte(`"/static/`), []byte(`"`+prefix+`/`))
		out = bytes.ReplaceAll(out, []byte(`'/static/`), []byte(`'`+prefix+`/`))
	}
	// Inject SVG favicon link if not already present.
	if !bytes.Contains(bytes.ToLower(out), []byte(`rel="icon"`)) && !bytes.Contains(bytes.ToLower(out), []byte(`rel='icon'`)) {
		linkTag := []byte(`  <link rel="icon" type="image/svg+xml" href="/favicon.svg" />` + "\n  </head>")
		out = bytes.Replace(out, []byte("</head>"), linkTag, 1)
	}
	return out
}

func detectContentType(filename string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".svg":
		return "image/svg+xml; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return http.DetectContentType(data)
}
