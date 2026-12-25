package handler

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/payment"
	"yabox/internal/service"
	"yabox/internal/stealth"
)

// WebhookHandler serves external payment gateway callbacks ({hook}/pay/:driver/:uuid)
// and Telegram Bot webhooks ({hook}/tg/:secret) with strict stealth 404 masking on invalid secrets.
type WebhookHandler struct {
	cfg       *config.Config
	services  *service.Container
	responder *stealth.Responder
}

// NewWebhookHandler constructs a WebhookHandler.
func NewWebhookHandler(cfg *config.Config, services *service.Container, responder *stealth.Responder) *WebhookHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	return &WebhookHandler{
		cfg:       cfg,
		services:  services,
		responder: responder,
	}
}

// RegisterRoutes mounts {hook}/* webhook routes.
func (h *WebhookHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/pay/:driver/:uuid", h.PaymentNotify)
	rg.POST("/pay/:driver/:uuid", h.PaymentNotify)
	rg.POST("/tg/:secret", h.TelegramWebhook)
}

// PaymentNotify handles GET|POST {hook}/pay/:driver/:uuid.
// Unknown or disabled gateways receive neutral 404; valid verified settlements trigger idempotent OrderService.Paid.
func (h *WebhookHandler) PaymentNotify(c *gin.Context) {
	driverCode := strings.TrimSpace(c.Param("driver"))
	gwUUID := strings.TrimSpace(c.Param("uuid"))
	method := c.Request.Method
	remoteIP := c.ClientIP()

	if driverCode == "" || gwUUID == "" {
		h.responder.NeutralNotFound(c)
		return
	}

	slog.Info("payment webhook received",
		"driver", driverCode,
		"uuid", gwUUID,
		"method", method,
		"remote_ip", remoteIP,
	)

	ctx := c.Request.Context()
	gw, driver, err := h.services.Payment.GetByUUIDAndDriver(ctx, gwUUID, driverCode)
	if err != nil {
		slog.Warn("payment webhook gateway lookup failed",
			"driver", driverCode,
			"uuid", gwUUID,
			"method", method,
			"remote_ip", remoteIP,
			"reason", err.Error(),
		)
		h.responder.NeutralNotFound(c)
		return
	}

	notifyReq, err := payment.NewNotifyRequest(c.Request)
	if err != nil {
		slog.Warn("payment webhook request parse failed",
			"driver", gw.Payment,
			"uuid", gw.UUID,
			"method", method,
			"remote_ip", remoteIP,
			"reason", err.Error(),
		)
		c.String(http.StatusBadRequest, "fail")
		return
	}

	result, err := driver.VerifyNotify(ctx, map[string]any(gw.Config), notifyReq)
	if err != nil || result == nil {
		reason := "empty_result"
		if err != nil {
			reason = err.Error()
		}
		slog.Warn("payment webhook verification failed",
			"driver", gw.Payment,
			"uuid", gw.UUID,
			"method", method,
			"remote_ip", remoteIP,
			"reason", reason,
		)
		c.String(http.StatusBadRequest, "fail")
		return
	}

	paidCentsLog := int64(-1)
	if result.PaidAmountCents != nil {
		paidCentsLog = *result.PaidAmountCents
	}

	// Non-settled / pending IPN notifications return 200 ACK without marking order paid.
	if result.Pending {
		slog.Info("payment webhook pending/ignored",
			"driver", gw.Payment,
			"uuid", gw.UUID,
			"method", method,
			"trade_no", result.TradeNo,
			"callback_no", result.CallbackNo,
			"paid_cents", paidCentsLog,
			"remote_ip", remoteIP,
		)
	} else {
		if strings.TrimSpace(result.TradeNo) == "" {
			slog.Warn("payment webhook missing trade_no",
				"driver", gw.Payment,
				"uuid", gw.UUID,
				"method", method,
				"callback_no", result.CallbackNo,
				"remote_ip", remoteIP,
				"reason", "missing_trade_no",
			)
			c.String(http.StatusBadRequest, "fail")
			return
		}
		order, err := h.services.Order.GetByTradeNo(ctx, result.TradeNo, nil)
		if err != nil || order == nil {
			reason := "order_not_found"
			if err != nil {
				reason = err.Error()
			}
			slog.Warn("payment webhook order lookup failed",
				"driver", gw.Payment,
				"uuid", gw.UUID,
				"method", method,
				"trade_no", result.TradeNo,
				"callback_no", result.CallbackNo,
				"remote_ip", remoteIP,
				"reason", reason,
			)
			c.String(http.StatusBadRequest, "fail")
			return
		}

		// Handle terminal order states cleanly before invoking Paid().
		switch order.Status {
		case model.OrderStatusCompleted, model.OrderStatusDiscounted:
			slog.Info("payment webhook idempotent replay on terminal settled order",
				"driver", gw.Payment,
				"uuid", gw.UUID,
				"method", method,
				"trade_no", result.TradeNo,
				"callback_no", result.CallbackNo,
				"paid_cents", paidCentsLog,
				"order_status", order.Status,
				"remote_ip", remoteIP,
			)
		case model.OrderStatusCancelled:
			slog.Warn("payment webhook rejected for cancelled order",
				"driver", gw.Payment,
				"uuid", gw.UUID,
				"method", method,
				"trade_no", result.TradeNo,
				"callback_no", result.CallbackNo,
				"paid_cents", paidCentsLog,
				"remote_ip", remoteIP,
				"reason", "order_cancelled",
			)
			c.String(http.StatusBadRequest, "fail")
			return
		default:
			// Verify the callback gateway matches the order's selected gateway if already bound.
			if order.PaymentID != nil && *order.PaymentID > 0 && *order.PaymentID != gw.ID {
				slog.Warn("payment webhook gateway mismatch",
					"driver", gw.Payment,
					"uuid", gw.UUID,
					"method", method,
					"trade_no", result.TradeNo,
					"callback_no", result.CallbackNo,
					"paid_cents", paidCentsLog,
					"remote_ip", remoteIP,
					"reason", "gateway_mismatch",
				)
				c.String(http.StatusBadRequest, "fail")
				return
			}
			// Verify callback paid amount covers order total + handling fee when reported by gateway.
			if result.PaidAmountCents != nil {
				expectedCents := order.TotalAmount
				if order.HandlingAmount != nil && *order.HandlingAmount > 0 {
					expectedCents += *order.HandlingAmount
				}
				if *result.PaidAmountCents < expectedCents {
					slog.Warn("payment webhook amount mismatch",
						"driver", gw.Payment,
						"uuid", gw.UUID,
						"method", method,
						"trade_no", result.TradeNo,
						"callback_no", result.CallbackNo,
						"paid_cents", *result.PaidAmountCents,
						"expected_cents", expectedCents,
						"remote_ip", remoteIP,
						"reason", "underpayment",
					)
					c.String(http.StatusBadRequest, "fail")
					return
				}
			}
			// Verify callback currency matches configured gateway/site currency when reported by gateway.
			if cur := strings.ToUpper(strings.TrimSpace(result.Currency)); cur != "" {
				expectedCur := expectedGatewayCurrency(gw.Config, h.services.Setting.GetString(ctx, "currency", "CNY"))
				if expectedCur != "" && !strings.EqualFold(cur, expectedCur) {
					slog.Warn("payment webhook currency mismatch",
						"driver", gw.Payment,
						"uuid", gw.UUID,
						"method", method,
						"trade_no", result.TradeNo,
						"callback_no", result.CallbackNo,
						"paid_cents", paidCentsLog,
						"remote_ip", remoteIP,
						"reason", "currency_mismatch",
					)
					c.String(http.StatusBadRequest, "fail")
					return
				}
			}
			if err := h.services.Order.Paid(ctx, result.TradeNo, result.CallbackNo); err != nil {
				if ae, ok := service.AsAppError(err); ok && ae.HTTPStatus >= 400 && ae.HTTPStatus < 500 {
					slog.Warn("payment webhook order state conflict",
						"driver", gw.Payment,
						"uuid", gw.UUID,
						"method", method,
						"trade_no", result.TradeNo,
						"callback_no", result.CallbackNo,
						"paid_cents", paidCentsLog,
						"remote_ip", remoteIP,
						"reason", ae.Message,
					)
					c.String(http.StatusBadRequest, "fail")
					return
				}
				slog.Error("payment webhook settlement failed",
					"driver", gw.Payment,
					"uuid", gw.UUID,
					"method", method,
					"trade_no", result.TradeNo,
					"callback_no", result.CallbackNo,
					"paid_cents", paidCentsLog,
					"remote_ip", remoteIP,
					"reason", err.Error(),
				)
				c.String(http.StatusInternalServerError, "fail")
				return
			}
			slog.Info("payment webhook settled",
				"driver", gw.Payment,
				"uuid", gw.UUID,
				"method", method,
				"trade_no", result.TradeNo,
				"callback_no", result.CallbackNo,
				"paid_cents", paidCentsLog,
				"remote_ip", remoteIP,
			)
		}
	}

	ackBody := result.AckBody
	if ackBody == "" {
		ackBody = "success"
	}
	ct := result.AckContentType
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	c.Data(http.StatusOK, ct, []byte(ackBody))
}

// TelegramWebhook handles POST {hook}/tg/:secret.
// Validates path :secret OR X-Telegram-Bot-Api-Secret-Token header against HMAC-SHA256(jwt_secret, bot_token)
// (with legacy md5(bot_token) fallback); invalid secrets ALWAYS receive neutral 404!
func (h *WebhookHandler) TelegramWebhook(c *gin.Context) {
	ctx := c.Request.Context()
	pathSecret := strings.TrimSpace(c.Param("secret"))
	headerSecret := strings.TrimSpace(c.GetHeader("X-Telegram-Bot-Api-Secret-Token"))

	valid := false
	if headerSecret != "" && h.services.Telegram.VerifyWebhookSecret(ctx, headerSecret) {
		valid = true
	} else if pathSecret != "" && h.services.Telegram.VerifyWebhookSecret(ctx, pathSecret) {
		valid = true
	}
	if !valid {
		h.responder.NeutralNotFound(c)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20))
	if err != nil || len(raw) == 0 {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}

	var update service.TelegramUpdate
	if err := json.Unmarshal(raw, &update); err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}

	_ = h.services.Telegram.HandleWebhook(ctx, &update)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func expectedGatewayCurrency(cfg model.JSONMap, siteDefault string) string {
	for _, k := range []string{"coinpayments_currency", "coinbase_currency", "btcpay_currency", "mgate_source_currency"} {
		if v, ok := cfg[k]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.ToUpper(strings.TrimSpace(s))
			}
		}
	}
	return strings.ToUpper(strings.TrimSpace(siteDefault))
}
