package protocol

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"yabox/internal/model"
)

// RenderGeneral renders a V2rayN / General Base64-encoded CRLF URI list.
func RenderGeneral(nodes []*ResolvedNode, _ RenderOptions) ([]byte, error) {
	lines := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if u := buildGeneralURI(n); u != "" {
			lines = append(lines, u)
		}
	}
	raw := strings.Join(lines, "\r\n")
	if len(lines) > 0 {
		raw += "\r\n"
	}
	return []byte(base64.StdEncoding.EncodeToString([]byte(raw))), nil
}

// RenderShadowrocket renders a Shadowrocket Base64-encoded CRLF URI list with inline STATUS line.
func RenderShadowrocket(nodes []*ResolvedNode, opts RenderOptions) ([]byte, error) {
	lines := make([]string, 0, len(nodes)+1)
	if opts.User != nil {
		uStr := FormatTraffic(opts.User.U)
		dStr := FormatTraffic(opts.User.D)
		totStr := FormatTraffic(opts.User.TransferEnable)
		expStr := "Never"
		if opts.User.ExpiredAt != nil && *opts.User.ExpiredAt > 0 {
			expStr = time.Unix(*opts.User.ExpiredAt, 0).UTC().Format("2006-01-02")
		}
		lines = append(lines, fmt.Sprintf("STATUS=↑:%s,↓:%s,TOT:%s💡Expires:%s", uStr, dStr, totStr, expStr))
	}
	for _, n := range nodes {
		if u := buildShadowrocketURI(n); u != "" {
			lines = append(lines, u)
		}
	}
	raw := strings.Join(lines, "\r\n")
	if len(lines) > 0 {
		raw += "\r\n"
	}
	return []byte(base64.StdEncoding.EncodeToString([]byte(raw))), nil
}

// RenderShadowsocksSIP008 renders a SIP008 JSON subscription for AEAD Shadowsocks clients.
func RenderShadowsocksSIP008(nodes []*ResolvedNode, opts RenderOptions) ([]byte, error) {
	servers := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		if n == nil || NormalizeProtocol(n.Type) != ProtocolShadowsocks {
			continue
		}
		ps := n.ProtocolSettings
		if ps == nil {
			ps = &model.ProtocolSettings{}
		}
		entry := map[string]any{
			"id":          strconv.FormatInt(n.ID, 10),
			"remarks":     n.Name,
			"server":      n.Host,
			"server_port": n.Port,
			"password":    n.Password,
			"method":      strVal(ps.Cipher),
		}
		if ps.Plugin != nil && strings.TrimSpace(*ps.Plugin) != "" {
			entry["plugin"] = strings.TrimSpace(*ps.Plugin)
			entry["plugin_opts"] = strings.TrimSpace(strVal(ps.PluginOpts))
		} else if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			entry["plugin"] = "obfs-local"
			entry["plugin_opts"] = "obfs=http;obfs-host=" + mapString(ps.ObfsSettings, "host")
		}
		servers = append(servers, entry)
	}

	payload := map[string]any{
		"version": 1,
		"servers": servers,
	}
	if opts.User != nil {
		payload["bytes_used"] = opts.User.U + opts.User.D
		payload["bytes_remaining"] = opts.User.RemainingTraffic()
	}
	return json.MarshalIndent(payload, "", "  ")
}

func formatHostPort(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func buildGeneralURI(n *ResolvedNode) string {
	if n == nil {
		return ""
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	frag := url.QueryEscape(n.Name)

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		cipher := strVal(ps.Cipher)
		userInfo := base64.StdEncoding.EncodeToString([]byte(cipher + ":" + n.Password))
		u := fmt.Sprintf("ss://%s@%s", userInfo, formatHostPort(n.Host, n.Port))
		q := url.Values{}
		if ps.Plugin != nil && strings.TrimSpace(*ps.Plugin) != "" {
			pStr := strings.TrimSpace(*ps.Plugin)
			if po := strings.TrimSpace(strVal(ps.PluginOpts)); po != "" {
				pStr += ";" + po
			}
			q.Set("plugin", pStr)
		} else if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			q.Set("plugin", "obfs-local;obfs=http;obfs-host="+mapString(ps.ObfsSettings, "host"))
		}
		if encoded := q.Encode(); encoded != "" {
			u += "/?" + encoded
		}
		return u + "#" + frag

	case ProtocolVMess:
		netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")
		tlsObj := ps.EffectiveTLSSettings()
		obj := map[string]any{
			"v":    "2",
			"ps":   n.Name,
			"add":  n.Host,
			"port": strconv.Itoa(n.Port),
			"id":   n.Password,
			"aid":  "0",
			"net":  netType,
			"type": "none",
			"host": firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")),
			"path": firstNonEmptyStr(mapString(ps.NetworkSettings, "path"), mapString(ps.NetworkSettings, "serviceName")),
			"tls":  "",
		}
		if ps.TLSModeInt() > 0 {
			obj["tls"] = "tls"
			if tlsObj != nil && tlsObj.ServerName != nil {
				obj["sni"] = *tlsObj.ServerName
			}
		}
		if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
			obj["fp"] = fp
		}
		b, _ := json.Marshal(obj)
		return "vmess://" + base64.StdEncoding.EncodeToString(b)

	case ProtocolVLESS:
		netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		q := url.Values{}
		q.Set("type", netType)
		if ps.Encryption != nil && ps.Encryption.Enabled && ps.Encryption.Encryption != nil && *ps.Encryption.Encryption != "" {
			q.Set("encryption", *ps.Encryption.Encryption)
		} else {
			q.Set("encryption", "none")
		}
		if flow := strings.TrimSpace(strVal(ps.Flow)); flow != "" {
			q.Set("flow", flow)
		}
		switch tlsMode {
		case 2:
			q.Set("security", "reality")
			if ps.RealitySettings != nil {
				if ps.RealitySettings.ServerName != nil {
					q.Set("sni", *ps.RealitySettings.ServerName)
				}
				if ps.RealitySettings.PublicKey != nil {
					q.Set("pbk", *ps.RealitySettings.PublicKey)
				}
				if ps.RealitySettings.ShortID != nil {
					q.Set("sid", *ps.RealitySettings.ShortID)
				}
			}
		case 1:
			q.Set("security", "tls")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					q.Set("sni", *tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					q.Set("allowInsecure", "1")
				}
			}
		default:
			q.Set("security", "none")
		}
		if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
			q.Set("fp", fp)
		}
		applyURITransportParams(q, netType, ps.NetworkSettings)
		return fmt.Sprintf("vless://%s@%s?%s#%s", url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), q.Encode(), frag)

	case ProtocolTrojan:
		netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		q := url.Values{}
		q.Set("type", netType)
		if tlsMode == 2 && ps.RealitySettings != nil {
			q.Set("security", "reality")
			if ps.RealitySettings.ServerName != nil {
				q.Set("sni", *ps.RealitySettings.ServerName)
			}
			if ps.RealitySettings.PublicKey != nil {
				q.Set("pbk", *ps.RealitySettings.PublicKey)
			}
			if ps.RealitySettings.ShortID != nil {
				q.Set("sid", *ps.RealitySettings.ShortID)
			}
		} else {
			q.Set("security", "tls")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					q.Set("sni", *tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					q.Set("allowInsecure", "1")
				}
			}
		}
		if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
			q.Set("fp", fp)
		}
		applyURITransportParams(q, netType, ps.NetworkSettings)
		return fmt.Sprintf("trojan://%s@%s?%s#%s", url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), q.Encode(), frag)

	case ProtocolHysteria:
		ver := intVal(ps.Version, 2)
		tlsObj := ps.EffectiveTLSSettings()
		q := url.Values{}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				q.Set("sni", *tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				q.Set("insecure", "1")
			}
		}
		if n.Ports != "" {
			q.Set("mport", n.Ports)
		}
		if ver == 1 {
			q.Set("auth", n.Password)
			q.Set("protocol", "udp")
			if ps.Bandwidth != nil {
				if ps.Bandwidth.Up != nil {
					q.Set("upmbps", strconv.Itoa(*ps.Bandwidth.Up))
				}
				if ps.Bandwidth.Down != nil {
					q.Set("downmbps", strconv.Itoa(*ps.Bandwidth.Down))
				}
			}
			if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open && ps.HysteriaObfs.Password != nil {
				q.Set("obfsParam", *ps.HysteriaObfs.Password)
			}
			return fmt.Sprintf("hysteria://%s?%s#%s", formatHostPort(n.Host, n.Port), q.Encode(), frag)
		}
		if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open {
			q.Set("obfs", defaultStr(ps.HysteriaObfs.Type, "salamander"))
			if ps.HysteriaObfs.Password != nil {
				q.Set("obfs-password", *ps.HysteriaObfs.Password)
			}
		}
		return fmt.Sprintf("hysteria2://%s@%s?%s#%s", url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), q.Encode(), frag)

	case ProtocolTUIC:
		tlsObj := ps.EffectiveTLSSettings()
		q := url.Values{}
		q.Set("congestion_control", defaultStr(strVal(ps.CongestionControl), "bbr"))
		q.Set("udp_relay_mode", defaultStr(strVal(ps.UDPRelayMode), "native"))
		if len(ps.ALPN) > 0 {
			q.Set("alpn", strings.Join(ps.ALPN, ","))
		} else {
			q.Set("alpn", "h3")
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				q.Set("sni", *tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				q.Set("allow_insecure", "1")
			}
		}
		return fmt.Sprintf("tuic://%s:%s@%s?%s#%s", url.PathEscape(n.Password), url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), q.Encode(), frag)

	case ProtocolAnyTLS:
		tlsObj := ps.EffectiveTLSSettings()
		q := url.Values{}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				q.Set("sni", *tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				q.Set("insecure", "1")
			}
		}
		if fp := GetTLSFingerprint(ps.UTLS); fp != "" {
			q.Set("fp", fp)
		}
		return fmt.Sprintf("anytls://%s@%s?%s#%s", url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), q.Encode(), frag)

	case ProtocolSocks:
		cred := base64.StdEncoding.EncodeToString([]byte(n.Password + ":" + n.Password))
		return fmt.Sprintf("socks://%s@%s#%s", cred, formatHostPort(n.Host, n.Port), frag)

	case ProtocolHTTP:
		scheme := "http"
		if ps.TLSModeInt() > 0 {
			scheme = "https"
		}
		return fmt.Sprintf("%s://%s:%s@%s#%s", scheme, url.PathEscape(n.Password), url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), frag)

	default:
		return ""
	}
}

func buildShadowrocketURI(n *ResolvedNode) string {
	if n == nil {
		return ""
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		cipher := strVal(ps.Cipher)
		userInfo := base64.RawURLEncoding.EncodeToString([]byte(cipher + ":" + n.Password))
		u := fmt.Sprintf("ss://%s@%s", userInfo, formatHostPort(n.Host, n.Port))
		q := url.Values{}
		if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			q.Set("plugin", "obfs-local;obfs=http;obfs-host="+mapString(ps.ObfsSettings, "host"))
		} else if ps.Plugin != nil && strings.TrimSpace(*ps.Plugin) != "" {
			pStr := strings.TrimSpace(*ps.Plugin)
			if po := strings.TrimSpace(strVal(ps.PluginOpts)); po != "" {
				pStr += ";" + po
			}
			q.Set("plugin", pStr)
		}
		if enc := q.Encode(); enc != "" {
			u += "?" + enc
		}
		return u + "#" + url.QueryEscape(n.Name)

	case ProtocolVMess:
		netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")
		tlsObj := ps.EffectiveTLSSettings()
		rawCred := fmt.Sprintf("auto:%s@%s:%d", n.Password, n.Host, n.Port)
		encoded := base64.StdEncoding.EncodeToString([]byte(rawCred))
		q := url.Values{}
		q.Set("remarks", n.Name)
		q.Set("tfo", "1")
		if ps.TLSModeInt() > 0 {
			q.Set("tls", "1")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					q.Set("peer", *tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					q.Set("allowInsecure", "1")
				}
			}
		}
		switch netType {
		case "ws":
			q.Set("obfs", "websocket")
			if path := mapString(ps.NetworkSettings, "path"); path != "" {
				q.Set("path", path)
			}
			if host := firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")); host != "" {
				q.Set("obfsParam", host)
			}
		case "grpc":
			q.Set("obfs", "grpc")
			if sn := mapString(ps.NetworkSettings, "serviceName"); sn != "" {
				q.Set("path", sn)
			}
		case "h2":
			q.Set("obfs", "h2")
			if path := mapString(ps.NetworkSettings, "path"); path != "" {
				q.Set("path", path)
			}
		}
		return fmt.Sprintf("vmess://%s?%s", encoded, q.Encode())

	case ProtocolVLESS:
		netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		rawCred := fmt.Sprintf("auto:%s@%s:%d", n.Password, n.Host, n.Port)
		encoded := base64.StdEncoding.EncodeToString([]byte(rawCred))
		q := url.Values{}
		q.Set("remarks", n.Name)
		q.Set("obfs", netType)
		flow := strings.TrimSpace(strVal(ps.Flow))
		switch {
		case strings.Contains(flow, "vision"):
			q.Set("xtls", "2")
		case flow != "":
			q.Set("xtls", "1")
		default:
			q.Set("xtls", "0")
		}
		if tlsMode == 2 && ps.RealitySettings != nil {
			q.Set("tls", "1")
			if ps.RealitySettings.ServerName != nil {
				q.Set("peer", *ps.RealitySettings.ServerName)
			}
			if ps.RealitySettings.PublicKey != nil {
				q.Set("pbk", *ps.RealitySettings.PublicKey)
			}
			if ps.RealitySettings.ShortID != nil {
				q.Set("sid", *ps.RealitySettings.ShortID)
			}
		} else if tlsMode > 0 {
			q.Set("tls", "1")
			if tlsObj != nil {
				if tlsObj.ServerName != nil {
					q.Set("peer", *tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					q.Set("allowInsecure", "1")
				}
			}
		}
		applyURITransportParams(q, netType, ps.NetworkSettings)
		return fmt.Sprintf("vless://%s?%s", encoded, q.Encode())

	case ProtocolHysteria:
		ver := intVal(ps.Version, 2)
		tlsObj := ps.EffectiveTLSSettings()
		q := url.Values{}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				q.Set("peer", *tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				q.Set("insecure", "1")
			}
		}
		if n.Ports != "" {
			q.Set("mport", n.Ports)
		}
		if ver == 1 {
			q.Set("auth", n.Password)
			// Shadowrocket uses unencoded #name for hysteria/hysteria2.
			return fmt.Sprintf("hysteria://%s?%s#%s", formatHostPort(n.Host, n.Port), q.Encode(), n.Name)
		}
		q.Set("keepalive", "1")
		if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open {
			q.Set("obfs", defaultStr(ps.HysteriaObfs.Type, "salamander"))
			if ps.HysteriaObfs.Password != nil {
				q.Set("obfs-password", *ps.HysteriaObfs.Password)
			}
		}
		return fmt.Sprintf("hysteria2://%s@%s?%s#%s", url.PathEscape(n.Password), formatHostPort(n.Host, n.Port), q.Encode(), n.Name)

	case ProtocolTrojan, ProtocolTUIC, ProtocolAnyTLS, ProtocolSocks:
		return buildGeneralURI(n)

	default:
		return ""
	}
}

func applyURITransportParams(q url.Values, netType string, ns model.JSONMap) {
	switch netType {
	case "ws", "httpupgrade", "h2", "http", "xhttp":
		if path := mapString(ns, "path"); path != "" {
			q.Set("path", path)
		}
		if host := firstNonEmptyStr(mapNestedString(ns, "headers", "Host"), mapString(ns, "host")); host != "" {
			q.Set("host", host)
		}
		if netType == "xhttp" {
			if mode := mapString(ns, "mode"); mode != "" {
				q.Set("mode", mode)
			}
		}
	case "grpc":
		if sn := mapString(ns, "serviceName"); sn != "" {
			q.Set("serviceName", sn)
		}
	case "kcp":
		if seed := mapString(ns, "seed"); seed != "" {
			q.Set("seed", seed)
		}
	}
}
