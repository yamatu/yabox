package nodesvc

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/cache"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.Open(config.DatabaseConfig{
		Driver:      "sqlite",
		DSN:         ":memory:",
		TablePrefix: "v2_",
		LogLevel:    "silent",
	})
	if err != nil {
		t.Fatalf("open sqlite memory db: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close(db) })
	return db
}

type recordingNotifier struct {
	mu           sync.Mutex
	userDeltas   []string
	serverCfgs   []int64
	fullSyncs    []int64
	machineNodes []int64
}

func (r *recordingNotifier) NotifyUserDelta(_ context.Context, userID int64, action string, _ *int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.userDeltas = append(r.userDeltas, action+":"+strings.TrimSpace(time.Unix(userID, 0).UTC().Format("2006")))
}
func (r *recordingNotifier) NotifyServerConfig(_ context.Context, serverID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.serverCfgs = append(r.serverCfgs, serverID)
}
func (r *recordingNotifier) NotifyServerFullSync(_ context.Context, serverID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fullSyncs = append(r.fullSyncs, serverID)
}
func (r *recordingNotifier) NotifyMachineNodes(_ context.Context, machineID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.machineNodes = append(r.machineNodes, machineID)
}

func TestDeviceStateCrossNodeDedupAnd30sThrottle(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := cache.NewMemoryStore("test:")
	defer func() { _ = store.Close() }()

	groupID := int64(1)
	devLimit := 3
	exp := time.Now().Add(24 * time.Hour).Unix()
	userWithLimit := &model.User{
		Email:          "alice@example.com",
		Password:       "hash",
		UUID:           "11111111-1111-4111-8111-111111111111",
		Token:          "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		GroupID:        &groupID,
		TransferEnable: 10 << 30,
		ExpiredAt:      &exp,
		DeviceLimit:    &devLimit,
	}
	userNoLimit := &model.User{
		Email:          "bob@example.com",
		Password:       "hash",
		UUID:           "22222222-2222-4222-8222-222222222222",
		Token:          "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		GroupID:        &groupID,
		TransferEnable: 10 << 30,
		ExpiredAt:      &exp,
		DeviceLimit:    nil,
	}
	if err := db.Create(userWithLimit).Error; err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if err := db.Create(userNoLimit).Error; err != nil {
		t.Fatalf("create bob: %v", err)
	}

	srv := &model.Server{
		ID:       10,
		Type:     model.ProtocolVLESS,
		Name:     "node-1",
		Host:     "n1.example.com",
		Port:     "443",
		GroupIDs: model.StringIDSlice{"1"},
	}

	svc := NewDeviceStateService(db, store)
	clock := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	svc.SetClock(func() time.Time { return clock })

	// T=0s: Node 10 reports IP 198.51.100.7:54321 for Alice & Bob.
	if _, err := svc.ReportNodeAlive(ctx, 10, map[int64][]string{
		userWithLimit.ID: {"198.51.100.7:54321"},
		userNoLimit.ID:   {"198.51.100.8:12345"},
	}); err != nil {
		t.Fatalf("report node 10: %v", err)
	}

	// Verify DB synced immediately on first report (online_count = 1).
	var refreshed model.User
	if err := db.First(&refreshed, userWithLimit.ID).Error; err != nil {
		t.Fatalf("reload alice: %v", err)
	}
	if refreshed.OnlineCount == nil || *refreshed.OnlineCount != 1 {
		t.Fatalf("expected DB online_count=1 at T=0, got %v", refreshed.OnlineCount)
	}
	if refreshed.LastOnlineAt == nil || refreshed.LastOnlineAt.Unix() != clock.Unix() {
		t.Fatalf("expected DB last_online_at=%d, got %v", clock.Unix(), refreshed.LastOnlineAt)
	}

	// T=5s: Node 20 reports the EXACT SAME IP (different port) for Alice -> cross-node dedup MUST keep count == 1!
	clock = clock.Add(5 * time.Second)
	if _, err := svc.ReportNodeAlive(ctx, 20, map[int64][]string{
		userWithLimit.ID: {"198.51.100.7:9999"},
	}); err != nil {
		t.Fatalf("report node 20 same IP: %v", err)
	}
	ips, err := svc.GetUserDevices(ctx, userWithLimit.ID)
	if err != nil || len(ips) != 1 || ips[0] != "198.51.100.7" {
		t.Fatalf("cross-node dedup failed, got %v (err=%v)", ips, err)
	}

	// T=10s (still inside 30s DB throttle window!): Node 20 reports a SECOND unique IP (IPv6 with port).
	clock = clock.Add(5 * time.Second)
	if _, err := svc.ReportNodeAlive(ctx, 20, map[int64][]string{
		userWithLimit.ID: {"198.51.100.7:9999", "[2001:db8::1]:443"},
	}); err != nil {
		t.Fatalf("report node 20 second IP: %v", err)
	}

	// Live /alivelist MUST immediately reflect count=2 for Alice and exclude Bob (no device_limit)!
	aliveList, err := svc.GetAliveList(ctx, srv)
	if err != nil {
		t.Fatalf("GetAliveList failed: %v", err)
	}
	if aliveList[userWithLimit.ID] != 2 {
		t.Fatalf("expected live count 2 for Alice, got %d", aliveList[userWithLimit.ID])
	}
	if _, hasBob := aliveList[userNoLimit.ID]; hasBob {
		t.Fatalf("user without device_limit should not appear in /alivelist")
	}

	// DB MUST still be throttled at online_count=1 because only 10s elapsed (< 30s)!
	if err := db.First(&refreshed, userWithLimit.ID).Error; err != nil {
		t.Fatalf("reload alice at T=10s: %v", err)
	}
	if refreshed.OnlineCount == nil || *refreshed.OnlineCount != 1 {
		t.Fatalf("expected DB write to be throttled at online_count=1 (T=10s), got %v", refreshed.OnlineCount)
	}

	// T=31s (past 30s throttle!): next report flushes online_count=2 and new last_online_at to DB.
	clock = clock.Add(21 * time.Second)
	if _, err := svc.ReportNodeAlive(ctx, 20, map[int64][]string{
		userWithLimit.ID: {"198.51.100.7:9999", "[2001:db8::1]:443"},
	}); err != nil {
		t.Fatalf("report node 20 at T=31s: %v", err)
	}
	if err := db.First(&refreshed, userWithLimit.ID).Error; err != nil {
		t.Fatalf("reload alice at T=31s: %v", err)
	}
	if refreshed.OnlineCount == nil || *refreshed.OnlineCount != 2 {
		t.Fatalf("expected DB online_count=2 after 30s throttle, got %v", refreshed.OnlineCount)
	}
	if refreshed.LastOnlineAt == nil || refreshed.LastOnlineAt.Unix() != clock.Unix() {
		t.Fatalf("expected updated DB last_online_at=%d, got %v", clock.Unix(), refreshed.LastOnlineAt)
	}

	// Verify CleanupStaleOnlineStatus after >10m idle
	clock = clock.Add(15 * time.Minute)
	cleaned, err := svc.CleanupStaleOnlineStatus(ctx, 10*time.Minute)
	if err != nil || cleaned == 0 {
		t.Fatalf("expected stale online cleanup to update rows, got cleaned=%d err=%v", cleaned, err)
	}
	if err := db.First(&refreshed, userWithLimit.ID).Error; err != nil {
		t.Fatalf("reload alice after cleanup: %v", err)
	}
	if refreshed.OnlineCount == nil || *refreshed.OnlineCount != 0 {
		t.Fatalf("expected online_count=0 after stale cleanup, got %v", refreshed.OnlineCount)
	}
}

func TestServerAndMachineServicesCRUDAndNotifications(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := cache.NewMemoryStore("test:")
	defer func() { _ = store.Close() }()
	rec := &recordingNotifier{}

	srvSvc := NewServerService(db, store, nil, rec)
	machSvc := NewMachineService(db, store, rec)

	// Group CRUD
	grp, err := srvSvc.SaveGroup(ctx, 0, "VIP")
	if err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}

	// Machine CRUD & Token rotation
	machine, err := machSvc.CreateMachine(ctx, "edge-host-01", nil, true)
	if err != nil || len(machine.Token) != 64 {
		t.Fatalf("CreateMachine: err=%v tokenLen=%d", err, len(machine.Token))
	}
	oldTok := machine.Token
	newTok, err := machSvc.RotateToken(ctx, machine.ID)
	if err != nil || newTok == oldTok || len(newTok) != 64 {
		t.Fatalf("RotateToken failed: err=%v", err)
	}
	installInfo, err := machSvc.GenerateInstallCommand(ctx, machine.ID, "https://panel.example.net", "/edge")
	if err != nil || !strings.Contains(installInfo.WSURL, "wss://panel.example.net/edge/stream") {
		t.Fatalf("unexpected install info: %+v err=%v", installInfo, err)
	}

	// Route CRUD + hidden node notification (fixing upstream show=0 omission!)
	route, err := srvSvc.SaveRoute(ctx, &model.ServerRoute{
		Remarks: "direct cn",
		Match:   model.StringSlice{"cn"},
		Action:  "direct",
	})
	if err != nil {
		t.Fatalf("SaveRoute: %v", err)
	}

	// Create hidden node referencing route & group
	node, err := srvSvc.CreateNode(ctx, &model.Server{
		Type:       model.ProtocolVLESS,
		Name:       "Hidden-VLESS",
		Host:       "hidden.example.net",
		Port:       "443",
		ServerPort: 443,
		GroupIDs:   model.StringIDSlice{"1"},
		RouteIDs:   model.Int64Slice{route.ID},
		MachineID:  &machine.ID,
		Show:       false,
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}

	// Deleting group in use MUST fail
	if err := srvSvc.DeleteGroup(ctx, grp.ID); err != ErrGroupInUse {
		t.Fatalf("expected ErrGroupInUse, got %v", err)
	}

	// Updating route MUST notify hidden (show=false) node!
	route.Remarks = "direct cn updated"
	if _, err := srvSvc.SaveRoute(ctx, route); err != nil {
		t.Fatalf("update SaveRoute: %v", err)
	}
	rec.mu.Lock()
	cfgNotified := len(rec.serverCfgs) > 0 && rec.serverCfgs[len(rec.serverCfgs)-1] == node.ID
	rec.mu.Unlock()
	if !cfgNotified {
		t.Fatalf("expected hidden node %d to receive config notification on route update", node.ID)
	}

	// Machine status ingestion & 24h load history pruning
	oldHist := &model.ServerMachineLoadHistory{
		MachineID:  machine.ID,
		CPU:        10,
		RecordedAt: time.Now().Add(-30 * time.Hour).Unix(),
	}
	if err := db.Create(oldHist).Error; err != nil {
		t.Fatalf("seed old history: %v", err)
	}
	if err := machSvc.ReportStatus(ctx, machine.ID, model.MachineLoadStatus{
		CPU:  42.5,
		Mem:  model.MachineMetricPair{Total: 1000, Used: 500},
		Disk: model.MachineMetricPair{Total: 2000, Used: 800},
	}); err != nil {
		t.Fatalf("ReportStatus: %v", err)
	}
	hist, err := machSvc.GetLoadHistory(ctx, machine.ID, "24h")
	if err != nil || len(hist) != 1 || hist[0].CPU != 42.5 {
		t.Fatalf("expected 1 fresh history row (old >24h pruned), got %+v err=%v", hist, err)
	}

	// BatchDeleteNodes MUST notify bound machine!
	rec.mu.Lock()
	beforeMach := len(rec.machineNodes)
	rec.mu.Unlock()
	if err := srvSvc.BatchDeleteNodes(ctx, []int64{node.ID}); err != nil {
		t.Fatalf("BatchDeleteNodes: %v", err)
	}
	rec.mu.Lock()
	afterMach := len(rec.machineNodes)
	rec.mu.Unlock()
	if afterMach <= beforeMach {
		t.Fatalf("expected BatchDeleteNodes to trigger NotifyMachineNodes")
	}
}

type staticSettings map[string]int

func (s staticSettings) GetString(_ context.Context, _, def string) string { return def }
func (s staticSettings) GetInt(_ context.Context, key string, def int) int {
	if v, ok := s[key]; ok {
		return v
	}
	return def
}
func (s staticSettings) GetInt64(_ context.Context, _ string, def int64) int64     { return def }
func (s staticSettings) GetFloat64(_ context.Context, _ string, def float64) float64 { return def }
func (s staticSettings) GetBool(_ context.Context, _ string, def bool) bool        { return def }
func (s staticSettings) GetJSON(_ context.Context, _ string, _ any) bool           { return false }

func TestNodeOnlineStatusIdleParentDynamicWindowAndHostBinding(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := cache.NewMemoryStore("test:")
	defer func() { _ = store.Close() }()

	// Custom slow pull interval (180s) -> freshWindow = max(300, 180*3+60) = 600s!
	settings := staticSettings{"server_pull_interval": 180}
	srvSvc := NewServerService(db, store, settings, nil)
	machSvc := NewMachineService(db, store, nil)
	machSvc.SetServerService(srvSvc)

	clock := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	srvSvc.SetClock(func() time.Time { return clock })

	host, err := machSvc.CreateMachine(ctx, "tokyo-vps-01", nil, true)
	if err != nil {
		t.Fatalf("CreateMachine: %v", err)
	}

	parent, err := srvSvc.CreateNode(ctx, &model.Server{
		Type:       model.ProtocolHysteria,
		Name:       "Parent-Hy2",
		Host:       "hy2.example.com",
		Port:       "8443",
		ServerPort: 8443,
		GroupIDs:   model.StringIDSlice{"1"},
		MachineID:  &host.ID,
		Show:       true,
	})
	if err != nil {
		t.Fatalf("CreateNode parent: %v", err)
	}

	child, err := srvSvc.CreateNode(ctx, &model.Server{
		Type:       model.ProtocolHysteria,
		Name:       "Child-Relay-Hy2",
		Host:       "relay.example.com",
		Port:       "9443",
		ServerPort: 9443,
		ParentID:   &parent.ID,
		GroupIDs:   model.StringIDSlice{"1"},
		Show:       true,
	})
	if err != nil {
		t.Fatalf("CreateNode child: %v", err)
	}

	// 1. Freshly created nodes without heartbeat -> OFFLINE (status=0, is_online=false).
	stInit := srvSvc.GetNodeStatusForServer(ctx, parent)
	if stInit.IsOnline || stInit.Status != NodeStatusOffline {
		t.Fatalf("expected initial parent offline, got %+v", stInit)
	}
	stChildInit := srvSvc.GetNodeStatusForServer(ctx, child)
	if stChildInit.IsOnline || stChildInit.Status != NodeStatusOffline {
		t.Fatalf("expected initial child offline, got %+v", stChildInit)
	}

	// 2. Idle V2bX node calls ONLY TouchNode + RecordNodeStatus (ZERO RecordNodePush!) -> ONLINE (status=1)!
	srvSvc.RecordNodeStatus(ctx, parent.ID, map[string]any{"cpu": 12.5}, nil, "yabox_edge_http")
	stParent := srvSvc.GetNodeStatusForServer(ctx, parent)
	if !stParent.IsOnline || stParent.Status != NodeStatusOnline || stParent.LastPushAt != 0 {
		t.Fatalf("expected idle parent ONLINE (status=1, is_online=true, last_push_at=0), got %+v", stParent)
	}

	// 3. Child node with parent_id automatically inherits ONLINE status!
	stChild := srvSvc.GetNodeStatusForServer(ctx, child)
	if !stChild.IsOnline || stChild.Status != NodeStatusOnline || stChild.LastCheckAt != stParent.LastCheckAt {
		t.Fatalf("expected child node to inherit parent ONLINE status, got %+v", stChild)
	}
	// Also verify GetNodeStatus(ctx, child.ID) (ID-only lookup) inherits parent status.
	stChildByID := srvSvc.GetNodeStatus(ctx, child.ID)
	if !stChildByID.IsOnline || stChildByID.Status != NodeStatusOnline {
		t.Fatalf("expected GetNodeStatus(child.ID) to inherit ONLINE status, got %+v", stChildByID)
	}

	// 4. Bound Host Machine shows ONLINE even without direct /host/status calls!
	machines, err := machSvc.ListMachines(ctx)
	if err != nil || len(machines) != 1 {
		t.Fatalf("ListMachines: err=%v len=%d", err, len(machines))
	}
	if !machines[0].IsOnline || machines[0].LastSeenAt == nil || *machines[0].LastSeenAt != stParent.LastCheckAt {
		t.Fatalf("expected host with online bound V2bX node to be ONLINE, got %+v", machines[0])
	}

	// 5. Explicit unhealthy status payload -> ABNORMAL (status=2, is_online=false).
	srvSvc.RecordNodeStatus(ctx, parent.ID, map[string]any{"cpu": 99.0, "kernel_status": false}, nil, "yabox_edge_http")
	stAbn := srvSvc.GetNodeStatusForServer(ctx, parent)
	if stAbn.IsOnline || stAbn.Status != NodeStatusAbnormal {
		t.Fatalf("expected abnormal status=2 on kernel_status=false, got %+v", stAbn)
	}
	// Recover to healthy status -> ONLINE (status=1, is_online=true).
	srvSvc.RecordNodeStatus(ctx, parent.ID, map[string]any{"cpu": 15.0, "kernel_status": true}, nil, "yabox_edge_http")
	stRec := srvSvc.GetNodeStatusForServer(ctx, parent)
	if !stRec.IsOnline || stRec.Status != NodeStatusOnline {
		t.Fatalf("expected recovered parent ONLINE, got %+v", stRec)
	}

	// 6. Still online at +500s (inside dynamic 600s freshWindow for pull_interval=180s).
	clock = clock.Add(500 * time.Second)
	stWithin := srvSvc.GetNodeStatusForServer(ctx, parent)
	if !stWithin.IsOnline || stWithin.Status != NodeStatusOnline {
		t.Fatalf("expected parent still ONLINE at +500s (<600s freshWindow), got %+v", stWithin)
	}

	// 7. Advance past dynamic 600s freshWindow (+601s total) -> both parent and child transition to OFFLINE!
	clock = clock.Add(101 * time.Second)
	stExpParent := srvSvc.GetNodeStatusForServer(ctx, parent)
	stExpChild := srvSvc.GetNodeStatusForServer(ctx, child)
	if stExpParent.IsOnline || stExpParent.Status != NodeStatusOffline {
		t.Fatalf("expected parent OFFLINE after freshWindow expiry, got %+v", stExpParent)
	}
	if stExpChild.IsOnline || stExpChild.Status != NodeStatusOffline {
		t.Fatalf("expected child OFFLINE after parent freshWindow expiry, got %+v", stExpChild)
	}
}
