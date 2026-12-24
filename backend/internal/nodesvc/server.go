package nodesvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/internal/protocol"
	"yabox/pkg/cache"
)

const (
	serverStatusCacheTTL  = time.Hour
	serverOnlineThreshold = 300 // seconds since last check to treat node as online
)

var (
	ErrInvalidProtocol = errors.New("unsupported proxy protocol type")
	ErrNodeNotFound    = errors.New("node not found")
	ErrGroupInUse      = errors.New("server group is still referenced by users, plans, or nodes")
	ErrGroupNotFound   = errors.New("server group not found")
	ErrRouteNotFound   = errors.New("server route not found")
	ErrInvalidAction   = errors.New("invalid route action (expected block, direct, dns, or proxy)")
)

// ServerService manages 11-protocol Nodes, ServerGroups, ServerRoutes, runtime roster/profile building,
// ETag computation, and cached live node status.
type ServerService struct {
	db       *gorm.DB
	store    cache.Store
	settings SettingReader
	sync     NodeSyncNotifier
	nowFn    func() time.Time
}

// NewServerService constructs a ServerService.
func NewServerService(db *gorm.DB, store cache.Store, settings SettingReader, sync NodeSyncNotifier) *ServerService {
	return &ServerService{
		db:       db,
		store:    store,
		settings: settings,
		sync:     sync,
		nowFn:    time.Now,
	}
}

// SetClock overrides the time source (intended for deterministic unit tests).
func (s *ServerService) SetClock(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

func (s *ServerService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *ServerService) onlineFreshWindow(ctx context.Context) int64 {
	window := int64(serverOnlineThreshold)
	if s.settings != nil {
		pullInterval := s.settings.GetInt(ctx, "server_pull_interval", 60)
		if pullInterval > 0 {
			if dyn := int64(pullInterval)*3 + 60; dyn > window {
				window = dyn
			}
		}
	}
	return window
}

func (s *ServerService) statusCacheTTL(ctx context.Context) time.Duration {
	ttl := serverStatusCacheTTL
	minTTL := time.Duration(s.onlineFreshWindow(ctx))*time.Second + 10*time.Minute
	if minTTL > ttl {
		ttl = minTTL
	}
	return ttl
}

// SetNotifier wires the NodeSyncNotifier after construction if needed to break initialization cycles.
func (s *ServerService) SetNotifier(sync NodeSyncNotifier) {
	s.sync = sync
}

// ListNodes returns all nodes matching filter hydrated with live cached status telemetry.
func (s *ServerService) ListNodes(ctx context.Context, filter NodeFilter) ([]ServerWithStatus, error) {
	q := s.db.WithContext(ctx).Model(&model.Server{})
	if strings.TrimSpace(filter.Type) != "" {
		q = q.Where("type = ?", model.NormalizeServerType(filter.Type))
	}
	if filter.MachineID != nil {
		q = q.Where("machine_id = ?", *filter.MachineID)
	}
	if filter.GroupID != nil {
		cond, args := database.JSONContainsString(s.db, "group_ids", strconv.FormatInt(*filter.GroupID, 10))
		q = q.Where(cond, args...)
	}
	if strings.TrimSpace(filter.Query) != "" {
		pattern := "%" + strings.TrimSpace(filter.Query) + "%"
		condName, argsName := database.CaseInsensitiveLike(s.db, "name", pattern)
		condHost, argsHost := database.CaseInsensitiveLike(s.db, "host", pattern)
		args := append(argsName, argsHost...)
		q = q.Where("("+condName+" OR "+condHost+")", args...)
	}

	var rows []model.Server
	if err := q.Order("sort ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}

	out := make([]ServerWithStatus, len(rows))
	for i := range rows {
		st := s.GetNodeStatusForServer(ctx, &rows[i])
		out[i] = ServerWithStatus{
			Server:       rows[i],
			Status:       st.Status,
			IsOnline:     st.IsOnline,
			OnlineCount:  st.OnlineCount,
			LastCheckAt:  st.LastCheckAt,
			LastPushAt:   st.LastPushAt,
			LastStatusAt: st.LastStatusAt,
			SyncChannel:  st.SyncChannel,
			Load:         st.Load,
			Metrics:      st.Metrics,
		}
	}
	return out, nil
}

// GetServer retrieves a single node by numeric ID.
func (s *ServerService) GetServer(ctx context.Context, id int64) (*model.Server, error) {
	var srv model.Server
	if err := s.db.WithContext(ctx).First(&srv, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNodeNotFound
		}
		return nil, err
	}
	return &srv, nil
}

// GetServerByCodeOrID resolves a node preferring legacy `code` match over numeric `id` (V2Board compat).
func (s *ServerService) GetServerByCodeOrID(ctx context.Context, idOrCode, nodeType string) (*model.Server, error) {
	normType := ""
	if trimmed := strings.TrimSpace(nodeType); trimmed != "" && !strings.EqualFold(trimmed, "v2node") {
		normType = model.NormalizeServerType(trimmed)
	}

	// Prefer code match first for migrated V2Board node IDs.
	var byCodeRows []model.Server
	if err := s.db.WithContext(ctx).Where("code = ?", idOrCode).Find(&byCodeRows).Error; err == nil {
		for i := range byCodeRows {
			if normType == "" || model.NormalizeServerType(byCodeRows[i].Type) == normType {
				return &byCodeRows[i], nil
			}
		}
	}

	if id, err := strconv.ParseInt(strings.TrimSpace(idOrCode), 10, 64); err == nil && id > 0 {
		var byID model.Server
		if err := s.db.WithContext(ctx).First(&byID, id).Error; err == nil {
			if normType == "" || model.NormalizeServerType(byID.Type) == normType {
				return &byID, nil
			}
		}
	}
	return nil, ErrNodeNotFound
}

// CreateNode creates a new proxy node across any of the 11 protocols and notifies bound machines.
func (s *ServerService) CreateNode(ctx context.Context, srv *model.Server) (*model.Server, error) {
	if srv == nil {
		return nil, errors.New("server payload is nil")
	}
	if !model.IsValidServerType(srv.Type) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidProtocol, srv.Type)
	}
	srv.Type = model.NormalizeServerType(srv.Type)
	if srv.Enabled == nil {
		t := true
		srv.Enabled = &t
	}
	if srv.Rate <= 0 {
		srv.Rate = 1.0
	}
	if strings.TrimSpace(srv.Port) == "" && srv.ServerPort > 0 {
		srv.Port = strconv.Itoa(srv.ServerPort)
	}
	if srv.ServerPort <= 0 && srv.Port != "" {
		spec := protocol.ParsePortSpec(srv.Port, 0)
		srv.ServerPort = spec.Primary
	}

	if err := s.db.WithContext(ctx).Create(srv).Error; err != nil {
		return nil, err
	}
	if s.sync != nil && srv.MachineID != nil && *srv.MachineID > 0 {
		s.sync.NotifyMachineNodes(ctx, *srv.MachineID)
	}
	return srv, nil
}

// UpdateNode replaces mutable node configuration and fires config / user / machine WS notifications.
func (s *ServerService) UpdateNode(ctx context.Context, id int64, incoming *model.Server) (*model.Server, error) {
	existing, err := s.GetServer(ctx, id)
	if err != nil {
		return nil, err
	}
	if !model.IsValidServerType(incoming.Type) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidProtocol, incoming.Type)
	}

	oldMachineID := existing.MachineID
	oldGroups := strings.Join(existing.GroupIDs, ",")

	incoming.ID = existing.ID
	incoming.Type = model.NormalizeServerType(incoming.Type)
	// Preserve original CreatedAt for SS2022 server_key continuity!
	incoming.CreatedAt = existing.CreatedAt
	if incoming.Enabled == nil {
		incoming.Enabled = existing.Enabled
	}

	if err := s.db.WithContext(ctx).Save(incoming).Error; err != nil {
		return nil, err
	}

	if s.sync != nil {
		s.sync.NotifyServerConfig(ctx, incoming.ID)
		if strings.Join(incoming.GroupIDs, ",") != oldGroups {
			s.sync.NotifyServerFullSync(ctx, incoming.ID)
		}
		notifyMachineChange(ctx, s.sync, oldMachineID, incoming.MachineID)
	}
	return incoming, nil
}

// PatchNode applies partial toggles (show, enabled, machine_id) and notifies affected nodes/machines.
func (s *ServerService) PatchNode(ctx context.Context, id int64, patch NodePatch) (*model.Server, error) {
	srv, err := s.GetServer(ctx, id)
	if err != nil {
		return nil, err
	}
	oldMachineID := srv.MachineID
	updates := map[string]any{}

	if patch.Show != nil {
		updates["show"] = *patch.Show
		srv.Show = *patch.Show
	}
	if patch.Enabled != nil {
		updates["enabled"] = *patch.Enabled
		srv.Enabled = patch.Enabled
	}
	if patch.ClearHost {
		updates["machine_id"] = nil
		srv.MachineID = nil
	} else if patch.MachineID != nil {
		updates["machine_id"] = *patch.MachineID
		srv.MachineID = patch.MachineID
	}

	if len(updates) > 0 {
		updates["updated_at"] = model.NowFlexibleTimePtr()
		if err := s.db.WithContext(ctx).Model(&model.Server{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return nil, err
		}
	}

	if s.sync != nil {
		s.sync.NotifyServerConfig(ctx, id)
		notifyMachineChange(ctx, s.sync, oldMachineID, srv.MachineID)
		if patch.Enabled != nil && srv.MachineID != nil && *srv.MachineID > 0 {
			s.sync.NotifyMachineNodes(ctx, *srv.MachineID)
		}
	}
	return srv, nil
}

// CopyNode duplicates an existing node with Show=false and cleared Code.
func (s *ServerService) CopyNode(ctx context.Context, id int64) (*model.Server, error) {
	orig, err := s.GetServer(ctx, id)
	if err != nil {
		return nil, err
	}
	cp := *orig
	cp.ID = 0
	cp.Code = nil
	cp.Show = false
	cp.Name = orig.Name + " (Copy)"
	cp.U = 0
	cp.D = 0
	cp.CreatedAt = nil
	cp.UpdatedAt = nil

	if err := s.db.WithContext(ctx).Create(&cp).Error; err != nil {
		return nil, err
	}
	if s.sync != nil && cp.MachineID != nil && *cp.MachineID > 0 {
		s.sync.NotifyMachineNodes(ctx, *cp.MachineID)
	}
	return &cp, nil
}

// DeleteNode deletes a node and notifies its bound machine if any.
func (s *ServerService) DeleteNode(ctx context.Context, id int64) error {
	srv, err := s.GetServer(ctx, id)
	if err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Delete(&model.Server{}, id).Error; err != nil {
		return err
	}
	s.invalidateNodeCache(ctx, id)
	if s.sync != nil && srv.MachineID != nil && *srv.MachineID > 0 {
		s.sync.NotifyMachineNodes(ctx, *srv.MachineID)
	}
	return nil
}

// ReorderNodes sets explicit sort order matching ids inside a transaction.
func (s *ServerService) ReorderNodes(ctx context.Context, ids []int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for idx, id := range ids {
			if err := tx.Model(&model.Server{}).Where("id = ?", id).UpdateColumn("sort", idx+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// BatchUpdateNodes toggles show and/or enabled across ids and notifies affected machines.
func (s *ServerService) BatchUpdateNodes(ctx context.Context, ids []int64, show *bool, enabled *bool) error {
	if len(ids) == 0 {
		return nil
	}
	updates := map[string]any{}
	if show != nil {
		updates["show"] = *show
	}
	if enabled != nil {
		updates["enabled"] = *enabled
	}
	if len(updates) == 0 {
		return nil
	}
	updates["updated_at"] = model.NowFlexibleTimePtr()

	var affected []model.Server
	_ = s.db.WithContext(ctx).Select("id, machine_id").Where("id IN ?", ids).Find(&affected).Error

	if err := s.db.WithContext(ctx).Model(&model.Server{}).Where("id IN ?", ids).Updates(updates).Error; err != nil {
		return err
	}

	if s.sync != nil {
		machines := map[int64]struct{}{}
		for _, n := range affected {
			s.sync.NotifyServerConfig(ctx, n.ID)
			if n.MachineID != nil && *n.MachineID > 0 {
				machines[*n.MachineID] = struct{}{}
			}
		}
		for mid := range machines {
			s.sync.NotifyMachineNodes(ctx, mid)
		}
	}
	return nil
}

// BatchDeleteNodes deletes nodes in bulk AND triggers NotifyMachineNodes for all affected machines
// (fixing upstream omission where batchDelete skipped machine sync!).
func (s *ServerService) BatchDeleteNodes(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var affected []model.Server
	if err := s.db.WithContext(ctx).Select("id, machine_id").Where("id IN ?", ids).Find(&affected).Error; err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.Server{}).Error; err != nil {
		return err
	}

	machines := map[int64]struct{}{}
	for _, n := range affected {
		s.invalidateNodeCache(ctx, n.ID)
		if n.MachineID != nil && *n.MachineID > 0 {
			machines[*n.MachineID] = struct{}{}
		}
	}
	if s.sync != nil {
		for mid := range machines {
			s.sync.NotifyMachineNodes(ctx, mid)
		}
	}
	return nil
}

// ResetNodeTraffic zeroes a single node's accumulated u and d counters.
func (s *ServerService) ResetNodeTraffic(ctx context.Context, id int64) error {
	return s.BatchResetNodeTraffic(ctx, []int64{id})
}

// BatchResetNodeTraffic zeroes u and d across multiple nodes.
func (s *ServerService) BatchResetNodeTraffic(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.Server{}).Where("id IN ?", ids).Updates(map[string]any{
		"u":          0,
		"d":          0,
		"updated_at": model.NowFlexibleTimePtr(),
	}).Error
}

// --- ServerGroup CRUD ---

// ListGroups lists all permission groups with live users_count and nodes_count.
func (s *ServerService) ListGroups(ctx context.Context) ([]ServerGroupSummary, error) {
	var groups []model.ServerGroup
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&groups).Error; err != nil {
		return nil, err
	}

	// Count nodes per group_id in Go (works uniformly across SQLite/MySQL/Postgres).
	var servers []model.Server
	_ = s.db.WithContext(ctx).Select("id, group_ids").Find(&servers).Error
	nodeCounts := map[int64]int64{}
	for _, srv := range servers {
		for _, gid := range srv.GroupIDs.Int64s() {
			nodeCounts[gid]++
		}
	}

	// Count users per group_id.
	type groupCount struct {
		GroupID int64
		Cnt     int64
	}
	var userCounts []groupCount
	_ = s.db.WithContext(ctx).
		Model(&model.User{}).
		Select("group_id, COUNT(*) as cnt").
		Where("group_id IS NOT NULL").
		Group("group_id").
		Scan(&userCounts).Error
	uMap := map[int64]int64{}
	for _, uc := range userCounts {
		uMap[uc.GroupID] = uc.Cnt
	}

	out := make([]ServerGroupSummary, len(groups))
	for i, g := range groups {
		out[i] = ServerGroupSummary{
			ServerGroup: g,
			UsersCount:  uMap[g.ID],
			NodesCount:  nodeCounts[g.ID],
		}
	}
	return out, nil
}

// SaveGroup creates (when id == 0) or updates a ServerGroup.
func (s *ServerService) SaveGroup(ctx context.Context, id int64, name string) (*model.ServerGroup, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("group name is required")
	}
	if id > 0 {
		var grp model.ServerGroup
		if err := s.db.WithContext(ctx).First(&grp, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrGroupNotFound
			}
			return nil, err
		}
		grp.Name = trimmed
		if err := s.db.WithContext(ctx).Save(&grp).Error; err != nil {
			return nil, err
		}
		return &grp, nil
	}
	grp := model.ServerGroup{Name: trimmed}
	if err := s.db.WithContext(ctx).Create(&grp).Error; err != nil {
		return nil, err
	}
	return &grp, nil
}

// DeleteGroup removes a ServerGroup only if no users, plans, or servers reference it.
func (s *ServerService) DeleteGroup(ctx context.Context, id int64) error {
	var grp model.ServerGroup
	if err := s.db.WithContext(ctx).First(&grp, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrGroupNotFound
		}
		return err
	}

	var refCount int64
	_ = s.db.WithContext(ctx).Model(&model.User{}).Where("group_id = ?", id).Count(&refCount).Error
	if refCount > 0 {
		return ErrGroupInUse
	}
	_ = s.db.WithContext(ctx).Model(&model.Plan{}).Where("group_id = ?", id).Count(&refCount).Error
	if refCount > 0 {
		return ErrGroupInUse
	}
	cond, args := database.JSONContainsString(s.db, "group_ids", strconv.FormatInt(id, 10))
	_ = s.db.WithContext(ctx).Model(&model.Server{}).Where(cond, args...).Count(&refCount).Error
	if refCount > 0 {
		return ErrGroupInUse
	}

	return s.db.WithContext(ctx).Delete(&model.ServerGroup{}, id).Error
}

// --- ServerRoute CRUD ---

// ListRoutes returns all routing rules ordered by ID.
func (s *ServerService) ListRoutes(ctx context.Context) ([]model.ServerRoute, error) {
	var routes []model.ServerRoute
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&routes).Error; err != nil {
		return nil, err
	}
	return routes, nil
}

// SaveRoute creates or updates a ServerRoute and notifies ALL referencing nodes (including hidden show=0 nodes!).
func (s *ServerService) SaveRoute(ctx context.Context, route *model.ServerRoute) (*model.ServerRoute, error) {
	if route == nil {
		return nil, errors.New("route is nil")
	}
	action := strings.ToLower(strings.TrimSpace(route.Action))
	switch action {
	case "block", "direct", "dns", "proxy":
		route.Action = action
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidAction, route.Action)
	}
	if route.ID > 0 {
		var existing model.ServerRoute
		if err := s.db.WithContext(ctx).First(&existing, route.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrRouteNotFound
			}
			return nil, err
		}
		existing.Remarks = route.Remarks
		existing.Match = route.Match
		existing.Action = route.Action
		existing.ActionValue = route.ActionValue
		if err := s.db.WithContext(ctx).Save(&existing).Error; err != nil {
			return nil, err
		}
		s.notifyNodesUsingRoute(ctx, existing.ID)
		return &existing, nil
	}

	if err := s.db.WithContext(ctx).Create(route).Error; err != nil {
		return nil, err
	}
	return route, nil
}

// DeleteRoute deletes a ServerRoute and notifies ALL referencing nodes (including show=0 nodes).
func (s *ServerService) DeleteRoute(ctx context.Context, id int64) error {
	var route model.ServerRoute
	if err := s.db.WithContext(ctx).First(&route, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRouteNotFound
		}
		return err
	}
	if err := s.db.WithContext(ctx).Delete(&model.ServerRoute{}, id).Error; err != nil {
		return err
	}
	s.notifyNodesUsingRoute(ctx, id)
	return nil
}

func (s *ServerService) notifyNodesUsingRoute(ctx context.Context, routeID int64) {
	if s.sync == nil {
		return
	}
	var servers []model.Server
	if err := s.db.WithContext(ctx).Select("id, route_ids").Find(&servers).Error; err != nil {
		return
	}
	for _, srv := range servers {
		if srv.RouteIDs.Contains(routeID) {
			s.sync.NotifyServerConfig(ctx, srv.ID)
		}
	}
}

// --- Node Runtime Roster, Profile & Telemetry ---

// AvailableUsersForServer returns all active, non-banned, non-expired users with positive remaining traffic
// belonging to one of server.GroupIDs, sorted deterministically by ID ASC for stable ETag generation.
func (s *ServerService) AvailableUsersForServer(ctx context.Context, server *model.Server) ([]NodeRosterUser, error) {
	if server == nil {
		return nil, nil
	}
	groupIDs := server.GroupIDs.Int64s()
	if len(groupIDs) == 0 {
		return []NodeRosterUser{}, nil
	}
	now := time.Now().Unix()

	var users []model.User
	err := s.db.WithContext(ctx).
		Select("id, uuid, speed_limit, device_limit").
		Where("group_id IN ?", groupIDs).
		Where("banned = ?", false).
		Where("(expired_at IS NULL OR expired_at >= ?)", now).
		Where("(u + d) < transfer_enable").
		Order("id ASC").
		Find(&users).Error
	if err != nil {
		return nil, err
	}

	out := make([]NodeRosterUser, len(users))
	for i, u := range users {
		out[i] = NodeRosterUser{
			ID:          u.ID,
			UUID:        u.UUID,
			SpeedLimit:  u.SpeedLimit,
			DeviceLimit: u.DeviceLimit,
		}
	}
	return out, nil
}

// ComputeUsersETag produces the canonical {"users": [...]} JSON payload and SHA-1 ETag.
func (s *ServerService) ComputeUsersETag(users []NodeRosterUser) (etag string, rawJSON []byte, err error) {
	if users == nil {
		users = []NodeRosterUser{}
	}
	return protocol.ComputeETag(map[string]any{"users": users})
}

// BuildNodeProfile builds the complete UniProxy/V2bX node configuration JSON + deterministic ETag.
func (s *ServerService) BuildNodeProfile(ctx context.Context, server *model.Server, includeBaseConfig bool) (map[string]any, string, []byte, error) {
	if server == nil {
		return nil, "", nil, ErrNodeNotFound
	}
	var parent *model.Server
	if server.ParentID != nil && *server.ParentID > 0 {
		var p model.Server
		if err := s.db.WithContext(ctx).First(&p, *server.ParentID).Error; err == nil {
			parent = &p
		}
	}

	var routes []model.ServerRoute
	if len(server.RouteIDs) > 0 {
		_ = s.db.WithContext(ctx).Where("id IN ?", []int64(server.RouteIDs)).Order("id ASC").Find(&routes).Error
	}

	pushInterval := 60
	pullInterval := 60
	if s.settings != nil {
		pushInterval = s.settings.GetInt(ctx, "server_push_interval", 60)
		pullInterval = s.settings.GetInt(ctx, "server_pull_interval", 60)
	}

	cfg := protocol.BuildNodeConfig(server, protocol.BuildNodeConfigOptions{
		Parent:            parent,
		Routes:            routes,
		IncludeBaseConfig: includeBaseConfig,
		PushInterval:      pushInterval,
		PullInterval:      pullInterval,
	})
	etag, raw, err := protocol.ComputeETag(cfg)
	return cfg, etag, raw, err
}

// TouchNode records a node's last_check_at heartbeat and sync channel in cache.
func (s *ServerService) TouchNode(ctx context.Context, serverID int64, channel string) {
	if s.store == nil || serverID <= 0 {
		return
	}
	nowStr := strconv.FormatInt(s.now().Unix(), 10)
	ttl := s.statusCacheTTL(ctx)
	_ = s.store.Set(ctx, KeyServerLastCheckAt(serverID), nowStr, ttl)
	if strings.TrimSpace(channel) != "" {
		_ = s.store.Set(ctx, KeyServerChannel(serverID), strings.TrimSpace(channel), 24*time.Hour)
	}
}

// RecordNodePush records a node's last_push_at, refreshes last_check_at, and records online_count.
func (s *ServerService) RecordNodePush(ctx context.Context, serverID int64, userCount int) {
	if s.store == nil || serverID <= 0 {
		return
	}
	nowStr := strconv.FormatInt(s.now().Unix(), 10)
	ttl := s.statusCacheTTL(ctx)
	_ = s.store.Set(ctx, KeyServerLastCheckAt(serverID), nowStr, ttl)
	_ = s.store.Set(ctx, KeyServerLastPushAt(serverID), nowStr, ttl)
	_ = s.store.Set(ctx, KeyServerOnlineUser(serverID), strconv.Itoa(userCount), ttl)
}

// RecordNodeStatus stores load and optional runtime metrics for serverID in cache.
func (s *ServerService) RecordNodeStatus(ctx context.Context, serverID int64, load map[string]any, metrics map[string]any, channel string) {
	s.TouchNode(ctx, serverID, channel)
	if s.store == nil || serverID <= 0 {
		return
	}
	nowStr := strconv.FormatInt(s.now().Unix(), 10)
	ttl := s.statusCacheTTL(ctx)
	_ = s.store.Set(ctx, KeyServerLastStatusAt(serverID), nowStr, ttl)
	if len(load) > 0 {
		if b, err := json.Marshal(load); err == nil {
			_ = s.store.Set(ctx, KeyServerLoad(serverID), string(b), ttl)
		}
	}
	if len(metrics) > 0 {
		if b, err := json.Marshal(metrics); err == nil {
			_ = s.store.Set(ctx, KeyServerMetrics(serverID), string(b), ttl)
		}
	}
}

// GetNodeStatus retrieves live cached status telemetry for serverID, automatically inheriting
// from parent_id when serverID is a relay/child node without its own active daemon heartbeat.
func (s *ServerService) GetNodeStatus(ctx context.Context, serverID int64) NodeStatusInfo {
	if serverID <= 0 {
		return NodeStatusInfo{}
	}
	now := s.now().Unix()
	freshWindow := s.onlineFreshWindow(ctx)
	direct := s.readDirectNodeStatus(ctx, serverID, now, freshWindow)
	if direct.IsOnline || direct.Status == NodeStatusAbnormal || s.db == nil {
		return direct
	}

	parentID := s.lookupParentID(ctx, serverID)
	if parentID <= 0 || parentID == serverID {
		return direct
	}
	return s.resolveInheritedStatus(ctx, direct, serverID, parentID, now, freshWindow)
}

// GetNodeStatusForServer retrieves live status telemetry for srv, avoiding extra DB lookups
// for root nodes while inheriting live heartbeats from parent_id on child/relay nodes.
func (s *ServerService) GetNodeStatusForServer(ctx context.Context, srv *model.Server) NodeStatusInfo {
	if srv == nil || srv.ID <= 0 {
		return NodeStatusInfo{}
	}
	now := s.now().Unix()
	freshWindow := s.onlineFreshWindow(ctx)
	direct := s.readDirectNodeStatus(ctx, srv.ID, now, freshWindow)
	if direct.IsOnline || direct.Status == NodeStatusAbnormal {
		return direct
	}
	if srv.ParentID == nil || *srv.ParentID <= 0 || *srv.ParentID == srv.ID {
		return direct
	}
	return s.resolveInheritedStatus(ctx, direct, srv.ID, *srv.ParentID, now, freshWindow)
}

func (s *ServerService) resolveInheritedStatus(ctx context.Context, direct NodeStatusInfo, childID, parentID, now, freshWindow int64) NodeStatusInfo {
	visited := map[int64]struct{}{childID: {}}
	best := direct
	curID := parentID
	for depth := 0; depth < 4 && curID > 0; depth++ {
		if _, seen := visited[curID]; seen {
			break
		}
		visited[curID] = struct{}{}
		parentStatus := s.readDirectNodeStatus(ctx, curID, now, freshWindow)
		if parentStatus.IsOnline || parentStatus.Status == NodeStatusAbnormal {
			return parentStatus
		}
		if parentStatus.LastCheckAt > best.LastCheckAt {
			best = parentStatus
		}
		if s.db == nil {
			break
		}
		curID = s.lookupParentID(ctx, curID)
	}
	return best
}

func (s *ServerService) lookupParentID(ctx context.Context, serverID int64) int64 {
	if s.db == nil || serverID <= 0 {
		return 0
	}
	var row struct {
		ParentID *int64
	}
	if err := s.db.WithContext(ctx).Model(&model.Server{}).Select("parent_id").Where("id = ?", serverID).Take(&row).Error; err != nil {
		return 0
	}
	if row.ParentID == nil {
		return 0
	}
	return *row.ParentID
}

func (s *ServerService) readDirectNodeStatus(ctx context.Context, serverID, now, freshWindow int64) NodeStatusInfo {
	var info NodeStatusInfo
	if serverID <= 0 {
		return info
	}

	var wsTS int64
	wsConnected := false
	if cc, ok := s.sync.(NodeConnectionChecker); ok && cc.IsNodeConnected(serverID) {
		wsConnected = true
	}

	if s.store != nil {
		if v, ok, _ := s.store.Get(ctx, KeyServerLastCheckAt(serverID)); ok {
			info.LastCheckAt, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		}
		if v, ok, _ := s.store.Get(ctx, KeyServerLastPushAt(serverID)); ok {
			info.LastPushAt, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		}
		if v, ok, _ := s.store.Get(ctx, KeyServerLastStatusAt(serverID)); ok {
			info.LastStatusAt, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		}
		if v, ok, _ := s.store.Get(ctx, KeyServerOnlineUser(serverID)); ok {
			info.OnlineCount, _ = strconv.Atoi(strings.TrimSpace(v))
		}
		if v, ok, _ := s.store.Get(ctx, KeyServerChannel(serverID)); ok {
			info.SyncChannel = v
		}
		if v, ok, _ := s.store.Get(ctx, KeyServerLoad(serverID)); ok {
			var m map[string]any
			if json.Unmarshal([]byte(v), &m) == nil {
				info.Load = m
			}
		}
		if v, ok, _ := s.store.Get(ctx, KeyServerMetrics(serverID)); ok {
			var m map[string]any
			if json.Unmarshal([]byte(v), &m) == nil {
				info.Metrics = m
			}
		}
		if v, wsAlive, _ := s.store.Get(ctx, KeyNodeWSAlive(serverID)); wsAlive {
			parsedTS, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if parsedTS == 0 || now-parsedTS <= freshWindow {
				wsConnected = true
				wsTS = parsedTS
			}
		}
	}

	latestHeartbeat := maxInt64(info.LastCheckAt, info.LastPushAt, info.LastStatusAt, wsTS)
	if latestHeartbeat > info.LastCheckAt {
		info.LastCheckAt = latestHeartbeat
	}
	if wsConnected && info.LastCheckAt == 0 {
		info.LastCheckAt = now
	}

	alive := wsConnected || (latestHeartbeat > 0 && now-latestHeartbeat <= freshWindow)
	switch {
	case !alive:
		info.Status = NodeStatusOffline
		info.IsOnline = false
	case isLoadExplicitlyUnhealthy(info.Load):
		info.Status = NodeStatusAbnormal
		info.IsOnline = false
	default:
		info.Status = NodeStatusOnline
		info.IsOnline = true
	}
	return info
}

func maxInt64(vals ...int64) int64 {
	var best int64
	for _, v := range vals {
		if v > best {
			best = v
		}
	}
	return best
}

func isLoadExplicitlyUnhealthy(load map[string]any) bool {
	if len(load) == 0 {
		return false
	}
	if ks, ok := load["kernel_status"]; ok && ks != nil {
		switch v := ks.(type) {
		case bool:
			if !v {
				return true
			}
		case string:
			low := strings.ToLower(strings.TrimSpace(v))
			if low == "false" || low == "0" || low == "error" || low == "unhealthy" || low == "down" || low == "stopped" || low == "failed" {
				return true
			}
		case float64:
			if v == 0 {
				return true
			}
		}
	}
	if healthy, ok := load["healthy"].(bool); ok && !healthy {
		return true
	}
	if st, ok := load["status"].(string); ok {
		low := strings.ToLower(strings.TrimSpace(st))
		if low == "error" || low == "unhealthy" || low == "degraded" || low == "failed" {
			return true
		}
	}
	if errMsg, ok := load["error"].(string); ok && strings.TrimSpace(errMsg) != "" {
		return true
	}
	return false
}

// ListUserVisibleEndpoints returns the portal node list + deterministic ETag for user.
func (s *ServerService) ListUserVisibleEndpoints(ctx context.Context, user *model.User) ([]UserEndpointDTO, string, error) {
	if user == nil || user.GroupID == nil {
		etag, _, _ := protocol.ComputeETag([]UserEndpointDTO{})
		return []UserEndpointDTO{}, etag, nil
	}
	cond, args := database.JSONContainsString(s.db, "group_ids", strconv.FormatInt(*user.GroupID, 10))
	var servers []model.Server
	if err := s.db.WithContext(ctx).
		Where(cond, args...).
		Where("show = ?", true).
		Where("(enabled IS NULL OR enabled = ?)", true).
		Order("sort ASC, id ASC").
		Find(&servers).Error; err != nil {
		return nil, "", err
	}

	now := s.now()
	out := make([]UserEndpointDTO, 0, len(servers))
	for i := range servers {
		srv := &servers[i]
		st := s.GetNodeStatusForServer(ctx, srv)
		var ver *int
		if srv.ProtocolSettings != nil {
			ver = srv.ProtocolSettings.Version
		}
		tags := []string(srv.Tags)
		if tags == nil {
			tags = []string{}
		}
		out = append(out, UserEndpointDTO{
			ID:          srv.ID,
			Type:        srv.Type,
			Version:     ver,
			Name:        srv.Name,
			Rate:        protocol.ResolveCurrentRate(srv, now),
			Tags:        tags,
			IsOnline:    st.IsOnline,
			LastCheckAt: st.LastCheckAt,
		})
	}
	etag, _, err := protocol.ComputeETag(out)
	return out, etag, err
}

// GetBridgeTelemetry collects live channel distribution and sub hit counts for Migration Wizard cutover monitoring.
func (s *ServerService) GetBridgeTelemetry(ctx context.Context) (*BridgeTelemetry, error) {
	var servers []model.Server
	if err := s.db.WithContext(ctx).Select("id").Find(&servers).Error; err != nil {
		return nil, err
	}
	bt := &BridgeTelemetry{
		TotalNodes:    len(servers),
		NodeChannels:  make(map[int64]string, len(servers)),
		ChannelCounts: make(map[string]int),
	}
	if s.store != nil {
		for _, srv := range servers {
			if ch, ok, _ := s.store.Get(ctx, KeyServerChannel(srv.ID)); ok && ch != "" {
				bt.NodeChannels[srv.ID] = ch
				bt.ChannelCounts[ch]++
			}
		}
		if v, ok, _ := s.store.Get(ctx, KeyNativeSubHits); ok {
			bt.NativeSubHits, _ = strconv.ParseInt(v, 10, 64)
		}
		if v, ok, _ := s.store.Get(ctx, KeyLegacySubHits); ok {
			bt.LegacySubHits, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	return bt, nil
}

func (s *ServerService) invalidateNodeCache(ctx context.Context, serverID int64) {
	if s.store == nil {
		return
	}
	_ = s.store.Del(ctx,
		KeyServerLastCheckAt(serverID),
		KeyServerLastPushAt(serverID),
		KeyServerLastStatusAt(serverID),
		KeyServerOnlineUser(serverID),
		KeyServerLoad(serverID),
		KeyServerMetrics(serverID),
		KeyServerChannel(serverID),
		KeyNodeWSAlive(serverID),
	)
}

func notifyMachineChange(ctx context.Context, sync NodeSyncNotifier, oldID, newID *int64) {
	if sync == nil {
		return
	}
	var oldVal, newVal int64
	if oldID != nil {
		oldVal = *oldID
	}
	if newID != nil {
		newVal = *newID
	}
	if oldVal > 0 && oldVal != newVal {
		sync.NotifyMachineNodes(ctx, oldVal)
	}
	if newVal > 0 && newVal != oldVal {
		sync.NotifyMachineNodes(ctx, newVal)
	}
}
