package handler

import (
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/stealth"
)

// LegacyBridgeHandler mounts opt-in, hardened Xboard/V2Board migration transition routes.
// ALL routes are DISABLED by default: when cfg.LegacyBridge.*.Enabled is false, zero routes
// are registered so Gin's NoRoute (stealth.NeutralNotFound) blackholes all legacy paths.
type LegacyBridgeHandler struct {
	cfg        *config.Config
	nodeAuth   *middleware.NodeAuthMiddleware
	subHandler *SubHandler
	nodeHandler *NodeHandler
	wsHandler  *NodeWSHandler
	clientV1   *ClientV1Handler
	responder  *stealth.Responder
}

// NewLegacyBridgeHandler constructs a LegacyBridgeHandler.
func NewLegacyBridgeHandler(
	cfg *config.Config,
	nodeAuth *middleware.NodeAuthMiddleware,
	subHandler *SubHandler,
	nodeHandler *NodeHandler,
	wsHandler *NodeWSHandler,
	responder *stealth.Responder,
) *LegacyBridgeHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	return &LegacyBridgeHandler{
		cfg:         cfg,
		nodeAuth:    nodeAuth,
		subHandler:  subHandler,
		nodeHandler: nodeHandler,
		wsHandler:   wsHandler,
		responder:   responder,
	}
}

// SetClientV1Handler attaches the Xboard V1 client compatibility handler for opt-in
// bare-origin legacy_bridge.client_bridge mounting.
func (h *LegacyBridgeHandler) SetClientV1Handler(clientV1 *ClientV1Handler) {
	h.clientV1 = clientV1
}

// RegisterRoutes mounts opt-in legacy node, subscription, and/or client bridge routes ONLY when
// explicitly enabled in config.yaml. Every registered route enforces its corresponding stealth gate
// (enabled + sunset_at + allowed_hosts + allowed_cidrs + allowed_user_agents + require_header/require_query)
// and deduplicates shared subscription routes when both sub_bridge and client_bridge are enabled.
func (h *LegacyBridgeHandler) RegisterRoutes(r gin.IRoutes) {
	if h.cfg == nil {
		return
	}
	if h.cfg.LegacyBridge.NodeBridge.Enabled && h.nodeAuth != nil && h.nodeHandler != nil {
		h.registerNodeBridge(r)
	}

	var clientMatcher *middleware.ClientBridgeMatcher
	clientEnabled := h.cfg.LegacyBridge.ClientBridge.Enabled && h.clientV1 != nil
	if clientEnabled {
		if m, err := middleware.NewClientBridgeMatcher(h.cfg, h.responder); err == nil {
			clientMatcher = m
		}
	}

	registeredSubPaths := map[string]bool{}
	if h.cfg.LegacyBridge.SubBridge.Enabled && h.nodeAuth != nil && h.subHandler != nil {
		registeredSubPaths = h.registerSubBridge(r, clientMatcher)
	}
	if clientEnabled {
		h.registerClientBridge(r, clientMatcher, registeredSubPaths)
	}
}

func (h *LegacyBridgeHandler) registerNodeBridge(r gin.IRoutes) {
	nb := h.cfg.LegacyBridge.NodeBridge

	// 1. V1 UniProxy (/api/v1/server/UniProxy/*)
	if nb.EnableV1UniProxy {
		gate := h.nodeAuth.LegacyNodeBridgeGate("legacy_v1_uniproxy")
		auth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			NodeOptional: false,
			Channel:      "legacy_v1_uniproxy",
		})
		r.GET("/api/v1/server/UniProxy/config", gate, auth, h.nodeHandler.Profile)
		r.GET("/api/v1/server/UniProxy/user", gate, auth, h.nodeHandler.Roster)
		r.POST("/api/v1/server/UniProxy/push", gate, auth, h.nodeHandler.LegacyPush)
		r.POST("/api/v1/server/UniProxy/alive", gate, auth, h.nodeHandler.LegacyAlive)
		r.GET("/api/v1/server/UniProxy/alivelist", gate, auth, h.nodeHandler.PresenceList)
		r.POST("/api/v1/server/UniProxy/status", gate, auth, h.nodeHandler.LegacyStatus)
	}

	// 2. V1 Tidalab legacy bridges (/api/v1/server/{Shadowsocks,Trojan}Tidalab/*)
	if nb.EnableV1Tidalab {
		gate := h.nodeAuth.LegacyNodeBridgeGate("legacy_v1_tidalab")
		ssAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			NodeOptional:  false,
			FixedNodeType: "shadowsocks",
			Channel:       "legacy_v1_tidalab",
		})
		trojanAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			NodeOptional:  false,
			FixedNodeType: "trojan",
			Channel:       "legacy_v1_tidalab",
		})
		r.GET("/api/v1/server/ShadowsocksTidalab/user", gate, ssAuth, h.nodeHandler.Roster)
		r.POST("/api/v1/server/ShadowsocksTidalab/submit", gate, ssAuth, h.nodeHandler.LegacyPush)
		r.GET("/api/v1/server/TrojanTidalab/config", gate, trojanAuth, h.nodeHandler.Profile)
		r.GET("/api/v1/server/TrojanTidalab/user", gate, trojanAuth, h.nodeHandler.Roster)
		r.POST("/api/v1/server/TrojanTidalab/submit", gate, trojanAuth, h.nodeHandler.LegacyPush)
	}

	// 3. V2 Unified Server & Machine API (/api/v2/server/*)
	if nb.EnableV2Server {
		gate := h.nodeAuth.LegacyNodeBridgeGate("legacy_v2_server")
		optAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			NodeOptional: true,
			Channel:      "legacy_v2_server",
		})
		nodeAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			NodeOptional: false,
			Channel:      "legacy_v2_server",
		})
		machineAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			RequireMachine: true,
			NodeOptional:   true,
			Channel:        "legacy_v2_server",
		})

		r.GET("/api/v2/server/handshake", gate, optAuth, h.nodeHandler.LegacyHandshake)
		r.POST("/api/v2/server/handshake", gate, optAuth, h.nodeHandler.LegacyHandshake)
		r.GET("/api/v2/server/config", gate, nodeAuth, h.nodeHandler.Profile)
		r.GET("/api/v2/server/user", gate, nodeAuth, h.nodeHandler.Roster)
		r.POST("/api/v2/server/push", gate, nodeAuth, h.nodeHandler.LegacyPush)
		r.POST("/api/v2/server/alive", gate, nodeAuth, h.nodeHandler.LegacyAlive)
		r.GET("/api/v2/server/alivelist", gate, nodeAuth, h.nodeHandler.PresenceList)
		r.POST("/api/v2/server/status", gate, nodeAuth, h.nodeHandler.LegacyStatus)
		r.POST("/api/v2/server/report", gate, nodeAuth, h.nodeHandler.LegacyReport)

		bodyBridge := h.nodeHandler.BodyAuthBridge()
		r.POST("/api/v2/server/machine/nodes", gate, bodyBridge, machineAuth, h.nodeHandler.HostNodes)
		r.POST("/api/v2/server/machine/status", gate, bodyBridge, machineAuth, h.nodeHandler.LegacyHostStatus)
	}

	// 4. Optional Legacy WebSocket (/ws) — STILL authenticated & WS-checked BEFORE upgrade (neutral 404 on fail!)
	if nb.EnableLegacyWS && h.wsHandler != nil {
		gate := h.nodeAuth.LegacyNodeBridgeGate("legacy_ws")
		wsAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
			NodeOptional: true,
			Channel:      "legacy_ws",
		})
		r.GET("/ws", gate, wsAuth, h.wsHandler.HandleStream)
	}
}

func (h *LegacyBridgeHandler) registerSubBridge(r gin.IRoutes, clientMatcher *middleware.ClientBridgeMatcher) map[string]bool {
	sb := h.cfg.LegacyBridge.SubBridge

	paths := sb.LegacyPaths
	if len(paths) == 0 {
		paths = []string{"/s", "/api/v1/client/subscribe"}
	}

	registered := make(map[string]bool, len(paths))
	for _, rawPath := range paths {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		p = strings.TrimRight(p, "/")
		if p == "" {
			continue
		}
		if registered[p] {
			continue
		}
		registered[p] = true

		// When BOTH sub_bridge and client_bridge claim a shared subscription path,
		// use a combined OR-gate so neither bridge panics Gin or blocks the other.
		gate := h.nodeAuth.LegacySubBridgeGate()
		if clientMatcher != nil && (p == "/s" || p == "/api/v1/client/subscribe") {
			gate = h.combinedSubOrClientGate(clientMatcher)
		}

		if p == "/api/v1/client/subscribe" || strings.HasSuffix(p, "/subscribe") {
			r.GET(p, gate, h.subHandler.SubscribeLegacy)
		} else {
			r.GET(p+"/:token", gate, h.subHandler.SubscribeLegacy)
		}
	}
	return registered
}

func (h *LegacyBridgeHandler) combinedSubOrClientGate(clientMatcher *middleware.ClientBridgeMatcher) gin.HandlerFunc {
	return func(c *gin.Context) {
		now := time.Now().UTC()
		if (h.nodeAuth != nil && h.nodeAuth.AllowsSubBridge(c, now)) ||
			(clientMatcher != nil && clientMatcher.Allows(c, now)) {
			c.Next()
			return
		}
		h.responder.NeutralNotFound(c)
	}
}

func (h *LegacyBridgeHandler) registerClientBridge(r gin.IRoutes, clientMatcher *middleware.ClientBridgeMatcher, skipSubPaths map[string]bool) {
	cb := h.cfg.LegacyBridge.ClientBridge
	if len(cb.AllowedHosts) == 0 && len(cb.AllowedCIDRs) == 0 && len(cb.AllowedUserAgents) == 0 && strings.TrimSpace(cb.RequireHeader) == "" {
		slog.Warn("legacy_bridge.client_bridge enabled without host/CIDR/User-Agent/header gates; consider setting allowed_user_agents or routes.client_prefix for zero-FOFA stealth")
	}

	var gate gin.HandlerFunc
	if clientMatcher != nil {
		gate = clientMatcher.Gate()
	} else {
		gate = middleware.ClientBridgeGate(h.cfg, h.responder)
	}

	var baseGroup *gin.RouterGroup
	switch typed := r.(type) {
	case *gin.Engine:
		baseGroup = typed.Group("")
	case *gin.RouterGroup:
		baseGroup = typed
	default:
		return
	}

	h.clientV1.RegisterRoutes(baseGroup, ClientV1MountOptions{
		IncludeSubRoutes: true,
		IsLegacyBridge:   true,
		SkipSubPaths:     skipSubPaths,
		GateMiddleware:   gate,
	})
}
