package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/cache"
)

// ResetLogFilter holds optional query filters for Admin traffic reset logs.
type ResetLogFilter struct {
	UserID        *int64
	UserEmail     string
	ResetType     string
	TriggerSource string
	StartTime     *int64
	EndTime       *int64
	Page          int
	PerPage       int
}

// ResetLogDTO includes optional user email alongside TrafficResetLog fields.
type ResetLogDTO struct {
	model.TrafficResetLog
	UserEmail string `json:"user_email,omitempty"`
}

// ResetStatsDTO aggregates traffic reset analytics for the Operator Console.
type ResetStatsDTO struct {
	TotalResets       int64            `json:"total_resets"`
	TodayResets       int64            `json:"today_resets"`
	MonthResets       int64            `json:"month_resets"`
	TotalClearedBytes int64            `json:"total_cleared_bytes"`
	ByType            map[string]int64 `json:"by_type"`
	BySource          map[string]int64 `json:"by_source"`
}

// TrafficResetService implements all 5 traffic reset strategies with month-end / leap-year clamping
// and full metadata persistence on manual and automated resets.
type TrafficResetService struct {
	db       *gorm.DB
	cache    cache.Store
	settings *SettingService
	nodeSync NodeSyncNotifier
	loc      *time.Location
}

// NewTrafficResetService constructs a TrafficResetService.
func NewTrafficResetService(db *gorm.DB, cacheStore cache.Store, settings *SettingService) *TrafficResetService {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.UTC
	}
	return &TrafficResetService{
		db:       db,
		cache:    cacheStore,
		settings: settings,
		nodeSync: NoopNodeSyncNotifier{},
		loc:      loc,
	}
}

// SetNodeSync injects the NodeSyncNotifier callback.
func (s *TrafficResetService) SetNodeSync(n NodeSyncNotifier) {
	if n != nil {
		s.nodeSync = n
	}
}

// SetLocation overrides the timezone used for monthly/yearly reset boundary calculations (useful for tests).
func (s *TrafficResetService) SetLocation(loc *time.Location) {
	if loc != nil {
		s.loc = loc
	}
}

// ResolveResetMethod returns the effective reset method for a user/plan (falling back to global setting).
func (s *TrafficResetService) ResolveResetMethod(ctx context.Context, plan *model.Plan) int {
	if plan != nil && plan.ResetTrafficMethod != nil {
		return *plan.ResetTrafficMethod
	}
	if s.settings != nil {
		return s.settings.GetInt(ctx, "reset_traffic_method", model.ResetMethodFirstDayMonth)
	}
	return model.ResetMethodFirstDayMonth
}

// ResetTypeForMethod maps reset method enum to canonical TrafficResetLog.ResetType string.
func ResetTypeForMethod(method int) string {
	switch method {
	case model.ResetMethodFirstDayMonth:
		return model.ResetTypeFirstDayMonth
	case model.ResetMethodMonthly:
		return model.ResetTypeMonthly
	case model.ResetMethodFirstDayYear:
		return model.ResetTypeFirstDayYear
	case model.ResetMethodYearly:
		return model.ResetTypeYearly
	default:
		return model.ResetTypeManual
	}
}

// CalcNextResetAt computes the next automatic traffic reset Unix timestamp for user/plan at time now.
// BUG FIX: Clamps target day to daysInMonth(targetYear, targetMonth) BEFORE constructing dates so
// Jan 31 -> Feb 28/29 and Feb 29 -> Feb 28 (non-leap) never overflow into March!
func (s *TrafficResetService) CalcNextResetAt(ctx context.Context, user *model.User, plan *model.Plan, now time.Time) *int64 {
	if user == nil || user.Banned || user.PlanID == nil {
		return nil
	}
	// One-time plans (expired_at == nil) or already-expired accounts do not schedule periodic resets.
	if user.ExpiredAt == nil || *user.ExpiredAt <= now.Unix() {
		return nil
	}

	method := s.ResolveResetMethod(ctx, plan)
	if method == model.ResetMethodNever {
		return nil
	}

	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	nowLocal := now.In(loc)
	expLocal := time.Unix(*user.ExpiredAt, 0).In(loc)

	var next time.Time
	switch method {
	case model.ResetMethodFirstDayMonth:
		// 1st day of next month at 00:00:00
		next = time.Date(nowLocal.Year(), nowLocal.Month()+1, 1, 0, 0, 0, 0, loc)

	case model.ResetMethodMonthly:
		// Monthly cycle anniversary matching expired_at's day-of-month & clock time, clamped to month end.
		resetDay := expLocal.Day()
		candidate := clampedDate(nowLocal.Year(), nowLocal.Month(), resetDay, expLocal.Hour(), expLocal.Minute(), expLocal.Second(), loc)
		if candidate.After(nowLocal) {
			next = candidate
		} else {
			nextYear, nextMonth := addMonthsYM(nowLocal.Year(), nowLocal.Month(), 1)
			next = clampedDate(nextYear, nextMonth, resetDay, expLocal.Hour(), expLocal.Minute(), expLocal.Second(), loc)
		}

	case model.ResetMethodFirstDayYear:
		// Jan 1 of next year at 00:00:00
		next = time.Date(nowLocal.Year()+1, time.January, 1, 0, 0, 0, 0, loc)

	case model.ResetMethodYearly:
		// Yearly anniversary matching expired_at's month/day & clock time, clamped for leap years.
		resetMonth := expLocal.Month()
		resetDay := expLocal.Day()
		candidate := clampedDate(nowLocal.Year(), resetMonth, resetDay, expLocal.Hour(), expLocal.Minute(), expLocal.Second(), loc)
		if candidate.After(nowLocal) {
			next = candidate
		} else {
			next = clampedDate(nowLocal.Year()+1, resetMonth, resetDay, expLocal.Hour(), expLocal.Minute(), expLocal.Second(), loc)
		}

	default:
		return nil
	}

	nextUnix := next.Unix()
	if nextUnix >= *user.ExpiredAt {
		return nil
	}
	return &nextUnix
}

// CalcNextResetDays returns remaining days until next reset (or 0 if none).
func (s *TrafficResetService) CalcNextResetDays(user *model.User, now time.Time) int {
	if user == nil || user.NextResetAt == nil || *user.NextResetAt <= now.Unix() {
		return 0
	}
	diff := *user.NextResetAt - now.Unix()
	days := int(diff / 86400)
	if diff%86400 > 0 {
		days++
	}
	return days
}

// PerformResetTx executes a user traffic reset inside an existing DB transaction, updating u/d,
// last_reset_at, reset_count, next_reset_at, writing v2_traffic_reset_logs (including metadata!),
// and clearing related cache entries.
func (s *TrafficResetService) PerformResetTx(
	ctx context.Context,
	tx *gorm.DB,
	user *model.User,
	plan *model.Plan,
	resetType string,
	triggerSource string,
	metadata map[string]any,
	now time.Time,
) (*model.TrafficResetLog, error) {
	if user == nil {
		return nil, ErrNotFound("user not found")
	}
	if plan == nil && user.PlanID != nil {
		var loaded model.Plan
		if err := tx.WithContext(ctx).First(&loaded, *user.PlanID).Error; err == nil {
			plan = &loaded
		}
	}

	oldU := user.U
	oldD := user.D
	nowUnix := now.Unix()
	nextReset := s.CalcNextResetAt(ctx, user, plan, now)

	user.U = 0
	user.D = 0
	user.LastResetAt = &nowUnix
	user.ResetCount++
	user.NextResetAt = nextReset

	updates := map[string]any{
		"u":             int64(0),
		"d":             int64(0),
		"last_reset_at": nowUnix,
		"reset_count":   user.ResetCount,
		"next_reset_at": nextReset,
		"updated_at":    nowUnix,
	}
	if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).Updates(updates).Error; err != nil {
		return nil, err
	}

	var metaMap model.JSONMap
	if len(metadata) > 0 {
		metaMap = model.JSONMap(metadata)
	}
	logRow := &model.TrafficResetLog{
		UserID:        user.ID,
		ResetType:     resetType,
		ResetTime:     model.NewFlexibleTime(now),
		OldUpload:     oldU,
		OldDownload:   oldD,
		OldTotal:      oldU + oldD,
		NewUpload:     0,
		NewDownload:   0,
		NewTotal:      0,
		TriggerSource: triggerSource,
		Metadata:      metaMap,
	}
	if err := tx.WithContext(ctx).Create(logRow).Error; err != nil {
		return nil, err
	}

	s.clearUserTrafficCache(ctx, user)
	return logRow, nil
}

// ManualResetUser resets a user's traffic on admin request, persisting reason & admin_id in metadata.
func (s *TrafficResetService) ManualResetUser(ctx context.Context, userID int64, adminID int64, reason string) (*model.TrafficResetLog, error) {
	var (
		logRow  *model.TrafficResetLog
		groupID *int64
	)
	now := time.Now().UTC()
	if s.settings != nil {
		_, _ = s.settings.All(ctx)
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("user not found")
			}
			return err
		}
		groupID = user.GroupID
		meta := map[string]any{
			"admin_id": adminID,
			"reason":   strings.TrimSpace(reason),
		}
		var err error
		logRow, err = s.PerformResetTx(ctx, tx, &user, nil, model.ResetTypeManual, model.ResetSourceManual, meta, now)
		return err
	})
	if err != nil {
		return nil, err
	}

	s.nodeSync.NotifyUserDelta(ctx, userID, "update", groupID)
	return logRow, nil
}

// CheckAndResetDueUsers finds all active users whose next_reset_at <= now and resets them.
func (s *TrafficResetService) CheckAndResetDueUsers(ctx context.Context, now time.Time) (int, error) {
	nowUnix := now.Unix()
	var dueIDs []int64
	err := s.db.WithContext(ctx).Model(&model.User{}).
		Where("banned = ? AND plan_id IS NOT NULL AND next_reset_at IS NOT NULL AND next_reset_at <= ? AND (expired_at IS NULL OR expired_at > ?)",
			false, nowUnix, nowUnix).
		Pluck("id", &dueIDs).Error
	if err != nil {
		return 0, err
	}

	if len(dueIDs) == 0 {
		return 0, nil
	}
	if s.settings != nil {
		_, _ = s.settings.All(ctx)
	}

	resetCount := 0
	for _, uid := range dueIDs {
		var groupID *int64
		didReset := false
		txErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var user model.User
			if err := lockForUpdate(tx).First(&user, uid).Error; err != nil {
				return err
			}
			if !user.ShouldResetTraffic(nowUnix) {
				return nil
			}
			var plan *model.Plan
			if user.PlanID != nil {
				var p model.Plan
				if err := tx.First(&p, *user.PlanID).Error; err == nil {
					plan = &p
				}
			}
			method := s.ResolveResetMethod(ctx, plan)
			if method == model.ResetMethodNever {
				// Clear next_reset_at so we don't re-scan this user every minute.
				return tx.Model(&model.User{}).Where("id = ?", user.ID).Update("next_reset_at", nil).Error
			}
			groupID = user.GroupID
			_, err := s.PerformResetTx(ctx, tx, &user, plan, ResetTypeForMethod(method), model.ResetSourceCron, map[string]any{
				"method": method,
			}, now)
			if err != nil {
				return err
			}
			didReset = true
			return nil
		})
		if txErr == nil && didReset {
			resetCount++
			s.nodeSync.NotifyUserDelta(ctx, uid, "update", groupID)
		}
	}
	return resetCount, nil
}

// ListResetLogs returns paginated traffic reset logs with optional filters.
func (s *TrafficResetService) ListResetLogs(ctx context.Context, f ResetLogFilter) ([]ResetLogDTO, int64, error) {
	page := f.Page
	if page < 1 {
		page = 1
	}
	perPage := f.PerPage
	if perPage < 1 {
		perPage = database.DefaultPerPage
	}
	if perPage > database.AdminMaxPerPage {
		perPage = database.AdminMaxPerPage
	}

	q := s.db.WithContext(ctx).Model(&model.TrafficResetLog{})
	if f.UserID != nil && *f.UserID > 0 {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if email := strings.TrimSpace(f.UserEmail); email != "" {
		var uids []int64
		_ = s.db.WithContext(ctx).Model(&model.User{}).
			Where("LOWER(email) LIKE ?", "%"+strings.ToLower(email)+"%").
			Pluck("id", &uids).Error
		if len(uids) == 0 {
			return []ResetLogDTO{}, 0, nil
		}
		q = q.Where("user_id IN ?", uids)
	}
	if rt := strings.TrimSpace(f.ResetType); rt != "" {
		q = q.Where("reset_type = ?", rt)
	}
	if src := strings.TrimSpace(f.TriggerSource); src != "" {
		q = q.Where("trigger_source = ?", src)
	}
	if f.StartTime != nil && *f.StartTime > 0 {
		q = q.Where("reset_time >= ?", model.NewFlexibleTime(time.Unix(*f.StartTime, 0).UTC()))
	}
	if f.EndTime != nil && *f.EndTime > 0 {
		q = q.Where("reset_time <= ?", model.NewFlexibleTime(time.Unix(*f.EndTime, 0).UTC()))
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var logs []model.TrafficResetLog
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	emailMap := s.lookupUserEmails(ctx, logs)
	out := make([]ResetLogDTO, 0, len(logs))
	for _, l := range logs {
		out = append(out, ResetLogDTO{
			TrafficResetLog: l,
			UserEmail:       emailMap[l.UserID],
		})
	}
	return out, total, nil
}

// UserResetHistory returns recent traffic reset logs for a single user.
func (s *TrafficResetService) UserResetHistory(ctx context.Context, userID int64, limit int) ([]model.TrafficResetLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var logs []model.TrafficResetLog
	err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id DESC").
		Limit(limit).
		Find(&logs).Error
	return logs, err
}

// ResetStats aggregates traffic reset statistics for the Operator Console.
func (s *TrafficResetService) ResetStats(ctx context.Context) (*ResetStatsDTO, error) {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	now := time.Now().In(loc)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)

	stats := &ResetStatsDTO{
		ByType:   map[string]int64{},
		BySource: map[string]int64{},
	}

	var agg struct {
		Total        int64
		ClearedBytes int64
	}
	if err := s.db.WithContext(ctx).Model(&model.TrafficResetLog{}).
		Select("COUNT(*) as total, COALESCE(SUM(old_total), 0) as cleared_bytes").
		Scan(&agg).Error; err != nil {
		return nil, err
	}
	stats.TotalResets = agg.Total
	stats.TotalClearedBytes = agg.ClearedBytes

	_ = s.db.WithContext(ctx).Model(&model.TrafficResetLog{}).Where("reset_time >= ?", model.NewFlexibleTime(dayStart)).Count(&stats.TodayResets).Error
	_ = s.db.WithContext(ctx).Model(&model.TrafficResetLog{}).Where("reset_time >= ?", model.NewFlexibleTime(monthStart)).Count(&stats.MonthResets).Error

	var typeRows []struct {
		Key   string
		Count int64
	}
	_ = s.db.WithContext(ctx).Model(&model.TrafficResetLog{}).
		Select("reset_type as key, COUNT(*) as count").
		Group("reset_type").
		Scan(&typeRows).Error
	for _, r := range typeRows {
		stats.ByType[r.Key] = r.Count
	}

	var srcRows []struct {
		Key   string
		Count int64
	}
	_ = s.db.WithContext(ctx).Model(&model.TrafficResetLog{}).
		Select("trigger_source as key, COUNT(*) as count").
		Group("trigger_source").
		Scan(&srcRows).Error
	for _, r := range srcRows {
		stats.BySource[r.Key] = r.Count
	}

	return stats, nil
}

func (s *TrafficResetService) clearUserTrafficCache(ctx context.Context, user *model.User) {
	if s.cache == nil || user == nil {
		return
	}
	keys := []string{
		fmt.Sprintf("user_traffic_%d", user.ID),
		fmt.Sprintf("user_reset_status_%d", user.ID),
	}
	if user.Token != "" {
		keys = append(keys, "user_subscription_"+user.Token)
	}
	_ = s.cache.Del(ctx, keys...)
}

func (s *TrafficResetService) lookupUserEmails(ctx context.Context, logs []model.TrafficResetLog) map[int64]string {
	out := make(map[int64]string)
	if len(logs) == 0 {
		return out
	}
	seen := make(map[int64]struct{}, len(logs))
	ids := make([]int64, 0, len(logs))
	for _, l := range logs {
		if _, ok := seen[l.UserID]; !ok {
			seen[l.UserID] = struct{}{}
			ids = append(ids, l.UserID)
		}
	}
	for i := 0; i < len(ids); i += 500 {
		end := i + 500
		if end > len(ids) {
			end = len(ids)
		}
		var users []struct {
			ID    int64
			Email string
		}
		_ = s.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", ids[i:end]).Scan(&users).Error
		for _, u := range users {
			out[u.ID] = u.Email
		}
	}
	return out
}

// daysInMonth returns the number of days in (year, month) accurately handling leap years.
func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// clampedDate constructs a date in (year, month) clamping day to [1, daysInMonth(year, month)].
func clampedDate(year int, month time.Month, day, hour, min, sec int, loc *time.Location) time.Time {
	maxDay := daysInMonth(year, month)
	if day > maxDay {
		day = maxDay
	}
	if day < 1 {
		day = 1
	}
	return time.Date(year, month, day, hour, min, sec, 0, loc)
}

// addMonthsYM adds deltaMonths to (year, month) without day-overflow issues.
func addMonthsYM(year int, month time.Month, deltaMonths int) (int, time.Month) {
	total := year*12 + int(month-1) + deltaMonths
	newYear := total / 12
	rem := total % 12
	if rem < 0 {
		rem += 12
		newYear--
	}
	return newYear, time.Month(rem + 1)
}

// addMonthsClamped adds calendar months to t while clamping the day to target month's end.
func addMonthsClamped(t time.Time, months int) time.Time {
	y, m := addMonthsYM(t.Year(), t.Month(), months)
	return clampedDate(y, m, t.Day(), t.Hour(), t.Minute(), t.Second(), t.Location())
}
