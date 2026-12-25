package handler

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/payment"
	"yabox/internal/protocol"
	"yabox/internal/service"
	"yabox/pkg/crypto"
)

// ClientV1MountOptions configures how ClientV1Handler mounts Xboard V1 compatible client routes.
type ClientV1MountOptions struct {
	// IncludeSubRoutes mounts /api/v1/client/subscribe, /s/:token, and /api/v1/client/app/* aliases.
	IncludeSubRoutes bool
	// IsLegacyBridge switches subscription hit telemetry to legacy counter and expects GateMiddleware.
	IsLegacyBridge bool
	// SkipSubPaths skips registering specific normalized sub paths (e.g. "/s", "/api/v1/client/subscribe")
	// when LegacyBridgeHandler already registered a unified combined-gate route for them.
	SkipSubPaths map[string]bool
	// GateMiddleware is prepended to EVERY registered route (used by legacy_bridge.client_bridge).
	GateMiddleware gin.HandlerFunc
}

// ClientV1Handler provides 100% zero-edit Xboard V1 (and V2Board alias) client compatibility
// for unmodified Flutter/Dart clients such as Xboard-Mihomo, while preserving Yabox's zero-FOFA
// stealth guarantees via either a secret routes.client_prefix or gated legacy_bridge.client_bridge.
type ClientV1Handler struct {
	cfg        *config.Config
	services   *service.Container
	authMW     *middleware.AuthMiddleware
	serverSvc  *nodesvc.ServerService
	subHandler *SubHandler
	rl         *middleware.RateLimiter
}

// NewClientV1Handler constructs a ClientV1Handler.
func NewClientV1Handler(
	cfg *config.Config,
	services *service.Container,
	authMW *middleware.AuthMiddleware,
	serverSvc *nodesvc.ServerService,
	subHandler *SubHandler,
) *ClientV1Handler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &ClientV1Handler{
		cfg:        cfg,
		services:   services,
		authMW:     authMW,
		serverSvc:  serverSvc,
		subHandler: subHandler,
	}
}

// SetRateLimiter attaches a RateLimiter for passport and voucher/gift-card brute-force protection.
func (h *ClientV1Handler) SetRateLimiter(rl *middleware.RateLimiter) {
	h.rl = rl
}

func (h *ClientV1Handler) limitIP(prefix string, limit int, window time.Duration) gin.HandlerFunc {
	if h.rl == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return h.rl.ByIP(prefix, limit, window)
}

func (h *ClientV1Handler) limitUserAndIP(prefix string, limit int, window time.Duration) gin.HandlerFunc {
	if h.rl == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return h.rl.ByKey(prefix, limit, window, func(c *gin.Context) string {
		if uid := middleware.UserID(c); uid > 0 {
			return "u:" + strconv.FormatInt(uid, 10) + ":" + c.ClientIP()
		}
		return c.ClientIP()
	})
}

// RegisterRoutes mounts the complete Xboard V1 client compatibility surface onto baseGroup
// (either r.Group(cfg.Routes.ClientPrefix) or root r).
func (h *ClientV1Handler) RegisterRoutes(baseGroup *gin.RouterGroup, opts ClientV1MountOptions) {
	if baseGroup == nil || h.services == nil || h.authMW == nil {
		return
	}

	root := baseGroup
	if opts.GateMiddleware != nil {
		root = baseGroup.Group("", opts.GateMiddleware)
	}

	v1 := root.Group("/api/v1")

	// 1. Guest (public, probed by DomainRacingService)
	guest := v1.Group("/guest")
	guest.GET("/comm/config", h.GuestCommConfig)
	guest.GET("/plan/fetch", h.GuestPlanFetch)

	// 1b. Mode B Client App Update Check (GET {client_prefix}/api/v1/check-update)
	v1.GET("/check-update", h.CheckUpdate)

	// 2. Passport (auth & registration) — protected with tight IP rate limits
	passport := v1.Group("/passport")
	passport.POST("/auth/login", h.limitIP("v1:login", 30, time.Minute), h.PassportLogin)
	passport.POST("/auth/register", h.limitIP("v1:register", 20, time.Minute), h.PassportRegister)
	passport.POST("/auth/forget", h.limitIP("v1:forget", 15, time.Minute), h.PassportForget)
	passport.POST("/auth/token2Login", h.limitIP("v1:token2login", 30, time.Minute), h.PassportToken2Login)
	passport.POST("/auth/getQuickLoginUrl", h.limitIP("v1:quicklogin", 20, time.Minute), h.PassportGetQuickLoginURL)
	passport.POST("/comm/sendEmailVerify", h.limitIP("v1:otp", 15, time.Minute), h.PassportSendEmailVerify)
	passport.POST("/comm/pv", h.PassportPV)

	// 3. Optional-auth user checkLogin
	v1.GET("/user/checkLogin", h.authMW.OptionalUserAuth(), h.UserCheckLogin)

	// 4. Authenticated User V1 APIs (XBoard + V2Board aliases)
	user := v1.Group("/user", h.clientV1Auth())
	user.GET("/info", h.UserInfo)
	user.GET("/getSubscribe", h.UserGetSubscribe)
	user.GET("/resetSecurity", h.UserResetSecurity)
	user.POST("/update", h.UserUpdate)
	user.POST("/changePassword", h.UserChangePassword)
	user.GET("/getStat", h.UserGetStat)
	user.GET("/comm/config", h.UserCommConfig)
	user.POST("/getQuickLoginUrl", h.UserGetQuickLoginURL)

	// Plans & Coupons
	user.GET("/plan/fetch", h.UserPlanFetch)
	user.POST("/coupon/check", h.limitUserAndIP("v1:coupon", 30, time.Minute), h.UserCouponCheck)

	// Orders & Payments
	user.GET("/order/fetch", h.UserOrderFetch)
	user.GET("/order/detail", h.UserOrderDetail)
	user.GET("/order/check", h.UserOrderCheck)
	user.GET("/order/status", h.UserOrderStatus)
	user.GET("/order/getPaymentMethod", h.UserOrderGetPaymentMethod)
	user.POST("/order/save", h.UserOrderSave)
	user.POST("/order/checkout", h.UserOrderCheckout)
	user.POST("/order/cancel", h.UserOrderCancel)

	// Invites, Commission & Wallet (+ V2Board aliases)
	user.GET("/invite/fetch", h.UserInviteFetch)
	user.GET("/invite/save", h.UserInviteSave)
	user.POST("/invite/save", h.UserInviteSave)
	user.GET("/invite/details", h.UserInviteDetails)
	user.GET("/comm/fetch", h.UserInviteDetails)
	user.POST("/transfer", h.UserTransfer)
	user.POST("/comm/transfer", h.UserTransfer)
	user.POST("/ticket/withdraw", h.UserWithdraw)
	user.POST("/comm/withdraw", h.UserWithdraw)

	// Notices, Tickets, Knowledge, Servers & Traffic
	user.GET("/notice/fetch", h.UserNoticeFetch)
	user.GET("/ticket/fetch", h.UserTicketFetch)
	user.POST("/ticket/save", h.UserTicketSave)
	user.POST("/ticket/reply", h.UserTicketReply)
	user.POST("/ticket/close", h.UserTicketClose)
	user.GET("/server/fetch", h.UserServerFetch)
	user.GET("/knowledge/fetch", h.UserKnowledgeFetch)
	user.GET("/knowledge/getCategory", h.UserKnowledgeGetCategory)
	user.GET("/stat/getTrafficLog", h.UserStatTrafficLog)

	// Dedicated App & Client Info (+ V2Board alias)
	user.GET("/app/fetch", h.UserAppInfo)
	user.GET("/app/info", h.UserAppInfo)
	user.POST("/app/generate", h.UserAppInfo)
	user.GET("/app/getConfig", h.UserAppConfig)
	user.GET("/app/getVersion", h.UserAppVersion)

	// Ecosystem parity endpoints
	user.GET("/telegram/getBotInfo", h.UserTelegramBotInfo)
	user.POST("/gift-card/check", h.limitUserAndIP("v1:gc_check", 30, time.Minute), h.UserGiftCardCheck)
	user.POST("/gift-card/redeem", h.limitUserAndIP("v1:gc_redeem", 20, time.Minute), h.UserGiftCardRedeem)
	user.GET("/getActiveSession", h.UserActiveSessions)
	user.POST("/removeActiveSession", h.UserRemoveActiveSession)

	// 5. Subscription & client/app aliases
	if opts.IncludeSubRoutes && h.subHandler != nil {
		subFn := h.subHandler.Subscribe
		if opts.IsLegacyBridge {
			subFn = h.subHandler.SubscribeLegacy
		}
		if !opts.SkipSubPaths["/api/v1/client/subscribe"] {
			v1.GET("/client/subscribe", subFn)
		}
		if !opts.SkipSubPaths["/s"] {
			root.GET("/s/:token", subFn)
		}
		v1.GET("/client/app/getConfig", h.subHandler.AppConfig)
		v1.GET("/client/app/getVersion", h.subHandler.AppVersion)
	}
}

// clientV1Auth validates Authorization (both "Bearer <token>" and raw "<token>"),
// custom header, or cookie via AuthMiddleware, returning Xboard V1 error envelopes on 401/403.
func (h *ClientV1Handler) clientV1Auth() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, src := h.authMW.ExtractTokenWithSource(c)
		user, tokenID, err := h.authMW.ResolveSession(c.Request.Context(), raw)
		if err != nil {
			if errors.Is(err, middleware.ErrAccountDisabled) {
				v1Fail(c, http.StatusForbidden, "Account is disabled")
			} else {
				v1Fail(c, http.StatusUnauthorized, "Authentication required")
			}
			c.Abort()
			return
		}
		if !h.authMW.ValidateCookieCSRF(c, src) {
			v1Fail(c, http.StatusForbidden, "Cross-origin request blocked")
			c.Abort()
			return
		}
		middleware.SetAuthContext(c, user, tokenID, raw)
		c.Next()
	}
}

// =============================================================================
// 1. Guest Endpoints
// =============================================================================

// GuestCommConfig serves GET /api/v1/guest/comm/config (also probed by DomainRacingService).
func (h *ClientV1Handler) GuestCommConfig(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting

	appDesc := strings.TrimSpace(st.GetString(ctx, "app_description", ""))
	if containsForbiddenBrand(appDesc) {
		appDesc = ""
	}

	var emailWhitelist any = 0
	if st.GetBool(ctx, "email_whitelist_enable", false) {
		var list []string
		if st.GetJSON(ctx, "email_whitelist_suffix", &list) && len(list) > 0 {
			emailWhitelist = list
		} else {
			emailWhitelist = append([]string(nil), crypto.DefaultEmailWhitelist...)
		}
	}

	resolvedCaptcha := st.ResolveCaptchaConfig(ctx)
	captchaEnabled := resolvedCaptcha.Enabled
	captchaType := resolvedCaptcha.Provider
	isRecaptcha := 0
	if captchaEnabled && (captchaType == "recaptcha" || captchaType == "recaptcha-v3") {
		isRecaptcha = 1
	}

	v1OK(c, gin.H{
		"tos_url":                      emptyStrNil(st.GetString(ctx, "tos_url", "")),
		"is_email_verify":              boolToInt(st.GetBool(ctx, "email_verify", false)),
		"is_invite_force":              boolToInt(st.GetBool(ctx, "invite_force", false)),
		"email_whitelist_suffix":       emailWhitelist,
		"is_captcha":                   boolToInt(captchaEnabled),
		"captcha_type":                 captchaType,
		"recaptcha_site_key":           emptyStrNil(st.GetString(ctx, "recaptcha_site_key", "")),
		"recaptcha_v3_site_key":        emptyStrNil(st.GetString(ctx, "recaptcha_v3_site_key", "")),
		"recaptcha_v3_score_threshold": st.GetFloat64(ctx, "recaptcha_v3_score_threshold", 0.5),
		"turnstile_site_key":           emptyStrNil(st.GetString(ctx, "turnstile_site_key", "")),
		"app_description":              appDesc,
		"app_url":                      resolvePanelOrigin(ctx, st, c),
		"logo":                         emptyStrNil(st.GetString(ctx, "logo", "")),
		"is_recaptcha":                 isRecaptcha,
	})
}

// CheckUpdate serves GET {client_prefix}/api/v1/check-update returning Xboard-Mihomo Mode B JSON.
func (h *ClientV1Handler) CheckUpdate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h.services == nil || h.services.Release == nil {
		c.JSON(http.StatusOK, service.CheckUpdateResponse{})
		return
	}
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")
	res, err := h.services.Release.CheckUpdate(ctx, origin, apiPrefix, c.Query("version"), c.Query("platform"))
	if err != nil {
		v1Fail(c, http.StatusInternalServerError, "Failed to check for updates")
		return
	}
	c.JSON(http.StatusOK, res)
}

// GuestPlanFetch serves GET /api/v1/guest/plan/fetch (public catalog in V1 Plan cent schema).
func (h *ClientV1Handler) GuestPlanFetch(c *gin.Context) {
	ctx := c.Request.Context()
	if rawID := strings.TrimSpace(c.Query("id")); rawID != "" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			v1Fail(c, http.StatusBadRequest, "Invalid plan id")
			return
		}
		planDTO, err := h.services.Plan.GetDTOByID(ctx, id, false)
		if err != nil {
			v1WriteErr(c, err)
			return
		}
		if !planDTO.Show || !planDTO.Sell {
			v1Fail(c, http.StatusNotFound, "Plan not found")
			return
		}
		v1OK(c, toV1PlanMap(*planDTO))
		return
	}

	plans, err := h.services.Plan.List(ctx, false)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(plans))
	for _, p := range plans {
		out = append(out, toV1PlanMap(p))
	}
	v1OK(c, out)
}

// =============================================================================
// 2. Passport Endpoints
// =============================================================================

// PassportLogin serves POST /api/v1/passport/auth/login.
// Always issues a long-lived token (Remember: true) since Xboard-Mihomo's TokenManager has no refresh flow.
func (h *ClientV1Handler) PassportLogin(c *gin.Context) {
	var body struct {
		Email            string `json:"email"`
		Password         string `json:"password"`
		TurnstileToken   string `json:"turnstile_token"`
		RecaptchaData    string `json:"recaptcha_data"`
		RecaptchaV3Token string `json:"recaptcha_v3_token"`
		CaptchaToken     string `json:"captcha_token"`
	}
	if !v1BindJSON(c, &body, "Invalid login payload") {
		return
	}

	res, err := h.services.Auth.SignIn(c.Request.Context(), service.SignInInput{
		Email:        body.Email,
		Password:     body.Password,
		Remember:     true,
		CaptchaToken: coalesceStr(body.TurnstileToken, body.RecaptchaData, body.RecaptchaV3Token, body.CaptchaToken),
		ClientIP:     c.ClientIP(),
		UserAgent:    c.GetHeader("User-Agent"),
	})
	if err != nil {
		// Upstream Xboard returns HTTP 400 for wrong credentials (avoids triggering session-expired AuthException).
		if ae, ok := service.AsAppError(err); ok && ae.HTTPStatus == http.StatusUnauthorized {
			v1Fail(c, http.StatusBadRequest, sanitizeV1ErrorMessage(ae.Message))
			return
		}
		v1WriteErr(c, err)
		return
	}

	v1OK(c, gin.H{
		"token":     res.SubToken,
		"auth_data": "Bearer " + res.AccessToken,
		"is_admin":  res.Role == "admin",
	})
}

// PassportRegister serves POST /api/v1/passport/auth/register.
func (h *ClientV1Handler) PassportRegister(c *gin.Context) {
	var body struct {
		Email            string `json:"email"`
		Password         string `json:"password"`
		InviteCode       string `json:"invite_code"`
		EmailCode        string `json:"email_code"`
		OTPCode          string `json:"otp_code"`
		TurnstileToken   string `json:"turnstile_token"`
		RecaptchaData    string `json:"recaptcha_data"`
		RecaptchaV3Token string `json:"recaptcha_v3_token"`
		CaptchaToken     string `json:"captcha_token"`
	}
	if !v1BindJSON(c, &body, "Invalid registration payload") {
		return
	}

	res, err := h.services.Auth.SignUp(c.Request.Context(), service.SignUpInput{
		Email:        body.Email,
		Password:     body.Password,
		InviteCode:   body.InviteCode,
		OTPCode:      coalesceStr(body.EmailCode, body.OTPCode),
		CaptchaToken: coalesceStr(body.TurnstileToken, body.RecaptchaData, body.RecaptchaV3Token, body.CaptchaToken),
		ClientIP:     c.ClientIP(),
		UserAgent:    c.GetHeader("User-Agent"),
	})
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	v1OK(c, gin.H{
		"token":     res.SubToken,
		"auth_data": "Bearer " + res.AccessToken,
		"is_admin":  res.Role == "admin",
	})
}

// PassportSendEmailVerify serves POST /api/v1/passport/comm/sendEmailVerify.
// Strictly returns JSON boolean `true` in `data` (required by Dart `result['data'] as bool?`).
func (h *ClientV1Handler) PassportSendEmailVerify(c *gin.Context) {
	var body struct {
		Email            string `json:"email"`
		TurnstileToken   string `json:"turnstile_token"`
		RecaptchaData    string `json:"recaptcha_data"`
		RecaptchaV3Token string `json:"recaptcha_v3_token"`
		CaptchaToken     string `json:"captcha_token"`
	}
	if !v1BindJSON(c, &body, "Invalid verification email request") {
		return
	}

	_, err := h.services.Auth.SendOTP(c.Request.Context(), service.SendOTPInput{
		Email:        body.Email,
		Purpose:      "", // allows existing users recovering passwords to bypass email domain whitelist
		CaptchaToken: coalesceStr(body.TurnstileToken, body.RecaptchaData, body.RecaptchaV3Token, body.CaptchaToken),
		ClientIP:     c.ClientIP(),
	})
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// PassportForget serves POST /api/v1/passport/auth/forget.
// Strictly returns JSON boolean `true` in `data`.
func (h *ClientV1Handler) PassportForget(c *gin.Context) {
	var body struct {
		Email            string `json:"email"`
		Password         string `json:"password"`
		NewPassword      string `json:"new_password"`
		EmailCode        string `json:"email_code"`
		OTPCode          string `json:"otp_code"`
		TurnstileToken   string `json:"turnstile_token"`
		RecaptchaData    string `json:"recaptcha_data"`
		RecaptchaV3Token string `json:"recaptcha_v3_token"`
		CaptchaToken     string `json:"captcha_token"`
	}
	if !v1BindJSON(c, &body, "Invalid password recovery payload") {
		return
	}

	captcha := coalesceStr(body.TurnstileToken, body.RecaptchaData, body.RecaptchaV3Token, body.CaptchaToken)
	if h.services.Auth.IsCaptchaEnabled(c.Request.Context()) || captcha != "" {
		if err := h.services.Auth.VerifyCaptcha(c.Request.Context(), captcha, c.ClientIP()); err != nil {
			v1WriteErr(c, err)
			return
		}
	}

	if err := h.services.Auth.RecoverPassword(c.Request.Context(), service.RecoverInput{
		Email:       body.Email,
		OTPCode:     coalesceStr(body.EmailCode, body.OTPCode),
		NewPassword: coalesceStr(body.Password, body.NewPassword),
	}); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// PassportToken2Login serves POST /api/v1/passport/auth/token2Login.
func (h *ClientV1Handler) PassportToken2Login(c *gin.Context) {
	var body struct {
		Verify   string `json:"verify"`
		Token    string `json:"token"`
		Code     string `json:"code"`
		Redirect string `json:"redirect"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && middleware.IsMaxBytesError(err) {
		v1Fail(c, http.StatusRequestEntityTooLarge, "Request payload too large")
		return
	}
	if redir := coalesceStr(body.Redirect, c.Query("redirect")); redir != "" {
		if _, err := service.ValidateLocalRedirect(redir); err != nil {
			v1Fail(c, http.StatusUnprocessableEntity, "Invalid redirect URL")
			return
		}
	}
	code := coalesceStr(body.Verify, body.Token, body.Code, c.Query("verify"), c.Query("token"), c.Query("code"))
	res, err := h.services.Auth.ExchangeTempToken(c.Request.Context(), code, c.ClientIP(), c.GetHeader("User-Agent"))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, gin.H{
		"token":     res.SubToken,
		"auth_data": "Bearer " + res.AccessToken,
		"is_admin":  res.Role == "admin",
	})
}

// PassportGetQuickLoginURL serves POST /api/v1/passport/auth/getQuickLoginUrl.
func (h *ClientV1Handler) PassportGetQuickLoginURL(c *gin.Context) {
	var body struct {
		AuthData string `json:"auth_data"`
		Redirect string `json:"redirect"`
	}
	_ = c.ShouldBindJSON(&body)
	rawToken := strings.TrimSpace(body.AuthData)
	if rawToken == "" {
		rawToken = h.authMW.ExtractToken(c)
	}
	user, tokenID, err := h.authMW.ResolveSession(c.Request.Context(), rawToken)
	if err != nil {
		if errors.Is(err, middleware.ErrAccountDisabled) {
			v1Fail(c, http.StatusForbidden, "Account is disabled")
		} else {
			v1Fail(c, http.StatusUnauthorized, "Authentication required")
		}
		return
	}

	res, err := h.services.Auth.CreateQuickLoginURL(
		c.Request.Context(),
		user.ID,
		tokenID,
		body.Redirect,
		resolvePanelOrigin(c.Request.Context(), h.services.Setting, c),
	)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, res.URL)
}

// PassportPV serves POST /api/v1/passport/comm/pv incrementing invite code PV silently.
func (h *ClientV1Handler) PassportPV(c *gin.Context) {
	var body struct {
		InviteCode string `json:"invite_code"`
		Code       string `json:"code"`
		RefCode    string `json:"ref_code"`
	}
	_ = c.ShouldBindJSON(&body)
	code := coalesceStr(body.InviteCode, body.Code, body.RefCode, c.Query("invite_code"), c.Query("code"))
	if code != "" {
		_ = h.services.Invite.RecordVisit(c.Request.Context(), code)
	}
	v1OK(c, true)
}

// =============================================================================
// 3. User Profile, Subscription & Account Endpoints
// =============================================================================

// UserCheckLogin serves GET /api/v1/user/checkLogin.
func (h *ClientV1Handler) UserCheckLogin(c *gin.Context) {
	user := middleware.CurrentUser(c)
	if user == nil {
		v1OK(c, gin.H{"is_login": false})
		return
	}
	out := gin.H{"is_login": true}
	if user.IsAdmin {
		out["is_admin"] = true
	}
	v1OK(c, out)
}

// UserInfo serves GET /api/v1/user/info.
// Enforces expired_at: null when <= 0 so Dart never interprets 0 as 1970-01-01 expired.
func (h *ClientV1Handler) UserInfo(c *gin.Context) {
	user, err := h.services.User.GetByID(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, gin.H{
		"email":              user.Email,
		"uuid":               user.UUID,
		"transfer_enable":    user.TransferEnable,
		"last_login_at":      posInt64Ptr(user.LastLoginAt),
		"created_at":         user.CreatedAt,
		"expired_at":         posInt64Ptr(user.ExpiredAt),
		"banned":             boolToInt(user.Banned),
		"remind_expire":      boolToInt(user.RemindExpire),
		"remind_traffic":     boolToInt(user.RemindTraffic),
		"balance":            user.Balance,
		"commission_balance": user.CommissionBalance,
		"plan_id":            user.PlanID,
		"discount":           user.Discount,
		"commission_rate":    user.CommissionRate,
		"telegram_id":        user.TelegramID,
		"avatar_url":         "",
	})
}

// UserGetSubscribe serves GET /api/v1/user/getSubscribe.
// Returns Yabox's native stealth {sub_prefix}/<token> URL so Xboard-Mihomo sends User-Agent: FlClash
// and receives native ClashMeta YAML supporting all protocols (including vless+xhttp and anytls).
func (h *ClientV1Handler) UserGetSubscribe(c *gin.Context) {
	ctx := c.Request.Context()
	user, err := h.services.User.GetByID(ctx, middleware.UserID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	var planObj gin.H
	if user.PlanID != nil && *user.PlanID > 0 {
		if p, err := h.services.Plan.GetDTOByID(ctx, *user.PlanID, false); err == nil && p != nil {
			planObj = toV1PlanMap(*p)
			planObj["description"] = p.Content
			planObj["price"] = firstAvailableCentPrice(p.Prices)
		}
	}

	var resetDay *int
	if days := h.services.TrafficReset.CalcNextResetDays(user, time.Now().UTC()); days > 0 {
		resetDay = &days
	}

	subURL := resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, user.Token)
	v1OK(c, gin.H{
		"plan_id":         user.PlanID,
		"plan":            planObj,
		"token":           user.Token,
		"subscribe_url":   subURL,
		"u":               user.U,
		"d":               user.D,
		"transfer_enable": user.TransferEnable,
		"expired_at":      posInt64Ptr(user.ExpiredAt),
		"next_reset_at":   posInt64Ptr(user.NextResetAt),
		"reset_day":       resetDay,
		"email":           user.Email,
		"uuid":            user.UUID,
		"device_limit":    user.DeviceLimit,
		"speed_limit":     user.SpeedLimit,
	})
}

// UserResetSecurity serves GET /api/v1/user/resetSecurity, returning the new subscribe_url string.
func (h *ClientV1Handler) UserResetSecurity(c *gin.Context) {
	ctx := c.Request.Context()
	creds, err := h.services.User.RotateCredentials(ctx, middleware.UserID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	subURL := creds.SubscribeURL
	if !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
		subURL = resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, creds.SubToken)
	}
	v1OK(c, subURL)
}

// UserUpdate serves POST /api/v1/user/update accepting flexBool (0/1/true/false) toggles.
func (h *ClientV1Handler) UserUpdate(c *gin.Context) {
	var body struct {
		RemindExpire  *flexBool `json:"remind_expire"`
		RemindTraffic *flexBool `json:"remind_traffic"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid update payload")
		return
	}
	if err := h.services.User.UpdatePreferences(
		c.Request.Context(),
		middleware.UserID(c),
		flexBoolPtr(body.RemindExpire),
		flexBoolPtr(body.RemindTraffic),
	); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// UserChangePassword serves POST /api/v1/user/changePassword.
func (h *ClientV1Handler) UserChangePassword(c *gin.Context) {
	var body struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid password payload")
		return
	}
	if err := h.services.Auth.ChangePassword(
		c.Request.Context(),
		middleware.UserID(c),
		middleware.CurrentTokenID(c),
		body.OldPassword,
		body.NewPassword,
	); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// UserGetStat serves GET /api/v1/user/getStat -> [pendingOrders, openTickets, invitedUsers].
func (h *ClientV1Handler) UserGetStat(c *gin.Context) {
	summary, err := h.services.User.GetSummary(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, []int64{summary.PendingOrders, summary.OpenCases, summary.InvitedUsers})
}

// UserCommConfig serves GET /api/v1/user/comm/config.
func (h *ClientV1Handler) UserCommConfig(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting

	v1OK(c, gin.H{
		"is_telegram":                    boolToInt(st.GetBool(ctx, "telegram_bot_enable", false)),
		"telegram_discuss_link":          st.GetString(ctx, "telegram_discuss_link", ""),
		"stripe_pk":                      "",
		"withdraw_methods":               h.services.Invite.WithdrawMethods(ctx),
		"withdraw_close":                 boolToInt(st.GetBool(ctx, "withdraw_close_enable", false)),
		"currency":                       st.GetString(ctx, "currency", "CNY"),
		"currency_symbol":                st.GetString(ctx, "currency_symbol", "¥"),
		"commission_distribution_enable": boolToInt(st.GetBool(ctx, "commission_distribution_enable", false)),
		"commission_distribution_l1":     st.GetFloat64(ctx, "commission_distribution_l1", 0),
		"commission_distribution_l2":     st.GetFloat64(ctx, "commission_distribution_l2", 0),
		"commission_distribution_l3":     st.GetFloat64(ctx, "commission_distribution_l3", 0),
	})
}

// UserGetQuickLoginURL serves POST /api/v1/user/getQuickLoginUrl.
func (h *ClientV1Handler) UserGetQuickLoginURL(c *gin.Context) {
	var body struct {
		Redirect string `json:"redirect"`
	}
	_ = c.ShouldBindJSON(&body)
	res, err := h.services.Auth.CreateQuickLoginURL(
		c.Request.Context(),
		middleware.UserID(c),
		middleware.CurrentTokenID(c),
		body.Redirect,
		resolvePanelOrigin(c.Request.Context(), h.services.Setting, c),
	)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, res.URL)
}

// =============================================================================
// 4. Plans, Coupons, Orders & Payments
// =============================================================================

// UserPlanFetch serves GET /api/v1/user/plan/fetch (list or single ?id=).
func (h *ClientV1Handler) UserPlanFetch(c *gin.Context) {
	ctx := c.Request.Context()
	user := middleware.CurrentUser(c)

	if rawID := strings.TrimSpace(c.Query("id")); rawID != "" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			v1Fail(c, http.StatusBadRequest, "Invalid plan id")
			return
		}
		planDTO, err := h.services.Plan.GetDTOByID(ctx, id, false)
		if err != nil {
			v1WriteErr(c, err)
			return
		}
		isOwn := user != nil && user.PlanID != nil && *user.PlanID == planDTO.ID && planDTO.Renew
		if (!planDTO.Show || !planDTO.Sell) && !isOwn {
			v1Fail(c, http.StatusNotFound, "Plan not found")
			return
		}
		v1OK(c, toV1PlanMap(*planDTO))
		return
	}

	plans, err := h.services.Plan.ListForUser(ctx, user)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(plans))
	for _, p := range plans {
		out = append(out, toV1PlanMap(p))
	}
	v1OK(c, out)
}

// UserCouponCheck serves POST /api/v1/user/coupon/check.
// Enforces limit_plan_ids as []string or null (NEVER []int, which crashes Dart's `e as String`).
func (h *ClientV1Handler) UserCouponCheck(c *gin.Context) {
	var body struct {
		Code   string     `json:"code"`
		PlanID *flexInt64 `json:"plan_id"`
		Period string     `json:"period"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid coupon payload")
		return
	}

	coupon, err := h.services.Coupon.Validate(
		c.Request.Context(),
		middleware.UserID(c),
		body.Code,
		flexInt64Ptr(body.PlanID),
		body.Period,
	)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	var limitPlanIDs []string
	if len(coupon.LimitPlanIDs) > 0 {
		limitPlanIDs = make([]string, 0, len(coupon.LimitPlanIDs))
		for _, pid := range coupon.LimitPlanIDs {
			if s := strings.TrimSpace(pid); s != "" {
				limitPlanIDs = append(limitPlanIDs, s)
			}
		}
		if len(limitPlanIDs) == 0 {
			limitPlanIDs = nil
		}
	}

	var limitPeriod []string
	if len(coupon.LimitPeriod) > 0 {
		limitPeriod = make([]string, 0, len(coupon.LimitPeriod))
		for _, p := range coupon.LimitPeriod {
			if lp := model.LegacyPeriodKey(p); lp != "" {
				limitPeriod = append(limitPeriod, lp)
			}
		}
		if len(limitPeriod) == 0 {
			limitPeriod = nil
		}
	}

	v1OK(c, gin.H{
		"id":                  coupon.ID,
		"code":                coupon.Code,
		"name":                coupon.Name,
		"type":                coupon.Type,
		"value":               coupon.Value,
		"show":                coupon.Show,
		"limit_use":           coupon.LimitUse,
		"limit_use_with_user": coupon.LimitUseWithUser,
		"limit_plan_ids":      limitPlanIDs,
		"limit_period":        limitPeriod,
		"started_at":          coupon.StartedAt,
		"ended_at":            coupon.EndedAt,
		"created_at":          coupon.CreatedAt,
		"updated_at":          coupon.UpdatedAt,
	})
}

// UserOrderFetch serves GET /api/v1/user/order/fetch.
func (h *ClientV1Handler) UserOrderFetch(c *gin.Context) {
	ctx := c.Request.Context()
	var status *int
	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			v1Fail(c, http.StatusBadRequest, "Invalid status query parameter")
			return
		}
		status = &v
	}

	orders, _, err := h.services.Order.ListForUser(ctx, middleware.UserID(c), status, 1, 100)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	planMap := map[int64]service.PlanDTO{}
	if len(orders) > 0 {
		if allPlans, err := h.services.Plan.List(ctx, true); err == nil {
			for _, p := range allPlans {
				planMap[p.ID] = p
			}
		}
	}

	out := make([]gin.H, 0, len(orders))
	for _, o := range orders {
		var planPtr *service.PlanDTO
		if p, ok := planMap[o.PlanID]; ok {
			cp := p
			planPtr = &cp
		}
		out = append(out, formatV1Order(o, planPtr))
	}
	v1OK(c, out)
}

// UserOrderDetail serves GET /api/v1/user/order/detail?trade_no=<string>.
func (h *ClientV1Handler) UserOrderDetail(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Query("trade_no"))
	if tradeNo == "" {
		v1Fail(c, http.StatusBadRequest, "Order trade_no is required")
		return
	}
	uid := middleware.UserID(c)
	detail, err := h.services.Order.GetDetail(c.Request.Context(), nil, tradeNo, &uid)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	out := formatV1Order(detail.Order, detail.Plan)
	if detail.Gateway != nil {
		out["payment"] = formatV1PaymentMethod(*detail.Gateway)
	}
	if len(detail.SurplusOrders) > 0 {
		surplus := make([]gin.H, 0, len(detail.SurplusOrders))
		for _, so := range detail.SurplusOrders {
			surplus = append(surplus, gin.H{
				"trade_no":     so.TradeNo,
				"total_amount": so.TotalAmount,
			})
		}
		out["surplus_orders"] = surplus
	}
	v1OK(c, out)
}

// UserOrderSave serves POST /api/v1/user/order/save, returning the raw trade_no string in data.
func (h *ClientV1Handler) UserOrderSave(c *gin.Context) {
	var body struct {
		PlanID     flexInt64 `json:"plan_id"`
		Period     string    `json:"period"`
		CouponCode string    `json:"coupon_code"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid order payload")
		return
	}

	order, err := h.services.Order.CreateOrder(
		c.Request.Context(),
		middleware.UserID(c),
		int64(body.PlanID),
		body.Period,
		body.CouponCode,
	)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, order.TradeNo)
}

// UserOrderCancel serves POST /api/v1/user/order/cancel.
func (h *ClientV1Handler) UserOrderCancel(c *gin.Context) {
	var body struct {
		TradeNo string `json:"trade_no"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.TradeNo) == "" {
		v1Fail(c, http.StatusBadRequest, "Order trade_no is required")
		return
	}
	uid := middleware.UserID(c)
	if _, err := h.services.Order.Cancel(c.Request.Context(), body.TradeNo, &uid); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// UserOrderGetPaymentMethod serves GET /api/v1/user/order/getPaymentMethod.
func (h *ClientV1Handler) UserOrderGetPaymentMethod(c *gin.Context) {
	list, err := h.services.Payment.ListPublic(c.Request.Context())
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, g := range list {
		out = append(out, formatV1PaymentMethod(g))
	}
	v1OK(c, out)
}

// UserOrderCheckout serves POST /api/v1/user/order/checkout.
// CRITICAL Xboard-Mihomo CONTRACT:
//  1. Accepts "method" as BOTH JSON string ("1") and integer (1) via flexInt64.
//  2. Returns raw {"type": -1|0|1, "data": true|"<url>"} WITHOUT a top-level "status" key!
//     (HttpService._normalizeResponse strips "type" if "status" is present at top level.)
func (h *ClientV1Handler) UserOrderCheckout(c *gin.Context) {
	var body struct {
		TradeNo   string    `json:"trade_no"`
		Method    flexInt64 `json:"method"`
		Token     string    `json:"token"`
		ReturnURL string    `json:"return_url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.TradeNo) == "" {
		v1Fail(c, http.StatusBadRequest, "Invalid checkout payload")
		return
	}

	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	res, err := h.services.Order.Checkout(
		ctx,
		middleware.UserID(c),
		body.TradeNo,
		int64(body.Method),
		body.ReturnURL,
		origin,
		h.cfg.Routes.HookPrefix,
		c.ClientIP(),
	)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"type": res.Type,
		"data": res.Payload,
	})
}

// UserOrderCheck serves GET /api/v1/user/order/check?trade_no=<string>, returning integer order status.
func (h *ClientV1Handler) UserOrderCheck(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Query("trade_no"))
	if tradeNo == "" {
		v1Fail(c, http.StatusBadRequest, "Order trade_no is required")
		return
	}
	uid := middleware.UserID(c)
	order, err := h.services.Order.GetByTradeNo(c.Request.Context(), tradeNo, &uid)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, order.Status)
}

// UserOrderStatus serves GET /api/v1/user/order/status?trade_no=<string>, returning PaymentStatusResult.
func (h *ClientV1Handler) UserOrderStatus(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Query("trade_no"))
	if tradeNo == "" {
		v1Fail(c, http.StatusBadRequest, "Order trade_no is required")
		return
	}
	uid := middleware.UserID(c)
	order, err := h.services.Order.GetByTradeNo(c.Request.Context(), tradeNo, &uid)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	isSuccess := order.Status == model.OrderStatusCompleted || order.Status == model.OrderStatusDiscounted
	isCanceled := order.Status == model.OrderStatusCancelled
	isPending := order.Status == model.OrderStatusPending || order.Status == model.OrderStatusProcessing

	v1OK(c, gin.H{
		"isSuccess":  isSuccess,
		"isCanceled": isCanceled,
		"isPending":  isPending,
		"message":    orderStatusMessage(order.Status),
	})
}

// =============================================================================
// 5. Invite, Commission & Wallet
// =============================================================================

// UserInviteFetch serves GET /api/v1/user/invite/fetch.
// Enforces InviteCode.status as JSON bool (false = unused, true = used) and stat as 5-int array.
func (h *ClientV1Handler) UserInviteFetch(c *gin.Context) {
	overview, err := h.services.Invite.GetOverview(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	codes := make([]gin.H, 0, len(overview.Codes))
	for _, ic := range overview.Codes {
		codes = append(codes, formatV1InviteCode(ic))
	}

	stat := []int64{
		overview.Stats.InvitedCount,
		overview.Stats.ValidCommissionCents,
		overview.Stats.PendingCommissionCents,
		int64(overview.Stats.CommissionRate),
		overview.Stats.AvailableCommissionCents,
	}
	v1OK(c, gin.H{
		"codes": codes,
		"stat":  stat,
	})
}

// UserInviteSave serves GET /api/v1/user/invite/save (XBoard -> bool true)
// and POST /api/v1/user/invite/save (V2Board -> InviteCode object with bool status).
func (h *ClientV1Handler) UserInviteSave(c *gin.Context) {
	ic, err := h.services.Invite.CreateCode(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	if c.Request.Method == http.MethodPost {
		v1OK(c, formatV1InviteCode(*ic))
		return
	}
	v1OK(c, true)
}

// UserInviteDetails serves GET /api/v1/user/invite/details and V2Board alias /api/v1/user/comm/fetch.
func (h *ClientV1Handler) UserInviteDetails(c *gin.Context) {
	page, pageSize := parseV1PageArgs(c, 10)
	rows, total, err := h.services.Invite.GetLedger(c.Request.Context(), middleware.UserID(c), page, pageSize)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{
			"id":           r.ID,
			"trade_no":     r.TradeNo,
			"order_amount": r.OrderAmount,
			"get_amount":   r.GetAmount,
			"created_at":   r.CreatedAt,
		})
	}
	v1OKWithTotal(c, out, total)
}

// UserTransfer serves POST /api/v1/user/transfer and V2Board alias /api/v1/user/comm/transfer.
func (h *ClientV1Handler) UserTransfer(c *gin.Context) {
	var body struct {
		TransferAmount flexInt64 `json:"transfer_amount"`
		AmountCents    flexInt64 `json:"amount_cents"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid transfer payload")
		return
	}
	amt := int64(body.TransferAmount)
	if amt <= 0 {
		amt = int64(body.AmountCents)
	}
	if _, err := h.services.Invite.TransferToBalance(c.Request.Context(), middleware.UserID(c), amt); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// UserWithdraw serves POST /api/v1/user/ticket/withdraw and V2Board alias /api/v1/user/comm/withdraw.
func (h *ClientV1Handler) UserWithdraw(c *gin.Context) {
	var body struct {
		WithdrawMethod  string `json:"withdraw_method"`
		WithdrawAccount string `json:"withdraw_account"`
		Method          string `json:"method"`
		Account         string `json:"account"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid withdrawal payload")
		return
	}
	method := coalesceStr(body.WithdrawMethod, body.Method)
	account := coalesceStr(body.WithdrawAccount, body.Account)
	if _, err := h.services.Invite.RequestWithdraw(c.Request.Context(), middleware.UserID(c), method, account); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// =============================================================================
// 6. Notices, Tickets, Servers, Knowledge, Traffic & Dedicated App
// =============================================================================

// UserNoticeFetch serves GET /api/v1/user/notice/fetch with top-level "total".
func (h *ClientV1Handler) UserNoticeFetch(c *gin.Context) {
	page, pageSize := parseV1PageArgs(c, 20)
	rows, total, err := h.services.Content.ListNotices(c.Request.Context(), true, page, pageSize)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	out := make([]gin.H, 0, len(rows))
	for _, n := range rows {
		tags := []string(n.Tags)
		if tags == nil {
			tags = []string{}
		}
		out = append(out, gin.H{
			"id":         n.ID,
			"title":      n.Title,
			"content":    n.Content,
			"show":       n.Show,
			"img_url":    n.ImgURL,
			"tags":       tags,
			"created_at": n.CreatedAt,
			"updated_at": n.UpdatedAt,
		})
	}
	v1OKWithTotal(c, out, total)
}

// UserTicketFetch serves GET /api/v1/user/ticket/fetch (list or detail when ?id= is set).
// Inverts reply_status (1 - t.ReplyStatus) to match legacy Xboard-Mihomo semantics (1=pending, 0=replied)
// and emits TicketMessage.is_me as strict JSON bool.
func (h *ClientV1Handler) UserTicketFetch(c *gin.Context) {
	ctx := c.Request.Context()
	uid := middleware.UserID(c)

	if rawID := strings.TrimSpace(c.Query("id")); rawID != "" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			v1Fail(c, http.StatusBadRequest, "Invalid ticket id")
			return
		}
		detail, err := h.services.Ticket.GetDetail(ctx, id, &uid)
		if err != nil {
			v1WriteErr(c, err)
			return
		}
		msgs := make([]gin.H, 0, len(detail.Messages))
		for _, m := range detail.Messages {
			msgs = append(msgs, gin.H{
				"id":         m.ID,
				"ticket_id":  m.TicketID,
				"is_me":      m.IsMine, // strict JSON bool
				"message":    m.Message,
				"created_at": m.CreatedAt,
				"updated_at": m.CreatedAt,
			})
		}
		v1OK(c, gin.H{
			"id":           detail.ID,
			"user_id":      detail.UserID,
			"subject":      detail.Subject,
			"level":        detail.Level,
			"status":       detail.Status,
			"reply_status": legacyReplyStatus(detail.ReplyStatus),
			"message":      msgs,
			"created_at":   detail.CreatedAt,
			"updated_at":   detail.UpdatedAt,
		})
		return
	}

	var status *int
	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			v1Fail(c, http.StatusBadRequest, "Invalid status query parameter")
			return
		}
		status = &v
	}

	rows, err := h.services.Ticket.ListForUser(ctx, uid, status)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, t := range rows {
		out = append(out, formatV1Ticket(t))
	}
	v1OK(c, out)
}

// UserTicketSave serves POST /api/v1/user/ticket/save, returning the created Ticket object.
func (h *ClientV1Handler) UserTicketSave(c *gin.Context) {
	var body struct {
		Subject string    `json:"subject"`
		Level   flexInt64 `json:"level"`
		Message string    `json:"message"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid ticket payload")
		return
	}
	t, err := h.services.Ticket.Create(c.Request.Context(), middleware.UserID(c), body.Subject, int(body.Level), body.Message)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, formatV1Ticket(*t))
}

// UserTicketReply serves POST /api/v1/user/ticket/reply.
func (h *ClientV1Handler) UserTicketReply(c *gin.Context) {
	var body struct {
		ID      flexInt64 `json:"id"`
		Message string    `json:"message"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || int64(body.ID) <= 0 {
		v1Fail(c, http.StatusBadRequest, "Invalid ticket reply payload")
		return
	}
	if err := h.services.Ticket.ReplyByUser(c.Request.Context(), middleware.UserID(c), int64(body.ID), body.Message); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// UserTicketClose serves POST /api/v1/user/ticket/close.
func (h *ClientV1Handler) UserTicketClose(c *gin.Context) {
	var body struct {
		ID flexInt64 `json:"id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || int64(body.ID) <= 0 {
		v1Fail(c, http.StatusBadRequest, "Invalid ticket close payload")
		return
	}
	uid := middleware.UserID(c)
	if err := h.services.Ticket.Close(c.Request.Context(), int64(body.ID), &uid); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// UserServerFetch serves GET /api/v1/user/server/fetch with ETag/304 support.
func (h *ClientV1Handler) UserServerFetch(c *gin.Context) {
	if h.serverSvc == nil {
		v1OK(c, []any{})
		return
	}
	endpoints, etag, err := h.serverSvc.ListUserVisibleEndpoints(c.Request.Context(), middleware.CurrentUser(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	if etag != "" {
		c.Header("ETag", etag)
		if protocol.MatchesIfNoneMatch(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	out := make([]gin.H, 0, len(endpoints))
	for _, ep := range endpoints {
		tags := ep.Tags
		if tags == nil {
			tags = []string{}
		}
		out = append(out, gin.H{
			"id":            ep.ID,
			"type":          ep.Type,
			"version":       ep.Version,
			"name":          ep.Name,
			"rate":          ep.Rate,
			"tags":          tags,
			"is_online":     boolToInt(ep.IsOnline),
			"last_check_at": int64PtrOrNil(ep.LastCheckAt),
		})
	}
	v1OK(c, out)
}

// UserKnowledgeFetch serves GET /api/v1/user/knowledge/fetch (grouped map or single ?id=).
func (h *ClientV1Handler) UserKnowledgeFetch(c *gin.Context) {
	ctx := c.Request.Context()
	if rawID := strings.TrimSpace(c.Query("id")); rawID != "" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			v1Fail(c, http.StatusBadRequest, "Invalid knowledge id")
			return
		}
		doc, err := h.services.Content.GetKnowledgeDetailForUser(ctx, id, middleware.CurrentUser(c))
		if err != nil {
			v1WriteErr(c, err)
			return
		}
		v1OK(c, gin.H{
			"id":         doc.ID,
			"language":   doc.Language,
			"category":   doc.Category,
			"title":      doc.Title,
			"body":       doc.Body,
			"updated_at": doc.UpdatedAt,
		})
		return
	}

	lang := coalesceStr(c.Query("language"), c.Query("lang"))
	keyword := coalesceStr(c.Query("keyword"), c.Query("q"))
	groups, err := h.services.Content.ListKnowledgeForUser(ctx, lang, keyword)
	if err != nil {
		v1WriteErr(c, err)
		return
	}

	grouped := make(map[string][]gin.H, len(groups))
	for _, g := range groups {
		items := make([]gin.H, 0, len(g.Items))
		for _, it := range g.Items {
			items = append(items, gin.H{
				"id":         it.ID,
				"category":   g.Category,
				"title":      it.Title,
				"updated_at": it.UpdatedAt,
			})
		}
		grouped[g.Category] = items
	}
	v1OK(c, grouped)
}

// UserKnowledgeGetCategory serves GET /api/v1/user/knowledge/getCategory.
func (h *ClientV1Handler) UserKnowledgeGetCategory(c *gin.Context) {
	lang := coalesceStr(c.Query("language"), c.Query("lang"))
	cats, err := h.services.Content.GetCategories(c.Request.Context(), lang, true)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	if cats == nil {
		cats = []string{}
	}
	v1OK(c, cats)
}

// UserStatTrafficLog serves GET /api/v1/user/stat/getTrafficLog.
func (h *ClientV1Handler) UserStatTrafficLog(c *gin.Context) {
	days := 30
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			days = n
		}
	}
	rows, err := h.services.Stat.GetUserTrafficLogs(c.Request.Context(), middleware.UserID(c), days)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{
			"record_at":   r.RecordAt,
			"u":           r.U,
			"d":           r.D,
			"server_rate": r.ServerRate,
		})
	}
	v1OK(c, out)
}

// UserAppInfo serves GET /api/v1/user/app/fetch, GET /api/v1/user/app/info, and POST /api/v1/user/app/generate.
func (h *ClientV1Handler) UserAppInfo(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting
	brand := st.EffectiveBrandName(ctx)
	desc := strings.TrimSpace(st.GetString(ctx, "app_description", ""))
	if containsForbiddenBrand(desc) {
		desc = ""
	}
	v1OK(c, gin.H{
		"name":        brand,
		"icon":        strings.TrimSpace(st.GetString(ctx, "logo", "")),
		"description": desc,
	})
}

// UserAppConfig serves GET /api/v1/user/app/getConfig.
func (h *ClientV1Handler) UserAppConfig(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting
	user := middleware.CurrentUser(c)

	brand := st.EffectiveBrandName(ctx)
	desc := strings.TrimSpace(st.GetString(ctx, "app_description", ""))
	if containsForbiddenBrand(desc) {
		desc = ""
	}
	subURL := ""
	if user != nil {
		subURL = resolveSubscribeURL(ctx, st, h.cfg, c, user.Token)
	}
	cfgPayload := gin.H{
		"app_info": gin.H{
			"name":        brand,
			"description": desc,
			"url":         resolvePanelOrigin(ctx, st, c),
		},
		"features": gin.H{
			"subscribe_url": subURL,
		},
		"last_updated": time.Now().Unix(),
	}
	raw, _ := json.Marshal(cfgPayload)
	sum := sha1.Sum(raw)
	cfgPayload["config_hash"] = hex.EncodeToString(sum[:])
	v1OK(c, cfgPayload)
}

// UserAppVersion serves GET /api/v1/user/app/getVersion.
func (h *ClientV1Handler) UserAppVersion(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.services.Setting
	v1OK(c, gin.H{
		"windows_version":      st.GetString(ctx, "windows_version", ""),
		"windows_download_url": st.GetString(ctx, "windows_download_url", ""),
		"macos_version":        st.GetString(ctx, "macos_version", ""),
		"macos_download_url":   st.GetString(ctx, "macos_download_url", ""),
		"android_version":      st.GetString(ctx, "android_version", ""),
		"android_download_url": st.GetString(ctx, "android_download_url", ""),
	})
}

// UserTelegramBotInfo serves GET /api/v1/user/telegram/getBotInfo.
func (h *ClientV1Handler) UserTelegramBotInfo(c *gin.Context) {
	ctx := c.Request.Context()
	username := strings.TrimPrefix(strings.TrimSpace(h.services.Setting.GetString(ctx, "telegram_bot_username", "")), "@")
	v1OK(c, gin.H{"username": username})
}

// UserGiftCardCheck serves POST /api/v1/user/gift-card/check.
func (h *ClientV1Handler) UserGiftCardCheck(c *gin.Context) {
	var body struct {
		Code string `json:"code"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid gift card payload")
		return
	}
	preview, err := h.services.GiftCard.Preview(c.Request.Context(), middleware.UserID(c), body.Code)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, preview)
}

// UserGiftCardRedeem serves POST /api/v1/user/gift-card/redeem.
func (h *ClientV1Handler) UserGiftCardRedeem(c *gin.Context) {
	var body struct {
		Code string `json:"code"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		v1Fail(c, http.StatusBadRequest, "Invalid gift card payload")
		return
	}
	res, err := h.services.GiftCard.Redeem(
		c.Request.Context(),
		middleware.UserID(c),
		body.Code,
		c.ClientIP(),
		c.GetHeader("User-Agent"),
	)
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, res)
}

// UserActiveSessions serves GET /api/v1/user/getActiveSession.
func (h *ClientV1Handler) UserActiveSessions(c *gin.Context) {
	sessions, err := h.services.Auth.ListSessions(c.Request.Context(), middleware.UserID(c), middleware.CurrentTokenID(c))
	if err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, sessions)
}

// UserRemoveActiveSession serves POST /api/v1/user/removeActiveSession.
func (h *ClientV1Handler) UserRemoveActiveSession(c *gin.Context) {
	var body struct {
		SessionID flexInt64 `json:"session_id"`
		ID        flexInt64 `json:"id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		v1Fail(c, http.StatusBadRequest, "Invalid session payload")
		return
	}
	sid := uint64(body.SessionID)
	if sid == 0 && body.ID > 0 {
		sid = uint64(body.ID)
	}
	if sid == 0 {
		v1Fail(c, http.StatusBadRequest, "Session id is required")
		return
	}
	if err := h.services.Auth.RevokeSession(c.Request.Context(), middleware.UserID(c), sid); err != nil {
		v1WriteErr(c, err)
		return
	}
	v1OK(c, true)
}

// =============================================================================
// Formatting, Envelopes & Type Conversion Helpers
// =============================================================================

func v1OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "操作成功",
		"data":    data,
		"error":   nil,
	})
}

func v1OKWithTotal(c *gin.Context, data any, total int64) {
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "操作成功",
		"data":    data,
		"total":   total,
		"error":   nil,
	})
}

func v1Fail(c *gin.Context, status int, msg string) {
	if status <= 0 {
		status = http.StatusBadRequest
	}
	msg = sanitizeV1ErrorMessage(msg)
	c.JSON(status, gin.H{
		"status":  "fail",
		"message": msg,
		"data":    nil,
		"error":   nil,
	})
}

func v1BindJSON(c *gin.Context, dst any, badReqMsg string) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		if middleware.IsMaxBytesError(err) {
			v1Fail(c, http.StatusRequestEntityTooLarge, "Request payload too large")
			return false
		}
		v1Fail(c, http.StatusBadRequest, badReqMsg)
		return false
	}
	return true
}

func v1WriteErr(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if middleware.IsMaxBytesError(err) {
		v1Fail(c, http.StatusRequestEntityTooLarge, "Request payload too large")
		return
	}
	if ae, ok := service.AsAppError(err); ok {
		status := ae.HTTPStatus
		if status <= 0 {
			status = http.StatusBadRequest
		}
		v1Fail(c, status, ae.Message)
		return
	}
	switch {
	case errors.Is(err, nodesvc.ErrNodeNotFound),
		errors.Is(err, nodesvc.ErrGroupNotFound),
		errors.Is(err, nodesvc.ErrRouteNotFound),
		errors.Is(err, nodesvc.ErrMachineNotFound),
		errors.Is(err, payment.ErrGatewayNotFound),
		errors.Is(err, payment.ErrDriverNotFound):
		v1Fail(c, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, nodesvc.ErrGroupInUse):
		v1Fail(c, http.StatusConflict, err.Error())
		return
	case errors.Is(err, nodesvc.ErrInvalidProtocol),
		errors.Is(err, nodesvc.ErrInvalidAction),
		errors.Is(err, payment.ErrInvalidConfig),
		errors.Is(err, payment.ErrGatewayDisabled),
		errors.Is(err, database.ErrInvalidFilterJSON),
		errors.Is(err, database.ErrInvalidFilterField),
		errors.Is(err, database.ErrInvalidFilterOp),
		errors.Is(err, database.ErrInvalidFilterValue),
		errors.Is(err, database.ErrInvalidSortField),
		errors.Is(err, database.ErrInvalidSortDir):
		v1Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	v1Fail(c, http.StatusInternalServerError, "Internal server error")
}

func sanitizeV1ErrorMessage(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return "Request failed"
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "xboard") ||
		strings.Contains(lower, "v2board") ||
		strings.Contains(lower, "laravel") ||
		strings.Contains(lower, "yabox") {
		return "Request failed"
	}
	return trimmed
}

func toV1PlanMap(p service.PlanDTO) gin.H {
	var contentPtr *string
	if p.Content != "" {
		cp := p.Content
		contentPtr = &cp
	}
	tags := p.Tags
	if tags == nil {
		tags = []string{}
	}
	var capLimit *int
	if p.CapacityLimit != nil {
		if p.RemainingCapacity != nil {
			v := *p.RemainingCapacity
			capLimit = &v
		} else {
			v := *p.CapacityLimit
			capLimit = &v
		}
	}
	return gin.H{
		"id":                   p.ID,
		"group_id":             derefInt64(p.GroupID),
		"transfer_enable":      p.TransferGB, // GiB, matching Xboard V1 & Dart Plan.fromJson
		"name":                 p.Name,
		"tags":                 tags,
		"speed_limit":          p.SpeedLimit,
		"device_limit":         p.DeviceLimit,
		"show":                 p.Show,
		"sell":                 p.Sell,
		"renew":                p.Renew,
		"content":              contentPtr,
		"month_price":          centPricePtr(p.Prices, model.PeriodMonthly),
		"quarter_price":        centPricePtr(p.Prices, model.PeriodQuarterly),
		"half_year_price":      centPricePtr(p.Prices, model.PeriodHalfYearly),
		"year_price":           centPricePtr(p.Prices, model.PeriodYearly),
		"two_year_price":       centPricePtr(p.Prices, model.PeriodTwoYearly),
		"three_year_price":     centPricePtr(p.Prices, model.PeriodThreeYearly),
		"onetime_price":        centPricePtr(p.Prices, model.PeriodOnetime),
		"reset_price":          centPricePtr(p.Prices, model.PeriodResetTraffic),
		"capacity_limit":       capLimit,
		"reset_traffic_method": p.ResetTrafficMethod,
		"sort":                 p.Sort,
		"created_at":           p.CreatedAt,
		"updated_at":           p.UpdatedAt,
	}
}

func centPricePtr(prices map[string]int64, canonicalKey string) *int64 {
	if prices == nil {
		return nil
	}
	if v, ok := prices[canonicalKey]; ok {
		cp := v
		return &cp
	}
	return nil
}

func firstAvailableCentPrice(prices map[string]int64) *int64 {
	order := []string{
		model.PeriodMonthly,
		model.PeriodQuarterly,
		model.PeriodHalfYearly,
		model.PeriodYearly,
		model.PeriodTwoYearly,
		model.PeriodThreeYearly,
		model.PeriodOnetime,
		model.PeriodResetTraffic,
	}
	for _, k := range order {
		if p := centPricePtr(prices, k); p != nil {
			return p
		}
	}
	return nil
}

func formatV1Order(o model.Order, plan *service.PlanDTO) gin.H {
	var planObj any
	if plan != nil {
		planObj = toV1PlanMap(*plan)
	}
	return gin.H{
		"id":              o.ID,
		"plan_id":         o.PlanID,
		"trade_no":        o.TradeNo,
		"type":            o.Type,
		"period":          model.LegacyPeriodKey(o.Period),
		"total_amount":    o.TotalAmount,
		"handling_amount": o.HandlingAmount,
		"balance_amount":  o.BalanceAmount,
		"discount_amount": o.DiscountAmount,
		"surplus_amount":  o.SurplusAmount,
		"refund_amount":   o.SurplusCredit,
		"status":          o.Status,
		"paid_at":         posInt64Ptr(o.PaidAt),
		"created_at":      o.CreatedAt,
		"updated_at":      o.UpdatedAt,
		"plan":            planObj,
	}
}

func formatV1PaymentMethod(g payment.GatewayPublicDTO) gin.H {
	return gin.H{
		"id":                   g.ID,
		"name":                 g.Name,
		"payment":              g.Driver,
		"icon":                 g.Icon,
		"handling_fee_fixed":   g.HandlingFeeFixed,
		"handling_fee_percent": g.HandlingFeePercent,
		"is_available":         true,
	}
}

func formatV1InviteCode(ic model.InviteCode) gin.H {
	return gin.H{
		"id":         ic.ID,
		"user_id":    ic.UserID,
		"code":       ic.Code,
		"pv":         ic.PV,
		"status":     ic.Status != 0, // strict JSON bool: false=unused, true=used
		"created_at": ic.CreatedAt,
		"updated_at": ic.UpdatedAt,
	}
}

func formatV1Ticket(t model.Ticket) gin.H {
	return gin.H{
		"id":           t.ID,
		"user_id":      t.UserID,
		"subject":      t.Subject,
		"level":        t.Level,
		"status":       t.Status,
		"reply_status": legacyReplyStatus(t.ReplyStatus),
		"message":      nil,
		"created_at":   t.CreatedAt,
		"updated_at":   t.UpdatedAt,
	}
}

// legacyReplyStatus converts Yabox's post-2026-04-21 reply_status (0=waiting, 1=replied)
// to Xboard-Mihomo's expected legacy polarity (1=pending/waiting, 0=replied).
func legacyReplyStatus(rs int) int {
	if rs == model.TicketReplyWaiting {
		return 1
	}
	return 0
}

func orderStatusMessage(status int) string {
	switch status {
	case model.OrderStatusPending:
		return "Pending payment"
	case model.OrderStatusProcessing:
		return "Processing"
	case model.OrderStatusCancelled:
		return "Cancelled"
	case model.OrderStatusCompleted:
		return "Completed"
	case model.OrderStatusDiscounted:
		return "Discounted"
	default:
		return "Unknown"
	}
}

func parseV1PageArgs(c *gin.Context, defaultPageSize int) (int, int) {
	if defaultPageSize <= 0 {
		defaultPageSize = 10
	}
	page := 1
	for _, key := range []string{"current", "page"} {
		if raw := strings.TrimSpace(c.Query(key)); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				page = n
				break
			}
		}
	}
	pageSize := defaultPageSize
	for _, key := range []string{"page_size", "per_page"} {
		if raw := strings.TrimSpace(c.Query(key)); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				pageSize = n
				break
			}
		}
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}

func posInt64Ptr(p *int64) *int64 {
	if p == nil || *p <= 0 {
		return nil
	}
	v := *p
	return &v
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func coalesceStr(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func flexInt64Ptr(v *flexInt64) *int64 {
	if v == nil {
		return nil
	}
	n := int64(*v)
	return &n
}

// flexBool unmarshals JSON booleans (true/false), integers (0/1), or strings ("0"/"1"/"true"/"false").
type flexBool bool

func (f *flexBool) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	switch strings.ToLower(trimmed) {
	case "true", "1", `"1"`, `"true"`:
		*f = true
		return nil
	case "false", "0", `"0"`, `"false"`, "", `""`, "null":
		*f = false
		return nil
	}
	var fl float64
	if err := json.Unmarshal(data, &fl); err == nil {
		*f = fl != 0
		return nil
	}
	return fmt.Errorf("invalid boolean value: %s", trimmed)
}

func flexBoolPtr(v *flexBool) *bool {
	if v == nil {
		return nil
	}
	b := bool(*v)
	return &b
}
