package nodesvc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/internal/protocol"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
)

const (
	wsWriteTimeout    = 10 * time.Second
	wsPongTimeout     = 120 * time.Second
	wsDefaultPing     = 55 * time.Second
	wsHeartbeatTick   = 10 * time.Second
	wsHeartbeatTTL    = 30 * time.Second
	wsNodeAliveTTL    = 5 * time.Minute
	wsSendQueueSize   = 256
	wsMaxMessageBytes = 1 * 1024 * 1024 // 1 MiB strict inbound frame cap (OOM protection)
)

// WSEnvelope is the standard bidirectional JSON wire frame exchanged with proxy nodes & host machines.
type WSEnvelope struct {
	Event     string `json:"event"`
	Data      any    `json:"data,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// wsInboundEnvelope decodes incoming client JSON frames.
type wsInboundEnvelope struct {
	Event     string          `json:"event"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"`
}

// pubSubPushEnvelope is published over cache.Store ("node:push") for multi-instance HA fan-out.
type pubSubPushEnvelope struct {
	OriginID  string `json:"origin_id"`
	NodeID    int64  `json:"node_id,omitempty"`
	MachineID int64  `json:"machine_id,omitempty"`
	Event     string `json:"event"`
	Data      any    `json:"data,omitempty"`
}

// wsClient tracks a single live WebSocket session (either single-node or multiplexed machine mode).
type wsClient struct {
	hub       *NodeSyncService
	conn      *websocket.Conn
	mode      string // "single" | "machine"
	nodeID    int64
	machineID int64
	channel   string
	send      chan []byte
	closeOnce sync.Once
	closed    atomic.Bool
	mu               sync.Mutex
	nodeIDs          map[int64]struct{} // bound nodes for machine mode
	lastMachineTouch int64
}

func (c *wsClient) enqueue(payload []byte) bool {
	if c.closed.Load() {
		return false
	}
	select {
	case c.send <- payload:
		return true
	default:
		return false
	}
}

func (c *wsClient) close() {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		close(c.send)
		_ = c.conn.Close()
	})
}

// NodeSyncService is the native Go WebSocket hub (gorilla/websocket) replacing Workerman
// with Redis Pub/Sub ("node:push") multi-instance HA bridging.
type NodeSyncService struct {
	db          *gorm.DB
	store       cache.Store
	serverSvc   *ServerService
	machineSvc  *MachineService
	deviceSvc   *DeviceStateService
	traffic     TrafficRecorder
	originID    string
	pingPeriod  time.Duration

	mu       sync.RWMutex
	clients  map[*wsClient]struct{}
	nodes    map[int64]map[*wsClient]struct{}
	machines map[int64]map[*wsClient]struct{}

	running  atomic.Bool
	cancelFn context.CancelFunc
	wg       sync.WaitGroup
}

// NewNodeSyncService creates a NodeSyncService.
func NewNodeSyncService(
	db *gorm.DB,
	store cache.Store,
	serverSvc *ServerService,
	machineSvc *MachineService,
	deviceSvc *DeviceStateService,
	traffic TrafficRecorder,
) *NodeSyncService {
	originID, err := crypto.RandomHex(8)
	if err != nil {
		originID = strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return &NodeSyncService{
		db:         db,
		store:      store,
		serverSvc:  serverSvc,
		machineSvc: machineSvc,
		deviceSvc:  deviceSvc,
		traffic:    traffic,
		originID:   originID,
		pingPeriod: wsDefaultPing,
		clients:    make(map[*wsClient]struct{}),
		nodes:      make(map[int64]map[*wsClient]struct{}),
		machines:   make(map[int64]map[*wsClient]struct{}),
	}
}

// SetTrafficRecorder injects or replaces the TrafficRecorder after construction.
func (s *NodeSyncService) SetTrafficRecorder(tr TrafficRecorder) {
	s.traffic = tr
}

// SetPingPeriod customizes heartbeat interval (useful in unit tests).
func (s *NodeSyncService) SetPingPeriod(d time.Duration) {
	if d > 0 {
		s.pingPeriod = d
	}
}

// Start launches the background heartbeat, pending-device push loop, and Redis/cache "node:push" subscriber.
func (s *NodeSyncService) Start(ctx context.Context) {
	if !s.running.CompareAndSwap(false, true) {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancelFn = cancel

	// Immediate heartbeat so /handshake sees active WS without waiting 10s.
	if s.store != nil {
		_ = s.store.Set(runCtx, KeyWSHeartbeat, strconv.FormatInt(time.Now().Unix(), 10), wsHeartbeatTTL)
	}

	s.wg.Add(1)
	go s.runMaintenanceLoop(runCtx)

	if s.store != nil {
		s.wg.Add(1)
		go s.runPubSubLoop(runCtx)
	}
}

// Stop gracefully closes all connected WebSocket clients and waits for background loops to exit.
func (s *NodeSyncService) Stop() {
	if !s.running.CompareAndSwap(true, false) {
		return
	}
	if s.cancelFn != nil {
		s.cancelFn()
	}
	s.mu.RLock()
	all := make([]*wsClient, 0, len(s.clients))
	for cl := range s.clients {
		all = append(all, cl)
	}
	s.mu.RUnlock()
	for _, cl := range all {
		cl.close()
	}
	s.wg.Wait()
}

// IsWSActive reports whether this hub is running OR another HA instance has refreshed ws_server:heartbeat.
func (s *NodeSyncService) IsWSActive(ctx context.Context) bool {
	if s.running.Load() {
		return true
	}
	if s.store != nil {
		if _, ok, err := s.store.Get(ctx, KeyWSHeartbeat); err == nil && ok {
			return true
		}
	}
	return false
}

// IsNodeConnected reports whether serverID currently has at least one live local WebSocket session.
func (s *NodeSyncService) IsNodeConnected(serverID int64) bool {
	if serverID <= 0 {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.nodes[serverID]) > 0
}

// IsMachineConnected reports whether machineID currently has at least one live local WebSocket session.
func (s *NodeSyncService) IsMachineConnected(machineID int64) bool {
	if machineID <= 0 {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.machines[machineID]) > 0
}

// Stats returns live WebSocket hub metrics for the Console Dashboard.
func (s *NodeSyncService) Stats() NodeSyncStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nodeIDs := make([]int64, 0, len(s.nodes))
	for id, set := range s.nodes {
		if len(set) > 0 {
			nodeIDs = append(nodeIDs, id)
		}
	}
	machineIDs := make([]int64, 0, len(s.machines))
	for id, set := range s.machines {
		if len(set) > 0 {
			machineIDs = append(machineIDs, id)
		}
	}
	sort.Slice(nodeIDs, func(i, j int) bool { return nodeIDs[i] < nodeIDs[j] })
	sort.Slice(machineIDs, func(i, j int) bool { return machineIDs[i] < machineIDs[j] })

	return NodeSyncStats{
		ConnectedNodes:    len(nodeIDs),
		ConnectedMachines: len(machineIDs),
		ActiveConnections: len(s.clients),
		NodeIDs:           nodeIDs,
		MachineIDs:        machineIDs,
	}
}

// ServeConn registers an already-authenticated WebSocket connection, performs initial sync,
// and blocks running its bidirectional read/write pumps until closed.
func (s *NodeSyncService) ServeConn(ctx context.Context, conn *websocket.Conn, node *model.Server, machine *model.ServerMachine, channel string) {
	if conn == nil {
		return
	}
	mode := "single"
	var nodeID, machineID int64
	if machine != nil {
		mode = "machine"
		machineID = machine.ID
	} else if node != nil {
		nodeID = node.ID
	} else {
		_ = conn.Close()
		return
	}
	if channel == "" {
		channel = "yabox_edge_ws"
	}

	client := &wsClient{
		hub:       s,
		conn:      conn,
		mode:      mode,
		nodeID:    nodeID,
		machineID: machineID,
		channel:   channel,
		send:      make(chan []byte, wsSendQueueSize),
		nodeIDs:   make(map[int64]struct{}),
	}

	s.registerClient(ctx, client)
	defer s.unregisterClient(context.Background(), client)

	// Start dedicated writer goroutine with heartbeat pings.
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		s.writePump(client)
	}()

	// Send auth.success + initial sync frames.
	s.sendInitialSync(ctx, client, node, machine)

	// Run blocking reader loop until disconnect or ctx cancel.
	s.readPump(ctx, client)
	client.close()
	<-writeDone
}

func (s *NodeSyncService) registerClient(ctx context.Context, cl *wsClient) {
	s.mu.Lock()
	s.clients[cl] = struct{}{}
	if cl.mode == "machine" && cl.machineID > 0 {
		if s.machines[cl.machineID] == nil {
			s.machines[cl.machineID] = make(map[*wsClient]struct{})
		}
		s.machines[cl.machineID][cl] = struct{}{}
	} else if cl.nodeID > 0 {
		if s.nodes[cl.nodeID] == nil {
			s.nodes[cl.nodeID] = make(map[*wsClient]struct{})
		}
		s.nodes[cl.nodeID][cl] = struct{}{}
	}
	s.mu.Unlock()

	if cl.mode == "single" && cl.nodeID > 0 {
		s.markNodeWSAlive(ctx, cl.nodeID, cl.channel)
		if s.deviceSvc != nil {
			_ = s.deviceSvc.ClearNodeDevices(ctx, cl.nodeID)
		}
	} else if cl.mode == "machine" && cl.machineID > 0 {
		s.touchMachineLastSeen(ctx, cl)
	}
}

func (s *NodeSyncService) unregisterClient(ctx context.Context, cl *wsClient) {
	var deadNodes []int64

	s.mu.Lock()
	delete(s.clients, cl)
	if cl.mode == "machine" && cl.machineID > 0 {
		if set := s.machines[cl.machineID]; set != nil {
			delete(set, cl)
			if len(set) == 0 {
				delete(s.machines, cl.machineID)
			}
		}
		cl.mu.Lock()
		for nid := range cl.nodeIDs {
			if set := s.nodes[nid]; set != nil {
				delete(set, cl)
				if len(set) == 0 {
					delete(s.nodes, nid)
					deadNodes = append(deadNodes, nid)
				}
			}
		}
		cl.mu.Unlock()
	} else if cl.nodeID > 0 {
		if set := s.nodes[cl.nodeID]; set != nil {
			delete(set, cl)
			if len(set) == 0 {
				delete(s.nodes, cl.nodeID)
				deadNodes = append(deadNodes, cl.nodeID)
			}
		}
	}
	s.mu.Unlock()

	if s.store != nil {
		for _, nid := range deadNodes {
			_ = s.store.Del(ctx, KeyNodeWSAlive(nid))
		}
	}
}

func (s *NodeSyncService) sendInitialSync(ctx context.Context, cl *wsClient, node *model.Server, machine *model.ServerMachine) {
	if cl.mode == "machine" && machine != nil {
		s.sendFrame(cl, "auth.success", map[string]any{
			"mode":       "machine",
			"machine_id": machine.ID,
		})
		if s.machineSvc == nil {
			return
		}
		boundNodes, err := s.machineSvc.ListMachineNodes(ctx, machine.ID, true)
		if err != nil {
			return
		}
		s.bindMachineClientNodes(ctx, cl, boundNodes)
		s.sendMachineNodesPayload(ctx, cl, boundNodes)
		for i := range boundNodes {
			s.pushNodeSyncToClient(ctx, cl, &boundNodes[i], true)
		}
		return
	}

	if node != nil {
		s.sendFrame(cl, "auth.success", map[string]any{
			"mode":    "single",
			"node_id": node.ID,
		})
		s.pushNodeSyncToClient(ctx, cl, node, false)
	}
}

func (s *NodeSyncService) bindMachineClientNodes(ctx context.Context, cl *wsClient, boundNodes []model.Server) {
	newSet := make(map[int64]struct{}, len(boundNodes))
	for _, n := range boundNodes {
		newSet[n.ID] = struct{}{}
	}

	s.mu.Lock()
	cl.mu.Lock()
	// Remove old node mappings no longer bound.
	for oldID := range cl.nodeIDs {
		if _, keep := newSet[oldID]; !keep {
			if set := s.nodes[oldID]; set != nil {
				delete(set, cl)
				if len(set) == 0 {
					delete(s.nodes, oldID)
				}
			}
		}
	}
	// Register new node mappings.
	for nid := range newSet {
		if s.nodes[nid] == nil {
			s.nodes[nid] = make(map[*wsClient]struct{})
		}
		s.nodes[nid][cl] = struct{}{}
	}
	cl.nodeIDs = newSet
	cl.mu.Unlock()
	s.mu.Unlock()

	for nid := range newSet {
		s.markNodeWSAlive(ctx, nid, cl.channel)
	}
}

func (s *NodeSyncService) sendMachineNodesPayload(ctx context.Context, cl *wsClient, boundNodes []model.Server) {
	items := make([]map[string]any, 0, len(boundNodes))
	for i := range boundNodes {
		n := &boundNodes[i]
		entry := map[string]any{
			"id":          n.ID,
			"type":        n.Type,
			"name":        n.Name,
			"server_port": n.ServerPort,
		}
		if s.serverSvc != nil {
			if cfgMap, _, _, err := s.serverSvc.BuildNodeProfile(ctx, n, false); err == nil {
				entry["config"] = cfgMap
			}
		}
		items = append(items, entry)
	}
	s.sendFrame(cl, "sync.nodes", map[string]any{"nodes": items})
}

func (s *NodeSyncService) pushNodeSyncToClient(ctx context.Context, cl *wsClient, node *model.Server, includeNodeID bool) {
	if s.serverSvc == nil || node == nil {
		return
	}
	if cfgMap, _, _, err := s.serverSvc.BuildNodeProfile(ctx, node, false); err == nil {
		if includeNodeID {
			cfgMap["node_id"] = node.ID
		}
		s.sendFrame(cl, "sync.config", cfgMap)
	}
	if users, err := s.serverSvc.AvailableUsersForServer(ctx, node); err == nil {
		payload := map[string]any{"users": users}
		if includeNodeID {
			payload["node_id"] = node.ID
		}
		s.sendFrame(cl, "sync.users", payload)
	}
}

func (s *NodeSyncService) readPump(ctx context.Context, cl *wsClient) {
	cl.conn.SetReadLimit(wsMaxMessageBytes)
	_ = cl.conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
	cl.conn.SetPongHandler(func(string) error {
		_ = cl.conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
		s.markClientAlive(ctx, cl)
		return nil
	})

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		_, raw, err := cl.conn.ReadMessage()
		if err != nil {
			return
		}
		_ = cl.conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
		s.handleInboundMessage(ctx, cl, raw)
	}
}

func (s *NodeSyncService) writePump(cl *wsClient) {
	ticker := time.NewTicker(s.pingPeriod)
	defer ticker.Stop()

	for {
		select {
		case msg, ok := <-cl.send:
			_ = cl.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			if !ok {
				_ = cl.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return
			}
			if err := cl.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = cl.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			if err := cl.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
			pingFrame, _ := json.Marshal(WSEnvelope{Event: "ping", Timestamp: time.Now().Unix()})
			if err := cl.conn.WriteMessage(websocket.TextMessage, pingFrame); err != nil {
				return
			}
		}
	}
}

func (s *NodeSyncService) handleInboundMessage(ctx context.Context, cl *wsClient, raw []byte) {
	var msg wsInboundEnvelope
	if err := json.Unmarshal(raw, &msg); err != nil {
		s.sendFrame(cl, "error", map[string]any{"message": "invalid json frame"})
		return
	}

	s.markClientAlive(ctx, cl)

	event := strings.ToLower(strings.TrimSpace(msg.Event))
	switch event {
	case "ping":
		s.sendFrame(cl, "pong", nil)
		return
	case "pong":
		return
	case "handshake":
		s.sendFrame(cl, "auth.success", map[string]any{
			"mode":       cl.mode,
			"node_id":    cl.nodeID,
			"machine_id": cl.machineID,
		})
		return
	}

	var dataMap map[string]any
	if len(msg.Data) > 0 {
		_ = json.Unmarshal(msg.Data, &dataMap)
	}
	targetNodeID := cl.nodeID
	if cl.mode == "machine" {
		if reqNID := extractInt64FromMap(dataMap, "node_id"); reqNID > 0 {
			// SECURITY FIX: strictly enforce that a machine WS session may only access or report
			// on servers explicitly bound to this machine (prevents cross-node IDOR).
			cl.mu.Lock()
			_, allowed := cl.nodeIDs[reqNID]
			cl.mu.Unlock()
			if !allowed {
				s.sendFrame(cl, "error", map[string]any{"message": "node is not bound to this machine"})
				return
			}
			targetNodeID = reqNID
		}
	}

	switch event {
	case "sync.config":
		if targetNodeID <= 0 || s.serverSvc == nil {
			return
		}
		if srv, err := s.serverSvc.GetServer(ctx, targetNodeID); err == nil {
			if cfgMap, _, _, err := s.serverSvc.BuildNodeProfile(ctx, srv, false); err == nil {
				if cl.mode == "machine" {
					cfgMap["node_id"] = srv.ID
				}
				s.sendFrame(cl, "sync.config", cfgMap)
			}
		}

	case "sync.users":
		if targetNodeID <= 0 || s.serverSvc == nil {
			return
		}
		if srv, err := s.serverSvc.GetServer(ctx, targetNodeID); err == nil {
			if users, err := s.serverSvc.AvailableUsersForServer(ctx, srv); err == nil {
				payload := map[string]any{"users": users}
				if cl.mode == "machine" {
					payload["node_id"] = srv.ID
				}
				s.sendFrame(cl, "sync.users", payload)
			}
		}

	case "report.traffic":
		if targetNodeID <= 0 || s.serverSvc == nil {
			return
		}
		deltas := parseTrafficDeltas(dataMap)
		if len(deltas) == 0 {
			return
		}
		srv, err := s.serverSvc.GetServer(ctx, targetNodeID)
		if err != nil {
			return
		}
		s.serverSvc.TouchNode(ctx, srv.ID, cl.channel)
		s.serverSvc.RecordNodePush(ctx, srv.ID, len(deltas))
		if s.traffic != nil {
			rate := protocol.ResolveCurrentRate(srv, time.Now())
			s.traffic.EnqueueTraffic(srv, rate, deltas)
		}

	case "report.alive", "report.devices":
		if targetNodeID <= 0 || s.deviceSvc == nil {
			return
		}
		aliveMap := parseAliveMap(dataMap)
		if _, err := s.deviceSvc.ReportNodeAlive(ctx, targetNodeID, aliveMap); err != nil {
			slog.Warn("ws report.alive error", "node_id", targetNodeID, "err", err)
		}

	case "request.devices":
		if targetNodeID <= 0 || s.deviceSvc == nil || s.serverSvc == nil {
			return
		}
		srv, err := s.serverSvc.GetServer(ctx, targetNodeID)
		if err != nil {
			return
		}
		devMap, err := s.deviceSvc.GetDeviceMapForServer(ctx, srv)
		if err != nil {
			return
		}
		payload := map[string]any{"users": stringifyInt64Map(devMap)}
		if cl.mode == "machine" {
			payload["node_id"] = srv.ID
		}
		s.sendFrame(cl, "sync.devices", payload)

	case "report.status", "node.status":
		// Support both single-node metrics/load reporting and machine-level host status reporting.
		if cl.mode == "machine" && targetNodeID <= 0 && s.machineSvc != nil && len(msg.Data) > 0 {
			var loadStatus model.MachineLoadStatus
			if json.Unmarshal(msg.Data, &loadStatus) == nil {
				_ = s.machineSvc.ReportStatus(ctx, cl.machineID, loadStatus)
			}
			return
		}
		if targetNodeID > 0 && s.serverSvc != nil {
			var loadMap, metricsMap map[string]any
			if sub, ok := dataMap["metrics"].(map[string]any); ok {
				metricsMap = sub
			}
			if sub, ok := dataMap["status"].(map[string]any); ok {
				loadMap = sub
			} else if len(dataMap) > 0 {
				loadMap = dataMap
			}
			s.serverSvc.RecordNodeStatus(ctx, targetNodeID, loadMap, metricsMap, cl.channel)
		}
	}
}

// --- NodeSyncNotifier implementation (exact contract for B2!) ---

// NotifyUserDelta pushes real-time sync.user.delta ("add" | "remove") frames to all affected servers.
func (s *NodeSyncService) NotifyUserDelta(ctx context.Context, userID int64, action string, oldGroupID *int64) {
	if s.db == nil || userID <= 0 {
		return
	}
	normAction := strings.ToLower(strings.TrimSpace(action))

	var user model.User
	userFound := s.db.WithContext(ctx).First(&user, userID).Error == nil

	var newGroupID int64
	if userFound && user.GroupID != nil {
		newGroupID = *user.GroupID
	}
	var prevGroupID int64
	if oldGroupID != nil {
		prevGroupID = *oldGroupID
	}

	// Determine whether user should be added or removed on their current group,
	// using the exact same eligibility criteria as ServerService.AvailableUsersForServer.
	now := time.Now().Unix()
	effectiveAction := normAction
	if effectiveAction == "" || effectiveAction == "update" {
		if userFound && isUserNodeEligible(&user, now) {
			effectiveAction = "add"
		} else {
			effectiveAction = "remove"
		}
	} else if effectiveAction == "add" && userFound && !isUserNodeEligible(&user, now) {
		effectiveAction = "remove"
	}

	var servers []model.Server
	if err := s.db.WithContext(ctx).Select("id, group_ids, enabled").Find(&servers).Error; err != nil {
		return
	}

	addPayload := map[string]any{
		"action": "add",
		"users": []NodeRosterUser{{
			ID:          user.ID,
			UUID:        user.UUID,
			SpeedLimit:  user.SpeedLimit,
			DeviceLimit: user.DeviceLimit,
		}},
	}
	removePayload := map[string]any{
		"action": "remove",
		"users":  []map[string]any{{"id": userID}},
	}

	for _, srv := range servers {
		if !srv.IsEnabled() {
			continue
		}
		inNew := newGroupID > 0 && srv.GroupIDs.ContainsID(newGroupID)
		inOld := prevGroupID > 0 && srv.GroupIDs.ContainsID(prevGroupID)

		if effectiveAction == "remove" {
			if inNew || inOld || (newGroupID == 0 && prevGroupID == 0) {
				s.pushToNode(ctx, srv.ID, "sync.user.delta", removePayload, true)
			}
			continue
		}

		// effectiveAction == "add"
		if inNew {
			s.pushToNode(ctx, srv.ID, "sync.user.delta", addPayload, true)
		} else if inOld {
			// User migrated away from prevGroupID -> remove from old-only servers.
			s.pushToNode(ctx, srv.ID, "sync.user.delta", removePayload, true)
		}
	}
}

// NotifyServerConfig pushes a live sync.config frame to the specified server (and its bound machine).
func (s *NodeSyncService) NotifyServerConfig(ctx context.Context, serverID int64) {
	if s.serverSvc == nil || serverID <= 0 {
		return
	}
	srv, err := s.serverSvc.GetServer(ctx, serverID)
	if err != nil {
		return
	}
	cfgMap, _, _, err := s.serverSvc.BuildNodeProfile(ctx, srv, false)
	if err != nil {
		return
	}
	s.pushToNode(ctx, serverID, "sync.config", cfgMap, true)
}

// NotifyServerFullSync pushes a full sync.users roster frame to the specified server.
func (s *NodeSyncService) NotifyServerFullSync(ctx context.Context, serverID int64) {
	if s.serverSvc == nil || serverID <= 0 {
		return
	}
	srv, err := s.serverSvc.GetServer(ctx, serverID)
	if err != nil {
		return
	}
	users, err := s.serverSvc.AvailableUsersForServer(ctx, srv)
	if err != nil {
		return
	}
	s.pushToNode(ctx, serverID, "sync.users", map[string]any{"users": users}, true)
}

// NotifyMachineNodes refreshes a machine's bound node list and pushes sync.nodes + per-node config/users.
func (s *NodeSyncService) NotifyMachineNodes(ctx context.Context, machineID int64) {
	if s.machineSvc == nil || machineID <= 0 {
		return
	}
	boundNodes, err := s.machineSvc.ListMachineNodes(ctx, machineID, true)
	if err != nil {
		return
	}

	items := make([]map[string]any, 0, len(boundNodes))
	for i := range boundNodes {
		n := &boundNodes[i]
		entry := map[string]any{
			"id":          n.ID,
			"type":        n.Type,
			"name":        n.Name,
			"server_port": n.ServerPort,
		}
		if s.serverSvc != nil {
			if cfgMap, _, _, err := s.serverSvc.BuildNodeProfile(ctx, n, false); err == nil {
				entry["config"] = cfgMap
			}
		}
		items = append(items, entry)
	}

	// Update local machine client node bindings.
	s.mu.RLock()
	var machineClients []*wsClient
	for cl := range s.machines[machineID] {
		machineClients = append(machineClients, cl)
	}
	s.mu.RUnlock()

	for _, cl := range machineClients {
		s.bindMachineClientNodes(ctx, cl, boundNodes)
	}

	s.pushToMachine(ctx, machineID, "sync.nodes", map[string]any{"nodes": items}, true)
	for i := range boundNodes {
		for _, cl := range machineClients {
			s.pushNodeSyncToClient(ctx, cl, &boundNodes[i], true)
		}
	}
}

// --- Local delivery & Redis/cache PubSub fan-out ---

func (s *NodeSyncService) pushToNode(ctx context.Context, nodeID int64, event string, data any, publishHA bool) {
	s.deliverToLocalNode(nodeID, event, data)
	if publishHA && s.store != nil {
		if raw, err := json.Marshal(pubSubPushEnvelope{
			OriginID: s.originID,
			NodeID:   nodeID,
			Event:    event,
			Data:     data,
		}); err == nil {
			_ = s.store.Publish(ctx, ChannelNodePush, string(raw))
		}
	}
}

func (s *NodeSyncService) pushToMachine(ctx context.Context, machineID int64, event string, data any, publishHA bool) {
	s.deliverToLocalMachine(machineID, event, data)
	if publishHA && s.store != nil {
		if raw, err := json.Marshal(pubSubPushEnvelope{
			OriginID:  s.originID,
			MachineID: machineID,
			Event:     event,
			Data:      data,
		}); err == nil {
			_ = s.store.Publish(ctx, ChannelNodePush, string(raw))
		}
	}
}

func (s *NodeSyncService) deliverToLocalNode(nodeID int64, event string, data any) {
	s.mu.RLock()
	set := s.nodes[nodeID]
	if len(set) == 0 {
		s.mu.RUnlock()
		return
	}
	targets := make([]*wsClient, 0, len(set))
	for cl := range set {
		targets = append(targets, cl)
	}
	s.mu.RUnlock()

	for _, cl := range targets {
		payload := data
		if cl.mode == "machine" {
			payload = injectNodeID(data, nodeID)
		}
		s.sendFrame(cl, event, payload)
	}
}

func (s *NodeSyncService) deliverToLocalMachine(machineID int64, event string, data any) {
	s.mu.RLock()
	set := s.machines[machineID]
	if len(set) == 0 {
		s.mu.RUnlock()
		return
	}
	targets := make([]*wsClient, 0, len(set))
	for cl := range set {
		targets = append(targets, cl)
	}
	s.mu.RUnlock()

	for _, cl := range targets {
		s.sendFrame(cl, event, data)
	}
}

func (s *NodeSyncService) sendFrame(cl *wsClient, event string, data any) {
	b, err := json.Marshal(WSEnvelope{
		Event:     event,
		Data:      data,
		Timestamp: time.Now().Unix(),
	})
	if err != nil {
		return
	}
	cl.enqueue(b)
}

func (s *NodeSyncService) markNodeWSAlive(ctx context.Context, nodeID int64, channel string) {
	if s.store != nil && nodeID > 0 {
		_ = s.store.Set(ctx, KeyNodeWSAlive(nodeID), strconv.FormatInt(time.Now().Unix(), 10), wsNodeAliveTTL)
	}
	if s.serverSvc != nil && nodeID > 0 {
		s.serverSvc.TouchNode(ctx, nodeID, channel)
	}
}

func (s *NodeSyncService) markClientAlive(ctx context.Context, cl *wsClient) {
	if cl == nil {
		return
	}
	if cl.mode == "machine" {
		s.touchMachineLastSeen(ctx, cl)
		cl.mu.Lock()
		nids := make([]int64, 0, len(cl.nodeIDs))
		for nid := range cl.nodeIDs {
			nids = append(nids, nid)
		}
		cl.mu.Unlock()
		for _, nid := range nids {
			s.markNodeWSAlive(ctx, nid, cl.channel)
		}
		return
	}
	if cl.nodeID > 0 {
		s.markNodeWSAlive(ctx, cl.nodeID, cl.channel)
	}
}

func (s *NodeSyncService) touchMachineLastSeen(ctx context.Context, cl *wsClient) {
	if s.db == nil || cl == nil || cl.machineID <= 0 {
		return
	}
	nowUnix := time.Now().Unix()
	cl.mu.Lock()
	if nowUnix-cl.lastMachineTouch < 30 {
		cl.mu.Unlock()
		return
	}
	cl.lastMachineTouch = nowUnix
	cl.mu.Unlock()

	_ = s.db.WithContext(ctx).
		Model(&model.ServerMachine{}).
		Where("id = ?", cl.machineID).
		UpdateColumn("last_seen_at", nowUnix).Error
}

func (s *NodeSyncService) refreshConnectedClientsAlive(ctx context.Context) {
	s.mu.RLock()
	all := make([]*wsClient, 0, len(s.clients))
	for cl := range s.clients {
		all = append(all, cl)
	}
	s.mu.RUnlock()
	for _, cl := range all {
		s.markClientAlive(ctx, cl)
	}
}

func (s *NodeSyncService) runMaintenanceLoop(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(wsHeartbeatTick)
	defer ticker.Stop()

	ticks := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ticks++
			if s.store != nil {
				_ = s.store.Set(ctx, KeyWSHeartbeat, strconv.FormatInt(time.Now().Unix(), 10), wsHeartbeatTTL)
				s.drainPendingDevicePushes(ctx)
			}
			if ticks%3 == 0 {
				s.refreshConnectedClientsAlive(ctx)
			}
		}
	}
}

func (s *NodeSyncService) drainPendingDevicePushes(ctx context.Context) {
	if s.store == nil || s.deviceSvc == nil || s.serverSvc == nil {
		return
	}
	nodeStrs, err := s.store.SPopN(ctx, KeyDevicePushPendingNodes, 100)
	if err != nil || len(nodeStrs) == 0 {
		return
	}
	for _, ns := range nodeStrs {
		nid, err := strconv.ParseInt(ns, 10, 64)
		if err != nil || nid <= 0 {
			continue
		}
		srv, err := s.serverSvc.GetServer(ctx, nid)
		if err != nil {
			continue
		}
		devMap, err := s.deviceSvc.GetDeviceMapForServer(ctx, srv)
		if err != nil {
			continue
		}
		s.pushToNode(ctx, nid, "sync.devices", map[string]any{
			"users": stringifyInt64Map(devMap),
		}, true)
	}
}

func (s *NodeSyncService) runPubSubLoop(ctx context.Context) {
	defer s.wg.Done()
	sub, err := s.store.Subscribe(ctx, ChannelNodePush)
	if err != nil {
		slog.Warn("node_sync subscribe failed", "err", err)
		return
	}
	defer func() { _ = sub.Close() }()

	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			var env pubSubPushEnvelope
			if err := json.Unmarshal([]byte(msg.Payload), &env); err != nil {
				continue
			}
			if env.OriginID == s.originID {
				// Already delivered locally by the publishing instance.
				continue
			}
			if env.MachineID > 0 {
				s.deliverToLocalMachine(env.MachineID, env.Event, env.Data)
			} else if env.NodeID > 0 {
				s.deliverToLocalNode(env.NodeID, env.Event, env.Data)
			}
		}
	}
}

// --- JSON payload parsing helpers ---

func isUserNodeEligible(u *model.User, now int64) bool {
	if u == nil || u.Banned || u.GroupID == nil {
		return false
	}
	if u.ExpiredAt != nil && *u.ExpiredAt < now {
		return false
	}
	return u.RemainingTraffic() > 0
}

func injectNodeID(data any, nodeID int64) map[string]any {
	out := make(map[string]any)
	if m, ok := data.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	} else if data != nil {
		if b, err := json.Marshal(data); err == nil {
			_ = json.Unmarshal(b, &out)
		}
	}
	out["node_id"] = nodeID
	return out
}

func extractInt64FromMap(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch typed := v.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case int:
		return int64(typed)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return n
	default:
		return 0
	}
}

func parseTrafficDeltasWithCount(data map[string]any) (map[int64][2]int64, int) {
	if data == nil {
		return nil, 0
	}
	source := data
	if nested, ok := data["traffic"].(map[string]any); ok {
		source = nested
	}
	out := make(map[int64][2]int64)
	reportedUsers := 0
	for k, v := range source {
		uid, err := strconv.ParseInt(k, 10, 64)
		if err != nil || uid <= 0 {
			continue
		}
		arr, ok := v.([]any)
		if !ok || len(arr) < 2 {
			continue
		}
		reportedUsers++
		u := toInt64(arr[0])
		d := toInt64(arr[1])
		if u > 0 || d > 0 {
			out[uid] = [2]int64{u, d}
		}
	}
	return out, reportedUsers
}

func parseTrafficDeltas(data map[string]any) map[int64][2]int64 {
	deltas, _ := parseTrafficDeltasWithCount(data)
	return deltas
}

func parseAliveMap(data map[string]any) map[int64][]string {
	if data == nil {
		return nil
	}
	source := data
	if nested, ok := data["users"].(map[string]any); ok {
		source = nested
	} else if nested, ok := data["alive"].(map[string]any); ok {
		source = nested
	}
	out := make(map[int64][]string)
	for k, v := range source {
		uid, err := strconv.ParseInt(k, 10, 64)
		if err != nil || uid <= 0 {
			continue
		}
		arr, ok := v.([]any)
		if !ok {
			continue
		}
		ips := make([]string, 0, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				ips = append(ips, s)
			}
		}
		out[uid] = ips
	}
	return out
}

func stringifyInt64Map(in map[int64][]string) map[string][]string {
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[strconv.FormatInt(k, 10)] = v
	}
	return out
}

func toInt64(v any) int64 {
	switch typed := v.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case int:
		return int64(typed)
	case json.Number:
		n, _ := typed.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return n
	default:
		return 0
	}
}

// ParseTrafficPayload parses a raw JSON body into map[int64][2]int64 (shared by HTTP handlers).
func ParseTrafficPayload(raw []byte) (map[int64][2]int64, error) {
	deltas, _, err := ParseTrafficPayloadWithCount(raw)
	return deltas, err
}

// ParseTrafficPayloadWithCount parses a raw JSON traffic push body into non-zero byte deltas
// and the total count of reported online users (including [0, 0] entries V2bX submits to keep
// node online counts synchronized with active sessions).
func ParseTrafficPayloadWithCount(raw []byte) (map[int64][2]int64, int, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return nil, 0, errors.New("invalid traffic payload")
	}
	deltas, count := parseTrafficDeltasWithCount(rawMap)
	return deltas, count, nil
}

// ParseAlivePayload parses a raw JSON body into map[int64][]string (shared by HTTP handlers).
func ParseAlivePayload(raw []byte) (map[int64][]string, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return nil, errors.New("invalid presence payload")
	}
	return parseAliveMap(rawMap), nil
}
