package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// All 11 supported proxy protocol types in v2_server.type.
const (
	ProtocolShadowsocks = "shadowsocks"
	ProtocolVMess       = "vmess"
	ProtocolVLESS       = "vless"
	ProtocolTrojan      = "trojan"
	ProtocolHysteria    = "hysteria"
	ProtocolTUIC        = "tuic"
	ProtocolAnyTLS      = "anytls"
	ProtocolSocks       = "socks"
	ProtocolNaive       = "naive"
	ProtocolHTTP        = "http"
	ProtocolMieru       = "mieru"
)

// ValidServerTypes lists all 11 canonical protocol types supported by Yabox and Xboard.
var ValidServerTypes = []string{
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

// NormalizeServerType canonicalizes protocol type aliases (v2ray -> vmess, ss -> shadowsocks, hysteria2/hy2/hy -> hysteria).
func NormalizeServerType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "v2ray":
		return ProtocolVMess
	case "ss":
		return ProtocolShadowsocks
	case "hysteria2", "hy2", "hysteria1", "hy":
		return ProtocolHysteria
	default:
		return strings.ToLower(strings.TrimSpace(t))
	}
}

// IsValidServerType reports whether t (after alias normalization) is one of the 11 protocols.
func IsValidServerType(t string) bool {
	norm := NormalizeServerType(t)
	for _, valid := range ValidServerTypes {
		if norm == valid {
			return true
		}
	}
	return false
}

// DefaultAnyTLSPaddingScheme returns Xboard's canonical 9-line AnyTLS padding scheme.
func DefaultAnyTLSPaddingScheme() []string {
	return []string{
		"stop=8",
		"0=30-30",
		"1=100-400",
		"2=400-500,c,500-1000,c,500-1000,c,500-1000,c,500-1000",
		"3=9-9,500-1000",
		"4=500-1000",
		"5=500-1000",
		"6=500-1000",
		"7=500-1000",
	}
}

// ECHSettings represents TLS Encrypted Client Hello settings.
type ECHSettings struct {
	Enabled         bool    `json:"enabled"`
	Config          *string `json:"config,omitempty"`
	QueryServerName *string `json:"query_server_name,omitempty"`
	Key             *string `json:"key,omitempty"`
	KeyPath         *string `json:"key_path,omitempty"`
	ConfigPath      *string `json:"config_path,omitempty"`
}

// TLSSettings maps both tls_settings (trojan/vmess/vless/socks/naive/http) and tls (hysteria/tuic/anytls).
type TLSSettings struct {
	ServerName    *string       `json:"server_name,omitempty"`
	AllowInsecure bool          `json:"allow_insecure"`
	UTLS          *UTLSSettings `json:"utls,omitempty"`
	ECH           *ECHSettings  `json:"ech,omitempty"`
}

// RealitySettings configures XTLS Reality for vless and trojan (when tls == 2).
// ServerPort accepts both JSON numbers (443) and strings ("443") for frontend and Xboard compatibility.
type RealitySettings struct {
	ServerName    *string `json:"server_name,omitempty"`
	ServerPort    *string `json:"server_port,omitempty"`
	PublicKey     *string `json:"public_key,omitempty"`
	PrivateKey    *string `json:"private_key,omitempty"`
	ShortID       *string `json:"short_id,omitempty"`
	Fingerprint   *string `json:"fingerprint,omitempty"`
	AllowInsecure bool    `json:"allow_insecure"`
}

func (rs *RealitySettings) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) {
		*rs = RealitySettings{}
		return nil
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return fmt.Errorf("unmarshal RealitySettings: %w", err)
	}

	type realityAlias struct {
		ServerName    *string `json:"server_name,omitempty"`
		PublicKey     *string `json:"public_key,omitempty"`
		PrivateKey    *string `json:"private_key,omitempty"`
		ShortID       *string `json:"short_id,omitempty"`
		Fingerprint   *string `json:"fingerprint,omitempty"`
		AllowInsecure bool    `json:"allow_insecure"`
	}
	var decoded realityAlias
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return fmt.Errorf("unmarshal RealitySettings fields: %w", err)
	}

	out := RealitySettings{
		ServerName:    decoded.ServerName,
		PublicKey:     decoded.PublicKey,
		PrivateKey:    decoded.PrivateKey,
		ShortID:       decoded.ShortID,
		Fingerprint:   decoded.Fingerprint,
		AllowInsecure: decoded.AllowInsecure,
	}

	if rawPort, ok := rawMap["server_port"]; ok {
		p := bytes.TrimSpace(rawPort)
		if len(p) > 0 && !bytes.Equal(p, []byte("null")) {
			switch p[0] {
			case '"':
				var s string
				if err := json.Unmarshal(p, &s); err != nil {
					return fmt.Errorf("unmarshal RealitySettings.server_port string: %w", err)
				}
				if s = strings.TrimSpace(s); s != "" {
					out.ServerPort = &s
				}
			default:
				var num json.Number
				dec := json.NewDecoder(bytes.NewReader(p))
				dec.UseNumber()
				if err := dec.Decode(&num); err != nil {
					return fmt.Errorf("unmarshal RealitySettings.server_port number: %w", err)
				}
				if i, err := num.Int64(); err == nil {
					s := strconv.FormatInt(i, 10)
					out.ServerPort = &s
				} else if s := strings.TrimSpace(num.String()); s != "" {
					out.ServerPort = &s
				}
			}
		}
	}

	*rs = out
	return nil
}

// UTLSSettings configures uTLS client fingerprint settings.
type UTLSSettings struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// BrutalSettings configures Hysteria/Sing-box TCP Brutal congestion control inside multiplex.
type BrutalSettings struct {
	Enabled  bool `json:"enabled"`
	UpMbps   *int `json:"up_mbps,omitempty"`
	DownMbps *int `json:"down_mbps,omitempty"`
}

// MultiplexSettings configures connection multiplexing (trojan, vmess, vless, mieru).
type MultiplexSettings struct {
	Enabled        bool            `json:"enabled"`
	Protocol       string          `json:"protocol,omitempty"`
	MaxConnections *int            `json:"max_connections,omitempty"`
	Padding        bool            `json:"padding"`
	Brutal         *BrutalSettings `json:"brutal,omitempty"`
}

// VLESSEncryptionSettings configures VLESS native encryption / post-quantum encryption.
type VLESSEncryptionSettings struct {
	Enabled    bool    `json:"enabled"`
	Encryption *string `json:"encryption,omitempty"`
	Decryption *string `json:"decryption,omitempty"`
}

// HysteriaBandwidth configures Hysteria v1/v2 Mbps bandwidth caps.
type HysteriaBandwidth struct {
	Up   *int `json:"up,omitempty"`
	Down *int `json:"down,omitempty"`
}

// HysteriaObfs configures Hysteria salamander obfuscation.
type HysteriaObfs struct {
	Open     bool    `json:"open"`
	Type     string  `json:"type,omitempty"`
	Password *string `json:"password,omitempty"`
}

// ProtocolSettings models v2_server.protocol_settings across ALL 11 proxy protocols
// while cleanly handling polymorphic JSON keys:
//   - "tls": int (0/1/2) in trojan/vmess/vless/socks/naive/http vs object (*TLSSettings) in hysteria/tuic/anytls
//   - "obfs": string ("http") in shadowsocks vs object (*HysteriaObfs) in hysteria
type ProtocolSettings struct {
	// Shared TLS / Reality / uTLS / Multiplex
	TLSMode         *int               `json:"-"` // polymorphic "tls" when numeric
	TLS             *TLSSettings       `json:"-"` // polymorphic "tls" when object (hysteria/tuic/anytls)
	TLSSettings     *TLSSettings       `json:"tls_settings,omitempty"`
	RealitySettings *RealitySettings   `json:"reality_settings,omitempty"`
	UTLS            *UTLSSettings      `json:"utls,omitempty"`
	Multiplex       *MultiplexSettings `json:"multiplex,omitempty"`

	// Transport (trojan, vmess, vless)
	Network         *string `json:"network,omitempty"`
	NetworkSettings JSONMap `json:"network_settings,omitempty"`
	Rules           any     `json:"rules,omitempty"`

	// Legacy root Trojan TLS fields
	ServerName    *string `json:"server_name,omitempty"`
	AllowInsecure *bool   `json:"allow_insecure,omitempty"`

	// VLESS
	Flow       *string                  `json:"flow,omitempty"`
	Encryption *VLESSEncryptionSettings `json:"encryption,omitempty"`

	// Shadowsocks
	Cipher       *string `json:"cipher,omitempty"`
	Obfs         *string `json:"-"` // polymorphic "obfs" when string (shadowsocks)
	ObfsSettings JSONMap `json:"obfs_settings,omitempty"`
	Plugin       *string `json:"plugin,omitempty"`
	PluginOpts   *string `json:"plugin_opts,omitempty"`

	// Hysteria & TUIC
	Version           *int               `json:"version,omitempty"`
	Bandwidth         *HysteriaBandwidth `json:"bandwidth,omitempty"`
	HysteriaObfs      *HysteriaObfs      `json:"-"` // polymorphic "obfs" when object (hysteria)
	HopInterval       *int               `json:"hop_interval,omitempty"`
	CongestionControl *string            `json:"congestion_control,omitempty"`
	ALPN              []string           `json:"-"` // polymorphic "alpn": string ("h3") or array (["h3"])
	UDPRelayMode      *string            `json:"udp_relay_mode,omitempty"`

	// AnyTLS
	PaddingScheme []string `json:"padding_scheme,omitempty"`

	// Mieru
	Transport      *string `json:"transport,omitempty"`
	TrafficPattern *string `json:"traffic_pattern,omitempty"`

	// Extra preserves any additional protocol-specific or future JSON keys verbatim.
	Extra map[string]any `json:"-"`
}

// EffectiveTLSSettings returns the applicable TLS object regardless of whether it was
// stored under tls_settings, tls (object), or legacy root server_name/allow_insecure.
func (ps *ProtocolSettings) EffectiveTLSSettings() *TLSSettings {
	if ps == nil {
		return nil
	}
	if ps.TLSSettings != nil {
		return ps.TLSSettings
	}
	if ps.TLS != nil {
		return ps.TLS
	}
	if ps.ServerName != nil || ps.AllowInsecure != nil {
		ts := &TLSSettings{ServerName: ps.ServerName}
		if ps.AllowInsecure != nil {
			ts.AllowInsecure = *ps.AllowInsecure
		}
		return ts
	}
	return nil
}

// TLSModeInt returns the numeric TLS mode (0=off, 1=TLS, 2=Reality), or 0 if unset.
func (ps *ProtocolSettings) TLSModeInt() int {
	if ps == nil || ps.TLSMode == nil {
		return 0
	}
	return *ps.TLSMode
}

// AsMap converts ProtocolSettings into a plain JSON map representation.
func (ps *ProtocolSettings) AsMap() map[string]any {
	if ps == nil {
		return map[string]any{}
	}
	b, err := json.Marshal(ps)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func (ps ProtocolSettings) MarshalJSON() ([]byte, error) {
	type Alias ProtocolSettings
	baseBytes, err := json.Marshal(Alias(ps))
	if err != nil {
		return nil, err
	}
	out := make(map[string]any)
	for k, v := range ps.Extra {
		out[k] = v
	}
	if err := json.Unmarshal(baseBytes, &out); err != nil {
		return nil, err
	}
	if ps.TLS != nil {
		out["tls"] = ps.TLS
	} else if ps.TLSMode != nil {
		out["tls"] = *ps.TLSMode
	}
	if ps.HysteriaObfs != nil {
		out["obfs"] = ps.HysteriaObfs
	} else if ps.Obfs != nil {
		out["obfs"] = *ps.Obfs
	}
	if len(ps.ALPN) > 0 {
		out["alpn"] = ps.ALPN
	}
	return json.Marshal(out)
}

var knownProtocolSettingsKeys = map[string]struct{}{
	"tls": {}, "tls_settings": {}, "reality_settings": {}, "utls": {}, "multiplex": {},
	"network": {}, "network_settings": {}, "rules": {}, "server_name": {}, "allow_insecure": {},
	"flow": {}, "encryption": {}, "cipher": {}, "obfs": {}, "obfs_settings": {}, "plugin": {}, "plugin_opts": {},
	"version": {}, "bandwidth": {}, "hop_interval": {}, "congestion_control": {}, "alpn": {}, "udp_relay_mode": {},
	"padding_scheme": {}, "transport": {}, "traffic_pattern": {},
}

func (ps *ProtocolSettings) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) {
		*ps = ProtocolSettings{}
		return nil
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return fmt.Errorf("unmarshal ProtocolSettings: %w", err)
	}

	type Alias ProtocolSettings
	var decoded Alias
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return fmt.Errorf("unmarshal ProtocolSettings fields: %w", err)
	}

	// Handle polymorphic "tls" (int/bool vs TLSSettings object).
	if rawTLS, ok := rawMap["tls"]; ok {
		t := bytes.TrimSpace(rawTLS)
		if len(t) > 0 && !bytes.Equal(t, []byte("null")) {
			switch t[0] {
			case '{':
				var tlsObj TLSSettings
				if err := json.Unmarshal(t, &tlsObj); err != nil {
					return fmt.Errorf("unmarshal ProtocolSettings.tls object: %w", err)
				}
				decoded.TLS = &tlsObj
			case 't', 'f':
				var b bool
				if err := json.Unmarshal(t, &b); err == nil {
					v := 0
					if b {
						v = 1
					}
					decoded.TLSMode = &v
				}
			default:
				var mode int
				if err := json.Unmarshal(t, &mode); err == nil {
					decoded.TLSMode = &mode
				} else {
					var s string
					if err2 := json.Unmarshal(t, &s); err2 == nil {
						if parsed, err3 := json.Number(s).Int64(); err3 == nil {
							v := int(parsed)
							decoded.TLSMode = &v
						}
					}
				}
			}
		}
	}

	// Handle polymorphic "obfs" (string for shadowsocks vs object for hysteria).
	if rawObfs, ok := rawMap["obfs"]; ok {
		o := bytes.TrimSpace(rawObfs)
		if len(o) > 0 && !bytes.Equal(o, []byte("null")) {
			switch o[0] {
			case '{':
				var obfsObj HysteriaObfs
				if err := json.Unmarshal(o, &obfsObj); err != nil {
					return fmt.Errorf("unmarshal ProtocolSettings.obfs object: %w", err)
				}
				decoded.HysteriaObfs = &obfsObj
			case '"':
				var obfsStr string
				if err := json.Unmarshal(o, &obfsStr); err != nil {
					return fmt.Errorf("unmarshal ProtocolSettings.obfs string: %w", err)
				}
				decoded.Obfs = &obfsStr
			}
		}
	}

	// Handle polymorphic "alpn" (string "h3" from Hysteria UI vs []string ["h3"] from TUIC/Xboard).
	if rawALPN, ok := rawMap["alpn"]; ok {
		a := bytes.TrimSpace(rawALPN)
		if len(a) > 0 && !bytes.Equal(a, []byte("null")) {
			switch a[0] {
			case '[':
				var alpnArr []string
				if err := json.Unmarshal(a, &alpnArr); err != nil {
					return fmt.Errorf("unmarshal ProtocolSettings.alpn array: %w", err)
				}
				decoded.ALPN = alpnArr
			case '"':
				var alpnStr string
				if err := json.Unmarshal(a, &alpnStr); err != nil {
					return fmt.Errorf("unmarshal ProtocolSettings.alpn string: %w", err)
				}
				var parsed []string
				for _, part := range strings.Split(alpnStr, ",") {
					if trimmedPart := strings.TrimSpace(part); trimmedPart != "" {
						parsed = append(parsed, trimmedPart)
					}
				}
				if len(parsed) > 0 {
					decoded.ALPN = parsed
				}
			}
		}
	}

	// Mirror nested tls_settings.utls / tls.utls onto top-level UTLS if top-level UTLS is unset,
	// so both frontend nested structure and Xboard/subscription top-level structure stay synchronized.
	if decoded.UTLS == nil {
		if decoded.TLSSettings != nil && decoded.TLSSettings.UTLS != nil {
			cp := *decoded.TLSSettings.UTLS
			decoded.UTLS = &cp
		} else if decoded.TLS != nil && decoded.TLS.UTLS != nil {
			cp := *decoded.TLS.UTLS
			decoded.UTLS = &cp
		}
	}

	// Capture any unknown keys into Extra so nothing is silently discarded.
	var extra map[string]any
	for k, v := range rawMap {
		if _, known := knownProtocolSettingsKeys[k]; known {
			continue
		}
		if extra == nil {
			extra = make(map[string]any)
		}
		var anyVal any
		if err := json.Unmarshal(v, &anyVal); err == nil {
			extra[k] = anyVal
		}
	}
	decoded.Extra = extra

	*ps = ProtocolSettings(decoded)
	return nil
}

func (ProtocolSettings) GormDataType() string { return "json" }

func (ps ProtocolSettings) Value() (driver.Value, error) {
	b, err := json.Marshal(ps)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (ps *ProtocolSettings) Scan(src any) error {
	if src == nil {
		*ps = ProtocolSettings{}
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	return ps.UnmarshalJSON(raw)
}

// RateTimeRange defines a dynamic time-of-day traffic multiplier window (HH:MM).
type RateTimeRange struct {
	Start string  `json:"start"`
	End   string  `json:"end"`
	Rate  float64 `json:"rate"`
}

// RateTimeRanges is a GORM JSON slice of RateTimeRange.
type RateTimeRanges []RateTimeRange

func (RateTimeRanges) GormDataType() string { return "json" }

func (r RateTimeRanges) Value() (driver.Value, error) {
	if r == nil {
		return nil, nil
	}
	b, err := json.Marshal([]RateTimeRange(r))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (r *RateTimeRanges) Scan(src any) error {
	if src == nil {
		*r = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		*r = nil
		return nil
	}
	var out []RateTimeRange
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("scan RateTimeRanges: %w", err)
	}
	*r = RateTimeRanges(out)
	return nil
}

// CertConfig models v2_server.cert_config passed through to proxy node daemons.
type CertConfig struct {
	CertMode         string            `json:"cert_mode,omitempty"`
	Mode             string            `json:"mode,omitempty"`
	CertDomain       string            `json:"cert_domain,omitempty"`
	Provider         string            `json:"provider,omitempty"`
	Email            string            `json:"email,omitempty"`
	DNSEnv           map[string]string `json:"-"` // polymorphic: map[string]string or "KEY=VAL\n..." string
	CertFile         string            `json:"cert_file,omitempty"`
	KeyFile          string            `json:"key_file,omitempty"`
	RejectUnknownSNI *bool             `json:"reject_unknown_sni,omitempty"`
	Extra            map[string]any    `json:"-"`
}

// EffectiveMode normalizes CertMode / legacy Mode ("dns"|"http"|"file"|"self"|"none").
func (c *CertConfig) EffectiveMode() string {
	if c == nil {
		return ""
	}
	if strings.TrimSpace(c.CertMode) != "" {
		return strings.TrimSpace(c.CertMode)
	}
	return strings.TrimSpace(c.Mode)
}

var knownCertConfigKeys = map[string]struct{}{
	"cert_mode": {}, "mode": {}, "cert_domain": {}, "provider": {},
	"email": {}, "dns_env": {}, "cert_file": {}, "key_file": {}, "reject_unknown_sni": {},
}

func (c CertConfig) MarshalJSON() ([]byte, error) {
	type Alias CertConfig
	baseBytes, err := json.Marshal(Alias(c))
	if err != nil {
		return nil, err
	}
	out := make(map[string]any)
	for k, v := range c.Extra {
		out[k] = v
	}
	if err := json.Unmarshal(baseBytes, &out); err != nil {
		return nil, err
	}
	if len(c.DNSEnv) > 0 {
		out["dns_env"] = c.DNSEnv
	}
	return json.Marshal(out)
}

func (c *CertConfig) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) {
		*c = CertConfig{}
		return nil
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return fmt.Errorf("unmarshal CertConfig: %w", err)
	}
	type Alias CertConfig
	var decoded Alias
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return fmt.Errorf("unmarshal CertConfig fields: %w", err)
	}
	if rawEnv, ok := rawMap["dns_env"]; ok {
		e := bytes.TrimSpace(rawEnv)
		if len(e) > 0 && !bytes.Equal(e, []byte("null")) {
			switch e[0] {
			case '{':
				var envMap map[string]string
				if err := json.Unmarshal(e, &envMap); err != nil {
					return fmt.Errorf("unmarshal CertConfig.dns_env object: %w", err)
				}
				decoded.DNSEnv = envMap
			case '"':
				var envStr string
				if err := json.Unmarshal(e, &envStr); err != nil {
					return fmt.Errorf("unmarshal CertConfig.dns_env string: %w", err)
				}
				parsed := make(map[string]string)
				for _, line := range strings.Split(envStr, "\n") {
					if eq := strings.IndexByte(line, '='); eq > 0 {
						k := strings.TrimSpace(line[:eq])
						v := strings.TrimSpace(line[eq+1:])
						if k != "" {
							parsed[k] = v
						}
					}
				}
				if len(parsed) > 0 {
					decoded.DNSEnv = parsed
				}
			}
		}
	}
	var extra map[string]any
	for k, v := range rawMap {
		if _, known := knownCertConfigKeys[k]; known {
			continue
		}
		if extra == nil {
			extra = make(map[string]any)
		}
		var anyVal any
		if err := json.Unmarshal(v, &anyVal); err == nil {
			extra[k] = anyVal
		}
	}
	decoded.Extra = extra
	*c = CertConfig(decoded)
	return nil
}

func (CertConfig) GormDataType() string { return "json" }

func (c CertConfig) Value() (driver.Value, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (c *CertConfig) Scan(src any) error {
	if src == nil {
		*c = CertConfig{}
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	return c.UnmarshalJSON(raw)
}

// Server maps directly to Xboard's unified v2_server table across all 11 protocols.
// CreatedAt and UpdatedAt are SQL TIMESTAMP columns; CreatedAtUnix() returns Unix seconds
// for exact SS2022 server_key derivation compatibility.
type Server struct {
	ID               int64             `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Type             string            `gorm:"column:type;size:255;not null;uniqueIndex:idx_server_type_code" json:"type"`
	Code             *string           `gorm:"column:code;size:255;uniqueIndex:idx_server_type_code" json:"code"`
	ParentID         *int64            `gorm:"column:parent_id" json:"parent_id"`
	MachineID        *int64            `gorm:"column:machine_id;index" json:"machine_id"`
	GroupIDs         StringIDSlice     `gorm:"column:group_ids;type:json" json:"group_ids"`
	RouteIDs         Int64Slice        `gorm:"column:route_ids;type:json" json:"route_ids"`
	Name             string            `gorm:"column:name;size:255;not null" json:"name"`
	Rate             float64           `gorm:"column:rate;type:decimal(8,2);not null;default:1.00" json:"rate"`
	TransferEnable   *int64            `gorm:"column:transfer_enable" json:"transfer_enable"`
	U                int64             `gorm:"column:u;not null;default:0" json:"u"`
	D                int64             `gorm:"column:d;not null;default:0" json:"d"`
	RateTimeEnable   bool              `gorm:"column:rate_time_enable;not null;default:false" json:"rate_time_enable"`
	RateTimeRanges   RateTimeRanges    `gorm:"column:rate_time_ranges;type:json" json:"rate_time_ranges"`
	Tags             StringSlice       `gorm:"column:tags;type:json" json:"tags"`
	Host             string            `gorm:"column:host;size:255;not null" json:"host"`
	Port             string            `gorm:"column:port;size:255;not null" json:"port"`
	ServerPort       int               `gorm:"column:server_port;not null" json:"server_port"`
	ProtocolSettings *ProtocolSettings `gorm:"column:protocol_settings;type:json" json:"protocol_settings"`
	CustomOutbounds  JSONArray         `gorm:"column:custom_outbounds;type:json" json:"custom_outbounds"`
	CustomRoutes     JSONArray         `gorm:"column:custom_routes;type:json" json:"custom_routes"`
	CertConfig       *CertConfig       `gorm:"column:cert_config;type:json" json:"cert_config"`
	Show             bool              `gorm:"column:show;not null;default:false" json:"show"`
	Enabled          *bool             `gorm:"column:enabled;default:true" json:"enabled"`
	Sort             *int              `gorm:"column:sort;index" json:"sort"`
	CreatedAt        *FlexibleTime     `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt        *FlexibleTime     `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (Server) TableName() string {
	return TableName("server")
}

func (s *Server) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if s.CreatedAt == nil || s.CreatedAt.IsZero() {
		s.CreatedAt = now
	}
	if s.UpdatedAt == nil || s.UpdatedAt.IsZero() {
		s.UpdatedAt = now
	}
	return nil
}

func (s *Server) BeforeUpdate(_ *gorm.DB) error {
	s.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// CreatedAtUnix returns the Unix epoch seconds of CreatedAt for exact SS2022 server_key derivation.
func (s *Server) CreatedAtUnix() int64 {
	if s == nil || s.CreatedAt == nil || s.CreatedAt.IsZero() {
		return 0
	}
	return s.CreatedAt.Unix()
}

// UpdatedAtUnix returns the Unix epoch seconds of UpdatedAt.
func (s *Server) UpdatedAtUnix() int64 {
	if s == nil || s.UpdatedAt == nil || s.UpdatedAt.IsZero() {
		return 0
	}
	return s.UpdatedAt.Unix()
}

// IsEnabled returns true when Enabled is nil (default true) or true.
func (s *Server) IsEnabled() bool {
	if s == nil {
		return false
	}
	if s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

// ServerGroup maps directly to Xboard's v2_server_group table.
type ServerGroup struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name      string `gorm:"column:name;size:255;not null" json:"name"`
	CreatedAt int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (ServerGroup) TableName() string {
	return TableName("server_group")
}

// ServerRoute maps directly to Xboard's v2_server_route table.
type ServerRoute struct {
	ID          int64       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Remarks     string      `gorm:"column:remarks;size:255;not null" json:"remarks"`
	Match       StringSlice `gorm:"column:match;type:text;not null" json:"match"`
	Action      string      `gorm:"column:action;size:11;not null" json:"action"` // block, direct, dns, proxy
	ActionValue *string     `gorm:"column:action_value;size:255" json:"action_value"`
	CreatedAt   int64       `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt   int64       `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (ServerRoute) TableName() string {
	return TableName("server_route")
}
