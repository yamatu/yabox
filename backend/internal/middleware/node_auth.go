package middleware

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/stealth"
	"yabox/pkg/crypto"
)

const (
	ctxKeyNode        = "yabox.node.server"
	ctxKeyMachine     = "yabox.node.machine"
	ctxKeyNodeMode    = "yabox.node.mode"
	ctxKeySyncChannel = "yabox.node.channel"

	NodeModeSingle  = "single"
	NodeModeMachine = "machine"
)

// NodeAuthOptions configures EdgeAuth behavior per route.
type NodeAuthOptions struct {
	NodeOptional   bool   // true for handshake / host-level routes where node_id may be omitted
	RequireMachine bool   // true for host/* routes requiring machine_id + machine token
	FixedNodeType  string // optional forced protocol type (e.g. legacy Tidalab bridges)
	Channel        string // telemetry label: yabox_edge_http | yabox_edge_ws | legacy_v1_uniproxy | legacy_v2_server | legacy_ws
}

// CurrentNode returns the authenticated proxy node stored on c, or nil.
func CurrentNode(c *gin.Context) *model.Server {
	if c == nil {
		return nil
	}
	v, ok := c.Get(ctxKeyNode)
	if !ok {
		return nil
	}
	s, _ := v.(*model.Server)
	return s
}

// CurrentMachine returns the authenticated host machine stored on c, or nil.
func CurrentMachine(c *gin.Context) *model.ServerMachine {
	if c == nil {
		return nil
	}
	v, ok := c.Get(ctxKeyMachine)
	if !ok {
		return nil
	}
	m, _ := v.(*model.ServerMachine)
	return m
}

// NodeAuthMode returns "single" or "machine" for an authenticated node request.
func NodeAuthMode(c *gin.Context) string {
	if c == nil {
		return ""
	}
	v, _ := c.Get(ctxKeyNodeMode)
	s, _ := v.(string)
	return s
}

// NodeSyncChannel returns the sync channel tag recorded by EdgeAuth or LegacyNodeBridgeGate.
func NodeSyncChannel(c *gin.Context) string {
	if c == nil {
		return ""
	}
	v, _ := c.Get(ctxKeySyncChannel)
	s, _ := v.(string)
	return s
}

// SetNodeContext attaches authenticated node/machine objects to c.
func SetNodeContext(c *gin.Context, node *model.Server, machine *model.ServerMachine, mode, channel string) {
	if node != nil {
		c.Set(ctxKeyNode, node)
	}
	if machine != nil {
		c.Set(ctxKeyMachine, machine)
	}
	if mode != "" {
		c.Set(ctxKeyNodeMode, mode)
	}
	if channel != "" {
		c.Set(ctxKeySyncChannel, channel)
	}
}

// NodeAuthMiddleware implements strict auth-before-validation for native {node}/*
// endpoints and host/CIDR/header-gated legacy migration bridges.
// Every failure returns exact stealth.NeutralNotFound (404), never 422 or 400.
type NodeAuthMiddleware struct {
	db              *gorm.DB
	cfg             *config.Config
	settings        SettingLookup
	responder       *stealth.Responder
	nodeBridgeCIDRs []*net.IPNet
}

// NewNodeAuthMiddleware constructs a NodeAuthMiddleware.
func NewNodeAuthMiddleware(db *gorm.DB, cfg *config.Config, settings SettingLookup, responder *stealth.Responder) (*NodeAuthMiddleware, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	cidrs, err := cfg.ParsedNodeBridgeCIDRs()
	if err != nil {
		return nil, err
	}
	return &NodeAuthMiddleware{
		db:              db,
		cfg:             cfg,
		settings:        settings,
		responder:       responder,
		nodeBridgeCIDRs: cidrs,
	}, nil
}

// EdgeAuth authenticates proxy nodes and host machines BEFORE any payload validation.
// Any missing/invalid credential, disabled machine, or unknown node returns NeutralNotFound.
func (m *NodeAuthMiddleware) EdgeAuth(opts NodeAuthOptions) gin.HandlerFunc {
	return func(c *gin.Context) {
		if m.db == nil {
			m.responder.NeutralNotFound(c)
			return
		}

		token := extractEdgeToken(c)
		if token == "" {
			m.responder.NeutralNotFound(c)
			return
		}

		channel := opts.Channel
		if existing := NodeSyncChannel(c); existing != "" {
			channel = existing
		}
		if channel == "" {
			channel = "yabox_edge_http"
		}

		rawMachineID := firstNonEmpty(c.GetHeader("X-Machine-Id"), c.Query("machine_id"))
		rawNodeID := firstNonEmpty(c.GetHeader("X-Node-Id"), c.Query("node_id"))
		rawNodeType := firstNonEmpty(opts.FixedNodeType, c.GetHeader("X-Node-Type"), c.Query("node_type"))

		ctx := c.Request.Context()

		// Machine mode authentication.
		if rawMachineID != "" || opts.RequireMachine {
			machineID, err := strconv.ParseInt(rawMachineID, 10, 64)
			if err != nil || machineID <= 0 {
				m.responder.NeutralNotFound(c)
				return
			}

			var machine model.ServerMachine
			if err := m.db.WithContext(ctx).First(&machine, machineID).Error; err != nil {
				m.responder.NeutralNotFound(c)
				return
			}
			if !machine.IsActive || !crypto.ConstantTimeEqual(machine.Token, token) {
				m.responder.NeutralNotFound(c)
				return
			}

			var node *model.Server
			if rawNodeID != "" {
				nodeID, err := strconv.ParseInt(rawNodeID, 10, 64)
				if err != nil || nodeID <= 0 {
					m.responder.NeutralNotFound(c)
					return
				}
				var srv model.Server
				if err := m.db.WithContext(ctx).First(&srv, nodeID).Error; err != nil {
					m.responder.NeutralNotFound(c)
					return
				}
				if srv.MachineID == nil || *srv.MachineID != machine.ID || !srv.IsEnabled() {
					m.responder.NeutralNotFound(c)
					return
				}
				node = &srv
			} else if !opts.NodeOptional {
				m.responder.NeutralNotFound(c)
				return
			}

			// Quietly update machine last_seen_at at most every 30 seconds.
			nowUnix := time.Now().Unix()
			if machine.LastSeenAt == nil || nowUnix-*machine.LastSeenAt >= 30 {
				_ = m.db.WithContext(ctx).
					Model(&model.ServerMachine{}).
					Where("id = ?", machine.ID).
					UpdateColumn("last_seen_at", nowUnix).Error
				machine.LastSeenAt = &nowUnix
			}

			SetNodeContext(c, node, &machine, NodeModeMachine, channel)
			c.Next()
			return
		}

		// Single-node mode authentication using shared server_token.
		serverToken := m.lookupServerToken(ctx)
		if serverToken == "" || !crypto.ConstantTimeEqual(serverToken, token) {
			m.responder.NeutralNotFound(c)
			return
		}

		var node *model.Server
		if rawNodeID != "" {
			srv, ok := m.resolveServer(ctx, rawNodeID, rawNodeType)
			if !ok {
				m.responder.NeutralNotFound(c)
				return
			}
			node = srv
		} else if !opts.NodeOptional {
			m.responder.NeutralNotFound(c)
			return
		}

		SetNodeContext(c, node, nil, NodeModeSingle, channel)
		c.Next()
	}
}

// LegacyNodeBridgeGate enforces host, CIDR, custom header, and sunset_at gates on
// opt-in legacy Xboard node endpoints (/api/v1/server/UniProxy/*, /api/v2/server/*, /ws).
// Any failed gate returns exact stealth.NeutralNotFound (404).
func (m *NodeAuthMiddleware) LegacyNodeBridgeGate(channel string) gin.HandlerFunc {
	return func(c *gin.Context) {
		nb := m.cfg.LegacyBridge.NodeBridge
		if !m.cfg.IsNodeBridgeActive(time.Now().UTC()) {
			m.responder.NeutralNotFound(c)
			return
		}
		if !matchesAllowedHost(c.Request.Host, nb.AllowedHosts) {
			m.responder.NeutralNotFound(c)
			return
		}
		if !stealth.IsIPAllowed(c.ClientIP(), m.nodeBridgeCIDRs) {
			m.responder.NeutralNotFound(c)
			return
		}
		if hdr := strings.TrimSpace(nb.RequireHeader); hdr != "" {
			got := c.GetHeader(hdr)
			if !crypto.ConstantTimeEqual(got, nb.RequireValue) {
				m.responder.NeutralNotFound(c)
				return
			}
		}
		if channel != "" {
			c.Set(ctxKeySyncChannel, channel)
		}
		c.Next()
	}
}

// AllowsSubBridge reports whether c satisfies legacy_bridge.sub_bridge gates at time now.
func (m *NodeAuthMiddleware) AllowsSubBridge(c *gin.Context, now time.Time) bool {
	if m == nil || m.cfg == nil {
		return false
	}
	sb := m.cfg.LegacyBridge.SubBridge
	if !m.cfg.IsSubBridgeActive(now) {
		return false
	}
	if !matchesAllowedHost(c.Request.Host, sb.AllowedHosts) {
		return false
	}
	if reqQuery := strings.TrimSpace(sb.RequireQuery); reqQuery != "" {
		if eq := strings.IndexByte(reqQuery, '='); eq > 0 {
			k := reqQuery[:eq]
			expected := reqQuery[eq+1:]
			if !crypto.ConstantTimeEqual(c.Query(k), expected) {
				return false
			}
		} else {
			if _, ok := c.GetQuery(reqQuery); !ok {
				return false
			}
		}
	}
	return true
}

// LegacySubBridgeGate enforces enabled/sunset_at, host, and optional query gates on
// opt-in legacy subscription endpoints (/s/:token, /api/v1/client/subscribe).
func (m *NodeAuthMiddleware) LegacySubBridgeGate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !m.AllowsSubBridge(c, time.Now().UTC()) {
			m.responder.NeutralNotFound(c)
			return
		}
		c.Next()
	}
}

// ClientBridgeGate enforces enabled/sunset_at, host, CIDR, User-Agent, and custom header gates
// on opt-in bare-origin legacy client bridge endpoints (/api/v1/*, /s/:token).
func (m *NodeAuthMiddleware) ClientBridgeGate() gin.HandlerFunc {
	return ClientBridgeGate(m.cfg, m.responder)
}

func (m *NodeAuthMiddleware) lookupServerToken(ctx context.Context) string {
	if m.settings != nil {
		if tok := strings.TrimSpace(m.settings.GetString(ctx, "server_token", "")); tok != "" {
			return tok
		}
	}
	var setting model.Setting
	if err := m.db.WithContext(ctx).Where("name = ?", "server_token").First(&setting).Error; err == nil && setting.Value != nil {
		return strings.Trim(strings.TrimSpace(*setting.Value), `"`)
	}
	return ""
}

func (m *NodeAuthMiddleware) resolveServer(ctx context.Context, rawNodeID, rawNodeType string) (*model.Server, bool) {
	normType := ""
	if trimmed := strings.TrimSpace(rawNodeType); trimmed != "" && !strings.EqualFold(trimmed, "v2node") {
		normType = model.NormalizeServerType(trimmed)
	}

	// 1. Direct lookup by numeric primary key id.
	if id, err := strconv.ParseInt(rawNodeID, 10, 64); err == nil && id > 0 {
		var srv model.Server
		if err := m.db.WithContext(ctx).First(&srv, id).Error; err == nil {
			if normType == "" || model.NormalizeServerType(srv.Type) == normType {
				return &srv, true
			}
		}
	}

	// 2. Fallback lookup by legacy (type, code) or unique code (supports V2Board migrated IDs).
	var candidates []model.Server
	if err := m.db.WithContext(ctx).Where("code = ?", rawNodeID).Find(&candidates).Error; err == nil {
		for i := range candidates {
			if normType == "" || model.NormalizeServerType(candidates[i].Type) == normType {
				return &candidates[i], true
			}
		}
	}

	return nil, false
}

func extractEdgeToken(c *gin.Context) string {
	if tok := strings.TrimSpace(c.GetHeader("X-Edge-Token")); tok != "" {
		return tok
	}
	if auth := strings.TrimSpace(c.GetHeader("Authorization")); auth != "" {
		return crypto.StripBearerPrefix(auth)
	}
	return strings.TrimSpace(c.Query("token"))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func matchesAllowedHost(reqHost string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	host := stealth.StripHostPort(reqHost)
	if host == "" {
		return false
	}
	for _, a := range allowed {
		if strings.EqualFold(host, stealth.StripHostPort(a)) {
			return true
		}
	}
	return false
}
