package handler

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/migrate"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/payment"
	"yabox/internal/protocol"
	"yabox/internal/scheduler"
	"yabox/internal/service"
	"yabox/internal/stealth"
	"yabox/pkg/resp"
)

// ConsoleSystemHandler serves Operator Console settings, mail/subscribe templates,
// payment gateways, extensions, appearance/branding, system ops/queues/audit logs,
// and the Legacy v2_* Panel Migration Wizard under {api}{console}/*.
type ConsoleSystemHandler struct {
	cfg           *config.Config
	db            *gorm.DB
	services      *service.Container
	serverSvc     *nodesvc.ServerService
	syncSvc       *nodesvc.NodeSyncService
	templateStore *protocol.TemplateStore
	workers       *scheduler.WorkerPool
	sched         *scheduler.Scheduler
	inspector     *migrate.Inspector
	importer      *migrate.Importer
	favicon       *stealth.FaviconHandler
	startedAt     time.Time
	bridgeMu      sync.Mutex
}

// NewConsoleSystemHandler constructs a ConsoleSystemHandler.
func NewConsoleSystemHandler(
	cfg *config.Config,
	db *gorm.DB,
	services *service.Container,
	serverSvc *nodesvc.ServerService,
	syncSvc *nodesvc.NodeSyncService,
	templateStore *protocol.TemplateStore,
	workers *scheduler.WorkerPool,
	sched *scheduler.Scheduler,
	inspector *migrate.Inspector,
	importer *migrate.Importer,
) *ConsoleSystemHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if inspector == nil {
		inspector = migrate.NewInspector()
	}
	if importer == nil {
		importer = migrate.NewImporter()
	}
	if templateStore == nil {
		templateStore = protocol.NewTemplateStore(db, services.Cache)
	}
	return &ConsoleSystemHandler{
		cfg:           cfg,
		db:            db,
		services:      services,
		serverSvc:     serverSvc,
		syncSvc:       syncSvc,
		templateStore: templateStore,
		workers:       workers,
		sched:         sched,
		inspector:     inspector,
		importer:      importer,
		favicon:       stealth.NewFaviconHandler(cfg),
		startedAt:     time.Now(),
	}
}

// SetFaviconHandler attaches the shared live FaviconHandler so appearance updates hot-reload immediately.
func (h *ConsoleSystemHandler) SetFaviconHandler(f *stealth.FaviconHandler) {
	if h == nil || f == nil {
		return
	}
	h.favicon = f
}

// RegisterRoutes mounts system, settings, templates, gateways, extensions, appearance, ops, and migration routes.
func (h *ConsoleSystemHandler) RegisterRoutes(rg *gin.RouterGroup) {
	// System Ops
	rg.GET("/ops/status", h.OpsStatus)
	rg.GET("/ops/queues", h.OpsQueues)
	rg.GET("/ops/failed-jobs", h.OpsFailedJobs)
	rg.GET("/ops/audit-logs", h.OpsAuditLogs)
	rg.POST("/ops/cache/clear", h.OpsClearCache)
	rg.POST("/ops/stats/rollup", h.OpsStatRollup)
	rg.POST("/ops/stat/rollup", h.OpsStatRollup)

	// Settings
	rg.GET("/settings", h.GetSettings)
	rg.GET("/settings/:group", h.GetSettingsByGroup)
	rg.PUT("/settings", h.SaveSettings)
	rg.PUT("/settings/:group", h.SaveSettings)
	rg.POST("/settings/test-mail", h.SendTestMail)
	rg.POST("/settings/tg-webhook", h.SetTelegramWebhook)
	rg.POST("/tg/webhook", h.SetTelegramWebhook)

	// Mail Templates (dispatched without static-vs-param collisions)
	rg.GET("/mail-templates", h.ListMailTemplates)
	rg.GET("/mail-templates/:name", h.GetMailTemplateOrThemes)
	rg.PUT("/mail-templates/:name", h.SaveMailTemplate)
	rg.POST("/mail-templates/:name", h.PostMailTemplateTestAlias)
	rg.POST("/mail-templates/:name/:action", h.PostMailTemplateAction)

	// Subscribe Templates
	rg.GET("/sub-templates", h.ListSubTemplates)
	rg.PUT("/sub-templates/:name", h.SaveSubTemplate)

	// Payment Gateways
	rg.GET("/gateways", h.ListGateways)
	rg.GET("/gateways/drivers", h.ListGatewayDrivers)
	rg.GET("/gateways/drivers/:driver/schema", h.GetGatewayDriverSchema)
	rg.POST("/gateways", h.CreateGateway)
	rg.PUT("/gateways/:id", h.PutGatewayOrReorder)
	rg.PATCH("/gateways/:id/toggle", h.ToggleGateway)
	rg.DELETE("/gateways/:id", h.DeleteGateway)

	// Extensions / Plugins
	rg.GET("/extensions", h.ListExtensions)
	rg.GET("/extensions/:code", h.GetExtensionOrTypes)
	rg.GET("/extensions/:code/config", h.GetExtensionConfig)
	rg.PUT("/extensions/:code/config", h.SaveExtensionConfig)
	rg.POST("/extensions/:code/:action", h.PostExtensionAction)

	// Appearance & Branding
	rg.GET("/appearance", h.GetAppearance)
	rg.PUT("/appearance", h.SaveAppearance)
	rg.PUT("/appearance/branding", h.SaveAppearance)
	rg.POST("/appearance/favicon", h.UpdateFavicon)

	// Migration Wizard (Mode A/B/C + Bridge Telemetry + Fleet Configs)
	rg.POST("/migration/inspect", h.MigrationInspect)
	rg.POST("/migration/import", h.MigrationImport)
	rg.POST("/migration/archive-import", h.MigrationImport)
	rg.GET("/migration/export", h.MigrationExport)
	rg.GET("/migration/fleet-configs", h.MigrationFleetConfigs)
	rg.GET("/migration/node-configs", h.MigrationFleetConfigs)
	rg.GET("/migration/bridge-status", h.MigrationBridgeStatus)
	rg.GET("/migration/bridge", h.MigrationBridgeStatus)
	rg.PUT("/migration/bridge-config", h.MigrationUpdateBridge)
	rg.PUT("/migration/bridge", h.MigrationUpdateBridge)
}

// --- System Ops ---

func (h *ConsoleSystemHandler) OpsStatus(c *gin.Context) {
	ctx := c.Request.Context()
	schedHealthy := true
	var lastCronAt *int64
	if h.sched != nil {
		st := h.sched.Status(ctx)
		schedHealthy = st.Healthy
		if st.LastHeartbeat > 0 {
			hb := st.LastHeartbeat
			lastCronAt = &hb
		}
	}
	wsConns := 0
	if h.syncSvc != nil {
		wsConns = h.syncSvc.Stats().ActiveConnections
	}
	resp.OK(c, gin.H{
		"uptime_sec":        int64(time.Since(h.startedAt).Seconds()),
		"scheduler_healthy": schedHealthy,
		"last_cron_at":      lastCronAt,
		"db_driver":         database.Dialect(h.db),
		"cache_driver":      h.cfg.Cache.Driver,
		"ws_connections":    wsConns,
		"go_version":        runtime.Version(),
	})
}

func (h *ConsoleSystemHandler) OpsQueues(c *gin.Context) {
	status := "normal"
	var (
		totalWorkers  int
		activeWorkers int64
		recentJobs    int64
		failed7d      int64
		longestQueue  string
		maxDepth      int
		pools         []scheduler.PoolStats
	)

	if h.workers != nil {
		pools = h.workers.QueueStats()
		for _, p := range pools {
			totalWorkers += p.Workers
			activeWorkers += p.Active
			recentJobs += p.Processed
			failed7d += p.Failed
			if p.Depth > maxDepth {
				maxDepth = p.Depth
				longestQueue = p.Name
			}
		}
		if maxDepth > 500 || failed7d > 50 {
			status = "degraded"
		}
	}

	uptimeMin := time.Since(h.startedAt).Minutes()
	if uptimeMin < 1 {
		uptimeMin = 1
	}
	jpm := int64(float64(recentJobs) / uptimeMin)

	resp.OK(c, gin.H{
		"status":            status,
		"wait_seconds":      maxDepth,
		"recent_jobs":       recentJobs,
		"jobs_per_minute":   jpm,
		"failed_jobs_7d":    failed7d,
		"longest_queue":     longestQueue,
		"longest_queue_sec": maxDepth,
		"active_workers":    activeWorkers,
		"total_workers":     totalWorkers,
		"pools":             pools,
	})
}

func (h *ConsoleSystemHandler) OpsFailedJobs(c *gin.Context) {
	page, perPage, showAll := parseAdminPageArgs(c, 20)
	var all []scheduler.FailedJob
	if h.workers != nil {
		all = h.workers.FailedJobs(200)
	}
	total := int64(len(all))
	start := (page - 1) * perPage
	if start > len(all) {
		start = len(all)
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}

	out := make([]gin.H, 0, end-start)
	for _, f := range all[start:end] {
		out = append(out, gin.H{
			"id":         f.ID,
			"queue":      f.Queue,
			"connection": "goroutine",
			"job_name":   f.Queue,
			"exception":  f.Error,
			"payload":    f.Payload,
			"failed_at":  f.FailedAt,
		})
	}
	resp.Paginated(c, out, page, effectivePerPage(perPage, showAll, total), total)
}

func (h *ConsoleSystemHandler) OpsAuditLogs(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	page, perPage, showAll := parseAdminPageArgs(c, 20)
	qStr := strings.TrimSpace(c.Query("q"))
	ctx := c.Request.Context()

	q := h.db.WithContext(ctx).Model(&model.AdminAuditLog{})
	if qStr != "" {
		like := "%" + strings.ToLower(qStr) + "%"
		q = q.Where("LOWER(uri) LIKE ? OR LOWER(action) LIKE ? OR LOWER(method) LIKE ?", like, like, like)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		writeErr(c, err)
		return
	}
	var rows []model.AdminAuditLog
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		writeErr(c, err)
		return
	}

	adminEmails := map[int64]string{}
	if len(rows) > 0 {
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.AdminID)
		}
		forEachIDChunk(ids, 500, func(chunk []int64) {
			var admins []struct {
				ID    int64
				Email string
			}
			_ = h.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", chunk).Scan(&admins).Error
			for _, a := range admins {
				adminEmails[a.ID] = a.Email
			}
		})
	}

	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		summary := r.Action
		if r.RequestData != nil && *r.RequestData != "" {
			summary = r.Action + ": " + *r.RequestData
		}
		out = append(out, gin.H{
			"id":          r.ID,
			"admin_id":    r.AdminID,
			"admin_email": adminEmails[r.AdminID],
			"method":      r.Method,
			"path":        r.URI,
			"status_code": 200,
			"ip":          derefString(r.IP),
			"summary":     emptyStrNil(summary),
			"created_at":  r.CreatedAt,
		})
	}
	resp.Paginated(c, out, page, effectivePerPage(perPage, showAll, total), total)
}

func (h *ConsoleSystemHandler) OpsClearCache(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	h.services.Setting.Invalidate(c.Request.Context())
	resp.OK(c, gin.H{"cleared": true})
}

func (h *ConsoleSystemHandler) OpsStatRollup(c *gin.Context) {
	ctx := c.Request.Context()
	if h.sched != nil {
		if err := h.sched.TriggerStatRollup(ctx); err != nil {
			writeErr(c, err)
			return
		}
	} else {
		now := time.Now().UTC()
		_, _ = h.services.Stat.RollupDailyStats(ctx, now.AddDate(0, 0, -1))
		if _, err := h.services.Stat.RollupDailyStats(ctx, now); err != nil {
			writeErr(c, err)
			return
		}
	}
	resp.OK(c, gin.H{"triggered": true})
}

// --- Settings ---

func (h *ConsoleSystemHandler) GetSettings(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	ctx := c.Request.Context()
	if group := strings.TrimSpace(c.Query("group")); group != "" {
		data, err := h.services.Setting.GetGroup(ctx, group, true)
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, data)
		return
	}

	// Frontend SettingsPage.tsx calls getSettings() with no group and expects a flat SystemSettingsMap.
	grouped, err := h.services.Setting.GetAllGrouped(ctx, true)
	if err != nil {
		writeErr(c, err)
		return
	}
	flat := make(map[string]any)
	for _, section := range grouped {
		for k, v := range section {
			flat[k] = v
		}
	}
	resp.OK(c, flat)
}

func (h *ConsoleSystemHandler) GetSettingsByGroup(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	group := strings.TrimSpace(c.Param("group"))
	data, err := h.services.Setting.GetGroup(c.Request.Context(), group, true)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, data)
}

func (h *ConsoleSystemHandler) SaveSettings(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body map[string]any
	if !bindJSON(c, &body, "Invalid settings payload") {
		return
	}
	if err := h.services.Setting.SaveBatch(c.Request.Context(), body); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"saved": true})
}

func (h *ConsoleSystemHandler) SendTestMail(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body struct {
		To string `json:"to"`
	}
	_ = c.ShouldBindJSON(&body)
	to := strings.TrimSpace(body.To)
	if to == "" {
		if u := middleware.CurrentUser(c); u != nil {
			to = u.Email
		}
	}
	res, err := h.services.MailTemplate.SendTestMail(c.Request.Context(), to, service.MailTemplateNotify)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, res)
}

func (h *ConsoleSystemHandler) SetTelegramWebhook(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body struct {
		WebhookURL string `json:"webhook_url"`
	}
	_ = c.ShouldBindJSON(&body)
	ctx := c.Request.Context()
	baseURL := strings.TrimSpace(body.WebhookURL)
	if baseURL == "" {
		baseURL = resolvePanelOrigin(ctx, h.services.Setting, c)
	}
	hookURL, err := h.services.Telegram.SetWebhook(ctx, baseURL)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"ok":               true,
		"webhook_url":      hookURL,
		"webhook_base_url": baseURL,
	})
}

// --- Mail Templates ---

func (h *ConsoleSystemHandler) ListMailTemplates(c *gin.Context) {
	items, err := h.services.MailTemplate.ListTemplates(c.Request.Context())
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		out = append(out, gin.H{
			"name":       it.Name,
			"label":      it.Label,
			"customized": it.Customized,
			"updated_at": int64PtrOrNil(it.UpdatedAt),
		})
	}
	resp.OK(c, out)
}

func (h *ConsoleSystemHandler) GetMailTemplateOrThemes(c *gin.Context) {
	name := strings.TrimSpace(c.Param("name"))
	if name == "themes" {
		resp.OK(c, []string{"default", "classic"})
		return
	}
	tpl, err := h.services.MailTemplate.GetTemplate(c.Request.Context(), name)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatMailTemplateDetail(*tpl))
}

func (h *ConsoleSystemHandler) SaveMailTemplate(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	var body struct {
		Subject string `json:"subject"`
		Content string `json:"content"`
	}
	if !bindJSON(c, &body, "Invalid mail template payload") {
		return
	}
	if err := h.services.MailTemplate.SaveTemplate(c.Request.Context(), name, body.Subject, body.Content); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"saved": true})
}

func (h *ConsoleSystemHandler) PostMailTemplateTestAlias(c *gin.Context) {
	if strings.TrimSpace(c.Param("name")) != "test" {
		resp.NotFound(c, "Endpoint not found")
		return
	}
	var body struct {
		Name string `json:"name"`
		To   string `json:"to"`
	}
	_ = c.ShouldBindJSON(&body)
	to := strings.TrimSpace(body.To)
	if to == "" {
		if u := middleware.CurrentUser(c); u != nil {
			to = u.Email
		}
	}
	res, err := h.services.MailTemplate.SendTestMail(c.Request.Context(), to, body.Name)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, res)
}

func (h *ConsoleSystemHandler) PostMailTemplateAction(c *gin.Context) {
	name := strings.TrimSpace(c.Param("name"))
	action := strings.TrimSpace(c.Param("action"))
	ctx := c.Request.Context()

	switch action {
	case "reset":
		if err := h.services.MailTemplate.ResetTemplate(ctx, name); err != nil {
			writeErr(c, err)
			return
		}
		tpl, err := h.services.MailTemplate.GetTemplate(ctx, name)
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, formatMailTemplateDetail(*tpl))

	case "test":
		var body struct {
			To string `json:"to"`
		}
		_ = c.ShouldBindJSON(&body)
		to := strings.TrimSpace(body.To)
		if to == "" {
			if u := middleware.CurrentUser(c); u != nil {
				to = u.Email
			}
		}
		res, err := h.services.MailTemplate.SendTestMail(ctx, to, name)
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, res)

	default:
		resp.NotFound(c, "Unknown mail template action")
	}
}

func formatMailTemplateDetail(t service.MailTemplateDTO) gin.H {
	return gin.H{
		"name":          t.Name,
		"label":         t.Label,
		"customized":    t.Customized,
		"required_vars": t.RequiredVars,
		"optional_vars": t.OptionalVars,
		"subject":       t.Subject,
		"content":       t.Content,
		"updated_at":    int64PtrOrNil(t.UpdatedAt),
	}
}

// --- Subscribe Templates ---

func (h *ConsoleSystemHandler) ListSubTemplates(c *gin.Context) {
	ctx := c.Request.Context()
	var rows []model.SubscribeTemplate
	_ = h.db.WithContext(ctx).Find(&rows).Error
	rowMap := map[string]model.SubscribeTemplate{}
	for _, r := range rows {
		rowMap[strings.ToLower(r.Name)] = r
	}

	clients := []string{"singbox", "clash", "clashmeta", "stash", "surge", "surfboard"}
	out := make([]gin.H, 0, len(clients))
	for _, cl := range clients {
		content := ""
		var updatedAt *int64
		if r, ok := rowMap[cl]; ok {
			if r.Content != nil {
				content = *r.Content
			}
			if r.UpdatedAt != nil && !r.UpdatedAt.IsZero() {
				ts := r.UpdatedAt.Unix()
				updatedAt = &ts
			}
		}
		if strings.TrimSpace(content) == "" {
			content = h.templateStore.GetTemplate(ctx, cl)
		}
		out = append(out, gin.H{
			"client":     cl,
			"content":    content,
			"updated_at": updatedAt,
		})
	}
	resp.OK(c, out)
}

func (h *ConsoleSystemHandler) SaveSubTemplate(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	var body struct {
		Content string `json:"content"`
	}
	if !bindJSON(c, &body, "Invalid subscribe template payload") {
		return
	}
	ctx := c.Request.Context()
	if err := h.services.Setting.SaveSubscribeTemplate(ctx, name, body.Content); err != nil {
		writeErr(c, err)
		return
	}
	_ = h.templateStore.SaveTemplate(ctx, name, body.Content)
	resp.OK(c, gin.H{"saved": true})
}

// --- Payment Gateways ---

func (h *ConsoleSystemHandler) ListGateways(c *gin.Context) {
	ctx := c.Request.Context()
	baseURL := resolvePanelOrigin(ctx, h.services.Setting, c)
	forceHTTPS := h.services.Setting.GetBool(ctx, "force_https", false)
	items, err := h.services.Payment.ListAdmin(ctx, baseURL, h.cfg.Routes.HookPrefix)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]wireConsoleGatewayDTO, 0, len(items))
	for _, g := range items {
		if forceHTTPS {
			g.NotifyURL = service.UpgradeURLToHTTPS(g.NotifyURL)
		}
		out = append(out, toWireConsoleGatewayDTO(g))
	}
	resp.OK(c, out)
}

func (h *ConsoleSystemHandler) ListGatewayDrivers(c *gin.Context) {
	infos := h.services.PaymentRegistry.List()
	codes := make([]string, 0, len(infos))
	for _, info := range infos {
		codes = append(codes, info.Code)
	}
	resp.OK(c, codes)
}

func (h *ConsoleSystemHandler) GetGatewayDriverSchema(c *gin.Context) {
	driverCode := strings.TrimSpace(c.Param("driver"))
	drv, ok := h.services.PaymentRegistry.Get(driverCode)
	if !ok {
		resp.NotFound(c, "Payment driver not found")
		return
	}
	schema := drv.ConfigSchema()
	out := make([]gin.H, 0, len(schema))
	for _, f := range schema {
		entry := gin.H{
			"key":         f.Key,
			"label":       f.Label,
			"type":        f.Type,
			"description": f.Description,
			"required":    f.Required,
		}
		if f.Placeholder != "" {
			entry["placeholder"] = f.Placeholder
		}
		if f.Default != "" {
			entry["default"] = f.Default
		}
		if len(f.Options) > 0 {
			opts := make([]gin.H, 0, len(f.Options))
			for _, o := range f.Options {
				label := o.Label
				if label == "" {
					label = o.Value
				}
				opts = append(opts, gin.H{"label": label, "value": o.Value})
			}
			entry["options"] = opts
		}
		out = append(out, entry)
	}
	resp.OK(c, out)
}

func (h *ConsoleSystemHandler) CreateGateway(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body payment.SaveGatewayInput
	if !bindJSON(c, &body, "Invalid gateway payload") {
		return
	}
	body.ID = nil
	ctx := c.Request.Context()
	p, err := h.services.Payment.Save(ctx, body)
	if err != nil {
		writeErr(c, err)
		return
	}
	baseURL := resolvePanelOrigin(ctx, h.services.Setting, c)
	notifyURL := payment.BuildNotifyURL(p, baseURL, h.cfg.Routes.HookPrefix)
	if h.services.Setting.GetBool(ctx, "force_https", false) {
		notifyURL = service.UpgradeURLToHTTPS(notifyURL)
	}
	resp.OK(c, toWireConsoleGatewayDTO(payment.GatewayAdminDTO{
		ID:                 p.ID,
		UUID:               p.UUID,
		Name:               p.Name,
		Driver:             p.Payment,
		Icon:               p.Icon,
		Config:             map[string]any(p.Config),
		NotifyDomain:       p.NotifyDomain,
		NotifyURL:          notifyURL,
		HandlingFeeFixed:   p.HandlingFeeFixed,
		HandlingFeePercent: p.HandlingFeePercent,
		Enable:             p.Enable,
		Sort:               p.Sort,
		CreatedAt:          p.CreatedAt,
		UpdatedAt:          p.UpdatedAt,
	}))
}

func (h *ConsoleSystemHandler) PutGatewayOrReorder(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	param := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()
	if param == "reorder" {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if !bindJSON(c, &body, "Invalid reorder payload") {
			return
		}
		if err := h.services.Payment.Reorder(ctx, body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reordered": true})
		return
	}

	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid gateway id")
		return
	}
	var body payment.SaveGatewayInput
	if !bindJSON(c, &body, "Invalid gateway payload") {
		return
	}
	body.ID = &id
	p, err := h.services.Payment.Save(ctx, body)
	if err != nil {
		writeErr(c, err)
		return
	}
	baseURL := resolvePanelOrigin(ctx, h.services.Setting, c)
	notifyURL := payment.BuildNotifyURL(p, baseURL, h.cfg.Routes.HookPrefix)
	if h.services.Setting.GetBool(ctx, "force_https", false) {
		notifyURL = service.UpgradeURLToHTTPS(notifyURL)
	}
	resp.OK(c, toWireConsoleGatewayDTO(payment.GatewayAdminDTO{
		ID:                 p.ID,
		UUID:               p.UUID,
		Name:               p.Name,
		Driver:             p.Payment,
		Icon:               p.Icon,
		Config:             map[string]any(p.Config),
		NotifyDomain:       p.NotifyDomain,
		NotifyURL:          notifyURL,
		HandlingFeeFixed:   p.HandlingFeeFixed,
		HandlingFeePercent: p.HandlingFeePercent,
		Enable:             p.Enable,
		Sort:               p.Sort,
		CreatedAt:          p.CreatedAt,
		UpdatedAt:          p.UpdatedAt,
	}))
}

func (h *ConsoleSystemHandler) ToggleGateway(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	next, err := h.services.Payment.Toggle(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"enable": next})
}

func (h *ConsoleSystemHandler) DeleteGateway(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.Payment.Delete(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

// --- Extensions ---

func (h *ConsoleSystemHandler) ListExtensions(c *gin.Context) {
	pluginType := strings.TrimSpace(c.Query("type"))
	status := strings.ToLower(strings.TrimSpace(c.Query("status")))
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))

	items, err := h.services.PluginExt.List(c.Request.Context(), pluginType)
	if err != nil {
		writeErr(c, err)
		return
	}

	out := make([]gin.H, 0, len(items))
	for _, p := range items {
		if status == "enabled" && !p.IsEnabled {
			continue
		}
		if status == "disabled" && p.IsEnabled {
			continue
		}
		if status == "installed" && !p.Installed {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(p.Name), q) &&
			!strings.Contains(strings.ToLower(p.Code), q) &&
			!strings.Contains(strings.ToLower(p.Description), q) {
			continue
		}
		out = append(out, formatExtensionDTO(p))
	}
	resp.OK(c, out)
}

func (h *ConsoleSystemHandler) GetExtensionOrTypes(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	if code == "types" {
		raw := h.services.PluginExt.ListTypes()
		out := make([]gin.H, 0, len(raw))
		for _, item := range raw {
			out = append(out, gin.H{
				"key":   item["value"],
				"label": item["label"],
			})
		}
		resp.OK(c, out)
		return
	}
	dto, err := h.services.PluginExt.GetConfig(c.Request.Context(), code)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatExtensionDTO(*dto))
}

func (h *ConsoleSystemHandler) GetExtensionConfig(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	dto, err := h.services.PluginExt.GetConfig(c.Request.Context(), code)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"schema": formatExtensionSchema(dto.ConfigSchema),
		"config": dto.Config,
	})
}

func (h *ConsoleSystemHandler) SaveExtensionConfig(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	var body struct {
		Config map[string]any `json:"config"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid extension config payload")
		return
	}
	if err := h.services.PluginExt.SaveConfig(c.Request.Context(), code, body.Config); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"saved": true})
}

func (h *ConsoleSystemHandler) PostExtensionAction(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	action := strings.ToLower(strings.TrimSpace(c.Param("action")))
	ctx := c.Request.Context()

	var err error
	switch action {
	case "install":
		err = h.services.PluginExt.Install(ctx, code)
	case "uninstall":
		err = h.services.PluginExt.Uninstall(ctx, code)
	case "enable":
		err = h.services.PluginExt.SetEnabled(ctx, code, true)
	case "disable":
		err = h.services.PluginExt.SetEnabled(ctx, code, false)
	default:
		resp.NotFound(c, "Unknown extension action")
		return
	}
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"ok": true})
}

func formatExtensionSchema(fields []payment.ConfigField) []gin.H {
	out := make([]gin.H, 0, len(fields))
	for _, f := range fields {
		t := "string"
		switch f.Type {
		case "textarea":
			t = "text"
		case "select":
			t = "select"
		case "boolean":
			t = "boolean"
		case "number":
			t = "number"
		}
		entry := gin.H{
			"key":         f.Key,
			"label":       f.Label,
			"type":        t,
			"description": f.Description,
			"default":     f.Default,
		}
		if len(f.Options) > 0 {
			opts := make([]gin.H, 0, len(f.Options))
			for _, o := range f.Options {
				label := o.Label
				if label == "" {
					label = o.Value
				}
				opts = append(opts, gin.H{"label": label, "value": o.Value})
			}
			entry["options"] = opts
		}
		out = append(out, entry)
	}
	return out
}

func formatExtensionDTO(p service.PluginDTO) gin.H {
	return gin.H{
		"code":           p.Code,
		"name":           p.Name,
		"version":        p.Version,
		"author":         "Core",
		"type":           p.Type,
		"description":    p.Description,
		"installed":      p.Installed,
		"enabled":        p.IsEnabled,
		"is_protected":   p.Protected,
		"can_be_deleted": !p.Protected,
		"need_upgrade":   false,
		"readme":         emptyStrNil(p.Docs),
		"config_schema":  formatExtensionSchema(p.ConfigSchema),
		"config":         p.Config,
	}
}

// --- Appearance ---

func (h *ConsoleSystemHandler) liveFavicon() *stealth.FaviconHandler {
	if h.favicon == nil {
		h.favicon = stealth.NewFaviconHandler(h.cfg)
	}
	return h.favicon
}

func formatFaviconStateResponse(st stealth.FaviconState) gin.H {
	return gin.H{
		"mode":            st.Mode,
		"favicon_mode":    st.Mode,
		"seed_set":        st.SeedSet,
		"version":         st.Version,
		"favicon_version": st.Version,
		"etag":            st.ETag,
		"content_type":    st.ContentType,
		"icon_hash":       st.IconHash,
		"favicon_url":     st.FaviconURL,
		"ico_url":         st.ICOURL,
	}
}

func (h *ConsoleSystemHandler) buildAppearanceDTO(c *gin.Context) gin.H {
	ctx := c.Request.Context()
	st := h.services.Setting
	mode := strings.ToLower(strings.TrimSpace(st.GetString(ctx, "frontend_default_theme", "system")))
	if mode != "light" && mode != "dark" && mode != "system" {
		mode = "system"
	}
	favState := h.liveFavicon().State()
	return gin.H{
		"brand_title":          st.EffectiveBrandName(ctx),
		"brand_tagline":        st.GetString(ctx, "app_description", ""),
		"logo_url":             emptyStrNil(st.GetString(ctx, "logo", "")),
		"primary_color":        emptyStrNil(st.GetString(ctx, "frontend_primary_color", "#2563eb")),
		"default_theme":        mode,
		"background_url":       emptyStrNil(st.GetString(ctx, "frontend_background_url", "")),
		"custom_css":           emptyStrNil(st.GetString(ctx, "frontend_custom_css", "")),
		"favicon_mode":         favState.Mode,
		"favicon_version":      favState.Version,
		"favicon_etag":         favState.ETag,
		"favicon_content_type": favState.ContentType,
		"favicon_hash":         favState.IconHash,
		"favicon_url":          favState.FaviconURL,
		"favicon_ico_url":      favState.ICOURL,
	}
}

func (h *ConsoleSystemHandler) GetAppearance(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	resp.OK(c, h.buildAppearanceDTO(c))
}

func (h *ConsoleSystemHandler) SaveAppearance(c *gin.Context) {
	var body struct {
		BrandTitle    *string `json:"brand_title"`
		BrandTagline  *string `json:"brand_tagline"`
		LogoURL       *string `json:"logo_url"`
		PrimaryColor  *string `json:"primary_color"`
		DefaultTheme  *string `json:"default_theme"`
		BackgroundURL *string `json:"background_url"`
		CustomCSS     *string `json:"custom_css"`
		FaviconMode   *string `json:"favicon_mode"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid appearance payload")
		return
	}
	ctx := c.Request.Context()
	updates := map[string]any{}
	if body.BrandTitle != nil {
		updates["app_name"] = strings.TrimSpace(*body.BrandTitle)
		updates["stealth_brand_title"] = strings.TrimSpace(*body.BrandTitle)
	}
	if body.BrandTagline != nil {
		updates["app_description"] = *body.BrandTagline
	}
	if body.LogoURL != nil {
		updates["logo"] = *body.LogoURL
	}
	if body.PrimaryColor != nil {
		updates["frontend_primary_color"] = *body.PrimaryColor
	}
	if body.DefaultTheme != nil {
		updates["frontend_default_theme"] = *body.DefaultTheme
	}
	if body.BackgroundURL != nil {
		updates["frontend_background_url"] = *body.BackgroundURL
	}
	if body.CustomCSS != nil {
		updates["frontend_custom_css"] = *body.CustomCSS
	}
	resetToGenerated := false
	if body.FaviconMode != nil {
		reqMode := strings.ToLower(strings.TrimSpace(*body.FaviconMode))
		switch reqMode {
		case stealth.FaviconModeGenerated, "seeded":
			updates[stealth.SettingKeyFaviconMode] = stealth.FaviconModeGenerated
			if h.liveFavicon().State().Mode == stealth.FaviconModeCustom {
				resetToGenerated = true
			}
		case stealth.FaviconModeCustom:
			if h.liveFavicon().State().Mode == stealth.FaviconModeCustom {
				updates[stealth.SettingKeyFaviconMode] = stealth.FaviconModeCustom
			}
		}
	}
	if err := h.services.Setting.SaveBatch(ctx, updates); err != nil {
		writeErr(c, err)
		return
	}
	if resetToGenerated {
		savedSeed := strings.TrimSpace(h.services.Setting.GetString(ctx, stealth.SettingKeyFaviconSeed, ""))
		h.liveFavicon().ResetToGenerated(savedSeed)
	}
	c.Header("Cache-Control", "no-store")
	resp.OK(c, h.buildAppearanceDTO(c))
}

func (h *ConsoleSystemHandler) UpdateFavicon(c *gin.Context) {
	ctx := c.Request.Context()
	fav := h.liveFavicon()
	ct := strings.ToLower(c.GetHeader("Content-Type"))

	// 1. Multipart file upload (.svg, .png, .ico <= 512KB)
	if strings.Contains(ct, "multipart/form-data") {
		fh, err := c.FormFile("favicon")
		if err != nil {
			fh, err = c.FormFile("file")
		}
		if err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Favicon file is required (field 'favicon')")
			return
		}
		if fh.Size > stealth.MaxCustomFaviconBytes {
			resp.BadRequest(c, resp.CodeInvalidInput, "Favicon file exceeds 512KB limit")
			return
		}
		f, err := fh.Open()
		if err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Unable to read uploaded favicon file")
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(f, stealth.MaxCustomFaviconBytes+1))
		_ = f.Close()
		if readErr != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Failed to read uploaded favicon file")
			return
		}
		if len(data) > stealth.MaxCustomFaviconBytes {
			resp.BadRequest(c, resp.CodeInvalidInput, "Favicon file exceeds 512KB limit")
			return
		}

		mimeHint := strings.TrimSpace(fh.Header.Get("Content-Type"))
		if mimeHint == "" || strings.EqualFold(mimeHint, "application/octet-stream") {
			if extMIME := stealth.MimeFromExtension(filepath.Ext(fh.Filename)); extMIME != "" {
				mimeHint = extMIME
			}
		}

		normalizedMIME, valErr := stealth.ValidateCustomFavicon(data, mimeHint)
		if valErr != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, valErr.Error())
			return
		}

		if err := h.services.Setting.SaveBatch(ctx, map[string]any{
			stealth.SettingKeyFaviconMode: stealth.FaviconModeCustom,
			stealth.SettingKeyFaviconData: base64.StdEncoding.EncodeToString(data),
			stealth.SettingKeyFaviconMIME: normalizedMIME,
		}); err != nil {
			writeErr(c, err)
			return
		}
		if err := fav.SetCustom(data, normalizedMIME); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
			return
		}

		c.Header("Cache-Control", "no-store")
		resp.OK(c, formatFaviconStateResponse(fav.State()))
		return
	}

	// 2. JSON payload: regenerate seed, reset to generated, or base64 custom upload
	var body struct {
		Action      string `json:"action"`
		Mode        string `json:"mode"`
		Seed        string `json:"seed"`
		Regenerate  bool   `json:"regenerate"`
		Data        string `json:"data"`
		MIME        string `json:"mime"`
		MIMEType    string `json:"mime_type"`
		ContentType string `json:"content_type"`
		Filename    string `json:"filename"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		var synErr *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &synErr) || errors.As(err, &typeErr) || strings.TrimSpace(err.Error()) != "" {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid favicon payload")
			return
		}
	}

	action := strings.ToLower(strings.TrimSpace(body.Action))
	mode := strings.ToLower(strings.TrimSpace(body.Mode))

	// 2a. JSON base64 custom upload
	if mode == stealth.FaviconModeCustom || action == "upload" || strings.TrimSpace(body.Data) != "" {
		rawData, uriMIME, decErr := stealth.DecodeBase64Favicon(body.Data)
		if decErr != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, decErr.Error())
			return
		}
		mimeHint := strings.TrimSpace(body.MIME)
		if mimeHint == "" {
			mimeHint = strings.TrimSpace(body.MIMEType)
		}
		if mimeHint == "" {
			mimeHint = strings.TrimSpace(body.ContentType)
		}
		if mimeHint == "" {
			mimeHint = uriMIME
		}
		if mimeHint == "" {
			mimeHint = stealth.MimeFromExtension(filepath.Ext(body.Filename))
		}

		normalizedMIME, valErr := stealth.ValidateCustomFavicon(rawData, mimeHint)
		if valErr != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, valErr.Error())
			return
		}

		if err := h.services.Setting.SaveBatch(ctx, map[string]any{
			stealth.SettingKeyFaviconMode: stealth.FaviconModeCustom,
			stealth.SettingKeyFaviconData: base64.StdEncoding.EncodeToString(rawData),
			stealth.SettingKeyFaviconMIME: normalizedMIME,
		}); err != nil {
			writeErr(c, err)
			return
		}
		if err := fav.SetCustom(rawData, normalizedMIME); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
			return
		}

		c.Header("Cache-Control", "no-store")
		resp.OK(c, formatFaviconStateResponse(fav.State()))
		return
	}

	// 2b. Reset from custom back to generated seed
	if action == "reset" {
		seed := strings.TrimSpace(body.Seed)
		if seed == "" {
			seed = strings.TrimSpace(h.services.Setting.GetString(ctx, stealth.SettingKeyFaviconSeed, ""))
		}
		if seed == "" {
			seed = fav.Seed()
		}
		if err := h.services.Setting.SaveBatch(ctx, map[string]any{
			stealth.SettingKeyFaviconMode: stealth.FaviconModeGenerated,
			stealth.SettingKeyFaviconSeed: seed,
			stealth.SettingKeyFaviconData: "",
			stealth.SettingKeyFaviconMIME: "",
		}); err != nil {
			writeErr(c, err)
			return
		}
		st := fav.ResetToGenerated(seed)
		c.Header("Cache-Control", "no-store")
		resp.OK(c, formatFaviconStateResponse(st))
		return
	}

	// 2c. Regenerate deterministic generated seed icon
	if action == "regenerate" || body.Regenerate || mode == "" || mode == stealth.FaviconModeGenerated || mode == "seeded" {
		seed := strings.TrimSpace(body.Seed)
		if seed == "" {
			seed = stealth.GenerateFaviconSeed()
			if seed == fav.Seed() {
				seed = stealth.GenerateFaviconSeed()
			}
		}
		if err := h.services.Setting.SaveBatch(ctx, map[string]any{
			stealth.SettingKeyFaviconMode: stealth.FaviconModeGenerated,
			stealth.SettingKeyFaviconSeed: seed,
			stealth.SettingKeyFaviconData: "",
			stealth.SettingKeyFaviconMIME: "",
		}); err != nil {
			writeErr(c, err)
			return
		}
		st := fav.RegenerateSeed(seed)
		c.Header("Cache-Control", "no-store")
		resp.OK(c, formatFaviconStateResponse(st))
		return
	}

	resp.BadRequest(c, resp.CodeInvalidInput, "Unsupported favicon mode or action")
}

// --- Migration Wizard ---

func (h *ConsoleSystemHandler) MigrationInspect(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var req migrate.InspectRequest
	if !bindJSON(c, &req, "Invalid migration inspect payload") {
		return
	}
	report, err := h.inspector.InspectDSN(c.Request.Context(), req)
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
		return
	}
	resp.OK(c, report)
}

func (h *ConsoleSystemHandler) MigrationImport(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	ctx := c.Request.Context()
	ct := strings.ToLower(c.GetHeader("Content-Type"))

	// Mode C: multipart .jsonl.gz snapshot archive upload
	if strings.Contains(ct, "multipart/form-data") {
		fh, err := c.FormFile("archive")
		if err != nil {
			if middleware.IsMaxBytesError(err) {
				resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Snapshot archive exceeds upload limit")
				return
			}
			fh, err = c.FormFile("file")
		}
		if err != nil {
			if middleware.IsMaxBytesError(err) {
				resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Snapshot archive exceeds upload limit")
				return
			}
			resp.BadRequest(c, resp.CodeInvalidInput, "Snapshot archive file is required (field 'archive')")
			return
		}
		f, err := fh.Open()
		if err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Unable to open uploaded archive")
			return
		}
		defer f.Close()

		dryRun := strings.EqualFold(strings.TrimSpace(c.PostForm("dry_run")), "true")
		truncate := strings.EqualFold(strings.TrimSpace(c.PostForm("truncate")), "true")
		encKey := strings.TrimSpace(c.PostForm("encrypt_key"))

		report, err := migrate.ImportArchive(ctx, h.db, f, migrate.ArchiveImportOptions{
			TargetTablePrefix: h.cfg.Database.TablePrefix,
			DryRun:            dryRun,
			TruncateTarget:    truncate,
			EncryptKey:        encKey,
		})
		if err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
			return
		}
		resp.OK(c, report)
		return
	}

	// Mode B: Cross-engine DSN import
	var body struct {
		Driver      string `json:"driver"`
		DSN         string `json:"dsn"`
		TablePrefix string `json:"table_prefix"`
		DryRun      bool   `json:"dry_run"`
		Truncate    bool   `json:"truncate"`
		Verify      bool   `json:"verify"`
	}
	if !bindJSON(c, &body, "Invalid migration import payload") {
		return
	}
	report, err := h.importer.ImportFromDSN(ctx, h.db, migrate.ImportOptions{
		SourceDriver:      body.Driver,
		SourceDSN:         body.DSN,
		SourceTablePrefix: body.TablePrefix,
		TargetTablePrefix: h.cfg.Database.TablePrefix,
		DryRun:            body.DryRun,
		TruncateTarget:    body.Truncate,
		Verify:            body.Verify,
	})
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
		return
	}
	resp.OK(c, report)
}

func (h *ConsoleSystemHandler) MigrationExport(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	maskSecrets := strings.EqualFold(strings.TrimSpace(c.Query("mask_secrets")), "true")
	encKey := strings.TrimSpace(c.Query("encrypt_key"))

	c.Header("Content-Type", "application/gzip")
	c.Header("Content-Disposition", `attachment; filename="panel-snapshot.jsonl.gz"`)
	c.Status(http.StatusOK)

	_, _ = migrate.ExportArchive(c.Request.Context(), h.db, c.Writer, migrate.ExportOptions{
		TablePrefix: h.cfg.Database.TablePrefix,
		MaskSecrets: maskSecrets,
		EncryptKey:  encKey,
	})
}

func (h *ConsoleSystemHandler) MigrationFleetConfigs(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	ctx := c.Request.Context()
	format := strings.TrimSpace(c.DefaultQuery("format", "v2bx"))
	mode := strings.TrimSpace(c.DefaultQuery("mode", "native"))

	entries, err := migrate.GenerateFleetConfigs(ctx, h.db, migrate.FleetConfigRequest{
		Format:      format,
		Mode:        mode,
		PanelURL:    resolvePanelOrigin(ctx, h.services.Setting, c),
		ServerToken: h.services.Setting.GetString(ctx, "server_token", ""),
		Config:      h.cfg,
	})
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
		return
	}
	resp.OK(c, entries)
}

func (h *ConsoleSystemHandler) MigrationBridgeStatus(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	resp.OK(c, h.buildBridgeStatus(c))
}

func (h *ConsoleSystemHandler) MigrationUpdateBridge(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body struct {
		NodeBridgeEnabled *bool    `json:"node_bridge_enabled"`
		SubBridgeEnabled  *bool    `json:"sub_bridge_enabled"`
		AllowedHosts      []string `json:"allowed_hosts"`
		AllowedCIDRs      []string `json:"allowed_cidrs"`
		SunsetAt          *string  `json:"sunset_at"`
	}
	if !bindJSON(c, &body, "Invalid bridge config payload") {
		return
	}

	h.bridgeMu.Lock()
	if body.NodeBridgeEnabled != nil {
		h.cfg.LegacyBridge.NodeBridge.Enabled = *body.NodeBridgeEnabled
	}
	if body.SubBridgeEnabled != nil {
		h.cfg.LegacyBridge.SubBridge.Enabled = *body.SubBridgeEnabled
	}
	if body.AllowedHosts != nil {
		h.cfg.LegacyBridge.NodeBridge.AllowedHosts = body.AllowedHosts
		h.cfg.LegacyBridge.SubBridge.AllowedHosts = body.AllowedHosts
	}
	if body.AllowedCIDRs != nil {
		h.cfg.LegacyBridge.NodeBridge.AllowedCIDRs = body.AllowedCIDRs
	}
	if body.SunsetAt != nil {
		s := strings.TrimSpace(*body.SunsetAt)
		if s != "" {
			if _, err := time.Parse(time.RFC3339, s); err != nil {
				h.bridgeMu.Unlock()
				resp.BadRequest(c, resp.CodeInvalidInput, "sunset_at must be a valid RFC3339 timestamp")
				return
			}
		}
		h.cfg.LegacyBridge.NodeBridge.SunsetAt = s
		h.cfg.LegacyBridge.SubBridge.SunsetAt = s
	}
	h.bridgeMu.Unlock()

	resp.OK(c, h.buildBridgeStatus(c))
}

func (h *ConsoleSystemHandler) buildBridgeStatus(c *gin.Context) gin.H {
	ctx := c.Request.Context()
	now := time.Now().UTC()

	var (
		nativeNodesCount int
		legacyNodesCount int
		nativeSubHits    int64
		legacySubHits    int64
		nodeList         = make([]gin.H, 0)
	)

	if h.serverSvc != nil {
		if bt, err := h.serverSvc.GetBridgeTelemetry(ctx); err == nil && bt != nil {
			nativeSubHits = bt.NativeSubHits
			legacySubHits = bt.LegacySubHits
		}
		if nodes, err := h.serverSvc.ListNodes(ctx, nodesvc.NodeFilter{}); err == nil {
			for _, n := range nodes {
				ch := normalizeBridgeChannelName(n.SyncChannel)
				switch ch {
				case "native_http", "native_ws":
					nativeNodesCount++
				case "legacy_v1", "legacy_v2", "legacy_ws":
					legacyNodesCount++
				}
				nodeList = append(nodeList, gin.H{
					"node_id":      n.ID,
					"node_name":    n.Name,
					"channel":      ch,
					"last_seen_at": int64PtrOrNil(n.LastCheckAt),
				})
			}
		}
	}

	h.bridgeMu.Lock()
	nbActive := h.cfg.IsNodeBridgeActive(now)
	sbActive := h.cfg.IsSubBridgeActive(now)
	h.bridgeMu.Unlock()

	return gin.H{
		"node_bridge_enabled": nbActive,
		"sub_bridge_enabled":  sbActive,
		"native_nodes_count":  nativeNodesCount,
		"legacy_nodes_count":  legacyNodesCount,
		"native_sub_hits_24h": nativeSubHits,
		"legacy_sub_hits_24h": legacySubHits,
		"nodes":               nodeList,
	}
}
