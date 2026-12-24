package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/stealth"
	"yabox/pkg/resp"
)

// NodeHandler serves native stealth Edge HTTP endpoints ({node}/*) and provides
// shared protocol handlers for opt-in legacy bridge routes.
// ALL endpoints authenticate BEFORE request body validation and return neutral 404 on failure.
type NodeHandler struct {
	cfg        *config.Config
	settings   protocol.SettingReader
	serverSvc  *nodesvc.ServerService
	machineSvc *nodesvc.MachineService
	deviceSvc  *nodesvc.DeviceStateService
	syncSvc    *nodesvc.NodeSyncService
	traffic    nodesvc.TrafficRecorder
	nodeAuth   *middleware.NodeAuthMiddleware
	responder  *stealth.Responder
}

// NewNodeHandler constructs a NodeHandler.
func NewNodeHandler(
	cfg *config.Config,
	settings protocol.SettingReader,
	serverSvc *nodesvc.ServerService,
	machineSvc *nodesvc.MachineService,
	deviceSvc *nodesvc.DeviceStateService,
	syncSvc *nodesvc.NodeSyncService,
	traffic nodesvc.TrafficRecorder,
	nodeAuth *middleware.NodeAuthMiddleware,
	responder *stealth.Responder,
) *NodeHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	return &NodeHandler{
		cfg:        cfg,
		settings:   settings,
		serverSvc:  serverSvc,
		machineSvc: machineSvc,
		deviceSvc:  deviceSvc,
		syncSvc:    syncSvc,
		traffic:    traffic,
		nodeAuth:   nodeAuth,
		responder:  responder,
	}
}

// RegisterRoutes mounts all native stealth Edge HTTP routes under {node} (default /edge).
func (h *NodeHandler) RegisterRoutes(rg *gin.RouterGroup) {
	optAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
		NodeOptional: true,
		Channel:      "yabox_edge_http",
	})
	nodeAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
		NodeOptional: false,
		Channel:      "yabox_edge_http",
	})
	hostAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
		RequireMachine: true,
		NodeOptional:   true,
		Channel:        "yabox_edge_http",
	})

	rg.GET("/handshake", optAuth, h.Handshake)
	rg.POST("/handshake", optAuth, h.Handshake)
	rg.GET("/profile", nodeAuth, h.Profile)
	rg.GET("/roster", nodeAuth, h.Roster)
	rg.POST("/telemetry", nodeAuth, h.Telemetry)
	rg.POST("/presence", nodeAuth, h.PresencePush)
	rg.GET("/presence", nodeAuth, h.PresenceList)
	rg.POST("/health", nodeAuth, h.Health)
	rg.POST("/report", nodeAuth, h.Report)

	// Support both /host/status (brief) and /host/health (API_SPEC §6) cleanly.
	rg.GET("/host/nodes", h.BodyAuthBridge(), hostAuth, h.HostNodes)
	rg.POST("/host/nodes", h.BodyAuthBridge(), hostAuth, h.HostNodes)
	rg.POST("/host/status", h.BodyAuthBridge(), hostAuth, h.HostStatus)
	rg.POST("/host/health", h.BodyAuthBridge(), hostAuth, h.HostStatus)

	// Stealth-prefixed V2bX / UniProxy V1 & V2 compatibility routes under {node_prefix}.
	// Stock unmodified V2bX binaries (ApiHost: "https://panel.example.com{node_prefix}")
	// join paths directly via resty (baseURL + "/api/v1/server/UniProxy/..."), allowing
	// 100% direct docking with ZERO sidecar while root /api/v1/* stays 404-masked (0 FOFA leaks).
	// Every route enforces auth-before-validation returning byte-for-byte neutral 404 on failure.
	rg.GET("/api/v1/server/UniProxy/config", nodeAuth, h.Profile)
	rg.GET("/api/v1/server/UniProxy/user", nodeAuth, h.Roster)
	rg.POST("/api/v1/server/UniProxy/push", nodeAuth, h.LegacyPush)
	rg.POST("/api/v1/server/UniProxy/alive", nodeAuth, h.LegacyAlive)
	rg.GET("/api/v1/server/UniProxy/alivelist", nodeAuth, h.PresenceList)
	rg.POST("/api/v1/server/UniProxy/status", nodeAuth, h.LegacyStatus)

	rg.GET("/api/v2/server/handshake", optAuth, h.Handshake)
	rg.POST("/api/v2/server/handshake", optAuth, h.Handshake)
	rg.GET("/api/v2/server/config", nodeAuth, h.Profile)
	rg.GET("/api/v2/server/user", nodeAuth, h.Roster)
	rg.POST("/api/v2/server/push", nodeAuth, h.LegacyPush)
	rg.POST("/api/v2/server/alive", nodeAuth, h.LegacyAlive)
	rg.GET("/api/v2/server/alivelist", nodeAuth, h.PresenceList)
	rg.POST("/api/v2/server/status", nodeAuth, h.LegacyStatus)
	rg.POST("/api/v2/server/report", nodeAuth, h.LegacyReport)
	rg.GET("/api/v2/server/machine/nodes", h.BodyAuthBridge(), hostAuth, h.HostNodes)
	rg.POST("/api/v2/server/machine/nodes", h.BodyAuthBridge(), hostAuth, h.HostNodes)
	rg.POST("/api/v2/server/machine/status", h.BodyAuthBridge(), hostAuth, h.LegacyHostStatus)
}

// BodyAuthBridge safely peeks small JSON POST bodies on machine/host endpoints to support
// agents that pass machine_id / token in the JSON body instead of headers/query params,
// preserving the body for downstream handlers before EdgeAuth runs.
func (h *NodeHandler) BodyAuthBridge() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil || c.Request.Method != http.MethodPost {
			c.Next()
			return
		}
		if c.GetHeader("X-Edge-Token") != "" && c.GetHeader("X-Machine-Id") != "" {
			c.Next()
			return
		}
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if err != nil {
			c.Next()
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewBuffer(raw))

		var bodyMap map[string]any
		if json.Unmarshal(raw, &bodyMap) == nil {
			if c.GetHeader("X-Edge-Token") == "" && c.Query("token") == "" {
				if tok, ok := bodyMap["token"].(string); ok && strings.TrimSpace(tok) != "" {
					c.Request.Header.Set("X-Edge-Token", strings.TrimSpace(tok))
				}
			}
			if c.GetHeader("X-Machine-Id") == "" && c.Query("machine_id") == "" {
				if mid := jsonScalarToString(bodyMap["machine_id"]); mid != "" {
					c.Request.Header.Set("X-Machine-Id", mid)
				}
			}
			if c.GetHeader("X-Node-Id") == "" && c.Query("node_id") == "" {
				if nid := jsonScalarToString(bodyMap["node_id"]); nid != "" {
					c.Request.Header.Set("X-Node-Id", nid)
				}
			}
		}
		c.Next()
	}
}

// Handshake serves GET|POST {node}/handshake returning WebSocket capability and endpoint URL.
func (h *NodeHandler) Handshake(c *gin.Context) {
	h.serveHandshake(c, h.cfg.Routes.NodePrefix+"/stream")
}

// LegacyHandshake serves GET|POST /api/v2/server/handshake on the opt-in bridge.
func (h *NodeHandler) LegacyHandshake(c *gin.Context) {
	wsPath := h.cfg.Routes.NodePrefix + "/stream"
	if h.cfg.LegacyBridge.NodeBridge.EnableLegacyWS {
		wsPath = "/ws"
	}
	h.serveHandshake(c, wsPath)
}

func (h *NodeHandler) serveHandshake(c *gin.Context, defaultWSPath string) {
	ctx := c.Request.Context()
	if node := middleware.CurrentNode(c); node != nil && h.serverSvc != nil {
		h.serverSvc.TouchNode(ctx, node.ID, middleware.NodeSyncChannel(c))
	}

	wsEnabled := true
	if h.settings != nil {
		wsEnabled = h.settings.GetBool(ctx, "server_ws_enable", true)
	}
	if wsEnabled && h.syncSvc != nil && !h.syncSvc.IsWSActive(ctx) {
		wsEnabled = false
	}

	if !wsEnabled {
		c.JSON(http.StatusOK, gin.H{
			"websocket": gin.H{"enabled": false},
		})
		return
	}

	wsURL := ""
	if h.settings != nil {
		wsURL = strings.TrimSpace(h.settings.GetString(ctx, "server_ws_url", ""))
	}
	if wsURL == "" {
		origin := buildRequestOrigin(c)
		switch {
		case strings.HasPrefix(origin, "https://"):
			wsURL = "wss://" + strings.TrimPrefix(origin, "https://") + defaultWSPath
		case strings.HasPrefix(origin, "http://"):
			wsURL = "ws://" + strings.TrimPrefix(origin, "http://") + defaultWSPath
		default:
			scheme := "ws"
			if isHTTPSRequest(c) {
				scheme = "wss"
			}
			wsURL = scheme + "://" + c.Request.Host + defaultWSPath
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"websocket": gin.H{
			"enabled": true,
			"ws_url":  wsURL,
		},
	})
}

// Profile serves GET {node}/profile (and legacy /config) with ETag / 304 support across all 11 protocols.
func (h *NodeHandler) Profile(c *gin.Context) {
	node := middleware.CurrentNode(c)
	if node == nil || h.serverSvc == nil {
		h.responder.NeutralNotFound(c)
		return
	}
	ctx := c.Request.Context()
	h.serverSvc.TouchNode(ctx, node.ID, middleware.NodeSyncChannel(c))

	_, etag, raw, err := h.serverSvc.BuildNodeProfile(ctx, node, true)
	if err != nil {
		resp.InternalError(c, "Failed to build node profile")
		return
	}
	if protocol.MatchesIfNoneMatch(c.GetHeader("If-None-Match"), etag) {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}
	c.Header("ETag", etag)
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// Roster serves GET {node}/roster (and legacy /user) with ETag / 304 support.
func (h *NodeHandler) Roster(c *gin.Context) {
	node := middleware.CurrentNode(c)
	if node == nil || h.serverSvc == nil {
		h.responder.NeutralNotFound(c)
		return
	}
	ctx := c.Request.Context()
	h.serverSvc.TouchNode(ctx, node.ID, middleware.NodeSyncChannel(c))

	users, err := h.serverSvc.AvailableUsersForServer(ctx, node)
	if err != nil {
		resp.InternalError(c, "Failed to fetch node users")
		return
	}
	etag, raw, err := h.serverSvc.ComputeUsersETag(users)
	if err != nil {
		resp.InternalError(c, "Failed to serialize node users")
		return
	}
	if protocol.MatchesIfNoneMatch(c.GetHeader("If-None-Match"), etag) {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}
	c.Header("ETag", etag)
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// Telemetry serves POST {node}/telemetry accepting {"<uid>": [uploadBytes, downloadBytes]}.
func (h *NodeHandler) Telemetry(c *gin.Context) {
	if !h.processTrafficPush(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// LegacyPush serves POST .../push returning {"data": true}.
func (h *NodeHandler) LegacyPush(c *gin.Context) {
	if !h.processTrafficPush(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": true})
}

func (h *NodeHandler) processTrafficPush(c *gin.Context) bool {
	node := middleware.CurrentNode(c)
	if node == nil || h.serverSvc == nil {
		h.responder.NeutralNotFound(c)
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20))
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Unable to read payload")
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	deltas, reportedUsers, err := nodesvc.ParseTrafficPayloadWithCount(raw)
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid telemetry payload")
		return false
	}
	ctx := c.Request.Context()
	h.serverSvc.TouchNode(ctx, node.ID, middleware.NodeSyncChannel(c))
	// Record total reported online users (including [0, 0] entries V2bX submits for zero-traffic
	// online sessions), while only enqueueing non-zero byte deltas for traffic billing.
	h.serverSvc.RecordNodePush(ctx, node.ID, reportedUsers)

	if h.traffic != nil && len(deltas) > 0 {
		rate := protocol.ResolveCurrentRate(node, time.Now())
		h.traffic.EnqueueTraffic(node, rate, deltas)
	}
	return true
}

// PresencePush serves POST {node}/presence accepting {"<uid>": ["ip1", "ip2"]}.
func (h *NodeHandler) PresencePush(c *gin.Context) {
	if !h.processAlivePush(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// LegacyAlive serves POST .../alive returning {"data": true}.
func (h *NodeHandler) LegacyAlive(c *gin.Context) {
	if !h.processAlivePush(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": true})
}

func (h *NodeHandler) processAlivePush(c *gin.Context) bool {
	node := middleware.CurrentNode(c)
	if node == nil || h.deviceSvc == nil {
		h.responder.NeutralNotFound(c)
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20))
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Unable to read payload")
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	aliveMap, err := nodesvc.ParseAlivePayload(raw)
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid presence payload")
		return false
	}
	ctx := c.Request.Context()
	if h.serverSvc != nil {
		h.serverSvc.TouchNode(ctx, node.ID, middleware.NodeSyncChannel(c))
	}
	if _, err := h.deviceSvc.ReportNodeAlive(ctx, node.ID, aliveMap); err != nil {
		resp.InternalError(c, "Failed to update device state")
		return false
	}
	return true
}

// PresenceList serves GET {node}/presence (and legacy GET .../alivelist) returning {"alive": {"<uid>": count}}.
func (h *NodeHandler) PresenceList(c *gin.Context) {
	node := middleware.CurrentNode(c)
	if node == nil || h.deviceSvc == nil {
		h.responder.NeutralNotFound(c)
		return
	}
	ctx := c.Request.Context()
	if h.serverSvc != nil {
		h.serverSvc.TouchNode(ctx, node.ID, middleware.NodeSyncChannel(c))
	}
	counts, err := h.deviceSvc.GetAliveList(ctx, node)
	if err != nil {
		resp.InternalError(c, "Failed to read device state")
		return
	}
	aliveStrMap := make(map[string]int, len(counts))
	for uid, cnt := range counts {
		aliveStrMap[strconv.FormatInt(uid, 10)] = cnt
	}
	c.JSON(http.StatusOK, gin.H{"alive": aliveStrMap})
}

// Health serves POST {node}/health accepting {cpu, mem, swap, disk, kernel_status}.
func (h *NodeHandler) Health(c *gin.Context) {
	if !h.processNodeHealth(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// LegacyStatus serves POST .../status returning Xboard's legacy {"code": 0, "message": "success", "data": true}.
func (h *NodeHandler) LegacyStatus(c *gin.Context) {
	if !h.processNodeHealth(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": true})
}

func (h *NodeHandler) processNodeHealth(c *gin.Context) bool {
	node := middleware.CurrentNode(c)
	if node == nil || h.serverSvc == nil {
		h.responder.NeutralNotFound(c)
		return false
	}
	var payload map[string]any
	if err := c.ShouldBindJSON(&payload); err != nil && !errors.Is(err, io.EOF) {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid health payload")
		return false
	}
	h.serverSvc.RecordNodeStatus(c.Request.Context(), node.ID, payload, nil, middleware.NodeSyncChannel(c))
	return true
}

// Report serves POST {node}/report accepting combined {traffic?, alive?, online?, status?, metrics?}.
func (h *NodeHandler) Report(c *gin.Context) {
	if !h.processCombinedReport(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// LegacyReport serves POST /api/v2/server/report returning {"data": true}.
func (h *NodeHandler) LegacyReport(c *gin.Context) {
	if !h.processCombinedReport(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": true})
}

func (h *NodeHandler) processCombinedReport(c *gin.Context) bool {
	node := middleware.CurrentNode(c)
	if node == nil || h.serverSvc == nil {
		h.responder.NeutralNotFound(c)
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20))
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Unable to read report")
		return false
	}
	var body struct {
		Traffic json.RawMessage `json:"traffic"`
		Alive   json.RawMessage `json:"alive"`
		Online  map[string]any  `json:"online"`
		Status  map[string]any  `json:"status"`
		Metrics map[string]any  `json:"metrics"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid report payload")
		return false
	}

	ctx := c.Request.Context()
	ch := middleware.NodeSyncChannel(c)
	h.serverSvc.TouchNode(ctx, node.ID, ch)

	if len(body.Traffic) > 0 && string(body.Traffic) != "null" {
		if deltas, reportedUsers, err := nodesvc.ParseTrafficPayloadWithCount(body.Traffic); err == nil && reportedUsers > 0 {
			h.serverSvc.RecordNodePush(ctx, node.ID, reportedUsers)
			if h.traffic != nil && len(deltas) > 0 {
				rate := protocol.ResolveCurrentRate(node, time.Now())
				h.traffic.EnqueueTraffic(node, rate, deltas)
			}
		}
	}
	if len(body.Alive) > 0 && string(body.Alive) != "null" && h.deviceSvc != nil {
		if aliveMap, err := nodesvc.ParseAlivePayload(body.Alive); err == nil {
			_, _ = h.deviceSvc.ReportNodeAlive(ctx, node.ID, aliveMap)
		}
	}
	if len(body.Online) > 0 {
		h.serverSvc.RecordNodePush(ctx, node.ID, len(body.Online))
	}
	if len(body.Status) > 0 || len(body.Metrics) > 0 {
		h.serverSvc.RecordNodeStatus(ctx, node.ID, body.Status, body.Metrics, ch)
	}
	return true
}

// HostNodes serves GET|POST {node}/host/nodes (and legacy /api/v2/server/machine/nodes).
func (h *NodeHandler) HostNodes(c *gin.Context) {
	machine := middleware.CurrentMachine(c)
	if machine == nil || h.machineSvc == nil {
		h.responder.NeutralNotFound(c)
		return
	}
	ctx := c.Request.Context()
	nodes, err := h.machineSvc.ListMachineNodes(ctx, machine.ID, true)
	if err != nil {
		resp.InternalError(c, "Failed to list machine nodes")
		return
	}
	ch := middleware.NodeSyncChannel(c)
	items := make([]map[string]any, 0, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		if h.serverSvc != nil {
			h.serverSvc.TouchNode(ctx, n.ID, ch)
		}
		entry := map[string]any{
			"id":          n.ID,
			"type":        n.Type,
			"name":        n.Name,
			"server_port": n.ServerPort,
		}
		if h.serverSvc != nil {
			if cfgMap, _, _, err := h.serverSvc.BuildNodeProfile(ctx, n, true); err == nil {
				entry["config"] = cfgMap
			}
		}
		items = append(items, entry)
	}
	c.JSON(http.StatusOK, gin.H{"nodes": items})
}

// HostStatus serves POST {node}/host/status & {node}/host/health.
func (h *NodeHandler) HostStatus(c *gin.Context) {
	if !h.processHostStatus(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// LegacyHostStatus serves POST /api/v2/server/machine/status returning {"data": true}.
func (h *NodeHandler) LegacyHostStatus(c *gin.Context) {
	if !h.processHostStatus(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": true})
}

func (h *NodeHandler) processHostStatus(c *gin.Context) bool {
	machine := middleware.CurrentMachine(c)
	if machine == nil || h.machineSvc == nil {
		h.responder.NeutralNotFound(c)
		return false
	}
	var status model.MachineLoadStatus
	if err := c.ShouldBindJSON(&status); err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid host status payload")
		return false
	}
	if err := h.machineSvc.ReportStatus(c.Request.Context(), machine.ID, status); err != nil {
		resp.InternalError(c, "Failed to record host status")
		return false
	}
	return true
}

func jsonScalarToString(v any) string {
	switch typed := v.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	case int:
		return strconv.Itoa(typed)
	default:
		return ""
	}
}
