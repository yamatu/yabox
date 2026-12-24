package handler

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/stealth"
	"yabox/pkg/cache"
	"yabox/pkg/resp"
)

var reSubToken = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)

// SubHandler serves native stealth subscription feeds ({sub}/:token, {sub}/app/config, {sub}/app/version)
// as well as gated legacy subscription bridge requests.
type SubHandler struct {
	db        *gorm.DB
	cfg       *config.Config
	settings  protocol.SettingReader
	engine    *protocol.SubEngine
	responder *stealth.Responder
	store     cache.Store
}

// NewSubHandler creates a SubHandler.
func NewSubHandler(
	db *gorm.DB,
	cfg *config.Config,
	settings protocol.SettingReader,
	engine *protocol.SubEngine,
	responder *stealth.Responder,
	store cache.Store,
) *SubHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	if engine == nil {
		brandFallback := "Profile"
		if t := strings.TrimSpace(cfg.Stealth.BrandTitle); t != "" && !strings.EqualFold(t, "Portal") {
			brandFallback = t
		}
		engine = protocol.NewSubEngine(db, settings, protocol.NewTemplateStore(db, store), brandFallback)
	}
	return &SubHandler{
		db:        db,
		cfg:       cfg,
		settings:  settings,
		engine:    engine,
		responder: responder,
		store:     store,
	}
}

// RegisterRoutes mounts subscription endpoints under {sub} (default /feed) without Gin wildcard conflicts:
//   - GET {sub}/:token               -> Subscribe
//   - GET {sub}/app/config           -> AppConfig (?token=)
//   - GET {sub}/app/version          -> AppVersion (?token=)
//   - GET {sub}/:token/app-config    -> AppConfig
//   - GET {sub}/:token/app-version   -> AppVersion
func (h *SubHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/:token", h.Subscribe)
	rg.GET("/:token/:action", h.dispatchSubAction)
}

func (h *SubHandler) dispatchSubAction(c *gin.Context) {
	tokenSeg := c.Param("token")
	action := c.Param("action")

	switch {
	case tokenSeg == "app" && action == "config":
		h.AppConfig(c)
	case tokenSeg == "app" && action == "version":
		h.AppVersion(c)
	case action == "app-config":
		h.AppConfig(c)
	case action == "app-version":
		h.AppVersion(c)
	default:
		h.responder.NeutralNotFound(c)
	}
}

// Subscribe serves GET {sub}/:token with stealth 404 on invalid/missing tokens.
func (h *SubHandler) Subscribe(c *gin.Context) {
	h.serveSubscribe(c, false)
}

// SubscribeLegacy serves opt-in legacy bridge subscriptions (/s/:token, /api/v1/client/subscribe)
// while still enforcing stealth 404 on invalid/missing tokens.
func (h *SubHandler) SubscribeLegacy(c *gin.Context) {
	h.serveSubscribe(c, true)
}

func (h *SubHandler) serveSubscribe(c *gin.Context, isLegacy bool) {
	rawToken := strings.TrimSpace(c.Param("token"))
	if rawToken == "" {
		rawToken = strings.TrimSpace(c.Query("token"))
	}

	user, ok := h.authenticateSubToken(c, rawToken)
	if !ok {
		// Neutral 404 — NEVER 403 "token is error" or "token is null"!
		h.responder.NeutralNotFound(c)
		return
	}

	now := time.Now()
	if !isSubEligible(user, now.Unix()) {
		c.Header("Cache-Control", "no-store")
		c.Data(http.StatusForbidden, "text/plain; charset=utf-8", nil)
		return
	}

	if h.store != nil {
		if isLegacy {
			_, _ = h.store.Incr(c.Request.Context(), nodesvc.KeyLegacySubHits)
		} else {
			_, _ = h.store.Incr(c.Request.Context(), nodesvc.KeyNativeSubHits)
		}
	}

	resetDays := computeResetDays(user, now)
	reqURL := buildAbsoluteRequestURL(c)

	res, err := h.engine.Render(c.Request.Context(), protocol.SubRequest{
		User:        user,
		Flag:        c.Query("flag"),
		UserAgent:   c.GetHeader("User-Agent"),
		Types:       c.Query("types"),
		Filter:      c.Query("filter"),
		RequestURL:  reqURL,
		RequestHost: c.Request.Host,
		ResetDays:   resetDays,
		Now:         now,
	})
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}

	c.Header("Cache-Control", "no-store")
	for k, v := range res.Headers {
		c.Header(k, v)
	}
	c.Data(http.StatusOK, res.ContentType, res.Body)
}

// AppConfig serves {sub}/app/config and {sub}/:token/app-config.
func (h *SubHandler) AppConfig(c *gin.Context) {
	rawToken := extractSubActionToken(c)
	user, ok := h.authenticateSubToken(c, rawToken)
	if !ok {
		h.responder.NeutralNotFound(c)
		return
	}

	ctx := c.Request.Context()
	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	if format == "json" {
		rawAppName := ""
		appDesc := ""
		appURL := ""
		if h.settings != nil {
			rawAppName = h.settings.GetString(ctx, "app_name", "")
			appDesc = h.settings.GetString(ctx, "app_description", "")
			appURL = h.settings.GetString(ctx, "app_url", "")
		}
		brand := protocol.NeutralBrandName(rawAppName, h.cfg.Stealth.BrandTitle)
		cfgPayload := map[string]any{
			"app_info": map[string]any{
				"name":        brand,
				"description": protocol.NeutralBrandName(appDesc, ""),
				"url":         appURL,
			},
			"features": map[string]any{
				"subscribe_url": h.engine.BuildSubURL(ctx, h.cfg.Routes.SubPrefix, user.Token, buildRequestOrigin(c)),
			},
			"last_updated": time.Now().Unix(),
		}
		raw, _ := json.Marshal(cfgPayload)
		sum := sha1.Sum(raw)
		cfgPayload["config_hash"] = hex.EncodeToString(sum[:])
		c.Header("Cache-Control", "no-store")
		resp.OK(c, cfgPayload)
		return
	}

	// Default / Clash YAML app config: enforce active user availability (fixing upstream inactive-user leak).
	now := time.Now()
	if !isSubEligible(user, now.Unix()) {
		c.Header("Cache-Control", "no-store")
		c.Data(http.StatusForbidden, "text/plain; charset=utf-8", nil)
		return
	}
	res, err := h.engine.Render(ctx, protocol.SubRequest{
		User:        user,
		Flag:        protocol.ClientClash,
		RequestURL:  buildAbsoluteRequestURL(c),
		RequestHost: c.Request.Host,
		ResetDays:   computeResetDays(user, now),
		Now:         now,
	})
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	c.Header("Cache-Control", "no-store")
	for k, v := range res.Headers {
		c.Header(k, v)
	}
	c.Data(http.StatusOK, res.ContentType, res.Body)
}

// AppVersion serves {sub}/app/version and {sub}/:token/app-version.
func (h *SubHandler) AppVersion(c *gin.Context) {
	rawToken := extractSubActionToken(c)
	if _, ok := h.authenticateSubToken(c, rawToken); !ok {
		h.responder.NeutralNotFound(c)
		return
	}
	ctx := c.Request.Context()
	getStr := func(k string) string {
		if h.settings == nil {
			return ""
		}
		return h.settings.GetString(ctx, k, "")
	}
	c.Header("Cache-Control", "no-store")
	resp.OK(c, map[string]any{
		"windows": map[string]string{
			"version":      getStr("windows_version"),
			"download_url": getStr("windows_download_url"),
		},
		"macos": map[string]string{
			"version":      getStr("macos_version"),
			"download_url": getStr("macos_download_url"),
		},
		"android": map[string]string{
			"version":      getStr("android_version"),
			"download_url": getStr("android_download_url"),
		},
	})
}

func (h *SubHandler) authenticateSubToken(c *gin.Context, rawToken string) (*model.User, bool) {
	if h.db == nil || !reSubToken.MatchString(rawToken) {
		return nil, false
	}
	var user model.User
	if err := h.db.WithContext(c.Request.Context()).
		Where("token = ?", rawToken).
		First(&user).Error; err != nil {
		return nil, false
	}
	return &user, true
}

func extractSubActionToken(c *gin.Context) string {
	tok := strings.TrimSpace(c.Param("token"))
	if tok == "" || tok == "app" {
		tok = strings.TrimSpace(c.Query("token"))
	}
	return tok
}

// isSubEligible matches Xboard UserService::isAvailable for subscriptions:
// not banned, has non-zero transfer_enable, and not expired (allows traffic-exhausted users to see info nodes).
func isSubEligible(u *model.User, nowUnix int64) bool {
	if u == nil || u.Banned || u.TransferEnable <= 0 {
		return false
	}
	return u.ExpiredAt == nil || *u.ExpiredAt > nowUnix
}

func computeResetDays(u *model.User, now time.Time) int {
	if u == nil || u.NextResetAt == nil || *u.NextResetAt <= now.Unix() {
		return 0
	}
	diff := float64(*u.NextResetAt-now.Unix()) / 86400.0
	return int(math.Ceil(diff))
}

func buildRequestOrigin(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	if c.Request.Host == "" {
		return ""
	}
	return scheme + "://" + c.Request.Host
}

func buildAbsoluteRequestURL(c *gin.Context) string {
	origin := buildRequestOrigin(c)
	if origin == "" {
		return c.Request.URL.RequestURI()
	}
	return origin + c.Request.URL.RequestURI()
}
