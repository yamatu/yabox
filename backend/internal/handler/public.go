package handler

import (
	"strings"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/service"
	"yabox/internal/stealth"
	"yabox/pkg/crypto"
	"yabox/pkg/resp"
)

var supportedPublicLocales = []string{
	"en-US",
	"zh-CN",
	"zh-TW",
	"ja-JP",
	"ko-KR",
	"ru-RU",
	"vi-VN",
	"fa-IR",
}

// PublicHandler serves unauthenticated public bootstrap, catalog, and visit endpoints under {api}/pub/*.
type PublicHandler struct {
	cfg      *config.Config
	services *service.Container
	favicon  *stealth.FaviconHandler
}

// NewPublicHandler constructs a PublicHandler.
func NewPublicHandler(cfg *config.Config, services *service.Container) *PublicHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &PublicHandler{cfg: cfg, services: services}
}

// SetFaviconHandler attaches the live FaviconHandler so /pub/bootstrap reflects the active favicon URL.
func (h *PublicHandler) SetFaviconHandler(f *stealth.FaviconHandler) {
	if h == nil {
		return
	}
	h.favicon = f
}

// RegisterRoutes mounts {api}/pub/* endpoints.
func (h *PublicHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/bootstrap", h.Bootstrap)
	rg.GET("/catalog", h.Catalog)
	rg.POST("/visit", h.Visit)
}

// Bootstrap serves GET {api}/pub/bootstrap matching BootstrapConfig 1:1 with zero legacy field leaks.
func (h *PublicHandler) Bootstrap(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting

	brandName := strings.TrimSpace(st.EffectiveBrandName(ctx))
	if brandName == "" || containsForbiddenBrand(brandName) {
		brandName = strings.TrimSpace(h.cfg.Stealth.BrandTitle)
		if brandName == "" || containsForbiddenBrand(brandName) {
			brandName = "Portal"
		}
	}
	tagline := strings.TrimSpace(st.GetString(ctx, "app_description", ""))
	if containsForbiddenBrand(tagline) {
		tagline = ""
	}
	logoURL := emptyStrNil(st.GetString(ctx, "logo", ""))
	tosURL := emptyStrNil(st.GetString(ctx, "tos_url", ""))
	currency := st.GetString(ctx, "currency", "CNY")
	currencySymbol := st.GetString(ctx, "currency_symbol", "¥")

	// Auth policies
	regOpen := !st.GetBool(ctx, "stop_register", false)
	otpRequired := st.GetBool(ctx, "email_verify", false)
	inviteRequired := st.GetBool(ctx, "invite_force", false)
	magicLinkEnabled := st.GetBool(ctx, "login_with_mail_link_enable", false)

	var emailDomains []string
	if st.GetBool(ctx, "email_whitelist_enable", false) {
		var list []string
		if st.GetJSON(ctx, "email_whitelist_suffix", &list) && len(list) > 0 {
			emailDomains = list
		} else {
			emailDomains = append([]string(nil), crypto.DefaultEmailWhitelist...)
		}
	}

	captchaEnabled := st.GetBool(ctx, "captcha_enable", false) || st.GetBool(ctx, "recaptcha_enable", false)
	captchaProvider := ""
	var siteKey *string
	v3Threshold := st.GetFloat64(ctx, "recaptcha_v3_score_threshold", 0.5)
	if captchaEnabled {
		captchaProvider = strings.ToLower(strings.TrimSpace(st.GetString(ctx, "captcha_type", "recaptcha")))
		switch captchaProvider {
		case "turnstile":
			siteKey = emptyStrNil(st.GetString(ctx, "turnstile_site_key", ""))
		case "recaptcha-v3":
			siteKey = emptyStrNil(st.GetString(ctx, "recaptcha_v3_site_key", ""))
		default:
			captchaProvider = "recaptcha"
			siteKey = emptyStrNil(st.GetString(ctx, "recaptcha_site_key", ""))
		}
	}

	tgEnabled := st.GetBool(ctx, "telegram_bot_enable", false) && strings.TrimSpace(st.GetString(ctx, "telegram_bot_token", "")) != ""
	var tgBotUsername *string
	if tgEnabled {
		if u := strings.TrimSpace(st.GetString(ctx, "telegram_bot_username", "")); u != "" {
			u = strings.TrimPrefix(u, "@")
			tgBotUsername = &u
		}
	}

	// Theme settings
	themeMode := strings.ToLower(strings.TrimSpace(st.GetString(ctx, "frontend_default_theme", "system")))
	if themeMode != "light" && themeMode != "dark" && themeMode != "system" {
		themeMode = "system"
	}
	primaryColor := emptyStrNil(st.GetString(ctx, "frontend_primary_color", ""))
	bgURL := emptyStrNil(st.GetString(ctx, "frontend_background_url", ""))

	faviconURL := "/favicon.svg"
	if h.favicon != nil {
		if st := h.favicon.State(); st.FaviconURL != "" {
			faviconURL = st.FaviconURL
		}
	}

	resp.OK(c, gin.H{
		"brand": gin.H{
			"name":            brandName,
			"tagline":         tagline,
			"logo_url":        logoURL,
			"favicon_url":     faviconURL,
			"tos_url":         tosURL,
			"currency":        currency,
			"currency_symbol": currencySymbol,
		},
		"auth": gin.H{
			"registration_open":  regOpen,
			"email_otp_required": otpRequired,
			"invite_required":    inviteRequired,
			"email_domains":      emailDomains,
			"captcha": gin.H{
				"enabled":      captchaEnabled,
				"provider":     captchaProvider,
				"site_key":     siteKey,
				"v3_threshold": v3Threshold,
			},
			"magic_link_enabled": magicLinkEnabled,
			"tg_login_enabled":   tgEnabled,
			"tg_bot_username":    tgBotUsername,
		},
		"theme": gin.H{
			"mode":           themeMode,
			"primary_color":  primaryColor,
			"background_url": bgURL,
		},
		"locales": supportedPublicLocales,
	})
}

// Catalog serves GET {api}/pub/catalog returning publicly visible sellable plans.
func (h *PublicHandler) Catalog(c *gin.Context) {
	plans, err := h.services.Plan.List(c.Request.Context(), false)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, toWirePlanDTOs(plans, false))
}

// Visit serves POST {api}/pub/visit incrementing invite code PV silently.
func (h *PublicHandler) Visit(c *gin.Context) {
	var body struct {
		RefCode string `json:"ref_code"`
		Code    string `json:"code"`
	}
	_ = c.ShouldBindJSON(&body)
	code := strings.TrimSpace(body.RefCode)
	if code == "" {
		code = strings.TrimSpace(body.Code)
	}
	if code != "" {
		_ = h.services.Invite.RecordVisit(c.Request.Context(), code)
	}
	resp.OK(c, gin.H{"recorded": true})
}

func containsForbiddenBrand(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "xboard") ||
		strings.Contains(lower, "v2board") ||
		strings.Contains(lower, "yabox")
}
