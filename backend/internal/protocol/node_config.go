package protocol

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"yabox/internal/model"
)

// BuildNodeConfigOptions configures BuildNodeConfig output.
type BuildNodeConfigOptions struct {
	Parent            *model.Server
	Routes            []model.ServerRoute
	IncludeBaseConfig bool // true for HTTP /profile & /config, false for WS sync.config
	PushInterval      int
	PullInterval      int
}

// BuildNodeConfig constructs the UniProxy/V2bX/Xboard-compatible node configuration JSON
// across ALL 11 protocol types (including routes, custom_outbounds, custom_routes,
// normalized cert_config, base_config, SS2022 server_key, Reality, TLS, ECH, Multiplex, and AnyTLS padding).
func BuildNodeConfig(server *model.Server, opts BuildNodeConfigOptions) map[string]any {
	if server == nil {
		return map[string]any{}
	}
	proto := NormalizeProtocol(server.Type)
	ps := server.ProtocolSettings
	if ps == nil {
		ps = &model.ProtocolSettings{}
	}

	cfg := map[string]any{
		"protocol":    proto,
		"listen_ip":   "0.0.0.0",
		"server_port": server.ServerPort,
	}

	netName := ""
	if ps.Network != nil {
		netName = strings.TrimSpace(*ps.Network)
	}
	if netName == "" {
		switch proto {
		case ProtocolVMess, ProtocolVLESS, ProtocolTrojan:
			// V2bX Xray rejects an empty network string when building stream settings.
			netName = "tcp"
		}
	}
	if netName != "" {
		cfg["network"] = netName
	}
	if len(ps.NetworkSettings) > 0 {
		// Emit both camelCase and snake_case keys when present, and omit both when empty.
		// Emitting JSON null causes V2bX's json.RawMessage field to hold 4-byte []byte("null").
		ns := map[string]any(ps.NetworkSettings)
		cfg["networkSettings"] = ns
		cfg["network_settings"] = ns
	}

	switch proto {
	case ProtocolShadowsocks:
		cfg["cipher"] = nilOrString(ps.Cipher)
		cfg["plugin"] = nilOrString(ps.Plugin)
		cfg["plugin_opts"] = nilOrString(ps.PluginOpts)
		if ps.Obfs != nil && strings.TrimSpace(*ps.Obfs) != "" {
			cfg["obfs"] = strings.TrimSpace(*ps.Obfs)
		}
		if len(ps.ObfsSettings) > 0 {
			cfg["obfs_settings"] = map[string]any(ps.ObfsSettings)
		}
		// Supports 16-byte AND 32-byte SS2022 including 2022-blake3-chacha20-poly1305 + parent_id inheritance.
		if key := DeriveSS2022ServerKeyForServer(server, opts.Parent); key != "" {
			cfg["server_key"] = key
		} else {
			cfg["server_key"] = nil
		}

	case ProtocolVMess:
		tlsMode := ps.TLSModeInt()
		cfg["tls"] = tlsMode
		cfg["tls_settings"] = tlsSettingsForConfig(ps.EffectiveTLSSettings())
		if ps.Multiplex != nil {
			cfg["multiplex"] = ps.Multiplex
		}

	case ProtocolTrojan:
		tlsMode := ps.TLSModeInt()
		tlsObj := ps.EffectiveTLSSettings()
		serverName := resolveServerName(server, ps, tlsObj)
		cfg["host"] = server.Host
		cfg["server_name"] = nilOrNonEmpty(serverName)
		cfg["tls"] = tlsMode
		if tlsMode == 2 && ps.RealitySettings != nil {
			cfg["tls_settings"] = realitySettingsForConfig(ps.RealitySettings, ps.Extra)
		} else {
			cfg["tls_settings"] = tlsSettingsForConfig(tlsObj)
		}
		if ps.Multiplex != nil {
			cfg["multiplex"] = ps.Multiplex
		}

	case ProtocolVLESS:
		tlsMode := ps.TLSModeInt()
		cfg["tls"] = tlsMode
		cfg["flow"] = nilOrString(ps.Flow)
		if ps.Encryption != nil && ps.Encryption.Enabled {
			if ps.Encryption.Decryption != nil && strings.TrimSpace(*ps.Encryption.Decryption) != "" {
				cfg["decryption"] = strings.TrimSpace(*ps.Encryption.Decryption)
			} else {
				cfg["decryption"] = nil
			}
			if ps.Encryption.Encryption != nil && strings.TrimSpace(*ps.Encryption.Encryption) != "" {
				cfg["encryption"] = strings.TrimSpace(*ps.Encryption.Encryption)
			}
		} else {
			cfg["decryption"] = nil
		}
		if tlsMode == 2 && ps.RealitySettings != nil {
			cfg["tls_settings"] = realitySettingsForConfig(ps.RealitySettings, ps.Extra)
		} else {
			cfg["tls_settings"] = tlsSettingsForConfig(ps.EffectiveTLSSettings())
		}
		if ps.Multiplex != nil {
			cfg["multiplex"] = ps.Multiplex
		}

	case ProtocolHysteria:
		version := intVal(ps.Version, 2)
		tlsObj := ps.EffectiveTLSSettings()
		serverName := resolveServerName(server, ps, tlsObj)
		cfg["version"] = version
		cfg["host"] = server.Host
		cfg["server_name"] = nilOrNonEmpty(serverName)
		cfg["tls_settings"] = tlsSettingsForConfig(tlsObj)
		if ps.Bandwidth != nil {
			cfg["up_mbps"] = ps.Bandwidth.Up
			cfg["down_mbps"] = ps.Bandwidth.Down
		} else {
			cfg["up_mbps"] = nil
			cfg["down_mbps"] = nil
		}
		if version == 1 {
			if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open && ps.HysteriaObfs.Password != nil {
				cfg["obfs"] = *ps.HysteriaObfs.Password
			} else {
				cfg["obfs"] = nil
			}
		} else {
			cfg["ignore_client_bandwidth"] = extraBool(ps.Extra, "ignore_client_bandwidth", false)
			if ps.HysteriaObfs != nil && ps.HysteriaObfs.Open {
				obfsType := strings.TrimSpace(ps.HysteriaObfs.Type)
				if obfsType == "" {
					obfsType = "salamander"
				}
				cfg["obfs"] = obfsType
				cfg["obfs-password"] = nilOrString(ps.HysteriaObfs.Password)
			} else {
				cfg["obfs"] = nil
				cfg["obfs-password"] = nil
			}
		}

	case ProtocolTUIC:
		version := intVal(ps.Version, 5)
		tlsObj := ps.EffectiveTLSSettings()
		serverName := resolveServerName(server, ps, tlsObj)
		cc := strings.TrimSpace(strVal(ps.CongestionControl))
		if cc == "" {
			cc = "bbr"
		}
		cfg["version"] = version
		cfg["server_name"] = nilOrNonEmpty(serverName)
		cfg["congestion_control"] = cc
		cfg["tls_settings"] = tlsSettingsForConfig(tlsObj)
		cfg["auth_timeout"] = "3s"
		cfg["zero_rtt_handshake"] = extraBool(ps.Extra, "zero_rtt_handshake", false)
		cfg["heartbeat"] = "3s"
		if ps.UDPRelayMode != nil && strings.TrimSpace(*ps.UDPRelayMode) != "" {
			cfg["udp_relay_mode"] = strings.TrimSpace(*ps.UDPRelayMode)
		}
		if len(ps.ALPN) > 0 {
			cfg["alpn"] = ps.ALPN
		}

	case ProtocolAnyTLS:
		tlsObj := ps.EffectiveTLSSettings()
		serverName := resolveServerName(server, ps, tlsObj)
		padding := ps.PaddingScheme
		if len(padding) == 0 {
			padding = model.DefaultAnyTLSPaddingScheme()
		}
		cfg["server_name"] = nilOrNonEmpty(serverName)
		// V2bX sets node.Security = node.AnyTLS.Tls (1=TLS, 2=Reality); AnyTLS requires TLS at minimum.
		if ps.TLSModeInt() == 2 && ps.RealitySettings != nil {
			cfg["tls"] = 2
			cfg["tls_settings"] = realitySettingsForConfig(ps.RealitySettings, ps.Extra)
		} else {
			cfg["tls"] = 1
			cfg["tls_settings"] = tlsSettingsForConfig(tlsObj)
		}
		cfg["padding_scheme"] = padding

	case ProtocolNaive:
		tlsObj := ps.EffectiveTLSSettings()
		serverName := resolveServerName(server, ps, tlsObj)
		tlsMode := 1
		if ps.TLSMode != nil {
			tlsMode = *ps.TLSMode
		}
		cfg["server_name"] = nilOrNonEmpty(serverName)
		cfg["tls"] = tlsMode
		cfg["tls_settings"] = tlsSettingsForConfig(tlsObj)

	case ProtocolSocks, ProtocolHTTP:
		cfg["tls"] = ps.TLSModeInt()
		cfg["tls_settings"] = tlsSettingsForConfig(ps.EffectiveTLSSettings())

	case ProtocolMieru:
		transport := strings.ToUpper(strings.TrimSpace(strVal(ps.Transport)))
		if transport == "" {
			transport = "TCP"
		}
		cfg["transport"] = transport
		cfg["traffic_pattern"] = nilOrString(ps.TrafficPattern)
		if ps.Multiplex != nil {
			cfg["multiplex"] = ps.Multiplex
		}
	}

	// Optional route rules
	if len(opts.Routes) > 0 {
		routes := make([]map[string]any, 0, len(opts.Routes))
		for _, r := range opts.Routes {
			matches := []string(r.Match)
			if matches == nil {
				matches = []string{}
			}
			// V2bX accesses matchs[0] unconditionally for dns routes and panics on null match.
			if strings.EqualFold(r.Action, "dns") && len(matches) == 0 {
				continue
			}
			entry := map[string]any{
				"id":     r.ID,
				"match":  matches,
				"action": r.Action,
			}
			if r.ActionValue != nil {
				entry["action_value"] = *r.ActionValue
			} else {
				entry["action_value"] = nil
			}
			routes = append(routes, entry)
		}
		if len(routes) > 0 {
			cfg["routes"] = routes
		}
	}

	if len(server.CustomOutbounds) > 0 {
		cfg["custom_outbounds"] = []map[string]any(server.CustomOutbounds)
	}
	if len(server.CustomRoutes) > 0 {
		cfg["custom_routes"] = []map[string]any(server.CustomRoutes)
	}

	if normCert := normalizeCertConfig(server.CertConfig); normCert != nil {
		cfg["cert_config"] = normCert
	}

	if opts.IncludeBaseConfig {
		pushInt := opts.PushInterval
		if pushInt <= 0 {
			pushInt = 60
		}
		pullInt := opts.PullInterval
		if pullInt <= 0 {
			pullInt = 60
		}
		cfg["base_config"] = map[string]any{
			"push_interval": pushInt,
			"pull_interval": pullInt,
		}
	}

	return cfg
}

// ComputeETag marshals v to JSON and computes a quoted SHA-1 ETag matching Xboard/UniProxy clients.
func ComputeETag(v any) (etag string, rawJSON []byte, err error) {
	rawJSON, err = json.Marshal(v)
	if err != nil {
		return "", nil, err
	}
	sum := sha1.Sum(rawJSON)
	etag = `"` + hex.EncodeToString(sum[:]) + `"`
	return etag, rawJSON, nil
}

// MatchesIfNoneMatch checks whether an HTTP If-None-Match header matches etag.
func MatchesIfNoneMatch(headerVal, etag string) bool {
	if strings.TrimSpace(headerVal) == "" || etag == "" {
		return false
	}
	cleanTarget := strings.Trim(strings.TrimPrefix(strings.TrimSpace(etag), "W/"), `"`)
	for _, part := range strings.Split(headerVal, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" {
			return true
		}
		cleanCand := strings.Trim(strings.TrimPrefix(candidate, "W/"), `"`)
		if cleanCand == cleanTarget {
			return true
		}
	}
	return false
}

func normalizeCertConfig(cc *model.CertConfig) map[string]any {
	if cc == nil {
		return nil
	}
	mode := strings.ToLower(cc.EffectiveMode())
	if mode == "" || mode == "none" {
		return nil
	}
	out := map[string]any{
		"cert_mode": mode,
	}
	for k, v := range cc.Extra {
		if k == "mode" {
			continue
		}
		out[k] = v
	}
	if cc.CertDomain != "" {
		out["cert_domain"] = cc.CertDomain
	}
	if cc.Provider != "" {
		out["provider"] = cc.Provider
	}
	if cc.Email != "" {
		out["email"] = cc.Email
	}
	if len(cc.DNSEnv) > 0 {
		out["dns_env"] = cc.DNSEnv
	}
	if cc.CertFile != "" {
		out["cert_file"] = cc.CertFile
	}
	if cc.KeyFile != "" {
		out["key_file"] = cc.KeyFile
	}
	if cc.RejectUnknownSNI != nil {
		out["reject_unknown_sni"] = *cc.RejectUnknownSNI
	}
	return out
}

func tlsSettingsForConfig(ts *model.TLSSettings) any {
	if ts == nil {
		return nil
	}
	if ts.ECH == nil {
		return ts
	}
	out := map[string]any{
		"allow_insecure": ts.AllowInsecure,
	}
	if ts.ServerName != nil && strings.TrimSpace(*ts.ServerName) != "" {
		out["server_name"] = strings.TrimSpace(*ts.ServerName)
	}
	if ts.UTLS != nil {
		out["utls"] = ts.UTLS
	}
	ech := map[string]any{
		"enabled": ts.ECH.Enabled,
	}
	if ts.ECH.Config != nil && strings.TrimSpace(*ts.ECH.Config) != "" {
		c := strings.TrimSpace(*ts.ECH.Config)
		ech["config"] = c
		ech["config_list"] = c
	}
	if ts.ECH.QueryServerName != nil && strings.TrimSpace(*ts.ECH.QueryServerName) != "" {
		ech["query_server_name"] = strings.TrimSpace(*ts.ECH.QueryServerName)
	}
	if ts.ECH.Key != nil && strings.TrimSpace(*ts.ECH.Key) != "" {
		k := strings.TrimSpace(*ts.ECH.Key)
		ech["key"] = k
		// V2bX Xray reads server_keys / private_key for inbound ECH decryption.
		ech["server_keys"] = k
		ech["private_key"] = k
	}
	if ts.ECH.KeyPath != nil && strings.TrimSpace(*ts.ECH.KeyPath) != "" {
		ech["key_path"] = strings.TrimSpace(*ts.ECH.KeyPath)
	}
	if ts.ECH.ConfigPath != nil && strings.TrimSpace(*ts.ECH.ConfigPath) != "" {
		ech["config_path"] = strings.TrimSpace(*ts.ECH.ConfigPath)
	}
	out["ech"] = ech
	return out
}

func realitySettingsForConfig(rs *model.RealitySettings, extra map[string]any) map[string]any {
	if rs == nil {
		return nil
	}
	serverPort := "443"
	if rs.ServerPort != nil && strings.TrimSpace(*rs.ServerPort) != "" {
		serverPort = strings.TrimSpace(*rs.ServerPort)
	}
	out := map[string]any{
		"server_port":    serverPort,
		"allow_insecure": rs.AllowInsecure,
	}
	if rs.ServerName != nil && strings.TrimSpace(*rs.ServerName) != "" {
		out["server_name"] = strings.TrimSpace(*rs.ServerName)
	}
	if rs.PublicKey != nil && strings.TrimSpace(*rs.PublicKey) != "" {
		out["public_key"] = strings.TrimSpace(*rs.PublicKey)
	}
	if rs.PrivateKey != nil && strings.TrimSpace(*rs.PrivateKey) != "" {
		out["private_key"] = strings.TrimSpace(*rs.PrivateKey)
	}
	if rs.ShortID != nil && strings.TrimSpace(*rs.ShortID) != "" {
		out["short_id"] = strings.TrimSpace(*rs.ShortID)
	}
	if rs.Fingerprint != nil && strings.TrimSpace(*rs.Fingerprint) != "" {
		out["fingerprint"] = strings.TrimSpace(*rs.Fingerprint)
	}
	if extra != nil {
		if dest, ok := extra["dest"].(string); ok && strings.TrimSpace(dest) != "" {
			out["dest"] = strings.TrimSpace(dest)
		}
		if rawXver, ok := extra["xver"]; ok && rawXver != nil {
			// V2bX decodes xver with `json:"xver,string"`; always emit as a numeric string.
			switch v := rawXver.(type) {
			case string:
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					out["xver"] = trimmed
				}
			case float64:
				out["xver"] = strconv.FormatUint(uint64(v), 10)
			case int:
				if v >= 0 {
					out["xver"] = strconv.Itoa(v)
				}
			case int64:
				if v >= 0 {
					out["xver"] = strconv.FormatInt(v, 10)
				}
			}
		}
	}
	return out
}

func extraBool(extra map[string]any, key string, def bool) bool {
	if extra == nil {
		return def
	}
	v, ok := extra[key]
	if !ok || v == nil {
		return def
	}
	switch typed := v.(type) {
	case bool:
		return typed
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(typed))
		if err == nil {
			return b
		}
	case float64:
		return typed != 0
	case int:
		return typed != 0
	}
	return def
}

func resolveServerName(server *model.Server, ps *model.ProtocolSettings, tlsObj *model.TLSSettings) string {
	if tlsObj != nil && tlsObj.ServerName != nil && strings.TrimSpace(*tlsObj.ServerName) != "" {
		return strings.TrimSpace(*tlsObj.ServerName)
	}
	if ps != nil && ps.ServerName != nil && strings.TrimSpace(*ps.ServerName) != "" {
		return strings.TrimSpace(*ps.ServerName)
	}
	if server != nil {
		return server.Host
	}
	return ""
}

func nilOrString(p *string) any {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return strings.TrimSpace(*p)
}

func nilOrNonEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.TrimSpace(s)
}
