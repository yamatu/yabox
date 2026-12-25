package middleware

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"yabox/pkg/resp"
)

const (
	// DefaultAPIBodyLimit is the default 2 MiB JSON/API request body ceiling.
	DefaultAPIBodyLimit int64 = 2 << 20
	// NodeTelemetryBodyLimit is the 8 MiB ceiling for proxy node telemetry/presence pushes.
	NodeTelemetryBodyLimit int64 = 8 << 20
	// MigrationArchiveBodyLimit is the 100 MiB ceiling reserved exclusively for snapshot archive uploads.
	MigrationArchiveBodyLimit int64 = 100 << 20
	// AppReleaseBodyLimit is the 512 MiB ceiling reserved for client application release package uploads.
	AppReleaseBodyLimit int64 = 512 << 20
)

// BodySizeLimit enforces an explicit upper bound on HTTP request bodies using both an early
// Content-Length rejection (413 Payload Too Large) and http.MaxBytesReader for chunked/streaming bodies.
func BodySizeLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if maxBytes <= 0 || c.Request == nil || c.Request.Body == nil {
			c.Next()
			return
		}
		if c.Request.ContentLength > maxBytes {
			resp.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size")
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}

// RouteBodySizeLimit applies defaultMax to all routes except paths matching overrideFn, which receive overrideMax.
func RouteBodySizeLimit(defaultMax, overrideMax int64, overrideFn func(*gin.Context) bool) gin.HandlerFunc {
	return DynamicBodySizeLimit(defaultMax, func(c *gin.Context) int64 {
		if overrideFn != nil && overrideFn(c) {
			return overrideMax
		}
		return defaultMax
	})
}

// DynamicBodySizeLimit enforces per-request body size limits determined by limitFn.
// If limitFn is nil or returns <= 0, defaultMax is applied.
func DynamicBodySizeLimit(defaultMax int64, limitFn func(*gin.Context) int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := defaultMax
		if limitFn != nil {
			if custom := limitFn(c); custom > 0 {
				limit = custom
			}
		}
		if limit <= 0 || c.Request == nil || c.Request.Body == nil {
			c.Next()
			return
		}
		if c.Request.ContentLength > limit {
			resp.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size")
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// IsMaxBytesError reports whether err was caused by exceeding http.MaxBytesReader.
func IsMaxBytesError(err error) bool {
	if err == nil {
		return false
	}
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}
