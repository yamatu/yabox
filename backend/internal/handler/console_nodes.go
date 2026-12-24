package handler

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/migrate"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// ConsoleNodesHandler serves Operator Console proxy nodes (11 protocols), permission groups,
// route rules, and VPS host machine fleet endpoints under {api}{console}/*.
type ConsoleNodesHandler struct {
	cfg        *config.Config
	services   *service.Container
	serverSvc  *nodesvc.ServerService
	machineSvc *nodesvc.MachineService
}

// NewConsoleNodesHandler constructs a ConsoleNodesHandler.
func NewConsoleNodesHandler(
	cfg *config.Config,
	services *service.Container,
	serverSvc *nodesvc.ServerService,
	machineSvc *nodesvc.MachineService,
) *ConsoleNodesHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	return &ConsoleNodesHandler{
		cfg:        cfg,
		services:   services,
		serverSvc:  serverSvc,
		machineSvc: machineSvc,
	}
}

// RegisterRoutes mounts nodes, groups, routes, and hosts endpoints under {api}{console}.
func (h *ConsoleNodesHandler) RegisterRoutes(rg *gin.RouterGroup) {
	// Nodes (dispatched cleanly without Gin static-vs-param radix conflicts)
	rg.GET("/nodes", h.ListNodes)
	rg.POST("/nodes", h.CreateNode)
	rg.PUT("/nodes/:id", h.PutNodeOrReorder)
	rg.PATCH("/nodes/:id", h.PatchNode)
	rg.DELETE("/nodes/:id", h.DeleteNode)
	rg.POST("/nodes/:id", h.DispatchNodeBatchPost)
	rg.POST("/nodes/:id/:action", h.DispatchNodeActionPost)
	rg.GET("/nodes/:id/agent-config", h.GetNodeAgentConfig)

	// Permission Groups
	rg.GET("/groups", h.ListGroups)
	rg.POST("/groups", h.CreateGroup)
	rg.PUT("/groups/:id", h.UpdateGroup)
	rg.DELETE("/groups/:id", h.DeleteGroup)

	// Route Rules
	rg.GET("/routes", h.ListRoutes)
	rg.POST("/routes", h.CreateRoute)
	rg.PUT("/routes/:id", h.UpdateRoute)
	rg.DELETE("/routes/:id", h.DeleteRoute)

	// Host Machines
	rg.GET("/hosts", h.ListHosts)
	rg.POST("/hosts", h.CreateHost)
	rg.PUT("/hosts/:id", h.UpdateHost)
	rg.DELETE("/hosts/:id", h.DeleteHost)
	rg.GET("/hosts/:id/token", h.GetHostToken)
	rg.POST("/hosts/:id/token/rotate", h.RotateHostToken)
	rg.GET("/hosts/:id/install", h.GetHostInstall)
	rg.GET("/hosts/:id/nodes", h.GetHostNodes)
	rg.POST("/hosts/:id/nodes/bind", h.BindHostNodes)
	rg.POST("/hosts/:id/nodes/unbind", h.UnbindHostNodes)
	rg.GET("/hosts/:id/metrics", h.GetHostMetrics)
}

// --- Nodes ---

func (h *ConsoleNodesHandler) ListNodes(c *gin.Context) {
	machineID, ok := parseOptionalInt64Query(c, "machine_id")
	if !ok {
		return
	}
	groupID, ok := parseOptionalInt64Query(c, "group_id")
	if !ok {
		return
	}
	list, err := h.serverSvc.ListNodes(c.Request.Context(), nodesvc.NodeFilter{
		Type:      strings.TrimSpace(c.Query("type")),
		MachineID: machineID,
		GroupID:   groupID,
		Query:     strings.TrimSpace(c.Query("q")),
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, n := range list {
		out = append(out, formatConsoleNode(n))
	}
	resp.OK(c, out)
}

type nodeSavePayload struct {
	Code             *string                 `json:"code"`
	Type             string                  `json:"type"`
	Name             string                  `json:"name"`
	Host             string                  `json:"host"`
	Port             flexString              `json:"port"`
	ServerPort       int                     `json:"server_port"`
	ParentID         *int64                  `json:"parent_id"`
	MachineID        *int64                  `json:"machine_id"`
	GroupIDs         flexIDSlice             `json:"group_ids"`
	RouteIDs         []int64                 `json:"route_ids"`
	Tags             []string                `json:"tags"`
	Rate             float64                 `json:"rate"`
	DynamicRate      *bool                   `json:"dynamic_rate"`
	RateTimeEnable   *bool                   `json:"rate_time_enable"`
	RateTimeRanges   json.RawMessage         `json:"rate_time_ranges"`
	Show             *bool                   `json:"show"`
	Enabled          *bool                   `json:"enabled"`
	TrafficLimit     *int64                  `json:"traffic_limit"`
	TransferEnable   *int64                  `json:"transfer_enable"`
	ProtocolSettings *model.ProtocolSettings `json:"protocol_settings"`
	CertConfig       *model.CertConfig       `json:"cert_config"`
	CustomOutbounds  model.JSONArray         `json:"custom_outbounds"`
	CustomRoutes     model.JSONArray         `json:"custom_routes"`
}

func (p *nodeSavePayload) toServerModel() *model.Server {
	rateEnable := false
	if p.DynamicRate != nil {
		rateEnable = *p.DynamicRate
	} else if p.RateTimeEnable != nil {
		rateEnable = *p.RateTimeEnable
	}

	var transferLimit *int64
	if p.TrafficLimit != nil && *p.TrafficLimit > 0 {
		v := *p.TrafficLimit
		transferLimit = &v
	} else if p.TransferEnable != nil && *p.TransferEnable > 0 {
		v := *p.TransferEnable
		transferLimit = &v
	}

	show := false
	if p.Show != nil {
		show = *p.Show
	}
	enabled := true
	if p.Enabled != nil {
		enabled = *p.Enabled
	}

	portStr := strings.TrimSpace(string(p.Port))
	if portStr == "" && p.ServerPort > 0 {
		portStr = strconv.Itoa(p.ServerPort)
	}
	srvPort := p.ServerPort
	if srvPort <= 0 && portStr != "" {
		srvPort = protocol.ParsePortSpec(portStr, 0).Primary
	}

	ps := p.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}

	return &model.Server{
		Code:             p.Code,
		Type:             strings.TrimSpace(p.Type),
		Name:             strings.TrimSpace(p.Name),
		Host:             strings.TrimSpace(p.Host),
		Port:             portStr,
		ServerPort:       srvPort,
		ParentID:         p.ParentID,
		MachineID:        p.MachineID,
		GroupIDs:         model.StringIDSlice(p.GroupIDs),
		RouteIDs:         model.Int64Slice(p.RouteIDs),
		Tags:             model.StringSlice(p.Tags),
		Rate:             p.Rate,
		RateTimeEnable:   rateEnable,
		RateTimeRanges:   parseRateTimeRangesPayload(p.RateTimeRanges),
		TransferEnable:   transferLimit,
		ProtocolSettings: ps,
		CertConfig:       p.CertConfig,
		CustomOutbounds:  p.CustomOutbounds,
		CustomRoutes:     p.CustomRoutes,
		Show:             show,
		Enabled:          &enabled,
	}
}

func (h *ConsoleNodesHandler) CreateNode(c *gin.Context) {
	var body nodeSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid node payload: "+err.Error())
		return
	}
	srv, err := h.serverSvc.CreateNode(c.Request.Context(), body.toServerModel())
	if err != nil {
		writeErr(c, err)
		return
	}
	st := h.serverSvc.GetNodeStatus(c.Request.Context(), srv.ID)
	resp.OK(c, formatConsoleNode(nodesvc.ServerWithStatus{
		Server:      *srv,
		IsOnline:    st.IsOnline,
		OnlineCount: st.OnlineCount,
		LastCheckAt: st.LastCheckAt,
		LastPushAt:  st.LastPushAt,
		SyncChannel: st.SyncChannel,
		Load:        st.Load,
		Metrics:     st.Metrics,
	}))
}

func (h *ConsoleNodesHandler) PutNodeOrReorder(c *gin.Context) {
	param := strings.TrimSpace(c.Param("id"))
	if param == "reorder" {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid reorder payload")
			return
		}
		if err := h.serverSvc.ReorderNodes(c.Request.Context(), body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reordered": true})
		return
	}

	id, err := strconv.ParseInt(param, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid node id")
		return
	}
	var body nodeSavePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid node payload: "+err.Error())
		return
	}
	srv, err := h.serverSvc.UpdateNode(c.Request.Context(), id, body.toServerModel())
	if err != nil {
		writeErr(c, err)
		return
	}
	st := h.serverSvc.GetNodeStatus(c.Request.Context(), srv.ID)
	resp.OK(c, formatConsoleNode(nodesvc.ServerWithStatus{
		Server:      *srv,
		IsOnline:    st.IsOnline,
		OnlineCount: st.OnlineCount,
		LastCheckAt: st.LastCheckAt,
		LastPushAt:  st.LastPushAt,
		SyncChannel: st.SyncChannel,
		Load:        st.Load,
		Metrics:     st.Metrics,
	}))
}

func (h *ConsoleNodesHandler) PatchNode(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	raw, err := c.GetRawData()
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid patch payload")
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid patch JSON")
		return
	}
	var patch nodesvc.NodePatch
	if err := json.Unmarshal(raw, &patch); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid patch fields")
		return
	}
	if mRaw, exists := rawMap["machine_id"]; exists && strings.TrimSpace(string(mRaw)) == "null" {
		patch.ClearHost = true
	}

	srv, err := h.serverSvc.PatchNode(c.Request.Context(), id, patch)
	if err != nil {
		writeErr(c, err)
		return
	}
	st := h.serverSvc.GetNodeStatus(c.Request.Context(), srv.ID)
	resp.OK(c, formatConsoleNode(nodesvc.ServerWithStatus{
		Server:      *srv,
		IsOnline:    st.IsOnline,
		OnlineCount: st.OnlineCount,
		LastCheckAt: st.LastCheckAt,
		LastPushAt:  st.LastPushAt,
		SyncChannel: st.SyncChannel,
		Load:        st.Load,
		Metrics:     st.Metrics,
	}))
}

func (h *ConsoleNodesHandler) DeleteNode(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.serverSvc.DeleteNode(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func (h *ConsoleNodesHandler) DispatchNodeBatchPost(c *gin.Context) {
	op := strings.TrimSpace(c.Param("id"))
	switch op {
	case "batch-update":
		var body struct {
			IDs     []int64 `json:"ids"`
			Show    *bool   `json:"show"`
			Enabled *bool   `json:"enabled"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid batch-update payload")
			return
		}
		if err := h.serverSvc.BatchUpdateNodes(c.Request.Context(), body.IDs, body.Show, body.Enabled); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"updated": len(body.IDs)})

	case "batch-delete":
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid batch-delete payload")
			return
		}
		if err := h.serverSvc.BatchDeleteNodes(c.Request.Context(), body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"deleted": len(body.IDs)})

	case "batch-reset-traffic":
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid batch-reset payload")
			return
		}
		if err := h.serverSvc.BatchResetNodeTraffic(c.Request.Context(), body.IDs); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reset": len(body.IDs)})

	default:
		resp.NotFound(c, "Endpoint not found")
	}
}

func (h *ConsoleNodesHandler) DispatchNodeActionPost(c *gin.Context) {
	idParam := strings.TrimSpace(c.Param("id"))
	action := strings.TrimSpace(c.Param("action"))

	if idParam == "keygen" {
		switch action {
		case "ech":
			var body struct {
				PublicName string `json:"public_name"`
			}
			_ = c.ShouldBindJSON(&body)
			kp, err := protocol.GenerateECHKeyPair(body.PublicName)
			if err != nil {
				writeErr(c, err)
				return
			}
			resp.OK(c, kp)
			return

		case "reality":
			kp, err := protocol.GenerateRealityKeyPair()
			if err != nil {
				writeErr(c, err)
				return
			}
			resp.OK(c, kp)
			return
		default:
			resp.NotFound(c, "Unknown keygen target")
			return
		}
	}

	nodeID, err := strconv.ParseInt(idParam, 10, 64)
	if err != nil || nodeID <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid node id")
		return
	}

	switch action {
	case "copy":
		cp, err := h.serverSvc.CopyNode(c.Request.Context(), nodeID)
		if err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, formatConsoleNode(nodesvc.ServerWithStatus{Server: *cp}))

	case "reset-traffic":
		if err := h.serverSvc.ResetNodeTraffic(c.Request.Context(), nodeID); err != nil {
			writeErr(c, err)
			return
		}
		resp.OK(c, gin.H{"reset": true})

	default:
		resp.NotFound(c, "Unknown node action")
	}
}

func (h *ConsoleNodesHandler) GetNodeAgentConfig(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	srv, err := h.serverSvc.GetServer(ctx, id)
	if err != nil {
		writeErr(c, err)
		return
	}
	format := strings.TrimSpace(c.DefaultQuery("format", "v2bx"))
	mode := strings.TrimSpace(c.DefaultQuery("mode", "native"))

	gen, err := migrate.GenerateNodeConfig(migrate.NodeConfigRequest{
		Format:      format,
		Mode:        mode,
		PanelURL:    resolvePanelOrigin(ctx, h.services.Setting, c),
		ServerToken: h.services.Setting.GetString(ctx, "server_token", ""),
		Config:      h.cfg,
		Node:        srv,
	})
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
		return
	}
	resp.OK(c, gen)
}

// --- Permission Groups ---

func (h *ConsoleNodesHandler) ListGroups(c *gin.Context) {
	groups, err := h.serverSvc.ListGroups(c.Request.Context())
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, groups)
}

func (h *ConsoleNodesHandler) CreateGroup(c *gin.Context) {
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid group payload")
		return
	}
	grp, err := h.serverSvc.SaveGroup(c.Request.Context(), 0, body.Name)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, nodesvc.ServerGroupSummary{ServerGroup: *grp})
}

func (h *ConsoleNodesHandler) UpdateGroup(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid group payload")
		return
	}
	grp, err := h.serverSvc.SaveGroup(c.Request.Context(), id, body.Name)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, nodesvc.ServerGroupSummary{ServerGroup: *grp})
}

func (h *ConsoleNodesHandler) DeleteGroup(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.serverSvc.DeleteGroup(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

// --- Route Rules ---

func (h *ConsoleNodesHandler) ListRoutes(c *gin.Context) {
	routes, err := h.serverSvc.ListRoutes(c.Request.Context())
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(routes))
	for _, r := range routes {
		match := []string(r.Match)
		if match == nil {
			match = []string{}
		}
		out = append(out, gin.H{
			"id":           r.ID,
			"remarks":      r.Remarks,
			"match":        match,
			"action":       r.Action,
			"action_value": r.ActionValue,
			"created_at":   r.CreatedAt,
			"updated_at":   r.UpdatedAt,
		})
	}
	resp.OK(c, out)
}

func (h *ConsoleNodesHandler) CreateRoute(c *gin.Context) {
	var body struct {
		Remarks     string   `json:"remarks"`
		Match       []string `json:"match"`
		Action      string   `json:"action"`
		ActionValue *string  `json:"action_value"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid route payload")
		return
	}
	route, err := h.serverSvc.SaveRoute(c.Request.Context(), &model.ServerRoute{
		Remarks:     body.Remarks,
		Match:       model.StringSlice(body.Match),
		Action:      body.Action,
		ActionValue: body.ActionValue,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, route)
}

func (h *ConsoleNodesHandler) UpdateRoute(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Remarks     string   `json:"remarks"`
		Match       []string `json:"match"`
		Action      string   `json:"action"`
		ActionValue *string  `json:"action_value"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid route payload")
		return
	}
	route, err := h.serverSvc.SaveRoute(c.Request.Context(), &model.ServerRoute{
		ID:          id,
		Remarks:     body.Remarks,
		Match:       model.StringSlice(body.Match),
		Action:      body.Action,
		ActionValue: body.ActionValue,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, route)
}

func (h *ConsoleNodesHandler) DeleteRoute(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.serverSvc.DeleteRoute(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

// --- Host Machines ---

func (h *ConsoleNodesHandler) ListHosts(c *gin.Context) {
	list, err := h.machineSvc.ListMachines(c.Request.Context())
	if err != nil {
		writeErr(c, err)
		return
	}
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	out := make([]gin.H, 0, len(list))
	for _, m := range list {
		if q != "" && !strings.Contains(strings.ToLower(m.Name), q) && !strings.Contains(strings.ToLower(derefString(m.Notes)), q) {
			continue
		}
		out = append(out, formatConsoleHost(m))
	}
	resp.OK(c, out)
}

func (h *ConsoleNodesHandler) CreateHost(c *gin.Context) {
	var body struct {
		Name     string  `json:"name"`
		Notes    *string `json:"notes"`
		IsActive *bool   `json:"is_active"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid host payload")
		return
	}
	active := true
	if body.IsActive != nil {
		active = *body.IsActive
	}
	m, err := h.machineSvc.CreateMachine(c.Request.Context(), body.Name, body.Notes, active)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleHost(nodesvc.MachineSummary{ServerMachine: *m}))
}

func (h *ConsoleNodesHandler) UpdateHost(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Name     string  `json:"name"`
		Notes    *string `json:"notes"`
		IsActive *bool   `json:"is_active"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid host payload")
		return
	}
	m, err := h.machineSvc.UpdateMachine(c.Request.Context(), id, body.Name, body.Notes, body.IsActive)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, formatConsoleHost(nodesvc.MachineSummary{ServerMachine: *m}))
}

func (h *ConsoleNodesHandler) DeleteHost(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.machineSvc.DeleteMachine(c.Request.Context(), id); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

func (h *ConsoleNodesHandler) GetHostToken(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	tok, err := h.machineSvc.GetMachineToken(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"token": tok})
}

func (h *ConsoleNodesHandler) RotateHostToken(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	tok, err := h.machineSvc.RotateToken(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"token": tok})
}

func (h *ConsoleNodesHandler) GetHostInstall(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	info, err := h.machineSvc.GenerateInstallCommand(ctx, id, resolvePanelOrigin(ctx, h.services.Setting, c), h.cfg.Routes.NodePrefix)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"command":         info.InstallCommand,
		"install_command": info.InstallCommand,
		"endpoint_url":    info.EndpointURL,
		"ws_url":          info.WSURL,
		"agent_config":    info.AgentConfig,
		"machine_id":      info.MachineID,
	})
}

func (h *ConsoleNodesHandler) GetHostNodes(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	nodes, err := h.machineSvc.ListMachineNodes(ctx, id, false)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(nodes))
	for _, n := range nodes {
		st := h.serverSvc.GetNodeStatus(ctx, n.ID)
		out = append(out, formatConsoleNode(nodesvc.ServerWithStatus{
			Server:      n,
			IsOnline:    st.IsOnline,
			OnlineCount: st.OnlineCount,
			LastCheckAt: st.LastCheckAt,
			LastPushAt:  st.LastPushAt,
			SyncChannel: st.SyncChannel,
			Load:        st.Load,
			Metrics:     st.Metrics,
		}))
	}
	resp.OK(c, out)
}

func (h *ConsoleNodesHandler) BindHostNodes(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		NodeIDs []int64 `json:"node_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid bind payload")
		return
	}
	if err := h.machineSvc.BindNodes(c.Request.Context(), id, body.NodeIDs); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"bound": len(body.NodeIDs)})
}

func (h *ConsoleNodesHandler) UnbindHostNodes(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		NodeIDs []int64 `json:"node_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid unbind payload")
		return
	}
	if err := h.machineSvc.UnbindNodes(c.Request.Context(), id, body.NodeIDs); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"unbound": len(body.NodeIDs)})
}

func (h *ConsoleNodesHandler) GetHostMetrics(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	rangeStr := c.DefaultQuery("range", "24h")
	rows, err := h.machineSvc.GetLoadHistory(c.Request.Context(), id, rangeStr)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		var memPct, diskPct float64
		if r.MemTotal > 0 {
			memPct = math.Round((float64(r.MemUsed)/float64(r.MemTotal))*10000) / 100
		}
		if r.DiskTotal > 0 {
			diskPct = math.Round((float64(r.DiskUsed)/float64(r.DiskTotal))*10000) / 100
		}
		out = append(out, gin.H{
			"recorded_at":   r.RecordedAt,
			"cpu":           r.CPU,
			"mem_percent":   memPct,
			"disk_percent":  diskPct,
			"net_in_speed":  derefFloat64(r.NetInSpeed),
			"net_out_speed": derefFloat64(r.NetOutSpeed),
		})
	}
	resp.OK(c, out)
}

func formatConsoleNode(n nodesvc.ServerWithStatus) gin.H {
	groupIDs := n.GroupIDs.Int64s()
	if groupIDs == nil {
		groupIDs = []int64{}
	}
	routeIDs := []int64(n.RouteIDs)
	if routeIDs == nil {
		routeIDs = []int64{}
	}
	tags := []string(n.Tags)
	if tags == nil {
		tags = []string{}
	}
	var psMap map[string]any
	if n.ProtocolSettings != nil {
		psMap = n.ProtocolSettings.AsMap()
	}
	if psMap == nil {
		psMap = map[string]any{}
	}
	statusCode := 0
	if n.IsOnline {
		statusCode = 1
	}

	return gin.H{
		"id":                n.ID,
		"code":              n.Code,
		"type":              n.Type,
		"name":              n.Name,
		"host":              n.Host,
		"port":              n.Port,
		"server_port":       n.ServerPort,
		"parent_id":         n.ParentID,
		"machine_id":        n.MachineID,
		"group_ids":         groupIDs,
		"route_ids":         routeIDs,
		"tags":              tags,
		"rate":              n.Rate,
		"dynamic_rate":      n.RateTimeEnable,
		"rate_time_ranges":  toWireRateTimeRanges(n.RateTimeRanges),
		"show":              n.Show,
		"enabled":           n.IsEnabled(),
		"sort":              derefInt(n.Sort),
		"u":                 n.U,
		"d":                 n.D,
		"traffic_limit":     derefInt64(n.TransferEnable),
		"online_users":      n.OnlineCount,
		"status":            statusCode,
		"last_check_at":     int64PtrOrNil(n.LastCheckAt),
		"load_status":       n.Load,
		"protocol_settings": psMap,
		"cert_config":       n.CertConfig,
		"custom_outbounds":  n.CustomOutbounds,
		"custom_routes":     n.CustomRoutes,
		"created_at":        n.CreatedAtUnix(),
		"updated_at":        n.UpdatedAtUnix(),
	}
}

func formatConsoleHost(m nodesvc.MachineSummary) gin.H {
	var loadStatus gin.H
	highLoad := false
	if m.LoadStatus != nil {
		ls := m.LoadStatus
		var netIn, netOut float64
		if ls.Net != nil {
			netIn = ls.Net.InSpeed
			netOut = ls.Net.OutSpeed
		}
		if ls.CPU >= 85 {
			highLoad = true
		}
		if ls.Mem.Total > 0 && float64(ls.Mem.Used)/float64(ls.Mem.Total) >= 0.90 {
			highLoad = true
		}
		loadStatus = gin.H{
			"cpu":           ls.CPU,
			"mem_total":     ls.Mem.Total,
			"mem_used":      ls.Mem.Used,
			"swap_total":    ls.Swap.Total,
			"swap_used":     ls.Swap.Used,
			"disk_total":    ls.Disk.Total,
			"disk_used":     ls.Disk.Used,
			"net_in_speed":  netIn,
			"net_out_speed": netOut,
			"updated_at":    ls.UpdatedAt,
		}
	}

	var createdAt, updatedAt int64
	if m.CreatedAt != nil && !m.CreatedAt.IsZero() {
		createdAt = m.CreatedAt.Unix()
	}
	if m.UpdatedAt != nil && !m.UpdatedAt.IsZero() {
		updatedAt = m.UpdatedAt.Unix()
	}

	return gin.H{
		"id":           m.ID,
		"name":         m.Name,
		"notes":        m.Notes,
		"is_active":    m.IsActive,
		"is_online":    m.IsOnline,
		"high_load":    highLoad,
		"nodes_count":  m.NodesCount,
		"last_seen_at": m.LastSeenAt,
		"load_status":  loadStatus,
		"created_at":   createdAt,
		"updated_at":   updatedAt,
	}
}
