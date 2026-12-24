package middleware

import (
	"net"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/stealth"
	"yabox/pkg/crypto"
)

// ClientBridgeMatcher evaluates legacy_bridge.client_bridge access gates
// (enabled/sunset_at, allowed_hosts, allowed_cidrs, allowed_user_agents, require_header/require_value).
type ClientBridgeMatcher struct {
	cfg       *config.Config
	cidrs     []*net.IPNet
	responder *stealth.Responder
}

// NewClientBridgeMatcher parses configured client_bridge CIDRs and returns a matcher.
func NewClientBridgeMatcher(cfg *config.Config, responder *stealth.Responder) (*ClientBridgeMatcher, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	cidrs, err := cfg.ParsedClientBridgeCIDRs()
	if err != nil {
		return nil, err
	}
	return &ClientBridgeMatcher{
		cfg:       cfg,
		cidrs:     cidrs,
		responder: responder,
	}, nil
}

// Allows reports whether request c satisfies all configured client_bridge gates at time now.
func (m *ClientBridgeMatcher) Allows(c *gin.Context, now time.Time) bool {
	if m == nil || m.cfg == nil {
		return false
	}
	cb := m.cfg.LegacyBridge.ClientBridge
	if !m.cfg.IsClientBridgeActive(now) {
		return false
	}
	if !matchesAllowedHost(c.Request.Host, cb.AllowedHosts) {
		return false
	}
	if !stealth.IsIPAllowed(c.ClientIP(), m.cidrs) {
		return false
	}
	if !matchesAllowedUserAgent(c.GetHeader("User-Agent"), cb.AllowedUserAgents) {
		return false
	}
	if hdr := strings.TrimSpace(cb.RequireHeader); hdr != "" {
		got := c.GetHeader(hdr)
		if cb.RequireValue != "" {
			if !crypto.ConstantTimeEqual(got, cb.RequireValue) {
				return false
			}
		} else if strings.TrimSpace(got) == "" {
			return false
		}
	}
	return true
}

// Gate returns a Gin middleware enforcing legacy_bridge.client_bridge gates.
// Any gate mismatch returns byte-for-byte stealth.NeutralNotFound (404).
func (m *ClientBridgeMatcher) Gate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !m.Allows(c, time.Now().UTC()) {
			m.responder.NeutralNotFound(c)
			return
		}
		c.Next()
	}
}

// ClientBridgeGate builds a standalone Gin middleware enforcing legacy_bridge.client_bridge gates.
// Returns byte-for-byte stealth.NeutralNotFound (404) on any gate mismatch or invalid CIDR configuration.
func ClientBridgeGate(cfg *config.Config, responder *stealth.Responder) gin.HandlerFunc {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	matcher, err := NewClientBridgeMatcher(cfg, responder)
	if err != nil {
		return func(c *gin.Context) {
			responder.NeutralNotFound(c)
		}
	}
	return matcher.Gate()
}

// matchesAllowedUserAgent enforces allowed_user_agents matching:
//   - When allowed is empty: permits any User-Agent.
//   - When non-empty: trims User-Agent and matches if reqUA equals (constant-time) OR
//     contains any non-empty configured entry (supporting both full encrypted UAs and prefixes/tokens).
func matchesAllowedUserAgent(reqUA string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	ua := strings.TrimSpace(reqUA)
	if ua == "" {
		return false
	}
	for _, raw := range allowed {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		if crypto.ConstantTimeEqual(ua, pat) || strings.Contains(ua, pat) {
			return true
		}
	}
	return false
}
