package middleware

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/stealth"
	"yabox/pkg/crypto"
	"yabox/pkg/resp"
)

const (
	ctxKeyUser       = "yabox.auth.user"
	ctxKeyUserID     = "yabox.auth.user_id"
	ctxKeyTokenID    = "yabox.auth.token_id"
	ctxKeyAuthToken  = "yabox.auth.raw_token"
	ctxKeyAuthSource = "yabox.auth.source"

	AuthSourceHeader = "header"
	AuthSourceCookie = "cookie"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrAccountDisabled = errors.New("account disabled")
)

// SettingLookup is the minimal read-only settings interface consumed by middleware
// so B2's SettingService can be injected without circular package dependencies.
type SettingLookup interface {
	GetString(ctx context.Context, key, defaultVal string) string
	GetBool(ctx context.Context, key string, defaultVal bool) bool
	GetInt(ctx context.Context, key string, defaultVal int) int
}

// CurrentUser returns the authenticated user stored on the Gin context, or nil.
func CurrentUser(c *gin.Context) *model.User {
	if c == nil {
		return nil
	}
	v, ok := c.Get(ctxKeyUser)
	if !ok {
		return nil
	}
	u, _ := v.(*model.User)
	return u
}

// UserID returns the authenticated user's ID, or 0 if unauthenticated.
func UserID(c *gin.Context) int64 {
	if c == nil {
		return 0
	}
	if v, ok := c.Get(ctxKeyUserID); ok {
		if id, ok := v.(int64); ok {
			return id
		}
	}
	if u := CurrentUser(c); u != nil {
		return u.ID
	}
	return 0
}

// CurrentTokenID returns the personal_access_tokens.id backing the current request, or 0.
func CurrentTokenID(c *gin.Context) uint64 {
	if c == nil {
		return 0
	}
	v, ok := c.Get(ctxKeyTokenID)
	if !ok {
		return 0
	}
	id, _ := v.(uint64)
	return id
}

// CurrentAuthToken returns the raw session token extracted for the current request.
func CurrentAuthToken(c *gin.Context) string {
	if c == nil {
		return ""
	}
	v, ok := c.Get(ctxKeyAuthToken)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// CurrentAuthSource returns AuthSourceHeader ("header") or AuthSourceCookie ("cookie").
func CurrentAuthSource(c *gin.Context) string {
	if c == nil {
		return ""
	}
	v, ok := c.Get(ctxKeyAuthSource)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// SetAuthContext populates the canonical authentication context values on c.
func SetAuthContext(c *gin.Context, user *model.User, tokenID uint64, rawToken string) {
	if c == nil || user == nil {
		return
	}
	c.Set(ctxKeyUser, user)
	c.Set(ctxKeyUserID, user.ID)
	c.Set(ctxKeyTokenID, tokenID)
	c.Set(ctxKeyAuthToken, rawToken)
}

func setAuthContextWithSource(c *gin.Context, user *model.User, tokenID uint64, rawToken, source string) {
	SetAuthContext(c, user, tokenID, rawToken)
	if c != nil && source != "" {
		c.Set(ctxKeyAuthSource, source)
	}
}

// AuthMiddleware handles dual-transport session authentication, ban enforcement,
// Sanctum compatibility, and 404-masked Operator Console RBAC.
type AuthMiddleware struct {
	db               *gorm.DB
	cfg              *config.Config
	responder        *stealth.Responder
	consoleAllowlist []*net.IPNet
}

// NewAuthMiddleware constructs an AuthMiddleware.
func NewAuthMiddleware(db *gorm.DB, cfg *config.Config, responder *stealth.Responder) (*AuthMiddleware, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	allowlist, err := cfg.ParsedConsoleAllowlist()
	if err != nil {
		return nil, err
	}
	return &AuthMiddleware{
		db:               db,
		cfg:              cfg,
		responder:        responder,
		consoleAllowlist: allowlist,
	}, nil
}

// ExtractToken reads the session token from:
//  1. Configured custom header (cfg.Auth.HeaderName, default X-Session-Token)
//  2. Standard Authorization: Bearer <token> header
//  3. Configured HttpOnly cookie (cfg.Auth.CookieName, default sid)
func (m *AuthMiddleware) ExtractToken(c *gin.Context) string {
	tok, _ := m.ExtractTokenWithSource(c)
	return tok
}

// ExtractTokenWithSource extracts the session token along with its transport source
// (AuthSourceHeader or AuthSourceCookie) so cookie-only mutating requests can enforce CSRF checks.
func (m *AuthMiddleware) ExtractTokenWithSource(c *gin.Context) (string, string) {
	if headerName := strings.TrimSpace(m.cfg.Auth.HeaderName); headerName != "" {
		if raw := strings.TrimSpace(c.GetHeader(headerName)); raw != "" {
			return crypto.StripBearerPrefix(raw), AuthSourceHeader
		}
	}
	if authHeader := strings.TrimSpace(c.GetHeader("Authorization")); authHeader != "" {
		return crypto.StripBearerPrefix(authHeader), AuthSourceHeader
	}
	if cookieName := strings.TrimSpace(m.cfg.Auth.CookieName); cookieName != "" {
		if cookieVal, err := c.Cookie(cookieName); err == nil && strings.TrimSpace(cookieVal) != "" {
			return crypto.StripBearerPrefix(cookieVal), AuthSourceCookie
		}
	}
	return "", ""
}

// ResolveSession validates rawToken against personal_access_tokens (SHA-256 hash)
// or HS256 JWT fallback, verifies expiry, loads the user, and rejects banned accounts.
func (m *AuthMiddleware) ResolveSession(ctx context.Context, rawToken string) (*model.User, uint64, error) {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" || m.db == nil {
		return nil, 0, ErrUnauthenticated
	}

	parsedID, plain, hasID := crypto.ParseSanctumToken(trimmed)
	if plain == "" {
		return nil, 0, ErrUnauthenticated
	}
	if hasID && !m.cfg.Auth.AcceptLegacySanctum {
		return nil, 0, ErrUnauthenticated
	}

	// 1. Primary path: DB-backed opaque / Sanctum SHA-256 token lookup.
	hash := crypto.HashToken(plain)
	var pat model.PersonalAccessToken
	q := m.db.WithContext(ctx).
		Where("token = ? AND tokenable_type = ?", hash, model.TokenableTypeUser)
	if hasID {
		q = q.Where("id = ?", parsedID)
	}
	if err := q.First(&pat).Error; err == nil {
		now := time.Now().UTC()
		if pat.IsExpired(now) {
			return nil, 0, ErrUnauthenticated
		}
		var user model.User
		if err := m.db.WithContext(ctx).First(&user, pat.TokenableID).Error; err != nil {
			return nil, 0, ErrUnauthenticated
		}
		if user.Banned {
			return nil, 0, ErrAccountDisabled
		}
		// Throttled last_used_at refresh (at most once every 5 minutes).
		if pat.LastUsedAt == nil || pat.LastUsedAt.IsZero() || now.Sub(pat.LastUsedAt.Time) >= 5*time.Minute {
			ft := model.NewFlexibleTime(now)
			_ = m.db.WithContext(ctx).
				Model(&model.PersonalAccessToken{}).
				Where("id = ?", pat.ID).
				UpdateColumn("last_used_at", ft).Error
		}
		return &user, pat.ID, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, err
	}

	// 2. Secondary path: signed HS256 JWT fallback.
	if !hasID && strings.Count(plain, ".") == 2 && m.cfg.Auth.JWTSecret != "" {
		claims, err := crypto.ParseJWT(m.cfg.Auth.JWTSecret, plain)
		if err != nil || claims.UserID <= 0 {
			return nil, 0, ErrUnauthenticated
		}
		// If JWT binds a session TokenID, verify the backing session has not been revoked/expired.
		if claims.TokenID > 0 {
			var boundPAT model.PersonalAccessToken
			if err := m.db.WithContext(ctx).
				Where("id = ? AND tokenable_type = ? AND tokenable_id = ?", claims.TokenID, model.TokenableTypeUser, claims.UserID).
				First(&boundPAT).Error; err != nil {
				return nil, 0, ErrUnauthenticated
			}
			if boundPAT.IsExpired(time.Now().UTC()) {
				return nil, 0, ErrUnauthenticated
			}
		}
		var user model.User
		if err := m.db.WithContext(ctx).First(&user, claims.UserID).Error; err != nil {
			return nil, 0, ErrUnauthenticated
		}
		if user.Banned {
			return nil, 0, ErrAccountDisabled
		}
		return &user, claims.TokenID, nil
	}

	return nil, 0, ErrUnauthenticated
}

// ValidateCookieCSRF enforces same-origin CSRF checks on state-changing requests
// authenticated ONLY via HttpOnly cookie (requests authenticated via custom header
// X-Session-Token or Authorization: Bearer bypass this check cleanly).
func (m *AuthMiddleware) ValidateCookieCSRF(c *gin.Context, source string) bool {
	if source != AuthSourceCookie || !isStateChangingMethod(c.Request.Method) {
		return true
	}

	// 1. Fetch Metadata header check (modern browsers always send Sec-Fetch-Site on cross-site requests).
	if sfs := strings.ToLower(strings.TrimSpace(c.GetHeader("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}

	// 2. Origin header check (sent by all browsers on cross-origin POST/PUT/PATCH/DELETE).
	if origin := strings.TrimSpace(c.GetHeader("Origin")); origin != "" {
		if strings.EqualFold(origin, "null") {
			return false
		}
		return m.isTrustedOrigin(c, origin)
	}

	// 3. Fallback Referer header check when Origin is absent.
	if referer := strings.TrimSpace(c.GetHeader("Referer")); referer != "" {
		return m.isTrustedOrigin(c, referer)
	}

	return true
}

func (m *AuthMiddleware) isTrustedOrigin(c *gin.Context, rawOriginOrReferer string) bool {
	u, err := url.Parse(rawOriginOrReferer)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}

	// Compare normalized scheme+host[:port] or host against the target request Host / X-Forwarded-Host.
	originHost := normalizeHostPort(u.Scheme, u.Host)
	reqHosts := []string{}
	if xfHost := strings.TrimSpace(c.GetHeader("X-Forwarded-Host")); xfHost != "" {
		first := strings.TrimSpace(strings.Split(xfHost, ",")[0])
		if first != "" {
			reqHosts = append(reqHosts, first)
		}
	}
	if h := strings.TrimSpace(c.Request.Host); h != "" {
		reqHosts = append(reqHosts, h)
	}

	reqScheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0]), "https") {
		reqScheme = "https"
	}

	for _, rh := range reqHosts {
		if strings.EqualFold(originHost, normalizeHostPort(reqScheme, rh)) {
			return true
		}
		// Also accept matching hostname+port when scheme differs only because TLS terminates at proxy.
		if strings.EqualFold(u.Host, rh) {
			return true
		}
	}

	// Allow explicitly allowlisted CORS origins (never "*").
	if m.cfg != nil {
		normOrigin := strings.ToLower(u.Scheme + "://" + u.Host)
		for _, allowed := range m.cfg.Stealth.CORSAllowedOrigins {
			normAllowed := strings.ToLower(strings.TrimRight(strings.TrimSpace(allowed), "/"))
			if normAllowed != "" && normAllowed != "*" && normAllowed == normOrigin {
				return true
			}
		}
	}
	return false
}

func normalizeHostPort(scheme, hostport string) string {
	h := strings.ToLower(strings.TrimSpace(hostport))
	if scheme == "https" && strings.HasSuffix(h, ":443") {
		return strings.TrimSuffix(h, ":443")
	}
	if scheme == "http" && strings.HasSuffix(h, ":80") {
		return strings.TrimSuffix(h, ":80")
	}
	return h
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// UserAuth requires an authenticated, non-banned user and enforces CSRF on cookie-only mutations.
func (m *AuthMiddleware) UserAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, source := m.ExtractTokenWithSource(c)
		user, tokenID, err := m.ResolveSession(c.Request.Context(), raw)
		if err != nil {
			if errors.Is(err, ErrAccountDisabled) {
				resp.Error(c, 403, resp.CodeAccountDisabled, "Account is disabled")
			} else {
				resp.Unauthorized(c, "Authentication required")
			}
			c.Abort()
			return
		}
		if !m.ValidateCookieCSRF(c, source) {
			resp.Forbidden(c, "Cross-origin state-changing request rejected")
			c.Abort()
			return
		}
		setAuthContextWithSource(c, user, tokenID, raw, source)
		c.Next()
	}
}

// AdminAuth requires an authenticated, non-banned admin user (and optional IP allowlist).
// When stealth.hide_console_as_404 is true (default), any failed check returns the exact
// byte-for-byte neutral 404/decoy response to eliminate admin path brute-force oracles.
func (m *AuthMiddleware) AdminAuth() gin.HandlerFunc {
	return m.requireConsoleRole(false)
}

// StaffOrAdminAuth requires an authenticated, non-banned staff or admin user with 404 masking.
func (m *AuthMiddleware) StaffOrAdminAuth() gin.HandlerFunc {
	return m.requireConsoleRole(true)
}

// RequireAdminOnly enforces strict full-administrator privilege (rejecting staff-only users)
// as a defense-in-depth guard for sensitive console routes.
func (m *AuthMiddleware) RequireAdminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := CurrentUser(c)
		if user == nil || !user.IsAdmin {
			if m.cfg.Stealth.HideConsoleAs404 {
				m.responder.NeutralNotFound(c)
				return
			}
			resp.Forbidden(c, "Administrator privileges required")
			c.Abort()
			return
		}
		c.Next()
	}
}

func (m *AuthMiddleware) requireConsoleRole(allowStaff bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !stealth.IsIPAllowed(c.ClientIP(), m.consoleAllowlist) {
			m.responder.NeutralNotFound(c)
			return
		}

		raw, source := m.ExtractTokenWithSource(c)
		user, tokenID, err := m.ResolveSession(c.Request.Context(), raw)
		if err != nil {
			if m.cfg.Stealth.HideConsoleAs404 {
				m.responder.NeutralNotFound(c)
				return
			}
			if errors.Is(err, ErrAccountDisabled) {
				resp.Error(c, 403, resp.CodeAccountDisabled, "Account is disabled")
			} else {
				resp.Unauthorized(c, "Authentication required")
			}
			c.Abort()
			return
		}

		allowed := user.IsAdmin || (allowStaff && user.IsStaff)
		if !allowed {
			if m.cfg.Stealth.HideConsoleAs404 {
				m.responder.NeutralNotFound(c)
				return
			}
			resp.Forbidden(c, "Insufficient privileges")
			c.Abort()
			return
		}

		if !m.ValidateCookieCSRF(c, source) {
			resp.Forbidden(c, "Cross-origin state-changing request rejected")
			c.Abort()
			return
		}

		setAuthContextWithSource(c, user, tokenID, raw, source)
		c.Next()
	}
}

// OptionalUserAuth attaches user context when a valid token is present without blocking anonymous calls.
// If authenticated solely via cookie on a state-changing method from a cross-origin caller, rejects with 403.
func (m *AuthMiddleware) OptionalUserAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if raw, source := m.ExtractTokenWithSource(c); raw != "" {
			if user, tokenID, err := m.ResolveSession(c.Request.Context(), raw); err == nil && user != nil {
				if !m.ValidateCookieCSRF(c, source) {
					resp.Forbidden(c, "Cross-origin state-changing request rejected")
					c.Abort()
					return
				}
				setAuthContextWithSource(c, user, tokenID, raw, source)
			}
		}
		c.Next()
	}
}
