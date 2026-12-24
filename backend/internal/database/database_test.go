package database_test

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
)

func openTestSQLite(t *testing.T) *config.DatabaseConfig {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	return &config.DatabaseConfig{
		Driver:      "sqlite",
		DSN:         dbPath,
		TablePrefix: "v2_",
		LogLevel:    "silent",
	}
}

func TestSQLitePragmasMigrationsAndAdditiveSafety(t *testing.T) {
	dbCfg := openTestSQLite(t)
	db, err := database.Open(*dbCfg)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer database.Close(db)

	// Verify WAL, foreign_keys, and busy_timeout pragmas.
	var journalMode string
	if err := db.Raw("PRAGMA journal_mode").Scan(&journalMode).Error; err != nil || journalMode != "wal" {
		t.Fatalf("PRAGMA journal_mode = %q (err=%v), want wal", journalMode, err)
	}
	var fk int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&fk).Error; err != nil || fk != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d (err=%v), want 1", fk, err)
	}
	var busy int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&busy).Error; err != nil || busy < 30000 {
		t.Fatalf("PRAGMA busy_timeout = %d (err=%v), want >= 30000", busy, err)
	}

	// Simulate a pre-existing legacy Xboard v2_ticket table missing last_reply_user_id.
	if err := db.Exec(`
		CREATE TABLE v2_ticket (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			subject VARCHAR(255) NOT NULL,
			level INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 0,
			reply_status INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)
	`).Error; err != nil {
		t.Fatalf("create legacy v2_ticket failed: %v", err)
	}
	if err := db.Exec(`
		INSERT INTO v2_ticket (user_id, subject, level, status, reply_status, created_at, updated_at)
		VALUES (7, 'Existing Ticket', 1, 0, 0, 1700000000, 1700000000)
	`).Error; err != nil {
		t.Fatalf("insert legacy ticket failed: %v", err)
	}

	// Run additive migration.
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	// Confirm missing column was added and existing row was preserved intact.
	if !db.Migrator().HasColumn(&model.Ticket{}, "last_reply_user_id") {
		t.Fatal("expected additive migration to add v2_ticket.last_reply_user_id")
	}
	var existing model.Ticket
	if err := db.First(&existing).Error; err != nil {
		t.Fatalf("failed reading preserved legacy ticket: %v", err)
	}
	if existing.Subject != "Existing Ticket" || existing.CreatedAt != 1700000000 {
		t.Fatalf("legacy ticket mutated unexpectedly: %+v", existing)
	}

	// Verify all required tables exist.
	for _, tbl := range []string{
		"v2_user", "personal_access_tokens", "v2_plan", "v2_order", "v2_payment",
		"v2_coupon", "v2_commission_log", "v2_invite_code", "v2_server",
		"v2_server_group", "v2_server_route", "v2_server_machine",
		"v2_server_machine_load_history", "v2_gift_card_template", "v2_gift_card_code",
		"v2_gift_card_usage", "v2_ticket", "v2_ticket_message", "v2_notice",
		"v2_knowledge", "v2_stat", "v2_stat_user", "v2_stat_server",
		"v2_traffic_reset_logs", "v2_settings", "v2_plugins",
		"v2_subscribe_templates", "v2_mail_templates", "v2_mail_log", "v2_admin_audit_log",
	} {
		if !db.Migrator().HasTable(tbl) {
			t.Errorf("expected table %s to exist after Migrate()", tbl)
		}
	}
}

func TestModelCRUDPlanCentsServerStringIDsAndMixedTimestamps(t *testing.T) {
	db, err := database.Open(*openTestSQLite(t))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer database.Close(db)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	// 1. Plan yuan <-> cents conversion & GiB -> bytes
	gb := int64(100)
	plan := model.Plan{
		Name:           "Pro Plan",
		TransferEnable: &gb,
		Sell:           true,
		Show:           true,
		Renew:          true,
		Tags:           model.StringSlice{"fast", "bgp"},
	}
	plan.SetPricesFromCents(map[string]int64{
		"monthly":     1999,
		"year_price":  18050, // legacy key normalized
		"onetime":     29900,
	})
	if err := db.Create(&plan).Error; err != nil {
		t.Fatalf("create plan failed: %v", err)
	}

	var loadedPlan model.Plan
	if err := db.First(&loadedPlan, plan.ID).Error; err != nil {
		t.Fatalf("load plan failed: %v", err)
	}
	if loadedPlan.Prices["monthly"] != 19.99 || loadedPlan.Prices["yearly"] != 180.5 {
		t.Fatalf("unexpected DB yuan prices: %+v", loadedPlan.Prices)
	}
	cents := loadedPlan.PricesInCents()
	if cents["monthly"] != 1999 || cents["yearly"] != 18050 || cents["onetime"] != 29900 {
		t.Fatalf("unexpected PricesInCents: %+v", cents)
	}
	if loadedPlan.TransferEnableBytes() != 100*(1<<30) {
		t.Fatalf("unexpected TransferEnableBytes: %d", loadedPlan.TransferEnableBytes())
	}

	// 2. StringIDSlice scanning [1,2] and marshaling ["1","2"]
	var ids model.StringIDSlice
	if err := ids.Scan(`[1, 2, "3"]`); err != nil {
		t.Fatalf("StringIDSlice.Scan failed: %v", err)
	}
	marshaled, err := json.Marshal(ids)
	if err != nil || string(marshaled) != `["1","2","3"]` {
		t.Fatalf("StringIDSlice marshal = %s (err=%v), want [\"1\",\"2\",\"3\"]", marshaled, err)
	}

	// 3. Server with explicit created_at (SS2022 key compat) + polymorphic ProtocolSettings
	fixedTS := time.Unix(1710001234, 0).UTC()
	fixedFT := model.NewFlexibleTime(fixedTS)
	cipher := "2022-blake3-aes-256-gcm"
	obfsStr := "http"
	ssServer := model.Server{
		Type:       model.ProtocolShadowsocks,
		Name:       "SS2022 Tokyo",
		GroupIDs:   model.StringIDSlice{"1", "2"},
		RouteIDs:   model.Int64Slice{10, 20},
		Rate:       1.5,
		Host:       "jp.example.com",
		Port:       "443",
		ServerPort: 8443,
		ProtocolSettings: &model.ProtocolSettings{
			Cipher:       &cipher,
			Obfs:         &obfsStr,
			ObfsSettings: model.JSONMap{"host": "cdn.example.com", "path": "/"},
		},
		CertConfig: &model.CertConfig{Mode: "dns", CertDomain: "jp.example.com"},
		Show:       true,
		CreatedAt:  &fixedFT,
	}
	if err := db.Create(&ssServer).Error; err != nil {
		t.Fatalf("create ss server failed: %v", err)
	}

	// Also test Hysteria2 where "tls" AND "obfs" are JSON objects!
	hyVer := 2
	sni := "hy.example.com"
	obfsPass := "salamander-pass"
	hyServer := model.Server{
		Type:       model.ProtocolHysteria,
		Name:       "Hy2 SG",
		GroupIDs:   model.StringIDSlice{"2"},
		Rate:       1.0,
		Host:       "sg.example.com",
		Port:       "20000-30000",
		ServerPort: 443,
		ProtocolSettings: &model.ProtocolSettings{
			Version: &hyVer,
			TLS: &model.TLSSettings{
				ServerName:    &sni,
				AllowInsecure: false,
				ECH:           &model.ECHSettings{Enabled: true},
			},
			HysteriaObfs: &model.HysteriaObfs{Open: true, Type: "salamander", Password: &obfsPass},
		},
		Show: true,
	}
	if err := db.Create(&hyServer).Error; err != nil {
		t.Fatalf("create hysteria server failed: %v", err)
	}

	var loadedSS, loadedHy model.Server
	if err := db.First(&loadedSS, ssServer.ID).Error; err != nil {
		t.Fatalf("load ss server failed: %v", err)
	}
	if loadedSS.CreatedAtUnix() != 1710001234 {
		t.Fatalf("CreatedAtUnix() = %d, want 1710001234", loadedSS.CreatedAtUnix())
	}
	if loadedSS.ProtocolSettings == nil || loadedSS.ProtocolSettings.Obfs == nil || *loadedSS.ProtocolSettings.Obfs != "http" {
		t.Fatalf("shadowsocks string obfs lost: %+v", loadedSS.ProtocolSettings)
	}
	if loadedSS.CertConfig.EffectiveMode() != "dns" {
		t.Fatalf("CertConfig.EffectiveMode() = %q, want dns", loadedSS.CertConfig.EffectiveMode())
	}

	if err := db.First(&loadedHy, hyServer.ID).Error; err != nil {
		t.Fatalf("load hysteria server failed: %v", err)
	}
	if loadedHy.ProtocolSettings == nil || loadedHy.ProtocolSettings.HysteriaObfs == nil || !loadedHy.ProtocolSettings.HysteriaObfs.Open {
		t.Fatalf("hysteria object obfs lost: %+v", loadedHy.ProtocolSettings)
	}
	if loadedHy.ProtocolSettings.EffectiveTLSSettings() == nil || loadedHy.ProtocolSettings.EffectiveTLSSettings().ECH == nil || !loadedHy.ProtocolSettings.EffectiveTLSSettings().ECH.Enabled {
		t.Fatalf("hysteria object tls.ech lost: %+v", loadedHy.ProtocolSettings)
	}

	// Cross-dialect JSONContainsString query on SQLite
	cond, args := database.JSONContainsString(db, "group_ids", "2")
	var matched []model.Server
	if err := db.Where(cond, args...).Find(&matched).Error; err != nil {
		t.Fatalf("JSONContainsString query failed: %v", err)
	}
	if len(matched) != 2 {
		t.Fatalf("expected 2 servers in group 2, got %d", len(matched))
	}

	// 4. Mixed timestamps on User (Unix CreatedAt + SQL TIMESTAMP LastOnlineAt) & Upsert on Setting
	onlineFT := model.NewFlexibleTime(time.Unix(1720000000, 0).UTC())
	user := model.User{
		Email:        "alice@example.com",
		Password:     "$2a$10$hash",
		UUID:         "11111111-2222-4333-8444-555555555555",
		Token:        "0123456789abcdef0123456789abcdef",
		LastOnlineAt: &onlineFT,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}
	var loadedUser model.User
	if err := db.First(&loadedUser, user.ID).Error; err != nil {
		t.Fatalf("load user failed: %v", err)
	}
	if loadedUser.CreatedAt <= 0 || loadedUser.LastOnlineAt == nil || loadedUser.LastOnlineAt.Unix() != 1720000000 {
		t.Fatalf("mixed timestamps mismatch: created_at=%d last_online_at=%v", loadedUser.CreatedAt, loadedUser.LastOnlineAt)
	}

	val1 := "initial"
	if err := database.Upsert(db, []string{"name"}, []string{"value", "updated_at"}, &model.Setting{Name: "app_name", Value: &val1}); err != nil {
		t.Fatalf("Upsert #1 failed: %v", err)
	}
	val2 := "updated"
	if err := database.Upsert(db, []string{"name"}, []string{"value", "updated_at"}, &model.Setting{Name: "app_name", Value: &val2}); err != nil {
		t.Fatalf("Upsert #2 failed: %v", err)
	}
	var setting model.Setting
	if err := db.Where("name = ?", "app_name").First(&setting).Error; err != nil || setting.Value == nil || *setting.Value != "updated" {
		t.Fatalf("expected upserted setting value 'updated', got %+v (err=%v)", setting, err)
	}
}

func TestLiveXboardSQLiteNaiveTimestampSS2022Parity(t *testing.T) {
	db, err := database.Open(*openTestSQLite(t))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer database.Close(db)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	// Exact naive Asia/Shanghai DATETIME rows from live Xboard SQLite (xboard-ref-app):
	// Node 1: '2026-12-24 12:48:41' -> Unix 1798087721 -> SS2022-128 key "MzA4YTZjOWE0NTQ4MzIxZg=="
	// Node 3: '2026-12-24 12:49:04' -> Unix 1798087744 -> SS2022-256 key "ZTNlMWQyYmJjYWExMjU0YzAwNmFlNTFkNWIwMTdiNGU="
	if err := db.Exec(`
		INSERT INTO v2_server (id, type, name, rate, host, port, server_port, show, created_at, updated_at) VALUES
		(1, 'shadowsocks', 'Node1', 1.0, 'n1.example.com', '8388', 8388, 1, '2026-12-24 12:48:41', '2026-12-24 12:48:41'),
		(3, 'shadowsocks', 'Node3', 1.0, 'n3.example.com', '8389', 8389, 1, '2026-12-24 12:49:04', '2026-12-24 12:49:04')
	`).Error; err != nil {
		t.Fatalf("seed xboard servers failed: %v", err)
	}

	ss2022Key := func(ts int64, n int) string {
		sum := md5.Sum([]byte(strconv.FormatInt(ts, 10)))
		hexStr := hex.EncodeToString(sum[:])
		return base64.StdEncoding.EncodeToString([]byte(hexStr[:n]))
	}

	var n1, n3 model.Server
	if err := db.First(&n1, 1).Error; err != nil {
		t.Fatalf("load node 1: %v", err)
	}
	if err := db.First(&n3, 3).Error; err != nil {
		t.Fatalf("load node 3: %v", err)
	}
	if n1.CreatedAtUnix() != 1798087721 {
		t.Fatalf("node 1 CreatedAtUnix() = %d, want 1798087721", n1.CreatedAtUnix())
	}
	if got := ss2022Key(n1.CreatedAtUnix(), 16); got != "MzA4YTZjOWE0NTQ4MzIxZg==" {
		t.Fatalf("node 1 SS2022-128 key = %q, want MzA4YTZjOWE0NTQ4MzIxZg==", got)
	}
	if n3.CreatedAtUnix() != 1798087744 {
		t.Fatalf("node 3 CreatedAtUnix() = %d, want 1798087744", n3.CreatedAtUnix())
	}
	if got := ss2022Key(n3.CreatedAtUnix(), 32); got != "ZTNlMWQyYmJjYWExMjU0YzAwNmFlNTFkNWIwMTdiNGU=" {
		t.Fatalf("node 3 SS2022-256 key = %q, want ZTNlMWQyYmJjYWExMjU0YzAwNmFlNTFkNWIwMTdiNGU=", got)
	}
}

func TestQueryAllowlistRejectionAndFilters(t *testing.T) {
	db, err := database.Open(*openTestSQLite(t))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer database.Close(db)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	plan1 := int64(1)
	users := []model.User{
		{Email: "alice@example.com", Password: "h", UUID: "u1", Token: "t1", Balance: 500, PlanID: &plan1, U: 100, D: 200},
		{Email: "bob@example.com", Password: "h", UUID: "u2", Token: "t2", Balance: 1500, PlanID: nil, U: 500, D: 500},
		{Email: "charlie@test.org", Password: "h", UUID: "u3", Token: "t3", Balance: 2500, PlanID: &plan1, U: 10, D: 20},
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatalf("seed user failed: %v", err)
		}
	}

	qCfg := database.QueryConfig{
		AllowedFilters: map[string]string{
			"email":      "email",
			"balance":    "balance",
			"plan_id":    "plan_id",
			"total_used": "(u + d)",
		},
		AllowedSorts: map[string]string{
			"id":      "id",
			"balance": "balance",
		},
		SearchColumns: []string{"email"},
		DefaultSort:   "id ASC",
	}

	// 1. Valid filter + sort
	items, total, err := database.Paginate[model.User](db, database.PageParams{
		Page:    1,
		PerPage: 10,
		Sort:    "balance:desc",
		Filters: []database.FilterRule{
			{Field: "balance", Op: "gte", Value: 500},
			{Field: "plan_id", Op: "notnull"},
		},
	}, qCfg)
	if err != nil {
		t.Fatalf("valid Paginate failed: %v", err)
	}
	if total != 2 || len(items) != 2 || items[0].Email != "charlie@test.org" {
		t.Fatalf("unexpected paginate result: total=%d items=%+v", total, items)
	}

	// 2. Test IN, null, contains, OR logic
	items, total, err = database.Paginate[model.User](db, database.PageParams{
		Page:    1,
		PerPage: 10,
		Filters: []database.FilterRule{
			{Field: "plan_id", Op: "null"},
			{Field: "email", Op: "contains", Value: "charlie", Logic: "or"},
		},
	}, qCfg)
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("OR/null/contains failed: total=%d len=%d err=%v", total, len(items), err)
	}

	items, total, err = database.Paginate[model.User](db, database.PageParams{
		Page:    1,
		PerPage: 10,
		Filters: []database.FilterRule{
			{Field: "balance", Op: "in", Value: []int{500, 2500}},
		},
	}, qCfg)
	if err != nil || total != 2 {
		t.Fatalf("IN filter failed: total=%d err=%v", total, err)
	}

	// 3. STRICT allowlist rejection for SQL injection & non-allowlisted columns!
	_, _, err = database.Paginate[model.User](db, database.PageParams{
		Filters: []database.FilterRule{
			{Field: "password", Op: "eq", Value: "h"},
		},
	}, qCfg)
	if !errors.Is(err, database.ErrInvalidFilterField) {
		t.Fatalf("expected ErrInvalidFilterField for 'password', got %v", err)
	}

	_, _, err = database.Paginate[model.User](db, database.PageParams{
		Filters: []database.FilterRule{
			{Field: "1=1; DROP TABLE v2_user--", Op: "eq", Value: 1},
		},
	}, qCfg)
	if !errors.Is(err, database.ErrInvalidFilterField) {
		t.Fatalf("expected ErrInvalidFilterField for SQL injection attempt, got %v", err)
	}

	_, _, err = database.Paginate[model.User](db, database.PageParams{
		Filters: []database.FilterRule{
			{Field: "email", Op: "regex_exec", Value: ".*"},
		},
	}, qCfg)
	if !errors.Is(err, database.ErrInvalidFilterOp) {
		t.Fatalf("expected ErrInvalidFilterOp, got %v", err)
	}

	_, _, err = database.Paginate[model.User](db, database.PageParams{
		Sort: "password:desc",
	}, qCfg)
	if !errors.Is(err, database.ErrInvalidSortField) {
		t.Fatalf("expected ErrInvalidSortField for 'password:desc', got %v", err)
	}

	_, _, err = database.Paginate[model.User](db, database.PageParams{
		Sort: "balance:sideways",
	}, qCfg)
	if !errors.Is(err, database.ErrInvalidSortDir) {
		t.Fatalf("expected ErrInvalidSortDir, got %v", err)
	}
}
