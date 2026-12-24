package nodesvc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
)

const (
	machineOnlineThreshold = 300 // seconds since last_seen_at (matches 5-min heartbeat window)
	machineHistoryMaxAge   = 24 * time.Hour
)

var (
	ErrMachineNotFound = errors.New("host machine not found")
)

// MachineService manages VPS ServerMachine fleet CRUD, token rotation,
// install script/config generation, node binding, and 24h load history tracking.
type MachineService struct {
	db        *gorm.DB
	store     cache.Store
	sync      NodeSyncNotifier
	serverSvc *ServerService
}

// NewMachineService creates a MachineService.
func NewMachineService(db *gorm.DB, store cache.Store, sync NodeSyncNotifier) *MachineService {
	return &MachineService{
		db:    db,
		store: store,
		sync:  sync,
	}
}

// SetNotifier wires the NodeSyncNotifier after construction.
func (s *MachineService) SetNotifier(sync NodeSyncNotifier) {
	s.sync = sync
}

// SetServerService wires ServerService so ListMachines can detect live bound V2bX nodes.
func (s *MachineService) SetServerService(srv *ServerService) {
	s.serverSvc = srv
}

// ListMachines returns all host machines with bound node counts and online indicators.
func (s *MachineService) ListMachines(ctx context.Context) ([]MachineSummary, error) {
	var machines []model.ServerMachine
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&machines).Error; err != nil {
		return nil, err
	}

	type boundRow struct {
		ID        int64
		MachineID int64
	}
	var boundRows []boundRow
	_ = s.db.WithContext(ctx).
		Model(&model.Server{}).
		Select("id, machine_id").
		Where("machine_id IS NOT NULL").
		Scan(&boundRows).Error
	boundMap := make(map[int64][]int64)
	for _, r := range boundRows {
		boundMap[r.MachineID] = append(boundMap[r.MachineID], r.ID)
	}

	cc, hasCC := s.sync.(NodeConnectionChecker)
	now := time.Now().Unix()
	out := make([]MachineSummary, len(machines))
	for i, m := range machines {
		boundIDs := boundMap[m.ID]
		lastSeen := m.LastSeenAt
		online := m.IsActive && lastSeen != nil && (now-*lastSeen) <= machineOnlineThreshold

		if m.IsActive && hasCC && cc.IsMachineConnected(m.ID) {
			online = true
			if lastSeen == nil || now > *lastSeen {
				ts := now
				lastSeen = &ts
			}
		}

		// Stock V2bX nodes bound to a host machine poll with server_token (without machine_id),
		// so treat an active host machine as online whenever any of its bound nodes is online.
		if m.IsActive && len(boundIDs) > 0 {
			for _, nid := range boundIDs {
				nodeOnline, nodeHeartbeat := s.boundNodeLiveStatus(ctx, nid, now)
				if nodeOnline {
					online = true
				}
				if nodeHeartbeat > 0 && (lastSeen == nil || nodeHeartbeat > *lastSeen) {
					ts := nodeHeartbeat
					lastSeen = &ts
				}
			}
		}

		mCopy := m
		mCopy.LastSeenAt = lastSeen
		out[i] = MachineSummary{
			ServerMachine: mCopy,
			NodesCount:    int64(len(boundIDs)),
			IsOnline:      online,
		}
	}
	return out, nil
}

func (s *MachineService) boundNodeLiveStatus(ctx context.Context, nodeID, now int64) (bool, int64) {
	if s.serverSvc != nil {
		st := s.serverSvc.GetNodeStatus(ctx, nodeID)
		return st.IsOnline, st.LastCheckAt
	}
	if s.store == nil || nodeID <= 0 {
		return false, 0
	}
	var latest int64
	for _, key := range []string{
		KeyServerLastCheckAt(nodeID),
		KeyServerLastPushAt(nodeID),
		KeyServerLastStatusAt(nodeID),
	} {
		if v, ok, _ := s.store.Get(ctx, key); ok {
			if ts, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && ts > latest {
				latest = ts
			}
		}
	}
	if v, ok, _ := s.store.Get(ctx, KeyNodeWSAlive(nodeID)); ok {
		ts, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if ts == 0 || now-ts <= machineOnlineThreshold {
			if ts > latest {
				latest = ts
			}
			return true, latest
		}
	}
	return latest > 0 && now-latest <= machineOnlineThreshold, latest
}

// GetMachine returns a single ServerMachine by ID.
func (s *MachineService) GetMachine(ctx context.Context, id int64) (*model.ServerMachine, error) {
	var m model.ServerMachine
	if err := s.db.WithContext(ctx).First(&m, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMachineNotFound
		}
		return nil, err
	}
	return &m, nil
}

// CreateMachine creates a new host machine with a freshly generated 64-char hex token.
func (s *MachineService) CreateMachine(ctx context.Context, name string, notes *string, isActive bool) (*model.ServerMachine, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("machine name is required")
	}
	tok, err := crypto.RandomHex(32)
	if err != nil {
		return nil, fmt.Errorf("generate machine token: %w", err)
	}
	m := &model.ServerMachine{
		Name:     trimmed,
		Token:    tok,
		Notes:    notes,
		IsActive: isActive,
	}
	if err := s.db.WithContext(ctx).Create(m).Error; err != nil {
		return nil, err
	}
	return m, nil
}

// UpdateMachine modifies machine metadata and activation state.
func (s *MachineService) UpdateMachine(ctx context.Context, id int64, name string, notes *string, isActive *bool) (*model.ServerMachine, error) {
	m, err := s.GetMachine(ctx, id)
	if err != nil {
		return nil, err
	}
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		m.Name = trimmed
	}
	if notes != nil {
		m.Notes = notes
	}
	if isActive != nil {
		m.IsActive = *isActive
	}
	if err := s.db.WithContext(ctx).Save(m).Error; err != nil {
		return nil, err
	}
	return m, nil
}

// DeleteMachine unbinds all nodes attached to the machine and deletes the machine + its load history.
func (s *MachineService) DeleteMachine(ctx context.Context, id int64) error {
	if _, err := s.GetMachine(ctx, id); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Server{}).Where("machine_id = ?", id).UpdateColumn("machine_id", nil).Error; err != nil {
			return err
		}
		if err := tx.Where("machine_id = ?", id).Delete(&model.ServerMachineLoadHistory{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.ServerMachine{}, id).Error
	})
}

// GetMachineToken returns the secret token for a machine (for gated operator reveal).
func (s *MachineService) GetMachineToken(ctx context.Context, id int64) (string, error) {
	m, err := s.GetMachine(ctx, id)
	if err != nil {
		return "", err
	}
	return m.Token, nil
}

// RotateToken replaces a machine's token with a new 64-char random hex secret.
func (s *MachineService) RotateToken(ctx context.Context, id int64) (string, error) {
	m, err := s.GetMachine(ctx, id)
	if err != nil {
		return "", err
	}
	newToken, err := crypto.RandomHex(32)
	if err != nil {
		return "", fmt.Errorf("rotate machine token: %w", err)
	}
	m.Token = newToken
	if err := s.db.WithContext(ctx).Model(&model.ServerMachine{}).Where("id = ?", id).Updates(map[string]any{
		"token":      newToken,
		"updated_at": model.NowFlexibleTimePtr(),
	}).Error; err != nil {
		return "", err
	}
	return newToken, nil
}

// GenerateInstallCommand builds a neutral agent deployment config & install snippet for machine id.
func (s *MachineService) GenerateInstallCommand(ctx context.Context, id int64, panelURL, nodePrefix string) (*MachineInstallInfo, error) {
	m, err := s.GetMachine(ctx, id)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(panelURL), "/")
	if base == "" {
		base = "https://panel.example.com"
	}
	pfx := strings.TrimRight(strings.TrimSpace(nodePrefix), "/")
	if pfx == "" {
		pfx = "/edge"
	}
	if !strings.HasPrefix(pfx, "/") {
		pfx = "/" + pfx
	}

	endpointURL := base + pfx
	wsBase := strings.Replace(base, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	wsURL := wsBase + pfx + "/stream"

	agentYAML := fmt.Sprintf(`panel:
  endpoint: %q
  ws_url: %q
  machine_id: %d
  token: %q
  heartbeat_sec: 30
`, endpointURL, wsURL, m.ID, m.Token)

	installCmd := fmt.Sprintf(
		"EDGE_ENDPOINT=%q EDGE_WS=%q EDGE_MACHINE_ID=%d EDGE_TOKEN=%q /usr/local/bin/edge-agent --config /etc/edge-agent/config.yaml",
		endpointURL, wsURL, m.ID, m.Token,
	)

	return &MachineInstallInfo{
		MachineID:      m.ID,
		EndpointURL:    endpointURL,
		WSURL:          wsURL,
		InstallCommand: installCmd,
		AgentConfig:    agentYAML,
	}, nil
}

// ListMachineNodes returns all enabled nodes bound to machineID ordered by sort/id.
func (s *MachineService) ListMachineNodes(ctx context.Context, machineID int64, onlyEnabled bool) ([]model.Server, error) {
	q := s.db.WithContext(ctx).Where("machine_id = ?", machineID)
	if onlyEnabled {
		q = q.Where("(enabled IS NULL OR enabled = ?)", true)
	}
	var nodes []model.Server
	if err := q.Order("sort ASC, id ASC").Find(&nodes).Error; err != nil {
		return nil, err
	}
	return nodes, nil
}

// BindNodes attaches nodeIDs to machineID and notifies the machine over WebSocket.
func (s *MachineService) BindNodes(ctx context.Context, machineID int64, nodeIDs []int64) error {
	if _, err := s.GetMachine(ctx, machineID); err != nil {
		return err
	}
	if len(nodeIDs) == 0 {
		return nil
	}

	// Track previous machines so they are also notified if a node moved between hosts.
	var prev []model.Server
	_ = s.db.WithContext(ctx).Select("id, machine_id").Where("id IN ?", nodeIDs).Find(&prev).Error

	if err := s.db.WithContext(ctx).
		Model(&model.Server{}).
		Where("id IN ?", nodeIDs).
		Updates(map[string]any{
			"machine_id": machineID,
			"updated_at": model.NowFlexibleTimePtr(),
		}).Error; err != nil {
		return err
	}

	if s.sync != nil {
		notified := map[int64]struct{}{machineID: {}}
		s.sync.NotifyMachineNodes(ctx, machineID)
		for _, srv := range prev {
			if srv.MachineID != nil && *srv.MachineID > 0 {
				if _, done := notified[*srv.MachineID]; !done {
					notified[*srv.MachineID] = struct{}{}
					s.sync.NotifyMachineNodes(ctx, *srv.MachineID)
				}
			}
		}
	}
	return nil
}

// UnbindNodes detaches nodeIDs currently bound to machineID and notifies the machine.
func (s *MachineService) UnbindNodes(ctx context.Context, machineID int64, nodeIDs []int64) error {
	if _, err := s.GetMachine(ctx, machineID); err != nil {
		return err
	}
	if len(nodeIDs) == 0 {
		return nil
	}
	if err := s.db.WithContext(ctx).
		Model(&model.Server{}).
		Where("machine_id = ? AND id IN ?", machineID, nodeIDs).
		Updates(map[string]any{
			"machine_id": nil,
			"updated_at": model.NowFlexibleTimePtr(),
		}).Error; err != nil {
		return err
	}
	if s.sync != nil {
		s.sync.NotifyMachineNodes(ctx, machineID)
	}
	return nil
}

// ReportStatus ingests a machine load snapshot, updates v2_server_machine.load_status & last_seen_at,
// appends a v2_server_machine_load_history row, and prunes history older than 24 hours.
func (s *MachineService) ReportStatus(ctx context.Context, machineID int64, status model.MachineLoadStatus) error {
	now := time.Now().Unix()
	if status.UpdatedAt <= 0 {
		status.UpdatedAt = now
	}

	hist := model.ServerMachineLoadHistory{
		MachineID:  machineID,
		CPU:        status.CPU,
		MemTotal:   status.Mem.Total,
		MemUsed:    status.Mem.Used,
		DiskTotal:  status.Disk.Total,
		DiskUsed:   status.Disk.Used,
		RecordedAt: now,
	}
	if status.Net != nil {
		inSpd := status.Net.InSpeed
		outSpd := status.Net.OutSpeed
		hist.NetInSpeed = &inSpd
		hist.NetOutSpeed = &outSpd
	}

	cutoff := now - int64(machineHistoryMaxAge.Seconds())

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ServerMachine{}).Where("id = ?", machineID).Updates(map[string]any{
			"load_status":  status,
			"last_seen_at": now,
			"updated_at":   model.NowFlexibleTimePtr(),
		}).Error; err != nil {
			return err
		}
		if err := tx.Create(&hist).Error; err != nil {
			return err
		}
		return tx.Where("machine_id = ? AND recorded_at < ?", machineID, cutoff).
			Delete(&model.ServerMachineLoadHistory{}).Error
	})
}

// GetLoadHistory fetches machine load history samples for rangeStr ("1h", "6h", "24h").
func (s *MachineService) GetLoadHistory(ctx context.Context, machineID int64, rangeStr string) ([]model.ServerMachineLoadHistory, error) {
	dur := 24 * time.Hour
	switch strings.ToLower(strings.TrimSpace(rangeStr)) {
	case "1h":
		dur = time.Hour
	case "6h":
		dur = 6 * time.Hour
	case "24h", "":
		dur = 24 * time.Hour
	}
	since := time.Now().Add(-dur).Unix()
	var rows []model.ServerMachineLoadHistory
	if err := s.db.WithContext(ctx).
		Where("machine_id = ? AND recorded_at >= ?", machineID, since).
		Order("recorded_at ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// PruneOldLoadHistory removes all machine load history samples older than maxAge.
func (s *MachineService) PruneOldLoadHistory(ctx context.Context, maxAge time.Duration) (int64, error) {
	if maxAge <= 0 {
		maxAge = machineHistoryMaxAge
	}
	cutoff := time.Now().Add(-maxAge).Unix()
	res := s.db.WithContext(ctx).
		Where("recorded_at < ?", cutoff).
		Delete(&model.ServerMachineLoadHistory{})
	return res.RowsAffected, res.Error
}
