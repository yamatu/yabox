package handler

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// AuthHandler serves session and authentication endpoints under {api}/session/*.
type AuthHandler struct {
	cfg      *config.Config
	services *service.Container
	authMW   *middleware.AuthMiddleware
	rl       *middleware.RateLimiter
}

// NewAuthHandler constructs an AuthHandler.
func NewAuthHandler(cfg *config.Config, services *service.Container, authMW *middleware.AuthMiddleware) *AuthHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &AuthHandler{
		cfg:      cfg,
		services: services,
		authMW:   authMW,
	}
}

// SetRateLimiter attaches a RateLimiter for brute-force protection on auth endpoints.
func (h *AuthHandler) SetRateLimiter(rl *middleware.RateLimiter) {
	h.rl = rl
}

func (h *AuthHandler) limitIP(prefix string, limit int, window time.Duration) gin.HandlerFunc {
	if h.rl == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return h.rl.ByIP(prefix, limit, window)
}

// RegisterRoutes mounts {api}/session/* endpoints with tight brute-force rate limits.
func (h *AuthHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/signin", h.limitIP("auth:signin", 30, time.Minute), h.SignIn)
	rg.POST("/signup", h.limitIP("auth:signup", 20, time.Minute), h.SignUp)
	rg.POST("/signout", h.authMW.OptionalUserAuth(), h.SignOut)
	rg.POST("/otp", h.limitIP("auth:otp", 15, time.Minute), h.SendOTP)
	rg.POST("/recover", h.limitIP("auth:recover", 15, time.Minute), h.Recover)
	rg.POST("/magic-link", h.limitIP("auth:magic", 15, time.Minute), h.MagicLink)
	rg.GET("/exchange", h.limitIP("auth:exchange", 30, time.Minute), h.Exchange)
	rg.POST("/handoff", h.authMW.UserAuth(), h.Handoff)
	rg.POST("/oauth/tg", h.limitIP("auth:tg", 30, time.Minute), h.TelegramOAuth)
}

func (h *AuthHandler) writeAuthSession(c *gin.Context, res *service.AuthResult) {
	setSessionCookie(c, h.cfg, res.AccessToken, res.ExpiresAt)
	resp.OK(c, gin.H{
		"access_token": res.AccessToken,
		"expires_at":   res.ExpiresAt,
		"role":         res.Role,
		"sub_token":    res.SubToken,
	})
}

// SignIn handles POST {api}/session/signin.
func (h *AuthHandler) SignIn(c *gin.Context) {
	var body struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		Remember     bool   `json:"remember"`
		CaptchaToken string `json:"captcha_token"`
	}
	if !bindJSON(c, &body, "Invalid sign-in payload") {
		return
	}
	res, err := h.services.Auth.SignIn(c.Request.Context(), service.SignInInput{
		Email:        body.Email,
		Password:     body.Password,
		Remember:     body.Remember,
		CaptchaToken: body.CaptchaToken,
		ClientIP:     c.ClientIP(),
		UserAgent:    c.GetHeader("User-Agent"),
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	h.writeAuthSession(c, res)
}

// SignUp handles POST {api}/session/signup.
func (h *AuthHandler) SignUp(c *gin.Context) {
	var body struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		InviteCode   string `json:"invite_code"`
		OTPCode      string `json:"otp_code"`
		CaptchaToken string `json:"captcha_token"`
	}
	if !bindJSON(c, &body, "Invalid sign-up payload") {
		return
	}
	res, err := h.services.Auth.SignUp(c.Request.Context(), service.SignUpInput{
		Email:        body.Email,
		Password:     body.Password,
		InviteCode:   body.InviteCode,
		OTPCode:      body.OTPCode,
		CaptchaToken: body.CaptchaToken,
		ClientIP:     c.ClientIP(),
		UserAgent:    c.GetHeader("User-Agent"),
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	h.writeAuthSession(c, res)
}

// SignOut handles POST {api}/session/signout.
func (h *AuthHandler) SignOut(c *gin.Context) {
	uid := middleware.UserID(c)
	tid := middleware.CurrentTokenID(c)
	if uid > 0 && tid > 0 {
		_ = h.services.Auth.SignOut(c.Request.Context(), uid, tid)
	}
	clearSessionCookie(c, h.cfg)
	resp.OK(c, gin.H{"signed_out": true})
}

// SendOTP handles POST {api}/session/otp.
func (h *AuthHandler) SendOTP(c *gin.Context) {
	var body struct {
		Email        string `json:"email"`
		Purpose      string `json:"purpose"`
		CaptchaToken string `json:"captcha_token"`
	}
	if !bindJSON(c, &body, "Invalid OTP request") {
		return
	}
	cooldown, err := h.services.Auth.SendOTP(c.Request.Context(), service.SendOTPInput{
		Email:        body.Email,
		Purpose:      body.Purpose,
		CaptchaToken: body.CaptchaToken,
		ClientIP:     c.ClientIP(),
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"cooldown_sec": cooldown})
}

// Recover handles POST {api}/session/recover.
func (h *AuthHandler) Recover(c *gin.Context) {
	var body struct {
		Email       string `json:"email"`
		OTPCode     string `json:"otp_code"`
		NewPassword string `json:"new_password"`
	}
	if !bindJSON(c, &body, "Invalid recovery payload") {
		return
	}
	if err := h.services.Auth.RecoverPassword(c.Request.Context(), service.RecoverInput{
		Email:       body.Email,
		OTPCode:     body.OTPCode,
		NewPassword: body.NewPassword,
	}); err != nil {
		writeErr(c, err)
		return
	}
	clearSessionCookie(c, h.cfg)
	resp.OK(c, gin.H{"recovered": true})
}

// MagicLink handles POST {api}/session/magic-link.
func (h *AuthHandler) MagicLink(c *gin.Context) {
	var body struct {
		Email    string `json:"email"`
		Redirect string `json:"redirect"`
	}
	if !bindJSON(c, &body, "Invalid magic-link payload") {
		return
	}
	ctx := c.Request.Context()
	if err := h.services.Auth.SendMagicLink(ctx, body.Email, body.Redirect, resolvePanelOrigin(ctx, h.services.Setting, c)); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"sent": true})
}

// Exchange handles GET {api}/session/exchange?code=<temp_token> (or ?token=...).
func (h *AuthHandler) Exchange(c *gin.Context) {
	if rawRedir := c.Query("redirect"); strings.TrimSpace(rawRedir) != "" {
		if _, err := service.ValidateLocalRedirect(rawRedir); err != nil {
			resp.ValidationError(c, "Invalid redirect URL", map[string]string{"redirect": err.Error()})
			return
		}
	}
	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		code = strings.TrimSpace(c.Query("token"))
	}
	res, err := h.services.Auth.ExchangeTempToken(c.Request.Context(), code, c.ClientIP(), c.GetHeader("User-Agent"))
	if err != nil {
		writeErr(c, err)
		return
	}
	h.writeAuthSession(c, res)
}

// Handoff handles POST {api}/session/handoff (authenticated).
func (h *AuthHandler) Handoff(c *gin.Context) {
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

// TelegramOAuth handles POST {api}/session/oauth/tg.
func (h *AuthHandler) TelegramOAuth(c *gin.Context) {
	var body struct {
		ID        flexInt64 `json:"id"`
		FirstName string    `json:"first_name"`
		LastName  string    `json:"last_name"`
		Username  string    `json:"username"`
		PhotoURL  string    `json:"photo_url"`
		AuthDate  flexInt64 `json:"auth_date"`
		Hash      string    `json:"hash"`
	}
	if !bindJSON(c, &body, "Invalid Telegram authentication payload") {
		return
	}
	res, err := h.services.Auth.TelegramLogin(c.Request.Context(), service.TelegramAuthPayload{
		ID:        int64(body.ID),
		FirstName: body.FirstName,
		LastName:  body.LastName,
		Username:  body.Username,
		PhotoURL:  body.PhotoURL,
		AuthDate:  int64(body.AuthDate),
		Hash:      body.Hash,
	}, c.ClientIP(), c.GetHeader("User-Agent"))
	if err != nil {
		writeErr(c, err)
		return
	}
	h.writeAuthSession(c, res)
}
