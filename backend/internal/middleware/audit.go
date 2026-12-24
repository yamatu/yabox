package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/model"
)

const maxAuditBodyBytes = 64 * 1024

var exactSecretKeys = map[string]struct{}{
	"password":               {},
	"new_password":           {},
	"old_password":           {},
	"password_confirmation":  {},
	"token":                  {},
	"access_token":           {},
	"refresh_token":          {},
	"secret":                 {},
	"key":                    {},
	"api_key":                {},
	"private_key":            {},
	"jwt_secret":             {},
	"server_token":           {},
	"email_password":         {},
	"smtp_password":          {},
	"telegram_bot_token":     {},
	"recaptcha_key":          {},
	"recaptcha_v3_secret_key": {},
	"turnstile_secret_key":   {},
	"auth_data":              {},
	"authorization":          {},
}

var secretKeySuffixes = []string{
	"_password",
	"_passwd",
	"_secret",
	"_secret_key",
	"_private_key",
	"_api_key",
	"_token",
}

// AdminAudit records every mutating admin request (POST/PUT/PATCH/DELETE)
// into v2_admin_audit_log with all secrets strictly redacted.
func AdminAudit(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil || !isMutatingMethod(c.Request.Method) {
			c.Next()
			return
		}

		// Capture body up to 64KB and restore it so handlers read it unchanged.
		var rawBody []byte
		if c.Request.Body != nil {
			limited := io.LimitReader(c.Request.Body, maxAuditBodyBytes+1)
			buf, err := io.ReadAll(limited)
			if err == nil {
				if len(buf) > maxAuditBodyBytes {
					rest, _ := io.ReadAll(c.Request.Body)
					full := append(buf, rest...)
					c.Request.Body = io.NopCloser(bytes.NewReader(full))
					rawBody = buf[:maxAuditBodyBytes]
				} else {
					c.Request.Body = io.NopCloser(bytes.NewReader(buf))
					rawBody = buf
				}
			}
		}

		c.Next()

		user := CurrentUser(c)
		if user == nil || !user.IsAdmin {
			return
		}

		redacted := RedactJSON(rawBody)
		var reqDataPtr *string
		if redacted != "" {
			reqDataPtr = &redacted
		}

		ip := c.ClientIP()
		var ipPtr *string
		if ip != "" {
			ipPtr = &ip
		}

		uri := sanitizeURI(c.Request.URL)
		if len(uri) > 512 {
			uri = uri[:512]
		}

		entry := model.AdminAuditLog{
			AdminID:     user.ID,
			Action:      deriveAuditAction(c.Request.Method, c.FullPath(), c.Request.URL.Path),
			Method:      c.Request.Method,
			URI:         uri,
			RequestData: reqDataPtr,
			IP:          ipPtr,
		}
		_ = db.WithContext(c.Request.Context()).Create(&entry).Error
	}
}

// RedactJSON parses raw JSON payloads and replaces all secret values recursively with "[REDACTED]".
// For non-JSON payloads, returns "[NON_JSON_BODY]" when non-empty so credentials in form bodies cannot leak.
func RedactJSON(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var payload any
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return "[NON_JSON_BODY]"
	}
	sanitized := redactValue(payload)
	out, err := json.Marshal(sanitized)
	if err != nil {
		return ""
	}
	return string(out)
}

func redactValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if isSecretKey(k) {
				out[k] = "[REDACTED]"
			} else {
				out[k] = redactValue(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = redactValue(item)
		}
		return out
	default:
		return v
	}
}

func isSecretKey(k string) bool {
	lower := strings.ToLower(strings.TrimSpace(k))
	if _, ok := exactSecretKeys[lower]; ok {
		return true
	}
	for _, suffix := range secretKeySuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func sanitizeURI(u *url.URL) string {
	if u == nil {
		return ""
	}
	if u.RawQuery == "" {
		return u.Path
	}
	q := u.Query()
	for k := range q {
		if isSecretKey(k) {
			q.Set(k, "[REDACTED]")
		}
	}
	encoded := q.Encode()
	if encoded == "" {
		return u.Path
	}
	return u.Path + "?" + encoded
}

func deriveAuditAction(method, fullPath, rawPath string) string {
	target := fullPath
	if target == "" {
		target = rawPath
	}
	parts := strings.Split(strings.Trim(target, "/"), "/")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || strings.HasPrefix(p, ":") {
			continue
		}
		cleaned = append(cleaned, p)
	}
	if len(cleaned) >= 2 {
		// Use the last two meaningful path segments (e.g. "users.update" or "settings.test-mail").
		action := strings.ToLower(cleaned[len(cleaned)-2] + "." + cleaned[len(cleaned)-1])
		if len(action) > 64 {
			return action[:64]
		}
		return action
	}
	if len(cleaned) == 1 {
		action := strings.ToLower(cleaned[0] + "." + method)
		if len(action) > 64 {
			return action[:64]
		}
		return action
	}
	return strings.ToLower(method)
}
