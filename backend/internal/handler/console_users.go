package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/crypto"
	"yabox/pkg/resp"
)

// ConsoleUsersHandler serves Operator Console users, traffic resets, support cases,
// bulletins/notices, and knowledge base docs under {api}{console}/*.
type ConsoleUsersHandler struct {
	cfg      *config.Config
	db       *gorm.DB
	services *service.Container
}

// NewConsoleUsersHandler constructs a ConsoleUsersHandler.
func NewConsoleUsersHandler(cfg *config.Config, db *gorm.DB, services *service.Container) *ConsoleUsersHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &ConsoleUsersHandler{
		cfg:      cfg,
		db:       db,
		services: services,
	}
}

// RegisterRoutes mounts users, traffic-resets, cases, bulletins, and docs endpoints under {api}{console}.
func (h *ConsoleUsersHandler) RegisterRoutes(rg *gin.RouterGroup) {
	// Users (single-param dispatch avoids static-vs-param conflicts on /users/*)
	rg.GET("/users", h.ListUsers)
	rg.POST("/users", h.CreateUser)
	rg.GET("/users/:id", h.GetUserOrResetLogs)
	rg.PUT("/users/:id", h.UpdateUser)
	rg.DELETE("/users/:id", h.DeleteUser)
	rg.POST("/users/:id", h.DispatchUserBatchPost)
	rg.POST("/users/:id/:action", h.DispatchUserActionPost)
	rg.PUT("/users/:id/inviter", h.SetUserInviter)
	rg.GET("/users/:id/reset-history", h.GetUserResetHistory)

	// Ops Traffic Reset endpoints
	rg.GET("/ops/traffic-resets", h.ListTrafficResets)
	rg.GET("/ops/traffic-resets/stats", h.GetTrafficResetStats)

	// Support Cases
	rg.GET("/cases", h.ListCases)
	rg.GET("/cases/:id", h.GetCaseDetail)
	rg.POST("/cases/:id/messages", h.ReplyCase)
	rg.POST("/cases/:id/reply", h.ReplyCase)
	rg.POST("/cases/:id/close", h.CloseCase)

	// Bulletins / Notices
	rg.GET("/bulletins", h.ListBulletins)
	rg.POST("/bulletins", h.CreateBulletin)
	rg.PUT("/bulletins/:id", h.PutBulletinOrReorder)
	rg.PATCH("/bulletins/:id/toggle", h.ToggleBulletin)
	rg.DELETE("/bulletins/:id", h.DeleteBulletin)

	// Knowledge Base Docs
	rg.GET("/docs", h.ListDocs)
	rg.GET("/docs/:id", h.GetDocOrCategories)
	rg.POST("/docs", h.CreateDoc)
	rg.PUT("/docs/:id", h.PutDocOrReorder)
	rg.PATCH("/docs/:id/toggle", h.ToggleDoc)
	rg.DELETE("/docs/:id", h.DeleteDoc)
}

// --- Users ---

func (h *ConsoleUsersHandler) ListUsers(c *gin.Context) {
	params, err := database.ParsePageParams(c, database.DefaultPerPage, database.AdminMaxPerPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	ctx := c.Request.Context()
	users, total, err := h.services.User.List(ctx, params)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := h.hydrateConsoleUsers(ctx, c, users)
	page, perPage := params.EffectiveMeta(total)
	resp.Paginated(c, out, page, perPage, total)
}

func (h *ConsoleUsersHandler) GetUserOrResetLogs(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "traffic-reset-logs" {
		h.ListTrafficResets(c)
		return
	}
	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid user id")
		return
	}
	ctx := c.Request.Context()
	user, err := h.services.User.GetByID(ctx, id)
	if err != nil {
		writeErr(c, err)
		return
	}
	hydrated := h.hydrateConsoleUsers(ctx, c, []model.User{*user})
	resp.OK(c, hydrated[0])
}

func (h *ConsoleUsersHandler) CreateUser(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body service.AdminCreateUserInput
	if !bindJSON(c, &body, "Invalid user create payload") {
		return
	}
	ctx := c.Request.Context()
	created, genPass, err := h.services.User.CreateSingleUser(ctx, body)
	if err != nil {
		writeErr(c, err)
		return
	}
	dto := h.hydrateConsoleUsers(ctx, c, []model.User{*created})[0]
	if genPass != "" {
		dto["initial_password"] = genPass
	}
	resp.OK(c, dto)
}

func (h *ConsoleUsersHandler) UpdateUser(c *gin.Context) {
	actor, ok := requireAdminActor(c)
	if !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	raw, err := c.GetRawData()
	if err != nil {
		if middleware.IsMaxBytesError(err) {
			resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
			return
		}
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid user update payload")
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid user update JSON")
		return
	}

	var body struct {
		service.AdminUserUpdateInput
		InviterEmail *string `json:"inviter_email"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid user update fields")
		return
	}

	in := body.AdminUserUpdateInput
	if id == actor.ID {
		if in.IsAdmin != nil && !*in.IsAdmin {
			resp.Conflict(c, "Cannot revoke your own administrator privileges")
			return
		}
		if in.Banned != nil && *in.Banned {
			resp.Conflict(c, "Cannot ban your own administrator account")
			return
		}
	}
	if isExplicitJSONNull(rawMap, "plan_id") {
		in.ClearPlan = true
		in.PlanID = nil
	}
	if isExplicitJSONNull(rawMap, "expired_at") {
		in.ClearExpiredAt = true
		in.ExpiredAt = nil
	}
	if isExplicitJSONNull(rawMap, "telegram_id") {
		in.ClearTelegramID = true
		in.TelegramID = nil
	}
	if isExplicitJSONNull(rawMap, "inviter_email") || isExplicitJSONNull(rawMap, "invite_user_id") {
		in.ClearInviteUser = true
		in.InviteUserID = nil
		in.InviteUserEmail = nil
	} else if body.InviterEmail != nil {
		trimmed := strings.TrimSpace(*body.InviterEmail)
		if trimmed == "" {
			in.ClearInviteUser = true
		} else {
			in.InviteUserEmail = &trimmed
		}
	}

	ctx := c.Request.Context()
	updated, err := h.services.User.AdminUpdate(ctx, id, in)
	if err != nil {
		writeErr(c, err)
		return
	}
	hydrated := h.hydrateConsoleUsers(ctx, c, []model.User{*updated})
	resp.OK(c, hydrated[0])
}

func (h *ConsoleUsersHandler) DeleteUser(c *gin.Context) {
	actor, ok := requireAdminActor(c)
	if !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if id == actor.ID {
		resp.Conflict(c, "Cannot delete your own administrator account")
		return
	}
	if err := h.services.User.Delete(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func (h *ConsoleUsersHandler) DispatchUserBatchPost(c *gin.Context) {
	actor, ok := requireAdminActor(c)
	if !ok {
		return
	}
	op := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()

	switch op {
	case "generate":
		var body struct {
			Email          string `json:"email"`
			EmailPrefix    string `json:"email_prefix"`
			EmailDomain    string `json:"email_domain"`
			EmailSuffix    string `json:"email_suffix"`
			Password       string `json:"password"`
			ExpiredAt      *int64 `json:"expired_at"`
			PlanID         *int64 `json:"plan_id"`
			TransferEnable *int64 `json:"transfer_enable"`
			Balance        *int64 `json:"balance"`
			GenerateCount  int    `json:"generate_count"`
			Count          int    `json:"count"`
			Remarks        string `json:"remarks"`
		}
		if !bindJSON(c, &body, "Invalid user generate payload") {
			return
		}
		suffix := strings.TrimSpace(body.EmailDomain)
		if suffix == "" {
			suffix = strings.TrimSpace(body.EmailSuffix)
		}
		cnt := body.GenerateCount
		if cnt <= 0 {
			cnt = body.Count
		}
		if cnt <= 0 {
			cnt = 1
		}
		users, err := h.services.User.BatchGenerate(ctx, service.BatchGenerateInput{
			Email:          body.Email,
			EmailPrefix:    body.EmailPrefix,
			EmailSuffix:    suffix,
			Password:       body.Password,
			Count:          cnt,
			PlanID:         body.PlanID,
			ExpiredAt:      body.ExpiredAt,
			TransferEnable: body.TransferEnable,
			Balance:        body.Balance,
			Remarks:        body.Remarks,
		})
		if err != nil {
			writeErr(c, err)
			return
		}
		for i := range users {
			if !strings.HasPrefix(users[i].SubscribeURL, "http://") && !strings.HasPrefix(users[i].SubscribeURL, "https://") {
				users[i].SubscribeURL = resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, users[i].Token)
			}
		}
		resp.OK(c, gin.H{"users": users})

	case "export":
		var body struct {
			IDs    []int64               `json:"ids"`
			Filter []database.FilterRule `json:"filter"`
			Q      string                `json:"q"`
			Sort   string                `json:"sort"`
		}
		if err := c.ShouldBindJSON(&body); err != nil && middleware.IsMaxBytesError(err) {
			resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
			return
		}
		var params *database.PageParams
		if len(body.Filter) > 0 || body.Q != "" || body.Sort != "" {
			params = &database.PageParams{
				Filters: body.Filter,
				Query:   body.Q,
				Sort:    body.Sort,
			}
		}
		csvData, err := h.services.User.ExportCSV(ctx, body.IDs, params)
		if err != nil {
			writeErr(c, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="users-export.csv"`)
		c.Data(http.StatusOK, "text/csv; charset=utf-8", csvData)

	case "broadcast":
		var body struct {
			Subject string                `json:"subject"`
			Content string                `json:"content"`
			IDs     []int64               `json:"ids"`
			Filter  []database.FilterRule `json:"filter"`
		}
		if !bindJSON(c, &body, "Invalid broadcast payload") {
			return
		}
		var params *database.PageParams
		if len(body.Filter) > 0 {
			params = &database.PageParams{Filters: body.Filter}
		}
		queued, err := h.services.User.BatchSendMail(ctx, body.Subject, body.Content, body.IDs, params)
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"queued": queued})

	case "batch-ban":
		var body struct {
			IDs    []int64               `json:"ids"`
			Filter []database.FilterRule `json:"filter"`
			Banned *bool                 `json:"banned"`
		}
		if !bindJSON(c, &body, "Invalid batch-ban payload") {
			return
		}
		banned := true
		if body.Banned != nil {
			banned = *body.Banned
		}
		if banned {
			for _, targetID := range body.IDs {
				if targetID == actor.ID {
					resp.Conflict(c, "Cannot ban your own administrator account")
					return
				}
			}
		}
		var params *database.PageParams
		if len(body.Filter) > 0 {
			params = &database.PageParams{Filters: body.Filter}
		}
		affected, err := h.services.User.BatchBan(ctx, body.IDs, params, banned)
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"affected": affected})

	default:
		resp.NotFound(c, "Endpoint not found")
	}
}

func (h *ConsoleUsersHandler) DispatchUserActionPost(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	action := strings.TrimSpace(c.Param("action"))
	ctx := c.Request.Context()

	switch action {
	case "rotate":
		creds, err := h.services.User.RotateCredentials(ctx, id)
		if err != nil {
			writeErr(c, err)
			return
		}
		subURL := creds.SubscribeURL
		if !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
			subURL = resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, creds.SubToken)
		}
		resp.OK(c, gin.H{
			"uuid":          creds.UUID,
			"token":         creds.SubToken,
			"sub_token":     creds.SubToken,
			"subscribe_url": subURL,
		})

	case "impersonate":
		var body struct {
			Redirect string `json:"redirect"`
		}
		if err := c.ShouldBindJSON(&body); err != nil && middleware.IsMaxBytesError(err) {
			resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
			return
		}
		res, err := h.services.User.Impersonate(ctx, id, body.Redirect, resolvePanelOrigin(ctx, h.services.Setting, c))
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{
			"url":        res.URL,
			"expires_in": res.ExpiresIn,
		})

	case "reset-traffic":
		var body struct {
			Reason string `json:"reason"`
		}
		if err := c.ShouldBindJSON(&body); err != nil && middleware.IsMaxBytesError(err) {
			resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
			return
		}
		if _, err := h.services.TrafficReset.ManualResetUser(ctx, id, middleware.UserID(c), body.Reason); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reset": true})

	default:
		resp.NotFound(c, "Unknown user action")
	}
}

func (h *ConsoleUsersHandler) SetUserInviter(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		InviterEmail *string `json:"inviter_email"`
		InviteUserID *int64  `json:"invite_user_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid inviter payload")
		return
	}

	ctx := c.Request.Context()
	var targetID *int64
	if body.InviteUserID != nil && *body.InviteUserID > 0 {
		targetID = body.InviteUserID
	} else if body.InviterEmail != nil && strings.TrimSpace(*body.InviterEmail) != "" {
		norm, err := crypto.NormalizeEmail(*body.InviterEmail)
		if err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid inviter email")
			return
		}
		var inv model.User
		if err := h.db.WithContext(ctx).Select("id").Where("email = ?", norm).First(&inv).Error; err != nil {
			resp.NotFound(c, "Inviter user not found")
			return
		}
		targetID = &inv.ID
	}

	if err := h.services.User.SetInviter(ctx, id, targetID); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"updated": true})
}

func (h *ConsoleUsersHandler) GetUserResetHistory(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	logs, err := h.services.TrafficReset.UserResetHistory(c.Request.Context(), id, 100)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(logs))
	for _, l := range logs {
		out = append(out, formatTrafficResetLog(l, ""))
	}
	resp.OK(c, out)
}

func (h *ConsoleUsersHandler) ListTrafficResets(c *gin.Context) {
	page, perPage, all := parseAdminPageArgs(c, database.DefaultPerPage)
	userID, ok := parseOptionalInt64Query(c, "user_id")
	if !ok {
		return
	}
	startUnix, _ := parseFlexibleDateUnix(c.Query("start_date"), false)
	endUnix, _ := parseFlexibleDateUnix(c.Query("end_date"), true)

	logs, total, err := h.services.TrafficReset.ListResetLogs(c.Request.Context(), service.ResetLogFilter{
		UserID:        userID,
		UserEmail:     strings.TrimSpace(c.Query("q")),
		ResetType:     strings.TrimSpace(c.Query("reset_type")),
		TriggerSource: strings.TrimSpace(c.Query("trigger_source")),
		StartTime:     startUnix,
		EndTime:       endUnix,
		Page:          page,
		PerPage:       perPage,
	})
	if err != nil {
		writeErr(c, err)
		return
	}

	out := make([]gin.H, 0, len(logs))
	for _, l := range logs {
		out = append(out, formatTrafficResetLog(l.TrafficResetLog, l.UserEmail))
	}
	resp.Paginated(c, out, page, effectivePerPage(perPage, all, total), total)
}

func (h *ConsoleUsersHandler) GetTrafficResetStats(c *gin.Context) {
	stats, err := h.services.TrafficReset.ResetStats(c.Request.Context())
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"total_resets":        stats.TotalResets,
		"today_resets":        stats.TodayResets,
		"month_resets":        stats.MonthResets,
		"total_cleared_bytes": stats.TotalClearedBytes,
		"auto_resets":         stats.BySource[model.ResetSourceAuto] + stats.BySource[model.ResetSourceOrder] + stats.BySource[model.ResetSourceUserAccess],
		"manual_resets":       stats.BySource[model.ResetSourceManual],
		"cron_resets":         stats.BySource[model.ResetSourceCron],
		"by_type":             stats.ByType,
		"by_source":           stats.BySource,
	})
}

func formatTrafficResetLog(l model.TrafficResetLog, userEmail string) gin.H {
	var createdAt int64
	if l.CreatedAt != nil && !l.CreatedAt.IsZero() {
		createdAt = l.CreatedAt.Unix()
	}
	var meta map[string]any
	if len(l.Metadata) > 0 {
		meta = map[string]any(l.Metadata)
	}
	return gin.H{
		"id":             l.ID,
		"user_id":        l.UserID,
		"user_email":     userEmail,
		"reset_type":     l.ResetType,
		"trigger_source": l.TriggerSource,
		"old_upload":     l.OldUpload,
		"old_download":   l.OldDownload,
		"old_total":      l.OldTotal,
		"reset_time":     l.ResetTime.Unix(),
		"metadata":       meta,
		"created_at":     createdAt,
	}
}

func (h *ConsoleUsersHandler) hydrateConsoleUsers(ctx context.Context, c *gin.Context, users []model.User) []gin.H {
	if len(users) == 0 {
		return []gin.H{}
	}

	planIDs := make([]int64, 0)
	groupIDs := make([]int64, 0)
	inviterIDs := make([]int64, 0)
	for _, u := range users {
		if u.PlanID != nil && *u.PlanID > 0 {
			planIDs = append(planIDs, *u.PlanID)
		}
		if u.GroupID != nil && *u.GroupID > 0 {
			groupIDs = append(groupIDs, *u.GroupID)
		}
		if u.InviteUserID != nil && *u.InviteUserID > 0 {
			inviterIDs = append(inviterIDs, *u.InviteUserID)
		}
	}

	planMap := map[int64]string{}
	forEachIDChunk(planIDs, 500, func(chunk []int64) {
		var rows []struct {
			ID   int64
			Name string
		}
		_ = h.db.WithContext(ctx).Model(&model.Plan{}).Select("id, name").Where("id IN ?", chunk).Scan(&rows).Error
		for _, r := range rows {
			planMap[r.ID] = r.Name
		}
	})

	groupMap := map[int64]string{}
	forEachIDChunk(groupIDs, 500, func(chunk []int64) {
		var rows []struct {
			ID   int64
			Name string
		}
		_ = h.db.WithContext(ctx).Model(&model.ServerGroup{}).Select("id, name").Where("id IN ?", chunk).Scan(&rows).Error
		for _, r := range rows {
			groupMap[r.ID] = r.Name
		}
	})

	inviterMap := map[int64]string{}
	forEachIDChunk(inviterIDs, 500, func(chunk []int64) {
		var rows []struct {
			ID    int64
			Email string
		}
		_ = h.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", chunk).Scan(&rows).Error
		for _, r := range rows {
			inviterMap[r.ID] = r.Email
		}
	})

	out := make([]gin.H, 0, len(users))
	for _, u := range users {
		var planName, groupName, inviterEmail *string
		if u.PlanID != nil {
			if s := planMap[*u.PlanID]; s != "" {
				planName = &s
			}
		}
		if u.GroupID != nil {
			if s := groupMap[*u.GroupID]; s != "" {
				groupName = &s
			}
		}
		if u.InviteUserID != nil {
			if s := inviterMap[*u.InviteUserID]; s != "" {
				inviterEmail = &s
			}
		}
		var lastOnline *int64
		if u.LastOnlineAt != nil && !u.LastOnlineAt.IsZero() {
			ts := u.LastOnlineAt.Unix()
			lastOnline = &ts
		}
		out = append(out, gin.H{
			"id":                 u.ID,
			"email":              u.Email,
			"uuid":               u.UUID,
			"token":              u.Token,
			"subscribe_url":      resolveSubscribeURL(ctx, h.services.Setting, h.cfg, c, u.Token),
			"plan_id":            u.PlanID,
			"plan_name":          planName,
			"group_id":           u.GroupID,
			"group_name":         groupName,
			"invite_user_id":     u.InviteUserID,
			"inviter_email":      inviterEmail,
			"balance":            u.Balance,
			"commission_balance": u.CommissionBalance,
			"commission_type":    u.CommissionType,
			"commission_rate":    u.CommissionRate,
			"discount":           u.Discount,
			"u":                  u.U,
			"d":                  u.D,
			"transfer_enable":    u.TransferEnable,
			"speed_limit":        u.SpeedLimit,
			"device_limit":       u.DeviceLimit,
			"online_count":       derefInt(u.OnlineCount),
			"last_online_at":     lastOnline,
			"expired_at":         u.ExpiredAt,
			"next_reset_at":      u.NextResetAt,
			"banned":             u.Banned,
			"is_admin":           u.IsAdmin,
			"is_staff":           u.IsStaff,
			"remind_expire":      u.RemindExpire,
			"remind_traffic":     u.RemindTraffic,
			"telegram_id":        u.TelegramID,
			"remarks":            u.Remarks,
			"last_login_at":      u.LastLoginAt,
			"created_at":         u.CreatedAt,
			"updated_at":         u.UpdatedAt,
		})
	}
	return out
}

// --- Support Cases ---

func (h *ConsoleUsersHandler) ListCases(c *gin.Context) {
	params, err := database.ParsePageParams(c, 25, database.AdminMaxPerPage)
	if err != nil {
		writeErr(c, err)
		return
	}
	status, ok := parseOptionalIntQuery(c, "status")
	if !ok {
		return
	}
	if level, ok := parseOptionalIntQuery(c, "level"); !ok {
		return
	} else if level != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "level", Op: "eq", Value: *level})
	}

	// If q looks like an email address, pass it to emailFilter instead of subject-only search.
	emailFilter := ""
	if strings.Contains(params.Query, "@") {
		emailFilter = params.Query
		params.Query = ""
	}

	items, total, err := h.services.Ticket.ListAdmin(c.Request.Context(), params, status, nil, emailFilter)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, t := range items {
		out = append(out, gin.H{
			"id":           t.ID,
			"user_id":      t.UserID,
			"user_email":   t.UserEmail,
			"subject":      t.Subject,
			"level":        t.Level,
			"status":       t.Status,
			"reply_status": t.ReplyStatus,
			"created_at":   t.CreatedAt,
			"updated_at":   t.UpdatedAt,
		})
	}
	page, perPage := params.EffectiveMeta(total)
	resp.Paginated(c, out, page, perPage, total)
}

func (h *ConsoleUsersHandler) GetCaseDetail(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	detail, err := h.services.Ticket.GetDetail(c.Request.Context(), id, nil)
	if err != nil {
		writeErr(c, err)
		return
	}
	msgs := make([]gin.H, 0, len(detail.Messages))
	for _, m := range detail.Messages {
		// In Operator Console TicketsPage.tsx, is_mine=true identifies Staff/Operator replies.
		msgs = append(msgs, gin.H{
			"id":         m.ID,
			"is_mine":    m.IsAdmin,
			"is_admin":   m.IsAdmin,
			"message":    m.Message,
			"created_at": m.CreatedAt,
		})
	}
	resp.OK(c, gin.H{
		"id":           detail.ID,
		"user_id":      detail.UserID,
		"user_email":   detail.UserEmail,
		"subject":      detail.Subject,
		"level":        detail.Level,
		"status":       detail.Status,
		"reply_status": detail.ReplyStatus,
		"created_at":   detail.CreatedAt,
		"updated_at":   detail.UpdatedAt,
		"messages":     msgs,
	})
}

func (h *ConsoleUsersHandler) ReplyCase(c *gin.Context) {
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
	if err := h.services.Ticket.ReplyByAdmin(c.Request.Context(), middleware.UserID(c), id, body.Message); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"sent": true})
}

func (h *ConsoleUsersHandler) CloseCase(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.Ticket.Close(c.Request.Context(), id, nil); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"closed": true})
}

// --- Bulletins / Notices ---

func (h *ConsoleUsersHandler) ListBulletins(c *gin.Context) {
	rows, _, err := h.services.Content.ListNotices(c.Request.Context(), false, 1, 100)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, n := range rows {
		out = append(out, formatConsoleBulletin(n))
	}
	resp.OK(c, out)
}

func (h *ConsoleUsersHandler) CreateBulletin(c *gin.Context) {
	var body struct {
		Title   string   `json:"title"`
		Content string   `json:"content"`
		ImgURL  *string  `json:"img_url"`
		Tags    []string `json:"tags"`
		Show    *bool    `json:"show"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid bulletin payload")
		return
	}
	show := true
	if body.Show != nil {
		show = *body.Show
	}
	n, err := h.services.Content.SaveNotice(c.Request.Context(), service.SaveNoticeInput{
		Title:   body.Title,
		Content: body.Content,
		ImgURL:  body.ImgURL,
		Tags:    body.Tags,
		Show:    show,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleBulletin(*n))
}

func (h *ConsoleUsersHandler) PutBulletinOrReorder(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "reorder" {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid reorder payload")
			return
		}
		if err := h.services.Content.ReorderNotices(c.Request.Context(), body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reordered": true})
		return
	}

	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid bulletin id")
		return
	}
	var body struct {
		Title   string   `json:"title"`
		Content string   `json:"content"`
		ImgURL  *string  `json:"img_url"`
		Tags    []string `json:"tags"`
		Show    *bool    `json:"show"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid bulletin payload")
		return
	}
	show := true
	if body.Show != nil {
		show = *body.Show
	}
	n, err := h.services.Content.SaveNotice(c.Request.Context(), service.SaveNoticeInput{
		ID:      &id,
		Title:   body.Title,
		Content: body.Content,
		ImgURL:  body.ImgURL,
		Tags:    body.Tags,
		Show:    show,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleBulletin(*n))
}

func (h *ConsoleUsersHandler) ToggleBulletin(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	next, err := h.services.Content.ToggleNotice(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"show": next})
}

func (h *ConsoleUsersHandler) DeleteBulletin(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.Content.DeleteNotice(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func formatConsoleBulletin(n model.Notice) gin.H {
	tags := []string(n.Tags)
	if tags == nil {
		tags = []string{}
	}
	return gin.H{
		"id":         n.ID,
		"title":      n.Title,
		"content":    n.Content,
		"img_url":    n.ImgURL,
		"tags":       tags,
		"show":       n.Show,
		"sort":       derefInt(n.Sort),
		"created_at": n.CreatedAt,
		"updated_at": n.UpdatedAt,
	}
}

// --- Knowledge Base Docs ---

func (h *ConsoleUsersHandler) ListDocs(c *gin.Context) {
	rows, err := h.services.Content.ListKnowledgeAdmin(
		c.Request.Context(),
		strings.TrimSpace(c.Query("lang")),
		strings.TrimSpace(c.Query("category")),
		strings.TrimSpace(c.Query("q")),
	)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, d := range rows {
		out = append(out, formatConsoleDoc(d))
	}
	resp.OK(c, out)
}

func (h *ConsoleUsersHandler) GetDocOrCategories(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "categories" {
		cats, err := h.services.Content.GetCategories(c.Request.Context(), strings.TrimSpace(c.Query("lang")), false)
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
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid doc id")
		return
	}
	doc, err := h.services.Content.GetKnowledgeByID(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleDoc(*doc))
}

func (h *ConsoleUsersHandler) CreateDoc(c *gin.Context) {
	var body struct {
		Title    string `json:"title"`
		Category string `json:"category"`
		Language string `json:"language"`
		Body     string `json:"body"`
		Show     *bool  `json:"show"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid doc payload")
		return
	}
	show := true
	if body.Show != nil {
		show = *body.Show
	}
	doc, err := h.services.Content.SaveKnowledge(c.Request.Context(), service.SaveKnowledgeInput{
		Title:    body.Title,
		Category: body.Category,
		Language: body.Language,
		Body:     body.Body,
		Show:     show,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleDoc(*doc))
}

func (h *ConsoleUsersHandler) PutDocOrReorder(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "reorder" {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid reorder payload")
			return
		}
		if err := h.services.Content.ReorderKnowledge(c.Request.Context(), body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reordered": true})
		return
	}

	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid doc id")
		return
	}
	var body struct {
		Title    string `json:"title"`
		Category string `json:"category"`
		Language string `json:"language"`
		Body     string `json:"body"`
		Show     *bool  `json:"show"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid doc payload")
		return
	}
	show := true
	if body.Show != nil {
		show = *body.Show
	}
	doc, err := h.services.Content.SaveKnowledge(c.Request.Context(), service.SaveKnowledgeInput{
		ID:       &id,
		Title:    body.Title,
		Category: body.Category,
		Language: body.Language,
		Body:     body.Body,
		Show:     show,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleDoc(*doc))
}

func (h *ConsoleUsersHandler) ToggleDoc(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	next, err := h.services.Content.ToggleKnowledge(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"show": next})
}

func (h *ConsoleUsersHandler) DeleteDoc(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.services.Content.DeleteKnowledge(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func formatConsoleDoc(d model.Knowledge) gin.H {
	return gin.H{
		"id":         d.ID,
		"title":      d.Title,
		"category":   d.Category,
		"language":   d.Language,
		"body":       d.Body,
		"show":       d.Show,
		"sort":       derefInt(d.Sort),
		"created_at": d.CreatedAt,
		"updated_at": d.UpdatedAt,
	}
}

func isExplicitJSONNull(rawMap map[string]json.RawMessage, key string) bool {
	v, ok := rawMap[key]
	if !ok {
		return false
	}
	return strings.TrimSpace(string(v)) == "null"
}
