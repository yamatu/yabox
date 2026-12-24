package handler

import (
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// PortalAccountHandler serves authenticated user profile, session, preferences,
// credential rotation, handoff, gateway public-key, and Telegram bot info endpoints under {api}/me/*.
type PortalAccountHandler struct {
	cfg      *config.Config
	services *service.Container
}

// NewPortalAccountHandler constructs a PortalAccountHandler.
func NewPortalAccountHandler(cfg *config.Config, services *service.Container) *PortalAccountHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &PortalAccountHandler{cfg: cfg, services: services}
}

// RegisterRoutes mounts account endpoints under the authenticated {api}/me router group.
func (h *PortalAccountHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/profile", h.GetProfile)
	rg.PATCH("/profile", h.UpdateProfile)
	rg.POST("/password", h.ChangePassword)
	rg.GET("/status", h.Status)
	rg.GET("/summary", h.Summary)
	rg.POST("/credentials/rotate", h.RotateCredentials)
	rg.GET("/sessions", h.ListSessions)
	rg.DELETE("/sessions/:id", h.RevokeSession)
	rg.POST("/handoff", h.Handoff)
	rg.GET("/prefs", h.Prefs)
	rg.GET("/gateways/:id/public-key", h.GatewayPublicKey)
	rg.GET("/tg/bot", h.TelegramBotInfo)
}

// GetProfile serves GET {api}/me/profile matching UserProfileDTO 1:1.
func (h *PortalAccountHandler) GetProfile(c *gin.Context) {
	user, err := h.services.User.GetByID(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"id":                 user.ID,
		"email":              user.Email,
		"role":               user.Role(),
		"is_admin":           user.IsAdmin,
		"is_staff":           user.IsStaff,
		"balance":            user.Balance,
		"commission_balance": user.CommissionBalance,
		"discount":           user.Discount,
		"commission_rate":    user.CommissionRate,
		"plan_id":            user.PlanID,
		"transfer_enable":    user.TransferEnable,
		"u":                  user.U,
		"d":                  user.D,
		"expired_at":         user.ExpiredAt,
		"next_reset_at":      user.NextResetAt,
		"banned":             user.Banned,
		"remind_expire":      user.RemindExpire,
		"remind_traffic":     user.RemindTraffic,
		"telegram_id":        user.TelegramID,
		"uuid":               user.UUID,
		"last_login_at":      user.LastLoginAt,
		"created_at":         user.CreatedAt,
	})
}

// UpdateProfile serves PATCH {api}/me/profile.
func (h *PortalAccountHandler) UpdateProfile(c *gin.Context) {
	var body struct {
		RemindExpire  *bool `json:"remind_expire"`
		RemindTraffic *bool `json:"remind_traffic"`
	}
	if !bindJSON(c, &body, "Invalid profile update payload") {
		return
	}
	if err := h.services.User.UpdatePreferences(c.Request.Context(), middleware.UserID(c), body.RemindExpire, body.RemindTraffic); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"updated": true})
}

// ChangePassword serves POST {api}/me/password.
func (h *PortalAccountHandler) ChangePassword(c *gin.Context) {
	var body struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if !bindJSON(c, &body, "Invalid password payload") {
		return
	}
	if err := h.services.Auth.ChangePassword(
		c.Request.Context(),
		middleware.UserID(c),
		middleware.CurrentTokenID(c),
		body.OldPassword,
		body.NewPassword,
	); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"changed": true})
}

// Status serves GET {api}/me/status.
func (h *PortalAccountHandler) Status(c *gin.Context) {
	user := middleware.CurrentUser(c)
	role := "user"
	if user != nil {
		role = user.Role()
	}
	resp.OK(c, gin.H{
		"authenticated": true,
		"role":          role,
	})
}

// Summary serves GET {api}/me/summary.
func (h *PortalAccountHandler) Summary(c *gin.Context) {
	summary, err := h.services.User.GetSummary(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, summary)
}

// RotateCredentials serves POST {api}/me/credentials/rotate.
func (h *PortalAccountHandler) RotateCredentials(c *gin.Context) {
	ctx := c.Request.Context()
	creds, err := h.services.User.RotateCredentials(ctx, middleware.UserID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	subURL := creds.SubscribeURL
	if !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
		subURL = resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, creds.SubToken)
	}
	resp.OK(c, gin.H{
		"uuid":          creds.UUID,
		"sub_token":     creds.SubToken,
		"subscribe_url": subURL,
	})
}

// ListSessions serves GET {api}/me/sessions matching ActiveSessionDTO[].
func (h *PortalAccountHandler) ListSessions(c *gin.Context) {
	sessions, err := h.services.Auth.ListSessions(c.Request.Context(), middleware.UserID(c), middleware.CurrentTokenID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, gin.H{
			"id":           s.ID,
			"label":        s.Label,
			"is_current":   s.IsCurrent,
			"last_used_at": int64PtrOrNil(s.LastUsedAt),
			"created_at":   s.CreatedAt,
			"expires_at":   int64PtrOrNil(s.ExpiresAt),
		})
	}
	resp.OK(c, out)
}

// RevokeSession serves DELETE {api}/me/sessions/:id.
func (h *PortalAccountHandler) RevokeSession(c *gin.Context) {
	sessionID, ok := parseUint64Param(c, "id")
	if !ok {
		return
	}
	if err := h.services.Auth.RevokeSession(c.Request.Context(), middleware.UserID(c), sessionID); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"revoked": true})
}

// Handoff serves POST {api}/me/handoff.
func (h *PortalAccountHandler) Handoff(c *gin.Context) {
	var body struct {
		Redirect string `json:"redirect"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && middleware.IsMaxBytesError(err) {
		resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
		return
	}
	ctx := c.Request.Context()
	res, err := h.services.Auth.CreateQuickLoginURL(
		ctx,
		middleware.UserID(c),
		middleware.CurrentTokenID(c),
		body.Redirect,
		resolvePanelOrigin(ctx, h.services.Setting, c),
	)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"url":        res.URL,
		"expires_in": res.ExpiresIn,
	})
}

// Prefs serves GET {api}/me/prefs matching UserPrefsDTO 1:1.
func (h *PortalAccountHandler) Prefs(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting

	withdrawLimitMajor := st.GetFloat64(ctx, "commission_withdraw_limit", 100)
	withdrawMinCents := int64(math.Round(withdrawLimitMajor * 100))

	l1 := st.GetFloat64(ctx, "commission_distribution_l1", 0)
	l2 := st.GetFloat64(ctx, "commission_distribution_l2", 0)
	l3 := st.GetFloat64(ctx, "commission_distribution_l3", 0)

	resp.OK(c, gin.H{
		"tg_enabled":         st.GetBool(ctx, "telegram_bot_enable", false),
		"tg_discuss_url":     emptyStrNil(st.GetString(ctx, "telegram_discuss_link", "")),
		"withdraw_methods":   h.services.Invite.WithdrawMethods(ctx),
		"withdraw_closed":    st.GetBool(ctx, "withdraw_close_enable", false),
		"withdraw_min_cents": withdrawMinCents,
		"currency":           st.GetString(ctx, "currency", "CNY"),
		"currency_symbol":    st.GetString(ctx, "currency_symbol", "¥"),
		"multi_tier_enabled": st.GetBool(ctx, "commission_distribution_enable", false),
		"tier_rates":         []float64{l1, l2, l3},
	})
}

// GatewayPublicKey serves GET {api}/me/gateways/:id/public-key.
func (h *PortalAccountHandler) GatewayPublicKey(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	gw, err := h.services.Payment.GetByID(c.Request.Context(), id)
	if err != nil || !gw.Enable {
		resp.NotFound(c, "Payment gateway not found")
		return
	}
	pubKey := ""
	for _, k := range []string{"public_key", "stripe_pk_live", "publishable_key"} {
		if v, exists := gw.Config[k]; exists && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				pubKey = strings.TrimSpace(s)
				break
			}
		}
	}
	resp.OK(c, gin.H{"public_key": pubKey})
}

// TelegramBotInfo serves GET {api}/me/tg/bot matching TelegramBotInfoDTO 1:1.
func (h *PortalAccountHandler) TelegramBotInfo(c *gin.Context) {
	ctx := c.Request.Context()
	user := middleware.CurrentUser(c)

	username := strings.TrimPrefix(strings.TrimSpace(h.services.Setting.GetString(ctx, "telegram_bot_username", "")), "@")
	if username == "" && h.services.Setting.GetBool(ctx, "telegram_bot_enable", false) {
		// Cache Telegram getMe result so repeated calls don't hammer Bot API.
		const cacheKey = "tg_bot_username"
		if h.services.Cache != nil {
			if cached, ok, _ := h.services.Cache.Get(ctx, cacheKey); ok && cached != "" {
				username = cached
			}
		}
		if username == "" {
			if info, err := h.services.Telegram.GetMe(ctx); err == nil && info != nil && info.Username != "" {
				username = info.Username
				if h.services.Cache != nil {
					_ = h.services.Cache.Set(ctx, cacheKey, username, 30*time.Minute)
				}
			}
		}
	}

	subURL := ""
	if user != nil {
		subURL = resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, user.Token)
	}
	resp.OK(c, gin.H{
		"username":     username,
		"bind_command": "/bind " + subURL,
	})
}
