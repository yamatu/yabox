package stealth

import (
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/pkg/resp"
)

// Minimal 153-byte generic 404 HTML matching standard static nginx 404 decoy mode.
const nginx404HTML = "<html>\r\n<head><title>404 Not Found</title></head>\r\n<body>\r\n<center><h1>404 Not Found</h1></center>\r\n<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n"

// plain404Body is used when decoy_mode == "none".
const plain404Body = "404 Not Found\n"

var strippedHeaders = []string{
	"X-Powered-By",
	"Via",
	"X-AspNet-Version",
	"X-Runtime",
}

// Responder enforces Yabox's anti-fingerprint HTTP invariants:
//   - strips identifying server/proxy headers
//   - serves uniform neutral 404 / decoy responses with zero CORS or route leakage
//   - recovers panics without stack traces or framework banners
type Responder struct {
	cfg           *config.Config
	static404HTML []byte
}

// NewResponder constructs a stealth Responder from runtime configuration.
func NewResponder(cfg *config.Config) *Responder {
	if cfg == nil {
		cfg = config.Default()
	}
	r := &Responder{cfg: cfg}
	if cfg.Stealth.DecoyMode == "static" && strings.TrimSpace(cfg.Stealth.DecoyDir) != "" {
		if data, err := os.ReadFile(filepath.Join(cfg.Stealth.DecoyDir, "404.html")); err == nil && len(data) > 0 {
			r.static404HTML = data
		}
	}
	return r
}

// headerSanitizingWriter wraps gin.ResponseWriter so identifying headers are
// sanitized right before headers are flushed onto the wire.
type headerSanitizingWriter struct {
	gin.ResponseWriter
	serverHeader  string
	customHeaders map[string]string
	sanitized     bool
}

func (w *headerSanitizingWriter) sanitize() {
	if w.sanitized {
		return
	}
	w.sanitized = true
	h := w.Header()
	for _, name := range strippedHeaders {
		h.Del(name)
	}
	if w.serverHeader == "" {
		// Setting the slice to nil tells net/http not to emit a Server header.
		h["Server"] = nil
	} else {
		h.Set("Server", w.serverHeader)
	}
	// Standard neutral defensive headers (zero framework/FOFA fingerprints).
	if h.Get("X-Content-Type-Options") == "" {
		h.Set("X-Content-Type-Options", "nosniff")
	}
	if h.Get("X-Frame-Options") == "" {
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
	if h.Get("Referrer-Policy") == "" {
		// strict-origin-when-cross-origin sends only origin (never path/console slug) on cross-origin HTTPS,
		// which is required by Cloudflare Turnstile & reCAPTCHA hostname validation.
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	for k, v := range w.customHeaders {
		if strings.TrimSpace(k) != "" {
			h.Set(k, v)
		}
	}
}

func (w *headerSanitizingWriter) WriteHeader(code int) {
	w.sanitize()
	w.ResponseWriter.WriteHeader(code)
}

func (w *headerSanitizingWriter) WriteHeaderNow() {
	w.sanitize()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *headerSanitizingWriter) Write(data []byte) (int, error) {
	w.sanitize()
	return w.ResponseWriter.Write(data)
}

func (w *headerSanitizingWriter) WriteString(s string) (int, error) {
	w.sanitize()
	return w.ResponseWriter.WriteString(s)
}

// Unwrap exposes the underlying http.ResponseWriter so http.NewResponseController
// can extend read/write deadlines for streaming uploads and downloads.
func (w *headerSanitizingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// HeadersMiddleware strips X-Powered-By / Via / Server (or sets configured ServerHeader)
// and injects any operator-configured custom headers.
func (r *Responder) HeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sw := &headerSanitizingWriter{
			ResponseWriter: c.Writer,
			serverHeader:   r.cfg.Stealth.ServerHeader,
			customHeaders:  r.cfg.Stealth.CustomHeaders,
		}
		c.Writer = sw
		c.Next()
		sw.sanitize()
	}
}

// NeutralNotFound emits an identical, fingerprint-free 404 response with zero CORS headers
// and zero route/method echo across unknown paths, legacy paths, and masked console/node probes.
func (r *Responder) NeutralNotFound(c *gin.Context) {
	clearCORSHeaders(c.Writer.Header())
	c.Header("Cache-Control", "no-store")

	switch strings.ToLower(strings.TrimSpace(r.cfg.Stealth.DecoyMode)) {
	case "none":
		c.Data(http.StatusNotFound, "text/plain; charset=utf-8", []byte(plain404Body))
	case "static":
		if len(r.static404HTML) > 0 {
			c.Data(http.StatusNotFound, "text/html; charset=utf-8", r.static404HTML)
		} else {
			c.Data(http.StatusNotFound, "text/html", []byte(nginx404HTML))
		}
	default: // "nginx404"
		c.Data(http.StatusNotFound, "text/html", []byte(nginx404HTML))
	}
	c.Abort()
}

// NoMethod serves the exact same neutral 404 response as NeutralNotFound so
// scanners cannot enumerate allowed methods on any path.
func (r *Responder) NoMethod(c *gin.Context) {
	r.NeutralNotFound(c)
}

// Recovery catches panics without exposing Go stack traces or framework strings.
func (r *Responder) Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered", "method", c.Request.Method, "path", c.Request.URL.Path, "panic", rec)
				if c.Writer.Written() {
					c.Abort()
					return
				}
				if strings.HasPrefix(c.Request.URL.Path, r.cfg.Routes.APIPrefix) {
					resp.InternalError(c, "Internal server error")
					c.Abort()
					return
				}
				c.Data(http.StatusInternalServerError, "text/plain; charset=utf-8", []byte("Internal Server Error\n"))
				c.Abort()
			}
		}()
		c.Next()
	}
}

// IsIPAllowed checks whether clientIP falls within allowlist (empty allowlist allows all).
func IsIPAllowed(clientIP string, allowlist []*net.IPNet) bool {
	if len(allowlist) == 0 {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(clientIP))
	if ip == nil {
		return false
	}
	for _, network := range allowlist {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// StripHostPort extracts the lowercase hostname without port from an HTTP Host header.
func StripHostPort(host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return ""
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		return strings.ToLower(parsedHost)
	}
	// Strip IPv6 brackets if present without port.
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return strings.ToLower(h)
}

func clearCORSHeaders(h http.Header) {
	h.Del("Access-Control-Allow-Origin")
	h.Del("Access-Control-Allow-Methods")
	h.Del("Access-Control-Allow-Headers")
	h.Del("Access-Control-Allow-Credentials")
	h.Del("Access-Control-Expose-Headers")
	h.Del("Access-Control-Max-Age")
}
