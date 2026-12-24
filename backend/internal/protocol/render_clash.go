package protocol

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"yabox/internal/model"
)

// RenderClash renders a classic Clash YAML subscription.
func RenderClash(nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	return renderClashFamily(ClientClash, nodes, tpl, opts)
}

// RenderClashMeta renders a ClashMeta (Mihomo) YAML subscription supporting all protocols & extensions.
func RenderClashMeta(nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	return renderClashFamily(ClientClashMeta, nodes, tpl, opts)
}

// RenderStash renders a Stash YAML subscription.
func RenderStash(nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	return renderClashFamily(ClientStash, nodes, tpl, opts)
}

func renderClashFamily(variant string, nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultTemplate(variant)
	}
	brandName := NeutralBrandName(opts.BrandName, "Profile")
	tpl = strings.ReplaceAll(tpl, "$app_name", brandName)

	var doc map[string]any
	if err := yaml.Unmarshal([]byte(tpl), &doc); err != nil {
		return nil, fmt.Errorf("parse %s template: %w", variant, err)
	}
	if doc == nil {
		doc = map[string]any{}
	}

	// Build proxies list and deduplicate names safely.
	proxies := make([]map[string]any, 0, len(nodes))
	proxyNames := make([]string, 0, len(nodes))
	nameCount := make(map[string]int, len(nodes))

	for _, n := range nodes {
		p := buildClashProxy(variant, n)
		if p == nil {
			continue
		}
		name := n.Name
		if c := nameCount[name]; c > 0 {
			name = fmt.Sprintf("%s #%d", name, c+1)
		}
		nameCount[n.Name]++
		p["name"] = name
		proxies = append(proxies, p)
		proxyNames = append(proxyNames, name)
	}

	// Merge any existing template proxies and collect all concrete proxy names.
	validProxies := make(map[string]struct{}, len(proxyNames)+8)
	for _, builtin := range []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE"} {
		validProxies[builtin] = struct{}{}
	}
	for _, pn := range proxyNames {
		validProxies[pn] = struct{}{}
	}
	if existing, ok := doc["proxies"].([]any); ok && len(existing) > 0 {
		merged := make([]any, 0, len(existing)+len(proxies))
		for _, item := range existing {
			if pm, ok := item.(map[string]any); ok {
				if name, ok := pm["name"].(string); ok && strings.TrimSpace(name) != "" {
					validProxies[name] = struct{}{}
				}
			}
			merged = append(merged, item)
		}
		for _, p := range proxies {
			merged = append(merged, p)
		}
		doc["proxies"] = merged
	} else {
		doc["proxies"] = proxies
	}

	// Populate proxy-groups with regex filtering or full proxy list, then iteratively prune
	// empty non-select groups and any dangling references to dropped groups so Mihomo's
	// validateImportedRawConfig never fails (even when a user has 0 visible nodes).
	if rawGroups, ok := doc["proxy-groups"].([]any); ok {
		groups := make([]map[string]any, 0, len(rawGroups))
		for _, g := range rawGroups {
			gm, ok := g.(map[string]any)
			if !ok {
				continue
			}
			var existingEntries []string
			if rawList, ok := gm["proxies"].([]any); ok {
				for _, item := range rawList {
					if s, ok := item.(string); ok {
						existingEntries = append(existingEntries, s)
					}
				}
			}

			expanded := expandClashGroupProxies(existingEntries, proxyNames)
			if len(expanded) == 0 && !clashGroupHasProviders(gm) {
				gType := strings.ToLower(fmt.Sprint(gm["type"]))
				if gType == "select" {
					expanded = []string{"DIRECT"}
				} else {
					continue
				}
			}
			gm["proxies"] = expanded
			groups = append(groups, gm)
		}

		// Multi-pass fixed-point pruning: remove dangling references to dropped groups,
		// drop newly-emptied non-select groups, and fall back empty select groups to ["DIRECT"].
		for {
			validTargets := make(map[string]struct{}, len(validProxies)+len(groups))
			for k := range validProxies {
				validTargets[k] = struct{}{}
			}
			for _, gm := range groups {
				if name, ok := gm["name"].(string); ok && name != "" {
					validTargets[name] = struct{}{}
				}
			}

			changed := false
			next := make([]map[string]any, 0, len(groups))
			for _, gm := range groups {
				cur, _ := gm["proxies"].([]string)
				filtered := make([]string, 0, len(cur))
				for _, entry := range cur {
					if _, exists := validTargets[entry]; exists {
						filtered = append(filtered, entry)
					} else {
						changed = true
					}
				}
				if len(filtered) == 0 && !clashGroupHasProviders(gm) {
					gType := strings.ToLower(fmt.Sprint(gm["type"]))
					if gType == "select" {
						filtered = []string{"DIRECT"}
					} else {
						changed = true
						continue
					}
				}
				gm["proxies"] = filtered
				next = append(next, gm)
			}
			groups = next
			if !changed {
				break
			}
		}

		outGroups := make([]any, 0, len(groups))
		for _, gm := range groups {
			outGroups = append(outGroups, gm)
		}
		doc["proxy-groups"] = outGroups
	}

	// Prepend DOMAIN,<host>,DIRECT rule for subscription host when non-IP.
	if host := cleanHostForRule(opts.RequestHost); host != "" {
		directRule := "DOMAIN," + host + ",DIRECT"
		if rawRules, ok := doc["rules"].([]any); ok {
			newRules := make([]any, 0, len(rawRules)+1)
			newRules = append(newRules, directRule)
			newRules = append(newRules, rawRules...)
			doc["rules"] = newRules
		} else {
			doc["rules"] = []string{directRule}
		}
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal %s yaml: %w", variant, err)
	}
	return out, nil
}

func clashGroupHasProviders(gm map[string]any) bool {
	if rawUse, ok := gm["use"].([]any); ok && len(rawUse) > 0 {
		return true
	}
	if rawUse, ok := gm["use"].([]string); ok && len(rawUse) > 0 {
		return true
	}
	return false
}

func expandClashGroupProxies(entries []string, proxyNames []string) []string {
	var result []string
	seen := make(map[string]struct{})
	addUnique := func(name string) {
		if _, exists := seen[name]; !exists {
			seen[name] = struct{}{}
			result = append(result, name)
		}
	}

	usedRegex := false
	for _, entry := range entries {
		if rx, ok := compileDelimitedRegex(entry); ok {
			usedRegex = true
			for _, pn := range proxyNames {
				if rx.MatchString(pn) {
					addUnique(pn)
				}
			}
			continue
		}
		addUnique(entry)
	}

	if !usedRegex {
		for _, pn := range proxyNames {
			addUnique(pn)
		}
	}
	return result
}

// compileDelimitedRegex parses PCRE-style regex strings like "/HK|SG/i" used in Clash templates.
func compileDelimitedRegex(s string) (*regexp.Regexp, bool) {
	if len(s) < 2 || s[0] != '/' {
		return nil, false
	}
	lastSlash := strings.LastIndexByte(s, '/')
	if lastSlash <= 0 {
		return nil, false
	}
	pattern := s[1:lastSlash]
	flags := s[lastSlash+1:]
	if strings.Contains(flags, "i") {
		pattern = "(?i)" + pattern
	}
	rx, err := regexp.Compile(pattern)
	if err != nil {
		return nil, false
	}
	return rx, true
}

func cleanHostForRule(hostPort string) string {
	h := strings.TrimSpace(hostPort)
	if h == "" {
		return ""
	}
	if parsed, _, err := net.SplitHostPort(h); err == nil {
		h = parsed
	}
	h = strings.Trim(h, "[]")
	if h == "" || net.ParseIP(h) != nil || strings.EqualFold(h, "localhost") {
		return ""
	}
	return h
}

func buildClashProxy(variant string, n *ResolvedNode) map[string]any {
	if n == nil {
		return nil
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	isMeta := variant == ClientClashMeta
	isStash := variant == ClientStash

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		p := map[string]any{
			"name":     n.Name,
			"type":     "ss",
			"server":   n.Host,
			"port":     n.Port,
			"cipher":   strVal(ps.Cipher),
			"password": n.Password,
			"udp":      true,
		}
		if ps.Plugin != nil && strings.TrimSpace(*ps.Plugin) != "" {
			plugin := strings.TrimSpace(*ps.Plugin)
			p["plugin"] = plugin
			if opts := parsePluginOpts(strVal(ps.PluginOpts)); len(opts) > 0 {
				p["plugin-opts"] = opts
			}
		} else if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			p["plugin"] = "obfs"
			p["plugin-opts"] = map[string]any{
				"mode": "http",
				"host": mapString(ps.ObfsSettings, "host"),
			}
		}
		return p

	case ProtocolVMess:
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		netType := strings.ToLower(strings.TrimSpace(strVal(ps.Network)))
		if netType == "" {
			netType = "tcp"
		}
		p := map[string]any{
			"name":    n.Name,
			"type":    "vmess",
			"server":  n.Host,
			"port":    n.Port,
			"uuid":    n.Password,
			"alterId": 0,
			"cipher":  "auto",
			"udp":     true,
		}
		if tlsMode > 0 {
			p["tls"] = true
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					p["servername"] = *tlsObj.ServerName
				}
				p["skip-cert-verify"] = tlsObj.AllowInsecure
			}
		}
		if isMeta {
			applyClashMetaCommonExtensions(p, ps, tlsObj)
		}
		applyClashTransport(p, netType, ps.NetworkSettings, isMeta)
		return p

	case ProtocolVLESS:
		if !isMeta && !isStash {
			return nil
		}
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		netType := strings.ToLower(strings.TrimSpace(strVal(ps.Network)))
		if netType == "" {
			netType = "tcp"
		}
		p := map[string]any{
			"name":   n.Name,
			"type":   "vless",
			"server": n.Host,
			"port":   n.Port,
			"uuid":   n.Password,
			"udp":    true,
		}
		if flow := strings.TrimSpace(strVal(ps.Flow)); flow != "" {
			// Stash applies flow only on Reality; ClashMeta supports flow on both TLS and Reality.
			if isMeta || (isStash && tlsMode == 2) {
				p["flow"] = flow
			}
		}
		if tlsMode > 0 {
			p["tls"] = true
		}
		if tlsMode == 2 && ps.RealitySettings != nil {
			if ps.RealitySettings.ServerName != nil && *ps.RealitySettings.ServerName != "" {
				p["servername"] = *ps.RealitySettings.ServerName
			}
			p["skip-cert-verify"] = ps.RealitySettings.AllowInsecure
			realityOpts := map[string]any{}
			if ps.RealitySettings.PublicKey != nil {
				realityOpts["public-key"] = *ps.RealitySettings.PublicKey
			}
			if ps.RealitySettings.ShortID != nil {
				realityOpts["short-id"] = *ps.RealitySettings.ShortID
			}
			p["reality-opts"] = realityOpts
		} else if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				p["servername"] = *tlsObj.ServerName
			}
			p["skip-cert-verify"] = tlsObj.AllowInsecure
		}
		if isMeta {
			if ps.Encryption != nil && ps.Encryption.Enabled && ps.Encryption.Encryption != nil && *ps.Encryption.Encryption != "" {
				p["encryption"] = *ps.Encryption.Encryption
			}
			applyClashMetaCommonExtensions(p, ps, tlsObj)
		} else if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
			p["client-fingerprint"] = fp
		}
		applyClashTransport(p, netType, ps.NetworkSettings, isMeta)
		return p

	case ProtocolTrojan:
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		netType := strings.ToLower(strings.TrimSpace(strVal(ps.Network)))
		if netType == "" {
			netType = "tcp"
		}
		p := map[string]any{
			"name":     n.Name,
			"type":     "trojan",
			"server":   n.Host,
			"port":     n.Port,
			"password": n.Password,
			"udp":      true,
		}
		if tlsMode == 2 && isMeta && ps.RealitySettings != nil {
			if ps.RealitySettings.ServerName != nil && *ps.RealitySettings.ServerName != "" {
				p["sni"] = *ps.RealitySettings.ServerName
			}
			p["skip-cert-verify"] = ps.RealitySettings.AllowInsecure
			realityOpts := map[string]any{}
			if ps.RealitySettings.PublicKey != nil {
				realityOpts["public-key"] = *ps.RealitySettings.PublicKey
			}
			if ps.RealitySettings.ShortID != nil {
				realityOpts["short-id"] = *ps.RealitySettings.ShortID
			}
			p["reality-opts"] = realityOpts
		} else if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				p["sni"] = *tlsObj.ServerName
			}
			p["skip-cert-verify"] = tlsObj.AllowInsecure
		}
		if isMeta {
			applyClashMetaCommonExtensions(p, ps, tlsObj)
		}
		applyClashTransport(p, netType, ps.NetworkSettings, isMeta)
		return p

	case ProtocolHysteria:
		if !isMeta && !isStash {
			return nil
		}
		ver := intVal(ps.Version, 2)
		tlsObj := ps.EffectiveTLSSettings()
		if ver == 1 {
			p := map[string]any{
				"name":     n.Name,
				"type":     "hysteria",
				"server":   n.Host,
				"port":     n.Port,
				"auth-str": n.Password,
				"protocol": "udp",
			}
			if ps.Bandwidth != nil {
				if ps.Bandwidth.Up != nil && *ps.Bandwidth.Up > 0 {
					p["up"] = fmt.Sprintf("%d Mbps", *ps.Bandwidth.Up)
				}
				if ps.Bandwidth.Down != nil && *ps.Bandwidth.Down > 0 {
					p["down"] = fmt.Sprintf("%d Mbps", *ps.Bandwidth.Down)
				}
			}
			if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open && ps.HysteriaObfs.Password != nil {
				p["obfs"] = *ps.HysteriaObfs.Password
			}
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					p["sni"] = *tlsObj.ServerName
				}
				p["skip-cert-verify"] = tlsObj.AllowInsecure
			}
			return p
		}
		// Hysteria v2
		p := map[string]any{
			"name":   n.Name,
			"type":   "hysteria2",
			"server": n.Host,
			"port":   n.Port,
		}
		if isStash {
			p["auth"] = n.Password
		} else {
			p["password"] = n.Password
		}
		if n.Ports != "" {
			p["ports"] = n.Ports
		}
		if isMeta && ps.HopInterval != nil && *ps.HopInterval > 0 {
			p["hop-interval"] = *ps.HopInterval
		}
		if ps.Bandwidth != nil {
			if ps.Bandwidth.Up != nil && *ps.Bandwidth.Up > 0 {
				p["up"] = fmt.Sprintf("%d Mbps", *ps.Bandwidth.Up)
			}
			if ps.Bandwidth.Down != nil && *ps.Bandwidth.Down > 0 {
				p["down"] = fmt.Sprintf("%d Mbps", *ps.Bandwidth.Down)
			}
		}
		if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open {
			obfsType := strings.TrimSpace(ps.HysteriaObfs.Type)
			if obfsType == "" {
				obfsType = "salamander"
			}
			p["obfs"] = obfsType
			if ps.HysteriaObfs.Password != nil {
				p["obfs-password"] = *ps.HysteriaObfs.Password
			}
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				p["sni"] = *tlsObj.ServerName
			}
			p["skip-cert-verify"] = tlsObj.AllowInsecure
			if isMeta {
				applyClashMetaECH(p, tlsObj)
			}
		}
		return p

	case ProtocolTUIC:
		if !isMeta && !isStash {
			return nil
		}
		ver := intVal(ps.Version, 5)
		tlsObj := ps.EffectiveTLSSettings()
		p := map[string]any{
			"name":                  n.Name,
			"type":                  "tuic",
			"server":                n.Host,
			"port":                  n.Port,
			"congestion-controller": defaultStr(strVal(ps.CongestionControl), "bbr"),
			"udp-relay-mode":        defaultStr(strVal(ps.UDPRelayMode), "native"),
			"reduce-rtt":            true,
		}
		if ver == 4 {
			p["token"] = n.Password
		} else {
			p["uuid"] = n.Password
			p["password"] = n.Password
		}
		if len(ps.ALPN) > 0 {
			p["alpn"] = ps.ALPN
		} else {
			p["alpn"] = []string{"h3"}
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				p["sni"] = *tlsObj.ServerName
			}
			p["skip-cert-verify"] = tlsObj.AllowInsecure
			if isMeta {
				applyClashMetaECH(p, tlsObj)
			}
		}
		return p

	case ProtocolAnyTLS:
		if !isMeta && !isStash {
			return nil
		}
		tlsObj := ps.EffectiveTLSSettings()
		p := map[string]any{
			"name":     n.Name,
			"type":     "anytls",
			"server":   n.Host,
			"port":     n.Port,
			"password": n.Password,
			"udp":      true,
		}
		if len(ps.ALPN) > 0 {
			p["alpn"] = ps.ALPN
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				p["sni"] = *tlsObj.ServerName
			}
			p["skip-cert-verify"] = tlsObj.AllowInsecure
			if isMeta {
				applyClashMetaECH(p, tlsObj)
			}
		}
		if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
			p["client-fingerprint"] = fp
		}
		return p

	case ProtocolSocks:
		p := map[string]any{
			"name":     n.Name,
			"type":     "socks5",
			"server":   n.Host,
			"port":     n.Port,
			"username": n.Password,
			"password": n.Password,
			"udp":      true,
		}
		if ps.TLSModeInt() > 0 {
			p["tls"] = true
			if tlsObj := ps.EffectiveTLSSettings(); tlsObj != nil {
				p["skip-cert-verify"] = tlsObj.AllowInsecure
			}
		}
		return p

	case ProtocolHTTP:
		p := map[string]any{
			"name":     n.Name,
			"type":     "http",
			"server":   n.Host,
			"port":     n.Port,
			"username": n.Password,
			"password": n.Password,
		}
		if ps.TLSModeInt() > 0 {
			p["tls"] = true
			if tlsObj := ps.EffectiveTLSSettings(); tlsObj != nil {
				p["skip-cert-verify"] = tlsObj.AllowInsecure
			}
		}
		return p

	case ProtocolMieru:
		if !isMeta {
			return nil
		}
		p := map[string]any{
			"name":      n.Name,
			"type":      "mieru",
			"server":    n.Host,
			"transport": defaultStr(strings.ToUpper(strVal(ps.Transport)), "TCP"),
			"username":  n.Password,
			"password":  n.Password,
			"udp":       true,
		}
		if n.Ports != "" {
			p["port-range"] = n.Ports
		} else {
			p["port"] = n.Port
		}
		if ps.Multiplex != nil && ps.Multiplex.Enabled {
			p["multiplexing"] = "MULTIPLEXING_HIGH"
		}
		return p

	default:
		return nil
	}
}

func applyClashMetaCommonExtensions(p map[string]any, ps *model.ProtocolSettings, tlsObj *model.TLSSettings) {
	if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
		p["client-fingerprint"] = fp
	}
	applyClashMetaECH(p, tlsObj)
	if ps.Multiplex != nil && ps.Multiplex.Enabled {
		smux := map[string]any{
			"enabled": true,
		}
		if ps.Multiplex.Protocol != "" {
			smux["protocol"] = ps.Multiplex.Protocol
		}
		if ps.Multiplex.MaxConnections != nil && *ps.Multiplex.MaxConnections > 0 {
			smux["max-connections"] = *ps.Multiplex.MaxConnections
		}
		if ps.Multiplex.Padding {
			smux["padding"] = true
		}
		if ps.Multiplex.Brutal != nil && ps.Multiplex.Brutal.Enabled {
			brutal := map[string]any{"enabled": true}
			if ps.Multiplex.Brutal.UpMbps != nil {
				brutal["up"] = *ps.Multiplex.Brutal.UpMbps
			}
			if ps.Multiplex.Brutal.DownMbps != nil {
				brutal["down"] = *ps.Multiplex.Brutal.DownMbps
			}
			smux["brutal-opts"] = brutal
		}
		p["smux"] = smux
	}
}

func applyClashMetaECH(p map[string]any, tlsObj *model.TLSSettings) {
	if tlsObj == nil || tlsObj.ECH == nil || !tlsObj.ECH.Enabled {
		return
	}
	echOpts := map[string]any{"enable": true}
	if tlsObj.ECH.Config != nil && strings.TrimSpace(*tlsObj.ECH.Config) != "" {
		echOpts["config"] = ToMihomoECHConfig(*tlsObj.ECH.Config)
	}
	if tlsObj.ECH.QueryServerName != nil && strings.TrimSpace(*tlsObj.ECH.QueryServerName) != "" {
		echOpts["query-server-name"] = strings.TrimSpace(*tlsObj.ECH.QueryServerName)
	}
	p["ech-opts"] = echOpts
}

func applyClashTransport(p map[string]any, netType string, ns model.JSONMap, isMeta bool) {
	switch netType {
	case "ws":
		p["network"] = "ws"
		wsOpts := map[string]any{}
		if path := mapString(ns, "path"); path != "" {
			wsOpts["path"] = path
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			wsOpts["headers"] = map[string]any{"Host": host}
		}
		if len(wsOpts) > 0 {
			p["ws-opts"] = wsOpts
		}
	case "httpupgrade":
		p["network"] = "ws"
		wsOpts := map[string]any{"v2ray-http-upgrade": true}
		if path := mapString(ns, "path"); path != "" {
			wsOpts["path"] = path
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			wsOpts["headers"] = map[string]any{"Host": host}
		}
		p["ws-opts"] = wsOpts
	case "grpc":
		p["network"] = "grpc"
		if sn := mapString(ns, "serviceName"); sn != "" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": sn}
		}
	case "h2":
		p["network"] = "h2"
		h2Opts := map[string]any{}
		if path := mapString(ns, "path"); path != "" {
			h2Opts["path"] = path
		}
		if host := mapString(ns, "host"); host != "" {
			h2Opts["host"] = []string{host}
		}
		if len(h2Opts) > 0 {
			p["h2-opts"] = h2Opts
		}
	case "http":
		p["network"] = "http"
		httpOpts := map[string]any{}
		if path := mapString(ns, "path"); path != "" {
			httpOpts["path"] = []string{path}
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			httpOpts["headers"] = map[string]any{"Host": []string{host}}
		}
		if len(httpOpts) > 0 {
			p["http-opts"] = httpOpts
		}
	case "xhttp":
		if isMeta {
			p["network"] = "xhttp"
			xOpts := map[string]any{}
			if path := mapString(ns, "path"); path != "" {
				xOpts["path"] = path
			}
			if host := mapString(ns, "host"); host != "" {
				xOpts["host"] = host
			}
			if mode := mapString(ns, "mode"); mode != "" {
				xOpts["mode"] = mode
			}
			if len(xOpts) > 0 {
				p["xhttp-opts"] = xOpts
			}
		}
	}
}

func parsePluginOpts(raw string) map[string]any {
	out := map[string]any{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if eq := strings.IndexByte(part, '='); eq > 0 {
			k := strings.TrimSpace(part[:eq])
			v := strings.TrimSpace(part[eq+1:])
			if k != "" {
				out[k] = v
			}
		} else {
			out[part] = true
		}
	}
	return out
}

func defaultStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return strings.TrimSpace(s)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
