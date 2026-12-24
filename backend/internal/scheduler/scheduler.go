package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/cache"
)

// ScheduledJobInfo summarizes a registered cron entry for Console Ops status display.
type ScheduledJobInfo struct {
	Name    string `json:"name"`
	Spec    string `json:"spec"`
	NextRun int64  `json:"next_run"`
	PrevRun int64  `json:"prev_run"`
}

// SchedulerStatus reports health and heartbeat information for GET /ops/status.
type SchedulerStatus struct {
	Running       bool               `json:"running"`
	Healthy       bool               `json:"healthy"`
	LastHeartbeat int64              `json:"last_heartbeat"`
	Jobs          []ScheduledJobInfo `json:"jobs"`
}

type registeredCronJob struct {
	name string
	spec string
	id   cron.EntryID
}

// Scheduler orchestrates all periodic maintenance, billing, reset, stat rollup, and reminder cron jobs.
type Scheduler struct {
	db       *gorm.DB
	cache    cache.Store
	services *service.Container
	workers  *WorkerPool
	loc      *time.Location

	mu      sync.Mutex
	cron    *cron.Cron
	jobs    []registeredCronJob
	running bool
	baseCtx context.Context
	cancel  context.CancelFunc
}

// NewScheduler constructs a Scheduler wired to db, cacheStore, service.Container, and WorkerPool.
func NewScheduler(db *gorm.DB, cacheStore cache.Store, services *service.Container, workers *WorkerPool) *Scheduler {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.UTC
	}
	return &Scheduler{
		db:       db,
		cache:    cacheStore,
		services: services,
		workers:  workers,
		loc:      loc,
	}
}

// Start registers all cron schedules and starts the cron engine.
func (s *Scheduler) Start(parentCtx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	s.baseCtx = ctx
	s.cancel = cancel

	c := cron.New(
		cron.WithLocation(s.loc),
		cron.WithChain(cron.SkipIfStillRunning(cron.DiscardLogger), cron.Recover(cron.DiscardLogger)),
	)
	s.cron = c
	s.jobs = nil

	add := func(name, spec string, fn func(context.Context)) error {
		id, err := c.AddFunc(spec, func() {
			jobCtx, jobCancel := context.WithTimeout(ctx, 4*time.Minute)
			defer jobCancel()
			fn(jobCtx)
		})
		if err != nil {
			return err
		}
		s.jobs = append(s.jobs, registeredCronJob{name: name, spec: spec, id: id})
		return nil
	}

	// 1. Every minute: heartbeat, order expiry/processing, commissions, ticket auto-close, traffic reset, traffic-exceeded check.
	if err := add("heartbeat", "* * * * *", s.recordHeartbeat); err != nil {
		return err
	}
	if err := add("order_lifecycle", "* * * * *", func(ctx context.Context) {
		_, _ = s.services.Order.CancelExpiredOrders(ctx, 2*time.Hour)
		_, _ = s.services.Order.OpenStuckProcessingOrders(ctx)
	}); err != nil {
		return err
	}
	if err := add("commission_payout", "* * * * *", func(ctx context.Context) {
		_, _ = s.services.Order.ProcessPendingCommissions(ctx, 72*time.Hour)
	}); err != nil {
		return err
	}
	if err := add("ticket_autoclose", "* * * * *", func(ctx context.Context) {
		_, _ = s.services.Ticket.AutoCloseInactive(ctx, 24*time.Hour)
	}); err != nil {
		return err
	}
	if err := add("traffic_reset", "* * * * *", func(ctx context.Context) {
		_, _ = s.services.TrafficReset.CheckAndResetDueUsers(ctx, time.Now().UTC())
	}); err != nil {
		return err
	}
	if err := add("traffic_exceeded_sync", "* * * * *", func(ctx context.Context) {
		_, _ = s.CheckTrafficExceeded(ctx)
	}); err != nil {
		return err
	}

	// 2. Every 5 minutes: reset stale user online_count.
	if err := add("online_device_cleanup", "*/5 * * * *", func(ctx context.Context) {
		_, _ = s.CleanupOnlineStatus(ctx, 10*time.Minute)
	}); err != nil {
		return err
	}

	// 3. Daily 00:00: prune old stat/audit/mail/machine-load logs.
	if err := add("prune_old_logs", "0 0 * * *", func(ctx context.Context) {
		_ = s.services.Stat.PruneOldLogs(ctx, time.Now().UTC())
	}); err != nil {
		return err
	}

	// 4. Daily 00:10: compute yesterday's v2_stat rollup.
	if err := add("daily_stat_rollup", "10 0 * * *", func(ctx context.Context) {
		yesterday := time.Now().In(s.loc).AddDate(0, 0, -1)
		_, _ = s.services.Stat.RollupDailyStats(ctx, yesterday)
	}); err != nil {
		return err
	}

	// 5. Daily 11:30: send expiry (24h) and traffic (80-99%) reminder emails.
	if err := add("remind_emails", "30 11 * * *", func(ctx context.Context) {
		_, _ = s.SendRemindMails(ctx, time.Now().UTC())
	}); err != nil {
		return err
	}

	s.recordHeartbeat(ctx)
	c.Start()
	s.running = true
	return nil
}

// Stop gracefully stops the cron scheduler and waits for running cron jobs to complete.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	c := s.cron
	cancel := s.cancel
	s.running = false
	s.mu.Unlock()

	if c != nil {
		stopCtx := c.Stop()
		<-stopCtx.Done()
	}
	if cancel != nil {
		cancel()
	}
}

// Status returns current scheduler health, last heartbeat, and scheduled job timings.
func (s *Scheduler) Status(ctx context.Context) SchedulerStatus {
	s.mu.Lock()
	running := s.running
	c := s.cron
	jobsSnap := append([]registeredCronJob(nil), s.jobs...)
	s.mu.Unlock()

	var lastHB int64
	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, CacheKeyScheduleLastCheckAt); err == nil && ok {
			lastHB, _ = strconv.ParseInt(raw, 10, 64)
		}
	}

	jobInfos := make([]ScheduledJobInfo, 0, len(jobsSnap))
	for _, j := range jobsSnap {
		info := ScheduledJobInfo{Name: j.name, Spec: j.spec}
		if c != nil {
			entry := c.Entry(j.id)
			if !entry.Next.IsZero() {
				info.NextRun = entry.Next.Unix()
			}
			if !entry.Prev.IsZero() {
				info.PrevRun = entry.Prev.Unix()
			}
		}
		jobInfos = append(jobInfos, info)
	}

	healthy := running && (lastHB == 0 || time.Now().Unix()-lastHB <= 120)
	return SchedulerStatus{
		Running:       running,
		Healthy:       healthy,
		LastHeartbeat: lastHB,
		Jobs:          jobInfos,
	}
}

// CheckTrafficExceeded pops recently updated user IDs from traffic:pending_check and
// pushes a node "remove" delta for any user whose (u + d) >= transfer_enable.
func (s *Scheduler) CheckTrafficExceeded(ctx context.Context) (int, error) {
	if s.cache == nil {
		return 0, nil
	}
	rawIDs, err := s.cache.SPopN(ctx, CacheKeyTrafficPendingCheck, 500)
	if err != nil || len(rawIDs) == 0 {
		return 0, err
	}

	ids := make([]int64, 0, len(rawIDs))
	for _, raw := range rawIDs {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}

	var exceeded []model.User
	if err := s.db.WithContext(ctx).
		Select("id, group_id, u, d, transfer_enable").
		Where("id IN ? AND transfer_enable > 0 AND (u + d) >= transfer_enable", ids).
		Find(&exceeded).Error; err != nil {
		return 0, err
	}

	ns := s.services.NodeSync()
	for _, u := range exceeded {
		ns.NotifyUserDelta(ctx, u.ID, "remove", u.GroupID)
	}
	return len(exceeded), nil
}

// CleanupOnlineStatus zeroes stale v2_user.online_count values whose last_online_at is older than staleAfter.
func (s *Scheduler) CleanupOnlineStatus(ctx context.Context, staleAfter time.Duration) (int64, error) {
	if staleAfter <= 0 {
		staleAfter = 10 * time.Minute
	}
	cutoff := time.Now().UTC().Add(-staleAfter)
	res := s.db.WithContext(ctx).Model(&model.User{}).
		Where("COALESCE(online_count, 0) > 0 AND (last_online_at IS NULL OR last_online_at < ?)", model.NewFlexibleTime(cutoff)).
		Update("online_count", 0)
	return res.RowsAffected, res.Error
}

// SendRemindMails dispatches 24-hour expiry warnings and 80%-99% traffic warnings when remind_mail_enable=true.
func (s *Scheduler) SendRemindMails(ctx context.Context, now time.Time) (int, error) {
	if !s.services.Setting.GetBool(ctx, "remind_mail_enable", false) {
		return 0, nil
	}
	nowUnix := now.Unix()
	next24h := nowUnix + 86400
	sent := 0

	// 1. Expiry reminders: expiring within next 24h.
	var expiringUsers []model.User
	if err := s.db.WithContext(ctx).
		Select("id, email").
		Where("banned = ? AND remind_expire = ? AND expired_at IS NOT NULL AND expired_at > ? AND expired_at <= ?",
			false, true, nowUnix, next24h).
		Find(&expiringUsers).Error; err != nil {
		return 0, err
	}
	for _, u := range expiringUsers {
		key := fmt.Sprintf("LAST_SEND_EMAIL_REMIND_EXPIRE_%d", u.ID)
		if s.cache != nil {
			if ok, err := s.cache.SetNX(ctx, key, "1", 24*time.Hour); err == nil && !ok {
				continue
			}
		}
		s.services.AsyncDispatcher().EnqueueEmail(ctx, u.Email, "", service.MailTemplateRemindExpire, nil)
		sent++
	}

	// 2. Traffic reminders: active users who have used >= 80% and < 100% of transfer_enable.
	var highTrafficUsers []model.User
	if err := s.db.WithContext(ctx).
		Select("id, email, u, d, transfer_enable").
		Where("banned = ? AND remind_traffic = ? AND transfer_enable > 0 AND (expired_at IS NULL OR expired_at > ?) AND (u + d) < transfer_enable AND ((u + d) * 100) >= (transfer_enable * 80)",
			false, true, nowUnix).
		Find(&highTrafficUsers).Error; err != nil {
		return sent, err
	}
	for _, u := range highTrafficUsers {
		key := fmt.Sprintf("LAST_SEND_EMAIL_REMIND_TRAFFIC_%d", u.ID)
		if s.cache != nil {
			if ok, err := s.cache.SetNX(ctx, key, "1", 24*time.Hour); err == nil && !ok {
				continue
			}
		}
		s.services.AsyncDispatcher().EnqueueEmail(ctx, u.Email, "", service.MailTemplateRemindTraffic, nil)
		sent++
	}

	return sent, nil
}

// TriggerStatRollup manually computes both yesterday's and today's v2_stat rollups (for Console Ops).
func (s *Scheduler) TriggerStatRollup(ctx context.Context) error {
	now := time.Now().In(s.loc)
	if _, err := s.services.Stat.RollupDailyStats(ctx, now.AddDate(0, 0, -1)); err != nil {
		return err
	}
	_, err := s.services.Stat.RollupDailyStats(ctx, now)
	return err
}

func (s *Scheduler) recordHeartbeat(ctx context.Context) {
	if s.cache != nil {
		_ = s.cache.Set(ctx, CacheKeyScheduleLastCheckAt, strconv.FormatInt(time.Now().Unix(), 10), 5*time.Minute)
	}
}
