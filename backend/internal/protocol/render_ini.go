package protocol

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"yabox/internal/model"
)

// RenderSurge renders a Surge managed INI configuration file.
func RenderSurge(nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	return renderSurgeFamily(ClientSurge, nodes, tpl, opts)
}

// RenderSurfboard renders a Surfboard managed INI configuration file.
func RenderSurfboard(nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	return renderSurgeFamily(ClientSurfboard, nodes, tpl, opts)
}

func renderSurgeFamily(variant string, nodes []*ResolvedNode, tpl string, opts RenderOptions) ([]byte, error) {
	if strings.TrimSpace(tpl) == "" {
		tpl = DefaultTemplate(variant)
	}
	brandName := NeutralBrandName(opts.BrandName, "Profile")

	proxyLines := make([]string, 0, len(nodes))
	proxyNames := make([]string, 0, len(nodes))
	for _, n := range nodes {
		line := buildSurgeProxyLine(variant, n)
		if line == "" {
			continue
		}
		proxyLines = append(proxyLines, line)
		proxyNames = append(proxyNames, n.Name)
	}

	subInfo := "Active"
	if opts.User != nil {
		used := FormatTraffic(opts.User.U + opts.User.D)
		total := FormatTraffic(opts.User.TransferEnable)
		exp := "Never"
		if opts.User.ExpiredAt != nil && *opts.User.ExpiredAt > 0 {
			exp = time.Unix(*opts.User.ExpiredAt, 0).UTC().Format("2006-01-02")
		}
		subInfo = fmt.Sprintf("Used: %s / %s\\nExpire: %s", used, total, exp)
	}

	subsDomain := cleanHostForRule(opts.RequestHost)
	if subsDomain == "" {
		subsDomain = "example.invalid"
	}

	proxyGroup := strings.Join(proxyNames, ", ")
	if proxyGroup == "" {
		proxyGroup = "DIRECT"
	}

	repl := strings.NewReplacer(
		"$app_name", brandName,
		"$subs_link", opts.RequestURL,
		"$subs_domain", subsDomain,
		"$proxies", strings.Join(proxyLines, "\r\n"),
		"$proxy_group", proxyGroup,
		"$subscribe_info", subInfo,
	)
	return []byte(repl.Replace(tpl)), nil
}

func buildSurgeProxyLine(variant string, n *ResolvedNode) string {
	if n == nil {
		return ""
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	name := strings.ReplaceAll(n.Name, "=", "-")

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		parts := []string{
			fmt.Sprintf("%s = ss", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			"encrypt-method=" + strVal(ps.Cipher),
			"password=" + n.Password,
			"udp-relay=true",
		}
		if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			parts = append(parts, "obfs=http")
			if host := mapString(ps.ObfsSettings, "host"); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolVMess:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = vmess", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			"username=" + n.Password,
			"vmess-aead=true",
		}
		if ps.TLSModeInt() > 0 {
			parts = append(parts, "tls=true")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					parts = append(parts, "sni="+*tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					parts = append(parts, "skip-cert-verify=true")
				}
			}
		}
		if strings.EqualFold(strVal(ps.Network), "ws") {
			parts = append(parts, "ws=true")
			if path := mapString(ps.NetworkSettings, "path"); path != "" {
				parts = append(parts, "ws-path="+path)
			}
			if host := firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")); host != "" {
				parts = append(parts, "ws-headers=Host:"+host)
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolTrojan:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = trojan", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			"password=" + n.Password,
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "sni="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolHysteria:
		if variant != ClientSurge || intVal(ps.Version, 2) != 2 {
			return ""
		}
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = hysteria2", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			"password=" + n.Password,
		}
		if ps.Bandwidth != nil && ps.Bandwidth.Down != nil && *ps.Bandwidth.Down > 0 {
			parts = append(parts, fmt.Sprintf("download-bandwidth=%d", *ps.Bandwidth.Down))
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "sni="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolAnyTLS:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = anytls", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			"password=" + n.Password,
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "sni="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolSocks:
		if variant != ClientSurge {
			return ""
		}
		kind := "socks5"
		if ps.TLSModeInt() > 0 {
			kind = "socks5-tls"
		}
		parts := []string{
			fmt.Sprintf("%s = %s", name, kind),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			n.Password,
			n.Password,
		}
		if ps.TLSModeInt() > 0 {
			if tlsObj := ps.EffectiveTLSSettings(); tlsObj != nil && tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolHTTP:
		if variant != ClientSurge {
			return ""
		}
		kind := "http"
		if ps.TLSModeInt() > 0 {
			kind = "https"
		}
		parts := []string{
			fmt.Sprintf("%s = %s", name, kind),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			n.Password,
			n.Password,
		}
		if ps.TLSModeInt() > 0 {
			if tlsObj := ps.EffectiveTLSSettings(); tlsObj != nil && tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	default:
		return ""
	}
}

// RenderLoon renders a plain CRLF Loon node list.
func RenderLoon(nodes []*ResolvedNode, _ RenderOptions) ([]byte, error) {
	lines := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if line := buildLoonLine(n); line != "" {
			lines = append(lines, line)
		}
	}
	raw := strings.Join(lines, "\r\n")
	if len(lines) > 0 {
		raw += "\r\n"
	}
	return []byte(raw), nil
}

func buildLoonLine(n *ResolvedNode) string {
	if n == nil {
		return ""
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	name := strings.ReplaceAll(n.Name, "=", "-")
	netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		parts := []string{
			fmt.Sprintf("%s = Shadowsocks", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			strVal(ps.Cipher),
			fmt.Sprintf("%q", n.Password),
			"udp=true",
		}
		if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			parts = append(parts, "obfs-name=http")
			if host := mapString(ps.ObfsSettings, "host"); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolVMess:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = vmess", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			"auto",
			fmt.Sprintf("%q", n.Password),
			"transport=" + netType,
		}
		if path := mapString(ps.NetworkSettings, "path"); path != "" {
			parts = append(parts, "path="+path)
		}
		if host := firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")); host != "" {
			parts = append(parts, "host="+host)
		}
		if ps.TLSModeInt() > 0 {
			parts = append(parts, "over-tls=true")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					parts = append(parts, "tls-name="+*tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					parts = append(parts, "skip-cert-verify=true")
				}
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolVLESS:
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = VLESS", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			fmt.Sprintf("%q", n.Password),
			"transport=" + netType,
		}
		if flow := strings.TrimSpace(strVal(ps.Flow)); flow != "" {
			parts = append(parts, "flow="+flow)
		}
		if path := mapString(ps.NetworkSettings, "path"); path != "" {
			parts = append(parts, "path="+path)
		}
		if host := firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")); host != "" {
			parts = append(parts, "host="+host)
		}
		if tlsMode == 2 && ps.RealitySettings != nil {
			parts = append(parts, "over-tls=true")
			if ps.RealitySettings.PublicKey != nil {
				parts = append(parts, "public-key="+*ps.RealitySettings.PublicKey)
			}
			if ps.RealitySettings.ShortID != nil {
				parts = append(parts, "short-id="+*ps.RealitySettings.ShortID)
			}
			if ps.RealitySettings.ServerName != nil {
				parts = append(parts, "tls-name="+*ps.RealitySettings.ServerName)
			}
		} else if tlsMode > 0 {
			parts = append(parts, "over-tls=true")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					parts = append(parts, "tls-name="+*tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					parts = append(parts, "skip-cert-verify=true")
				}
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolTrojan:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = trojan", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			fmt.Sprintf("%q", n.Password),
		}
		if netType != "tcp" {
			parts = append(parts, "transport="+netType)
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "tls-name="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolHysteria:
		if intVal(ps.Version, 2) != 2 {
			return ""
		}
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = Hysteria2", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			fmt.Sprintf("%q", n.Password),
		}
		if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open && ps.HysteriaObfs.Password != nil {
			parts = append(parts, "salamander-password="+*ps.HysteriaObfs.Password)
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "sni="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	case ProtocolAnyTLS:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("%s = AnyTLS", name),
			n.Host,
			fmt.Sprintf("%d", n.Port),
			fmt.Sprintf("%q", n.Password),
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "sni="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "skip-cert-verify=true")
			}
		}
		return strings.Join(parts, ", ")

	default:
		return ""
	}
}

// RenderQuantumultX renders a Base64-encoded CRLF Quantumult X server list.
func RenderQuantumultX(nodes []*ResolvedNode, _ RenderOptions) ([]byte, error) {
	lines := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if line := buildQuantumultXLine(n); line != "" {
			lines = append(lines, line)
		}
	}
	raw := strings.Join(lines, "\r\n")
	if len(lines) > 0 {
		raw += "\r\n"
	}
	return []byte(base64.StdEncoding.EncodeToString([]byte(raw))), nil
}

func buildQuantumultXLine(n *ResolvedNode) string {
	if n == nil {
		return ""
	}
	ps := n.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}
	netType := defaultStr(strings.ToLower(strVal(ps.Network)), "tcp")

	switch NormalizeProtocol(n.Type) {
	case ProtocolShadowsocks:
		parts := []string{
			fmt.Sprintf("shadowsocks=%s:%d", n.Host, n.Port),
			"method=" + strVal(ps.Cipher),
			"password=" + n.Password,
			"udp-relay=true",
		}
		if ps.Obfs != nil && strings.EqualFold(strings.TrimSpace(*ps.Obfs), "http") {
			parts = append(parts, "obfs=http")
			if host := mapString(ps.ObfsSettings, "host"); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
		}
		parts = append(parts, "tag="+n.Name)
		return strings.Join(parts, ", ")

	case ProtocolVMess:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("vmess=%s:%d", n.Host, n.Port),
			"method=auto",
			"password=" + n.Password,
			"aead=true",
		}
		if netType == "ws" {
			if ps.TLSModeInt() > 0 {
				parts = append(parts, "obfs=wss")
			} else {
				parts = append(parts, "obfs=ws")
			}
			if path := mapString(ps.NetworkSettings, "path"); path != "" {
				parts = append(parts, "obfs-uri="+path)
			}
			if host := firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
		} else if ps.TLSModeInt() > 0 {
			parts = append(parts, "obfs=over-tls")
			if tlsObj != nil && tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "obfs-host="+*tlsObj.ServerName)
			}
		}
		if tlsObj != nil && tlsObj.AllowInsecure {
			parts = append(parts, "tls-verification=false")
		}
		parts = append(parts, "tag="+n.Name)
		return strings.Join(parts, ", ")

	case ProtocolVLESS:
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("vless=%s:%d", n.Host, n.Port),
			"method=none",
			"password=" + n.Password,
		}
		if flow := strings.TrimSpace(strVal(ps.Flow)); flow != "" {
			parts = append(parts, "vless-flow="+flow)
		}
		if tlsMode == 2 && ps.RealitySettings != nil {
			parts = append(parts, "obfs=over-tls")
			if ps.RealitySettings.PublicKey != nil {
				parts = append(parts, "reality-base64-pubkey="+*ps.RealitySettings.PublicKey)
			}
			if ps.RealitySettings.ShortID != nil {
				parts = append(parts, "reality-hex-shortid="+*ps.RealitySettings.ShortID)
			}
			if ps.RealitySettings.ServerName != nil {
				parts = append(parts, "obfs-host="+*ps.RealitySettings.ServerName)
			}
		} else if netType == "ws" {
			if tlsMode > 0 {
				parts = append(parts, "obfs=wss")
			} else {
				parts = append(parts, "obfs=ws")
			}
			if path := mapString(ps.NetworkSettings, "path"); path != "" {
				parts = append(parts, "obfs-uri="+path)
			}
			if host := firstNonEmptyStr(mapNestedString(ps.NetworkSettings, "headers", "Host"), mapString(ps.NetworkSettings, "host")); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
		} else if tlsMode > 0 {
			parts = append(parts, "obfs=over-tls")
			if tlsObj != nil && tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "obfs-host="+*tlsObj.ServerName)
			}
		}
		if tlsObj != nil && tlsObj.AllowInsecure {
			parts = append(parts, "tls-verification=false")
		}
		parts = append(parts, "tag="+n.Name)
		return strings.Join(parts, ", ")

	case ProtocolTrojan:
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("trojan=%s:%d", n.Host, n.Port),
			"password=" + n.Password,
		}
		if tlsMode == 2 && ps.RealitySettings != nil {
			parts = append(parts, "over-tls=true")
			if ps.RealitySettings.PublicKey != nil {
				parts = append(parts, "reality-base64-pubkey="+*ps.RealitySettings.PublicKey)
			}
			if ps.RealitySettings.ShortID != nil {
				parts = append(parts, "reality-hex-shortid="+*ps.RealitySettings.ShortID)
			}
			if ps.RealitySettings.ServerName != nil {
				parts = append(parts, "tls-host="+*ps.RealitySettings.ServerName)
			}
		} else {
			parts = append(parts, "over-tls=true")
			if tlsObj != nil {
				if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
					parts = append(parts, "tls-host="+*tlsObj.ServerName)
				}
				if tlsObj.AllowInsecure {
					parts = append(parts, "tls-verification=false")
				}
			}
		}
		if netType == "ws" {
			parts = append(parts, "obfs=wss")
			if path := mapString(ps.NetworkSettings, "path"); path != "" {
				parts = append(parts, "obfs-uri="+path)
			}
		}
		parts = append(parts, "tag="+n.Name)
		return strings.Join(parts, ", ")

	case ProtocolAnyTLS:
		tlsObj := ps.EffectiveTLSSettings()
		parts := []string{
			fmt.Sprintf("anytls=%s:%d", n.Host, n.Port),
			"password=" + n.Password,
			"over-tls=true",
		}
		if tlsObj != nil {
			if tlsObj.ServerName != nil && *tlsObj.ServerName != "" {
				parts = append(parts, "tls-host="+*tlsObj.ServerName)
			}
			if tlsObj.AllowInsecure {
				parts = append(parts, "tls-verification=false")
			}
		}
		parts = append(parts, "tag="+n.Name)
		return strings.Join(parts, ", ")

	case ProtocolSocks:
		parts := []string{
			fmt.Sprintf("socks5=%s:%d", n.Host, n.Port),
			"username=" + n.Password,
			"password=" + n.Password,
			"tag=" + n.Name,
		}
		return strings.Join(parts, ", ")

	case ProtocolHTTP:
		parts := []string{
			fmt.Sprintf("http=%s:%d", n.Host, n.Port),
			"username=" + n.Password,
			"password=" + n.Password,
		}
		if ps.TLSModeInt() > 0 {
			parts = append(parts, "over-tls=true")
		}
		parts = append(parts, "tag="+n.Name)
		return strings.Join(parts, ", ")

	default:
		return ""
	}
}
