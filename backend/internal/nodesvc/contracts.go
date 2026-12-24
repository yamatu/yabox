package nodesvc

import (
	"context"
	"strconv"

	"yabox/internal/model"
)

// SettingReader is the structural interface satisfied by B2's SettingService
// without creating package import cycles.
type SettingReader interface {
	GetString(ctx context.Context, key, def string) string
	GetInt(ctx context.Context, key string, def int) int
	GetInt64(ctx context.Context, key string, def int64) int64
	GetFloat64(ctx context.Context, key string, def float64) float64
	GetBool(ctx context.Context, key string, def bool) bool
	GetJSON(ctx context.Context, key string, dst any) bool
}

// TrafficRecorder is the structural interface satisfied by B2's scheduler.WorkerPool.
type TrafficRecorder interface {
	EnqueueTraffic(server *model.Server, rate float64, deltas map[int64][2]int64)
}

// NodeSyncNotifier is implemented by NodeSyncService and consumed by B2's core services.
type NodeSyncNotifier interface {
	NotifyUserDelta(ctx context.Context, userID int64, action string, oldGroupID *int64)
	NotifyServerConfig(ctx context.Context, serverID int64)
	NotifyServerFullSync(ctx context.Context, serverID int64)
	NotifyMachineNodes(ctx context.Context, machineID int64)
}

// NodeConnectionChecker reports live in-memory WebSocket connection state without
// expanding NodeSyncNotifier's contract for external mocks.
type NodeConnectionChecker interface {
	IsNodeConnected(serverID int64) bool
	IsMachineConnected(machineID int64) bool
}

// Canonical proxy node availability status codes shared by Console API and UI.
const (
	NodeStatusOffline  = 0
	NodeStatusOnline   = 1
	NodeStatusAbnormal = 2
)

// Compile-time assertions that *NodeSyncService implements NodeSyncNotifier and NodeConnectionChecker.
var (
	_ NodeSyncNotifier      = (*NodeSyncService)(nil)
	_ NodeConnectionChecker = (*NodeSyncService)(nil)
)

// NodeRosterUser is the compact per-user struct returned by {node}/roster and WS sync.users.
type NodeRosterUser struct {
	ID          int64  `json:"id"`
	UUID        string `json:"uuid"`
	SpeedLimit  *int   `json:"speed_limit"`
	DeviceLimit *int   `json:"device_limit"`
}

// NodeStatusInfo aggregates cached live node telemetry for console views and user endpoints.
type NodeStatusInfo struct {
	Status       int            `json:"status"` // 0=offline, 1=online, 2=abnormal
	IsOnline     bool           `json:"is_online"`
	OnlineCount  int            `json:"online_count"`
	LastCheckAt  int64          `json:"last_check_at"`
	LastPushAt   int64          `json:"last_push_at"`
	LastStatusAt int64          `json:"last_status_at,omitempty"`
	SyncChannel  string         `json:"sync_channel,omitempty"`
	Load         map[string]any `json:"load,omitempty"`
	Metrics      map[string]any `json:"metrics,omitempty"`
}

// ServerWithStatus wraps model.Server with live status telemetry.
type ServerWithStatus struct {
	model.Server
	Status       int            `json:"status"`
	IsOnline     bool           `json:"is_online"`
	OnlineCount  int            `json:"online_count"`
	LastCheckAt  int64          `json:"last_check_at"`
	LastPushAt   int64          `json:"last_push_at"`
	LastStatusAt int64          `json:"last_status_at,omitempty"`
	SyncChannel  string         `json:"sync_channel,omitempty"`
	Load         map[string]any `json:"load,omitempty"`
	Metrics      map[string]any `json:"metrics,omitempty"`
}

// UserEndpointDTO is the safe public-facing node representation for User Portal {api}/me/endpoints.
type UserEndpointDTO struct {
	ID          int64    `json:"id"`
	Type        string   `json:"type"`
	Version     *int     `json:"version,omitempty"`
	Name        string   `json:"name"`
	Rate        float64  `json:"rate"`
	Tags        []string `json:"tags"`
	IsOnline    bool     `json:"is_online"`
	LastCheckAt int64    `json:"last_check_at"`
}

// ServerGroupSummary wraps model.ServerGroup with attached user/node counts.
type ServerGroupSummary struct {
	model.ServerGroup
	UsersCount int64 `json:"users_count"`
	NodesCount int64 `json:"nodes_count"`
}

// NodeFilter filters admin node listings.
type NodeFilter struct {
	Type      string
	MachineID *int64
	GroupID   *int64
	Query     string
}

// NodePatch represents partial toggle fields for PATCH /nodes/:id.
type NodePatch struct {
	Show      *bool  `json:"show"`
	Enabled   *bool  `json:"enabled"`
	MachineID *int64 `json:"machine_id"`
	ClearHost bool   `json:"clear_machine"`
}

// MachineSummary wraps model.ServerMachine with live node count and online status.
type MachineSummary struct {
	model.ServerMachine
	NodesCount int64 `json:"nodes_count"`
	IsOnline   bool  `json:"is_online"`
}

// MachineInstallInfo holds generated host agent installation instructions and config.
type MachineInstallInfo struct {
	MachineID      int64  `json:"machine_id"`
	EndpointURL    string `json:"endpoint_url"`
	WSURL          string `json:"ws_url"`
	InstallCommand string `json:"install_command"`
	AgentConfig    string `json:"agent_config"`
}

// NodeSyncStats summarizes active WebSocket hub connections for Console Dashboard.
type NodeSyncStats struct {
	ConnectedNodes    int     `json:"connected_nodes"`
	ConnectedMachines int     `json:"connected_machines"`
	ActiveConnections int     `json:"active_connections"`
	NodeIDs           []int64 `json:"node_ids"`
	MachineIDs        []int64 `json:"machine_ids"`
}

// BridgeTelemetry summarizes native vs legacy channel usage for Migration Wizard cutover tracking.
type BridgeTelemetry struct {
	TotalNodes    int              `json:"total_nodes"`
	NodeChannels  map[int64]string `json:"node_channels"`
	ChannelCounts map[string]int   `json:"channel_counts"`
	NativeSubHits int64            `json:"native_sub_hits"`
	LegacySubHits int64            `json:"legacy_sub_hits"`
}

// Canonical cache keys and pub/sub channels shared across nodesvc.
const (
	ChannelNodePush           = "node:push"
	KeyWSHeartbeat            = "ws_server:heartbeat"
	KeyDevicePushPendingNodes = "device:push_pending_nodes"
	KeyNativeSubHits          = "telemetry:sub:native_hits"
	KeyLegacySubHits          = "telemetry:sub:legacy_hits"
)

func KeyServerLastCheckAt(serverID int64) string {
	return "server:last_check_at:" + strconv.FormatInt(serverID, 10)
}

func KeyServerLastPushAt(serverID int64) string {
	return "server:last_push_at:" + strconv.FormatInt(serverID, 10)
}

func KeyServerLastStatusAt(serverID int64) string {
	return "server:last_status_at:" + strconv.FormatInt(serverID, 10)
}

func KeyServerOnlineUser(serverID int64) string {
	return "server:online_user:" + strconv.FormatInt(serverID, 10)
}

func KeyServerLoad(serverID int64) string {
	return "server:load:" + strconv.FormatInt(serverID, 10)
}

func KeyServerMetrics(serverID int64) string {
	return "server:metrics:" + strconv.FormatInt(serverID, 10)
}

func KeyServerChannel(serverID int64) string {
	return "server:channel:" + strconv.FormatInt(serverID, 10)
}

func KeyNodeWSAlive(serverID int64) string {
	return "node_ws_alive:" + strconv.FormatInt(serverID, 10)
}

func KeyUserDevices(userID int64) string {
	return "user_devices:" + strconv.FormatInt(userID, 10)
}

func KeyNodeAliveUsers(nodeID int64) string {
	return "node_alive_users:" + strconv.FormatInt(nodeID, 10)
}

func KeyUserOnlineDBSync(userID int64) string {
	return "user_online_db_sync:" + strconv.FormatInt(userID, 10)
}
