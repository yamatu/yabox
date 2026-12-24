package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/protocol"
)

// Supported node daemon config formats.
const (
	NodeFormatV2bX       = "v2bx"       // JSON by default (V2bX config.json)
	NodeFormatV2bXJSON   = "v2bx-json"  // explicit JSON
	NodeFormatV2bXYAML   = "v2bx-yaml"  // explicit YAML
	NodeFormatXrayR      = "xrayr"      // YAML (XrayR config.yml)
	NodeFormatXboardNode = "xboard-node"
	NodeFormatEdge       = "edge"
	NodeFormatEdgeAgent  = "edge-agent"
	NodeFormatEdgeJSON   = "edge-json"
)

// Supported node sync modes.
const (
	NodeSyncModeNative = "native" // Native Yabox stealth edge prefix + X-Edge-Token headers
	NodeSyncModeBridge = "bridge" // Opt-in hardened Legacy Node Bridge mode
)

// NodeConfigRequest specifies parameters for generating single-node, multi-node, or machine fleet configs.
type NodeConfigRequest struct {
	Format      string               `json:"format"`       // v2bx | v2bx-yaml | v2bx-json | xrayr | xboard-node | edge | edge-agent | edge-json
	Mode        string               `json:"mode"`         // native (default) | bridge
	PanelURL    string               `json:"panel_url"`    // e.g. "https://panel.example.com"
	ServerToken string               `json:"server_token"` // v2_settings.server_token (used for single-node mode)
	Config      *config.Config       `json:"-"`            // active Yabox runtime config (supplies routes.node_prefix & legacy_bridge settings)
	Node        *model.Server        `json:"-"`            // single node target
	Nodes       []model.Server       `json:"-"`            // multi-node or fleet target
	Machine     *model.ServerMachine `json:"-"`            // optional ServerMachine for full machine fleet config
	TimeoutSec  int                  `json:"timeout_sec,omitempty"`
}

// GeneratedNodeConfig holds the rendered daemon configuration matching Console AgentConfigResponse.
type GeneratedNodeConfig struct {
	Format       string `json:"format"`
	Mode         string `json:"mode"`
	Filename     string `json:"filename"`
	Content      string `json:"content"`
	EndpointURL  string `json:"endpoint_url,omitempty"`
	WSURL        string `json:"ws_url,omitempty"`
	SidecarNotes string `json:"sidecar_notes,omitempty"`
}

// FleetConfigRequest configures batch fleet config generation from DB.
type FleetConfigRequest struct {
	Format      string
	Mode        string
	PanelURL    string
	ServerToken string
	Config      *config.Config
	NodeIDs     []int64
	MachineID   *int64
}

// FleetConfigEntry matches Frontend Console MigrationFleetConfigEntryDTO 1-to-1.
type FleetConfigEntry struct {
	NodeID   int64  `json:"node_id"`
	NodeName string `json:"node_name"`
	Protocol string `json:"protocol"`
	Format   string `json:"format"`
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

// GenerateNodeConfig renders ready-to-deploy V2bX (JSON/YAML), XrayR (YAML), or
// Edge-Agent / xboard-node (YAML/JSON) configurations for single nodes, node lists,
// or full ServerMachine fleets in either Native Yabox Stealth Edge or Legacy Bridge mode.
func GenerateNodeConfig(req NodeConfigRequest) (*GeneratedNodeConfig, error) {
	cfg := req.Config
	if cfg == nil {
		cfg = config.Default()
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = NodeSyncModeNative
	}
	if mode != NodeSyncModeNative && mode != NodeSyncModeBridge {
		return nil, fmt.Errorf("unsupported sync mode %q (expected %q or %q)", req.Mode, NodeSyncModeNative, NodeSyncModeBridge)
	}

	format := normalizeNodeFormat(req.Format)
	if format == "" {
		return nil, fmt.Errorf("unsupported node config format %q", req.Format)
	}

	nodes := collectTargetNodes(req)
	if len(nodes) == 0 && req.Machine == nil {
		return nil, errors.New("at least one node or server machine is required")
	}

	timeout := req.TimeoutSec
	if timeout <= 0 {
		timeout = 30
	}

	baseURL, bridgeHeaders := resolveEndpointBase(cfg, req.PanelURL, mode)
	nodePrefix := cfg.Routes.NodePrefix
	if nodePrefix == "" {
		nodePrefix = "/edge"
	}

	switch format {
	case NodeFormatV2bX, NodeFormatV2bXJSON, NodeFormatV2bXYAML:
		return buildV2bXConfig(format, mode, baseURL, nodePrefix, req.ServerToken, bridgeHeaders, nodes, req.Machine, timeout)

	case NodeFormatXrayR:
		return buildXrayRConfig(mode, baseURL, nodePrefix, req.ServerToken, bridgeHeaders, nodes, timeout)

	case NodeFormatEdge, NodeFormatEdgeAgent, NodeFormatXboardNode, NodeFormatEdgeJSON:
		return buildEdgeAgentConfig(format, mode, cfg, baseURL, nodePrefix, req.ServerToken, bridgeHeaders, nodes, req.Machine, timeout)

	default:
		return nil, fmt.Errorf("unsupported node config format %q", req.Format)
	}
}

// GenerateFleetConfigs loads nodes from DB (optionally filtered by NodeIDs or MachineID)
// and generates per-node daemon configs matching Console UI MigrationFleetConfigEntryDTO.
func GenerateFleetConfigs(ctx context.Context, db *gorm.DB, req FleetConfigRequest) ([]FleetConfigEntry, error) {
	if db == nil {
		return nil, errors.New("database handle is nil")
	}

	q := db.WithContext(ctx).Model(&model.Server{}).Order("sort ASC, id ASC")
	if len(req.NodeIDs) > 0 {
		q = q.Where("id IN ?", req.NodeIDs)
	}
	if req.MachineID != nil && *req.MachineID > 0 {
		q = q.Where("machine_id = ?", *req.MachineID)
	}

	var servers []model.Server
	if err := q.Find(&servers).Error; err != nil {
		return nil, fmt.Errorf("load nodes: %w", err)
	}

	token := strings.TrimSpace(req.ServerToken)
	if token == "" {
		token = lookupSettingString(ctx, db, "server_token")
	}
	panelURL := strings.TrimSpace(req.PanelURL)
	if panelURL == "" {
		panelURL = lookupSettingString(ctx, db, "app_url")
	}

	entries := make([]FleetConfigEntry, 0, len(servers))
	for i := range servers {
		srv := servers[i]
		gen, err := GenerateNodeConfig(NodeConfigRequest{
			Format:      req.Format,
			Mode:        req.Mode,
			PanelURL:    panelURL,
			ServerToken: token,
			Config:      req.Config,
			Node:        &srv,
		})
		if err != nil {
			return nil, fmt.Errorf("generate config for node %d: %w", srv.ID, err)
		}
		entries = append(entries, FleetConfigEntry{
			NodeID:   srv.ID,
			NodeName: srv.Name,
			Protocol: protocol.NormalizeProtocol(srv.Type),
			Format:   gen.Format,
			Filename: gen.Filename,
			Content:  gen.Content,
		})
	}
	return entries, nil
}

// GenerateMachineFleetConfig loads a ServerMachine and all its enabled nodes from DB
// and renders a single consolidated fleet daemon config.
func GenerateMachineFleetConfig(ctx context.Context, db *gorm.DB, machineID int64, req NodeConfigRequest) (*GeneratedNodeConfig, error) {
	if db == nil {
		return nil, errors.New("database handle is nil")
	}
	var machine model.ServerMachine
	if err := db.WithContext(ctx).First(&machine, machineID).Error; err != nil {
		return nil, fmt.Errorf("load server machine %d: %w", machineID, err)
	}
	var nodes []model.Server
	if err := db.WithContext(ctx).
		Where("machine_id = ?", machine.ID).
		Order("sort ASC, id ASC").
		Find(&nodes).Error; err != nil {
		return nil, fmt.Errorf("load nodes for machine %d: %w", machineID, err)
	}
	enabledNodes := make([]model.Server, 0, len(nodes))
	for _, n := range nodes {
		if n.IsEnabled() {
			enabledNodes = append(enabledNodes, n)
		}
	}

	req.Machine = &machine
	req.Nodes = enabledNodes
	if strings.TrimSpace(req.PanelURL) == "" {
		req.PanelURL = lookupSettingString(ctx, db, "app_url")
	}
	if strings.TrimSpace(req.ServerToken) == "" {
		req.ServerToken = lookupSettingString(ctx, db, "server_token")
	}
	if strings.TrimSpace(req.Format) == "" {
		req.Format = NodeFormatEdgeAgent
	}
	return GenerateNodeConfig(req)
}

// --- V2bX Config Builder (JSON & YAML) ---

type v2bxConfigDoc struct {
	Log   v2bxLogConfig   `json:"Log" yaml:"Log"`
	Cores []v2bxCoreEntry `json:"Cores" yaml:"Cores"`
	Nodes []v2bxNodeEntry `json:"Nodes" yaml:"Nodes"`
}

type v2bxLogConfig struct {
	Level     string `json:"Level" yaml:"Level"`
	Output    string `json:"Output,omitempty" yaml:"Output,omitempty"`
	Timestamp bool   `json:"Timestamp,omitempty" yaml:"Timestamp,omitempty"`
}

type v2bxSingNTPConfig struct {
	Enable     bool   `json:"Enable" yaml:"Enable"`
	Server     string `json:"Server" yaml:"Server"`
	ServerPort uint16 `json:"ServerPort" yaml:"ServerPort"`
}

type v2bxXrayConnConfig struct {
	Handshake    uint32 `json:"handshake" yaml:"handshake"`
	ConnIdle     uint32 `json:"connIdle" yaml:"connIdle"`
	UplinkOnly   uint32 `json:"uplinkOnly" yaml:"uplinkOnly"`
	DownlinkOnly uint32 `json:"downlinkOnly" yaml:"downlinkOnly"`
}

type v2bxCoreEntry struct {
	Type                 string              `json:"Type" yaml:"Type"`
	Log                  v2bxLogConfig       `json:"Log" yaml:"Log"`
	NTP                  *v2bxSingNTPConfig  `json:"NTP,omitempty" yaml:"NTP,omitempty"`
	AssetPath            string              `json:"AssetPath,omitempty" yaml:"AssetPath,omitempty"`
	XrayConnectionConfig *v2bxXrayConnConfig `json:"XrayConnectionConfig,omitempty" yaml:"XrayConnectionConfig,omitempty"`
}

type v2bxIpRecorderConfig struct {
	Periodic     int  `json:"Periodic" yaml:"Periodic"`
	EnableIpSync bool `json:"EnableIpSync" yaml:"EnableIpSync"`
}

type v2bxLimitConfig struct {
	EnableRealtime   bool                  `json:"EnableRealtime" yaml:"EnableRealtime"`
	OnlineTimeout    int                   `json:"OnlineTimeout" yaml:"OnlineTimeout"`
	SpeedLimit       int                   `json:"SpeedLimit" yaml:"SpeedLimit"`
	DeviceLimit      int                   `json:"DeviceLimit" yaml:"DeviceLimit"`
	ConnLimit        int                   `json:"ConnLimit" yaml:"ConnLimit"`
	EnableIpRecorder bool                  `json:"EnableIpRecorder" yaml:"EnableIpRecorder"`
	IpRecorderConfig *v2bxIpRecorderConfig `json:"IpRecorderConfig,omitempty" yaml:"IpRecorderConfig,omitempty"`
}

type v2bxCertConfig struct {
	CertMode         string            `json:"CertMode" yaml:"CertMode"`
	RejectUnknownSni bool              `json:"RejectUnknownSni" yaml:"RejectUnknownSni"`
	CertDomain       string            `json:"CertDomain,omitempty" yaml:"CertDomain,omitempty"`
	CertFile         string            `json:"CertFile,omitempty" yaml:"CertFile,omitempty"`
	KeyFile          string            `json:"KeyFile,omitempty" yaml:"KeyFile,omitempty"`
	Provider         string            `json:"Provider,omitempty" yaml:"Provider,omitempty"`
	Email            string            `json:"Email,omitempty" yaml:"Email,omitempty"`
	DNSEnv           map[string]string `json:"DNSEnv,omitempty" yaml:"DNSEnv,omitempty"`
}

type v2bxNodeEntry struct {
	Name                   string            `json:"Name,omitempty" yaml:"Name,omitempty"`
	Core                   string            `json:"Core" yaml:"Core"`
	ApiHost                string            `json:"ApiHost" yaml:"ApiHost"`
	ApiKey                 string            `json:"ApiKey" yaml:"ApiKey"`
	NodeID                 int64             `json:"NodeID" yaml:"NodeID"`
	NodeType               string            `json:"NodeType" yaml:"NodeType"`
	Timeout                int               `json:"Timeout" yaml:"Timeout"`
	ListenIP               string            `json:"ListenIP" yaml:"ListenIP"`
	SendIP                 string            `json:"SendIP" yaml:"SendIP"`
	DeviceOnlineMinTraffic int               `json:"DeviceOnlineMinTraffic" yaml:"DeviceOnlineMinTraffic"`
	EnableProxyProtocol    bool              `json:"EnableProxyProtocol" yaml:"EnableProxyProtocol"`
	EnableTFO              bool              `json:"EnableTFO" yaml:"EnableTFO"`
	EnableDNS              bool              `json:"EnableDNS" yaml:"EnableDNS"`
	DNSType                string            `json:"DNSType,omitempty" yaml:"DNSType,omitempty"`
	DomainStrategy         string            `json:"DomainStrategy,omitempty" yaml:"DomainStrategy,omitempty"`
	LimitConfig            *v2bxLimitConfig  `json:"LimitConfig,omitempty" yaml:"LimitConfig,omitempty"`
	CertConfig             *v2bxCertConfig   `json:"CertConfig,omitempty" yaml:"CertConfig,omitempty"`
	CustomHeaders          map[string]string `json:"CustomHeaders,omitempty" yaml:"CustomHeaders,omitempty"`
	StealthEndpoints       map[string]string `json:"StealthEndpoints,omitempty" yaml:"StealthEndpoints,omitempty"`
}

func selectV2bXCore(n *model.Server) string {
	switch protocol.NormalizeProtocol(n.Type) {
	case model.ProtocolVLESS, model.ProtocolVMess, model.ProtocolTrojan, model.ProtocolShadowsocks:
		// Xray core supports xhttp/splithttp, Reality, Vision, VLESS encryption, ECH,
		// and all SS2022 ciphers (including 2022-blake3-chacha20-poly1305).
		return "xray"
	default:
		// Sing core handles hysteria, hysteria2, tuic, anytls, naive.
		return "sing"
	}
}

func buildV2bXCertConfig(n *model.Server, nodeType string) *v2bxCertConfig {
	// Honor explicit CertConfig configured on the node first.
	if n.CertConfig != nil {
		mode := strings.ToLower(strings.TrimSpace(n.CertConfig.EffectiveMode()))
		if mode != "" {
			cc := &v2bxCertConfig{
				CertMode:   mode,
				CertDomain: strings.TrimSpace(n.CertConfig.CertDomain),
				CertFile:   strings.TrimSpace(n.CertConfig.CertFile),
				KeyFile:    strings.TrimSpace(n.CertConfig.KeyFile),
				Provider:   strings.TrimSpace(n.CertConfig.Provider),
				Email:      strings.TrimSpace(n.CertConfig.Email),
				DNSEnv:     n.CertConfig.DNSEnv,
			}
			if n.CertConfig.RejectUnknownSNI != nil {
				cc.RejectUnknownSni = *n.CertConfig.RejectUnknownSNI
			}
			if mode != "none" && cc.CertDomain == "" {
				cc.CertDomain = resolveNodeCertDomain(n)
			}
			if mode != "none" && cc.CertFile == "" {
				cc.CertFile = fmt.Sprintf("/etc/V2bX/cert/node-%d.pem", n.ID)
			}
			if mode != "none" && cc.KeyFile == "" {
				cc.KeyFile = fmt.Sprintf("/etc/V2bX/cert/node-%d.key", n.ID)
			}
			return cc
		}
	}

	// QUIC/TLS-mandatory sing-box protocols require a non-"none" CertMode to boot.
	needsDirectTLS := false
	switch nodeType {
	case "hysteria", "hysteria2", "tuic", "naive":
		needsDirectTLS = true
	case "anytls":
		if n.ProtocolSettings == nil || n.ProtocolSettings.TLSModeInt() != 2 {
			needsDirectTLS = true
		}
	}
	if needsDirectTLS {
		return &v2bxCertConfig{
			CertMode:   "self",
			CertDomain: resolveNodeCertDomain(n),
			CertFile:   fmt.Sprintf("/etc/V2bX/cert/node-%d.pem", n.ID),
			KeyFile:    fmt.Sprintf("/etc/V2bX/cert/node-%d.key", n.ID),
		}
	}

	return &v2bxCertConfig{CertMode: "none"}
}

func resolveNodeCertDomain(n *model.Server) string {
	if n == nil {
		return "example.com"
	}
	if n.ProtocolSettings != nil {
		if ts := n.ProtocolSettings.EffectiveTLSSettings(); ts != nil && ts.ServerName != nil && strings.TrimSpace(*ts.ServerName) != "" {
			return strings.TrimSpace(*ts.ServerName)
		}
		if n.ProtocolSettings.ServerName != nil && strings.TrimSpace(*n.ProtocolSettings.ServerName) != "" {
			return strings.TrimSpace(*n.ProtocolSettings.ServerName)
		}
	}
	if strings.TrimSpace(n.Host) != "" {
		return strings.TrimSpace(n.Host)
	}
	return "example.com"
}

func buildV2bXConfig(
	format, mode, baseURL, nodePrefix, serverToken string,
	bridgeHeaders map[string]string,
	nodes []model.Server,
	machine *model.ServerMachine,
	timeout int,
) (*GeneratedNodeConfig, error) {
	// Stock V2bX authenticates with panel server_token via ?token=...&node_id=...&node_type=...
	// (it never sends machine_id), so always prefer server_token when available.
	apiKey := strings.TrimSpace(serverToken)
	if apiKey == "" && machine != nil && strings.TrimSpace(machine.Token) != "" {
		apiKey = machine.Token
	}

	apiHost := baseURL
	if mode == NodeSyncModeNative {
		apiHost = strings.TrimRight(baseURL, "/") + nodePrefix
	}

	needXray := false
	needSing := false
	entries := make([]v2bxNodeEntry, 0, len(nodes))
	for i := range nodes {
		n := nodes[i]
		nodeType := mapV2bXNodeType(&n)
		coreType := selectV2bXCore(&n)
		if coreType == "xray" {
			needXray = true
		} else {
			needSing = true
		}

		headers := make(map[string]string)
		var endpoints map[string]string

		if mode == NodeSyncModeNative {
			headers["X-Edge-Token"] = apiKey
			headers["X-Node-Id"] = strconv.FormatInt(n.ID, 10)
			if machine != nil {
				headers["X-Machine-Id"] = strconv.FormatInt(machine.ID, 10)
			}
			endpoints = map[string]string{
				"config":    nodePrefix + "/profile",
				"user":      nodePrefix + "/roster",
				"push":      nodePrefix + "/telemetry",
				"alive":     nodePrefix + "/presence",
				"alivelist": nodePrefix + "/presence",
				"status":    nodePrefix + "/health",
			}
		} else {
			for k, v := range bridgeHeaders {
				headers[k] = v
			}
		}
		if len(headers) == 0 {
			headers = nil
		}

		entry := v2bxNodeEntry{
			Name:                   fmt.Sprintf("node-%d-%s", n.ID, nodeType),
			Core:                   coreType,
			ApiHost:                apiHost,
			ApiKey:                 apiKey,
			NodeID:                 n.ID,
			NodeType:               nodeType,
			Timeout:                timeout,
			ListenIP:               "0.0.0.0",
			SendIP:                 "0.0.0.0",
			DeviceOnlineMinTraffic: 200,
			EnableProxyProtocol:    false,
			EnableTFO:              false,
			EnableDNS:              false,
			LimitConfig: &v2bxLimitConfig{
				EnableRealtime:   true,
				OnlineTimeout:    300,
				EnableIpRecorder: false,
				IpRecorderConfig: &v2bxIpRecorderConfig{
					Periodic:     30,
					EnableIpSync: true,
				},
			},
			CertConfig:       buildV2bXCertConfig(&n, nodeType),
			CustomHeaders:    headers,
			StealthEndpoints: endpoints,
		}
		if coreType == "xray" {
			entry.DNSType = "AsIs"
		} else {
			entry.DomainStrategy = "ipv4_only"
		}
		entries = append(entries, entry)
	}

	cores := make([]v2bxCoreEntry, 0, 2)
	if needXray {
		cores = append(cores, v2bxCoreEntry{
			Type: "xray",
			Log:  v2bxLogConfig{Level: "warning"},
			XrayConnectionConfig: &v2bxXrayConnConfig{
				Handshake:    4,
				ConnIdle:     300,
				UplinkOnly:   2,
				DownlinkOnly: 4,
			},
		})
	}
	if needSing || !needXray {
		cores = append(cores, v2bxCoreEntry{
			Type: "sing",
			Log:  v2bxLogConfig{Level: "warn", Timestamp: true},
			NTP: &v2bxSingNTPConfig{
				Enable:     false,
				Server:     "time.apple.com",
				ServerPort: 0,
			},
		})
	}

	doc := v2bxConfigDoc{
		Log:   v2bxLogConfig{Level: "warning"},
		Cores: cores,
		Nodes: entries,
	}

	var (
		content  string
		filename string
		outFmt   = format
	)
	if format == NodeFormatV2bXYAML {
		b, err := yaml.Marshal(doc)
		if err != nil {
			return nil, fmt.Errorf("marshal v2bx yaml: %w", err)
		}
		content = string(b)
		filename = buildNodeFilename("v2bx", mode, nodes, machine, "yaml")
	} else {
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal v2bx json: %w", err)
		}
		content = string(b) + "\n"
		filename = buildNodeFilename("v2bx", mode, nodes, machine, "json")
		if outFmt == NodeFormatV2bXJSON {
			outFmt = NodeFormatV2bXJSON
		} else {
			outFmt = NodeFormatV2bX
		}
	}

	sidecarNotes := ""
	if mode == NodeSyncModeNative {
		sidecarNotes = fmt.Sprintf(
			"Unmodified stock V2bX connects directly to ApiHost (%s) via Yabox's stealth-prefixed UniProxy routes (%s/api/v1/server/UniProxy/*) with ZERO sidecar required; root /api/v1/* stays 404-masked.",
			apiHost,
			nodePrefix,
		)
	}

	return &GeneratedNodeConfig{
		Format:       outFmt,
		Mode:         mode,
		Filename:     filename,
		Content:      content,
		EndpointURL:  apiHost,
		SidecarNotes: sidecarNotes,
	}, nil
}

// --- XrayR Config Builder (YAML) ---

type xrayRConfigDoc struct {
	Log   xrayRLogConfig   `yaml:"Log"`
	Nodes []xrayRNodeEntry `yaml:"Nodes"`
}

type xrayRLogConfig struct {
	Level string `yaml:"Level"`
}

type xrayRNodeEntry struct {
	PanelType        string                `yaml:"PanelType"`
	ApiConfig        xrayRApiConfig        `yaml:"ApiConfig"`
	ControllerConfig xrayRControllerConfig `yaml:"ControllerConfig"`
}

type xrayRApiConfig struct {
	ApiHost     string            `yaml:"ApiHost"`
	ApiKey      string            `yaml:"ApiKey"`
	NodeID      int64             `yaml:"NodeID"`
	NodeType    string            `yaml:"NodeType"`
	Timeout     int               `yaml:"Timeout"`
	EnableVless bool              `yaml:"EnableVless"`
	VlessFlow   string            `yaml:"VlessFlow,omitempty"`
	SpeedLimit  int               `yaml:"SpeedLimit"`
	DeviceLimit int               `yaml:"DeviceLimit"`
	BasePath    string            `yaml:"BasePath,omitempty"`
	Headers     map[string]string `yaml:"Headers,omitempty"`
}

type xrayRControllerConfig struct {
	ListenIP       string `yaml:"ListenIP"`
	SendIP         string `yaml:"SendIP"`
	UpdatePeriodic int    `yaml:"UpdatePeriodic"`
	EnableDNS      bool   `yaml:"EnableDNS"`
	DNSType        string `yaml:"DNSType"`
}

func buildXrayRConfig(
	mode, baseURL, nodePrefix, serverToken string,
	bridgeHeaders map[string]string,
	nodes []model.Server,
	timeout int,
) (*GeneratedNodeConfig, error) {
	apiHost := baseURL
	if mode == NodeSyncModeNative {
		apiHost = strings.TrimRight(baseURL, "/") + nodePrefix
	}

	entries := make([]xrayRNodeEntry, 0, len(nodes))
	for _, n := range nodes {
		proto := protocol.NormalizeProtocol(n.Type)
		enableVless := proto == model.ProtocolVLESS
		vlessFlow := ""
		if enableVless && n.ProtocolSettings != nil && n.ProtocolSettings.Flow != nil {
			vlessFlow = strings.TrimSpace(*n.ProtocolSettings.Flow)
		}

		headers := make(map[string]string)
		basePath := ""
		if mode == NodeSyncModeNative {
			basePath = nodePrefix
			headers["X-Edge-Token"] = strings.TrimSpace(serverToken)
			headers["X-Node-Id"] = strconv.FormatInt(n.ID, 10)
		} else {
			for k, v := range bridgeHeaders {
				headers[k] = v
			}
		}
		if len(headers) == 0 {
			headers = nil
		}

		entries = append(entries, xrayRNodeEntry{
			PanelType: "NewV2board",
			ApiConfig: xrayRApiConfig{
				ApiHost:     apiHost,
				ApiKey:      strings.TrimSpace(serverToken),
				NodeID:      n.ID,
				NodeType:    mapXrayRNodeType(&n),
				Timeout:     timeout,
				EnableVless: enableVless,
				VlessFlow:   vlessFlow,
				SpeedLimit:  0,
				DeviceLimit: 0,
				BasePath:    basePath,
				Headers:     headers,
			},
			ControllerConfig: xrayRControllerConfig{
				ListenIP:       "0.0.0.0",
				SendIP:         "0.0.0.0",
				UpdatePeriodic: 60,
				EnableDNS:      false,
				DNSType:        "AsIs",
			},
		})
	}

	doc := xrayRConfigDoc{
		Log:   xrayRLogConfig{Level: "warning"},
		Nodes: entries,
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal xrayr yaml: %w", err)
	}

	return &GeneratedNodeConfig{
		Format:      NodeFormatXrayR,
		Mode:        mode,
		Filename:    buildNodeFilename("xrayr", mode, nodes, nil, "yml"),
		Content:     string(b),
		EndpointURL: apiHost,
	}, nil
}

// --- Native Edge-Agent / xboard-node Config Builder (YAML & JSON) ---

type edgeAgentConfigDoc struct {
	Mode      string                `json:"mode" yaml:"mode"`           // "single" | "machine"
	SyncMode  string                `json:"sync_mode" yaml:"sync_mode"` // "native" | "bridge"
	Endpoint  string                `json:"endpoint" yaml:"endpoint"`
	WSURL     string                `json:"ws_url" yaml:"ws_url"`
	Timeout   int                   `json:"timeout_sec" yaml:"timeout_sec"`
	Auth      edgeAgentAuth         `json:"auth" yaml:"auth"`
	Headers   map[string]string     `json:"headers,omitempty" yaml:"headers,omitempty"`
	Routes    edgeAgentRoutes       `json:"routes" yaml:"routes"`
	Machine   *edgeAgentMachineMeta `json:"machine,omitempty" yaml:"machine,omitempty"`
	Nodes     []edgeAgentNodeMeta   `json:"nodes,omitempty" yaml:"nodes,omitempty"`
}

type edgeAgentAuth struct {
	Header    string `json:"header" yaml:"header"`
	Token     string `json:"token" yaml:"token"`
	MachineID *int64 `json:"machine_id,omitempty" yaml:"machine_id,omitempty"`
	NodeID    *int64 `json:"node_id,omitempty" yaml:"node_id,omitempty"`
}

type edgeAgentRoutes struct {
	Handshake  string `json:"handshake" yaml:"handshake"`
	Profile    string `json:"profile" yaml:"profile"`
	Roster     string `json:"roster" yaml:"roster"`
	Telemetry  string `json:"telemetry" yaml:"telemetry"`
	Presence   string `json:"presence" yaml:"presence"`
	Health     string `json:"health" yaml:"health"`
	Report     string `json:"report" yaml:"report"`
	HostNodes  string `json:"host_nodes,omitempty" yaml:"host_nodes,omitempty"`
	HostHealth string `json:"host_health,omitempty" yaml:"host_health,omitempty"`
	Stream     string `json:"stream" yaml:"stream"`
}

type edgeAgentMachineMeta struct {
	ID   int64  `json:"id" yaml:"id"`
	Name string `json:"name" yaml:"name"`
}

type edgeAgentNodeMeta struct {
	ID         int64  `json:"id" yaml:"id"`
	Name       string `json:"name" yaml:"name"`
	Type       string `json:"type" yaml:"type"`
	Host       string `json:"host" yaml:"host"`
	Port       string `json:"port" yaml:"port"`
	ServerPort int    `json:"server_port" yaml:"server_port"`
}

func buildEdgeAgentConfig(
	format, mode string,
	cfg *config.Config,
	baseURL, nodePrefix, serverToken string,
	bridgeHeaders map[string]string,
	nodes []model.Server,
	machine *model.ServerMachine,
	timeout int,
) (*GeneratedNodeConfig, error) {
	agentMode := "single"
	token := strings.TrimSpace(serverToken)
	var machineIDPtr *int64
	var machineMeta *edgeAgentMachineMeta
	var singleNodeIDPtr *int64

	if machine != nil {
		agentMode = "machine"
		if strings.TrimSpace(machine.Token) != "" {
			token = machine.Token
		}
		mid := machine.ID
		machineIDPtr = &mid
		machineMeta = &edgeAgentMachineMeta{ID: machine.ID, Name: machine.Name}
	} else if len(nodes) == 1 {
		nid := nodes[0].ID
		singleNodeIDPtr = &nid
	}

	var (
		endpoint string
		wsPath   string
		routes   edgeAgentRoutes
		headers  = make(map[string]string)
	)

	if mode == NodeSyncModeNative {
		endpoint = strings.TrimRight(baseURL, "/") + nodePrefix
		wsPath = nodePrefix + "/stream"
		headers["X-Edge-Token"] = token
		if machineIDPtr != nil {
			headers["X-Machine-Id"] = strconv.FormatInt(*machineIDPtr, 10)
		} else if singleNodeIDPtr != nil {
			headers["X-Node-Id"] = strconv.FormatInt(*singleNodeIDPtr, 10)
		}
		routes = edgeAgentRoutes{
			Handshake:  nodePrefix + "/handshake",
			Profile:    nodePrefix + "/profile",
			Roster:     nodePrefix + "/roster",
			Telemetry:  nodePrefix + "/telemetry",
			Presence:   nodePrefix + "/presence",
			Health:     nodePrefix + "/health",
			Report:     nodePrefix + "/report",
			HostNodes:  nodePrefix + "/host/nodes",
			HostHealth: nodePrefix + "/host/health",
			Stream:     wsPath,
		}
	} else {
		endpoint = strings.TrimRight(baseURL, "/")
		wsPath = nodePrefix + "/stream"
		if cfg.LegacyBridge.NodeBridge.EnableLegacyWS {
			wsPath = "/ws"
		}
		for k, v := range bridgeHeaders {
			headers[k] = v
		}
		routes = edgeAgentRoutes{
			Handshake:  "/api/v2/server/handshake",
			Profile:    "/api/v2/server/config",
			Roster:     "/api/v2/server/user",
			Telemetry:  "/api/v2/server/push",
			Presence:   "/api/v2/server/alive",
			Health:     "/api/v2/server/status",
			Report:     "/api/v2/server/report",
			HostNodes:  "/api/v2/server/machine/nodes",
			HostHealth: "/api/v2/server/machine/status",
			Stream:     wsPath,
		}
	}
	if len(headers) == 0 {
		headers = nil
	}

	wsURL := buildWSURL(baseURL, wsPath)
	nodeMetas := make([]edgeAgentNodeMeta, 0, len(nodes))
	for _, n := range nodes {
		nodeMetas = append(nodeMetas, edgeAgentNodeMeta{
			ID:         n.ID,
			Name:       n.Name,
			Type:       protocol.NormalizeProtocol(n.Type),
			Host:       n.Host,
			Port:       n.Port,
			ServerPort: n.ServerPort,
		})
	}

	doc := edgeAgentConfigDoc{
		Mode:     agentMode,
		SyncMode: mode,
		Endpoint: endpoint,
		WSURL:    wsURL,
		Timeout:  timeout,
		Auth: edgeAgentAuth{
			Header:    "X-Edge-Token",
			Token:     token,
			MachineID: machineIDPtr,
			NodeID:    singleNodeIDPtr,
		},
		Headers: headers,
		Routes:  routes,
		Machine: machineMeta,
		Nodes:   nodeMetas,
	}

	var (
		content  string
		filename string
	)
	if format == NodeFormatEdgeJSON {
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal edge-agent json: %w", err)
		}
		content = string(b) + "\n"
		filename = buildNodeFilename("edge-agent", mode, nodes, machine, "json")
	} else {
		b, err := yaml.Marshal(doc)
		if err != nil {
			return nil, fmt.Errorf("marshal edge-agent yaml: %w", err)
		}
		content = string(b)
		prefixName := "edge-agent"
		if format == NodeFormatXboardNode {
			prefixName = "xboard-node"
		}
		filename = buildNodeFilename(prefixName, mode, nodes, machine, "yaml")
	}

	return &GeneratedNodeConfig{
		Format:      format,
		Mode:        mode,
		Filename:    filename,
		Content:     content,
		EndpointURL: endpoint,
		WSURL:       wsURL,
	}, nil
}

// --- Node Generator Helpers ---

func normalizeNodeFormat(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "v2bx":
		return NodeFormatV2bX
	case "v2bx-json", "v2bx_json":
		return NodeFormatV2bXJSON
	case "v2bx-yaml", "v2bx_yaml", "v2bx-yml":
		return NodeFormatV2bXYAML
	case "xrayr":
		return NodeFormatXrayR
	case "xboard-node", "xboard_node", "xboardnode":
		return NodeFormatXboardNode
	case "edge":
		return NodeFormatEdge
	case "edge-agent", "edge_agent", "edge-yaml":
		return NodeFormatEdgeAgent
	case "edge-json", "edge_json", "xboard-node-json":
		return NodeFormatEdgeJSON
	default:
		return ""
	}
}

func collectTargetNodes(req NodeConfigRequest) []model.Server {
	var out []model.Server
	if req.Node != nil {
		out = append(out, *req.Node)
	}
	if len(req.Nodes) > 0 {
		out = append(out, req.Nodes...)
	}
	return out
}

func resolveEndpointBase(cfg *config.Config, panelURL, mode string) (string, map[string]string) {
	base := strings.TrimRight(strings.TrimSpace(panelURL), "/")
	if base == "" {
		base = "https://panel.example.com"
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}

	headers := make(map[string]string)
	if mode == NodeSyncModeBridge && cfg != nil {
		nb := cfg.LegacyBridge.NodeBridge
		if len(nb.AllowedHosts) > 0 && strings.TrimSpace(nb.AllowedHosts[0]) != "" {
			host := strings.TrimSpace(nb.AllowedHosts[0])
			scheme := "https"
			if parsed, err := url.Parse(base); err == nil && parsed.Scheme != "" {
				scheme = parsed.Scheme
			}
			if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
				base = strings.TrimRight(host, "/")
			} else {
				base = scheme + "://" + strings.TrimRight(host, "/")
			}
		}
		if hdr := strings.TrimSpace(nb.RequireHeader); hdr != "" {
			headers[hdr] = nb.RequireValue
		}
	}
	return base, headers
}

func buildWSURL(baseURL, wsPath string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "wss://panel.example.com" + wsPath
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	default:
		u.Scheme = "wss"
	}
	u.Path = wsPath
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func mapV2bXNodeType(n *model.Server) string {
	proto := protocol.NormalizeProtocol(n.Type)
	if proto == model.ProtocolHysteria {
		if n.ProtocolSettings != nil && n.ProtocolSettings.Version != nil && *n.ProtocolSettings.Version == 1 {
			return "hysteria"
		}
		return "hysteria2"
	}
	return proto
}

func mapXrayRNodeType(n *model.Server) string {
	proto := protocol.NormalizeProtocol(n.Type)
	switch proto {
	case model.ProtocolVMess, model.ProtocolVLESS:
		return "V2ray"
	case model.ProtocolTrojan:
		return "Trojan"
	case model.ProtocolShadowsocks:
		return "Shadowsocks"
	case model.ProtocolHysteria:
		if n.ProtocolSettings != nil && n.ProtocolSettings.Version != nil && *n.ProtocolSettings.Version == 1 {
			return "Hysteria"
		}
		return "Hysteria2"
	case model.ProtocolTUIC:
		return "Tuic"
	case model.ProtocolAnyTLS:
		return "AnyTLS"
	default:
		if len(proto) == 0 {
			return "V2ray"
		}
		return strings.ToUpper(proto[:1]) + proto[1:]
	}
}

func buildNodeFilename(tool, mode string, nodes []model.Server, machine *model.ServerMachine, ext string) string {
	if machine != nil {
		return fmt.Sprintf("%s-host-%d-%s.%s", tool, machine.ID, mode, ext)
	}
	if len(nodes) == 1 {
		return fmt.Sprintf("%s-node-%d-%s.%s", tool, nodes[0].ID, mode, ext)
	}
	return fmt.Sprintf("%s-fleet-%s.%s", tool, mode, ext)
}

func lookupSettingString(ctx context.Context, db *gorm.DB, key string) string {
	var s model.Setting
	if err := db.WithContext(ctx).Where("name = ?", strings.ToLower(strings.TrimSpace(key))).First(&s).Error; err != nil || s.Value == nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(*s.Value), `"`)
}
