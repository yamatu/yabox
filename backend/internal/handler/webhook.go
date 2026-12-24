package handler

import (
	"encoding/json"
	"io"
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
	if driverCode == "" || gwUUID == "" {
		h.responder.NeutralNotFound(c)
		return
	}

	ctx := c.Request.Context()
	gw, driver, err := h.services.Payment.GetByUUIDAndDriver(ctx, gwUUID, driverCode)
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}

	notifyReq, err := payment.NewNotifyRequest(c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}

	result, err := driver.VerifyNotify(ctx, map[string]any(gw.Config), notifyReq)
	if err != nil || result == nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}

	// Non-settled / pending IPN notifications return 200 ACK without marking order paid.
	if !result.Pending {
		if strings.TrimSpace(result.TradeNo) == "" {
			c.String(http.StatusBadRequest, "fail")
			return
		}
		order, err := h.services.Order.GetByTradeNo(ctx, result.TradeNo, nil)
		if err != nil || order == nil {
			c.String(http.StatusBadRequest, "fail")
			return
		}
		// Idempotent replay: already settled orders ACK cleanly without re-running settlement.
		if order.Status != model.OrderStatusCompleted {
			// Verify the callback gateway matches the order's selected gateway if already bound.
			if order.PaymentID != nil && *order.PaymentID > 0 && *order.PaymentID != gw.ID {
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
					c.String(http.StatusBadRequest, "fail")
					return
				}
			}
			// Verify callback currency matches configured gateway/site currency when reported by gateway.
			if cur := strings.ToUpper(strings.TrimSpace(result.Currency)); cur != "" {
				expectedCur := expectedGatewayCurrency(gw.Config, h.services.Setting.GetString(ctx, "currency", "CNY"))
				if expectedCur != "" && !strings.EqualFold(cur, expectedCur) {
					c.String(http.StatusBadRequest, "fail")
					return
				}
			}
			if err := h.services.Order.Paid(ctx, result.TradeNo, result.CallbackNo); err != nil {
				c.String(http.StatusInternalServerError, "fail")
				return
			}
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
