package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// PortalCommerceHandler serves authenticated user plans, vouchers, orders, checkout,
// payment gateways, gift cards, referrals, and wallet endpoints under {api}/me/*.
type PortalCommerceHandler struct {
	cfg      *config.Config
	services *service.Container
	rl       *middleware.RateLimiter
}

// NewPortalCommerceHandler constructs a PortalCommerceHandler.
func NewPortalCommerceHandler(cfg *config.Config, services *service.Container) *PortalCommerceHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &PortalCommerceHandler{cfg: cfg, services: services}
}

// SetRateLimiter attaches a RateLimiter for voucher and gift-card abuse protection.
func (h *PortalCommerceHandler) SetRateLimiter(rl *middleware.RateLimiter) {
	h.rl = rl
}

func (h *PortalCommerceHandler) limitUserAndIP(prefix string, limit int, window time.Duration) gin.HandlerFunc {
	if h.rl == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return h.rl.ByKey(prefix, limit, window, func(c *gin.Context) string {
		if uid := middleware.UserID(c); uid > 0 {
			return "u:" + strconv.FormatInt(uid, 10) + ":" + c.ClientIP()
		}
		return c.ClientIP()
	})
}

// RegisterRoutes mounts commerce endpoints under the authenticated {api}/me router group.
func (h *PortalCommerceHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/plans", h.ListPlans)
	rg.GET("/plans/:id", h.GetPlan)
	rg.POST("/vouchers/verify", h.limitUserAndIP("portal:voucher", 30, time.Minute), h.VerifyVoucher)

	rg.GET("/orders", h.ListOrders)
	rg.POST("/orders", h.CreateOrder)
	rg.GET("/orders/:tradeNo", h.GetOrderDetail)
	rg.GET("/orders/:tradeNo/state", h.GetOrderState)
	rg.GET("/orders/:tradeNo/status", h.GetOrderState)
	rg.POST("/orders/:tradeNo/pay", h.PayOrder)
	rg.POST("/orders/:tradeNo/checkout", h.PayOrder)
	rg.POST("/orders/:tradeNo/cancel", h.CancelOrder)

	rg.GET("/gateways", h.ListGateways)

	rg.GET("/cards/types", h.ListCardTypes)
	rg.POST("/cards/preview", h.limitUserAndIP("portal:card_preview", 30, time.Minute), h.PreviewCard)
	rg.POST("/cards/redeem", h.limitUserAndIP("portal:card_redeem", 20, time.Minute), h.RedeemCard)
	rg.GET("/cards/history", h.CardHistory)
	rg.GET("/cards/history/:id", h.CardHistoryDetail)

	rg.GET("/referrals", h.GetReferrals)
	rg.POST("/referrals/codes", h.CreateInviteCode)
	rg.GET("/referrals/ledger", h.GetReferralLedger)

	rg.POST("/wallet/transfer", h.TransferCommission)
	rg.POST("/wallet/withdraw", h.RequestWithdraw)
}

// ListPlans serves GET {api}/me/plans.
func (h *PortalCommerceHandler) ListPlans(c *gin.Context) {
	plans, err := h.services.Plan.ListForUser(c.Request.Context(), middleware.CurrentUser(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, toWirePlanDTOs(plans, false))
}

// GetPlan serves GET {api}/me/plans/:id.
func (h *PortalCommerceHandler) GetPlan(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	planDTO, err := h.services.Plan.GetDTOByID(c.Request.Context(), id, false)
	if err != nil {
		writeErr(c, err)
		return
	}
	user := middleware.CurrentUser(c)
	isOwnPlan := user != nil && user.PlanID != nil && *user.PlanID == planDTO.ID && planDTO.Renew
	if (!planDTO.Show || !planDTO.Sell) && !isOwnPlan {
		resp.NotFound(c, "Plan not found")
		return
	}
	resp.OK(c, toWirePlanDTO(*planDTO, false))
}

// VerifyVoucher serves POST {api}/me/vouchers/verify.
func (h *PortalCommerceHandler) VerifyVoucher(c *gin.Context) {
	var body struct {
		Code   string `json:"code"`
		PlanID *int64 `json:"plan_id"`
		Period string `json:"period"`
	}
	if !bindJSON(c, &body, "Invalid voucher payload") {
		return
	}
	ctx := c.Request.Context()
	coupon, err := h.services.Coupon.Validate(ctx, middleware.UserID(c), body.Code, body.PlanID, body.Period)
	if err != nil {
		writeErr(c, err)
		return
	}

	out := gin.H{
		"code":  coupon.Code,
		"name":  coupon.Name,
		"type":  coupon.Type,
		"value": coupon.Value,
	}
	if body.PlanID != nil && *body.PlanID > 0 && strings.TrimSpace(body.Period) != "" {
		if plan, err := h.services.Plan.GetByID(ctx, *body.PlanID); err == nil {
			if subtotal, ok := plan.PriceInCents(model.NormalizePeriodKey(body.Period)); ok {
				out["discount_preview_cents"] = service.CalcCouponDiscount(coupon, subtotal)
			}
		}
	}
	resp.OK(c, out)
}

// ListOrders serves GET {api}/me/orders.
func (h *PortalCommerceHandler) ListOrders(c *gin.Context) {
	page, perPage := parsePageArgs(c, 20)
	status, ok := parseOptionalIntQuery(c, "status")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	orders, total, err := h.services.Order.ListForUser(ctx, middleware.UserID(c), status, page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}

	// Hydrate plan names & DTOs in batch.
	planMap := map[int64]wirePlanDTO{}
	if len(orders) > 0 {
		if allPlans, err := h.services.Plan.List(ctx, true); err == nil {
			for _, p := range allPlans {
				planMap[p.ID] = toWirePlanDTO(p, false)
			}
		}
	}

	out := make([]gin.H, 0, len(orders))
	for _, o := range orders {
		item := formatPortalOrder(o)
		if p, exists := planMap[o.PlanID]; exists {
			item["plan_name"] = p.Name
			item["plan"] = p
		}
		out = append(out, item)
	}
	resp.Paginated(c, out, page, perPage, total)
}

// CreateOrder serves POST {api}/me/orders.
func (h *PortalCommerceHandler) CreateOrder(c *gin.Context) {
	var body struct {
		PlanID      int64  `json:"plan_id"`
		Period      string `json:"period"`
		VoucherCode string `json:"voucher_code"`
		CouponCode  string `json:"coupon_code"`
	}
	if !bindJSON(c, &body, "Invalid order payload") {
		return
	}
	code := strings.TrimSpace(body.VoucherCode)
	if code == "" {
		code = strings.TrimSpace(body.CouponCode)
	}
	order, err := h.services.Order.CreateOrder(c.Request.Context(), middleware.UserID(c), body.PlanID, body.Period, code)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"trade_no":     order.TradeNo,
		"status":       order.Status,
		"total_amount": order.TotalAmount,
	})
}

// GetOrderDetail serves GET {api}/me/orders/:tradeNo.
func (h *PortalCommerceHandler) GetOrderDetail(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("tradeNo"))
	uid := middleware.UserID(c)
	detail, err := h.services.Order.GetDetail(c.Request.Context(), nil, tradeNo, &uid)
	if err != nil {
		writeErr(c, err)
		return
	}

	out := formatPortalOrder(detail.Order)
	if detail.Plan != nil {
		wp := toWirePlanDTO(*detail.Plan, false)
		out["plan"] = wp
		out["plan_name"] = wp.Name
	}
	if detail.Gateway != nil {
		out["gateway"] = toWirePortalGatewayDTO(*detail.Gateway)
	}
	if len(detail.SurplusOrders) > 0 {
		surplus := make([]gin.H, 0, len(detail.SurplusOrders))
		for _, so := range detail.SurplusOrders {
			surplus = append(surplus, gin.H{
				"trade_no":     so.TradeNo,
				"total_amount": so.TotalAmount,
			})
		}
		out["surplus_orders"] = surplus
	}
	resp.OK(c, out)
}

// GetOrderState serves GET {api}/me/orders/:tradeNo/state (and /status).
func (h *PortalCommerceHandler) GetOrderState(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("tradeNo"))
	uid := middleware.UserID(c)
	order, err := h.services.Order.GetByTradeNo(c.Request.Context(), tradeNo, &uid)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"trade_no": order.TradeNo,
		"status":   order.Status,
		"paid_at":  order.PaidAt,
	})
}

// PayOrder serves POST {api}/me/orders/:tradeNo/pay (and /checkout).
func (h *PortalCommerceHandler) PayOrder(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("tradeNo"))
	var body struct {
		GatewayID int64  `json:"gateway_id"`
		Method    int64  `json:"method"`
		Token     string `json:"token"`
		ReturnURL string `json:"return_url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && middleware.IsMaxBytesError(err) {
		resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
		return
	}
	gwID := body.GatewayID
	if gwID <= 0 {
		gwID = body.Method
	}

	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	res, err := h.services.Order.Checkout(
		ctx,
		middleware.UserID(c),
		tradeNo,
		gwID,
		body.ReturnURL,
		origin,
		h.cfg.Routes.HookPrefix,
		c.ClientIP(),
	)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"mode":            res.Mode,
		"payload":         res.Payload,
		"handling_amount": res.HandlingAmount,
	})
}

// CancelOrder serves POST {api}/me/orders/:tradeNo/cancel.
func (h *PortalCommerceHandler) CancelOrder(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("tradeNo"))
	uid := middleware.UserID(c)
	refunded, err := h.services.Order.Cancel(c.Request.Context(), tradeNo, &uid)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"cancelled":        true,
		"refunded_balance": refunded,
	})
}

// ListGateways serves GET {api}/me/gateways.
func (h *PortalCommerceHandler) ListGateways(c *gin.Context) {
	list, err := h.services.Payment.ListPublic(c.Request.Context())
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]wirePortalGatewayDTO, 0, len(list))
	for _, g := range list {
		out = append(out, toWirePortalGatewayDTO(g))
	}
	resp.OK(c, out)
}

// ListCardTypes serves GET {api}/me/cards/types.
func (h *PortalCommerceHandler) ListCardTypes(c *gin.Context) {
	resp.OK(c, h.services.GiftCard.Types())
}

// PreviewCard serves POST {api}/me/cards/preview.
func (h *PortalCommerceHandler) PreviewCard(c *gin.Context) {
	var body struct {
		Code string `json:"code"`
	}
	if !bindJSON(c, &body, "Invalid gift card payload") {
		return
	}
	preview, err := h.services.GiftCard.Preview(c.Request.Context(), middleware.UserID(c), body.Code)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, preview)
}

// RedeemCard serves POST {api}/me/cards/redeem.
func (h *PortalCommerceHandler) RedeemCard(c *gin.Context) {
	var body struct {
		Code string `json:"code"`
	}
	if !bindJSON(c, &body, "Invalid gift card payload") {
		return
	}
	res, err := h.services.GiftCard.Redeem(
		c.Request.Context(),
		middleware.UserID(c),
		body.Code,
		c.ClientIP(),
		c.GetHeader("User-Agent"),
	)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, res)
}

// CardHistory serves GET {api}/me/cards/history.
func (h *PortalCommerceHandler) CardHistory(c *gin.Context) {
	page, perPage := parsePageArgs(c, 20)
	items, total, err := h.services.GiftCard.UserHistory(c.Request.Context(), middleware.UserID(c), page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.Paginated(c, items, page, perPage, total)
}

// CardHistoryDetail serves GET {api}/me/cards/history/:id.
func (h *PortalCommerceHandler) CardHistoryDetail(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	item, err := h.services.GiftCard.UserUsageDetail(c.Request.Context(), middleware.UserID(c), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, item)
}

// GetReferrals serves GET {api}/me/referrals.
func (h *PortalCommerceHandler) GetReferrals(c *gin.Context) {
	overview, err := h.services.Invite.GetOverview(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	codes := make([]gin.H, 0, len(overview.Codes))
	for _, ic := range overview.Codes {
		codes = append(codes, gin.H{
			"code":       ic.Code,
			"pv":         ic.PV,
			"status":     ic.Status,
			"created_at": ic.CreatedAt,
		})
	}
	resp.OK(c, gin.H{
		"codes": codes,
		"stats": overview.Stats,
	})
}

// CreateInviteCode serves POST {api}/me/referrals/codes.
func (h *PortalCommerceHandler) CreateInviteCode(c *gin.Context) {
	ic, err := h.services.Invite.CreateCode(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"code":       ic.Code,
		"pv":         ic.PV,
		"status":     ic.Status,
		"created_at": ic.CreatedAt,
	})
}

// GetReferralLedger serves GET {api}/me/referrals/ledger.
func (h *PortalCommerceHandler) GetReferralLedger(c *gin.Context) {
	page, perPage := parsePageArgs(c, 20)
	rows, total, err := h.services.Invite.GetLedger(c.Request.Context(), middleware.UserID(c), page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{
			"id":           r.ID,
			"trade_no":     r.TradeNo,
			"order_amount": r.OrderAmount,
			"get_amount":   r.GetAmount,
			"created_at":   r.CreatedAt,
		})
	}
	resp.Paginated(c, out, page, perPage, total)
}

// TransferCommission serves POST {api}/me/wallet/transfer.
func (h *PortalCommerceHandler) TransferCommission(c *gin.Context) {
	var body struct {
		AmountCents int64 `json:"amount_cents"`
		TransferAmt int64 `json:"transfer_amount"`
	}
	if !bindJSON(c, &body, "Invalid transfer payload") {
		return
	}
	amt := body.AmountCents
	if amt <= 0 {
		amt = body.TransferAmt
	}
	balances, err := h.services.Invite.TransferToBalance(c.Request.Context(), middleware.UserID(c), amt)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, balances)
}

// RequestWithdraw serves POST {api}/me/wallet/withdraw.
func (h *PortalCommerceHandler) RequestWithdraw(c *gin.Context) {
	var body struct {
		Method  string `json:"method"`
		Account string `json:"account"`
	}
	if !bindJSON(c, &body, "Invalid withdrawal payload") {
		return
	}
	caseID, err := h.services.Invite.RequestWithdraw(c.Request.Context(), middleware.UserID(c), body.Method, body.Account)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"case_id": caseID})
}

func formatPortalOrder(o model.Order) gin.H {
	return gin.H{
		"id":              o.ID,
		"trade_no":        o.TradeNo,
		"plan_id":         o.PlanID,
		"type":            o.Type,
		"period":          model.NormalizePeriodKey(o.Period),
		"status":          o.Status,
		"total_amount":    o.TotalAmount,
		"handling_amount": derefInt64(o.HandlingAmount),
		"balance_amount":  derefInt64(o.BalanceAmount),
		"discount_amount": derefInt64(o.DiscountAmount),
		"surplus_amount":  derefInt64(o.SurplusAmount),
		"refund_amount":   derefInt64(o.SurplusCredit),
		"surplus_credit":  derefInt64(o.SurplusCredit),
		"paid_at":         o.PaidAt,
		"created_at":      o.CreatedAt,
		"updated_at":      o.UpdatedAt,
	}
}
