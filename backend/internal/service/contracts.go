package service

import (
	"context"
	"errors"
	"net/http"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/resp"
)

// SettingReader is the decoupled read-only settings interface consumed across B2 and B3.
type SettingReader interface {
	GetString(ctx context.Context, key, def string) string
	GetInt(ctx context.Context, key string, def int) int
	GetInt64(ctx context.Context, key string, def int64) int64
	GetFloat64(ctx context.Context, key string, def float64) float64
	GetBool(ctx context.Context, key string, def bool) bool
	GetJSON(ctx context.Context, key string, dst any) bool
	All(ctx context.Context) (map[string]any, error)
}

// NodeSyncNotifier decouples B2 domain mutations from B3's WebSocket/PubSub NodeSyncService.
type NodeSyncNotifier interface {
	NotifyUserDelta(ctx context.Context, userID int64, action string, oldGroupID *int64)
	NotifyServerConfig(ctx context.Context, serverID int64)
	NotifyServerFullSync(ctx context.Context, serverID int64)
	NotifyMachineNodes(ctx context.Context, machineID int64)
}

// TrafficRecorder decouples B3's node telemetry handlers from B2's WorkerPool.
type TrafficRecorder interface {
	EnqueueTraffic(server *model.Server, rate float64, deltas map[int64][2]int64)
}

// AsyncDispatcher decouples B2 services from B2's WorkerPool for async email & Telegram delivery.
type AsyncDispatcher interface {
	EnqueueEmail(ctx context.Context, to, subject, templateName string, vars map[string]any)
	EnqueueTelegram(ctx context.Context, chatID int64, text string)
}

// NoopNodeSyncNotifier is a safe no-op default when no node sync notifier is wired.
type NoopNodeSyncNotifier struct{}

func (NoopNodeSyncNotifier) NotifyUserDelta(context.Context, int64, string, *int64) {}
func (NoopNodeSyncNotifier) NotifyServerConfig(context.Context, int64)              {}
func (NoopNodeSyncNotifier) NotifyServerFullSync(context.Context, int64)            {}
func (NoopNodeSyncNotifier) NotifyMachineNodes(context.Context, int64)              {}

// NoopAsyncDispatcher is a safe no-op default when no async dispatcher is wired.
type NoopAsyncDispatcher struct{}

func (NoopAsyncDispatcher) EnqueueEmail(context.Context, string, string, string, map[string]any) {}
func (NoopAsyncDispatcher) EnqueueTelegram(context.Context, int64, string)                       {}

// AppError represents a structured domain error mapping cleanly onto API_SPEC.md neutral envelopes.
type AppError struct {
	HTTPStatus int
	Code       string
	Message    string
	Fields     map[string]string
	Err        error
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// AsAppError extracts an *AppError from err if present.
func AsAppError(err error) (*AppError, bool) {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

func newAppError(status int, code, msg string) *AppError {
	return &AppError{HTTPStatus: status, Code: code, Message: msg}
}

func ErrInvalidInput(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeInvalidInput, msg)
}

func ErrValidation(msg string, fields map[string]string) *AppError {
	return &AppError{HTTPStatus: http.StatusUnprocessableEntity, Code: resp.CodeInvalidInput, Message: msg, Fields: fields}
}

func ErrUnauthorized(msg string) *AppError {
	return newAppError(http.StatusUnauthorized, resp.CodeAuthRequired, msg)
}

func ErrAuthFailed(msg string) *AppError {
	return newAppError(http.StatusUnauthorized, resp.CodeAuthFailed, msg)
}

func ErrAccountDisabled(msg string) *AppError {
	return newAppError(http.StatusForbidden, resp.CodeAccountDisabled, msg)
}

func ErrForbidden(msg string) *AppError {
	return newAppError(http.StatusForbidden, resp.CodeForbidden, msg)
}

func ErrNotFound(msg string) *AppError {
	return newAppError(http.StatusNotFound, resp.CodeNotFound, msg)
}

func ErrConflict(msg string) *AppError {
	return newAppError(http.StatusConflict, resp.CodeConflict, msg)
}

func ErrRateLimited(msg string) *AppError {
	return newAppError(http.StatusTooManyRequests, resp.CodeRateLimited, msg)
}

func ErrCaptchaFailed(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeCaptchaFailed, msg)
}

func ErrOTPInvalid(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeOTPInvalid, msg)
}

func ErrInsufficientBalance(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeInsufficientBalance, msg)
}

func ErrCouponInvalid(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeCouponInvalid, msg)
}

func ErrCardInvalid(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeCardInvalid, msg)
}

func ErrOrderStateInvalid(msg string) *AppError {
	return newAppError(http.StatusBadRequest, resp.CodeOrderStateInvalid, msg)
}

// lockForUpdate applies FOR UPDATE row locking on MySQL and PostgreSQL while remaining
// compatible with SQLite (which does not support SELECT ... FOR UPDATE syntax).
func lockForUpdate(tx *gorm.DB) *gorm.DB {
	if database.IsSQLite(tx) {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

func strPtr(s string) *string { return &s }
func int64Ptr(v int64) *int64 { return &v }
func intPtr(v int) *int       { return &v }
func boolPtr(v bool) *bool    { return &v }
