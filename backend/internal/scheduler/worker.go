package scheduler

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/cache"
)

const (
	CacheKeyTrafficPendingCheck = "traffic:pending_check"
	CacheKeyScheduleLastCheckAt = "SCHEDULE_LAST_CHECK_AT"

	QueueTraffic  = "traffic"
	QueueStat     = "stat"
	QueueEmail    = "email"
	QueueTelegram = "telegram"
	QueueNodeSync = "node_sync"
)

// Compile-time assertions confirming WorkerPool satisfies B2 & B3 contracts cleanly.
var (
	_ service.TrafficRecorder = (*WorkerPool)(nil)
	_ service.AsyncDispatcher = (*WorkerPool)(nil)
)

// WorkerPoolConfig configures channel capacities and worker concurrency per pool.
type WorkerPoolConfig struct {
	TrafficWorkers  int
	StatWorkers     int
	EmailWorkers    int
	TelegramWorkers int
	NodeSyncWorkers int
	BufferSize      int
	MaxFailedJobs   int
}

// DefaultWorkerPoolConfig returns sensible production defaults.
func DefaultWorkerPoolConfig() WorkerPoolConfig {
	return WorkerPoolConfig{
		TrafficWorkers:  4,
		StatWorkers:     2,
		EmailWorkers:    2,
		TelegramWorkers: 2,
		NodeSyncWorkers: 2,
		BufferSize:      1024,
		MaxFailedJobs:   100,
	}
}

// TrafficJob carries a node's raw traffic deltas for rate-multiplied user accounting & stats.
type TrafficJob struct {
	ServerID   int64
	ServerType string
	Rate       float64
	Deltas     map[int64][2]int64 // userID -> [uploadBytes, downloadBytes] (raw)
	RecordedAt time.Time
}

// StatJob carries aggregated per-user (scaled) and per-server (raw) daily traffic updates.
type StatJob struct {
	ServerID   int64
	ServerType string
	Rate       float64
	RecordAt   int64              // day-start Unix timestamp
	UserDeltas map[int64][2]int64 // userID -> [scaledU, scaledD]
	ServerU    int64              // raw total upload bytes
	ServerD    int64              // raw total download bytes
}

// EmailJob represents an asynchronous templated email send.
type EmailJob struct {
	To           string
	Subject      string
	TemplateName string
	Vars         map[string]any
}

// TelegramJob represents an asynchronous Telegram notification message.
type TelegramJob struct {
	ChatID int64
	Text   string
}

// NodeSyncJob represents an asynchronous push notification to B3's NodeSyncNotifier.
type NodeSyncJob struct {
	Kind       string // "user_delta", "server_config", "server_full_sync", "machine_nodes"
	UserID     int64
	Action     string
	OldGroupID *int64
	ServerID   int64
	MachineID  int64
}

// PoolStats exposes live throughput and queue depth metrics for the Operator Console.
type PoolStats struct {
	Name      string `json:"name"`
	Workers   int    `json:"workers"`
	Capacity  int    `json:"capacity"`
	Depth     int    `json:"depth"`
	Active    int64  `json:"active"`
	Enqueued  int64  `json:"enqueued"`
	Processed int64  `json:"processed"`
	Failed    int64  `json:"failed"`
}

// FailedJob records a recent failed background task in the ring buffer.
type FailedJob struct {
	ID       uint64 `json:"id"`
	Queue    string `json:"queue"`
	Payload  string `json:"payload"`
	Error    string `json:"error"`
	FailedAt int64  `json:"failed_at"`
}

type poolCounters struct {
	enqueued  atomic.Int64
	processed atomic.Int64
	failed    atomic.Int64
	active    atomic.Int64
}

// WorkerPool runs 5 buffered in-process goroutine worker pools replacing Horizon/Redis queues
// with live queue observability and a bounded failed-jobs ring buffer.
type WorkerPool struct {
	db       *gorm.DB
	cache    cache.Store
	services *service.Container
	cfg      WorkerPoolConfig
	loc      *time.Location

	trafficCh  chan TrafficJob
	statCh     chan StatJob
	emailCh    chan EmailJob
	telegramCh chan TelegramJob
	nodeSyncCh chan NodeSyncJob

	counters map[string]*poolCounters

	failedMu    sync.RWMutex
	failedRing  []FailedJob
	failedSeq   atomic.Uint64
	maxFailed   int

	mu        sync.Mutex
	started   bool
	stopped   bool
	cancel    context.CancelFunc
	trafficWG sync.WaitGroup
	otherWG   sync.WaitGroup
}

// NewWorkerPool constructs a WorkerPool backed by db, cacheStore, and service.Container.
func NewWorkerPool(db *gorm.DB, cacheStore cache.Store, services *service.Container, cfg WorkerPoolConfig) *WorkerPool {
	def := DefaultWorkerPoolConfig()
	if cfg.TrafficWorkers <= 0 {
		cfg.TrafficWorkers = def.TrafficWorkers
	}
	if cfg.StatWorkers <= 0 {
		cfg.StatWorkers = def.StatWorkers
	}
	if cfg.EmailWorkers <= 0 {
		cfg.EmailWorkers = def.EmailWorkers
	}
	if cfg.TelegramWorkers <= 0 {
		cfg.TelegramWorkers = def.TelegramWorkers
	}
	if cfg.NodeSyncWorkers <= 0 {
		cfg.NodeSyncWorkers = def.NodeSyncWorkers
	}
	if cfg.BufferSize <= 0 {
		cfg.BufferSize = def.BufferSize
	}
	if cfg.MaxFailedJobs <= 0 {
		cfg.MaxFailedJobs = def.MaxFailedJobs
	}

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.UTC
	}

	return &WorkerPool{
		db:         db,
		cache:      cacheStore,
		services:   services,
		cfg:        cfg,
		loc:        loc,
		trafficCh:  make(chan TrafficJob, cfg.BufferSize),
		statCh:     make(chan StatJob, cfg.BufferSize),
		emailCh:    make(chan EmailJob, cfg.BufferSize),
		telegramCh: make(chan TelegramJob, cfg.BufferSize),
		nodeSyncCh: make(chan NodeSyncJob, cfg.BufferSize),
		counters: map[string]*poolCounters{
			QueueTraffic:  {},
			QueueStat:     {},
			QueueEmail:    {},
			QueueTelegram: {},
			QueueNodeSync: {},
		},
		failedRing: make([]FailedJob, 0, cfg.MaxFailedJobs),
		maxFailed:  cfg.MaxFailedJobs,
	}
}

// Start launches all worker goroutines. Idempotent if already started.
func (w *WorkerPool) Start(parentCtx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started {
		return
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	w.cancel = cancel
	w.started = true
	w.stopped = false

	for i := 0; i < w.cfg.TrafficWorkers; i++ {
		w.trafficWG.Add(1)
		go w.runTrafficWorker(ctx)
	}
	for i := 0; i < w.cfg.StatWorkers; i++ {
		w.otherWG.Add(1)
		go w.runStatWorker(ctx)
	}
	for i := 0; i < w.cfg.EmailWorkers; i++ {
		w.otherWG.Add(1)
		go w.runEmailWorker(ctx)
	}
	for i := 0; i < w.cfg.TelegramWorkers; i++ {
		w.otherWG.Add(1)
		go w.runTelegramWorker(ctx)
	}
	for i := 0; i < w.cfg.NodeSyncWorkers; i++ {
		w.otherWG.Add(1)
		go w.runNodeSyncWorker(ctx)
	}
}

// Stop gracefully drains queued jobs in two race-free stages:
//  1. Closes traffic/email/telegram/node_sync channels and waits for all traffic workers to finish
//     enqueueing follow-up stat jobs.
//  2. Closes statCh and waits for all remaining workers to exit.
func (w *WorkerPool) Stop(timeoutCtx context.Context) {
	w.mu.Lock()
	if !w.started || w.stopped {
		w.mu.Unlock()
		return
	}
	w.stopped = true
	close(w.trafficCh)
	close(w.emailCh)
	close(w.telegramCh)
	close(w.nodeSyncCh)
	w.mu.Unlock()

	done := make(chan struct{})
	go func() {
		w.trafficWG.Wait()
		close(w.statCh)
		w.otherWG.Wait()
		close(done)
	}()

	if timeoutCtx == nil {
		var cancel context.CancelFunc
		timeoutCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	select {
	case <-done:
	case <-timeoutCtx.Done():
		if w.cancel != nil {
			w.cancel()
		}
	}
}

// EnqueueTraffic implements service.TrafficRecorder.
func (w *WorkerPool) EnqueueTraffic(server *model.Server, rate float64, deltas map[int64][2]int64) {
	if server == nil || len(deltas) == 0 {
		return
	}
	if rate < 0 {
		rate = 1.0
	}
	// Defensive copy so caller map mutations never race with workers.
	copied := make(map[int64][2]int64, len(deltas))
	for uid, pair := range deltas {
		if pair[0] > 0 || pair[1] > 0 {
			copied[uid] = pair
		}
	}
	if len(copied) == 0 {
		return
	}

	job := TrafficJob{
		ServerID:   server.ID,
		ServerType: server.Type,
		Rate:       rate,
		Deltas:     copied,
		RecordedAt: time.Now().UTC(),
	}

	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped {
		return
	}

	select {
	case w.trafficCh <- job:
		w.counters[QueueTraffic].enqueued.Add(1)
	default:
		w.recordFailure(QueueTraffic, fmt.Sprintf("server=%d users=%d", server.ID, len(copied)), "traffic queue full; job dropped")
	}
}

// EnqueueEmail implements service.AsyncDispatcher.
func (w *WorkerPool) EnqueueEmail(_ context.Context, to, subject, templateName string, vars map[string]any) {
	if to == "" {
		return
	}
	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped {
		return
	}

	varsCopy := make(map[string]any, len(vars))
	for k, v := range vars {
		varsCopy[k] = v
	}
	job := EmailJob{
		To:           to,
		Subject:      subject,
		TemplateName: templateName,
		Vars:         varsCopy,
	}
	select {
	case w.emailCh <- job:
		w.counters[QueueEmail].enqueued.Add(1)
	default:
		w.recordFailure(QueueEmail, fmt.Sprintf("to=%s tpl=%s", to, templateName), "email queue full; job dropped")
	}
}

// EnqueueTelegram implements service.AsyncDispatcher.
func (w *WorkerPool) EnqueueTelegram(_ context.Context, chatID int64, text string) {
	if chatID == 0 || text == "" {
		return
	}
	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped {
		return
	}

	job := TelegramJob{ChatID: chatID, Text: text}
	select {
	case w.telegramCh <- job:
		w.counters[QueueTelegram].enqueued.Add(1)
	default:
		w.recordFailure(QueueTelegram, fmt.Sprintf("chat=%d", chatID), "telegram queue full; job dropped")
	}
}

// EnqueueNodeSync dispatches a node sync event asynchronously.
func (w *WorkerPool) EnqueueNodeSync(job NodeSyncJob) {
	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped {
		return
	}

	select {
	case w.nodeSyncCh <- job:
		w.counters[QueueNodeSync].enqueued.Add(1)
	default:
		w.recordFailure(QueueNodeSync, fmt.Sprintf("kind=%s uid=%d srv=%d", job.Kind, job.UserID, job.ServerID), "node_sync queue full; job dropped")
	}
}

// QueueStats returns real-time queue depth, active workers, and cumulative counters for all 5 pools.
func (w *WorkerPool) QueueStats() []PoolStats {
	return []PoolStats{
		w.buildPoolStats(QueueTraffic, w.cfg.TrafficWorkers, len(w.trafficCh), cap(w.trafficCh)),
		w.buildPoolStats(QueueStat, w.cfg.StatWorkers, len(w.statCh), cap(w.statCh)),
		w.buildPoolStats(QueueEmail, w.cfg.EmailWorkers, len(w.emailCh), cap(w.emailCh)),
		w.buildPoolStats(QueueTelegram, w.cfg.TelegramWorkers, len(w.telegramCh), cap(w.telegramCh)),
		w.buildPoolStats(QueueNodeSync, w.cfg.NodeSyncWorkers, len(w.nodeSyncCh), cap(w.nodeSyncCh)),
	}
}

// FailedJobs returns up to limit most recent failed background jobs (newest first).
func (w *WorkerPool) FailedJobs(limit int) []FailedJob {
	w.failedMu.RLock()
	defer w.failedMu.RUnlock()

	total := len(w.failedRing)
	if total == 0 {
		return []FailedJob{}
	}
	if limit <= 0 || limit > total {
		limit = total
	}
	out := make([]FailedJob, 0, limit)
	for i := total - 1; i >= total-limit; i-- {
		out = append(out, w.failedRing[i])
	}
	return out
}

func (w *WorkerPool) buildPoolStats(name string, workers, depth, capacity int) PoolStats {
	c := w.counters[name]
	return PoolStats{
		Name:      name,
		Workers:   workers,
		Capacity:  capacity,
		Depth:     depth,
		Active:    c.active.Load(),
		Enqueued:  c.enqueued.Load(),
		Processed: c.processed.Load(),
		Failed:    c.failed.Load(),
	}
}

func (w *WorkerPool) recordFailure(queue, payload, errMsg string) {
	if c, ok := w.counters[queue]; ok {
		c.failed.Add(1)
	}
	entry := FailedJob{
		ID:       w.failedSeq.Add(1),
		Queue:    queue,
		Payload:  payload,
		Error:    errMsg,
		FailedAt: time.Now().Unix(),
	}
	w.failedMu.Lock()
	if len(w.failedRing) >= w.maxFailed {
		copy(w.failedRing, w.failedRing[1:])
		w.failedRing[len(w.failedRing)-1] = entry
	} else {
		w.failedRing = append(w.failedRing, entry)
	}
	w.failedMu.Unlock()
}

func (w *WorkerPool) runTrafficWorker(ctx context.Context) {
	defer w.trafficWG.Done()
	for job := range w.trafficCh {
		w.counters[QueueTraffic].active.Add(1)
		statJob, err := w.ProcessTrafficJob(ctx, job)
		if err != nil {
			w.recordFailure(QueueTraffic, fmt.Sprintf("server=%d users=%d", job.ServerID, len(job.Deltas)), err.Error())
		} else {
			w.counters[QueueTraffic].processed.Add(1)
			if statJob != nil {
				select {
				case w.statCh <- *statJob:
					w.counters[QueueStat].enqueued.Add(1)
				default:
					// Fallback inline processing if stat channel is saturated.
					if err := w.ProcessStatJob(ctx, *statJob); err != nil {
						w.recordFailure(QueueStat, fmt.Sprintf("server=%d", statJob.ServerID), err.Error())
					} else {
						w.counters[QueueStat].processed.Add(1)
					}
				}
			}
		}
		w.counters[QueueTraffic].active.Add(-1)
	}
}

func (w *WorkerPool) runStatWorker(ctx context.Context) {
	defer w.otherWG.Done()
	for job := range w.statCh {
		w.counters[QueueStat].active.Add(1)
		if err := w.ProcessStatJob(ctx, job); err != nil {
			w.recordFailure(QueueStat, fmt.Sprintf("server=%d users=%d", job.ServerID, len(job.UserDeltas)), err.Error())
		} else {
			w.counters[QueueStat].processed.Add(1)
		}
		w.counters[QueueStat].active.Add(-1)
	}
}

func (w *WorkerPool) runEmailWorker(ctx context.Context) {
	defer w.otherWG.Done()
	for job := range w.emailCh {
		w.counters[QueueEmail].active.Add(1)
		var err error
		if w.services != nil && w.services.MailTemplate != nil {
			_, err = w.services.MailTemplate.SendTemplateEmail(ctx, job.To, job.Subject, job.TemplateName, job.Vars)
		}
		if err != nil {
			w.recordFailure(QueueEmail, fmt.Sprintf("to=%s tpl=%s", job.To, job.TemplateName), err.Error())
		} else {
			w.counters[QueueEmail].processed.Add(1)
		}
		w.counters[QueueEmail].active.Add(-1)
	}
}

func (w *WorkerPool) runTelegramWorker(ctx context.Context) {
	defer w.otherWG.Done()
	for job := range w.telegramCh {
		w.counters[QueueTelegram].active.Add(1)
		var err error
		if w.services != nil && w.services.Telegram != nil {
			err = w.services.Telegram.SendMessage(ctx, job.ChatID, job.Text, "")
		}
		if err != nil {
			w.recordFailure(QueueTelegram, fmt.Sprintf("chat=%d", job.ChatID), err.Error())
		} else {
			w.counters[QueueTelegram].processed.Add(1)
		}
		w.counters[QueueTelegram].active.Add(-1)
	}
}

func (w *WorkerPool) runNodeSyncWorker(ctx context.Context) {
	defer w.otherWG.Done()
	for job := range w.nodeSyncCh {
		w.counters[QueueNodeSync].active.Add(1)
		if w.services != nil {
			ns := w.services.NodeSync()
			switch job.Kind {
			case "user_delta":
				ns.NotifyUserDelta(ctx, job.UserID, job.Action, job.OldGroupID)
			case "server_config":
				ns.NotifyServerConfig(ctx, job.ServerID)
			case "server_full_sync":
				ns.NotifyServerFullSync(ctx, job.ServerID)
			case "machine_nodes":
				ns.NotifyMachineNodes(ctx, job.MachineID)
			}
		}
		w.counters[QueueNodeSync].processed.Add(1)
		w.counters[QueueNodeSync].active.Add(-1)
	}
}

// ProcessTrafficJob atomically increments rate-multiplied v2_user.{u,d,t}, queues user IDs
// into cache set traffic:pending_check for exceeded detection, and builds the follow-up StatJob.
func (w *WorkerPool) ProcessTrafficJob(ctx context.Context, job TrafficJob) (*StatJob, error) {
	if len(job.Deltas) == 0 {
		return nil, nil
	}
	recTime := job.RecordedAt
	if recTime.IsZero() {
		recTime = time.Now().UTC()
	}
	nowUnix := recTime.Unix()
	dayStart := w.dayStartUnix(recTime)

	scaledMap := make(map[int64][2]int64, len(job.Deltas))
	pendingMembers := make([]string, 0, len(job.Deltas))
	var serverRawU, serverRawD int64

	err := w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for uid, rawPair := range job.Deltas {
			rawU, rawD := rawPair[0], rawPair[1]
			if rawU < 0 {
				rawU = 0
			}
			if rawD < 0 {
				rawD = 0
			}
			serverRawU += rawU
			serverRawD += rawD

			scaledU := int64(math.Round(float64(rawU) * job.Rate))
			scaledD := int64(math.Round(float64(rawD) * job.Rate))
			scaledMap[uid] = [2]int64{scaledU, scaledD}

			if scaledU > 0 || scaledD > 0 {
				if err := tx.Model(&model.User{}).Where("id = ?", uid).Updates(map[string]any{
					"u":          gorm.Expr("u + ?", scaledU),
					"d":          gorm.Expr("d + ?", scaledD),
					"t":          nowUnix,
					"updated_at": nowUnix,
				}).Error; err != nil {
					return err
				}
				pendingMembers = append(pendingMembers, strconv.FormatInt(uid, 10))
			} else if rawU > 0 || rawD > 0 {
				// 0x multiplier node still updates last activity timestamp t.
				if err := tx.Model(&model.User{}).Where("id = ?", uid).Updates(map[string]any{
					"t":          nowUnix,
					"updated_at": nowUnix,
				}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if w.cache != nil && len(pendingMembers) > 0 {
		_ = w.cache.SAdd(ctx, CacheKeyTrafficPendingCheck, pendingMembers...)
	}

	return &StatJob{
		ServerID:   job.ServerID,
		ServerType: job.ServerType,
		Rate:       math.Round(job.Rate*100) / 100,
		RecordAt:   dayStart,
		UserDeltas: scaledMap,
		ServerU:    serverRawU,
		ServerD:    serverRawD,
	}, nil
}

// ProcessStatJob atomically upserts daily v2_stat_user (rate-multiplied) and v2_stat_server (raw),
// and increments v2_server.{u,d} with raw unscaled bytes.
func (w *WorkerPool) ProcessStatJob(ctx context.Context, job StatJob) error {
	nowUnix := time.Now().Unix()

	return w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Upsert daily per-user traffic stats (rate-multiplied bytes).
		for uid, pair := range job.UserDeltas {
			if pair[0] == 0 && pair[1] == 0 {
				continue
			}
			if err := upsertStatUserTx(tx, uid, job.Rate, job.RecordAt, pair[0], pair[1], nowUnix); err != nil {
				return err
			}
		}

		// 2. Upsert daily per-server traffic stats (raw unscaled bytes) and increment v2_server.{u,d}.
		if job.ServerID > 0 && (job.ServerU > 0 || job.ServerD > 0) {
			if err := upsertStatServerTx(tx, job.ServerID, job.ServerType, job.RecordAt, job.ServerU, job.ServerD, nowUnix); err != nil {
				return err
			}
			if err := tx.Model(&model.Server{}).Where("id = ?", job.ServerID).Updates(map[string]any{
				"u": gorm.Expr("u + ?", job.ServerU),
				"d": gorm.Expr("d + ?", job.ServerD),
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *WorkerPool) dayStartUnix(t time.Time) int64 {
	loc := w.loc
	if loc == nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc).Unix()
}

func upsertStatUserTx(tx *gorm.DB, userID int64, rate float64, recordAt, addU, addD, nowUnix int64) error {
	res := tx.Model(&model.StatUser{}).
		Where("user_id = ? AND server_rate = ? AND record_at = ? AND record_type = ?", userID, rate, recordAt, model.StatRecordDay).
		Updates(map[string]any{
			"u":          gorm.Expr("u + ?", addU),
			"d":          gorm.Expr("d + ?", addD),
			"updated_at": nowUnix,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}

	row := model.StatUser{
		UserID:     userID,
		ServerRate: rate,
		U:          addU,
		D:          addD,
		RecordType: model.StatRecordDay,
		RecordAt:   recordAt,
	}
	if err := tx.Create(&row).Error; err != nil {
		// Retry update once on concurrent unique constraint race.
		return tx.Model(&model.StatUser{}).
			Where("user_id = ? AND server_rate = ? AND record_at = ? AND record_type = ?", userID, rate, recordAt, model.StatRecordDay).
			Updates(map[string]any{
				"u":          gorm.Expr("u + ?", addU),
				"d":          gorm.Expr("d + ?", addD),
				"updated_at": nowUnix,
			}).Error
	}
	return nil
}

func upsertStatServerTx(tx *gorm.DB, serverID int64, serverType string, recordAt, addU, addD, nowUnix int64) error {
	res := tx.Model(&model.StatServer{}).
		Where("server_id = ? AND server_type = ? AND record_at = ? AND record_type = ?", serverID, serverType, recordAt, model.StatRecordDay).
		Updates(map[string]any{
			"u":          gorm.Expr("u + ?", addU),
			"d":          gorm.Expr("d + ?", addD),
			"updated_at": nowUnix,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}

	row := model.StatServer{
		ServerID:   serverID,
		ServerType: serverType,
		U:          addU,
		D:          addD,
		RecordType: model.StatRecordDay,
		RecordAt:   recordAt,
	}
	if err := tx.Create(&row).Error; err != nil {
		return tx.Model(&model.StatServer{}).
			Where("server_id = ? AND server_type = ? AND record_at = ? AND record_type = ?", serverID, serverType, recordAt, model.StatRecordDay).
			Updates(map[string]any{
				"u":          gorm.Expr("u + ?", addU),
				"d":          gorm.Expr("d + ?", addD),
				"updated_at": nowUnix,
			}).Error
	}
	return nil
}
