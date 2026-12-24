package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
)

const ctxKeyLocale = "yabox.locale"

var supportedLocales = map[string]string{
	"en":    "en-US",
	"en-us": "en-US",
	"zh":    "zh-CN",
	"zh-cn": "zh-CN",
	"zh-tw": "zh-TW",
	"zh-hk": "zh-TW",
	"ru":    "ru-RU",
	"ru-ru": "ru-RU",
	"ja":    "ja-JP",
	"ja-jp": "ja-JP",
	"ko":    "ko-KR",
	"ko-kr": "ko-KR",
	"vi":    "vi-VN",
	"vi-vn": "vi-VN",
	"fa":    "fa-IR",
	"fa-ir": "fa-IR",
}

// StrictCORS enforces strict same-origin default behavior:
//   - When stealth.cors_allowed_origins is empty, ZERO CORS headers are emitted.
//   - Only requests with an Origin explicitly matching an allowlisted origin receive CORS headers.
func StrictCORS(cfg *config.Config) gin.HandlerFunc {
	allowedSet := make(map[string]struct{})
	allowWildcard := false
	authHeader := "X-Session-Token"

	if cfg != nil {
		if strings.TrimSpace(cfg.Auth.HeaderName) != "" {
			authHeader = strings.TrimSpace(cfg.Auth.HeaderName)
		}
		for _, o := range cfg.Stealth.CORSAllowedOrigins {
			norm := strings.ToLower(strings.TrimRight(strings.TrimSpace(o), "/"))
			if norm == "" {
				continue
			}
			if norm == "*" {
				allowWildcard = true
			} else {
				allowedSet[norm] = struct{}{}
			}
		}
	}

	allowHeaders := "Authorization, Content-Type, Content-Language, Accept, " + authHeader
	allowMethods := "GET, POST, PUT, PATCH, DELETE, OPTIONS"

	return func(c *gin.Context) {
		if len(allowedSet) == 0 && !allowWildcard {
			c.Next()
			return
		}

		origin := strings.TrimSpace(c.GetHeader("Origin"))
		if origin == "" {
			c.Next()
			return
		}

		normOrigin := strings.ToLower(strings.TrimRight(origin, "/"))
		_, exactMatch := allowedSet[normOrigin]
		if !exactMatch && !allowWildcard {
			c.Next()
			return
		}

		if exactMatch {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Vary", "Origin")
		} else {
			c.Header("Access-Control-Allow-Origin", "*")
		}
		c.Header("Access-Control-Allow-Methods", allowMethods)
		c.Header("Access-Control-Allow-Headers", allowHeaders)
		c.Header("Access-Control-Max-Age", "600")

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// LanguageNegotiation resolves the preferred UI/API locale from Content-Language or Accept-Language
// and stores the normalized tag on the Gin context.
func LanguageNegotiation() gin.HandlerFunc {
	return func(c *gin.Context) {
		locale := negotiateLocale(c.GetHeader("Content-Language"), c.GetHeader("Accept-Language"))
		c.Set(ctxKeyLocale, locale)
		c.Next()
	}
}

// CurrentLocale returns the negotiated locale tag (default "en-US").
func CurrentLocale(c *gin.Context) string {
	if c == nil {
		return "en-US"
	}
	if v, ok := c.Get(ctxKeyLocale); ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return "en-US"
}

func negotiateLocale(contentLang, acceptLang string) string {
	for _, header := range []string{contentLang, acceptLang} {
		if strings.TrimSpace(header) == "" {
			continue
		}
		for _, part := range strings.Split(header, ",") {
			tag := strings.TrimSpace(part)
			if semi := strings.IndexByte(tag, ';'); semi >= 0 {
				tag = strings.TrimSpace(tag[:semi])
			}
			tag = strings.ToLower(strings.ReplaceAll(tag, "_", "-"))
			if mapped, ok := supportedLocales[tag]; ok {
				return mapped
			}
			if dash := strings.IndexByte(tag, '-'); dash > 0 {
				if mapped, ok := supportedLocales[tag[:dash]]; ok {
					return mapped
				}
			}
		}
	}
	return "en-US"
}
