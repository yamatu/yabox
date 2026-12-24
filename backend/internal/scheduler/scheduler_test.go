package scheduler

import (
	"context"
	"sync"
	"testing"
	"time"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
	"yabox/pkg/mailer"
)

type spyNodeSync struct {
	mu      sync.Mutex
	removed []int64
}

func (s *spyNodeSync) NotifyUserDelta(_ context.Context, userID int64, action string, _ *int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if action == "remove" {
		s.removed = append(s.removed, userID)
	}
}
func (s *spyNodeSync) NotifyServerConfig(context.Context, int64)   {}
func (s *spyNodeSync) NotifyServerFullSync(context.Context, int64) {}
func (s *spyNodeSync) NotifyMachineNodes(context.Context, int64)   {}

type captureMailer struct {
	mu   sync.Mutex
	msgs []mailer.Message
}

func (m *captureMailer) Send(_ context.Context, _ mailer.Config, msg mailer.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, msg)
	return nil
}

func TestWorkerPoolTrafficAggregationAndTrafficExceededDetection(t *testing.T) {
	db, err := database.Open(config.DatabaseConfig{
		Driver: "sqlite", DSN: ":memory:", TablePrefix: "v2_", LogLevel: "silent",
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close(db)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cfg := config.Default()
	_ = cfg.Normalize()
	store := cache.NewMemoryStore("sched:")
	defer store.Close()

	cm := &captureMailer{}
	spyNS := &spyNodeSync{}
	container := service.NewContainer(db, store, cfg, cm)
	container.SetNodeSync(spyNS)

	pool := NewWorkerPool(db, store, container, WorkerPoolConfig{
		TrafficWorkers:  2,
		StatWorkers:     1,
		EmailWorkers:    1,
		TelegramWorkers: 1,
		NodeSyncWorkers: 1,
		BufferSize:      64,
		MaxFailedJobs:   10,
	})
	container.SetAsyncDispatcher(pool)

	ctx := context.Background()
	pool.Start(ctx)

	// Seed server & 2 users (user1 quota=2500 -> will exceed after 2x rate; user2 quota=100000 -> will NOT exceed).
	srv := &model.Server{
		Type: model.ProtocolVLESS, Name: "Edge-1", Rate: 2.0, Host: "edge.example.com", Port: "443", ServerPort: 443,
	}
	if err := db.Create(srv).Error; err != nil {
		t.Fatalf("create server: %v", err)
	}

	tok1, _ := crypto.GenerateSubToken()
	tok2, _ := crypto.GenerateSubToken()
	exp := time.Now().Add(12 * time.Hour).Unix() // expires within 24h for remind test!
	gid := int64(1)
	u1 := &model.User{
		Email: "exceed@example.com", Password: "x", UUID: crypto.GenerateUUID(), Token: tok1,
		GroupID: &gid, TransferEnable: 2500, RemindExpire: true, RemindTraffic: true, ExpiredAt: &exp,
	}
	u2 := &model.User{
		Email: "normal@example.com", Password: "x", UUID: crypto.GenerateUUID(), Token: tok2,
		GroupID: &gid, TransferEnable: 10000, RemindExpire: false, RemindTraffic: true, ExpiredAt: &exp,
	}
	db.Create(u1)
	db.Create(u2)
	// Explicitly persist remind_expire=false (GORM omits bool false when column has default:true).
	db.Model(&model.User{}).Where("id = ?", u2.ID).Update("remind_expire", false)

	// Push 2 traffic batches at rate 2.0x.
	pool.EnqueueTraffic(srv, 2.0, map[int64][2]int64{
		u1.ID: {500, 1000}, // scaled: u=1000, d=2000 (total 3000 >= 2500 quota!)
		u2.ID: {1000, 3500}, // scaled: u=2000, d=7000 (total 9000 = 90% of 10000!)
	})
	pool.EnqueueTraffic(srv, 2.0, map[int64][2]int64{
		u1.ID: {100, 200}, // scaled: +200, +400 -> total u=1200, d=2400
	})

	// Gracefully stop pool to drain both traffic & stat queues deterministically.
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pool.Stop(stopCtx)

	// Verify user scaled traffic increments.
	var r1, r2 model.User
	db.First(&r1, u1.ID)
	db.First(&r2, u2.ID)
	if r1.U != 1200 || r1.D != 2400 {
		t.Fatalf("expected u1 scaled u=1200 d=2400, got u=%d d=%d", r1.U, r1.D)
	}
	if r2.U != 2000 || r2.D != 7000 {
		t.Fatalf("expected u2 scaled u=2000 d=7000, got u=%d d=%d", r2.U, r2.D)
	}

	// Verify server RAW unscaled bytes: u = 500+1000+100 = 1600, d = 1000+3500+200 = 4700!
	var rSrv model.Server
	db.First(&rSrv, srv.ID)
	if rSrv.U != 1600 || rSrv.D != 4700 {
		t.Fatalf("expected server raw u=1600 d=4700, got u=%d d=%d", rSrv.U, rSrv.D)
	}

	// Verify daily v2_stat_user and v2_stat_server upserts.
	var su1 model.StatUser
	if err := db.Where("user_id = ?", u1.ID).First(&su1).Error; err != nil {
		t.Fatalf("expected StatUser for u1: %v", err)
	}
	if su1.U != 1200 || su1.D != 2400 || su1.ServerRate != 2.0 {
		t.Fatalf("unexpected StatUser u1: %+v", su1)
	}
	var ss model.StatServer
	if err := db.Where("server_id = ?", srv.ID).First(&ss).Error; err != nil {
		t.Fatalf("expected StatServer: %v", err)
	}
	if ss.U != 1600 || ss.D != 4700 {
		t.Fatalf("unexpected StatServer: %+v", ss)
	}

	// Verify queue stats observability.
	stats := pool.QueueStats()
	if len(stats) != 5 || stats[0].Processed != 2 || stats[1].Processed != 2 {
		t.Fatalf("unexpected queue stats: %+v", stats)
	}

	// Verify Scheduler.CheckTrafficExceeded pops traffic:pending_check and removes ONLY u1!
	sched := NewScheduler(db, store, container, pool)
	exceededCnt, err := sched.CheckTrafficExceeded(ctx)
	if err != nil || exceededCnt != 1 {
		t.Fatalf("expected 1 traffic-exceeded user, got %d (err=%v)", exceededCnt, err)
	}
	if len(spyNS.removed) != 1 || spyNS.removed[0] != u1.ID {
		t.Fatalf("expected node remove delta for u1 (%d), got %+v", u1.ID, spyNS.removed)
	}

	// Verify CleanupOnlineStatus zeroes stale online_count.
	stale := model.NewFlexibleTime(time.Now().UTC().Add(-20 * time.Minute))
	cnt := 3
	db.Model(&model.User{}).Where("id = ?", u2.ID).Updates(map[string]any{"online_count": cnt, "last_online_at": stale})
	cleaned, err := sched.CleanupOnlineStatus(ctx, 10*time.Minute)
	if err != nil || cleaned != 1 {
		t.Fatalf("expected 1 stale online_count cleaned, got %d (err=%v)", cleaned, err)
	}

	// Verify SendRemindMails sends 1 expire reminder (u1) + 1 80-99% traffic reminder (u2) and dedupes on second run!
	pool2 := NewWorkerPool(db, store, container, DefaultWorkerPoolConfig())
	container.SetAsyncDispatcher(pool2)
	pool2.Start(ctx)
	_ = container.Setting.Set(ctx, "remind_mail_enable", true)

	sent1, err := sched.SendRemindMails(ctx, time.Now().UTC())
	if err != nil || sent1 != 2 {
		t.Fatalf("expected 2 remind emails (1 expire + 1 traffic), got %d (err=%v)", sent1, err)
	}
	sent2, err := sched.SendRemindMails(ctx, time.Now().UTC())
	if err != nil || sent2 != 0 {
		t.Fatalf("expected 0 duplicate remind emails on second run, got %d (err=%v)", sent2, err)
	}
	pool2.Stop(ctx)

	// Verify Scheduler Start / Status / Stop lifecycle.
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("sched.Start failed: %v", err)
	}
	st := sched.Status(ctx)
	if !st.Running || !st.Healthy || len(st.Jobs) < 9 {
		t.Fatalf("unexpected scheduler status: %+v", st)
	}
	sched.Stop()

	// Verify failed job ring buffer bounding & newest-first ordering.
	for i := 0; i < 15; i++ {
		pool.recordFailure(QueueEmail, "to=test", "smtp timeout")
	}
	failed := pool.FailedJobs(20)
	if len(failed) != 10 || failed[0].ID != 15 || failed[9].ID != 6 {
		t.Fatalf("expected bounded 10 newest failed jobs (15..6), got len=%d first=%+v", len(failed), failed)
	}
}
