package protocol

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"yabox/internal/model"
)

// All 11 supported subscription client serializer formats.
const (
	ClientSurge        = "surge"
	ClientSurfboard    = "surfboard"
	ClientStash        = "stash"
	ClientSingBox      = "singbox"
	ClientShadowsocks  = "shadowsocks"
	ClientShadowrocket = "shadowrocket"
	ClientQuantumultX  = "quantumultx"
	ClientLoon         = "loon"
	ClientGeneral      = "general"
	ClientClashMeta    = "clashmeta"
	ClientClash        = "clash"
)

// ClientInfo describes the detected proxy client format and optional parsed semver.
type ClientInfo struct {
	Client  string // canonical Client* constant
	Name    string // raw matched client name/flag
	Version string // normalized version string (e.g. "1.12.0"), or "" if absent
	RawFlag string
}

type clientMatcher struct {
	client string
	flags  []string
}

// Exact reverse-alphabetical priority order matching Xboard ProtocolManager::matchProtocolClassName.
var clientPriorityOrder = []clientMatcher{
	{ClientSurge, []string{"surge"}},
	{ClientSurfboard, []string{"surfboard"}},
	{ClientStash, []string{"stash"}},
	{ClientSingBox, []string{"sing-box", "singbox", "hiddify", "sfm"}},
	{ClientShadowsocks, []string{"shadowsocks"}},
	{ClientShadowrocket, []string{"shadowrocket"}},
	{ClientQuantumultX, []string{"quantumult%20x", "quantumult-x", "quantumult x", "quantumultx"}},
	{ClientLoon, []string{"loon"}},
	{ClientGeneral, []string{"general", "v2rayn", "v2rayng", "passwall", "ssrplus", "sagernet"}},
	{ClientClashMeta, []string{"meta", "mihomo", "verge", "flclash", "nekobox", "clashmetaforandroid", "clash-meta", "clashmeta"}},
	{ClientClash, []string{"clash"}},
}

var (
	reNameVersion     = regexp.MustCompile(`([a-zA-Z0-9\-_]+)[/\s]+v?([0-9]+(?:\.[0-9]+){0,2})`)
	reFallbackVersion = regexp.MustCompile(`/v?(\d+(?:\.\d+){0,2})`)
	reQuerySplit      = regexp.MustCompile(`[|,｜]+`)
)

// ParseClientInfo parses ?flag= (preferred) or User-Agent header into ClientInfo
// using reverse-alphabetical priority matching and semver extraction.
func ParseClientInfo(flagParam, userAgent string) ClientInfo {
	raw := strings.TrimSpace(flagParam)
	if raw == "" {
		raw = strings.TrimSpace(userAgent)
	}
	lower := strings.ToLower(raw)

	info := ClientInfo{
		Client:  ClientGeneral,
		RawFlag: raw,
	}
	if lower == "" {
		info.Name = ClientGeneral
		return info
	}

	// Match client in exact reverse-alphabetical priority order.
	matchedFlag := ""
	for _, m := range clientPriorityOrder {
		for _, f := range m.flags {
			if strings.Contains(lower, f) {
				info.Client = m.client
				matchedFlag = f
				break
			}
		}
		if matchedFlag != "" {
			break
		}
	}

	// Extract client name & version (prefer version directly attached to a matching token).
	allMatches := reNameVersion.FindAllStringSubmatch(lower, -1)
	for _, m := range allMatches {
		if len(m) < 3 {
			continue
		}
		tokName, tokVer := m[1], m[2]
		if matchedFlag != "" && strings.Contains(tokName, matchedFlag) {
			info.Name = tokName
			info.Version = tokVer
			return info
		}
	}
	if len(allMatches) > 0 && len(allMatches[0]) >= 3 {
		info.Name = allMatches[0][1]
		info.Version = allMatches[0][2]
		return info
	}

	if matchedFlag != "" {
		info.Name = matchedFlag
	} else {
		info.Name = info.Client
	}
	if m := reFallbackVersion.FindStringSubmatch(lower); len(m) >= 2 {
		info.Version = m[1]
	}
	return info
}

// CompareSemver compares two dotted numeric versions (e.g. "1.11.0" vs "1.10").
// Returns -1 if a < b, 0 if a == b, +1 if a > b.
func CompareSemver(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemverParts(v string) [3]int {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "v")
	if idx := strings.IndexAny(s, "-+ "); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

// FilterByQuery applies ?types= and ?filter= query filters.
// Fixes upstream falsy bug: if typesParam is non-empty and not "all" and contains
// no valid protocol names, it returns an EMPTY slice (all nodes excluded) rather than unfiltered.
func FilterByQuery(nodes []*ResolvedNode, typesParam, filterParam string) ([]*ResolvedNode, int) {
	if len(nodes) == 0 {
		return nil, 0
	}
	origCount := len(nodes)
	current := nodes

	// 1. ?types= filtering
	trimmedTypes := strings.TrimSpace(typesParam)
	if trimmedTypes != "" && !strings.EqualFold(trimmedTypes, "all") {
		tokens := reQuerySplit.Split(trimmedTypes, -1)
		allowed := make(map[string]struct{}, len(tokens))
		for _, tok := range tokens {
			norm := NormalizeProtocol(tok)
			if IsValidProtocol(norm) {
				allowed[norm] = struct{}{}
			}
		}
		// Explicitly empty if no valid types matched (fixing upstream falsy bug).
		if len(allowed) == 0 {
			return nil, origCount
		}
		next := make([]*ResolvedNode, 0, len(current))
		for _, n := range current {
			if _, ok := allowed[NormalizeProtocol(n.Type)]; ok {
				next = append(next, n)
			}
		}
		current = next
	}

	// 2. ?filter= filtering (20-rune safe cap matching Xboard)
	trimmedFilter := strings.TrimSpace(filterParam)
	if trimmedFilter != "" && utf8.RuneCountInString(trimmedFilter) <= 20 {
		keywords := make([]string, 0, 4)
		for _, kw := range reQuerySplit.Split(trimmedFilter, -1) {
			if k := strings.ToLower(strings.TrimSpace(kw)); k != "" {
				keywords = append(keywords, k)
			}
		}
		if len(keywords) > 0 {
			next := make([]*ResolvedNode, 0, len(current))
			for _, n := range current {
				if matchesKeywords(n, keywords) {
					next = append(next, n)
				}
			}
			current = next
		}
	}

	return current, origCount - len(current)
}

func matchesKeywords(n *ResolvedNode, keywords []string) bool {
	lowerName := strings.ToLower(n.Name)
	for _, kw := range keywords {
		if strings.Contains(lowerName, kw) {
			return true
		}
		for _, tag := range n.Tags {
			if strings.Contains(strings.ToLower(tag), kw) {
				return true
			}
		}
	}
	return false
}

// AEAD-4 classic Shadowsocks ciphers.
var ssAEAD4 = map[string]struct{}{
	"aes-128-gcm":            {},
	"aes-192-gcm":            {},
	"aes-256-gcm":            {},
	"chacha20-ietf-poly1305": {},
}

// FilterCompatibleNodes filters nodes against the 11-client × 11-protocol capability matrix,
// properly honoring both base_version and boolean ech.enabled requirements (fixing upstream bugs!).
func FilterCompatibleNodes(client ClientInfo, nodes []*ResolvedNode) []*ResolvedNode {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]*ResolvedNode, 0, len(nodes))
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if isNodeCompatible(client, n) {
			out = append(out, n)
		}
	}
	return out
}

func isNodeCompatible(client ClientInfo, n *ResolvedNode) bool {
	proto := NormalizeProtocol(n.Type)
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	netType := strings.ToLower(strings.TrimSpace(strVal(ps.Network)))
	if netType == "" {
		netType = "tcp"
	}
	tlsMode := ps.TLSModeInt()
	echEnabled := isECHEnabled(ps)
	cipher := strings.ToLower(strings.TrimSpace(strVal(ps.Cipher)))
	hyVer := intVal(ps.Version, 2)
	hasVersion := client.Version != ""

	// Currently no subscription client serializes naive.
	if proto == ProtocolNaive {
		return false
	}

	switch client.Client {
	case ClientClash:
		if echEnabled {
			return false
		}
		switch proto {
		case ProtocolShadowsocks:
			_, ok := ssAEAD4[cipher]
			return ok
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc")
		case ProtocolTrojan:
			return tlsMode != 2 && inSet(netType, "tcp", "ws", "grpc")
		case ProtocolSocks, ProtocolHTTP:
			return true
		default:
			return false
		}

	case ClientClashMeta:
		// Version requirements enforced whenever a client version is detected.
		if hasVersion && isMihomoVersionedClient(client.Name) {
			if echEnabled && CompareSemver(client.Version, "1.19.0") < 0 {
				return false
			}
			if proto == ProtocolAnyTLS && CompareSemver(client.Version, "1.19.10") < 0 {
				return false
			}
			if proto == ProtocolMieru && CompareSemver(client.Version, "1.19.0") < 0 {
				return false
			}
		}
		switch proto {
		case ProtocolShadowsocks, ProtocolHysteria, ProtocolTUIC, ProtocolAnyTLS, ProtocolSocks, ProtocolHTTP, ProtocolMieru:
			return true
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade")
		case ProtocolVLESS:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "xhttp")
		case ProtocolTrojan:
			return inSet(netType, "tcp", "ws", "grpc", "httpupgrade")
		default:
			return false
		}

	case ClientSingBox:
		// Honor base_version AND boolean ech.enabled requirements!
		if hasVersion {
			if echEnabled && CompareSemver(client.Version, "1.10.0") < 0 {
				return false
			}
			if proto == ProtocolAnyTLS && CompareSemver(client.Version, "1.12.0") < 0 {
				return false
			}
		}
		switch proto {
		case ProtocolShadowsocks, ProtocolHysteria, ProtocolTUIC, ProtocolAnyTLS, ProtocolHTTP:
			return true
		case ProtocolSocks:
			// Sing-box socks outbound does not support TLS.
			return tlsMode == 0
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "quic")
		case ProtocolVLESS:
			// VLESS native encryption is unsupported in Sing-box; h2 IS supported (fixed!).
			if ps.Encryption != nil && ps.Encryption.Enabled {
				return false
			}
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "quic")
		case ProtocolTrojan:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "quic")
		default:
			return false
		}

	case ClientStash:
		switch proto {
		case ProtocolShadowsocks, ProtocolHysteria, ProtocolTUIC, ProtocolAnyTLS, ProtocolSocks, ProtocolHTTP:
			return true
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2")
		case ProtocolVLESS:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2")
		case ProtocolTrojan:
			// Stash blocks Trojan Reality.
			return tlsMode != 2 && inSet(netType, "tcp", "http", "ws", "grpc")
		default:
			return false
		}

	case ClientGeneral:
		switch proto {
		case ProtocolShadowsocks, ProtocolHysteria, ProtocolTUIC, ProtocolAnyTLS, ProtocolSocks, ProtocolHTTP:
			return true
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "xhttp")
		case ProtocolVLESS:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "kcp", "httpupgrade", "xhttp")
		case ProtocolTrojan:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "xhttp")
		default:
			return false
		}

	case ClientShadowrocket:
		switch proto {
		case ProtocolShadowsocks, ProtocolHysteria, ProtocolTUIC, ProtocolAnyTLS, ProtocolSocks:
			return true
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "xhttp")
		case ProtocolVLESS:
			return inSet(netType, "tcp", "http", "ws", "grpc", "kcp", "h2", "httpupgrade", "xhttp")
		case ProtocolTrojan:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade", "xhttp")
		default:
			return false
		}

	case ClientLoon:
		switch proto {
		case ProtocolShadowsocks, ProtocolAnyTLS:
			return true
		case ProtocolHysteria:
			return hyVer == 2
		case ProtocolVMess:
			return inSet(netType, "tcp", "http", "ws", "grpc", "h2", "httpupgrade")
		case ProtocolVLESS:
			return inSet(netType, "tcp", "ws", "grpc", "h2", "httpupgrade")
		case ProtocolTrojan:
			return tlsMode != 2 && inSet(netType, "tcp", "ws", "grpc", "h2", "httpupgrade")
		default:
			return false
		}

	case ClientQuantumultX:
		switch proto {
		case ProtocolShadowsocks, ProtocolAnyTLS, ProtocolSocks, ProtocolHTTP:
			return true
		case ProtocolVMess, ProtocolVLESS, ProtocolTrojan:
			return inSet(netType, "tcp", "http", "ws")
		default:
			return false
		}

	case ClientSurge:
		switch proto {
		case ProtocolShadowsocks:
			if _, ok := ssAEAD4[cipher]; ok {
				return true
			}
			// Surge supports AES SS2022 ciphers, NOT 2022-blake3-chacha20-poly1305.
			return cipher == "2022-blake3-aes-128-gcm" || cipher == "2022-blake3-aes-256-gcm"
		case ProtocolVMess:
			return inSet(netType, "tcp", "ws")
		case ProtocolTrojan:
			return tlsMode != 2
		case ProtocolHysteria:
			return hyVer == 2
		case ProtocolAnyTLS, ProtocolSocks, ProtocolHTTP:
			return true
		default:
			return false
		}

	case ClientSurfboard:
		switch proto {
		case ProtocolShadowsocks:
			if _, ok := ssAEAD4[cipher]; ok {
				return true
			}
			_, _, isSS2022 := SS2022KeySize(cipher)
			return isSS2022
		case ProtocolVMess:
			return inSet(netType, "tcp", "ws")
		case ProtocolTrojan:
			return tlsMode != 2
		case ProtocolAnyTLS:
			return true
		default:
			return false
		}

	case ClientShadowsocks:
		if proto != ProtocolShadowsocks {
			return false
		}
		_, ok := ssAEAD4[cipher]
		return ok

	default:
		return false
	}
}

func isECHEnabled(ps *model.ProtocolSettings) bool {
	if ps == nil {
		return false
	}
	if ts := ps.EffectiveTLSSettings(); ts != nil && ts.ECH != nil && ts.ECH.Enabled {
		return true
	}
	return false
}

func isMihomoVersionedClient(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "mihomo" || n == "meta" || n == "clashmeta" || n == "clash-meta"
}

func inSet(val string, allowed ...string) bool {
	for _, a := range allowed {
		if val == a {
			return true
		}
	}
	return false
}
