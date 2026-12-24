package nodesvc

import (
	"context"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/pkg/cache"
)

const (
	DefaultDeviceTTL      = 300 * time.Second
	DefaultDBSyncThrottle = 30 * time.Second
	DefaultOnlineMaxIdle  = 10 * time.Minute
)

// DeviceStateService tracks live online devices per user across all proxy nodes using cache.Store:
//   - user_devices:{uid} hash with 300s TTL (fields "{nodeId}:{normalizedIp}" => unixTimestamp)
//   - global cross-node IP deduplication (same IP on multiple nodes counts as 1 device)
//   - /alivelist map for nodes enforcing device_limit
//   - 30s throttled DB sync of v2_user.online_count & v2_user.last_online_at (fixing upstream write storm!)
type DeviceStateService struct {
	db             *gorm.DB
	store          cache.Store
	deviceTTL      time.Duration
	dbSyncThrottle time.Duration
	nowFn          func() time.Time

	syncMu       sync.Mutex
	lastDBSyncAt map[int64]time.Time
}

// NewDeviceStateService creates a DeviceStateService with default 300s device TTL and 30s DB sync throttle.
func NewDeviceStateService(db *gorm.DB, store cache.Store) *DeviceStateService {
	if store == nil {
		store = cache.NewMemoryStore("yb:")
	}
	return &DeviceStateService{
		db:             db,
		store:          store,
		deviceTTL:      DefaultDeviceTTL,
		dbSyncThrottle: DefaultDBSyncThrottle,
		nowFn:          time.Now,
		lastDBSyncAt:   make(map[int64]time.Time),
	}
}

// SetClock overrides the time source (intended for deterministic unit tests).
func (s *DeviceStateService) SetClock(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// SetDBSyncThrottle overrides the DB sync throttle interval (default 30s).
func (s *DeviceStateService) SetDBSyncThrottle(d time.Duration) {
	if d >= 0 {
		s.dbSyncThrottle = d
	}
}

// NormalizeDeviceIP strips optional ":port" from IPv4/IPv6 strings and returns canonical IP text.
func NormalizeDeviceIP(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	if ip := net.ParseIP(trimmed); ip != nil {
		return ip.String()
	}
	return trimmed
}

// ReportNodeAlive replaces nodeID's active IP entries for all reported users (and clears users
// previously active on nodeID that are absent from the new snapshot), deduplicates IPs globally
// across all nodes, triggers throttled DB online_count updates, and queues affected nodes for WS push.
func (s *DeviceStateService) ReportNodeAlive(ctx context.Context, nodeID int64, userIPs map[int64][]string) ([]int64, error) {
	if nodeID <= 0 || s.store == nil {
		return nil, nil
	}
	now := s.nowFn().UTC()
	nowUnix := now.Unix()
	cutoff := nowUnix - int64(s.deviceTTL.Seconds())
	nodePrefix := strconv.FormatInt(nodeID, 10) + ":"

	// Load users previously reported by this node so vanished users are cleared cleanly.
	nodeUsersKey := KeyNodeAliveUsers(nodeID)
	prevMembers, _ := s.store.SMembers(ctx, nodeUsersKey)
	allUserIDs := make(map[int64]struct{}, len(userIPs)+len(prevMembers))
	for _, m := range prevMembers {
		if uid, err := strconv.ParseInt(m, 10, 64); err == nil && uid > 0 {
			allUserIDs[uid] = struct{}{}
		}
	}
	for uid := range userIPs {
		if uid > 0 {
			allUserIDs[uid] = struct{}{}
		}
	}

	var (
		changedUsers  []int64
		pendingNodes  = make(map[int64]struct{})
		activeOnNode  = make([]string, 0, len(userIPs))
		staleOnNode   = make([]string, 0)
	)

	for uid := range allUserIDs {
		hashKey := KeyUserDevices(uid)
		existing, _ := s.store.HGetAll(ctx, hashKey)

		// Build new normalized IP set for this node.
		newNodeIPs := make(map[string]struct{})
		for _, rawIP := range userIPs[uid] {
			if norm := NormalizeDeviceIP(rawIP); norm != "" {
				newNodeIPs[norm] = struct{}{}
			}
		}
		if len(newNodeIPs) > 0 {
			activeOnNode = append(activeOnNode, strconv.FormatInt(uid, 10))
		} else {
			staleOnNode = append(staleOnNode, strconv.FormatInt(uid, 10))
		}

		// Compute previous valid unique IP set + detect fields to delete (expired or old entries from this node).
		prevUnique := make(map[string]struct{})
		toDelete := make([]string, 0)
		otherNodeIDs := make(map[int64]struct{})
		keptOtherIPs := make(map[string]struct{})

		for field, tsStr := range existing {
			ts, _ := strconv.ParseInt(tsStr, 10, 64)
			isExpired := ts > 0 && ts < cutoff
			fNodeID, ip, validField := splitNodeIPField(field)
			if isExpired || !validField {
				toDelete = append(toDelete, field)
				continue
			}
			prevUnique[ip] = struct{}{}
			if strings.HasPrefix(field, nodePrefix) {
				if _, stillPresent := newNodeIPs[ip]; !stillPresent {
					toDelete = append(toDelete, field)
				}
			} else {
				keptOtherIPs[ip] = struct{}{}
				if fNodeID > 0 {
					otherNodeIDs[fNodeID] = struct{}{}
				}
			}
		}

		if len(toDelete) > 0 {
			_ = s.store.HDel(ctx, hashKey, toDelete...)
		}

		// Write/refresh current node's IPs with fresh timestamp.
		if len(newNodeIPs) > 0 {
			args := make([]any, 0, len(newNodeIPs)*2)
			tsVal := strconv.FormatInt(nowUnix, 10)
			for ip := range newNodeIPs {
				args = append(args, nodePrefix+ip, tsVal)
			}
			_ = s.store.HSet(ctx, hashKey, args...)
			_ = s.store.Expire(ctx, hashKey, s.deviceTTL)
		} else if len(keptOtherIPs) == 0 {
			_ = s.store.Del(ctx, hashKey)
		}

		// Compute globally deduplicated IP set across ALL nodes.
		newUnique := make(map[string]struct{}, len(keptOtherIPs)+len(newNodeIPs))
		for ip := range keptOtherIPs {
			newUnique[ip] = struct{}{}
		}
		for ip := range newNodeIPs {
			newUnique[ip] = struct{}{}
		}

		if !equalStringSets(prevUnique, newUnique) {
			changedUsers = append(changedUsers, uid)
			for otherID := range otherNodeIDs {
				pendingNodes[otherID] = struct{}{}
			}
		}

		// Throttled (30s) DB sync of v2_user.online_count & last_online_at.
		s.syncUserOnlineCountThrottled(ctx, uid, len(newUnique), now)
	}

	// Maintain node_alive_users set.
	if len(staleOnNode) > 0 {
		_ = s.store.SRem(ctx, nodeUsersKey, staleOnNode...)
	}
	if len(activeOnNode) > 0 {
		_ = s.store.SAdd(ctx, nodeUsersKey, activeOnNode...)
		_ = s.store.Expire(ctx, nodeUsersKey, s.deviceTTL)
	}

	// Queue affected peer nodes for WS sync.devices fan-out.
	if len(pendingNodes) > 0 {
		members := make([]string, 0, len(pendingNodes))
		for nid := range pendingNodes {
			members = append(members, strconv.FormatInt(nid, 10))
		}
		_ = s.store.SAdd(ctx, KeyDevicePushPendingNodes, members...)
	}

	return changedUsers, nil
}

// GetUserDevices returns the globally deduplicated list of active IPs for userID across all nodes.
func (s *DeviceStateService) GetUserDevices(ctx context.Context, userID int64) ([]string, error) {
	if s.store == nil || userID <= 0 {
		return nil, nil
	}
	hashKey := KeyUserDevices(userID)
	entries, err := s.store.HGetAll(ctx, hashKey)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	cutoff := s.nowFn().UTC().Unix() - int64(s.deviceTTL.Seconds())
	unique := make(map[string]struct{}, len(entries))
	for field, tsStr := range entries {
		ts, _ := strconv.ParseInt(tsStr, 10, 64)
		if ts > 0 && ts < cutoff {
			continue
		}
		if _, ip, ok := splitNodeIPField(field); ok && ip != "" {
			unique[ip] = struct{}{}
		}
	}
	out := make([]string, 0, len(unique))
	for ip := range unique {
		out = append(out, ip)
	}
	sort.Strings(out)
	return out, nil
}

// GetAliveList computes the {"<uid>": count} device count map for users with device_limit > 0
// eligible on server (or across all users if server == nil).
func (s *DeviceStateService) GetAliveList(ctx context.Context, server *model.Server) (map[int64]int, error) {
	result := make(map[int64]int)
	if s.db == nil || s.store == nil {
		return result, nil
	}
	q := s.db.WithContext(ctx).Model(&model.User{}).
		Select("id").
		Where("device_limit IS NOT NULL AND device_limit > 0").
		Where("banned = ?", false)
	if server != nil {
		groupIDs := server.GroupIDs.Int64s()
		if len(groupIDs) == 0 {
			return result, nil
		}
		q = q.Where("group_id IN ?", groupIDs)
	}
	var userIDs []int64
	if err := q.Pluck("id", &userIDs).Error; err != nil {
		return nil, err
	}
	for _, uid := range userIDs {
		ips, err := s.GetUserDevices(ctx, uid)
		if err != nil {
			continue
		}
		if len(ips) > 0 {
			result[uid] = len(ips)
		}
	}
	return result, nil
}

// GetDeviceMapForServer builds the full {uid: [ip...]} map for WS sync.devices frames.
func (s *DeviceStateService) GetDeviceMapForServer(ctx context.Context, server *model.Server) (map[int64][]string, error) {
	result := make(map[int64][]string)
	if s.db == nil || s.store == nil {
		return result, nil
	}
	q := s.db.WithContext(ctx).Model(&model.User{}).
		Select("id").
		Where("device_limit IS NOT NULL AND device_limit > 0").
		Where("banned = ?", false)
	if server != nil {
		groupIDs := server.GroupIDs.Int64s()
		if len(groupIDs) == 0 {
			return result, nil
		}
		q = q.Where("group_id IN ?", groupIDs)
	}
	var userIDs []int64
	if err := q.Pluck("id", &userIDs).Error; err != nil {
		return nil, err
	}
	for _, uid := range userIDs {
		ips, err := s.GetUserDevices(ctx, uid)
		if err != nil || len(ips) == 0 {
			continue
		}
		result[uid] = ips
	}
	return result, nil
}

// ClearNodeDevices removes all cached IP records associated with nodeID (e.g. on WS reconnect/disconnect).
func (s *DeviceStateService) ClearNodeDevices(ctx context.Context, nodeID int64) error {
	if s.store == nil || nodeID <= 0 {
		return nil
	}
	nodeUsersKey := KeyNodeAliveUsers(nodeID)
	members, err := s.store.SMembers(ctx, nodeUsersKey)
	if err != nil {
		return err
	}
	if len(members) == 0 {
		return nil
	}
	emptyReport := make(map[int64][]string)
	_, err = s.ReportNodeAlive(ctx, nodeID, emptyReport)
	_ = s.store.Del(ctx, nodeUsersKey)
	return err
}

// CleanupStaleOnlineStatus zeroes v2_user.online_count where last_online_at < now - maxIdle.
func (s *DeviceStateService) CleanupStaleOnlineStatus(ctx context.Context, maxIdle time.Duration) (int64, error) {
	if s.db == nil {
		return 0, nil
	}
	if maxIdle <= 0 {
		maxIdle = DefaultOnlineMaxIdle
	}
	cutoff := model.NewFlexibleTime(s.nowFn().UTC().Add(-maxIdle))
	res := s.db.WithContext(ctx).
		Model(&model.User{}).
		Where("online_count > 0 AND (last_online_at IS NULL OR last_online_at < ?)", cutoff).
		UpdateColumn("online_count", 0)
	return res.RowsAffected, res.Error
}

func (s *DeviceStateService) syncUserOnlineCountThrottled(ctx context.Context, userID int64, count int, now time.Time) {
	if s.db == nil || userID <= 0 {
		return
	}
	if s.dbSyncThrottle > 0 {
		// 1. Fast local check using injectable clock (also keeps tests fast and deterministic).
		s.syncMu.Lock()
		if last, ok := s.lastDBSyncAt[userID]; ok && now.Sub(last) < s.dbSyncThrottle {
			s.syncMu.Unlock()
			return
		}
		s.lastDBSyncAt[userID] = now
		s.syncMu.Unlock()

		// 2. Distributed guard via cache.Store for multi-instance deployments when using real time.
		if s.store != nil {
			key := KeyUserOnlineDBSync(userID)
			if val, ok, _ := s.store.Get(ctx, key); ok {
				if lastUnix, err := strconv.ParseInt(val, 10, 64); err == nil && now.Unix()-lastUnix < int64(s.dbSyncThrottle.Seconds()) {
					return
				}
			}
			_ = s.store.Set(ctx, key, strconv.FormatInt(now.Unix(), 10), s.dbSyncThrottle)
		}
	}

	ft := model.NewFlexibleTime(now)
	_ = s.db.WithContext(ctx).
		Model(&model.User{}).
		Where("id = ?", userID).
		Updates(map[string]any{
			"online_count":   count,
			"last_online_at": ft,
		}).Error
}

func splitNodeIPField(field string) (int64, string, bool) {
	idx := strings.IndexByte(field, ':')
	if idx <= 0 || idx == len(field)-1 {
		return 0, "", false
	}
	nid, err := strconv.ParseInt(field[:idx], 10, 64)
	if err != nil {
		return 0, "", false
	}
	return nid, field[idx+1:], true
}

func equalStringSets(a, b map[string]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}
