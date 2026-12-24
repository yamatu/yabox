package handler

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// ConsoleCommerceHandler serves Operator Console plans, orders, vouchers, gift cards,
// and analytics/metrics endpoints under {api}{console}/*.
type ConsoleCommerceHandler struct {
	db       *gorm.DB
	services *service.Container
}

// NewConsoleCommerceHandler constructs a ConsoleCommerceHandler.
func NewConsoleCommerceHandler(db *gorm.DB, services *service.Container) *ConsoleCommerceHandler {
	return &ConsoleCommerceHandler{db: db, services: services}
}

// RegisterRoutes mounts commerce and metrics endpoints under {api}{console}.
func (h *ConsoleCommerceHandler) RegisterRoutes(rg *gin.RouterGroup) {
	// Plans
	rg.GET("/plans", h.ListPlans)
	rg.POST("/plans", h.CreatePlan)
	rg.PUT("/plans/:id", h.PutPlanOrReorder)
	rg.PATCH("/plans/:id/flags", h.PatchPlanFlags)
	rg.DELETE("/plans/:id", h.DeletePlan)

	// Orders
	rg.GET("/orders", h.ListOrders)
	rg.GET("/orders/:id", h.GetOrderDetail)
	rg.POST("/orders/:tradeNo", h.PostOrderAssign)
	rg.POST("/orders/:tradeNo/:action", h.PostOrderAction)
	rg.PATCH("/orders/:tradeNo/commission", h.PatchOrderCommission)

	// Vouchers
	rg.GET("/vouchers", h.ListVouchers)
	rg.POST("/vouchers", h.CreateVoucher)
	rg.POST("/vouchers/batch", h.BatchVouchers)
	rg.PUT("/vouchers/:id", h.UpdateVoucher)
	rg.PATCH("/vouchers/:id/toggle", h.ToggleVoucher)
	rg.DELETE("/vouchers/:id", h.DeleteVoucher)

	// Gift Cards
	rg.GET("/cards/types", h.ListCardTypes)
	rg.GET("/cards/templates", h.ListCardTemplates)
	rg.POST("/cards/templates", h.CreateCardTemplate)
	rg.PUT("/cards/templates/:id", h.UpdateCardTemplate)
	rg.DELETE("/cards/templates/:id", h.DeleteCardTemplate)
	rg.GET("/cards/codes", h.ListCardCodes)
	rg.POST("/cards/codes/generate", h.GenerateCardCodes)
	rg.PATCH("/cards/codes/:id", h.PatchCardCode)
	rg.DELETE("/cards/codes/:id", h.DeleteCardCode)
	rg.GET("/cards/codes/export", h.ExportCardCodes)
	rg.GET("/cards/usages", h.ListCardUsages)
	rg.GET("/cards/stats", h.GetCardStats)

	// Metrics / Analytics
	rg.GET("/metrics/overview", h.MetricsOverview)
	rg.GET("/metrics/orders", h.MetricsOrders)
	rg.GET("/metrics/traffic-rank", h.MetricsTrafficRank)
	rg.GET("/metrics/user-traffic", h.MetricsUserTraffic)
}

// --- Plans ---

func (h *ConsoleCommerceHandler) ListPlans(c *gin.Context) {
	plans, err := h.services.Plan.List(c.Request.Context(), true)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, toWirePlanDTOs(plans, true))
}

type consolePlanSavePayload struct {
	GroupID            *int64         `json:"group_id"`
	TransferEnable     *int64         `json:"transfer_enable"`
	TransferGB         *int64         `json:"transfer_gb"`
	Name               string         `json:"name"`
	Prices             map[string]any `json:"prices"`
	Sell               *bool          `json:"sell"`
	Show               *bool          `json:"show"`
	Renew              *bool          `json:"renew"`
	SpeedLimit         *int           `json:"speed_limit"`
	DeviceLimit        *int           `json:"device_limit"`
	Content            *string        `json:"content"`
	Tags               []string       `json:"tags"`
	ResetTrafficMethod *int           `json:"reset_traffic_method"`
	CapacityLimit      *int           `json:"capacity_limit"`
	ForceUpdate        bool           `json:"force_update"`
}

func (p *consolePlanSavePayload) toSaveInput(id *int64) service.SavePlanInput {
	var transferGB int64
	if p.TransferEnable != nil {
		transferGB = *p.TransferEnable
	} else if p.TransferGB != nil {
		transferGB = *p.TransferGB
	}
	sell := true
	if p.Sell != nil {
		sell = *p.Sell
	}
	show := true
	if p.Show != nil {
		show = *p.Show
	}
	renew := true
	if p.Renew != nil {
		renew = *p.Renew
	}
	var groupID *int64
	if p.GroupID != nil && *p.GroupID > 0 {
		g := *p.GroupID
		groupID = &g
	}
	return service.SavePlanInput{
		ID:                 id,
		GroupID:            groupID,
		TransferGB:         transferGB,
		Name:               p.Name,
		Prices:             parsePlanPriceMap(p.Prices),
		Sell:               sell,
		Show:               show,
		Renew:              renew,
		SpeedLimit:         p.SpeedLimit,
		DeviceLimit:        p.DeviceLimit,
		Content:            p.Content,
		Tags:               p.Tags,
		ResetTrafficMethod: p.ResetTrafficMethod,
		CapacityLimit:      p.CapacityLimit,
		ForceUpdate:        p.ForceUpdate,
	}
}

func (h *ConsoleCommerceHandler) CreatePlan(c *gin.Context) {
	var body consolePlanSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid plan payload")
		return
	}
	saved, err := h.services.Plan.Save(c.Request.Context(), body.toSaveInput(nil))
	if err != nil {
		writeErr(c, err)
		return
	}
	dto, err := h.services.Plan.GetDTOByID(c.Request.Context(), saved.ID, true)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, toWirePlanDTO(*dto, true))
}

func (h *ConsoleCommerceHandler) PutPlanOrReorder(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "reorder" {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid reorder payload")
			return
		}
		if err := h.services.Plan.Reorder(c.Request.Context(), body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reordered": true})
		return
	}

	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid plan id")
		return
	}
	var body consolePlanSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid plan payload")
		return
	}
	saved, err := h.services.Plan.Save(c.Request.Context(), body.toSaveInput(&id))
	if err != nil {
		writeErr(c, err)
		return
	}
	dto, err := h.services.Plan.GetDTOByID(c.Request.Context(), saved.ID, true)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, toWirePlanDTO(*dto, true))
}

func (h *ConsoleCommerceHandler) PatchPlanFlags(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Show  *bool `json:"show"`
		Sell  *bool `json:"sell"`
		Renew *bool `json:"renew"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid plan flags payload")
		return
	}
	if err := h.services.Plan.UpdateFlags(c.Request.Context(), id, body.Show, body.Sell, body.Renew); err != nil {
		writeErr(c, err)
		return
	}
	dto, err := h.services.Plan.GetDTOByID(c.Request.Context(), id, true)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, toWirePlanDTO(*dto, true))
}

func (h *ConsoleCommerceHandler) DeletePlan(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.Plan.Delete(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

// --- Orders ---

func (h *ConsoleCommerceHandler) ListOrders(c *gin.Context) {
	params, err := database.ParsePageParams(c, database.DefaultPerPage, database.AdminMaxPerPage)
	if err != nil {
		writeErr(c, err)
		return
	}

	if v, ok := parseOptionalIntQuery(c, "status"); !ok {
		return
	} else if v != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "status", Op: "eq", Value: *v})
	}
	if v, ok := parseOptionalIntQuery(c, "type"); !ok {
		return
	} else if v != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "type", Op: "eq", Value: *v})
	}
	if v, ok := parseOptionalIntQuery(c, "commission_status"); !ok {
		return
	} else if v != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "commission_status", Op: "eq", Value: *v})
	}
	if v, ok := parseOptionalInt64Query(c, "user_id"); !ok {
		return
	} else if v != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "user_id", Op: "eq", Value: *v})
	}
	if startUnix, ok := parseFlexibleDateUnix(c.Query("start_date"), false); ok && startUnix != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "created_at", Op: "gte", Value: *startUnix})
	}
	if endUnix, ok := parseFlexibleDateUnix(c.Query("end_date"), true); ok && endUnix != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "created_at", Op: "lte", Value: *endUnix})
	}

	commissionOnly := strings.EqualFold(c.Query("is_commission"), "true") || c.Query("is_commission") == "1"
	ctx := c.Request.Context()
	orders, total, err := h.services.Order.List(ctx, params, commissionOnly)
	if err != nil {
		writeErr(c, err)
		return
	}

	out := h.hydrateConsoleOrders(ctx, orders)
	page, perPage := params.EffectiveMeta(total)
	resp.Paginated(c, out, page, perPage, total)
}

func (h *ConsoleCommerceHandler) GetOrderDetail(c *gin.Context) {
	raw := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()

	var (
		detail *service.OrderDetailDTO
		err    error
	)
	// Numeric short IDs match primary key; long 25-digit trade_no strings match trade_no.
	if len(raw) <= 12 {
		if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && id > 0 {
			detail, err = h.services.Order.GetDetail(ctx, &id, "", nil)
		}
	}
	if detail == nil {
		detail, err = h.services.Order.GetDetail(ctx, nil, raw, nil)
	}
	if err != nil {
		writeErr(c, err)
		return
	}

	item := formatConsoleOrder(detail.Order, detail.UserEmail, "")
	if detail.Plan != nil {
		item["plan_name"] = detail.Plan.Name
	}
	if detail.Gateway != nil {
		item["payment_name"] = detail.Gateway.Name
	}
	if detail.InviteUserID != nil && *detail.InviteUserID > 0 {
		var inv model.User
		if h.db.WithContext(ctx).Select("email").First(&inv, *detail.InviteUserID).Error == nil {
			item["invite_user_email"] = inv.Email
		}
	}
	if detail.CouponID != nil && *detail.CouponID > 0 {
		var cp model.Coupon
		if h.db.WithContext(ctx).Select("code").First(&cp, *detail.CouponID).Error == nil {
			item["coupon_code"] = cp.Code
		}
	}
	resp.OK(c, item)
}

func (h *ConsoleCommerceHandler) PostOrderAssign(c *gin.Context) {
	if strings.TrimSpace(c.Param("tradeNo")) != "assign" {
		resp.NotFound(c, "Endpoint not found")
		return
	}
	var body service.AssignOrderInput
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid assign order payload")
		return
	}
	ctx := c.Request.Context()
	order, err := h.services.Order.AssignManualOrder(ctx, body)
	if err != nil {
		writeErr(c, err)
		return
	}
	hydrated := h.hydrateConsoleOrders(ctx, []model.Order{*order})
	resp.OK(c, hydrated[0])
}

func (h *ConsoleCommerceHandler) PostOrderAction(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("tradeNo"))
	action := strings.TrimSpace(c.Param("action"))

	switch action {
	case "mark-paid":
		var body struct {
			CallbackNo string `json:"callback_no"`
		}
		_ = c.ShouldBindJSON(&body)
		cb := strings.TrimSpace(body.CallbackNo)
		if cb == "" {
			cb = "manual_payment"
		}
		if err := h.services.Order.Paid(c.Request.Context(), tradeNo, cb); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"paid": true})

	case "cancel":
		if _, err := h.services.Order.Cancel(c.Request.Context(), tradeNo, nil); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"cancelled": true})

	default:
		resp.NotFound(c, "Unknown order action")
	}
}

func (h *ConsoleCommerceHandler) PatchOrderCommission(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("tradeNo"))
	var body struct {
		CommissionStatus int `json:"commission_status"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid commission payload")
		return
	}
	if err := h.services.Order.UpdateCommissionStatus(c.Request.Context(), tradeNo, body.CommissionStatus); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"updated": true})
}

func (h *ConsoleCommerceHandler) hydrateConsoleOrders(ctx interface{ Deadline() (time.Time, bool); Done() <-chan struct{}; Err() error; Value(any) any }, orders []model.Order) []gin.H {
	if len(orders) == 0 {
		return []gin.H{}
	}
	userIDs := make([]int64, 0, len(orders))
	planIDs := make([]int64, 0, len(orders))
	for _, o := range orders {
		userIDs = append(userIDs, o.UserID)
		planIDs = append(planIDs, o.PlanID)
	}
	emailMap := map[int64]string{}
	forEachIDChunk(userIDs, 500, func(chunk []int64) {
		var users []struct {
			ID    int64
			Email string
		}
		_ = h.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", chunk).Scan(&users).Error
		for _, u := range users {
			emailMap[u.ID] = u.Email
		}
	})

	planMap := map[int64]string{}
	forEachIDChunk(planIDs, 500, func(chunk []int64) {
		var plans []struct {
			ID   int64
			Name string
		}
		_ = h.db.WithContext(ctx).Model(&model.Plan{}).Select("id, name").Where("id IN ?", chunk).Scan(&plans).Error
		for _, p := range plans {
			planMap[p.ID] = p.Name
		}
	})

	out := make([]gin.H, 0, len(orders))
	for _, o := range orders {
		out = append(out, formatConsoleOrder(o, emailMap[o.UserID], planMap[o.PlanID]))
	}
	return out
}

func formatConsoleOrder(o model.Order, userEmail, planName string) gin.H {
	return gin.H{
		"id":                        o.ID,
		"trade_no":                  o.TradeNo,
		"user_id":                   o.UserID,
		"user_email":                userEmail,
		"invite_user_id":            o.InviteUserID,
		"plan_id":                   o.PlanID,
		"plan_name":                 planName,
		"type":                      o.Type,
		"period":                    model.NormalizePeriodKey(o.Period),
		"status":                    o.Status,
		"total_amount":              o.TotalAmount,
		"handling_amount":           derefInt64(o.HandlingAmount),
		"balance_amount":            derefInt64(o.BalanceAmount),
		"discount_amount":           derefInt64(o.DiscountAmount),
		"surplus_amount":            derefInt64(o.SurplusAmount),
		"refund_amount":             derefInt64(o.SurplusCredit),
		"surplus_credit":            derefInt64(o.SurplusCredit),
		"commission_status":         o.CommissionStatus,
		"commission_balance":        o.CommissionBalance,
		"actual_commission_balance": derefInt64(o.ActualCommissionBalance),
		"callback_no":               o.CallbackNo,
		"paid_at":                   o.PaidAt,
		"created_at":                o.CreatedAt,
		"updated_at":                o.UpdatedAt,
	}
}

// --- Vouchers / Coupons ---

func (h *ConsoleCommerceHandler) ListVouchers(c *gin.Context) {
	params, err := database.ParsePageParams(c, database.DefaultPerPage, database.AdminMaxPerPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	if typ, ok := parseOptionalIntQuery(c, "type"); !ok {
		return
	} else if typ != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "type", Op: "eq", Value: *typ})
	}

	ctx := c.Request.Context()
	coupons, total, err := h.services.Coupon.List(ctx, params)
	if err != nil {
		writeErr(c, err)
		return
	}

	// Count actual completed/processing order usages per coupon.
	usedCounts := map[int64]int64{}
	if len(coupons) > 0 {
		ids := make([]int64, len(coupons))
		for i, cp := range coupons {
			ids[i] = cp.ID
		}
		forEachIDChunk(ids, 500, func(chunk []int64) {
			var rows []struct {
				CouponID int64
				Cnt      int64
			}
			_ = h.db.WithContext(ctx).Model(&model.Order{}).
				Select("coupon_id, COUNT(*) as cnt").
				Where("coupon_id IN ? AND status NOT IN ?", chunk, []int{model.OrderStatusCancelled}).
				Group("coupon_id").
				Scan(&rows).Error
			for _, r := range rows {
				usedCounts[r.CouponID] = r.Cnt
			}
		})
	}

	out := make([]gin.H, 0, len(coupons))
	for _, cp := range coupons {
		out = append(out, formatConsoleVoucher(cp, usedCounts[cp.ID]))
	}
	page, perPage := params.EffectiveMeta(total)
	resp.Paginated(c, out, page, perPage, total)
}

type voucherSavePayload struct {
	Code             string      `json:"code"`
	Name             string      `json:"name"`
	Type             int         `json:"type"`
	Value            int64       `json:"value"`
	Show             *bool       `json:"show"`
	LimitUse         *int        `json:"limit_use"`
	LimitUseWithUser *int        `json:"limit_use_with_user"`
	LimitPlanIDs     flexIDSlice `json:"limit_plan_ids"`
	LimitPeriod      []string    `json:"limit_period"`
	StartedAt        int64       `json:"started_at"`
	EndedAt          int64       `json:"ended_at"`
	GenerateCount    int         `json:"generate_count"`
	Count            int         `json:"count"`
	Prefix           string      `json:"prefix"`
}

func (p *voucherSavePayload) toSaveInput(id *int64) service.SaveCouponInput {
	show := true
	if p.Show != nil {
		show = *p.Show
	}
	return service.SaveCouponInput{
		ID:               id,
		Code:             p.Code,
		Name:             p.Name,
		Type:             p.Type,
		Value:            p.Value,
		Show:             show,
		LimitUse:         p.LimitUse,
		LimitUseWithUser: p.LimitUseWithUser,
		LimitPlanIDs:     []string(p.LimitPlanIDs),
		LimitPeriod:      p.LimitPeriod,
		StartedAt:        p.StartedAt,
		EndedAt:          p.EndedAt,
	}
}

func (h *ConsoleCommerceHandler) CreateVoucher(c *gin.Context) {
	var body voucherSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid voucher payload")
		return
	}
	cp, err := h.services.Coupon.Save(c.Request.Context(), body.toSaveInput(nil))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleVoucher(*cp, 0))
}

func (h *ConsoleCommerceHandler) UpdateVoucher(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body voucherSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid voucher payload")
		return
	}
	cp, err := h.services.Coupon.Save(c.Request.Context(), body.toSaveInput(&id))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleVoucher(*cp, 0))
}

func (h *ConsoleCommerceHandler) ToggleVoucher(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	next, err := h.services.Coupon.Toggle(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"show": next})
}

func (h *ConsoleCommerceHandler) DeleteVoucher(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.Coupon.Delete(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func (h *ConsoleCommerceHandler) BatchVouchers(c *gin.Context) {
	var body voucherSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid batch voucher payload")
		return
	}
	cnt := body.GenerateCount
	if cnt <= 0 {
		cnt = body.Count
	}
	if cnt <= 0 {
		cnt = 10
	}
	created, err := h.services.Coupon.BatchGenerate(c.Request.Context(), service.BatchCouponInput{
		SaveCouponInput: body.toSaveInput(nil),
		Count:           cnt,
		Prefix:          body.Prefix,
	})
	if err != nil {
		writeErr(c, err)
		return
	}

	if strings.EqualFold(strings.TrimSpace(c.Query("format")), "csv") {
		csvBytes, err := service.ExportCouponsCSV(created)
		if err != nil {
			writeErr(c, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="vouchers-batch.csv"`)
		c.Data(http.StatusOK, "text/csv; charset=utf-8", csvBytes)
		return
	}

	codes := make([]string, 0, len(created))
	for _, cp := range created {
		codes = append(codes, cp.Code)
	}
	resp.OK(c, gin.H{"codes": codes})
}

func formatConsoleVoucher(cp model.Coupon, usedCount int64) gin.H {
	var planIDs []int64
	if len(cp.LimitPlanIDs) > 0 {
		planIDs = cp.LimitPlanIDs.Int64s()
	}
	var periods []string
	if len(cp.LimitPeriod) > 0 {
		periods = []string(cp.LimitPeriod)
	}
	return gin.H{
		"id":                  cp.ID,
		"code":                cp.Code,
		"name":                cp.Name,
		"type":                cp.Type,
		"value":               cp.Value,
		"show":                cp.Show,
		"limit_use":           cp.LimitUse,
		"limit_use_with_user": cp.LimitUseWithUser,
		"used_count":          usedCount,
		"limit_plan_ids":      planIDs,
		"limit_period":        periods,
		"started_at":          cp.StartedAt,
		"ended_at":            cp.EndedAt,
		"created_at":          cp.CreatedAt,
		"updated_at":          cp.UpdatedAt,
	}
}

// --- Gift Cards ---

func (h *ConsoleCommerceHandler) ListCardTypes(c *gin.Context) {
	resp.OK(c, h.services.GiftCard.Types())
}

func (h *ConsoleCommerceHandler) ListCardTemplates(c *gin.Context) {
	items, _, err := h.services.GiftCard.ListTemplates(c.Request.Context(), nil, nil, 1, 100)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, t := range items {
		out = append(out, formatConsoleCardTemplate(t))
	}
	resp.OK(c, out)
}

func (h *ConsoleCommerceHandler) CreateCardTemplate(c *gin.Context) {
	var body service.SaveGiftCardTemplateInput
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid gift card template payload")
		return
	}
	body.ID = nil
	tpl, err := h.services.GiftCard.SaveTemplate(c.Request.Context(), middleware.UserID(c), body)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleCardTemplate(service.GiftCardTemplateDTO{GiftCardTemplate: *tpl}))
}

func (h *ConsoleCommerceHandler) UpdateCardTemplate(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body service.SaveGiftCardTemplateInput
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid gift card template payload")
		return
	}
	body.ID = &id
	tpl, err := h.services.GiftCard.SaveTemplate(c.Request.Context(), middleware.UserID(c), body)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleCardTemplate(service.GiftCardTemplateDTO{GiftCardTemplate: *tpl}))
}

func (h *ConsoleCommerceHandler) DeleteCardTemplate(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.GiftCard.DeleteTemplate(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func (h *ConsoleCommerceHandler) ListCardCodes(c *gin.Context) {
	page, perPage, all := parseAdminPageArgs(c, database.DefaultPerPage)
	tplID, ok := parseOptionalInt64Query(c, "template_id")
	if !ok {
		return
	}
	status, ok := parseOptionalIntQuery(c, "status")
	if !ok {
		return
	}
	batchID := strings.TrimSpace(c.Query("batch_id"))
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))

	items, total, err := h.services.GiftCard.ListCodes(c.Request.Context(), tplID, batchID, status, page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, item := range items {
		if q != "" && !strings.Contains(strings.ToLower(item.Code), q) && !strings.Contains(strings.ToLower(item.TemplateName), q) {
			continue
		}
		out = append(out, formatConsoleCardCode(item))
	}
	resp.Paginated(c, out, page, effectivePerPage(perPage, all, total), total)
}

func (h *ConsoleCommerceHandler) GenerateCardCodes(c *gin.Context) {
	var body struct {
		TemplateID   int64  `json:"template_id"`
		Count        int    `json:"count"`
		Prefix       string `json:"prefix"`
		ExpiresHours *int   `json:"expires_hours"`
		MaxUsage     int    `json:"max_usage"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid code generation payload")
		return
	}
	batchID, codes, err := h.services.GiftCard.GenerateCodes(c.Request.Context(), service.GenerateGiftCardCodesInput{
		TemplateID:   body.TemplateID,
		Count:        body.Count,
		Prefix:       body.Prefix,
		ExpiresHours: derefInt(body.ExpiresHours),
		MaxUsage:     body.MaxUsage,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	codeStrings := make([]string, 0, len(codes))
	for _, row := range codes {
		codeStrings = append(codeStrings, row.Code)
	}
	resp.OK(c, gin.H{
		"batch_id": batchID,
		"codes":    codeStrings,
		"count":    len(codeStrings),
	})
}

func (h *ConsoleCommerceHandler) PatchCardCode(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Status    *int   `json:"status"`
		ExpiresAt *int64 `json:"expires_at"`
		MaxUsage  *int   `json:"max_usage"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid code update payload")
		return
	}
	// Map frontend Disabled status (2 in ConsoleGiftCardCodeDTO) cleanly onto model constant if needed.
	if err := h.services.GiftCard.UpdateCode(c.Request.Context(), id, body.Status, body.ExpiresAt, body.MaxUsage); err != nil {
		writeErr(c, err)
		return
	}
	var code model.GiftCardCode
	if err := h.db.WithContext(c.Request.Context()).First(&code, id).Error; err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleCardCode(service.GiftCardCodeDTO{GiftCardCode: code}))
}

func (h *ConsoleCommerceHandler) DeleteCardCode(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.GiftCard.DeleteCode(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func (h *ConsoleCommerceHandler) ExportCardCodes(c *gin.Context) {
	tplID, ok := parseOptionalInt64Query(c, "template_id")
	if !ok {
		return
	}
	batchID := strings.TrimSpace(c.Query("batch_id"))
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "csv")))
	asCSV := format != "txt"

	data, err := h.services.GiftCard.ExportCodes(c.Request.Context(), batchID, tplID, asCSV)
	if err != nil {
		writeErr(c, err)
		return
	}
	if asCSV {
		c.Header("Content-Disposition", `attachment; filename="gift-card-codes.csv"`)
		c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="gift-card-codes.txt"`)
	c.Data(http.StatusOK, "text/plain; charset=utf-8", data)
}

func (h *ConsoleCommerceHandler) ListCardUsages(c *gin.Context) {
	page, perPage, all := parseAdminPageArgs(c, database.DefaultPerPage)
	tplID, ok := parseOptionalInt64Query(c, "template_id")
	if !ok {
		return
	}
	userID, ok := parseOptionalInt64Query(c, "user_id")
	if !ok {
		return
	}
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	ctx := c.Request.Context()

	items, total, err := h.services.GiftCard.AdminUsages(ctx, tplID, userID, page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}

	// Lookup IPs for the returned usage IDs.
	ipMap := map[int64]*string{}
	if len(items) > 0 {
		ids := make([]int64, len(items))
		for i, u := range items {
			ids[i] = u.ID
		}
		forEachIDChunk(ids, 500, func(chunk []int64) {
			var rawUsages []struct {
				ID        int64
				IPAddress *string
			}
			_ = h.db.WithContext(ctx).Model(&model.GiftCardUsage{}).Select("id, ip_address").Where("id IN ?", chunk).Scan(&rawUsages).Error
			for _, r := range rawUsages {
				ipMap[r.ID] = r.IPAddress
			}
		})
	}

	out := make([]gin.H, 0, len(items))
	for _, u := range items {
		if q != "" && !strings.Contains(strings.ToLower(u.CodeMasked), q) &&
			!strings.Contains(strings.ToLower(u.UserEmail), q) &&
			!strings.Contains(strings.ToLower(u.TemplateName), q) {
			continue
		}
		out = append(out, gin.H{
			"id":                 u.ID,
			"code":               u.CodeMasked,
			"template_id":        u.TemplateID,
			"template_name":      u.TemplateName,
			"user_id":            u.UserID,
			"user_email":         u.UserEmail,
			"rewards_given":      u.RewardsGiven,
			"invite_rewards":     u.InviteRewards,
			"multiplier_applied": u.MultiplierApplied,
			"ip":                 ipMap[u.ID],
			"created_at":         u.CreatedAt,
		})
	}
	resp.Paginated(c, out, page, effectivePerPage(perPage, all, total), total)
}

func (h *ConsoleCommerceHandler) GetCardStats(c *gin.Context) {
	startUnix, _ := parseFlexibleDateUnix(c.Query("start_date"), false)
	endUnix, _ := parseFlexibleDateUnix(c.Query("end_date"), true)
	ctx := c.Request.Context()

	stats, err := h.services.GiftCard.AdminStats(ctx, startUnix, endUnix)
	if err != nil {
		writeErr(c, err)
		return
	}

	var activeTemplates int64
	_ = h.db.WithContext(ctx).Model(&model.GiftCardTemplate{}).Where("status = ?", true).Count(&activeTemplates).Error

	typeLabels := map[int]string{
		model.GiftCardTypeGeneral: "General",
		model.GiftCardTypePlan:    "Plan",
		model.GiftCardTypeMystery: "Mystery Box",
	}
	typeDist := make([]gin.H, 0, len(stats.TypeStats))
	for _, ts := range stats.TypeStats {
		lbl := typeLabels[ts.Type]
		if lbl == "" {
			lbl = "Type " + strconv.Itoa(ts.Type)
		}
		typeDist = append(typeDist, gin.H{
			"type":  ts.Type,
			"label": lbl,
			"count": ts.Count,
		})
	}

	resp.OK(c, gin.H{
		"total_templates":   stats.TotalTemplates,
		"active_templates":  activeTemplates,
		"total_codes":       stats.TotalCodes,
		"used_codes":        stats.UsedCodes,
		"unused_codes":      stats.UnusedCodes,
		"total_usages":      stats.TotalUsages,
		"daily_trend":       stats.DailyUsages,
		"type_distribution": typeDist,
	})
}

func formatConsoleCardTemplate(t service.GiftCardTemplateDTO) gin.H {
	conds := map[string]any(t.Conditions)
	if conds == nil {
		conds = map[string]any{}
	}
	limits := map[string]any(t.Limits)
	if limits == nil {
		limits = map[string]any{}
	}
	rewards := map[string]any(t.Rewards)
	if rewards == nil {
		rewards = map[string]any{}
	}
	special := map[string]any(t.SpecialConfig)
	if special == nil {
		special = map[string]any{}
	}
	return gin.H{
		"id":               t.ID,
		"name":             t.Name,
		"type":             t.Type,
		"description":      t.Description,
		"status":           t.Status,
		"sort":             t.Sort,
		"theme_color":      t.ThemeColor,
		"icon":             t.Icon,
		"background_image": t.BackgroundImage,
		"conditions":       conds,
		"limits":           limits,
		"rewards":          rewards,
		"special_config":   special,
		"codes_count":      t.CodesCount,
		"usages_count":     t.UsedCount,
		"created_at":       t.CreatedAt,
		"updated_at":       t.UpdatedAt,
	}
}

func formatConsoleCardCode(c service.GiftCardCodeDTO) gin.H {
	return gin.H{
		"id":            c.ID,
		"code":          c.Code,
		"template_id":   c.TemplateID,
		"template_name": c.TemplateName,
		"status":        c.Status,
		"expires_at":    c.ExpiresAt,
		"max_usage":     c.MaxUsage,
		"used_count":    c.UsageCount,
		"bound_user":    c.BoundUser,
		"created_at":    c.CreatedAt,
	}
}

// --- Metrics / Analytics ---

func (h *ConsoleCommerceHandler) MetricsOverview(c *gin.Context) {
	ctx := c.Request.Context()
	now := time.Now().UTC()
	ov, err := h.services.Stat.GetOverview(ctx, now)
	if err != nil {
		writeErr(c, err)
		return
	}

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.UTC
	}
	nowLocal := now.In(loc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc).Unix()
	monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
	lastMonthStart := monthStart.AddDate(0, -1, 0).Unix()

	var lastMonthNewUsers int64
	_ = h.db.WithContext(ctx).Model(&model.User{}).
		Where("created_at >= ? AND created_at < ?", lastMonthStart, monthStart.Unix()).
		Count(&lastMonthNewUsers).Error

	var activeUsers int64
	_ = h.db.WithContext(ctx).Model(&model.User{}).
		Where("banned = ? AND plan_id IS NOT NULL AND (expired_at IS NULL OR expired_at > ?)", false, now.Unix()).
		Count(&activeUsers).Error

	var todayTraffic struct {
		U int64
		D int64
	}
	_ = h.db.WithContext(ctx).Model(&model.StatServer{}).
		Select("COALESCE(SUM(u), 0) as u, COALESCE(SUM(d), 0) as d").
		Where("record_at >= ?", todayStart).
		Scan(&todayTraffic).Error

	var monthTraffic struct {
		U int64
		D int64
	}
	_ = h.db.WithContext(ctx).Model(&model.StatServer{}).
		Select("COALESCE(SUM(u), 0) as u, COALESCE(SUM(d), 0) as d").
		Where("record_at >= ?", monthStart.Unix()).
		Scan(&monthTraffic).Error

	var userGrowth float64
	if lastMonthNewUsers == 0 {
		if ov.MonthNewUsers > 0 {
			userGrowth = 100
		}
	} else {
		userGrowth = math.Round((float64(ov.MonthNewUsers-lastMonthNewUsers)/float64(lastMonthNewUsers))*10000) / 100
	}

	resp.OK(c, gin.H{
		"today_income":         ov.TodayIncome,
		"yesterday_income":     ov.YesterdayIncome,
		"day_income_growth":    ov.TodayIncomeGrowth,
		"month_income":         ov.MonthIncome,
		"last_month_income":    ov.LastMonthIncome,
		"month_income_growth":  ov.MonthIncomeGrowth,
		"pending_tickets":      ov.OpenTickets,
		"pending_commission":   ov.CommissionPending,
		"month_new_users":      ov.MonthNewUsers,
		"last_month_new_users": lastMonthNewUsers,
		"user_growth":          userGrowth,
		"total_users":          ov.TotalUsers,
		"active_users":         activeUsers,
		"today_upload":         todayTraffic.U,
		"today_download":       todayTraffic.D,
		"month_upload":         monthTraffic.U,
		"month_download":       monthTraffic.D,
		"online_users":         ov.OnlineUsers,
		"pending_orders":       ov.PendingOrders,
	})
}

func (h *ConsoleCommerceHandler) MetricsOrders(c *gin.Context) {
	now := time.Now().UTC()
	endDate := now
	startDate := now.AddDate(0, 0, -29)

	if raw := strings.TrimSpace(c.Query("start_date")); raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			startDate = t
		}
	}
	if raw := strings.TrimSpace(c.Query("end_date")); raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			endDate = t
		}
	}

	chart, err := h.services.Stat.GetOrderChart(c.Request.Context(), startDate, endDate)
	if err != nil {
		writeErr(c, err)
		return
	}

	series := make([]gin.H, 0, len(chart.Points))
	for _, pt := range chart.Points {
		series = append(series, gin.H{
			"date":             pt.Date,
			"paid_total":       pt.PaidTotal,
			"paid_count":       pt.PaidCount,
			"commission_total": pt.CommissionTotal,
			"commission_count": pt.CommissionCount,
		})
	}

	var avgPaid int64
	if chart.PaidCount > 0 {
		avgPaid = chart.PaidTotal / chart.PaidCount
	}
	var commRate float64
	if chart.PaidTotal > 0 {
		commRate = math.Round((float64(chart.CommissionTotal)/float64(chart.PaidTotal))*10000) / 100
	}

	resp.OK(c, gin.H{
		"series": series,
		"summary": gin.H{
			"paid_total":       chart.PaidTotal,
			"paid_count":       chart.PaidCount,
			"avg_paid_amount":  avgPaid,
			"commission_total": chart.CommissionTotal,
			"commission_count": chart.CommissionCount,
			"commission_rate":  commRate,
		},
	})
}

func (h *ConsoleCommerceHandler) MetricsTrafficRank(c *gin.Context) {
	rankType := strings.ToLower(strings.TrimSpace(c.DefaultQuery("type", "node")))
	endTime := time.Now().Unix()
	startTime := endTime - 86400
	limit := 20

	if v, ok := parseOptionalInt64Query(c, "start_time"); ok && v != nil && *v > 0 {
		startTime = *v
	}
	if v, ok := parseOptionalInt64Query(c, "end_time"); ok && v != nil && *v > 0 {
		endTime = *v
	}
	if v, ok := parseOptionalIntQuery(c, "limit"); ok && v != nil && *v > 0 {
		limit = *v
	}

	var (
		items []service.TrafficRankItem
		err   error
	)
	if rankType == "user" {
		items, err = h.services.Stat.GetUserTrafficRank(c.Request.Context(), startTime, endTime, limit)
	} else {
		items, err = h.services.Stat.GetServerTrafficRank(c.Request.Context(), startTime, endTime, limit)
	}
	if err != nil {
		writeErr(c, err)
		return
	}

	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		out = append(out, gin.H{
			"id":             it.ID,
			"name":           it.Name,
			"total":          it.Total,
			"upload":         it.U,
			"download":       it.D,
			"previous_total": it.PrevTotal,
			"change_rate":    it.GrowthRate,
		})
	}
	resp.OK(c, out)
}

func (h *ConsoleCommerceHandler) MetricsUserTraffic(c *gin.Context) {
	page, perPage, all := parseAdminPageArgs(c, database.DefaultPerPage)
	userID, ok := parseOptionalInt64Query(c, "user_id")
	if !ok {
		return
	}
	rows, total, err := h.services.Stat.GetAdminUserTrafficLogs(c.Request.Context(), userID, page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{
			"record_at":   r.RecordAt,
			"u":           r.U,
			"d":           r.D,
			"server_rate": r.ServerRate,
			"total":       r.U + r.D,
		})
	}
	resp.Paginated(c, out, page, effectivePerPage(perPage, all, total), total)
}
