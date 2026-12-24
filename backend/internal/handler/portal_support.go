package handler

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// PortalSupportHandler serves authenticated user access, endpoints (w/ ETag/304),
// traffic usage logs, support cases, bulletins, and knowledge docs under {api}/me/*.
type PortalSupportHandler struct {
	cfg       *config.Config
	services  *service.Container
	serverSvc *nodesvc.ServerService
	deviceSvc *nodesvc.DeviceStateService
}

// NewPortalSupportHandler constructs a PortalSupportHandler.
func NewPortalSupportHandler(
	cfg *config.Config,
	services *service.Container,
	serverSvc *nodesvc.ServerService,
	deviceSvc *nodesvc.DeviceStateService,
) *PortalSupportHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &PortalSupportHandler{
		cfg:       cfg,
		services:  services,
		serverSvc: serverSvc,
		deviceSvc: deviceSvc,
	}
}

// RegisterRoutes mounts support/access endpoints under the authenticated {api}/me router group.
func (h *PortalSupportHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/access", h.GetAccess)
	rg.GET("/endpoints", h.GetEndpoints)
	rg.GET("/usage", h.GetUsage)

	rg.GET("/cases", h.ListCases)
	rg.POST("/cases", h.CreateCase)
	rg.GET("/cases/:id", h.GetCaseDetail)
	rg.POST("/cases/:id/messages", h.ReplyCase)
	rg.POST("/cases/:id/reply", h.ReplyCase)
	rg.POST("/cases/:id/close", h.CloseCase)

	rg.GET("/bulletins", h.ListBulletins)

	rg.GET("/docs", h.ListDocs)
	// Single-param dispatch avoids Gin static-vs-param collision between /docs/categories and /docs/:id.
	rg.GET("/docs/:id", h.DispatchDocByIDOrCategories)
}

// GetAccess serves GET {api}/me/access matching UserAccessDTO 1:1.
func (h *PortalSupportHandler) GetAccess(c *gin.Context) {
	ctx := c.Request.Context()
	user, err := h.services.User.GetByID(ctx, middleware.UserID(c))
	if err != nil {
		writeErr(c, err)
		return
	}

	var planDTO any
	if user.PlanID != nil && *user.PlanID > 0 {
		if p, err := h.services.Plan.GetDTOByID(ctx, *user.PlanID, false); err == nil && p != nil {
			planDTO = toWirePlanDTO(*p, false)
		}
	}

	var resetDay *int
	if days := h.services.TrafficReset.CalcNextResetDays(user, time.Now().UTC()); days > 0 {
		resetDay = &days
	}

	onlineCount := derefInt(user.OnlineCount)
	if h.deviceSvc != nil {
		if ips, err := h.deviceSvc.GetUserDevices(ctx, user.ID); err == nil && len(ips) > 0 {
			onlineCount = len(ips)
		}
	}

	availableProtocols := []string{}
	if h.serverSvc != nil {
		if endpoints, _, err := h.serverSvc.ListUserVisibleEndpoints(ctx, user); err == nil && len(endpoints) > 0 {
			seen := make(map[string]struct{})
			for _, ep := range endpoints {
				p := protocol.NormalizeProtocol(ep.Type)
				if p != "" {
					seen[p] = struct{}{}
				}
			}
			for p := range seen {
				availableProtocols = append(availableProtocols, p)
			}
			sort.Strings(availableProtocols)
		}
	}

	resp.OK(c, gin.H{
		"plan_id":             user.PlanID,
		"plan":                planDTO,
		"sub_token":           user.Token,
		"subscribe_url":       resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, user.Token),
		"uuid":                user.UUID,
		"u":                   user.U,
		"d":                   user.D,
		"transfer_enable":     user.TransferEnable,
		"expired_at":          user.ExpiredAt,
		"next_reset_at":       user.NextResetAt,
		"reset_day":           resetDay,
		"speed_limit":         user.SpeedLimit,
		"device_limit":        user.DeviceLimit,
		"online_count":        onlineCount,
		"available_protocols": availableProtocols,
	})
}

// GetEndpoints serves GET {api}/me/endpoints with ETag / If-None-Match 304 support.
func (h *PortalSupportHandler) GetEndpoints(c *gin.Context) {
	if h.serverSvc == nil {
		resp.OK(c, []any{})
		return
	}
	user := middleware.CurrentUser(c)
	endpoints, etag, err := h.serverSvc.ListUserVisibleEndpoints(c.Request.Context(), user)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	if etag != "" {
		c.Header("ETag", etag)
		if protocol.MatchesIfNoneMatch(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	out := make([]gin.H, 0, len(endpoints))
	for _, ep := range endpoints {
		tags := ep.Tags
		if tags == nil {
			tags = []string{}
		}
		out = append(out, gin.H{
			"id":            ep.ID,
			"type":          ep.Type,
			"version":       ep.Version,
			"name":          ep.Name,
			"rate":          ep.Rate,
			"tags":          tags,
			"is_online":     ep.IsOnline,
			"last_check_at": int64PtrOrNil(ep.LastCheckAt),
		})
	}
	resp.OK(c, out)
}

// GetUsage serves GET {api}/me/usage?days=30.
func (h *PortalSupportHandler) GetUsage(c *gin.Context) {
	days := 30
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			days = n
		}
	}
	rows, err := h.services.Stat.GetUserTrafficLogs(c.Request.Context(), middleware.UserID(c), days)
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
		})
	}
	resp.OK(c, out)
}

// ListCases serves GET {api}/me/cases.
func (h *PortalSupportHandler) ListCases(c *gin.Context) {
	status, ok := parseOptionalIntQuery(c, "status")
	if !ok {
		return
	}
	rows, err := h.services.Ticket.ListForUser(c.Request.Context(), middleware.UserID(c), status)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, t := range rows {
		out = append(out, gin.H{
			"id":           t.ID,
			"subject":      t.Subject,
			"level":        t.Level,
			"status":       t.Status,
			"reply_status": t.ReplyStatus,
			"created_at":   t.CreatedAt,
			"updated_at":   t.UpdatedAt,
		})
	}
	resp.OK(c, out)
}

// CreateCase serves POST {api}/me/cases.
func (h *PortalSupportHandler) CreateCase(c *gin.Context) {
	var body struct {
		Subject string `json:"subject"`
		Level   int    `json:"level"`
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid support case payload")
		return
	}
	t, err := h.services.Ticket.Create(c.Request.Context(), middleware.UserID(c), body.Subject, body.Level, body.Message)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"id":           t.ID,
		"subject":      t.Subject,
		"level":        t.Level,
		"status":       t.Status,
		"reply_status": t.ReplyStatus,
		"created_at":   t.CreatedAt,
		"updated_at":   t.UpdatedAt,
	})
}

// GetCaseDetail serves GET {api}/me/cases/:id.
func (h *PortalSupportHandler) GetCaseDetail(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid := middleware.UserID(c)
	detail, err := h.services.Ticket.GetDetail(c.Request.Context(), id, &uid)
	if err != nil {
		writeErr(c, err)
		return
	}
	msgs := make([]gin.H, 0, len(detail.Messages))
	for _, m := range detail.Messages {
		msgs = append(msgs, gin.H{
			"id":         m.ID,
			"is_mine":    m.IsMine,
			"message":    m.Message,
			"created_at": m.CreatedAt,
		})
	}
	resp.OK(c, gin.H{
		"id":           detail.ID,
		"subject":      detail.Subject,
		"level":        detail.Level,
		"status":       detail.Status,
		"reply_status": detail.ReplyStatus,
		"created_at":   detail.CreatedAt,
		"updated_at":   detail.UpdatedAt,
		"messages":     msgs,
	})
}

// ReplyCase serves POST {api}/me/cases/:id/messages (and /reply).
func (h *PortalSupportHandler) ReplyCase(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid reply payload")
		return
	}
	if err := h.services.Ticket.ReplyByUser(c.Request.Context(), middleware.UserID(c), id, body.Message); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"sent": true})
}

// CloseCase serves POST {api}/me/cases/:id/close.
func (h *PortalSupportHandler) CloseCase(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid := middleware.UserID(c)
	if err := h.services.Ticket.Close(c.Request.Context(), id, &uid); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"closed": true})
}

// ListBulletins serves GET {api}/me/bulletins.
func (h *PortalSupportHandler) ListBulletins(c *gin.Context) {
	page, perPage := parsePageArgs(c, 20)
	rows, total, err := h.services.Content.ListNotices(c.Request.Context(), true, page, perPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, n := range rows {
		tags := []string(n.Tags)
		if tags == nil {
			tags = []string{}
		}
		out = append(out, gin.H{
			"id":         n.ID,
			"title":      n.Title,
			"content":    n.Content,
			"img_url":    n.ImgURL,
			"tags":       tags,
			"created_at": n.CreatedAt,
		})
	}
	resp.Paginated(c, out, page, perPage, total)
}

// ListDocs serves GET {api}/me/docs?lang=&q=.
func (h *PortalSupportHandler) ListDocs(c *gin.Context) {
	lang := strings.TrimSpace(c.Query("lang"))
	q := strings.TrimSpace(c.Query("q"))
	groups, err := h.services.Content.ListKnowledgeForUser(c.Request.Context(), lang, q)
	if err != nil {
		writeErr(c, err)
		return
	}
	if groups == nil {
		groups = []service.KnowledgeCategoryGroup{}
	}
	resp.OK(c, gin.H{"categories": groups})
}

// DispatchDocByIDOrCategories routes GET {api}/me/docs/categories vs GET {api}/me/docs/:id.
func (h *PortalSupportHandler) DispatchDocByIDOrCategories(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "categories" {
		cats, err := h.services.Content.GetCategories(c.Request.Context(), strings.TrimSpace(c.Query("lang")), true)
		if err != nil {
			writeErr(c, err)
			return
		}
		if cats == nil {
			cats = []string{}
		}
		resp.OK(c, cats)
		return
	}

	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid document id")
		return
	}
	doc, err := h.services.Content.GetKnowledgeDetailForUser(c.Request.Context(), id, middleware.CurrentUser(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"id":         doc.ID,
		"category":   doc.Category,
		"title":      doc.Title,
		"body":       doc.Body,
		"updated_at": doc.UpdatedAt,
	})
}
