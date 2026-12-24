package resp

import (
	"math"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Standard neutral error codes defined in API_SPEC.md §1.3.
const (
	CodeOK                  = "OK"
	CodeInvalidInput        = "INVALID_INPUT"
	CodeAuthRequired        = "AUTH_REQUIRED"
	CodeAuthFailed          = "AUTH_FAILED"
	CodeAccountDisabled     = "ACCOUNT_DISABLED"
	CodeForbidden           = "FORBIDDEN"
	CodeNotFound            = "NOT_FOUND"
	CodeConflict            = "CONFLICT"
	CodeRateLimited         = "RATE_LIMITED"
	CodeCaptchaFailed       = "CAPTCHA_FAILED"
	CodeOTPInvalid          = "OTP_INVALID"
	CodeInsufficientBalance = "INSUFFICIENT_BALANCE"
	CodeCouponInvalid       = "COUPON_INVALID"
	CodeCardInvalid         = "CARD_INVALID"
	CodeOrderStateInvalid   = "ORDER_STATE_INVALID"
	CodeUpstreamError       = "UPSTREAM_ERROR"
	CodeInternalError       = "INTERNAL_ERROR"
)

// Envelope is the unified neutral JSON response wrapper used across Yabox APIs.
type Envelope struct {
	OK      bool              `json:"ok"`
	Code    string            `json:"code,omitempty"`
	Message string            `json:"message,omitempty"`
	Data    any               `json:"data,omitempty"`
	Meta    any               `json:"meta,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// PageMeta is the standard pagination metadata returned in Envelope.Meta.
type PageMeta struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// NewPageMeta constructs normalized pagination metadata.
func NewPageMeta(page, perPage int, total int64) PageMeta {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if total < 0 {
		total = 0
	}
	totalPages := 0
	if total > 0 {
		totalPages = int(math.Ceil(float64(total) / float64(perPage)))
	}
	return PageMeta{
		Page:       page,
		PerPage:    perPage,
		Total:      total,
		TotalPages: totalPages,
	}
}

// OK writes a 200 success envelope.
func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Envelope{OK: true, Data: data})
}

// Created writes a 201 success envelope.
func Created(c *gin.Context, data any) {
	c.JSON(http.StatusCreated, Envelope{OK: true, Data: data})
}

// OKWithMeta writes a 200 success envelope with metadata.
func OKWithMeta(c *gin.Context, data any, meta any) {
	c.JSON(http.StatusOK, Envelope{OK: true, Data: data, Meta: meta})
}

// Paginated writes a 200 success envelope with standard PageMeta.
func Paginated(c *gin.Context, data any, page, perPage int, total int64) {
	OKWithMeta(c, data, NewPageMeta(page, perPage, total))
}

// Error writes a neutral error envelope with the given HTTP status and code.
func Error(c *gin.Context, status int, code, message string) {
	c.JSON(status, Envelope{OK: false, Code: code, Message: message})
}

// ValidationError writes a 422 error envelope with field-level messages.
func ValidationError(c *gin.Context, message string, fields map[string]string) {
	if message == "" {
		message = "Validation failed"
	}
	c.JSON(http.StatusUnprocessableEntity, Envelope{
		OK:      false,
		Code:    CodeInvalidInput,
		Message: message,
		Fields:  fields,
	})
}

// BadRequest writes a 400 error envelope.
func BadRequest(c *gin.Context, code, message string) {
	if code == "" {
		code = CodeInvalidInput
	}
	Error(c, http.StatusBadRequest, code, message)
}

// Unauthorized writes a 401 AUTH_REQUIRED error envelope.
func Unauthorized(c *gin.Context, message string) {
	if message == "" {
		message = "Authentication required"
	}
	Error(c, http.StatusUnauthorized, CodeAuthRequired, message)
}

// Forbidden writes a 403 FORBIDDEN error envelope.
func Forbidden(c *gin.Context, message string) {
	if message == "" {
		message = "Access denied"
	}
	Error(c, http.StatusForbidden, CodeForbidden, message)
}

// NotFound writes a 404 NOT_FOUND JSON error envelope.
func NotFound(c *gin.Context, message string) {
	if message == "" {
		message = "Resource not found"
	}
	Error(c, http.StatusNotFound, CodeNotFound, message)
}

// Conflict writes a 409 CONFLICT error envelope.
func Conflict(c *gin.Context, message string) {
	if message == "" {
		message = "Resource conflict"
	}
	Error(c, http.StatusConflict, CodeConflict, message)
}

// TooManyRequests writes a 429 RATE_LIMITED error envelope.
func TooManyRequests(c *gin.Context, message string) {
	if message == "" {
		message = "Too many requests"
	}
	Error(c, http.StatusTooManyRequests, CodeRateLimited, message)
}

// InternalError writes a 500 INTERNAL_ERROR error envelope.
func InternalError(c *gin.Context, message string) {
	if message == "" {
		message = "Internal server error"
	}
	Error(c, http.StatusInternalServerError, CodeInternalError, message)
}
