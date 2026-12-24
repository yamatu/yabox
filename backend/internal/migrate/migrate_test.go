package migrate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/internal/protocol"
	"yabox/pkg/crypto"
)

func openTestSQLite(t *testing.T, name string) (*gorm.DB, string) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), name)
	db, err := database.Open(config.DatabaseConfig{
		Driver:      "sqlite",
		DSN:         dsn,
		TablePrefix: "v2_",
		LogLevel:    "silent",
	})
	if err != nil {
		t.Fatalf("open sqlite %s: %v", name, err)
	}
	t.Cleanup(func() { _ = database.Close(db) })
	return db, dsn
}

func makePHP2yHash(t *testing.T, plain string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	// Convert Go's $2a$ prefix to PHP's $2y$ prefix (cryptographically identical in bcrypt).
	return "$2y$" + strings.TrimPrefix(string(h), "$2a$")
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func strPtr(s string) *string    { return &s }
func intPtr(i int) *int          { return &i }
func int64Ptr(i int64) *int64    { return &i }
func boolPtr(b bool) *bool       { return &b }
func float64Ptr(f float64) *float64 { return &f }

// TestConfigExampleYAMLSyncsWithConfigLoad ensures deploy/config.example.yaml stays
// 100% synced with internal/config.Load() and preserves zero-fingerprint defaults.
func TestConfigExampleYAMLSyncsWithConfigLoad(t *testing.T) {
	cfgPath := filepath.Join("..", "..", "..", "deploy", "config.example.yaml")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load(%s) failed: %v", cfgPath, err)
	}
	if !cfg.Stealth.HideConsoleAs404 || !cfg.Stealth.NeutralNotFound {
		t.Fatalf("expected stealth defaults HideConsoleAs404=true and NeutralNotFound=true")
	}
	if cfg.LegacyBridge.NodeBridge.Enabled || cfg.LegacyBridge.SubBridge.Enabled {
		t.Fatalf("legacy bridges MUST be disabled by default in config.example.yaml")
	}
	if len(cfg.Auth.JWTSecret) != 64 || strings.Contains(cfg.Auth.JWTSecret, "CHANGE_ME") {
		t.Fatalf("expected auto-generated 64-hex jwt_secret, got %q", cfg.Auth.JWTSecret)
	}
	if len(cfg.Stealth.FaviconSeed) != 32 || strings.Contains(cfg.Stealth.FaviconSeed, "CHANGE_ME") {
		t.Fatalf("expected auto-generated 32-hex favicon_seed, got %q", cfg.Stealth.FaviconSeed)
	}
	if cfg.Database.TablePrefix != "v2_" {
		t.Fatalf("expected table_prefix v2_, got %q", cfg.Database.TablePrefix)
	}
}

// TestModeAInspectAndInPlaceUpgrade verifies Mode A read-only inspection, pre-upgrade backup,
// safe additive schema upgrade, legacy column evolution, and SS2022 timestamp immutability.
func TestModeAInspectAndInPlaceUpgrade(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestSQLite(t, "legacy-xboard.sqlite")

	// Construct a realistic older Xboard SQLite schema missing newer tables & columns:
	// - has Laravel `migrations` table
	// - v2_user with $2y$, md5, md5salt, sha256salt hashes; active user missing next_reset_at
	// - v2_order with legacy `refund_amount` (no `surplus_credit`) and `month_price` period
	// - v2_ticket WITHOUT `last_reply_user_id` (pre-2026-04 inverted reply_status: 0=replied, 1=waiting)
	// - v2_server with SS2022 created_at, VLESS Reality lacking utls, Trojan with root server_name
	// - v2_settings with legacy `subscribe_template_clash`
	stmts := []string{
		`CREATE TABLE migrations (id INTEGER PRIMARY KEY, migration TEXT NOT NULL, batch INTEGER NOT NULL)`,
		`CREATE TABLE v2_user (
			id INTEGER PRIMARY KEY,
			email TEXT NOT NULL UNIQUE,
			password TEXT NOT NULL,
			password_algo TEXT,
			password_salt TEXT,
			balance INTEGER NOT NULL DEFAULT 0,
			commission_balance INTEGER NOT NULL DEFAULT 0,
			u INTEGER NOT NULL DEFAULT 0,
			d INTEGER NOT NULL DEFAULT 0,
			transfer_enable INTEGER NOT NULL DEFAULT 0,
			banned INTEGER NOT NULL DEFAULT 0,
			is_admin INTEGER NOT NULL DEFAULT 0,
			is_staff INTEGER NOT NULL DEFAULT 0,
			uuid TEXT NOT NULL,
			group_id INTEGER,
			plan_id INTEGER,
			token TEXT NOT NULL,
			expired_at INTEGER,
			next_reset_at INTEGER,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_plan (
			id INTEGER PRIMARY KEY,
			group_id INTEGER,
			transfer_enable INTEGER,
			name TEXT NOT NULL,
			month_price INTEGER,
			year_price INTEGER,
			show INTEGER NOT NULL DEFAULT 1,
			renew INTEGER NOT NULL DEFAULT 1,
			reset_traffic_method INTEGER DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_order (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL,
			plan_id INTEGER NOT NULL,
			type INTEGER NOT NULL,
			period TEXT NOT NULL,
			trade_no TEXT NOT NULL UNIQUE,
			total_amount INTEGER NOT NULL,
			refund_amount INTEGER,
			status INTEGER NOT NULL DEFAULT 0,
			commission_status INTEGER NOT NULL DEFAULT 0,
			commission_balance INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_ticket (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL,
			subject TEXT NOT NULL,
			level INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 0,
			reply_status INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_ticket_message (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL,
			ticket_id INTEGER NOT NULL,
			message TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_server (
			id INTEGER PRIMARY KEY,
			type TEXT NOT NULL,
			code TEXT,
			parent_id INTEGER,
			group_ids TEXT,
			route_ids TEXT,
			name TEXT NOT NULL,
			rate REAL NOT NULL DEFAULT 1.0,
			host TEXT NOT NULL,
			port TEXT NOT NULL,
			server_port INTEGER NOT NULL,
			protocol_settings TEXT,
			show INTEGER NOT NULL DEFAULT 1,
			created_at TIMESTAMP,
			updated_at TIMESTAMP
		)`,
		`CREATE TABLE v2_settings (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			value TEXT,
			created_at TIMESTAMP,
			updated_at TIMESTAMP
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("exec ddl failed: %v\nSQL: %s", err, s)
		}
	}

	phpHash := makePHP2yHash(t, "AdminPass!2026")
	md5Hash := md5Hex("md5pass")
	md5SaltHash := md5Hex("saltedpass" + "s4lt")
	futureExp := time.Now().Add(60 * 24 * time.Hour).Unix()

	if err := db.Exec(`INSERT INTO v2_plan (id, group_id, transfer_enable, name, month_price, year_price, show, renew, reset_traffic_method, created_at, updated_at)
		VALUES (1, 1, 200, 'Pro Plan', 2990, 29900, 1, 1, 0, 1700000000, 1700000000)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO v2_user (id, email, password, password_algo, password_salt, balance, transfer_enable, banned, is_admin, uuid, group_id, plan_id, token, expired_at, next_reset_at, created_at, updated_at)
		VALUES
		(1, 'admin@example.com', ?, NULL, NULL, 5000, 214748364800, 0, 1, '11111111-1111-4111-8111-111111111111', 1, 1, 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', ?, NULL, 1700000000, 1700000000),
		(2, 'legacy1@example.com', ?, 'md5', NULL, 1000, 107374182400, 0, 0, '22222222-2222-4222-8222-222222222222', 1, 1, 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', ?, NULL, 1700000100, 1700000100),
		(3, 'legacy2@example.com', ?, 'md5salt', 's4lt', 0, 0, 0, 0, '33333333-3333-4333-8333-333333333333', 1, NULL, 'cccccccccccccccccccccccccccccccc', 0, NULL, 1700000200, 1700000200)`,
		phpHash, futureExp, md5Hash, futureExp, md5SaltHash).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO v2_order (id, user_id, plan_id, type, period, trade_no, total_amount, refund_amount, status, created_at, updated_at)
		VALUES (10, 2, 1, 3, 'month_price', 'ORD202601010001', 1500, 450, 3, 1700001000, 1700001000)`).Error; err != nil {
		t.Fatal(err)
	}
	// Pre-2026-04 ticket: reply_status=1 meant waiting, 0 meant replied.
	if err := db.Exec(`INSERT INTO v2_ticket (id, user_id, subject, level, status, reply_status, created_at, updated_at)
		VALUES (5, 2, 'Need help', 1, 0, 1, 1700002000, 1700002000)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO v2_ticket_message (id, user_id, ticket_id, message, created_at, updated_at)
		VALUES (1, 2, 5, 'Hello support', 1700002000, 1700002000)`).Error; err != nil {
		t.Fatal(err)
	}

	const ssCreatedUnix int64 = 1704067200 // 2024-01-01T00:00:00Z
	ssCreatedTS := time.Unix(ssCreatedUnix, 0).In(model.DBLocation()).Format("2006-01-02 15:04:05")
	if err := db.Exec(`INSERT INTO v2_server (id, type, group_ids, name, rate, host, port, server_port, protocol_settings, show, created_at, updated_at)
		VALUES
		(1, 'shadowsocks', '["1"]', 'SS2022 Node', 1.0, 'ss.example.com', '8388', 8388, '{"cipher":"2022-blake3-aes-128-gcm"}', 1, ?, ?),
		(2, 'vless', '["1"]', 'VLESS Reality', 1.0, 'vl.example.com', '443', 443, '{"tls":2,"network":"tcp","reality_settings":{"server_name":"www.apple.com","public_key":"pub","private_key":"priv","short_id":"abcd"}}', 1, ?, ?),
		(3, 'trojan', '["1"]', 'Trojan Legacy', 1.0, 'tr.example.com', '443', 443, '{"tls":1,"server_name":"tr.example.com","allow_insecure":true}', 1, ?, ?)`,
		ssCreatedTS, ssCreatedTS, ssCreatedTS, ssCreatedTS, ssCreatedTS, ssCreatedTS).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO v2_settings (id, name, value) VALUES (1, 'subscribe_template_clash', 'port: 7890\nmode: rule')`).Error; err != nil {
		t.Fatal(err)
	}

	// 1. Run Inspector.
	inspector := NewInspector()
	rep, err := inspector.InspectDB(ctx, db, "v2_")
	if err != nil {
		t.Fatalf("InspectDB failed: %v", err)
	}
	if !rep.Ready {
		t.Fatalf("expected Ready=true, got errors: %v", rep.Errors)
	}
	if rep.PasswordAlgos["bcrypt-$2y$"] != 1 || rep.PasswordAlgos["md5"] != 1 || rep.PasswordAlgos["md5salt"] != 1 {
		t.Fatalf("unexpected password algos breakdown: %+v", rep.PasswordAlgos)
	}
	if rep.PlanPriceFormat != PlanPriceFormatLegacyCents {
		t.Fatalf("expected PlanPriceFormat=%s, got %s", PlanPriceFormatLegacyCents, rep.PlanPriceFormat)
	}
	if !rep.HasLegacyRefundAmount {
		t.Fatalf("expected HasLegacyRefundAmount=true")
	}
	if !rep.TicketNeedsReplyInversion {
		t.Fatalf("expected TicketNeedsReplyInversion=true")
	}
	if !rep.HasLegacySubTemplates {
		t.Fatalf("expected HasLegacySubTemplates=true")
	}
	if rep.MissingNextResetAtCount != 2 {
		t.Fatalf("expected MissingNextResetAtCount=2, got %d", rep.MissingNextResetAtCount)
	}

	// 2. Mode A dry-run upgrade must not mutate DB.
	importer := NewImporter()
	dryRep, err := importer.UpgradeInPlace(ctx, db, UpgradeOptions{
		TablePrefix: "v2_",
		DryRun:      true,
		FixResetAt:  true,
	})
	if err != nil {
		t.Fatalf("UpgradeInPlace dry-run failed: %v", err)
	}
	if len(dryRep.StepsApplied) == 0 {
		t.Fatalf("expected planned steps in dry-run")
	}
	if db.Migrator().HasTable("v2_admin_audit_log") {
		t.Fatalf("dry-run must not create v2_admin_audit_log")
	}

	// 3. Mode A real additive upgrade with pre-upgrade backup.
	backupFile := filepath.Join(t.TempDir(), "pre-yabox.jsonl.gz")
	upRep, err := importer.UpgradeInPlace(ctx, db, UpgradeOptions{
		TablePrefix: "v2_",
		DryRun:      false,
		BackupPath:  backupFile,
		FixResetAt:  true,
	})
	if err != nil {
		t.Fatalf("UpgradeInPlace failed: %v", err)
	}
	if upRep.BackupCreated != backupFile {
		t.Fatalf("expected BackupCreated=%s, got %s", backupFile, upRep.BackupCreated)
	}
	if info, err := os.Stat(backupFile); err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty backup file, err=%v", err)
	}

	// Verify plan cent columns converted to prices JSON yuan (29.90, 299.00).
	var plan model.Plan
	if err := db.First(&plan, 1).Error; err != nil {
		t.Fatalf("load upgraded plan: %v", err)
	}
	cents := plan.PricesInCents()
	if cents[model.PeriodMonthly] != 2990 || cents[model.PeriodYearly] != 29900 {
		t.Fatalf("unexpected plan prices in cents: %+v", cents)
	}

	// Verify order period normalized and refund_amount copied to surplus_credit.
	var ord model.Order
	if err := db.First(&ord, 10).Error; err != nil {
		t.Fatalf("load upgraded order: %v", err)
	}
	if ord.Period != model.PeriodMonthly {
		t.Fatalf("expected normalized period 'monthly', got %q", ord.Period)
	}
	if ord.SurplusCredit == nil || *ord.SurplusCredit != 450 {
		t.Fatalf("expected surplus_credit=450, got %v", ord.SurplusCredit)
	}

	// Verify ticket reply_status inverted (1 -> 0 waiting) and last_reply_user_id backfilled.
	var ticket model.Ticket
	if err := db.First(&ticket, 5).Error; err != nil {
		t.Fatalf("load upgraded ticket: %v", err)
	}
	if ticket.ReplyStatus != model.TicketReplyWaiting {
		t.Fatalf("expected inverted reply_status=0 (waiting), got %d", ticket.ReplyStatus)
	}
	if ticket.LastReplyUserID == nil || *ticket.LastReplyUserID != 2 {
		t.Fatalf("expected last_reply_user_id=2, got %v", ticket.LastReplyUserID)
	}

	// Verify SS2022 server created_at stayed UNTOUCHED and derived key matches exact timestamp.
	var ssSrv model.Server
	if err := db.First(&ssSrv, 1).Error; err != nil {
		t.Fatalf("load ss server: %v", err)
	}
	if ssSrv.CreatedAtUnix() != ssCreatedUnix {
		t.Fatalf("v2_server.created_at was altered! want %d got %d", ssCreatedUnix, ssSrv.CreatedAtUnix())
	}
	expectedSSKey := protocol.DeriveSS2022ServerKey(ssCreatedUnix, 16)
	if got := protocol.DeriveSS2022ServerKeyForServer(&ssSrv, nil); got != expectedSSKey {
		t.Fatalf("SS2022 server_key mismatch: want %s got %s", expectedSSKey, got)
	}

	// Verify VLESS Reality uTLS & Trojan tls_settings normalized without changing created_at.
	var vlessSrv, trojanSrv model.Server
	_ = db.First(&vlessSrv, 2).Error
	_ = db.First(&trojanSrv, 3).Error
	if vlessSrv.ProtocolSettings == nil || vlessSrv.ProtocolSettings.UTLS == nil || !vlessSrv.ProtocolSettings.UTLS.Enabled {
		t.Fatalf("expected VLESS Reality uTLS backfilled, got %+v", vlessSrv.ProtocolSettings)
	}
	if vlessSrv.CreatedAtUnix() != ssCreatedUnix {
		t.Fatalf("VLESS created_at changed: want %d got %d", ssCreatedUnix, vlessSrv.CreatedAtUnix())
	}
	if trojanSrv.ProtocolSettings == nil || trojanSrv.ProtocolSettings.TLSSettings == nil ||
		trojanSrv.ProtocolSettings.TLSSettings.ServerName == nil || *trojanSrv.ProtocolSettings.TLSSettings.ServerName != "tr.example.com" ||
		!trojanSrv.ProtocolSettings.TLSSettings.AllowInsecure {
		t.Fatalf("expected Trojan tls_settings normalized, got %+v", trojanSrv.ProtocolSettings)
	}

	// Verify subscribe_template_clash migrated to v2_subscribe_templates.
	var subTpl model.SubscribeTemplate
	if err := db.Where("name = ?", "clash").First(&subTpl).Error; err != nil {
		t.Fatalf("expected clash subscribe template migrated: %v", err)
	}
	if subTpl.Content == nil || !strings.Contains(*subTpl.Content, "port: 7890") {
		t.Fatalf("unexpected subscribe template content: %v", subTpl.Content)
	}

	// Verify active users now have next_reset_at populated and bcrypt $2y$ still verifies.
	var adminUser model.User
	if err := db.First(&adminUser, 1).Error; err != nil {
		t.Fatal(err)
	}
	if adminUser.NextResetAt == nil || *adminUser.NextResetAt <= time.Now().Unix() {
		t.Fatalf("expected future next_reset_at on active user, got %v", adminUser.NextResetAt)
	}
	if !crypto.VerifyPassword("", "", "AdminPass!2026", adminUser.Password) {
		t.Fatalf("PHP $2y$ password failed verification after upgrade")
	}
}

// TestModeAAndModeB_LiveXboardDockerSnapshot tests against a read-only copy of the
// running Xboard reference SQLite DB if present in %TEMP% (skips gracefully when absent).
func TestModeAAndModeB_LiveXboardDockerSnapshot(t *testing.T) {
	snapshotSrc := filepath.Join(os.TempDir(), "xboard-ref-snapshot.sqlite")
	raw, err := os.ReadFile(snapshotSrc)
	if err != nil {
		t.Skipf("live Xboard snapshot not present at %s (skipping optional live snapshot check)", snapshotSrc)
	}

	// Always operate on an isolated copy inside t.TempDir().
	copiedPath := filepath.Join(t.TempDir(), "xboard-copy.sqlite")
	if err := os.WriteFile(copiedPath, raw, 0o600); err != nil {
		t.Fatalf("copy snapshot: %v", err)
	}

	ctx := context.Background()
	inspector := NewInspector()
	rep, err := inspector.InspectDSN(ctx, InspectRequest{
		Driver:      "sqlite",
		DSN:         copiedPath,
		TablePrefix: "v2_",
	})
	if err != nil {
		t.Fatalf("InspectDSN on live Xboard snapshot failed: %v", err)
	}
	if rep.Driver != "sqlite" {
		t.Fatalf("expected sqlite driver, got %s", rep.Driver)
	}
	if rep.SchemaGeneration != GenerationXboardV2 {
		t.Fatalf("expected schema_generation=%s on Xboard ref DB, got %s", GenerationXboardV2, rep.SchemaGeneration)
	}
	if !rep.Ready {
		t.Fatalf("expected live Xboard snapshot Ready=true, got errors=%v", rep.Errors)
	}

	// Import copied live Xboard snapshot into a fresh Yabox SQLite target with full verification.
	targetDB, _ := openTestSQLite(t, "yabox-from-live.sqlite")
	importer := NewImporter()
	impRep, err := importer.ImportFromDSN(ctx, targetDB, ImportOptions{
		SourceDriver:      "sqlite",
		SourceDSN:         copiedPath,
		SourceTablePrefix: "v2_",
		TargetTablePrefix: "v2_",
		TruncateTarget:    true,
		Verify:            true,
	})
	if err != nil {
		t.Fatalf("Mode B import from live Xboard snapshot failed: %v", err)
	}
	if impRep.Verification == nil || !impRep.Verification.Passed {
		t.Fatalf("expected post-import verification pass, got %+v", impRep.Verification)
	}
	t.Logf("live Xboard snapshot verified: generation=%s present_tables=%d missing_tables=%d users=%d settings=%d imported_tables=%d",
		rep.SchemaGeneration, len(rep.PresentTables), len(rep.MissingTables), rep.TableCounts["v2_user"], rep.TableCounts["v2_settings"], len(impRep.TablesImported))
}

// TestModeBCrossDBImport_UnifiedAndLegacyV2Board17x tests full cross-DB migration across
// all 30 tables PLUS legacy V2Board 1.7.x per-type server table upgrading.
func TestModeBCrossDBImport_UnifiedAndLegacyV2Board17x(t *testing.T) {
	ctx := context.Background()
	srcDB, srcDSN := openTestSQLite(t, "source-v2board-xboard.sqlite")
	dstDB, _ := openTestSQLite(t, "target-yabox.sqlite")

	if err := database.Migrate(srcDB); err != nil {
		t.Fatalf("migrate source: %v", err)
	}

	// Also add legacy V2Board 1.7.x per-type server tables alongside unified v2_server!
	legacyDDL := []string{
		`CREATE TABLE v2_server_shadowsocks (
			id INTEGER PRIMARY KEY,
			group_id TEXT,
			route_id TEXT,
			parent_id INTEGER,
			tags TEXT,
			name TEXT NOT NULL,
			rate REAL NOT NULL DEFAULT 1.0,
			host TEXT NOT NULL,
			port TEXT NOT NULL,
			server_port INTEGER NOT NULL,
			cipher TEXT NOT NULL,
			obfs TEXT,
			obfs_settings TEXT,
			show INTEGER NOT NULL DEFAULT 1,
			sort INTEGER,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_server_vmess (
			id INTEGER PRIMARY KEY,
			group_id TEXT,
			route_id TEXT,
			parent_id INTEGER,
			tags TEXT,
			name TEXT NOT NULL,
			rate REAL NOT NULL DEFAULT 1.5,
			host TEXT NOT NULL,
			port TEXT NOT NULL,
			server_port INTEGER NOT NULL,
			tls INTEGER NOT NULL DEFAULT 1,
			network TEXT NOT NULL,
			networkSettings TEXT,
			tlsSettings TEXT,
			show INTEGER NOT NULL DEFAULT 1,
			sort INTEGER,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_server_trojan (
			id INTEGER PRIMARY KEY,
			group_id TEXT,
			route_id TEXT,
			parent_id INTEGER,
			tags TEXT,
			name TEXT NOT NULL,
			rate REAL NOT NULL DEFAULT 1.0,
			host TEXT NOT NULL,
			port TEXT NOT NULL,
			server_port INTEGER NOT NULL,
			allow_insecure INTEGER NOT NULL DEFAULT 0,
			server_name TEXT,
			network TEXT,
			network_settings TEXT,
			show INTEGER NOT NULL DEFAULT 1,
			sort INTEGER,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE v2_server_hysteria (
			id INTEGER PRIMARY KEY,
			version INTEGER NOT NULL DEFAULT 2,
			group_id TEXT,
			route_id TEXT,
			parent_id INTEGER,
			tags TEXT,
			name TEXT NOT NULL,
			rate REAL NOT NULL DEFAULT 0.5,
			host TEXT NOT NULL,
			port TEXT NOT NULL,
			server_port INTEGER NOT NULL,
			up_mbps INTEGER,
			down_mbps INTEGER,
			obfs TEXT,
			obfs_password TEXT,
			server_name TEXT,
			insecure INTEGER NOT NULL DEFAULT 0,
			show INTEGER NOT NULL DEFAULT 1,
			sort INTEGER,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
	}
	for _, ddl := range legacyDDL {
		if err := srcDB.Exec(ddl).Error; err != nil {
			t.Fatalf("create legacy table failed: %v", err)
		}
	}

	// Seed rich data across core & auxiliary tables with exact historical timestamps & IDs.
	const histTS int64 = 1700000000
	const ssParentUnix int64 = 1705000000
	const legacySSUnix int64 = 1690000000
	ssParentTime := model.NewFlexibleTime(time.Unix(ssParentUnix, 0).UTC())
	ssChildTime := model.NewFlexibleTime(time.Unix(ssParentUnix+999, 0).UTC())

	phpHash := makePHP2yHash(t, "S3cretPass!")
	salt := "ab12cd34"
	md5SaltHash := md5Hex("LegacyPass!" + salt)

	txSeed := srcDB.Session(&gorm.Session{SkipHooks: true})
	mustCreate := func(v any) {
		t.Helper()
		if err := txSeed.Create(v).Error; err != nil {
			t.Fatalf("seed %T failed: %v", v, err)
		}
	}

	mustCreate(&model.ServerGroup{ID: 1, Name: "VIP Group", CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.ServerGroup{ID: 2, Name: "Basic Group", CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.ServerRoute{ID: 1, Remarks: "Block Ads", Match: model.StringSlice{"geosite:category-ads"}, Action: "block", CreatedAt: histTS, UpdatedAt: histTS})

	plan1 := &model.Plan{
		ID:             1,
		GroupID:        int64Ptr(1),
		TransferEnable: int64Ptr(500),
		Name:           "Enterprise Plan",
		Prices:         model.PlanPrices{model.PeriodMonthly: 39.99, model.PeriodYearly: 399.00},
		Sell:           true,
		Show:           true,
		Renew:          true,
		Tags:           model.StringSlice{"fast", "iepl"},
		CreatedAt:      histTS,
		UpdatedAt:      histTS,
	}
	mustCreate(plan1)

	user1 := &model.User{
		ID:                10,
		Email:             "alice@example.com",
		Password:          phpHash,
		Balance:           12500,
		CommissionBalance: 3400,
		U:                 1024 * 1024 * 50,
		D:                 1024 * 1024 * 250,
		TransferEnable:    500 * (1 << 30),
		IsAdmin:           true,
		UUID:              "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		GroupID:           int64Ptr(1),
		PlanID:            int64Ptr(1),
		Token:             "0123456789abcdef0123456789abcdef",
		ExpiredAt:         int64Ptr(1893456000),
		NextResetAt:       int64Ptr(1800000000),
		CreatedAt:         histTS,
		UpdatedAt:         histTS + 50,
	}
	user2 := &model.User{
		ID:                11,
		InviteUserID:      int64Ptr(10),
		Email:             "bob@example.com",
		Password:          md5SaltHash,
		PasswordAlgo:      strPtr("md5salt"),
		PasswordSalt:      &salt,
		Balance:           500,
		U:                 1000,
		D:                 2000,
		TransferEnable:    100 * (1 << 30),
		UUID:              "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		GroupID:           int64Ptr(2),
		PlanID:            int64Ptr(1),
		Token:             "fedcba9876543210fedcba9876543210",
		ExpiredAt:         int64Ptr(1893456000),
		CreatedAt:         histTS + 10,
		UpdatedAt:         histTS + 60,
	}
	mustCreate(user1)
	mustCreate(user2)

	machine1 := &model.ServerMachine{
		ID:        1,
		Name:      "Tokyo Host 01",
		Token:     "machinetoken0123456789abcdef0123456789abcdef0123456789abcdef0123",
		IsActive:  true,
		CreatedAt: &ssParentTime,
		UpdatedAt: &ssParentTime,
	}
	mustCreate(machine1)
	mustCreate(&model.ServerMachineLoadHistory{
		ID:         1,
		MachineID:  1,
		CPU:        24.5,
		MemTotal:   8 << 30,
		MemUsed:    2 << 30,
		DiskTotal:  80 << 30,
		DiskUsed:   10 << 30,
		RecordedAt: ssParentUnix,
		CreatedAt:  &ssParentTime,
		UpdatedAt:  &ssParentTime,
	})

	// Unified SS2022 parent + child relay (child inherits parent's created_at for SS2022 key).
	ssParent := &model.Server{
		ID:               1,
		Type:             model.ProtocolShadowsocks,
		MachineID:        int64Ptr(1),
		GroupIDs:         model.StringIDSlice{"1", "2"},
		RouteIDs:         model.Int64Slice{1},
		Name:             "SS2022 Parent",
		Rate:             1.0,
		Host:             "jp1.example.com",
		Port:             "8388",
		ServerPort:       8388,
		ProtocolSettings: &model.ProtocolSettings{Cipher: strPtr("2022-blake3-chacha20-poly1305")},
		Show:             true,
		Enabled:          boolPtr(true),
		CreatedAt:        &ssParentTime,
		UpdatedAt:        &ssParentTime,
	}
	ssChild := &model.Server{
		ID:               2,
		Type:             model.ProtocolShadowsocks,
		ParentID:         int64Ptr(1),
		GroupIDs:         model.StringIDSlice{"1"},
		Name:             "SS2022 Relay",
		Rate:             2.0,
		Host:             "relay.example.com",
		Port:             "18388",
		ServerPort:       8388,
		ProtocolSettings: &model.ProtocolSettings{Cipher: strPtr("2022-blake3-chacha20-poly1305")},
		Show:             true,
		Enabled:          boolPtr(true),
		CreatedAt:        &ssChildTime,
		UpdatedAt:        &ssChildTime,
	}
	mustCreate(ssParent)
	mustCreate(ssChild)

	// Legacy V2Board 1.7.x split server rows (including SS2022 parent+child in v2_server_shadowsocks!).
	if err := srcDB.Exec(`INSERT INTO v2_server_shadowsocks (id, group_id, route_id, parent_id, tags, name, rate, host, port, server_port, cipher, obfs, show, created_at, updated_at)
		VALUES
		(10, '["1","2"]', '[1]', NULL, '["legacy"]', 'Legacy SS2022 Parent', 1.0, 'old-ss.example.com', '9001', 9001, '2022-blake3-aes-128-gcm', NULL, 1, ?, ?),
		(11, '["1"]', NULL, 10, '["relay"]', 'Legacy SS2022 Child', 1.5, 'old-ss-relay.example.com', '19001', 9001, '2022-blake3-aes-128-gcm', NULL, 1, ?, ?)`,
		legacySSUnix, legacySSUnix, legacySSUnix+500, legacySSUnix+500).Error; err != nil {
		t.Fatal(err)
	}
	if err := srcDB.Exec(`INSERT INTO v2_server_vmess (id, group_id, name, rate, host, port, server_port, tls, network, networkSettings, tlsSettings, show, created_at, updated_at)
		VALUES (20, '[1,2]', 'Legacy VMess WS', 1.5, 'old-vm.example.com', '443', 10086, 1, 'ws', '{"path":"/ws-legacy"}', '{"serverName":"old-vm.example.com","allowInsecure":false}', 1, ?, ?)`,
		legacySSUnix, legacySSUnix).Error; err != nil {
		t.Fatal(err)
	}
	if err := srcDB.Exec(`INSERT INTO v2_server_trojan (id, group_id, name, rate, host, port, server_port, allow_insecure, server_name, network, show, created_at, updated_at)
		VALUES (30, '["1"]', 'Legacy Trojan', 1.0, 'old-tr.example.com', '443', 443, 1, 'sni.old-tr.example.com', 'tcp', 1, ?, ?)`,
		legacySSUnix, legacySSUnix).Error; err != nil {
		t.Fatal(err)
	}
	if err := srcDB.Exec(`INSERT INTO v2_server_hysteria (id, version, group_id, name, rate, host, port, server_port, up_mbps, down_mbps, obfs, obfs_password, server_name, insecure, show, created_at, updated_at)
		VALUES (40, 2, '["1"]', 'Legacy Hy2', 0.5, 'old-hy2.example.com', '20000-20100', 20000, 100, 500, 'salamander', 'hy2pass', 'hy2.example.com', 0, 1, ?, ?)`,
		legacySSUnix, legacySSUnix).Error; err != nil {
		t.Fatal(err)
	}

	// Remaining commerce, support, giftcard, settings, stats, Sanctum tables.
	mustCreate(&model.Coupon{ID: 1, Code: "WELCOME20", Name: "20% Off", Type: model.CouponTypePercent, Value: 20, Show: true, LimitPlanIDs: model.StringIDSlice{"1"}, LimitPeriod: model.StringSlice{"month_price"}, StartedAt: histTS, EndedAt: histTS + 86400*365, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.Payment{ID: 1, UUID: "payuuid0123456789abcdef012345678", Payment: "EPay", Name: "EPay Gateway", Config: model.JSONMap{"url": "https://epay.example", "pid": "1001", "key": "secret-epay-key"}, HandlingFeePercent: float64Ptr(2.5), Enable: true, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.Order{ID: 100, InviteUserID: int64Ptr(10), UserID: 11, PlanID: 1, CouponID: int64Ptr(1), PaymentID: int64Ptr(1), Type: model.OrderTypeNewPurchase, Period: "month_price", TradeNo: "20260101000001", TotalAmount: 3199, DiscountAmount: int64Ptr(800), Status: model.OrderStatusCompleted, CommissionStatus: model.CommissionStatusValid, CommissionBalance: 320, PaidAt: int64Ptr(histTS + 100), CreatedAt: histTS, UpdatedAt: histTS + 100})
	mustCreate(&model.InviteCode{ID: 1, UserID: 10, Code: "INVITE01", Status: model.InviteCodeUnused, PV: 42, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.CommissionLog{ID: 1, InviteUserID: 10, UserID: 11, TradeNo: "20260101000001", OrderAmount: 3199, GetAmount: 320, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.Ticket{ID: 1, UserID: 11, Subject: "Billing question", Level: model.TicketLevelMedium, Status: model.TicketStatusOpen, ReplyStatus: model.TicketReplyReplied, LastReplyUserID: int64Ptr(10), CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.TicketMessage{ID: 1, UserID: 11, TicketID: 1, Message: "How do I upgrade?", CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.Notice{ID: 1, Title: "Maintenance Notice", Content: "All clear", Show: true, Tags: model.StringSlice{"popup"}, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.Knowledge{ID: 1, Language: "en-US", Category: "Getting Started", Title: "Setup Guide", Body: "Copy {{subscribeUrl}}", Show: true, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.GiftCardTemplate{ID: 1, Name: "Holiday Bonus", Type: model.GiftCardTypeGeneral, Status: true, Rewards: model.JSONMap{"balance": 1000}, ThemeColor: "#1890ff", AdminID: 10, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.GiftCardCode{ID: 1, TemplateID: 1, Code: "GIFT2026ABCD", Status: model.GiftCardCodeUsed, UserID: int64Ptr(11), UsedAt: int64Ptr(histTS + 50), UsageCount: 1, MaxUsage: 1, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.GiftCardUsage{ID: 1, CodeID: 1, TemplateID: 1, UserID: 11, RewardsGiven: model.JSONMap{"balance": 1000}, MultiplierApplied: 1.0, CreatedAt: histTS + 50})
	mustCreate(&model.Stat{ID: 1, RecordAt: histTS, RecordType: model.StatRecordDay, OrderCount: 1, OrderTotal: 3199, PaidCount: 1, PaidTotal: 3199, TransferUsedTotal: "314572800", CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.StatUser{ID: 1, UserID: 10, ServerRate: 1.0, U: 1000, D: 2000, RecordType: model.StatRecordDay, RecordAt: histTS, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.StatServer{ID: 1, ServerID: 1, ServerType: model.ProtocolShadowsocks, U: 1000, D: 2000, RecordType: model.StatRecordDay, RecordAt: histTS, CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.TrafficResetLog{ID: 1, UserID: 10, ResetType: model.ResetTypeManual, ResetTime: ssParentTime, OldUpload: 500, OldDownload: 1500, OldTotal: 2000, TriggerSource: model.ResetSourceManual, CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})
	mustCreate(&model.Setting{ID: 1, Name: "app_name", Value: strPtr("AcmeNet"), CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})
	mustCreate(&model.Setting{ID: 2, Name: "server_token", Value: strPtr("super-secret-server-token-123456"), CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})
	mustCreate(&model.Plugin{ID: 1, Name: "EPay", Code: "epay", Type: "payment", Version: "1.0.0", IsEnabled: true, Config: model.JSONMap{"enabled": true}, CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})
	mustCreate(&model.SubscribeTemplate{ID: 1, Name: "singbox", Content: strPtr(`{"outbounds":[]}`), CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})
	mustCreate(&model.MailTemplate{ID: 1, Name: "verify", Subject: "Your Code", Content: "<p>{{code}}</p>", CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})
	mustCreate(&model.MailLog{ID: 1, Email: "alice@example.com", Subject: "Your Code", TemplateName: "verify", CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.AdminAuditLog{ID: 1, AdminID: 10, Action: "plan.save", Method: "POST", URI: "/gw/ops/plans", CreatedAt: histTS, UpdatedAt: histTS})
	mustCreate(&model.PersonalAccessToken{ID: 1, TokenableType: model.TokenableTypeUser, TokenableID: 10, Name: "web", Token: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", CreatedAt: &ssParentTime, UpdatedAt: &ssParentTime})

	importer := NewImporter()

	// 1. Dry-run Mode B import must leave target DB empty.
	dryRep, err := importer.ImportFromDSN(ctx, dstDB, ImportOptions{
		SourceDriver:      "sqlite",
		SourceDSN:         srcDSN,
		SourceTablePrefix: "v2_",
		TargetTablePrefix: "v2_",
		DryRun:            true,
		BatchSize:         2,
	})
	if err != nil {
		t.Fatalf("Mode B dry-run failed: %v", err)
	}
	if !dryRep.DryRun || dryRep.TablesImported["v2_user"] != 2 || dryRep.TablesImported["v2_server"] != 7 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if dstDB.Migrator().HasTable("v2_user") {
		t.Fatalf("dry-run should not have created tables in target DB")
	}

	// 2. Live Mode B import with BatchSize=2 & Verify=true.
	rep, err := importer.ImportFromDSN(ctx, dstDB, ImportOptions{
		SourceDriver:      "sqlite",
		SourceDSN:         srcDSN,
		SourceTablePrefix: "v2_",
		TargetTablePrefix: "v2_",
		DryRun:            false,
		BatchSize:         2,
		TruncateTarget:    true,
		Verify:            true,
	})
	if err != nil {
		t.Fatalf("Mode B live import failed: %v", err)
	}
	if rep.Verification == nil || !rep.Verification.Passed {
		t.Fatalf("expected Verification.Passed=true, got %+v", rep.Verification)
	}
	if rep.Verification.SS2022KeysVerified != 2 {
		t.Fatalf("expected 2 unified SS2022 keys verified, got %d", rep.Verification.SS2022KeysVerified)
	}
	if rep.TablesImported["v2_server"] != 7 {
		t.Fatalf("expected 7 total servers (2 unified + 5 legacy upgraded), got %d", rep.TablesImported["v2_server"])
	}

	// Verify exact user preservation (IDs, passwords, balances, traffic, timestamps).
	var gotU1, gotU2 model.User
	if err := dstDB.First(&gotU1, 10).Error; err != nil {
		t.Fatalf("user 10 missing in target: %v", err)
	}
	if err := dstDB.First(&gotU2, 11).Error; err != nil {
		t.Fatalf("user 11 missing in target: %v", err)
	}
	if !crypto.VerifyPassword("", "", "S3cretPass!", gotU1.Password) {
		t.Fatalf("user 10 PHP $2y$ password failed after Mode B import")
	}
	if !crypto.VerifyPassword(*gotU2.PasswordAlgo, *gotU2.PasswordSalt, "LegacyPass!", gotU2.Password) {
		t.Fatalf("user 11 md5salt password failed after Mode B import")
	}
	if gotU1.Balance != 12500 || gotU1.CommissionBalance != 3400 || gotU1.U != user1.U || gotU1.D != user1.D || gotU1.TransferEnable != user1.TransferEnable {
		t.Fatalf("user 10 balances/traffic mismatch: %+v", gotU1)
	}
	if gotU1.CreatedAt != histTS || gotU1.UpdatedAt != histTS+50 {
		t.Fatalf("user 10 timestamps mutated: created=%d updated=%d", gotU1.CreatedAt, gotU1.UpdatedAt)
	}

	// Verify plan prices in yuan & cents.
	var gotPlan model.Plan
	if err := dstDB.First(&gotPlan, 1).Error; err != nil {
		t.Fatal(err)
	}
	if gotPlan.PricesInCents()[model.PeriodMonthly] != 3999 || gotPlan.PricesInCents()[model.PeriodYearly] != 39900 {
		t.Fatalf("plan prices mismatch: %+v", gotPlan.Prices)
	}

	// Verify unified SS2022 parent/child created_at & key derivation + group_ids string array.
	var gotSSParent, gotSSChild model.Server
	_ = dstDB.First(&gotSSParent, 1).Error
	_ = dstDB.First(&gotSSChild, 2).Error
	if gotSSParent.CreatedAtUnix() != ssParentUnix {
		t.Fatalf("SS2022 parent created_at mismatch: want %d got %d", ssParentUnix, gotSSParent.CreatedAtUnix())
	}
	wantParentKey := protocol.DeriveSS2022ServerKey(ssParentUnix, 32)
	if got := protocol.DeriveSS2022ServerKeyForServer(&gotSSChild, &gotSSParent); got != wantParentKey {
		t.Fatalf("SS2022 child relay key mismatch: want %s got %s", wantParentKey, got)
	}
	var rawGroupIDs string
	_ = dstDB.Raw(`SELECT group_ids FROM v2_server WHERE id = 1`).Scan(&rawGroupIDs).Error
	if rawGroupIDs != `["1","2"]` {
		t.Fatalf("expected group_ids stored as JSON string array [\"1\",\"2\"], got %s", rawGroupIDs)
	}

	// Verify legacy V2Board 1.7.x upgraded servers!
	var legacyParent, legacyChild, legacyVMess, legacyTrojan, legacyHy2 model.Server
	if err := dstDB.Where("type = ? AND code = ?", "shadowsocks", "10").First(&legacyParent).Error; err != nil {
		t.Fatalf("legacy shadowsocks parent missing: %v", err)
	}
	if err := dstDB.Where("type = ? AND code = ?", "shadowsocks", "11").First(&legacyChild).Error; err != nil {
		t.Fatalf("legacy shadowsocks child missing: %v", err)
	}
	if legacyChild.ParentID == nil || *legacyChild.ParentID != legacyParent.ID {
		t.Fatalf("legacy child parent_id not remapped: want %d got %v", legacyParent.ID, legacyChild.ParentID)
	}
	if legacyParent.CreatedAtUnix() != legacySSUnix {
		t.Fatalf("legacy SS2022 created_at not preserved: want %d got %d", legacySSUnix, legacyParent.CreatedAtUnix())
	}
	wantLegacySSKey := protocol.DeriveSS2022ServerKey(legacySSUnix, 16)
	if got := protocol.DeriveSS2022ServerKeyForServer(&legacyChild, &legacyParent); got != wantLegacySSKey {
		t.Fatalf("legacy SS2022 child key mismatch: want %s got %s", wantLegacySSKey, got)
	}

	if err := dstDB.Where("type = ? AND code = ?", "vmess", "20").First(&legacyVMess).Error; err != nil {
		t.Fatalf("legacy vmess missing: %v", err)
	}
	if legacyVMess.ProtocolSettings == nil || legacyVMess.ProtocolSettings.Network == nil || *legacyVMess.ProtocolSettings.Network != "ws" ||
		legacyVMess.ProtocolSettings.NetworkSettings["path"] != "/ws-legacy" {
		t.Fatalf("legacy vmess protocol_settings malformed: %+v", legacyVMess.ProtocolSettings)
	}
	// Legacy vmess had integer array [1,2] -> must normalize to string array ["1","2"]!
	var rawVMessGroups string
	_ = dstDB.Raw(`SELECT group_ids FROM v2_server WHERE id = ?`, legacyVMess.ID).Scan(&rawVMessGroups).Error
	if rawVMessGroups != `["1","2"]` {
		t.Fatalf("expected normalized group_ids [\"1\",\"2\"] on upgraded legacy vmess, got %s", rawVMessGroups)
	}

	if err := dstDB.Where("type = ? AND code = ?", "trojan", "30").First(&legacyTrojan).Error; err != nil {
		t.Fatalf("legacy trojan missing: %v", err)
	}
	if legacyTrojan.ProtocolSettings == nil || legacyTrojan.ProtocolSettings.TLSSettings == nil ||
		*legacyTrojan.ProtocolSettings.TLSSettings.ServerName != "sni.old-tr.example.com" ||
		!legacyTrojan.ProtocolSettings.TLSSettings.AllowInsecure {
		t.Fatalf("legacy trojan tls_settings malformed: %+v", legacyTrojan.ProtocolSettings)
	}

	if err := dstDB.Where("type = ? AND code = ?", "hysteria", "40").First(&legacyHy2).Error; err != nil {
		t.Fatalf("legacy hysteria missing: %v", err)
	}
	if legacyHy2.ProtocolSettings == nil || legacyHy2.ProtocolSettings.HysteriaObfs == nil ||
		!legacyHy2.ProtocolSettings.HysteriaObfs.Open || *legacyHy2.ProtocolSettings.HysteriaObfs.Password != "hy2pass" {
		t.Fatalf("legacy hysteria protocol_settings malformed: %+v", legacyHy2.ProtocolSettings)
	}

	// Verify order period normalization & payment config secret preservation.
	var gotOrd model.Order
	if err := dstDB.First(&gotOrd, 100).Error; err != nil {
		t.Fatal(err)
	}
	if gotOrd.Period != model.PeriodMonthly || gotOrd.TotalAmount != 3199 {
		t.Fatalf("unexpected imported order: %+v", gotOrd)
	}
	var gotPay model.Payment
	if err := dstDB.First(&gotPay, 1).Error; err != nil {
		t.Fatal(err)
	}
	if gotPay.Config["key"] != "secret-epay-key" {
		t.Fatalf("payment config secret lost: %+v", gotPay.Config)
	}
}

// TestModeCArchiveRoundTrip_PlainTamperedEncryptedAndMasked verifies .jsonl.gz snapshot
// export/import fidelity, SHA-256 tamper rollback, AES-256-GCM encryption, and secret masking.
func TestModeCArchiveRoundTrip_PlainTamperedEncryptedAndMasked(t *testing.T) {
	ctx := context.Background()
	srcDB, _ := openTestSQLite(t, "archive-src.sqlite")
	if err := database.Migrate(srcDB); err != nil {
		t.Fatalf("migrate src: %v", err)
	}

	const histTS int64 = 1710000000
	const srvUnix int64 = 1712345678
	srvTime := model.NewFlexibleTime(time.Unix(srvUnix, 0).UTC())
	phpHash := makePHP2yHash(t, "ArchivePass!99")

	seed := srcDB.Session(&gorm.Session{SkipHooks: true})
	_ = seed.Create(&model.ServerGroup{ID: 1, Name: "Core", CreatedAt: histTS, UpdatedAt: histTS}).Error
	_ = seed.Create(&model.Plan{ID: 1, GroupID: int64Ptr(1), TransferEnable: int64Ptr(100), Name: "Starter", Prices: model.PlanPrices{model.PeriodMonthly: 12.50}, Sell: true, Show: true, CreatedAt: histTS, UpdatedAt: histTS}).Error
	_ = seed.Create(&model.User{
		ID: 42, Email: "owner@example.com", Password: phpHash, Balance: 8888, U: 123456789012, D: 987654321098,
		TransferEnable: 500 * (1 << 30), IsAdmin: true, UUID: "42424242-4242-4242-8242-424242424242",
		GroupID: int64Ptr(1), PlanID: int64Ptr(1), Token: "11223344556677889900aabbccddeeff",
		CreatedAt: histTS, UpdatedAt: histTS + 77,
	}).Error
	_ = seed.Create(&model.ServerMachine{ID: 3, Name: "SG-01", Token: "secret-machine-token-xyz", IsActive: true, CreatedAt: &srvTime, UpdatedAt: &srvTime}).Error
	_ = seed.Create(&model.Server{
		ID: 7, Type: model.ProtocolShadowsocks, MachineID: int64Ptr(3), GroupIDs: model.StringIDSlice{"1"},
		Name: "SG SS2022", Rate: 1.0, Host: "sg.example.com", Port: "8388", ServerPort: 8388,
		ProtocolSettings: &model.ProtocolSettings{Cipher: strPtr("2022-blake3-aes-256-gcm")},
		Show: true, Enabled: boolPtr(true), CreatedAt: &srvTime, UpdatedAt: &srvTime,
	}).Error
	_ = seed.Create(&model.Payment{ID: 2, UUID: "aabbccddeeff00112233445566778899", Payment: "AlipayF2f", Name: "Alipay", Config: model.JSONMap{"private_key": "PEM-SECRET"}, Enable: true, CreatedAt: histTS, UpdatedAt: histTS}).Error
	_ = seed.Create(&model.Setting{ID: 1, Name: "app_name", Value: strPtr("CloudNet"), CreatedAt: &srvTime, UpdatedAt: &srvTime}).Error
	_ = seed.Create(&model.Setting{ID: 2, Name: "email_password", Value: strPtr("smtp-secret-pass"), CreatedAt: &srvTime, UpdatedAt: &srvTime}).Error
	_ = seed.Create(&model.PersonalAccessToken{ID: 9, TokenableType: model.TokenableTypeUser, TokenableID: 42, Name: "session", Token: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", CreatedAt: &srvTime, UpdatedAt: &srvTime}).Error

	// 1. Plain .jsonl.gz Export -> Dry-Run -> Live Import into fresh DB.
	var archiveBuf bytes.Buffer
	expRep, err := ExportArchive(ctx, srcDB, &archiveBuf, ExportOptions{TablePrefix: "v2_"})
	if err != nil {
		t.Fatalf("ExportArchive failed: %v", err)
	}
	if expRep.TotalRows < 9 || expRep.ArchiveSHA256 == "" {
		t.Fatalf("unexpected export report: %+v", expRep)
	}

	dstDB, _ := openTestSQLite(t, "archive-dst.sqlite")
	dryRep, err := ImportArchive(ctx, dstDB, bytes.NewReader(archiveBuf.Bytes()), ArchiveImportOptions{DryRun: true})
	if err != nil {
		t.Fatalf("ImportArchive dry-run failed: %v", err)
	}
	if !dryRep.DryRun || dryRep.TablesImported["v2_user"] != 1 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}

	impRep, err := ImportArchive(ctx, dstDB, bytes.NewReader(archiveBuf.Bytes()), ArchiveImportOptions{TruncateTarget: true})
	if err != nil {
		t.Fatalf("ImportArchive failed: %v", err)
	}
	if impRep.TablesImported["v2_user"] != 1 || impRep.TablesImported["v2_server"] != 1 || impRep.TablesImported["personal_access_tokens"] != 1 {
		t.Fatalf("unexpected imported counts: %+v", impRep.TablesImported)
	}

	// Verify row-for-row fidelity INCLUDING json:"-" secret columns & exact int64 traffic & SS2022 key!
	var gotUser model.User
	if err := dstDB.First(&gotUser, 42).Error; err != nil {
		t.Fatal(err)
	}
	if !crypto.VerifyPassword("", "", "ArchivePass!99", gotUser.Password) {
		t.Fatalf("restored user bcrypt $2y$ hash failed verification")
	}
	if gotUser.U != 123456789012 || gotUser.D != 987654321098 || gotUser.Balance != 8888 || gotUser.CreatedAt != histTS || gotUser.UpdatedAt != histTS+77 {
		t.Fatalf("restored user data mismatch: %+v", gotUser)
	}

	var gotSrv model.Server
	if err := dstDB.First(&gotSrv, 7).Error; err != nil {
		t.Fatal(err)
	}
	if gotSrv.CreatedAtUnix() != srvUnix {
		t.Fatalf("restored server created_at mismatch: want %d got %d", srvUnix, gotSrv.CreatedAtUnix())
	}
	if protocol.DeriveSS2022ServerKeyForServer(&gotSrv, nil) != protocol.DeriveSS2022ServerKey(srvUnix, 32) {
		t.Fatalf("restored SS2022 server_key mismatch")
	}

	var gotPay model.Payment
	_ = dstDB.First(&gotPay, 2).Error
	if gotPay.Config["private_key"] != "PEM-SECRET" {
		t.Fatalf("restored payment config secret missing: %+v", gotPay.Config)
	}
	var gotMachine model.ServerMachine
	_ = dstDB.First(&gotMachine, 3).Error
	if gotMachine.Token != "secret-machine-token-xyz" {
		t.Fatalf("restored machine token missing: %q", gotMachine.Token)
	}
	var gotPAT model.PersonalAccessToken
	_ = dstDB.First(&gotPAT, 9).Error
	if gotPAT.Token != "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789" {
		t.Fatalf("restored PAT token missing: %q", gotPAT.Token)
	}

	// 2. Tamper detection: modify balance in JSONL stream and ensure checksum rejects & rolls back atomically.
	gzR, err := gzip.NewReader(bytes.NewReader(archiveBuf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	plainJSONL, _ := io.ReadAll(gzR)
	_ = gzR.Close()
	tamperedJSONL := bytes.Replace(plainJSONL, []byte("8888"), []byte("9999"), 1)
	var tamperedBuf bytes.Buffer
	gzW := gzip.NewWriter(&tamperedBuf)
	_, _ = gzW.Write(tamperedJSONL)
	_ = gzW.Close()

	tamperDB, _ := openTestSQLite(t, "archive-tamper.sqlite")
	if _, err := ImportArchive(ctx, tamperDB, bytes.NewReader(tamperedBuf.Bytes()), ArchiveImportOptions{}); err == nil {
		t.Fatalf("expected checksum mismatch error on tampered archive, got nil")
	}
	var countAfterRollback int64
	_ = tamperDB.Table("v2_user").Count(&countAfterRollback).Error
	if countAfterRollback != 0 {
		t.Fatalf("expected atomic rollback leaving 0 users, got %d", countAfterRollback)
	}

	// 3. Encrypted AES-256-GCM archive round-trip.
	var encBuf bytes.Buffer
	encExp, err := ExportArchive(ctx, srcDB, &encBuf, ExportOptions{EncryptKey: "StrongArchiveKey!2026"})
	if err != nil {
		t.Fatalf("encrypted ExportArchive failed: %v", err)
	}
	if !encExp.Encrypted {
		t.Fatalf("expected Encrypted=true")
	}
	encDB, _ := openTestSQLite(t, "archive-enc.sqlite")
	if _, err := ImportArchive(ctx, encDB, bytes.NewReader(encBuf.Bytes()), ArchiveImportOptions{EncryptKey: "wrong-key"}); err == nil {
		t.Fatalf("expected decryption failure with wrong key")
	}
	if _, err := ImportArchive(ctx, encDB, bytes.NewReader(encBuf.Bytes()), ArchiveImportOptions{EncryptKey: "StrongArchiveKey!2026"}); err != nil {
		t.Fatalf("encrypted ImportArchive failed with right key: %v", err)
	}

	// 4. Secret masking toggle.
	var maskedBuf bytes.Buffer
	maskExp, err := ExportArchive(ctx, srcDB, &maskedBuf, ExportOptions{MaskSecrets: true})
	if err != nil {
		t.Fatalf("masked ExportArchive failed: %v", err)
	}
	if !maskExp.SecretsMasked {
		t.Fatalf("expected SecretsMasked=true")
	}
	maskedDB, _ := openTestSQLite(t, "archive-masked.sqlite")
	maskImp, err := ImportArchive(ctx, maskedDB, bytes.NewReader(maskedBuf.Bytes()), ArchiveImportOptions{})
	if err != nil {
		t.Fatalf("masked ImportArchive failed: %v", err)
	}
	if len(maskImp.Warnings) == 0 {
		t.Fatalf("expected warning when importing secrets-masked archive")
	}
	var maskedUser model.User
	_ = maskedDB.First(&maskedUser, 42).Error
	if maskedUser.Password != maskedSecretSentinel {
		t.Fatalf("expected redacted password %q, got %q", maskedSecretSentinel, maskedUser.Password)
	}
	var smtpSetting, appNameSetting model.Setting
	_ = maskedDB.Where("name = ?", "email_password").First(&smtpSetting).Error
	_ = maskedDB.Where("name = ?", "app_name").First(&appNameSetting).Error
	if *smtpSetting.Value != maskedSecretSentinel {
		t.Fatalf("expected email_password redacted, got %q", *smtpSetting.Value)
	}
	if *appNameSetting.Value != "CloudNet" {
		t.Fatalf("non-secret setting app_name should stay intact, got %q", *appNameSetting.Value)
	}
}

// TestEmailCollisionsAndFixUtilities verifies NFC+IDNA collision scanning, FixEmailCollisions,
// and month-end-safe FixNextResetAt across all 5 reset methods.
func TestEmailCollisionsAndFixUtilities(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestSQLite(t, "email-reset-fix.sqlite")
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}

	futureExp := time.Now().Add(90 * 24 * time.Hour).Unix()
	// Plan 1: reset method 1 (monthly anniversary); Plan 2: reset method 2 (never).
	_ = db.Create(&model.Plan{ID: 1, Name: "Monthly", ResetTrafficMethod: intPtr(model.ResetMethodMonthly), CreatedAt: 1700000000, UpdatedAt: 1700000000}).Error
	_ = db.Create(&model.Plan{ID: 2, Name: "Onetime", ResetTrafficMethod: intPtr(model.ResetMethodNever), CreatedAt: 1700000000, UpdatedAt: 1700000000}).Error

	// Insert colliding emails:
	// Group 1 (case): Admin@Example.COM (admin, id=1) vs admin@example.com (regular, id=2)
	// Group 2 (NFC vs NFD): café@example.com (NFC, id=3) vs cafe\u0301@example.com (NFD, id=4)
	// Group 3 (IDNA Unicode vs Punycode): user@münchen.de (id=5) vs user@xn--mnchen-3ya.de (id=6)
	// Non-colliding non-normalized: Bob@Example.COM (id=7)
	users := []model.User{
		{ID: 1, Email: "Admin@Example.COM", Password: "x", IsAdmin: true, UUID: "u1", Token: "t1", PlanID: int64Ptr(1), ExpiredAt: &futureExp, CreatedAt: 1700000000, UpdatedAt: 1700000000},
		{ID: 2, Email: "admin@example.com", Password: "x", Balance: 100, UUID: "u2", Token: "t2", PlanID: int64Ptr(2), ExpiredAt: &futureExp, CreatedAt: 1700000000, UpdatedAt: 1700000000},
		{ID: 3, Email: "caf\u00e9@example.com", Password: "x", Balance: 500, UUID: "u3", Token: "t3", CreatedAt: 1700000000, UpdatedAt: 1700000000},
		{ID: 4, Email: "cafe\u0301@example.com", Password: "x", Balance: 50, UUID: "u4", Token: "t4", CreatedAt: 1700000000, UpdatedAt: 1700000000},
		{ID: 5, Email: "user@m\u00fcnchen.de", Password: "x", Balance: 900, UUID: "u5", Token: "t5", CreatedAt: 1700000000, UpdatedAt: 1700000000},
		{ID: 6, Email: "user@xn--mnchen-3ya.de", Password: "x", Balance: 10, UUID: "u6", Token: "t6", CreatedAt: 1700000000, UpdatedAt: 1700000000},
		{ID: 7, Email: "Bob@Example.COM", Password: "x", UUID: "u7", Token: "t7", CreatedAt: 1700000000, UpdatedAt: 1700000000},
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatalf("insert user %d: %v", users[i].ID, err)
		}
	}

	ins := NewInspector()
	rep, err := ins.InspectDB(ctx, db, "v2_")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Ready {
		t.Fatalf("expected Ready=false when email collisions exist")
	}
	if len(rep.EmailCollisions) != 3 {
		t.Fatalf("expected 3 email collision groups, got %d: %+v", len(rep.EmailCollisions), rep.EmailCollisions)
	}

	// Dry-run FixEmailCollisions must not modify DB.
	dryFix, err := ins.FixEmailCollisions(ctx, db, true)
	if err != nil {
		t.Fatalf("FixEmailCollisions dry-run: %v", err)
	}
	if dryFix.DeduplicatedCount != 3 || dryFix.NormalizedCount != 3 {
		t.Fatalf("unexpected dry-run fix counts: %+v", dryFix)
	}

	// Apply FixEmailCollisions cleanly (note: admin id=1 gets admin@example.com, id=2 gets admin+dup2@example.com!).
	fixRep, err := ins.FixEmailCollisions(ctx, db, false)
	if err != nil {
		t.Fatalf("FixEmailCollisions apply failed: %v", err)
	}
	if fixRep.DeduplicatedCount != 3 {
		t.Fatalf("expected 3 deduplicated rows, got %d", fixRep.DeduplicatedCount)
	}

	var u1, u2, u5, u7 model.User
	_ = db.First(&u1, 1).Error
	_ = db.First(&u2, 2).Error
	_ = db.First(&u5, 5).Error
	_ = db.First(&u7, 7).Error
	if u1.Email != "admin@example.com" {
		t.Fatalf("expected admin user 1 to hold canonical admin@example.com, got %q", u1.Email)
	}
	if u2.Email != "admin+dup2@example.com" || u2.Remarks == nil || !strings.Contains(*u2.Remarks, "admin@example.com") {
		t.Fatalf("expected user 2 deduplicated with remarks audit, got email=%q remarks=%v", u2.Email, u2.Remarks)
	}
	if u5.Email != "user@xn--mnchen-3ya.de" {
		t.Fatalf("expected user 5 normalized to punycode domain, got %q", u5.Email)
	}
	if u7.Email != "bob@example.com" {
		t.Fatalf("expected user 7 normalized to bob@example.com, got %q", u7.Email)
	}

	// Re-inspect: zero collisions, Ready=true!
	afterRep, err := ins.InspectDB(ctx, db, "v2_")
	if err != nil {
		t.Fatal(err)
	}
	if !afterRep.Ready || len(afterRep.EmailCollisions) != 0 {
		t.Fatalf("expected Ready=true and 0 collisions after fix, got ready=%v collisions=%+v", afterRep.Ready, afterRep.EmailCollisions)
	}

	// Test FixNextResetAt: only user 1 (plan 1, monthly) needs next_reset_at; user 2 (plan 2, never) stays nil.
	resetRep, err := ins.FixNextResetAt(ctx, db, false)
	if err != nil {
		t.Fatalf("FixNextResetAt failed: %v", err)
	}
	if resetRep.FixedUsers != 1 {
		t.Fatalf("expected 1 user fixed, got %d", resetRep.FixedUsers)
	}
	_ = db.First(&u1, 1).Error
	_ = db.First(&u2, 2).Error
	if u1.NextResetAt == nil || *u1.NextResetAt <= time.Now().Unix() {
		t.Fatalf("expected future next_reset_at on user 1, got %v", u1.NextResetAt)
	}
	if u2.NextResetAt != nil {
		t.Fatalf("expected user 2 (ResetMethodNever) to keep nil next_reset_at, got %v", *u2.NextResetAt)
	}

	// Verify month-end clamping directly: Jan 31 anchor on Feb 2025 -> Feb 28 (NOT March 3!).
	jan31 := time.Date(2025, time.January, 31, 12, 0, 0, 0, time.UTC).Unix()
	nowFeb1 := time.Date(2025, time.February, 1, 0, 0, 0, 0, time.UTC)
	gotClamped := computeNextResetAt(model.ResetMethodMonthly, jan31, nowFeb1)
	if gotClamped == nil {
		t.Fatal("expected non-nil clamped timestamp")
	}
	clampedTime := time.Unix(*gotClamped, 0).UTC()
	if clampedTime.Month() != time.February || clampedTime.Day() != 28 {
		t.Fatalf("month-end clamp failed: expected Feb 28, got %s", clampedTime.Format(time.RFC3339))
	}
}

// TestNodeConfigGenerator_AllFormatsAndModes verifies V2bX (JSON/YAML), XrayR (YAML),
// and Edge-Agent / xboard-node (YAML/JSON) in both Native Stealth Edge and Legacy Bridge modes,
// for single nodes, multi-node lists, and ServerMachine fleets.
func TestNodeConfigGenerator_AllFormatsAndModes(t *testing.T) {
	cfg := config.Default()
	cfg.Routes.NodePrefix = "/n9x2"
	cfg.LegacyBridge.NodeBridge = config.LegacyNodeBridgeConfig{
		Enabled:          true,
		AllowedHosts:     []string{"sync-9k.internal.example"},
		RequireHeader:    "X-Sync-Gate",
		RequireValue:     "gate-secret-99",
		EnableV1UniProxy: true,
		EnableV2Server:   true,
		EnableLegacyWS:   true,
	}

	vlessNode := model.Server{
		ID:         12,
		Type:       model.ProtocolVLESS,
		Name:       "JP-VLESS-Reality",
		Host:       "jp.example.com",
		Port:       "443",
		ServerPort: 443,
		ProtocolSettings: &model.ProtocolSettings{
			TLSMode: intPtr(2),
			Flow:    strPtr("xtls-rprx-vision"),
		},
		Enabled: boolPtr(true),
	}
	hy2Node := model.Server{
		ID:         13,
		Type:       model.ProtocolHysteria,
		Name:       "US-Hy2",
		Host:       "us.example.com",
		Port:       "20000-20500",
		ServerPort: 20000,
		ProtocolSettings: &model.ProtocolSettings{
			Version: intPtr(2),
		},
		Enabled: boolPtr(true),
	}
	machine := &model.ServerMachine{
		ID:       5,
		Name:     "Edge Host Tokyo",
		Token:    "host-machine-token-abc123",
		IsActive: true,
	}

	// 1. V2bX JSON — Native Stealth Edge mode.
	v2bxNative, err := GenerateNodeConfig(NodeConfigRequest{
		Format:      NodeFormatV2bX,
		Mode:        NodeSyncModeNative,
		PanelURL:    "https://panel.example.com",
		ServerToken: "srv-tok-1234567890",
		Config:      cfg,
		Node:        &vlessNode,
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig v2bx native failed: %v", err)
	}
	var v2bxParsed v2bxConfigDoc
	if err := json.Unmarshal([]byte(v2bxNative.Content), &v2bxParsed); err != nil {
		t.Fatalf("v2bx native output is not valid JSON: %v\n%s", err, v2bxNative.Content)
	}
	if len(v2bxParsed.Nodes) != 1 || v2bxParsed.Nodes[0].ApiHost != "https://panel.example.com/n9x2" ||
		v2bxParsed.Nodes[0].CustomHeaders["X-Edge-Token"] != "srv-tok-1234567890" ||
		v2bxParsed.Nodes[0].StealthEndpoints["config"] != "/n9x2/profile" {
		t.Fatalf("unexpected v2bx native config: %+v", v2bxParsed.Nodes)
	}

	// 2. V2bX YAML — Legacy Bridge mode (uses AllowedHosts[0] + RequireHeader).
	v2bxBridge, err := GenerateNodeConfig(NodeConfigRequest{
		Format:      NodeFormatV2bXYAML,
		Mode:        NodeSyncModeBridge,
		PanelURL:    "https://panel.example.com",
		ServerToken: "srv-tok-1234567890",
		Config:      cfg,
		Nodes:       []model.Server{vlessNode, hy2Node},
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig v2bx-yaml bridge failed: %v", err)
	}
	var v2bxYAMLParsed v2bxConfigDoc
	if err := yaml.Unmarshal([]byte(v2bxBridge.Content), &v2bxYAMLParsed); err != nil {
		t.Fatalf("v2bx yaml output invalid: %v", err)
	}
	if len(v2bxYAMLParsed.Nodes) != 2 ||
		v2bxYAMLParsed.Nodes[0].ApiHost != "https://sync-9k.internal.example" ||
		v2bxYAMLParsed.Nodes[0].CustomHeaders["X-Sync-Gate"] != "gate-secret-99" ||
		v2bxYAMLParsed.Nodes[1].NodeType != "hysteria2" {
		t.Fatalf("unexpected v2bx bridge yaml: %+v", v2bxYAMLParsed.Nodes)
	}

	// 3. XrayR YAML — Native mode (VLESS flow & EnableVless).
	xrayrCfg, err := GenerateNodeConfig(NodeConfigRequest{
		Format:      NodeFormatXrayR,
		Mode:        NodeSyncModeNative,
		PanelURL:    "https://panel.example.com",
		ServerToken: "srv-tok-1234567890",
		Config:      cfg,
		Node:        &vlessNode,
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig xrayr failed: %v", err)
	}
	var xrayrParsed xrayRConfigDoc
	if err := yaml.Unmarshal([]byte(xrayrCfg.Content), &xrayrParsed); err != nil {
		t.Fatalf("xrayr output invalid YAML: %v", err)
	}
	if len(xrayrParsed.Nodes) != 1 || !xrayrParsed.Nodes[0].ApiConfig.EnableVless ||
		xrayrParsed.Nodes[0].ApiConfig.VlessFlow != "xtls-rprx-vision" ||
		xrayrParsed.Nodes[0].ApiConfig.BasePath != "/n9x2" ||
		xrayrParsed.Nodes[0].ApiConfig.Headers["X-Edge-Token"] != "srv-tok-1234567890" {
		t.Fatalf("unexpected xrayr config: %+v", xrayrParsed.Nodes)
	}

	// 4. Edge-Agent YAML — Full ServerMachine fleet in Native mode.
	edgeMachine, err := GenerateNodeConfig(NodeConfigRequest{
		Format:   NodeFormatEdgeAgent,
		Mode:     NodeSyncModeNative,
		PanelURL: "https://panel.example.com",
		Config:   cfg,
		Machine:  machine,
		Nodes:    []model.Server{vlessNode, hy2Node},
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig edge-agent machine failed: %v", err)
	}
	var edgeParsed edgeAgentConfigDoc
	if err := yaml.Unmarshal([]byte(edgeMachine.Content), &edgeParsed); err != nil {
		t.Fatalf("edge-agent yaml invalid: %v", err)
	}
	if edgeParsed.Mode != "machine" || edgeParsed.WSURL != "wss://panel.example.com/n9x2/stream" ||
		edgeParsed.Auth.Token != machine.Token || edgeParsed.Auth.MachineID == nil || *edgeParsed.Auth.MachineID != 5 ||
		edgeParsed.Headers["X-Machine-Id"] != "5" || len(edgeParsed.Nodes) != 2 {
		t.Fatalf("unexpected edge-agent machine config: %+v", edgeParsed)
	}

	// 5. Edge-Agent JSON — Bridge mode with EnableLegacyWS=true & RequireHeader.
	edgeBridge, err := GenerateNodeConfig(NodeConfigRequest{
		Format:   NodeFormatEdgeJSON,
		Mode:     NodeSyncModeBridge,
		PanelURL: "https://panel.example.com",
		Config:   cfg,
		Machine:  machine,
		Nodes:    []model.Server{vlessNode},
	})
	if err != nil {
		t.Fatalf("GenerateNodeConfig edge-json bridge failed: %v", err)
	}
	var edgeBridgeParsed edgeAgentConfigDoc
	if err := json.Unmarshal([]byte(edgeBridge.Content), &edgeBridgeParsed); err != nil {
		t.Fatalf("edge-json output invalid JSON: %v", err)
	}
	if edgeBridgeParsed.Endpoint != "https://sync-9k.internal.example" ||
		edgeBridgeParsed.WSURL != "wss://sync-9k.internal.example/ws" ||
		edgeBridgeParsed.Headers["X-Sync-Gate"] != "gate-secret-99" ||
		edgeBridgeParsed.Routes.Profile != "/api/v2/server/config" {
		t.Fatalf("unexpected edge-json bridge config: %+v", edgeBridgeParsed)
	}

	// 6. DB-backed GenerateFleetConfigs & GenerateMachineFleetConfig.
	db, _ := openTestSQLite(t, "nodegen-fleet.sqlite")
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	_ = db.Create(machine).Error
	vlessNode.MachineID = int64Ptr(machine.ID)
	hy2Node.MachineID = int64Ptr(machine.ID)
	_ = db.Create(&vlessNode).Error
	_ = db.Create(&hy2Node).Error
	_ = db.Create(&model.Setting{Name: "app_url", Value: strPtr("https://panel.example.com")}).Error
	_ = db.Create(&model.Setting{Name: "server_token", Value: strPtr("db-server-token-12345")}).Error

	fleetEntries, err := GenerateFleetConfigs(context.Background(), db, FleetConfigRequest{
		Format: NodeFormatV2bX,
		Mode:   NodeSyncModeNative,
		Config: cfg,
	})
	if err != nil {
		t.Fatalf("GenerateFleetConfigs failed: %v", err)
	}
	if len(fleetEntries) != 2 || fleetEntries[0].NodeID != 12 || fleetEntries[1].Protocol != "hysteria" {
		t.Fatalf("unexpected fleet entries: %+v", fleetEntries)
	}

	machCfg, err := GenerateMachineFleetConfig(context.Background(), db, machine.ID, NodeConfigRequest{
		Format: NodeFormatEdgeAgent,
		Mode:   NodeSyncModeNative,
		Config: cfg,
	})
	if err != nil {
		t.Fatalf("GenerateMachineFleetConfig failed: %v", err)
	}
	if !strings.Contains(machCfg.Content, "host-machine-token-abc123") || !strings.Contains(machCfg.Content, "/n9x2/stream") {
		t.Fatalf("unexpected machine fleet config content:\n%s", machCfg.Content)
	}
}

// TestNaiveShanghaiTimestampSS2022Parity_ModeABC verifies byte-for-byte Xboard SS2022
// server_key parity for naive Asia/Shanghai DATETIME values across Mode A, Mode B, and Mode C!
func TestNaiveShanghaiTimestampSS2022Parity_ModeABC(t *testing.T) {
	ctx := context.Background()
	srcDB, srcDSN := openTestSQLite(t, "xboard-shanghai-ss2022.sqlite")
	if err := database.Migrate(srcDB); err != nil {
		t.Fatal(err)
	}

	// Exact Xboard live values from xboard-ref-app (APP_TIMEZONE = Asia/Shanghai):
	// '2026-12-24 12:48:41' -> 1798087721 -> SS2022 AES-128 key "MzA4YTZjOWE0NTQ4MzIxZg=="
	// '2026-12-24 12:49:04' -> 1798087744 -> SS2022 AES-256 key "ZTNlMWQyYmJjYWExMjU0YzAwNmFlNTFkNWIwMTdiNGU="
	const (
		wantUnix1 int64  = 1798087721
		wantKey1  string = "MzA4YTZjOWE0NTQ4MzIxZg=="
		wantUnix3 int64  = 1798087744
		wantKey3  string = "ZTNlMWQyYmJjYWExMjU0YzAwNmFlNTFkNWIwMTdiNGU="
	)
	if err := srcDB.Exec(`INSERT INTO v2_server (id, type, group_ids, name, rate, host, port, server_port, protocol_settings, show, enabled, created_at, updated_at)
		VALUES
		(1, 'shadowsocks', '["1"]', 'SS128', 1.0, 's1.example.com', '8388', 8388, '{"cipher":"2022-blake3-aes-128-gcm"}', 1, 1, '2026-12-24 12:48:41', '2026-12-24 12:48:41'),
		(3, 'shadowsocks', '["1"]', 'SS256', 1.0, 's3.example.com', '8389', 8389, '{"cipher":"2022-blake3-aes-256-gcm"}', 1, 1, '2026-12-24 12:49:04', '2026-12-24 12:49:04')`).Error; err != nil {
		t.Fatal(err)
	}

	assertParity := func(label string, db *gorm.DB) {
		t.Helper()
		var s1, s3 model.Server
		if err := db.First(&s1, 1).Error; err != nil {
			t.Fatalf("[%s] load server 1: %v", label, err)
		}
		if err := db.First(&s3, 3).Error; err != nil {
			t.Fatalf("[%s] load server 3: %v", label, err)
		}
		if s1.CreatedAtUnix() != wantUnix1 || protocol.DeriveSS2022ServerKeyForServer(&s1, nil) != wantKey1 {
			t.Fatalf("[%s] node 1 mismatch: unix=%d (want %d) key=%s (want %s)", label, s1.CreatedAtUnix(), wantUnix1, protocol.DeriveSS2022ServerKeyForServer(&s1, nil), wantKey1)
		}
		if s3.CreatedAtUnix() != wantUnix3 || protocol.DeriveSS2022ServerKeyForServer(&s3, nil) != wantKey3 {
			t.Fatalf("[%s] node 3 mismatch: unix=%d (want %d) key=%s (want %s)", label, s3.CreatedAtUnix(), wantUnix3, protocol.DeriveSS2022ServerKeyForServer(&s3, nil), wantKey3)
		}
	}

	// Mode A: direct attach
	assertParity("ModeA", srcDB)

	// Mode B: cross-DB import
	modeBDB, _ := openTestSQLite(t, "xboard-modeb-ss2022.sqlite")
	if _, err := NewImporter().ImportFromDSN(ctx, modeBDB, ImportOptions{
		SourceDriver:   "sqlite",
		SourceDSN:      srcDSN,
		TruncateTarget: true,
		Verify:         true,
	}); err != nil {
		t.Fatalf("Mode B import failed: %v", err)
	}
	assertParity("ModeB", modeBDB)

	// Mode C: .jsonl.gz archive export -> import
	var buf bytes.Buffer
	if _, err := ExportArchive(ctx, srcDB, &buf, ExportOptions{}); err != nil {
		t.Fatalf("Mode C export failed: %v", err)
	}
	modeCDB, _ := openTestSQLite(t, "xboard-modec-ss2022.sqlite")
	if _, err := ImportArchive(ctx, modeCDB, bytes.NewReader(buf.Bytes()), ArchiveImportOptions{TruncateTarget: true}); err != nil {
		t.Fatalf("Mode C import failed: %v", err)
	}
	assertParity("ModeC", modeCDB)
}
