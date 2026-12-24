package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
)

const (
	otpTTL           = 300 * time.Second
	otpCooldownTTL   = 60 * time.Second
	magicLinkTTL     = 300 * time.Second
	quickLoginTTL    = 60 * time.Second
	forgetLockoutTTL = 5 * time.Minute
	forgetMaxTries   = 3
)

// AuthResult is returned after successful sign-in, sign-up, token exchange, or Telegram login.
type AuthResult struct {
	AccessToken string `json:"access_token"`
	ExpiresAt   int64  `json:"expires_at"`
	Role        string `json:"role"`
	SubToken    string `json:"sub_token"`
	UserID      int64  `json:"user_id"`
	TokenID     uint64 `json:"-"`
}

// SignInInput holds credentials for SignIn.
type SignInInput struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	Remember     bool   `json:"remember"`
	CaptchaToken string `json:"captcha_token"`
	ClientIP     string `json:"-"`
	UserAgent    string `json:"-"`
}

// SignUpInput holds inputs for SignUp.
type SignUpInput struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	InviteCode   string `json:"invite_code"`
	OTPCode      string `json:"otp_code"`
	CaptchaToken string `json:"captcha_token"`
	ClientIP     string `json:"-"`
	UserAgent    string `json:"-"`
}

// SendOTPInput holds parameters for SendOTP.
type SendOTPInput struct {
	Email        string `json:"email"`
	Purpose      string `json:"purpose"` // "signup" | "recover"
	CaptchaToken string `json:"captcha_token"`
	ClientIP     string `json:"-"`
}

// RecoverInput holds parameters for RecoverPassword.
type RecoverInput struct {
	Email       string `json:"email"`
	OTPCode     string `json:"otp_code"`
	NewPassword string `json:"new_password"`
}

// QuickLoginResult holds a single-use handoff login link.
type QuickLoginResult struct {
	URL       string `json:"url"`
	ExpiresIn int    `json:"expires_in"`
	Code      string `json:"-"`
}

// SessionDTO describes an active personal_access_tokens row for a user.
type SessionDTO struct {
	ID         uint64 `json:"id"`
	Label      string `json:"label"`
	IsCurrent  bool   `json:"is_current"`
	LastUsedAt int64  `json:"last_used_at"`
	CreatedAt  int64  `json:"created_at"`
	ExpiresAt  int64  `json:"expires_at"`
}

// TelegramAuthPayload matches Telegram Login Widget callback fields.
type TelegramAuthPayload struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	PhotoURL  string `json:"photo_url"`
	AuthDate  int64  `json:"auth_date"`
	Hash      string `json:"hash"`
}

// AuthService manages registration, login, legacy password migration, OTP, Captcha,
// magic-link / quick-login exchange, Telegram OAuth, and session lifecycle.
type AuthService struct {
	db           *gorm.DB
	cache        cache.Store
	cfg          *config.Config
	settings     *SettingService
	mailTemplate *MailTemplateService
	trafficReset *TrafficResetService
	nodeSync     NodeSyncNotifier
	dispatcher   AsyncDispatcher
	httpClient   *http.Client

	recaptchaVerifyURL string
	turnstileVerifyURL string
}

// NewAuthService constructs an AuthService.
func NewAuthService(
	db *gorm.DB,
	cacheStore cache.Store,
	cfg *config.Config,
	settings *SettingService,
	mailTpl *MailTemplateService,
	trafficReset *TrafficResetService,
) *AuthService {
	if cfg == nil {
		cfg = config.Default()
	}
	return &AuthService{
		db:                 db,
		cache:              cacheStore,
		cfg:                cfg,
		settings:           settings,
		mailTemplate:       mailTpl,
		trafficReset:       trafficReset,
		nodeSync:           NoopNodeSyncNotifier{},
		dispatcher:         NoopAsyncDispatcher{},
		httpClient:         &http.Client{Timeout: 10 * time.Second},
		recaptchaVerifyURL: "https://www.google.com/recaptcha/api/siteverify",
		turnstileVerifyURL: "https://challenges.cloudflare.com/turnstile/v0/siteverify",
	}
}

func (s *AuthService) SetNodeSync(n NodeSyncNotifier) {
	if n != nil {
		s.nodeSync = n
	}
}

func (s *AuthService) SetAsyncDispatcher(d AsyncDispatcher) {
	if d != nil {
		s.dispatcher = d
	}
}

// SetCaptchaEndpoints allows tests to inject mock verification URLs and HTTP client.
func (s *AuthService) SetCaptchaEndpoints(client *http.Client, recaptchaURL, turnstileURL string) {
	if client != nil {
		s.httpClient = client
	}
	if recaptchaURL != "" {
		s.recaptchaVerifyURL = recaptchaURL
	}
	if turnstileURL != "" {
		s.turnstileVerifyURL = turnstileURL
	}
}

// SignIn authenticates an existing user, supports constant-time legacy password verification
// with transparent bcrypt auto-rehash, enforces password_limit_* lockout, and issues a session.
func (s *AuthService) SignIn(ctx context.Context, input SignInInput) (*AuthResult, error) {
	normEmail, err := crypto.NormalizeEmail(input.Email)
	if err != nil {
		return nil, ErrAuthFailed("Invalid email or password")
	}
	if input.Password == "" {
		return nil, ErrAuthFailed("Invalid email or password")
	}

	limitEnabled := s.settings.GetBool(ctx, "password_limit_enable", true)
	maxTries := s.settings.GetInt(ctx, "password_limit_count", 5)
	expireMin := s.settings.GetInt(ctx, "password_limit_expire", 60)
	if maxTries <= 0 {
		maxTries = 5
	}
	if expireMin <= 0 {
		expireMin = 60
	}
	lockKey := "PASSWORD_ERROR_LIMIT_" + normEmail

	if limitEnabled && s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, lockKey); err == nil && ok {
			if tries, _ := strconv.Atoi(raw); tries >= maxTries {
				return nil, ErrRateLimited("Too many failed sign-in attempts; please try again later")
			}
		}
	}

	var user model.User
	if err := s.db.WithContext(ctx).Where("email = ?", normEmail).First(&user).Error; err != nil {
		s.bumpFailureCounter(ctx, limitEnabled, lockKey, time.Duration(expireMin)*time.Minute)
		return nil, ErrAuthFailed("Invalid email or password")
	}

	algo := ""
	if user.PasswordAlgo != nil {
		algo = *user.PasswordAlgo
	}
	salt := ""
	if user.PasswordSalt != nil {
		salt = *user.PasswordSalt
	}

	if !crypto.VerifyPassword(algo, salt, input.Password, user.Password) {
		s.bumpFailureCounter(ctx, limitEnabled, lockKey, time.Duration(expireMin)*time.Minute)
		return nil, ErrAuthFailed("Invalid email or password")
	}

	if user.Banned {
		return nil, ErrAccountDisabled("Account is disabled")
	}

	// Clear failed-attempt counter on successful authentication.
	if s.cache != nil {
		_ = s.cache.Del(ctx, lockKey)
	}

	now := time.Now().UTC()
	nowUnix := now.Unix()
	updates := map[string]any{
		"last_login_at": nowUnix,
		"updated_at":    nowUnix,
	}
	if ipInt := ipv4ToInt64(input.ClientIP); ipInt != nil {
		updates["last_login_ip"] = *ipInt
	}

	// Transparent auto-rehash legacy md5/sha256/salted or weak-cost bcrypt hashes to standard bcrypt.
	if crypto.NeedsRehash(algo, user.Password) {
		if newHash, err := crypto.HashPassword(input.Password); err == nil {
			updates["password"] = newHash
			updates["password_algo"] = nil
			updates["password_salt"] = nil
			user.Password = newHash
			user.PasswordAlgo = nil
			user.PasswordSalt = nil
		}
	}

	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).Updates(updates).Error; err != nil {
		return nil, err
	}

	return s.issueSession(ctx, &user, input.Remember, sessionLabel(input.UserAgent, input.ClientIP))
}

// SignUp creates a new account enforcing registration rules, email normalization, Gmail alias rules,
// domain whitelist, IP rate limit, Captcha, OTP verification, invite code, and optional trial plan.
func (s *AuthService) SignUp(ctx context.Context, input SignUpInput) (*AuthResult, error) {
	if s.settings.GetBool(ctx, "stop_register", false) {
		return nil, ErrForbidden("Registration is currently closed")
	}

	normEmail, err := crypto.NormalizeEmail(input.Email)
	if err != nil || len(normEmail) > 64 {
		return nil, ErrValidation("Invalid email address", map[string]string{"email": "invalid email format"})
	}
	if len(input.Password) < 8 || len(input.Password) > 72 {
		return nil, ErrValidation("Invalid password", map[string]string{"password": "must be between 8 and 72 characters"})
	}

	if s.settings.GetBool(ctx, "email_gmail_limit_enable", false) && crypto.HasGmailAliasChars(normEmail) {
		return nil, ErrInvalidInput("Email aliases containing '.' or '+' are not permitted")
	}

	if s.settings.GetBool(ctx, "email_whitelist_enable", false) {
		allowed := s.emailWhitelist(ctx)
		if !crypto.MatchesEmailWhitelist(normEmail, allowed) {
			return nil, ErrInvalidInput("Email domain is not in the allowed list")
		}
	}

	// IP registration rate limit.
	ipLimitEnabled := s.settings.GetBool(ctx, "register_limit_by_ip_enable", false)
	ipLimitKey := "REGISTER_IP_RATE_LIMIT_" + strings.TrimSpace(input.ClientIP)
	ipLimitExpire := time.Duration(maxInt(1, s.settings.GetInt(ctx, "register_limit_expire", 60))) * time.Minute
	if ipLimitEnabled && strings.TrimSpace(input.ClientIP) != "" && s.cache != nil {
		maxReg := maxInt(1, s.settings.GetInt(ctx, "register_limit_count", 3))
		if raw, ok, err := s.cache.Get(ctx, ipLimitKey); err == nil && ok {
			if cnt, _ := strconv.Atoi(raw); cnt >= maxReg {
				return nil, ErrRateLimited("Registration rate limit exceeded for this IP")
			}
		}
	}

	// Captcha verification if enabled.
	if s.isCaptchaEnabled(ctx) {
		if err := s.VerifyCaptcha(ctx, input.CaptchaToken, input.ClientIP); err != nil {
			return nil, err
		}
	}

	// 6-digit email OTP verification if enabled.
	if s.settings.GetBool(ctx, "email_verify", false) {
		if err := s.verifyAndConsumeOTP(ctx, normEmail, input.OTPCode); err != nil {
			return nil, err
		}
	}

	// Check duplicate email early.
	var existingCount int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("email = ?", normEmail).Count(&existingCount).Error; err != nil {
		return nil, err
	}
	if existingCount > 0 {
		return nil, ErrConflict("Email address is already registered")
	}

	// Invite code resolution.
	inviteForce := s.settings.GetBool(ctx, "invite_force", false)
	inviteCodeStr := strings.TrimSpace(input.InviteCode)
	if inviteForce && inviteCodeStr == "" {
		return nil, ErrInvalidInput("An invite code is required to register")
	}

	hashedPassword, err := crypto.HashPassword(input.Password)
	if err != nil {
		return nil, ErrInvalidInput(err.Error())
	}
	subToken, err := crypto.GenerateSubToken()
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	nowUnix := now.Unix()
	_, _ = s.settings.All(ctx)
	var createdUser model.User
	hasTrial := false

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dup int64
		if err := tx.Model(&model.User{}).Where("email = ?", normEmail).Count(&dup).Error; err != nil {
			return err
		}
		if dup > 0 {
			return ErrConflict("Email address is already registered")
		}

		var inviteUserID *int64
		if inviteCodeStr != "" {
			var codeRow model.InviteCode
			if err := lockForUpdate(tx).Where("code = ? AND status = ?", inviteCodeStr, model.InviteCodeUnused).First(&codeRow).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrInvalidInput("Invalid or expired invite code")
				}
				return err
			}
			uid := codeRow.UserID
			inviteUserID = &uid
			if !s.settings.GetBool(ctx, "invite_never_expire", false) {
				res := tx.Model(&model.InviteCode{}).
					Where("id = ? AND status = ?", codeRow.ID, model.InviteCodeUnused).
					Update("status", model.InviteCodeUsed)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return ErrInvalidInput("Invalid or expired invite code")
				}
			}
		}

		zeroExp := int64(0)
		user := model.User{
			InviteUserID:  inviteUserID,
			Email:         normEmail,
			Password:      hashedPassword,
			UUID:          crypto.GenerateUUID(),
			Token:         subToken,
			RemindExpire:  s.settings.GetBool(ctx, "default_remind_expire", true),
			RemindTraffic: s.settings.GetBool(ctx, "default_remind_traffic", true),
			ExpiredAt:     &zeroExp,
			LastLoginAt:   &nowUnix,
			LastLoginIP:   ipv4ToInt64(input.ClientIP),
		}

		// Optional trial plan assignment (try_out_plan_id + try_out_hour).
		tryPlanID := s.settings.GetInt64(ctx, "try_out_plan_id", 0)
		tryHours := s.settings.GetFloat64(ctx, "try_out_hour", 1)
		if tryPlanID > 0 && tryHours > 0 {
			var trialPlan model.Plan
			if err := tx.First(&trialPlan, tryPlanID).Error; err == nil {
				exp := now.Add(time.Duration(tryHours * float64(time.Hour))).Unix()
				user.PlanID = &trialPlan.ID
				user.GroupID = trialPlan.GroupID
				user.TransferEnable = trialPlan.TransferEnableBytes()
				user.SpeedLimit = trialPlan.SpeedLimit
				user.DeviceLimit = trialPlan.DeviceLimit
				user.ExpiredAt = &exp
				if s.trafficReset != nil {
					user.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, &user, &trialPlan, now)
				}
				hasTrial = true
			}
		}

		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		// Explicitly persist false remind flags when configured false (bypassing GORM default:true).
		if !user.RemindExpire || !user.RemindTraffic {
			if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
				"remind_expire":  user.RemindExpire,
				"remind_traffic": user.RemindTraffic,
			}).Error; err != nil {
				return err
			}
		}
		createdUser = user
		return nil
	})
	if err != nil {
		return nil, err
	}

	if ipLimitEnabled && strings.TrimSpace(input.ClientIP) != "" && s.cache != nil {
		s.bumpFailureCounter(ctx, true, ipLimitKey, ipLimitExpire)
	}

	if hasTrial {
		s.nodeSync.NotifyUserDelta(ctx, createdUser.ID, "add", nil)
	}

	// Best-effort welcome email when SMTP is configured.
	if strings.TrimSpace(s.settings.GetString(ctx, "email_host", "")) != "" {
		s.dispatchEmail(ctx, createdUser.Email, "", MailTemplateNotify, map[string]any{
			"content": "Welcome! Your account has been created successfully.",
		})
	}

	return s.issueSession(ctx, &createdUser, true, sessionLabel(input.UserAgent, input.ClientIP))
}

// SendOTP generates and dispatches a 6-digit email OTP (300s TTL, 60s cooldown).
// Existing users requesting OTP for password recovery bypass the email domain whitelist.
func (s *AuthService) SendOTP(ctx context.Context, input SendOTPInput) (int, error) {
	normEmail, err := crypto.NormalizeEmail(input.Email)
	if err != nil || len(normEmail) > 64 {
		return 0, ErrValidation("Invalid email address", map[string]string{"email": "invalid email format"})
	}

	if s.isCaptchaEnabled(ctx) {
		if err := s.VerifyCaptcha(ctx, input.CaptchaToken, input.ClientIP); err != nil {
			return 0, err
		}
	}

	cooldownKey := "LAST_SEND_EMAIL_VERIFY_TIMESTAMP_" + normEmail
	if s.cache != nil {
		if _, ok, err := s.cache.Get(ctx, cooldownKey); err == nil && ok {
			return 0, ErrRateLimited("Please wait 60 seconds before requesting another verification code")
		}
	}

	// Whitelist check (bypassed for existing users on recovery!).
	if s.settings.GetBool(ctx, "email_whitelist_enable", false) {
		var existing int64
		_ = s.db.WithContext(ctx).Model(&model.User{}).Where("email = ?", normEmail).Count(&existing).Error
		isRecoverExisting := existing > 0 && (strings.EqualFold(input.Purpose, "recover") || strings.EqualFold(input.Purpose, "forget") || input.Purpose == "")
		if !isRecoverExisting && !crypto.MatchesEmailWhitelist(normEmail, s.emailWhitelist(ctx)) {
			return 0, ErrInvalidInput("Email domain is not permitted")
		}
	}

	code, err := crypto.GenerateOTP(6)
	if err != nil {
		return 0, err
	}

	if s.cache != nil {
		if err := s.cache.Set(ctx, "EMAIL_VERIFY_CODE_"+normEmail, code, otpTTL); err != nil {
			return 0, err
		}
		_ = s.cache.Set(ctx, cooldownKey, strconv.FormatInt(time.Now().Unix(), 10), otpCooldownTTL)
	}

	s.dispatchEmail(ctx, normEmail, "", MailTemplateVerify, map[string]any{
		"code": code,
	})
	return int(otpCooldownTTL.Seconds()), nil
}

// RecoverPassword verifies a 6-digit OTP (with 3-try/5m lockout), hashes the new password with bcrypt,
// clears password_algo/password_salt, AND revokes ALL active sessions for the user.
func (s *AuthService) RecoverPassword(ctx context.Context, input RecoverInput) error {
	normEmail, err := crypto.NormalizeEmail(input.Email)
	if err != nil {
		return ErrInvalidInput("Invalid email address")
	}
	if len(input.NewPassword) < 8 || len(input.NewPassword) > 72 {
		return ErrValidation("Invalid password", map[string]string{"new_password": "must be between 8 and 72 characters"})
	}

	lockKey := "FORGET_REQUEST_LIMIT_" + normEmail
	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, lockKey); err == nil && ok {
			if tries, _ := strconv.Atoi(raw); tries >= forgetMaxTries {
				return ErrRateLimited("Too many failed recovery attempts; please wait 5 minutes")
			}
		}
	}

	if err := s.verifyAndConsumeOTP(ctx, normEmail, input.OTPCode); err != nil {
		s.bumpFailureCounter(ctx, true, lockKey, forgetLockoutTTL)
		return err
	}

	var user model.User
	if err := s.db.WithContext(ctx).Where("email = ?", normEmail).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound("Account not found")
		}
		return err
	}

	newHash, err := crypto.HashPassword(input.NewPassword)
	if err != nil {
		return ErrInvalidInput(err.Error())
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
			"password":      newHash,
			"password_algo": nil,
			"password_salt": nil,
			"updated_at":    time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		// SECURITY FIX: Revoke ALL active sessions on password recovery!
		return tx.Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, user.ID).
			Delete(&model.PersonalAccessToken{}).Error
	})
	if err != nil {
		return err
	}

	if s.cache != nil {
		_ = s.cache.Del(ctx, lockKey)
	}
	return nil
}

// SendMagicLink sends a single-use passwordless sign-in link (anti-enumeration, 60s cooldown).
func (s *AuthService) SendMagicLink(ctx context.Context, email, redirect, baseURL string) error {
	if !s.settings.GetBool(ctx, "login_with_mail_link_enable", false) {
		return ErrNotFound("Magic-link sign-in is not enabled")
	}

	safeRedirect, err := ValidateLocalRedirect(redirect)
	if err != nil {
		return ErrValidation("Invalid redirect URL", map[string]string{"redirect": err.Error()})
	}

	normEmail, err := crypto.NormalizeEmail(email)
	if err != nil {
		return ErrInvalidInput("Invalid email address")
	}

	cooldownKey := "LAST_SEND_LOGIN_WITH_MAIL_LINK_TIMESTAMP_" + normEmail
	if s.cache != nil {
		if _, ok, err := s.cache.Get(ctx, cooldownKey); err == nil && ok {
			return ErrRateLimited("Please wait 60 seconds before requesting another sign-in link")
		}
		_ = s.cache.Set(ctx, cooldownKey, strconv.FormatInt(time.Now().Unix(), 10), otpCooldownTTL)
	}

	var user model.User
	if err := s.db.WithContext(ctx).Where("email = ?", normEmail).First(&user).Error; err != nil || user.Banned {
		// Anti-enumeration: succeed silently if user does not exist or is banned.
		return nil
	}

	code, err := crypto.RandomHex(16)
	if err != nil {
		return err
	}
	if s.cache != nil {
		if err := s.cache.Set(ctx, "TEMP_TOKEN_"+code, strconv.FormatInt(user.ID, 10), magicLinkTTL); err != nil {
			return err
		}
	}

	appURL := ""
	if s.settings != nil {
		appURL = s.settings.GetString(ctx, "app_url", "")
	}
	link := buildExchangeURL(baseURL, appURL, code, safeRedirect)
	s.dispatchEmail(ctx, user.Email, "", MailTemplateMailLogin, map[string]any{
		"link": link,
	})
	return nil
}

// ExchangeTempToken atomically redeems a single-use TEMP_TOKEN code, checks !banned, and issues a session.
func (s *AuthService) ExchangeTempToken(ctx context.Context, code, clientIP, userAgent string) (*AuthResult, error) {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" || s.cache == nil {
		return nil, ErrAuthFailed("Invalid or expired login token")
	}
	key := "TEMP_TOKEN_" + trimmed
	// Atomic single-use consume (prevents TOCTOU concurrent double-redemption).
	rawUID, ok, err := s.cache.GetDel(ctx, key)
	if err != nil || !ok || rawUID == "" {
		return nil, ErrAuthFailed("Invalid or expired login token")
	}

	uid, err := strconv.ParseInt(strings.TrimSpace(rawUID), 10, 64)
	if err != nil || uid <= 0 {
		return nil, ErrAuthFailed("Invalid login token")
	}

	var user model.User
	if err := s.db.WithContext(ctx).First(&user, uid).Error; err != nil {
		return nil, ErrAuthFailed("Account not found")
	}
	if user.Banned {
		return nil, ErrAccountDisabled("Account is disabled")
	}

	return s.issueSession(ctx, &user, true, sessionLabel(userAgent, clientIP))
}

// CreateQuickLoginURL creates a 60-second single-use handoff URL after verifying the user is not banned
// and (when tokenID > 0) that the backing session token exists and is not expired.
func (s *AuthService) CreateQuickLoginURL(ctx context.Context, userID int64, tokenID uint64, redirect, baseURL string) (*QuickLoginResult, error) {
	safeRedirect, err := ValidateLocalRedirect(redirect)
	if err != nil {
		return nil, ErrValidation("Invalid redirect URL", map[string]string{"redirect": err.Error()})
	}

	var user model.User
	if err := s.db.WithContext(ctx).First(&user, userID).Error; err != nil {
		return nil, ErrNotFound("Account not found")
	}
	if user.Banned {
		return nil, ErrAccountDisabled("Account is disabled")
	}

	if tokenID > 0 {
		var pat model.PersonalAccessToken
		if err := s.db.WithContext(ctx).
			Where("id = ? AND tokenable_type = ? AND tokenable_id = ?", tokenID, model.TokenableTypeUser, userID).
			First(&pat).Error; err != nil {
			return nil, ErrUnauthorized("Session is no longer active")
		}
		if pat.IsExpired(time.Now().UTC()) {
			return nil, ErrUnauthorized("Session has expired")
		}
	}

	code, err := crypto.RandomHex(16)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		if err := s.cache.Set(ctx, "TEMP_TOKEN_"+code, strconv.FormatInt(user.ID, 10), quickLoginTTL); err != nil {
			return nil, err
		}
	}

	appURL := ""
	if s.settings != nil {
		appURL = s.settings.GetString(ctx, "app_url", "")
	}
	return &QuickLoginResult{
		URL:       buildExchangeURL(baseURL, appURL, code, safeRedirect),
		ExpiresIn: int(quickLoginTTL.Seconds()),
		Code:      code,
	}, nil
}

// TelegramLogin verifies Telegram Login Widget HMAC-SHA256 and auth_date freshness (<= 300s),
// resolves the bound user, checks !banned, and issues a session.
func (s *AuthService) TelegramLogin(ctx context.Context, payload TelegramAuthPayload, clientIP, userAgent string) (*AuthResult, error) {
	if !s.settings.GetBool(ctx, "telegram_bot_enable", false) {
		return nil, ErrForbidden("Telegram login is disabled")
	}
	botToken := strings.TrimSpace(s.settings.GetString(ctx, "telegram_bot_token", ""))
	if botToken == "" {
		return nil, ErrForbidden("Telegram bot token is not configured")
	}

	now := time.Now().Unix()
	if payload.ID <= 0 || payload.AuthDate <= 0 {
		return nil, ErrAuthFailed("Invalid Telegram authentication payload")
	}
	diff := now - payload.AuthDate
	if diff < 0 {
		diff = -diff
	}
	if diff > 300 {
		return nil, ErrAuthFailed("Telegram authentication payload has expired")
	}

	expectedHash := ComputeTelegramLoginHash(botToken, payload)
	if !crypto.ConstantTimeEqual(strings.ToLower(strings.TrimSpace(payload.Hash)), expectedHash) {
		return nil, ErrAuthFailed("Invalid Telegram authentication signature")
	}

	var user model.User
	if err := s.db.WithContext(ctx).Where("telegram_id = ?", payload.ID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("No account is bound to this Telegram user")
		}
		return nil, err
	}
	if user.Banned {
		return nil, ErrAccountDisabled("Account is disabled")
	}

	return s.issueSession(ctx, &user, true, sessionLabel(userAgent, clientIP))
}

// ComputeTelegramLoginHash computes the official Telegram Login Widget HMAC-SHA256 digest.
func ComputeTelegramLoginHash(botToken string, p TelegramAuthPayload) string {
	fields := map[string]string{
		"auth_date": strconv.FormatInt(p.AuthDate, 10),
		"id":        strconv.FormatInt(p.ID, 10),
	}
	if p.FirstName != "" {
		fields["first_name"] = p.FirstName
	}
	if p.LastName != "" {
		fields["last_name"] = p.LastName
	}
	if p.Username != "" {
		fields["username"] = p.Username
	}
	if p.PhotoURL != "" {
		fields["photo_url"] = p.PhotoURL
	}

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+fields[k])
	}
	dataCheckString := strings.Join(lines, "\n")

	secretKey := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secretKey[:])
	mac.Write([]byte(dataCheckString))
	return hex.EncodeToString(mac.Sum(nil))
}

// ListSessions returns all active (non-expired) sessions for userID.
func (s *AuthService) ListSessions(ctx context.Context, userID int64, currentTokenID uint64) ([]SessionDTO, error) {
	var rows []model.PersonalAccessToken
	if err := s.db.WithContext(ctx).
		Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, userID).
		Order("id DESC").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	out := make([]SessionDTO, 0, len(rows))
	for _, r := range rows {
		if r.IsExpired(now) {
			continue
		}
		dto := SessionDTO{
			ID:        r.ID,
			Label:     r.Name,
			IsCurrent: currentTokenID > 0 && r.ID == currentTokenID,
		}
		if r.LastUsedAt != nil && !r.LastUsedAt.IsZero() {
			dto.LastUsedAt = r.LastUsedAt.Unix()
		}
		if r.CreatedAt != nil && !r.CreatedAt.IsZero() {
			dto.CreatedAt = r.CreatedAt.Unix()
		}
		if r.ExpiresAt != nil && !r.ExpiresAt.IsZero() {
			dto.ExpiresAt = r.ExpiresAt.Unix()
		}
		out = append(out, dto)
	}
	return out, nil
}

// RevokeSession deletes a single session owned by userID.
func (s *AuthService) RevokeSession(ctx context.Context, userID int64, sessionID uint64) error {
	res := s.db.WithContext(ctx).
		Where("id = ? AND tokenable_type = ? AND tokenable_id = ?", sessionID, model.TokenableTypeUser, userID).
		Delete(&model.PersonalAccessToken{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Session not found")
	}
	return nil
}

// RevokeAllSessions deletes all sessions for userID, optionally keeping exceptTokenID.
func (s *AuthService) RevokeAllSessions(ctx context.Context, userID int64, exceptTokenID uint64) error {
	q := s.db.WithContext(ctx).Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, userID)
	if exceptTokenID > 0 {
		q = q.Where("id <> ?", exceptTokenID)
	}
	return q.Delete(&model.PersonalAccessToken{}).Error
}

// SignOut revokes the current session token.
func (s *AuthService) SignOut(ctx context.Context, userID int64, tokenID uint64) error {
	if tokenID == 0 {
		return nil
	}
	return s.db.WithContext(ctx).
		Where("id = ? AND tokenable_type = ? AND tokenable_id = ?", tokenID, model.TokenableTypeUser, userID).
		Delete(&model.PersonalAccessToken{}).Error
}

// ChangePassword verifies oldPassword, upgrades password to bcrypt, clears legacy algo/salt,
// and revokes all OTHER sessions for the user.
func (s *AuthService) ChangePassword(ctx context.Context, userID int64, currentTokenID uint64, oldPassword, newPassword string) error {
	if len(newPassword) < 8 || len(newPassword) > 72 {
		return ErrValidation("Invalid new password", map[string]string{"new_password": "must be between 8 and 72 characters"})
	}
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, userID).Error; err != nil {
		return ErrNotFound("Account not found")
	}

	algo := ""
	if user.PasswordAlgo != nil {
		algo = *user.PasswordAlgo
	}
	salt := ""
	if user.PasswordSalt != nil {
		salt = *user.PasswordSalt
	}
	if !crypto.VerifyPassword(algo, salt, oldPassword, user.Password) {
		return ErrAuthFailed("Current password is incorrect")
	}

	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return ErrInvalidInput(err.Error())
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
			"password":      newHash,
			"password_algo": nil,
			"password_salt": nil,
			"updated_at":    time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		q := tx.Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, userID)
		if currentTokenID > 0 {
			q = q.Where("id <> ?", currentTokenID)
		}
		return q.Delete(&model.PersonalAccessToken{}).Error
	})
}

// VerifyCaptcha validates a captcha token against recaptcha (v2), recaptcha-v3, or turnstile.
func (s *AuthService) VerifyCaptcha(ctx context.Context, token, clientIP string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return ErrCaptchaFailed("Captcha verification token is required")
	}
	captchaType := strings.ToLower(strings.TrimSpace(s.settings.GetString(ctx, "captcha_type", "recaptcha")))

	var endpoint, secret string
	switch captchaType {
	case "turnstile":
		endpoint = s.turnstileVerifyURL
		secret = strings.TrimSpace(s.settings.GetString(ctx, "turnstile_secret_key", ""))
	case "recaptcha-v3":
		endpoint = s.recaptchaVerifyURL
		secret = strings.TrimSpace(s.settings.GetString(ctx, "recaptcha_v3_secret_key", ""))
	default:
		captchaType = "recaptcha"
		endpoint = s.recaptchaVerifyURL
		secret = strings.TrimSpace(s.settings.GetString(ctx, "recaptcha_key", ""))
	}

	if secret == "" {
		return ErrCaptchaFailed("Captcha provider secret is not configured")
	}

	form := url.Values{}
	form.Set("secret", secret)
	form.Set("response", token)
	if strings.TrimSpace(clientIP) != "" {
		form.Set("remoteip", strings.TrimSpace(clientIP))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ErrCaptchaFailed("Captcha verification request failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return ErrCaptchaFailed("Captcha verification failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil {
		return ErrCaptchaFailed("Captcha verification failed")
	}

	var parsed struct {
		Success bool    `json:"success"`
		Score   float64 `json:"score"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || !parsed.Success {
		return ErrCaptchaFailed("Captcha verification failed")
	}

	if captchaType == "recaptcha-v3" {
		threshold := s.settings.GetFloat64(ctx, "recaptcha_v3_score_threshold", 0.5)
		if parsed.Score < threshold {
			return ErrCaptchaFailed("Captcha score below required threshold")
		}
	}
	return nil
}

// IsCaptchaEnabled reports whether CAPTCHA verification is enabled in system settings.
func (s *AuthService) IsCaptchaEnabled(ctx context.Context) bool {
	return s.isCaptchaEnabled(ctx)
}

func (s *AuthService) isCaptchaEnabled(ctx context.Context) bool {
	return s.settings.GetBool(ctx, "captcha_enable", false) || s.settings.GetBool(ctx, "recaptcha_enable", false)
}

// ValidateLocalRedirect strictly validates that a redirect target is either empty or a
// single-leading-slash relative path on the same origin. It rejects protocol-relative URLs
// ("//evil.com"), backslash tricks ("/\evil.com"), absolute URLs ("https://evil.com"),
// dangerous schemes ("javascript:"), and control/CRLF characters.
func ValidateLocalRedirect(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > 1024 {
		return "", errors.New("redirect path is too long")
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "", errors.New("redirect path contains forbidden characters")
		}
	}
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, "/\\") {
		return "", errors.New("redirect must be a single-leading-slash local path")
	}
	parsed, err := url.Parse(s)
	if err != nil {
		return "", errors.New("invalid redirect URL")
	}
	if parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" || parsed.User != nil {
		return "", errors.New("external redirect URLs are not permitted")
	}
	if !strings.HasPrefix(parsed.Path, "/") || strings.HasPrefix(parsed.Path, "//") {
		return "", errors.New("redirect must be a single-leading-slash local path")
	}
	return s, nil
}

func (s *AuthService) emailWhitelist(ctx context.Context) []string {
	var list []string
	if s.settings.GetJSON(ctx, "email_whitelist_suffix", &list) && len(list) > 0 {
		return list
	}
	return crypto.DefaultEmailWhitelist
}

func (s *AuthService) verifyAndConsumeOTP(ctx context.Context, normEmail, code string) error {
	trimmed := strings.TrimSpace(code)
	if len(trimmed) != 6 || s.cache == nil {
		return ErrOTPInvalid("Invalid or expired verification code")
	}
	key := "EMAIL_VERIFY_CODE_" + normEmail
	// Atomic constant-time compare-and-delete prevents concurrent OTP reuse races.
	matched, err := s.cache.CompareAndDel(ctx, key, trimmed)
	if err != nil || !matched {
		return ErrOTPInvalid("Invalid or expired verification code")
	}
	return nil
}

func (s *AuthService) bumpFailureCounter(ctx context.Context, enabled bool, key string, ttl time.Duration) {
	if !enabled || s.cache == nil {
		return
	}
	_, _ = s.cache.Incr(ctx, key)
	_ = s.cache.Expire(ctx, key, ttl)
}

func (s *AuthService) issueSession(ctx context.Context, user *model.User, remember bool, label string) (*AuthResult, error) {
	plain, hash, err := crypto.GenerateSessionToken()
	if err != nil {
		return nil, err
	}

	ttlSec := s.cfg.Auth.AccessTTLSec
	if remember && s.cfg.Auth.RefreshTTLSec > ttlSec {
		ttlSec = s.cfg.Auth.RefreshTTLSec
	}
	if ttlSec <= 0 {
		ttlSec = 86400 * 30
	}

	now := time.Now().UTC()
	exp := model.NewFlexibleTime(now.Add(time.Duration(ttlSec) * time.Second))
	abilities := `["*"]`
	if label == "" {
		label = "web"
	}

	pat := model.PersonalAccessToken{
		TokenableType: model.TokenableTypeUser,
		TokenableID:   user.ID,
		Name:          truncateString(label, 255),
		Token:         hash,
		Abilities:     &abilities,
		ExpiresAt:     &exp,
	}
	if err := s.db.WithContext(ctx).Create(&pat).Error; err != nil {
		return nil, err
	}

	return &AuthResult{
		AccessToken: plain,
		ExpiresAt:   exp.Unix(),
		Role:        user.Role(),
		SubToken:    user.Token,
		UserID:      user.ID,
		TokenID:     pat.ID,
	}, nil
}

func (s *AuthService) dispatchEmail(ctx context.Context, to, subject, tpl string, vars map[string]any) {
	if _, isNoop := s.dispatcher.(NoopAsyncDispatcher); !isNoop && s.dispatcher != nil {
		s.dispatcher.EnqueueEmail(ctx, to, subject, tpl, vars)
		return
	}
	if s.mailTemplate != nil {
		_, _ = s.mailTemplate.SendTemplateEmail(ctx, to, subject, tpl, vars)
	}
}

func buildExchangeURL(baseURL, appURL, code, redirect string) string {
	// Always prefer explicitly configured v2_settings.app_url (preserves custom ports like :7001
	// even behind reverse proxies that strip ports from Host); fall back to request origin only when unset.
	base := strings.TrimRight(strings.TrimSpace(appURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
	q := url.Values{}
	q.Set("code", code)
	if safe, err := ValidateLocalRedirect(redirect); err == nil && safe != "" {
		q.Set("redirect", safe)
	}
	return fmt.Sprintf("%s/auth/exchange?%s", base, q.Encode())
}

func sessionLabel(userAgent, clientIP string) string {
	ua := strings.TrimSpace(userAgent)
	ip := strings.TrimSpace(clientIP)
	if ua == "" && ip == "" {
		return "session"
	}
	if len(ua) > 80 {
		ua = ua[:80]
	}
	if ua != "" && ip != "" {
		return ua + " (" + ip + ")"
	}
	if ua != "" {
		return ua
	}
	return ip
}

func ipv4ToInt64(rawIP string) *int64 {
	ip := net.ParseIP(strings.TrimSpace(rawIP))
	if ip == nil {
		return nil
	}
	v4 := ip.To4()
	if v4 == nil {
		return nil
	}
	n := int64(binary.BigEndian.Uint32(v4))
	return &n
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
