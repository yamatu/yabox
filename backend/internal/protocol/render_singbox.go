package protocol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"yabox/internal/model"
)

// RenderSingBox renders a Sing-box JSON subscription, including:
//   - VLESS h2 transport support (fixing upstream skip bug)
//   - Selector/URLTest include/exclude/fallback regex matching
//   - Full Sing-box 1.10 / 1.11 / 1.12 / 1.13 version adaptation
func RenderSingBox(nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultTemplate(ClientSingBox)
	}
	brandName := NeutralBrandName(opts.BrandName, "Profile")
	tpl = strings.ReplaceAll(tpl, "$app_name", brandName)

	var doc map[string]any
	if err := json.Unmarshal([]byte(tpl), &doc); err != nil {
		return nil, fmt.Errorf("parse singbox template: %w", err)
	}
	if doc == nil {
		doc = map[string]any{}
	}

	version := opts.Client.Version
	nodeOutbounds := make([]map[string]any, 0, len(nodes))
	nodeTags := make([]string, 0, len(nodes))
	tagCounts := make(map[string]int, len(nodes))

	for _, n := range nodes {
		ob := buildSingBoxOutbound(n, version)
		if ob == nil {
			continue
		}
		tag := n.Name
		if c := tagCounts[tag]; c > 0 {
			tag = fmt.Sprintf("%s #%d", tag, c+1)
		}
		tagCounts[n.Name]++
		ob["tag"] = tag
		nodeOutbounds = append(nodeOutbounds, ob)
		nodeTags = append(nodeTags, tag)
	}

	// Process template outbounds (selector / urltest include/exclude/fallback) and append node outbounds.
	var finalOutbounds []any
	if rawOBs, ok := doc["outbounds"].([]any); ok {
		for _, item := range rawOBs {
			m, ok := item.(map[string]any)
			if !ok {
				finalOutbounds = append(finalOutbounds, item)
				continue
			}
			obType := strings.ToLower(fmt.Sprint(m["type"]))
			if obType == "selector" || obType == "urltest" {
				expandSingBoxGroupOutbound(m, nodeTags)
			}
			finalOutbounds = append(finalOutbounds, m)
		}
	}
	for _, ob := range nodeOutbounds {
		finalOutbounds = append(finalOutbounds, ob)
	}
	doc["outbounds"] = finalOutbounds

	// Apply Sing-box 1.10 / 1.11 / 1.12 / 1.13 compatibility adaptations.
	if version != "" {
		AdaptSingBoxConfigForVersion(doc, version)
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal singbox json: %w", err)
	}
	return out, nil
}

// AdaptSingBoxConfigForVersion transforms a Sing-box config document to match version schemas:
//   - < 1.10.0: tun.address -> inet4_address / inet6_address
//   - < 1.11.0: route rule action "hijack-dns"|"reject" -> legacy dns-out/block outbounds + tun sniff fields
//   - < 1.12.0: dns.servers[*].{type, server} -> legacy address string
//   - >= 1.13.0: removes legacy block/dns outbounds and rewrites referencing route rules to action: reject|hijack-dns
func AdaptSingBoxConfigForVersion(doc map[string]any, version string) {
	if doc == nil || strings.TrimSpace(version) == "" {
		return
	}

	// 1. < 1.10.0: split tun.address CIDR list into inet4_address / inet6_address.
	if CompareSemver(version, "1.10.0") < 0 {
		if inbounds, ok := doc["inbounds"].([]any); ok {
			for _, item := range inbounds {
				inb, ok := item.(map[string]any)
				if !ok || fmt.Sprint(inb["type"]) != "tun" {
					continue
				}
				if addrs, ok := inb["address"].([]any); ok {
					var v4, v6 []string
					for _, a := range addrs {
						s := fmt.Sprint(a)
						if strings.Contains(s, ":") {
							v6 = append(v6, s)
						} else if s != "" {
							v4 = append(v4, s)
						}
					}
					if len(v4) > 0 {
						inb["inet4_address"] = v4
					}
					if len(v6) > 0 {
						inb["inet6_address"] = v6
					}
					delete(inb, "address")
				}
			}
		}
	}

	// 2. < 1.11.0: convert action: hijack-dns/reject to legacy dns-out/block outbounds + legacy tun fields.
	if CompareSemver(version, "1.11.0") < 0 {
		needDNSOut := false
		needBlockOut := false
		if route, ok := doc["route"].(map[string]any); ok {
			if rules, ok := route["rules"].([]any); ok {
				for _, item := range rules {
					rule, ok := item.(map[string]any)
					if !ok {
						continue
					}
					switch fmt.Sprint(rule["action"]) {
					case "hijack-dns":
						delete(rule, "action")
						rule["outbound"] = "dns-out"
						needDNSOut = true
					case "reject":
						delete(rule, "action")
						rule["outbound"] = "block"
						needBlockOut = true
					case "sniff":
						delete(rule, "action")
					}
				}
			}
		}
		if inbounds, ok := doc["inbounds"].([]any); ok {
			for _, item := range inbounds {
				inb, ok := item.(map[string]any)
				if !ok || fmt.Sprint(inb["type"]) != "tun" {
					continue
				}
				inb["endpoint_independent_nat"] = true
				inb["sniff"] = true
				inb["sniff_override_destination"] = true
			}
		}
		if needDNSOut || needBlockOut {
			outbounds, _ := doc["outbounds"].([]any)
			hasTag := func(tag string) bool {
				for _, o := range outbounds {
					if m, ok := o.(map[string]any); ok && fmt.Sprint(m["tag"]) == tag {
						return true
					}
				}
				return false
			}
			if needDNSOut && !hasTag("dns-out") {
				outbounds = append(outbounds, map[string]any{"type": "dns", "tag": "dns-out"})
			}
			if needBlockOut && !hasTag("block") {
				outbounds = append(outbounds, map[string]any{"type": "block", "tag": "block"})
			}
			doc["outbounds"] = outbounds
		}
	}

	// 3. < 1.12.0: convert modern dns.servers {type, server} to legacy {address}.
	if CompareSemver(version, "1.12.0") < 0 {
		if dnsObj, ok := doc["dns"].(map[string]any); ok {
			if servers, ok := dnsObj["servers"].([]any); ok {
				for _, item := range servers {
					srv, ok := item.(map[string]any)
					if !ok {
						continue
					}
					if _, hasAddr := srv["address"]; hasAddr {
						continue
					}
					sType := strings.ToLower(fmt.Sprint(srv["type"]))
					host := fmt.Sprint(srv["server"])
					if sType != "" && host != "" && host != "<nil>" {
						switch sType {
						case "https":
							srv["address"] = "https://" + host + "/dns-query"
						case "tls":
							srv["address"] = "tls://" + host
						case "quic":
							srv["address"] = "quic://" + host
						case "udp":
							srv["address"] = host
						case "local":
							srv["address"] = "local"
						default:
							srv["address"] = sType + "://" + host
						}
						delete(srv, "type")
						delete(srv, "server")
					}
				}
			}
		}
	}

	// 4. >= 1.13.0: strip deprecated block/dns outbounds and rewrite route rules to action: reject|hijack-dns.
	if CompareSemver(version, "1.13.0") >= 0 {
		removedBlock := map[string]struct{}{}
		removedDNS := map[string]struct{}{}
		if outbounds, ok := doc["outbounds"].([]any); ok {
			kept := make([]any, 0, len(outbounds))
			for _, item := range outbounds {
				m, ok := item.(map[string]any)
				if !ok {
					kept = append(kept, item)
					continue
				}
				t := strings.ToLower(fmt.Sprint(m["type"]))
				tag := fmt.Sprint(m["tag"])
				if t == "block" {
					removedBlock[tag] = struct{}{}
					continue
				}
				if t == "dns" {
					removedDNS[tag] = struct{}{}
					continue
				}
				kept = append(kept, m)
			}
			doc["outbounds"] = kept
		}
		if len(removedBlock) > 0 || len(removedDNS) > 0 {
			if route, ok := doc["route"].(map[string]any); ok {
				if rules, ok := route["rules"].([]any); ok {
					for _, item := range rules {
						rule, ok := item.(map[string]any)
						if !ok {
							continue
						}
						obTag := fmt.Sprint(rule["outbound"])
						if _, isBlock := removedBlock[obTag]; isBlock {
							delete(rule, "outbound")
							rule["action"] = "reject"
						} else if _, isDNS := removedDNS[obTag]; isDNS {
							delete(rule, "outbound")
							rule["action"] = "hijack-dns"
						}
					}
				}
			}
		}
	}
}

func expandSingBoxGroupOutbound(m map[string]any, nodeTags []string) {
	incRaw, hasInc := m["include"].(string)
	excRaw, hasExc := m["exclude"].(string)
	fallbackRaw, hasFallback := m["fallback"].(string)
	delete(m, "include")
	delete(m, "exclude")
	delete(m, "fallback")

	var existing []string
	if rawList, ok := m["outbounds"].([]any); ok {
		for _, item := range rawList {
			if s, ok := item.(string); ok && s != "" {
				existing = append(existing, s)
			}
		}
	}

	var incRx, excRx *regexp.Regexp
	if hasInc && strings.TrimSpace(incRaw) != "" {
		incRx = compileSingBoxRegex(incRaw)
	}
	if hasExc && strings.TrimSpace(excRaw) != "" {
		excRx = compileSingBoxRegex(excRaw)
	}

	matched := make([]string, 0, len(nodeTags))
	for _, tag := range nodeTags {
		if incRx != nil && !incRx.MatchString(tag) {
			continue
		}
		if excRx != nil && excRx.MatchString(tag) {
			continue
		}
		matched = append(matched, tag)
	}

	seen := make(map[string]struct{}, len(existing)+len(matched))
	combined := make([]string, 0, len(existing)+len(matched))
	for _, s := range existing {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			combined = append(combined, s)
		}
	}
	for _, s := range matched {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			combined = append(combined, s)
		}
	}
	if len(combined) == 0 && hasFallback && strings.TrimSpace(fallbackRaw) != "" {
		combined = append(combined, strings.TrimSpace(fallbackRaw))
	}
	if len(combined) == 0 {
		combined = append(combined, "direct")
	}
	m["outbounds"] = combined
}

func compileSingBoxRegex(raw string) *regexp.Regexp {
	s := strings.TrimSpace(raw)
	if rx, ok := compileDelimitedRegex(s); ok {
		return rx
	}
	// Bare regex wrapped case-insensitively.
	rx, err := regexp.Compile("(?i)" + s)
	if err != nil {
		return nil
	}
	return rx
}

func buildSingBoxOutbound(n *ResolvedNode, version string) map[string]any {
	if n == nil {
		return nil
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	netType := strings.ToLower(strings.TrimSpace(strVal(ps.Network)))
	if netType == "" {
		netType = "tcp"
	}

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		ob := map[string]any{
			"type":        "shadowsocks",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"method":      strVal(ps.Cipher),
			"password":    n.Password,
		}
		if ps.Plugin != nil && strings.TrimSpace(*ps.Plugin) != "" {
			ob["plugin"] = strings.TrimSpace(*ps.Plugin)
			if ps.PluginOpts != nil && strings.TrimSpace(*ps.PluginOpts) != "" {
				ob["plugin_opts"] = strings.TrimSpace(*ps.PluginOpts)
			}
		} else if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			ob["plugin"] = "obfs-local"
			ob["plugin_opts"] = "obfs=http;obfs-host=" + mapString(ps.ObfsSettings, "host")
		}
		return ob

	case ProtocolVMess:
		ob := map[string]any{
			"type":        "vmess",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"uuid":        n.Password,
			"security":    "auto",
			"alter_id":    0,
		}
		if ps.TLSModeInt() > 0 {
			ob["tls"] = buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, nil, nil)
		}
		if tr := buildSingBoxTransport(netType, ps.NetworkSettings); tr != nil {
			ob["transport"] = tr
		}
		if mux := buildSingBoxMultiplex(ps.Multiplex); mux != nil {
			ob["multiplex"] = mux
		}
		return ob

	case ProtocolVLESS:
		ob := map[string]any{
			"type":        "vless",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"uuid":        n.Password,
		}
		if flow := strings.TrimSpace(strVal(ps.Flow)); flow != "" {
			ob["flow"] = flow
		}
		tlsMode := ps.TLSModeInt()
		if tlsMode == 2 && ps.RealitySettings != nil {
			ob["tls"] = buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, ps.RealitySettings, nil)
		} else if tlsMode > 0 {
			ob["tls"] = buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, nil, nil)
		}
		// Fixes upstream bug: VLESS h2 transport IS supported via sing-box http transport!
		if tr := buildSingBoxTransport(netType, ps.NetworkSettings); tr != nil {
			ob["transport"] = tr
		}
		if mux := buildSingBoxMultiplex(ps.Multiplex); mux != nil {
			ob["multiplex"] = mux
		}
		return ob

	case ProtocolTrojan:
		ob := map[string]any{
			"type":        "trojan",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"password":    n.Password,
		}
		tlsMode := ps.TLSModeInt()
		if tlsMode == 2 && ps.RealitySettings != nil {
			ob["tls"] = buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, ps.RealitySettings, nil)
		} else {
			ob["tls"] = buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, nil, nil)
		}
		if tr := buildSingBoxTransport(netType, ps.NetworkSettings); tr != nil {
			ob["transport"] = tr
		}
		if mux := buildSingBoxMultiplex(ps.Multiplex); mux != nil {
			ob["multiplex"] = mux
		}
		return ob

	case ProtocolHysteria:
		ver := intVal(ps.Version, 2)
		tlsObj := ps.EffectiveTLSSettings()
		if ver == 1 {
			ob := map[string]any{
				"type":        "hysteria",
				"tag":         n.Name,
				"server":      n.Host,
				"server_port": n.Port,
				"auth_str":    n.Password,
				"tls":         buildSingBoxTLS(tlsObj, nil, nil, []string{"h3"}),
			}
			if ps.Bandwidth != nil {
				if ps.Bandwidth.Up != nil && *ps.Bandwidth.Up > 0 {
					ob["up_mbps"] = *ps.Bandwidth.Up
				}
				if ps.Bandwidth.Down != nil && *ps.Bandwidth.Down > 0 {
					ob["down_mbps"] = *ps.Bandwidth.Down
				}
			}
			if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open && ps.HysteriaObfs.Password != nil {
				ob["obfs"] = *ps.HysteriaObfs.Password
			}
			return ob
		}
		// Hysteria2
		ob := map[string]any{
			"type":        "hysteria2",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"password":    n.Password,
			"tls":         buildSingBoxTLS(tlsObj, nil, nil, nil),
		}
		// Sing-box >= 1.11 (or unversioned) supports server_ports + hop_interval.
		if n.Ports != "" && (version == "" || CompareSemver(version, "1.11.0") >= 0) {
			if hopPorts := NormalizeHopPortsForSingBox(n.Ports); len(hopPorts) > 0 {
				ob["server_ports"] = hopPorts
				delete(ob, "server_port")
				if ps.HopInterval != nil && *ps.HopInterval > 0 {
					ob["hop_interval"] = fmt.Sprintf("%ds", *ps.HopInterval)
				}
			}
		}
		if ps.Bandwidth != nil {
			if ps.Bandwidth.Up != nil && *ps.Bandwidth.Up > 0 {
				ob["up_mbps"] = *ps.Bandwidth.Up
			}
			if ps.Bandwidth.Down != nil && *ps.Bandwidth.Down > 0 {
				ob["down_mbps"] = *ps.Bandwidth.Down
			}
		}
		if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open {
			obfsType := defaultStr(ps.HysteriaObfs.Type, "salamander")
			ob["obfs"] = map[string]any{
				"type":     obfsType,
				"password": strVal(ps.HysteriaObfs.Password),
			}
		}
		return ob

	case ProtocolTUIC:
		ver := intVal(ps.Version, 5)
		alpn := ps.ALPN
		if len(alpn) == 0 {
			alpn = []string{"h3"}
		}
		ob := map[string]any{
			"type":               "tuic",
			"tag":                n.Name,
			"server":             n.Host,
			"server_port":        n.Port,
			"congestion_control": defaultStr(strVal(ps.CongestionControl), "bbr"),
			"udp_relay_mode":     defaultStr(strVal(ps.UDPRelayMode), "native"),
			"tls":                buildSingBoxTLS(ps.EffectiveTLSSettings(), nil, nil, alpn),
		}
		if ver == 4 {
			ob["token"] = n.Password
		} else {
			ob["uuid"] = n.Password
			ob["password"] = n.Password
		}
		return ob

	case ProtocolAnyTLS:
		alpn := ps.ALPN
		if len(alpn) == 0 {
			alpn = []string{"h3"}
		}
		return map[string]any{
			"type":        "anytls",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"password":    n.Password,
			"tls":         buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, nil, alpn),
		}

	case ProtocolSocks:
		return map[string]any{
			"type":          "socks",
			"tag":           n.Name,
			"server":        n.Host,
			"server_port":   n.Port,
			"version":       "5",
			"username":      n.Password,
			"password":      n.Password,
			"udp_over_tcp":  true,
		}

	case ProtocolHTTP:
		ob := map[string]any{
			"type":        "http",
			"tag":         n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"username":    n.Password,
			"password":    n.Password,
		}
		if ps.TLSModeInt() > 0 {
			ob["tls"] = buildSingBoxTLS(ps.EffectiveTLSSettings(), ps.UTLS, nil, nil)
		}
		return ob

	default:
		return nil
	}
}

func buildSingBoxTLS(tlsObj *model.TLSSettings, utls *model.UTLSSettings, reality *model.RealitySettings, alpn []string) map[string]any {
	t := map[string]any{"enabled": true}
	if len(alpn) > 0 {
		t["alpn"] = alpn
	}
	if reality != nil {
		if reality.ServerName != nil && *reality.ServerName != "" {
			t["server_name"] = *reality.ServerName
		}
		t["insecure"] = reality.AllowInsecure
		rMap := map[string]any{"enabled": true}
		if reality.PublicKey != nil {
			rMap["public_key"] = *reality.PublicKey
		}
		if reality.ShortID != nil {
			rMap["short_id"] = *reality.ShortID
		}
		t["reality"] = rMap
		fp := GetTLSFingerprint(utls)
		if fp == "" {
			fp = "chrome"
		}
		t["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
		return t
	}
	if tlsObj != nil {
		if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
			t["server_name"] = *tlsObj.ServerName
		}
		if tlsObj.AllowInsecure {
			t["insecure"] = true
		}
		if tlsObj.ECH != nil && tlsObj.ECH.Enabled {
			ech := map[string]any{"enabled": true}
			if tlsObj.ECH.Config != nil && strings.TrimSpace(*tlsObj.ECH.Config) != "" {
				ech["config"] = []string{ToSingBoxECHConfig(*tlsObj.ECH.Config)}
			}
			t["ech"] = ech
		}
	}
	if fp := GetTLSFingerprint(utls); fp != "" {
		t["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
	}
	return t
}

func buildSingBoxTransport(netType string, ns model.JSONMap) map[string]any {
	switch netType {
	case "ws":
		tr := map[string]any{"type": "ws"}
		if path := mapString(ns, "path"); path != "" {
			tr["path"] = path
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			tr["headers"] = map[string]any{"Host": host}
		}
		return tr
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade"}
		if path := mapString(ns, "path"); path != "" {
			tr["path"] = path
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			tr["host"] = host
		}
		return tr
	case "grpc":
		tr := map[string]any{"type": "grpc"}
		if sn := mapString(ns, "serviceName"); sn != "" {
			tr["service_name"] = sn
		}
		return tr
	case "h2", "http":
		tr := map[string]any{"type": "http"}
		if path := mapString(ns, "path"); path != "" {
			tr["path"] = path
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			tr["host"] = []string{host}
		}
		return tr
	case "quic":
		return map[string]any{"type": "quic"}
	default:
		return nil
	}
}

func buildSingBoxMultiplex(m *model.MultiplexSettings) map[string]any {
	if m == nil || !m.Enabled {
		return nil
	}
	out := map[string]any{
		"enabled":  true,
		"protocol": defaultStr(m.Protocol, "h2mux"),
		"padding":  m.Padding,
	}
	if m.MaxConnections != nil && *m.MaxConnections > 0 {
		out["max_connections"] = *m.MaxConnections
	}
	if m.Brutal != nil && m.Brutal.Enabled {
		brutal := map[string]any{"enabled": true}
		if m.Brutal.UpMbps != nil {
			brutal["up_mbps"] = *m.Brutal.UpMbps
		}
		if m.Brutal.DownMbps != nil {
			brutal["down_mbps"] = *m.Brutal.DownMbps
		}
		out["brutal"] = brutal
	}
	return out
}
