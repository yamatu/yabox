package protocol

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"yabox/internal/model"
)

// Canonical proxy protocol constants matching model.Protocol*.
const (
	ProtocolShadowsocks = model.ProtocolShadowsocks
	ProtocolVMess       = model.ProtocolVMess
	ProtocolVLESS       = model.ProtocolVLESS
	ProtocolTrojan      = model.ProtocolTrojan
	ProtocolHysteria    = model.ProtocolHysteria
	ProtocolTUIC        = model.ProtocolTUIC
	ProtocolAnyTLS      = model.ProtocolAnyTLS
	ProtocolSocks       = model.ProtocolSocks
	ProtocolNaive       = model.ProtocolNaive
	ProtocolHTTP        = model.ProtocolHTTP
	ProtocolMieru       = model.ProtocolMieru
)

// ValidProtocols lists all 11 canonical proxy protocol identifiers.
var ValidProtocols = []string{
	ProtocolShadowsocks,
	ProtocolVMess,
	ProtocolVLESS,
	ProtocolTrojan,
	ProtocolHysteria,
	ProtocolTUIC,
	ProtocolAnyTLS,
	ProtocolSocks,
	ProtocolNaive,
	ProtocolHTTP,
	ProtocolMieru,
}

// NormalizeProtocol canonicalizes protocol aliases (e.g. v2ray -> vmess, hy2/hysteria2 -> hysteria).
func NormalizeProtocol(p string) string {
	return model.NormalizeServerType(p)
}

// IsValidProtocol reports whether p (after alias normalization) is one of the 11 supported protocols.
func IsValidProtocol(p string) bool {
	return model.IsValidServerType(p)
}

// SettingReader is the local structural interface satisfied by B2's SettingService.
type SettingReader interface {
	GetString(ctx context.Context, key, def string) string
	GetInt(ctx context.Context, key string, def int) int
	GetInt64(ctx context.Context, key string, def int64) int64
	GetFloat64(ctx context.Context, key string, def float64) float64
	GetBool(ctx context.Context, key string, def bool) bool
	GetJSON(ctx context.Context, key string, dst any) bool
}

// ResolvedNode holds a fully resolved proxy server ready for subscription client serialization.
type ResolvedNode struct {
	Server           *model.Server
	Parent           *model.Server
	ID               int64
	Type             string
	Name             string
	Host             string
	Port             int
	Ports            string // non-empty when port hopping is configured (e.g. "20000-30000")
	Password         string // user UUID or SS2022 "<server_key>:<user_key>"
	Rate             float64
	Tags             []string
	ProtocolSettings *model.ProtocolSettings
	IsInfoNode       bool
}

// Clone shallow-copies ResolvedNode for safe mutation (e.g. fake info nodes).
func (n *ResolvedNode) Clone() *ResolvedNode {
	if n == nil {
		return nil
	}
	cp := *n
	if len(n.Tags) > 0 {
		cp.Tags = append([]string(nil), n.Tags...)
	}
	return &cp
}

// SS2022KeySize returns (serverKeyLen, userKeyLen, true) for Shadowsocks 2022 ciphers,
// including 2022-blake3-chacha20-poly1305 (32 bytes, fixing upstream omission).
func SS2022KeySize(cipher string) (serverKeyLen int, userKeyLen int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(cipher)) {
	case "2022-blake3-aes-128-gcm":
		return 16, 16, true
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		return 32, 32, true
	default:
		return 0, 0, false
	}
}

// DeriveSS2022ServerKey computes Xboard-compatible deterministic SS2022 server_key:
// base64(md5(strconv.FormatInt(createdAtUnix, 10))[0:keyLen])
// where md5(...) is the 32-char lowercase hex digest.
func DeriveSS2022ServerKey(createdAtUnix int64, keyLen int) string {
	if keyLen <= 0 {
		return ""
	}
	sum := md5.Sum([]byte(strconv.FormatInt(createdAtUnix, 10)))
	hexDigest := hex.EncodeToString(sum[:]) // 32 ASCII bytes
	if keyLen > len(hexDigest) {
		keyLen = len(hexDigest)
	}
	return base64.StdEncoding.EncodeToString([]byte(hexDigest[:keyLen]))
}

// DeriveSS2022ServerKeyForServer computes the SS2022 server_key for a Shadowsocks server,
// honoring parent_id timestamp inheritance when parent is provided.
// Returns "" for non-SS2022 ciphers or non-Shadowsocks servers.
func DeriveSS2022ServerKeyForServer(server, parent *model.Server) string {
	if server == nil || NormalizeProtocol(server.Type) != ProtocolShadowsocks {
		return ""
	}
	if server.ProtocolSettings == nil || server.ProtocolSettings.Cipher == nil {
		return ""
	}
	keyLen, _, ok := SS2022KeySize(*server.ProtocolSettings.Cipher)
	if !ok {
		return ""
	}
	effectiveTS := server.CreatedAtUnix()
	if parent != nil && parent.CreatedAtUnix() > 0 {
		effectiveTS = parent.CreatedAtUnix()
	}
	return DeriveSS2022ServerKey(effectiveTS, keyLen)
}

// DeriveSS2022UserKey derives a user's SS2022 key component: base64(uuid[0:keyLen]).
func DeriveSS2022UserKey(userUUID string, keyLen int) string {
	if keyLen <= 0 {
		return ""
	}
	raw := userUUID
	if len(raw) > keyLen {
		raw = raw[:keyLen]
	} else if len(raw) < keyLen {
		raw += strings.Repeat("0", keyLen-len(raw))
	}
	return base64.StdEncoding.EncodeToString([]byte(raw))
}

// GenerateServerPassword builds the client credential for a server and user.
// For SS2022 servers it returns "<server_key>:<user_key>" (honoring parent_id inheritance);
// for all other protocols it returns user.UUID.
func GenerateServerPassword(server, parent *model.Server, user *model.User) string {
	if user == nil {
		return ""
	}
	if server != nil && NormalizeProtocol(server.Type) == ProtocolShadowsocks &&
		server.ProtocolSettings != nil && server.ProtocolSettings.Cipher != nil {
		if serverKeyLen, userKeyLen, ok := SS2022KeySize(*server.ProtocolSettings.Cipher); ok {
			effectiveTS := server.CreatedAtUnix()
			if parent != nil && parent.CreatedAtUnix() > 0 {
				effectiveTS = parent.CreatedAtUnix()
			}
			serverKey := DeriveSS2022ServerKey(effectiveTS, serverKeyLen)
			userKey := DeriveSS2022UserKey(user.UUID, userKeyLen)
			return serverKey + ":" + userKey
		}
	}
	return user.UUID
}

// ResolveCurrentRate computes the active traffic rate multiplier for server at now,
// properly supporting BOTH daytime ranges (e.g. 08:00-20:00) AND overnight ranges (e.g. 23:00-06:00).
func ResolveCurrentRate(server *model.Server, now time.Time) float64 {
	if server == nil {
		return 1.0
	}
	if !server.RateTimeEnable || len(server.RateTimeRanges) == 0 {
		return server.Rate
	}
	nowMin := now.Hour()*60 + now.Minute()
	for _, r := range server.RateTimeRanges {
		startMin, ok1 := parseHHMM(r.Start)
		endMin, ok2 := parseHHMM(r.End)
		if !ok1 || !ok2 {
			continue
		}
		if startMin <= endMin {
			// Same-day window (inclusive on both ends).
			if nowMin >= startMin && nowMin <= endMin {
				return r.Rate
			}
		} else {
			// Overnight window crossing midnight (e.g. 23:00 - 06:00).
			if nowMin >= startMin || nowMin <= endMin {
				return r.Rate
			}
		}
	}
	return server.Rate
}

// ResolveCurrentRateInZone resolves the dynamic rate using the provided timezone location.
func ResolveCurrentRateInZone(server *model.Server, now time.Time, loc *time.Location) float64 {
	if loc != nil {
		now = now.In(loc)
	}
	return ResolveCurrentRate(server, now)
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// PortSpec represents a parsed single port or port-hopping specification.
type PortSpec struct {
	Primary   int
	Ports     string   // canonical comma-separated range string when IsHopping is true
	IsHopping bool
	Ranges    [][2]int // inclusive [min, max] port intervals
}

// ParsePortSpec parses single ports ("443"), ranges ("20000-30000"), or comma lists ("20000-20010,25000").
func ParsePortSpec(portStr string, fallbackServerPort int) PortSpec {
	trimmed := strings.TrimSpace(portStr)
	if trimmed == "" {
		if fallbackServerPort > 0 {
			return PortSpec{Primary: fallbackServerPort, Ranges: [][2]int{{fallbackServerPort, fallbackServerPort}}}
		}
		return PortSpec{}
	}

	parts := strings.Split(trimmed, ",")
	ranges := make([][2]int, 0, len(parts))
	canonical := make([]string, 0, len(parts))
	hasRange := false

	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		if dash := strings.IndexByte(token, '-'); dash > 0 {
			lo, err1 := strconv.Atoi(strings.TrimSpace(token[:dash]))
			hi, err2 := strconv.Atoi(strings.TrimSpace(token[dash+1:]))
			if err1 != nil || err2 != nil || lo < 1 || hi > 65535 {
				continue
			}
			if lo > hi {
				lo, hi = hi, lo
			}
			ranges = append(ranges, [2]int{lo, hi})
			canonical = append(canonical, fmt.Sprintf("%d-%d", lo, hi))
			if lo != hi {
				hasRange = true
			}
		} else {
			p, err := strconv.Atoi(token)
			if err != nil || p < 1 || p > 65535 {
				continue
			}
			ranges = append(ranges, [2]int{p, p})
			canonical = append(canonical, strconv.Itoa(p))
		}
	}

	if len(ranges) == 0 {
		if fallbackServerPort > 0 {
			return PortSpec{Primary: fallbackServerPort, Ranges: [][2]int{{fallbackServerPort, fallbackServerPort}}}
		}
		return PortSpec{}
	}

	isHopping := hasRange || len(ranges) > 1
	spec := PortSpec{
		Primary:   ranges[0][0],
		IsHopping: isHopping,
		Ranges:    ranges,
	}
	if isHopping {
		spec.Ports = strings.Join(canonical, ",")
		spec.Primary = pickRandomPortFromRanges(ranges)
	}
	return spec
}

// RandomPort picks a single port from a single/range/multi-range port string.
func RandomPort(portStr string, fallback int) int {
	spec := ParsePortSpec(portStr, fallback)
	if spec.Primary > 0 {
		return spec.Primary
	}
	return fallback
}

func pickRandomPortFromRanges(ranges [][2]int) int {
	if len(ranges) == 0 {
		return 0
	}
	total := 0
	for _, r := range ranges {
		total += r[1] - r[0] + 1
	}
	if total <= 1 {
		return ranges[0][0]
	}
	offset := rand.IntN(total)
	for _, r := range ranges {
		span := r[1] - r[0] + 1
		if offset < span {
			return r[0] + offset
		}
		offset -= span
	}
	return ranges[0][0]
}

// NormalizeHopPortsForSingBox converts a port hopping spec ("20000-30000,35000")
// into Sing-box >= 1.11 server_ports format (["20000:30000", "35000:35000"]).
func NormalizeHopPortsForSingBox(ports string) []string {
	spec := ParsePortSpec(ports, 0)
	if len(spec.Ranges) == 0 {
		return nil
	}
	out := make([]string, 0, len(spec.Ranges))
	for _, r := range spec.Ranges {
		out = append(out, fmt.Sprintf("%d:%d", r[0], r[1]))
	}
	return out
}

var randomUTLSFingerprints = []string{"chrome", "firefox", "safari", "ios", "edge", "qq"}

// GetTLSFingerprint returns the effective uTLS client fingerprint when enabled.
func GetTLSFingerprint(utls *model.UTLSSettings) string {
	if utls == nil || !utls.Enabled {
		return ""
	}
	fp := strings.TrimSpace(utls.Fingerprint)
	if fp == "" {
		return "chrome"
	}
	if strings.EqualFold(fp, "random") {
		return randomUTLSFingerprints[rand.IntN(len(randomUTLSFingerprints))]
	}
	return fp
}

// ToMihomoECHConfig strips PEM headers and whitespace from an ECH config string
// so ClashMeta/Mihomo receives raw base64 ECHConfigList.
func ToMihomoECHConfig(raw string) string {
	s := strings.ReplaceAll(raw, "-----BEGIN ECH CONFIGS-----", "")
	s = strings.ReplaceAll(s, "-----END ECH CONFIGS-----", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}

// ToSingBoxECHConfig ensures an ECH config string is properly formatted as a PEM block
// when raw base64 is passed, or preserves an existing PEM block.
func ToSingBoxECHConfig(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "BEGIN ECH CONFIGS") {
		return trimmed
	}
	return "-----BEGIN ECH CONFIGS-----\n" + trimmed + "\n-----END ECH CONFIGS-----"
}

// FormatTraffic renders byte counts in human-readable units (B / KB / MB / GB / TB).
func FormatTraffic(b int64) string {
	if b < 0 {
		b = 0
	}
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
		tb = gb * 1024
	)
	switch {
	case b >= tb:
		return fmt.Sprintf("%.2f TB", float64(b)/float64(tb))
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.2f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// NeutralBrandName returns a clean, non-fingerprinting profile name.
// It explicitly strips legacy "XBoard", "Xboard", "V2Board", and "Yabox" identifiers,
// falling back to fallback (or "Profile").
func NeutralBrandName(appName, fallback string) string {
	clean := sanitizeBrand(appName)
	if clean != "" {
		return clean
	}
	if fb := sanitizeBrand(fallback); fb != "" {
		return fb
	}
	return "Profile"
}

func sanitizeBrand(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "xboard") || strings.Contains(lower, "v2board") || strings.Contains(lower, "yabox") {
		return ""
	}
	return trimmed
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func intVal(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func mapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch typed := v.(type) {
	case string:
		return typed
	case []string:
		if len(typed) > 0 {
			return typed[0]
		}
	case []any:
		if len(typed) > 0 {
			if s, ok := typed[0].(string); ok {
				return s
			}
		}
	default:
		return fmt.Sprint(typed)
	}
	return ""
}

func mapNestedString(m map[string]any, outer, inner string) string {
	if m == nil {
		return ""
	}
	sub, ok := m[outer]
	if !ok || sub == nil {
		return ""
	}
	if subMap, ok := sub.(map[string]any); ok {
		return mapString(subMap, inner)
	}
	return ""
}

func mapInt(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch typed := v.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(typed))
		return n
	default:
		return 0
	}
}
