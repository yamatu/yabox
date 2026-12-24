package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/nodesvc"
	"yabox/internal/stealth"
)

// NodeWSHandler handles WebSocket upgrades for real-time node & host-machine synchronization
// ({node}/stream and optionally gated /ws on the legacy bridge).
// Authentication AND WebSocket upgrade header checks happen strictly BEFORE upgrade:
// unauthenticated or plain HTTP requests always receive exact neutral 404 (NEVER 400 workerman!).
type NodeWSHandler struct {
	cfg       *config.Config
	nodeAuth  *middleware.NodeAuthMiddleware
	syncSvc   *nodesvc.NodeSyncService
	responder *stealth.Responder
	upgrader  websocket.Upgrader
}

// NewNodeWSHandler creates a NodeWSHandler.
func NewNodeWSHandler(
	cfg *config.Config,
	nodeAuth *middleware.NodeAuthMiddleware,
	syncSvc *nodesvc.NodeSyncService,
	responder *stealth.Responder,
) *NodeWSHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	return &NodeWSHandler{
		cfg:       cfg,
		nodeAuth:  nodeAuth,
		syncSvc:   syncSvc,
		responder: responder,
		upgrader: websocket.Upgrader{
			HandshakeTimeout: 10 * time.Second,
			ReadBufferSize:   8192,
			WriteBufferSize:  8192,
			CheckOrigin: func(r *http.Request) bool {
				// Authenticated node/machine daemons do not carry browser Origin headers;
				// authentication is strictly enforced before Upgrade is ever called.
				return true
			},
		},
	}
}

// RegisterRoutes mounts GET {node}/stream (and stealth-prefixed {node}/ws) under the {node} router group.
func (h *NodeWSHandler) RegisterRoutes(rg *gin.RouterGroup) {
	wsAuth := h.nodeAuth.EdgeAuth(middleware.NodeAuthOptions{
		NodeOptional: true, // allows both single-node (node_id) and machine-mode (machine_id without node_id)
		Channel:      "yabox_edge_ws",
	})
	rg.GET("/stream", wsAuth, h.HandleStream)
	rg.GET("/ws", wsAuth, h.HandleStream)
}

// HandleStream verifies authenticated node/machine identity and WebSocket upgrade headers
// BEFORE upgrading the connection. Any failure returns neutral 404.
func (h *NodeWSHandler) HandleStream(c *gin.Context) {
	node := middleware.CurrentNode(c)
	machine := middleware.CurrentMachine(c)
	if (node == nil && machine == nil) || h.syncSvc == nil {
		h.responder.NeutralNotFound(c)
		return
	}

	// Non-WebSocket HTTP probes receive exact neutral 404 — NEVER 400 workerman!
	if !websocket.IsWebSocketUpgrade(c.Request) {
		h.responder.NeutralNotFound(c)
		return
	}

	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}

	channel := middleware.NodeSyncChannel(c)
	if channel == "" {
		channel = "yabox_edge_ws"
	}
	h.syncSvc.ServeConn(c.Request.Context(), conn, node, machine, channel)
}
