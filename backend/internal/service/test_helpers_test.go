package service

import (
	"context"
	"sync"
	"testing"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/cache"
	"yabox/pkg/crypto"
	"yabox/pkg/mailer"
)

type mockMailer struct {
	mu       sync.Mutex
	sent     []mailer.Message
	lastCfg  mailer.Config
	failErr  error
}

func (m *mockMailer) Send(_ context.Context, cfg mailer.Config, msg mailer.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastCfg = cfg
	m.sent = append(m.sent, msg)
	if m.failErr != nil {
		return mailer.SanitizeError(m.failErr, cfg.Password)
	}
	return nil
}

type nodeSyncEvent struct {
	Kind       string
	UserID     int64
	Action     string
	OldGroupID *int64
}

type recordingNodeSync struct {
	mu     sync.Mutex
	events []nodeSyncEvent
}

func (r *recordingNodeSync) NotifyUserDelta(_ context.Context, userID int64, action string, oldGroupID *int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, nodeSyncEvent{Kind: "user_delta", UserID: userID, Action: action, OldGroupID: oldGroupID})
}
func (r *recordingNodeSync) NotifyServerConfig(context.Context, int64)   {}
func (r *recordingNodeSync) NotifyServerFullSync(context.Context, int64) {}
func (r *recordingNodeSync) NotifyMachineNodes(context.Context, int64)   {}

func newTestEnv(t *testing.T) (*Container, *gorm.DB, *mockMailer, *recordingNodeSync) {
	t.Helper()
	db, err := database.Open(config.DatabaseConfig{
		Driver:      "sqlite",
		DSN:         ":memory:",
		TablePrefix: "v2_",
		LogLevel:    "silent",
	})
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close(db) })
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}

	cfg := config.Default()
	_ = cfg.Normalize()
	store := cache.NewMemoryStore("test:")
	t.Cleanup(func() { _ = store.Close() })

	mm := &mockMailer{}
	ns := &recordingNodeSync{}
	c := NewContainer(db, store, cfg, mm)
	c.SetNodeSync(ns)
	return c, db, mm, ns
}

func seedUser(t *testing.T, db *gorm.DB, email, rawPass string) *model.User {
	t.Helper()
	norm, err := crypto.NormalizeEmail(email)
	if err != nil {
		t.Fatalf("normalize email: %v", err)
	}
	h, err := crypto.HashPassword(rawPass)
	if err != nil {
		t.Fatalf("hash pass: %v", err)
	}
	tok, _ := crypto.GenerateSubToken()
	zero := int64(0)
	u := &model.User{
		Email:         norm,
		Password:      h,
		UUID:          crypto.GenerateUUID(),
		Token:         tok,
		RemindExpire:  true,
		RemindTraffic: true,
		ExpiredAt:     &zero,
	}
	if err := db.Create(u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

func seedPlan(t *testing.T, db *gorm.DB, name string, groupID int64, gb int64, prices map[string]int64) *model.Plan {
	t.Helper()
	gid := groupID
	gbVal := gb
	rm := model.ResetMethodFirstDayMonth
	p := &model.Plan{
		Name:               name,
		GroupID:            &gid,
		TransferEnable:     &gbVal,
		Sell:               true,
		Show:               true,
		Renew:              true,
		ResetTrafficMethod: &rm,
	}
	p.SetPricesFromCents(prices)
	if err := db.Create(p).Error; err != nil {
		t.Fatalf("create plan: %v", err)
	}
	// Clear SQL default:0 on capacity_limit so seeded plans default to unlimited (NULL).
	if err := db.Model(&model.Plan{}).Where("id = ?", p.ID).Update("capacity_limit", nil).Error; err != nil {
		t.Fatalf("clear plan capacity_limit: %v", err)
	}
	p.CapacityLimit = nil
	return p
}
