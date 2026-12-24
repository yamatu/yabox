package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/internal/protocol"
)

// UpgradeOptions controls Mode A safe additive in-place upgrade of an existing Xboard / V2Board DB.
type UpgradeOptions struct {
	TablePrefix string `json:"table_prefix,omitempty"`
	DryRun      bool   `json:"dry_run"`
	BackupPath  string `json:"backup_path,omitempty"` // optional pre-upgrade .jsonl.gz snapshot path
	FixEmails   bool   `json:"fix_emails"`
	FixResetAt  bool   `json:"fix_reset_at"`
}

// UpgradeReport summarizes Mode A in-place upgrade checks and applied steps.
type UpgradeReport struct {
	DryRun        bool              `json:"dry_run"`
	BackupCreated string            `json:"backup_created,omitempty"`
	Before        *InspectionReport `json:"before"`
	After         *InspectionReport `json:"after,omitempty"`
	StepsApplied  []string          `json:"steps_applied"`
	Warnings      []string          `json:"warnings"`
	DurationMS    int64             `json:"duration_ms"`
}

// ImportOptions configures Mode B cross-engine migration from an external Xboard/V2Board DB.
type ImportOptions struct {
	SourceDriver      string `json:"driver"`
	SourceDSN         string `json:"dsn"`
	SourceTablePrefix string `json:"table_prefix,omitempty"`
	TargetTablePrefix string `json:"target_table_prefix,omitempty"`
	DryRun            bool   `json:"dry_run"`
	BatchSize         int    `json:"batch_size,omitempty"`
	TruncateTarget    bool   `json:"truncate_target"`
	Verify            bool   `json:"verify"`
}

// VerificationReport compares source and target invariants after Mode B import.
type VerificationReport struct {
	Passed               bool             `json:"passed"`
	RowCountMatches      map[string]bool  `json:"row_count_matches"`
	SourceUserBalanceSum int64            `json:"source_user_balance_sum"`
	TargetUserBalanceSum int64            `json:"target_user_balance_sum"`
	SourceUserTrafficSum int64            `json:"source_user_traffic_sum"`
	TargetUserTrafficSum int64            `json:"target_user_traffic_sum"`
	SS2022KeysVerified   int              `json:"ss2022_keys_verified"`
	Mismatches           []string         `json:"mismatches,omitempty"`
}

// ImportReport matches Console UI MigrationImportResultDTO plus detailed diagnostics.
type ImportReport struct {
	DryRun                bool                `json:"dry_run"`
	TablesImported        map[string]int64    `json:"tables_imported"`
	LegacyServersUpgraded map[string]int64    `json:"legacy_servers_upgraded,omitempty"`
	Warnings              []string            `json:"warnings"`
	DurationMS            int64               `json:"duration_ms"`
	Verification          *VerificationReport `json:"verification,omitempty"`
}

// Importer executes Mode A (in-place attach & additive upgrade) and Mode B (cross-engine import).
type Importer struct {
	inspector *Inspector
}

// NewImporter constructs an Importer.
func NewImporter() *Importer {
	return &Importer{inspector: NewInspector()}
}

// ValidateInPlace verifies Mode A drop-in attach compatibility on an existing DB without modifying it.
func (imp *Importer) ValidateInPlace(ctx context.Context, db *gorm.DB, tablePrefix string) (*InspectionReport, error) {
	return imp.inspector.InspectDB(ctx, db, tablePrefix)
}

// UpgradeInPlace performs Mode A safe additive schema upgrades and historical Xboard/V2Board
// evolution steps on an attached database without ever dropping data or altering v2_server.created_at.
func (imp *Importer) UpgradeInPlace(ctx context.Context, db *gorm.DB, opts UpgradeOptions) (*UpgradeReport, error) {
	if db == nil {
		return nil, errors.New("target database handle is nil")
	}
	prefix, err := normalizePrefix(opts.TablePrefix)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	before, err := imp.inspector.InspectDB(ctx, db, prefix)
	if err != nil {
		return nil, fmt.Errorf("pre-upgrade inspection failed: %w", err)
	}

	report := &UpgradeReport{
		DryRun:       opts.DryRun,
		Before:       before,
		StepsApplied: []string{},
		Warnings:     append([]string(nil), before.Warnings...),
	}

	if len(before.EmailCollisions) > 0 && !opts.FixEmails {
		return report, fmt.Errorf("cannot upgrade: %d email collision(s) detected (set FixEmails or run `yabox migrate fix-email`)", len(before.EmailCollisions))
	}

	// Optional pre-upgrade portable backup archive before any mutation.
	if !opts.DryRun && strings.TrimSpace(opts.BackupPath) != "" {
		if dir := filepath.Dir(opts.BackupPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create backup dir: %w", err)
			}
		}
		f, err := os.Create(opts.BackupPath)
		if err != nil {
			return nil, fmt.Errorf("create backup file %q: %w", opts.BackupPath, err)
		}
		_, exportErr := ExportArchive(ctx, db, f, ExportOptions{TablePrefix: prefix})
		closeErr := f.Close()
		if exportErr != nil {
			return nil, fmt.Errorf("pre-upgrade backup export failed: %w", exportErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close backup file: %w", closeErr)
		}
		report.BackupCreated = opts.BackupPath
		report.StepsApplied = append(report.StepsApplied, "created pre-upgrade snapshot backup: "+opts.BackupPath)
	}

	// Plan or apply additive schema migration.
	if len(before.MissingTables) > 0 || len(before.MissingColumns) > 0 {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, fmt.Sprintf(
				"[dry-run] create %d missing table(s) and add %d missing column(s)",
				len(before.MissingTables), len(before.MissingColumns),
			))
		} else {
			saved := model.TablePrefix
			model.TablePrefix = prefix
			if err := ensureMissingColumnsAccurate(ctx, db, prefix); err != nil {
				model.TablePrefix = saved
				return nil, fmt.Errorf("additive column pre-check failed: %w", err)
			}
			err := database.Migrate(db.WithContext(ctx))
			model.TablePrefix = saved
			if err != nil {
				return nil, fmt.Errorf("additive schema migration failed: %w", err)
			}
			report.StepsApplied = append(report.StepsApplied, fmt.Sprintf(
				"applied additive schema migration (%d tables, %d columns)",
				len(before.MissingTables), len(before.MissingColumns),
			))
		}
	}

	dialect := database.Dialect(db)

	// Step 1: Unify legacy V2Board 1.7.x split server tables -> v2_server.
	if len(before.LegacyServerTables) > 0 {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, fmt.Sprintf(
				"[dry-run] unify %d legacy per-type server table(s) into %sserver",
				len(before.LegacyServerTables), prefix,
			))
		} else {
			upgraded, err := upgradeLegacyServerTablesInPlace(ctx, db, prefix)
			if err != nil {
				return nil, fmt.Errorf("upgrade legacy server tables: %w", err)
			}
			var total int64
			for _, n := range upgraded {
				total += n
			}
			if total > 0 {
				report.StepsApplied = append(report.StepsApplied, fmt.Sprintf(
					"unified %d legacy V2Board 1.7.x server row(s) into %sserver preserving created_at & code",
					total, prefix,
				))
			}
		}
	}

	// Step 2: Backfill v2_plan.prices JSON from legacy cent columns.
	if before.PlanPriceFormat == PlanPriceFormatLegacyCents || before.PlanPriceFormat == PlanPriceFormatMixed {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, "[dry-run] migrate legacy plan cent columns into v2_plan.prices JSON (yuan)")
		} else {
			n, err := migratePlanCentColumnsInPlace(ctx, db, dialect, prefix)
			if err != nil {
				return nil, fmt.Errorf("migrate plan cent columns: %w", err)
			}
			if n > 0 {
				report.StepsApplied = append(report.StepsApplied, fmt.Sprintf("migrated %d plan row(s) from legacy cent columns to prices JSON", n))
			}
		}
	}

	// Step 3: Normalize legacy v2_order.period keys (*_price -> canonical).
	if db.WithContext(ctx).Migrator().HasTable(prefix + "order") {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, "[dry-run] normalize legacy v2_order.period values")
		} else {
			n, err := normalizeOrderPeriodsInPlace(ctx, db, dialect, prefix)
			if err != nil {
				return nil, fmt.Errorf("normalize order periods: %w", err)
			}
			if n > 0 {
				report.StepsApplied = append(report.StepsApplied, fmt.Sprintf("normalized %d legacy v2_order.period value(s)", n))
			}
		}
	}

	// Step 4: Copy legacy v2_order.refund_amount -> surplus_credit.
	if before.HasLegacyRefundAmount {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, "[dry-run] copy v2_order.refund_amount to surplus_credit")
		} else {
			q := fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s IS NULL AND %s IS NOT NULL",
				quoteIdent(dialect, prefix+"order"),
				quoteIdent(dialect, "surplus_credit"),
				quoteIdent(dialect, "refund_amount"),
				quoteIdent(dialect, "surplus_credit"),
				quoteIdent(dialect, "refund_amount"),
			)
			res := db.WithContext(ctx).Exec(q)
			if res.Error != nil {
				return nil, fmt.Errorf("copy refund_amount to surplus_credit: %w", res.Error)
			}
			report.StepsApplied = append(report.StepsApplied, fmt.Sprintf("copied refund_amount -> surplus_credit on %d order(s)", res.RowsAffected))
		}
	}

	// Step 5: Handle pre-2026-04 v2_ticket.reply_status inversion when last_reply_user_id was newly added.
	if before.TicketNeedsReplyInversion {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, "[dry-run] invert legacy v2_ticket.reply_status (0<->1) and backfill last_reply_user_id")
		} else {
			if err := fixLegacyTicketReplyStatusInPlace(ctx, db, dialect, prefix); err != nil {
				return nil, fmt.Errorf("normalize ticket reply_status: %w", err)
			}
			report.StepsApplied = append(report.StepsApplied, "inverted legacy v2_ticket.reply_status and backfilled last_reply_user_id")
		}
	}

	// Step 6 & 7: Backfill VLESS Reality uTLS & Trojan TLS settings (NEVER mutating created_at!).
	if db.WithContext(ctx).Migrator().HasTable(prefix + "server") {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, "[dry-run] normalize VLESS Reality uTLS & Trojan tls_settings")
		} else {
			n, err := normalizeServerProtocolSettingsInPlace(ctx, db, dialect, prefix)
			if err != nil {
				return nil, fmt.Errorf("normalize server protocol_settings: %w", err)
			}
			if n > 0 {
				report.StepsApplied = append(report.StepsApplied, fmt.Sprintf("normalized protocol_settings on %d server(s)", n))
			}
		}
	}

	// Step 8: Migrate legacy subscribe_template_* settings into v2_subscribe_templates.
	if before.HasLegacySubTemplates {
		if opts.DryRun {
			report.StepsApplied = append(report.StepsApplied, "[dry-run] migrate v2_settings subscribe_template_* rows into v2_subscribe_templates")
		} else {
			n, err := migrateLegacySubTemplatesInPlace(ctx, db, dialect, prefix)
			if err != nil {
				return nil, fmt.Errorf("migrate subscribe templates: %w", err)
			}
			if n > 0 {
				report.StepsApplied = append(report.StepsApplied, fmt.Sprintf("migrated %d subscribe template(s) from v2_settings", n))
			}
		}
	}

	// Step 9: Optional email collision fix & next_reset_at backfill.
	if opts.FixEmails {
		fixRep, err := FixEmailCollisionsWithPrefix(ctx, db, prefix, opts.DryRun)
		if err != nil {
			return nil, fmt.Errorf("fix email collisions: %w", err)
		}
		if fixRep.NormalizedCount > 0 || fixRep.DeduplicatedCount > 0 {
			report.StepsApplied = append(report.StepsApplied, fmt.Sprintf(
				"email normalization: %d normalized, %d deduplicated (dry_run=%v)",
				fixRep.NormalizedCount, fixRep.DeduplicatedCount, opts.DryRun,
			))
		}
	}
	if opts.FixResetAt {
		resetRep, err := FixNextResetAtWithPrefix(ctx, db, prefix, opts.DryRun)
		if err != nil {
			return nil, fmt.Errorf("fix next_reset_at: %w", err)
		}
		if resetRep.FixedUsers > 0 {
			report.StepsApplied = append(report.StepsApplied, fmt.Sprintf(
				"backfilled next_reset_at on %d active user(s) (dry_run=%v)",
				resetRep.FixedUsers, opts.DryRun,
			))
		}
	}

	if !opts.DryRun {
		after, err := imp.inspector.InspectDB(ctx, db, prefix)
		if err == nil {
			report.After = after
		}
	}
	report.DurationMS = time.Since(started).Milliseconds()
	return report, nil
}

// ImportFromDSN executes Mode B cross-engine migration from an external source DSN into targetDB.
func (imp *Importer) ImportFromDSN(ctx context.Context, targetDB *gorm.DB, opts ImportOptions) (*ImportReport, error) {
	srcDB, err := openIsolatedDB(opts.SourceDriver, opts.SourceDSN)
	if err != nil {
		return nil, fmt.Errorf("open source database: %w", err)
	}
	defer func() { _ = database.Close(srcDB) }()

	return imp.ImportFromDB(ctx, srcDB, targetDB, opts)
}

// ImportFromDB executes Mode B cross-engine migration from an already-open sourceDB into targetDB.
// Preserves exact primary keys, bcrypt/legacy passwords, balances, traffic, UUIDs, tokens,
// v2_server.created_at (SS2022 server_key), JSON blobs, and automatically upgrades legacy
// V2Board 1.7.x split server tables and legacy plan cent columns.
func (imp *Importer) ImportFromDB(ctx context.Context, sourceDB, targetDB *gorm.DB, opts ImportOptions) (*ImportReport, error) {
	if sourceDB == nil {
		return nil, errors.New("source database handle is nil")
	}
	if targetDB == nil {
		return nil, errors.New("target database handle is nil")
	}

	srcPrefix, err := normalizePrefix(opts.SourceTablePrefix)
	if err != nil {
		return nil, fmt.Errorf("source table_prefix: %w", err)
	}
	dstPrefix := opts.TargetTablePrefix
	if strings.TrimSpace(dstPrefix) == "" {
		dstPrefix = model.TablePrefix
	}
	dstPrefix, err = normalizePrefix(dstPrefix)
	if err != nil {
		return nil, fmt.Errorf("target table_prefix: %w", err)
	}

	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}

	started := time.Now()
	inspection, err := imp.inspector.InspectDB(ctx, sourceDB, srcPrefix)
	if err != nil {
		return nil, fmt.Errorf("inspect source db: %w", err)
	}

	report := &ImportReport{
		DryRun:                opts.DryRun,
		TablesImported:        map[string]int64{},
		LegacyServersUpgraded: map[string]int64{},
		Warnings:              append([]string(nil), inspection.Warnings...),
	}

	if !inspection.Ready {
		return report, fmt.Errorf("source database failed pre-flight checks: %s", strings.Join(inspection.Errors, "; "))
	}

	// Ensure target schema exists when not dry-run.
	if !opts.DryRun {
		saved := model.TablePrefix
		model.TablePrefix = dstPrefix
		migErr := database.Migrate(targetDB.WithContext(ctx))
		model.TablePrefix = saved
		if migErr != nil {
			return nil, fmt.Errorf("migrate target schema: %w", migErr)
		}
	}

	srcDialect := database.Dialect(sourceDB)
	dstDialect := database.Dialect(targetDB)

	// Load source rows table-by-table in strict dependency order.
	err = func() error {
		if opts.DryRun {
			return imp.runImportPipeline(ctx, sourceDB, nil, srcDialect, dstDialect, srcPrefix, dstPrefix, inspection, batchSize, false, report)
		}
		return targetDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if opts.TruncateTarget {
				if err := truncateCanonicalTables(tx, dstDialect, dstPrefix); err != nil {
					return err
				}
			}
			if err := imp.runImportPipeline(ctx, sourceDB, tx, srcDialect, dstDialect, srcPrefix, dstPrefix, inspection, batchSize, opts.TruncateTarget, report); err != nil {
				return err
			}
			if dstDialect == database.DialectPostgres {
				if err := resetPostgresSequences(tx, dstPrefix); err != nil {
					return err
				}
			}
			return nil
		})
	}()
	if err != nil {
		return report, err
	}

	if opts.Verify && !opts.DryRun {
		ver, err := verifyImportIntegrity(ctx, sourceDB, targetDB, srcPrefix, dstPrefix, report)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("verification check warning: %v", err))
		} else {
			report.Verification = ver
			if !ver.Passed {
				return report, fmt.Errorf("post-import verification detected mismatches: %s", strings.Join(ver.Mismatches, "; "))
			}
		}
	}

	report.DurationMS = time.Since(started).Milliseconds()
	return report, nil
}

func (imp *Importer) runImportPipeline(
	ctx context.Context,
	sourceDB, targetTx *gorm.DB,
	srcDialect, dstDialect, srcPrefix, dstPrefix string,
	inspection *InspectionReport,
	batchSize int,
	targetWasTruncated bool,
	report *ImportReport,
) error {
	srcMigrator := sourceDB.WithContext(ctx).Migrator()
	var maxServerID int64

	for _, td := range canonicalTables {
		srcTbl := physicalTableName(srcPrefix, td)
		dstTbl := physicalTableName(dstPrefix, td)

		if !srcMigrator.HasTable(srcTbl) {
			// Legacy V2Board may lack v2_server while having split server tables!
			if td.Key == "server" && len(inspection.LegacyServerTables) > 0 {
				upgradedServers, perProto, err := readLegacySplitServers(ctx, sourceDB, srcDialect, srcPrefix, maxServerID)
				if err != nil {
					return fmt.Errorf("read legacy split server tables: %w", err)
				}
				for k, v := range perProto {
					report.LegacyServersUpgraded[k] = v
				}
				if targetTx != nil && len(upgradedServers) > 0 {
					if err := insertServerRows(targetTx, dstTbl, upgradedServers, batchSize, targetWasTruncated); err != nil {
						return err
					}
				}
				report.TablesImported[dstTbl] = int64(len(upgradedServers))
			}
			continue
		}

		rawRows, err := readTableOrdered(ctx, sourceDB, srcDialect, srcTbl)
		if err != nil {
			return fmt.Errorf("read source table %s: %w", srcTbl, err)
		}

		// Handle unified v2_server + any additional legacy split server tables.
		if td.Key == "server" {
			servers := make([]model.Server, 0, len(rawRows))
			existingCode := make(map[string]bool, len(rawRows))
			for _, r := range rawRows {
				srv := mapRowToServer(r)
				if srv.ID > maxServerID {
					maxServerID = srv.ID
				}
				if srv.Code != nil {
					existingCode[srv.Type+":"+*srv.Code] = true
				}
				servers = append(servers, srv)
			}
			if len(inspection.LegacyServerTables) > 0 {
				legacyServers, perProto, err := readLegacySplitServers(ctx, sourceDB, srcDialect, srcPrefix, maxServerID)
				if err != nil {
					return fmt.Errorf("read legacy split server tables: %w", err)
				}
				for _, ls := range legacyServers {
					key := ls.Type + ":"
					if ls.Code != nil {
						key += *ls.Code
					}
					if existingCode[key] {
						continue
					}
					servers = append(servers, ls)
				}
				for k, v := range perProto {
					report.LegacyServersUpgraded[k] = v
				}
			}
			if targetTx != nil && len(servers) > 0 {
				if err := insertServerRows(targetTx, dstTbl, servers, batchSize, targetWasTruncated); err != nil {
					return err
				}
			}
			report.TablesImported[dstTbl] = int64(len(servers))
			continue
		}

		if len(rawRows) == 0 {
			report.TablesImported[dstTbl] = 0
			continue
		}

		if targetTx != nil {
			if err := insertCanonicalRows(targetTx, td.Key, dstTbl, rawRows, inspection, batchSize, targetWasTruncated); err != nil {
				return fmt.Errorf("import %s -> %s: %w", srcTbl, dstTbl, err)
			}
		}
		report.TablesImported[dstTbl] = int64(len(rawRows))
	}

	// Also migrate legacy subscribe_template_* entries from v2_settings if v2_subscribe_templates was absent in source.
	if targetTx != nil && inspection.HasLegacySubTemplates && !srcMigrator.HasTable(srcPrefix+"subscribe_templates") {
		n, err := migrateLegacySubTemplatesInPlace(ctx, targetTx, dstDialect, dstPrefix)
		if err == nil && n > 0 {
			report.TablesImported[dstPrefix+"subscribe_templates"] += n
		}
	}

	return nil
}

func readTableOrdered(ctx context.Context, db *gorm.DB, dialect, tableName string) ([]map[string]any, error) {
	colSet, err := getColumnSet(ctx, db, tableName)
	if err != nil {
		return nil, err
	}
	orderClause := ""
	if colSet["id"] {
		orderClause = " ORDER BY " + quoteIdent(dialect, "id") + " ASC"
	}
	q := fmt.Sprintf("SELECT * FROM %s%s", quoteIdent(dialect, tableName), orderClause)
	return scanRawQuery(ctx, db, q)
}

func insertBatch[T any](tx *gorm.DB, tableName string, items []T, batchSize int, truncated bool) error {
	if len(items) == 0 {
		return nil
	}
	db := tx.Table(tableName).Session(&gorm.Session{SkipHooks: true})
	if !truncated {
		db = db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			UpdateAll: true,
		})
	}
	return db.CreateInBatches(items, batchSize).Error
}

func insertServerRows(tx *gorm.DB, dstTbl string, servers []model.Server, batchSize int, truncated bool) error {
	return insertBatch(tx, dstTbl, servers, batchSize, truncated)
}

func insertCanonicalRows(
	tx *gorm.DB,
	key, dstTbl string,
	rows []map[string]any,
	inspection *InspectionReport,
	batchSize int,
	truncated bool,
) error {
	invertTicket := inspection != nil && inspection.TicketNeedsReplyInversion

	switch key {
	case "server_group":
		out := make([]model.ServerGroup, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToServerGroup(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "server_route":
		out := make([]model.ServerRoute, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToServerRoute(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "plan":
		out := make([]model.Plan, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToPlan(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "user":
		out := make([]model.User, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToUser(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "server_machine":
		out := make([]model.ServerMachine, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToServerMachine(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "server":
		out := make([]model.Server, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToServer(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "server_machine_load_history":
		out := make([]model.ServerMachineLoadHistory, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToServerMachineLoadHistory(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "coupon":
		out := make([]model.Coupon, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToCoupon(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "payment":
		out := make([]model.Payment, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToPayment(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "order":
		out := make([]model.Order, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToOrder(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "invite_code":
		out := make([]model.InviteCode, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToInviteCode(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "commission_log":
		out := make([]model.CommissionLog, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToCommissionLog(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "ticket":
		out := make([]model.Ticket, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToTicket(r, invertTicket))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "ticket_message":
		out := make([]model.TicketMessage, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToTicketMessage(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "notice":
		out := make([]model.Notice, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToNotice(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "knowledge":
		out := make([]model.Knowledge, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToKnowledge(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "gift_card_template":
		out := make([]model.GiftCardTemplate, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToGiftCardTemplate(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "gift_card_code":
		out := make([]model.GiftCardCode, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToGiftCardCode(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "gift_card_usage":
		out := make([]model.GiftCardUsage, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToGiftCardUsage(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "stat":
		out := make([]model.Stat, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToStat(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "stat_user":
		out := make([]model.StatUser, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToStatUser(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "stat_server":
		out := make([]model.StatServer, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToStatServer(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "traffic_reset_logs":
		out := make([]model.TrafficResetLog, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToTrafficResetLog(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "settings":
		out := make([]model.Setting, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToSetting(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "plugins":
		out := make([]model.Plugin, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToPlugin(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "subscribe_templates":
		out := make([]model.SubscribeTemplate, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToSubscribeTemplate(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "mail_templates":
		out := make([]model.MailTemplate, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToMailTemplate(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "mail_log":
		out := make([]model.MailLog, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToMailLog(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "admin_audit_log":
		out := make([]model.AdminAuditLog, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToAdminAuditLog(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	case "personal_access_tokens":
		out := make([]model.PersonalAccessToken, 0, len(rows))
		for _, r := range rows {
			out = append(out, mapRowToPersonalAccessToken(r))
		}
		return insertBatch(tx, dstTbl, out, batchSize, truncated)
	default:
		return fmt.Errorf("unknown canonical table key %q", key)
	}
}

// --- Legacy V2Board 1.7.x Split Server Table Upgrader ---

func readLegacySplitServers(ctx context.Context, db *gorm.DB, dialect, prefix string, startID int64) ([]model.Server, map[string]int64, error) {
	migrator := db.WithContext(ctx).Migrator()
	nextID := startID
	perProto := make(map[string]int64)
	var all []model.Server

	// Track (protocol, old_id) -> new_id for accurate parent_id remapping.
	idMap := make(map[string]map[int64]int64)
	type pendingParent struct {
		idx         int
		proto       string
		oldParentID int64
	}
	var parentFixups []pendingParent

	for _, spec := range legacyServerTableSpecs {
		tbl := prefix + spec.Suffix
		if !migrator.HasTable(tbl) {
			continue
		}
		rows, err := readTableOrdered(ctx, db, dialect, tbl)
		if err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			continue
		}
		if idMap[spec.Protocol] == nil {
			idMap[spec.Protocol] = make(map[int64]int64, len(rows))
		}
		for _, r := range rows {
			nextID++
			oldID := asInt64(r["id"])
			idMap[spec.Protocol][oldID] = nextID

			srv := convertLegacyServerRow(spec.Protocol, r, nextID)
			if oldParent := asInt64Ptr(r["parent_id"]); oldParent != nil && *oldParent > 0 {
				parentFixups = append(parentFixups, pendingParent{
					idx:         len(all),
					proto:       spec.Protocol,
					oldParentID: *oldParent,
				})
				srv.ParentID = nil
			}
			all = append(all, srv)
			perProto[tbl]++
		}
	}

	for _, f := range parentFixups {
		if mapped, ok := idMap[f.proto][f.oldParentID]; ok {
			id := mapped
			all[f.idx].ParentID = &id
		}
	}

	return all, perProto, nil
}

func convertLegacyServerRow(proto string, r map[string]any, newID int64) model.Server {
	oldIDStr := strconv.FormatInt(asInt64(r["id"]), 10)
	enabled := true

	groupRaw := r["group_ids"]
	if groupRaw == nil {
		groupRaw = r["group_id"]
	}
	routeRaw := r["route_ids"]
	if routeRaw == nil {
		routeRaw = r["route_id"]
	}

	rate := asFloat64(r["rate"])
	if rate <= 0 {
		rate = 1.0
	}

	portStr := strings.TrimSpace(asString(r["port"]))
	serverPort := asInt(r["server_port"])
	if portStr == "" && serverPort > 0 {
		portStr = strconv.Itoa(serverPort)
	}
	if serverPort == 0 && portStr != "" {
		serverPort = protocol.RandomPort(portStr, 443)
	}

	ps := buildLegacyProtocolSettings(proto, r)

	createdAt := asFlexibleTimePtr(r["created_at"])
	updatedAt := asFlexibleTimePtr(r["updated_at"])
	if createdAt == nil {
		createdAt = model.NowFlexibleTimePtr()
	}
	if updatedAt == nil {
		updatedAt = createdAt
	}

	return model.Server{
		ID:               newID,
		Type:             proto,
		Code:             &oldIDStr,
		GroupIDs:         asStringIDSlice(groupRaw),
		RouteIDs:         asInt64Slice(routeRaw),
		Name:             asString(r["name"]),
		Rate:             rate,
		Tags:             asStringSlice(r["tags"]),
		Host:             asString(r["host"]),
		Port:             portStr,
		ServerPort:       serverPort,
		ProtocolSettings: ps,
		Show:             asBool(r["show"]),
		Enabled:          &enabled,
		Sort:             asIntPtr(r["sort"]),
		CreatedAt:        createdAt,
		UpdatedAt:        updatedAt,
	}
}

func buildLegacyProtocolSettings(proto string, r map[string]any) *model.ProtocolSettings {
	ps := &model.ProtocolSettings{}

	// Support both snake_case and camelCase V2Board 1.7.x column names.
	netSettingsRaw := firstPresent(r, "network_settings", "networksettings")
	tlsSettingsRaw := firstPresent(r, "tls_settings", "tlssettings")
	realityRaw := firstPresent(r, "reality_settings", "realitysettings")

	switch proto {
	case model.ProtocolShadowsocks:
		cipher := strings.TrimSpace(asString(r["cipher"]))
		if cipher == "" {
			cipher = "aes-256-gcm"
		}
		ps.Cipher = &cipher
		if obfs := strings.TrimSpace(asString(r["obfs"])); obfs != "" {
			ps.Obfs = &obfs
		}
		ps.ObfsSettings = asJSONMap(r["obfs_settings"])
		if p := strings.TrimSpace(asString(r["plugin"])); p != "" {
			ps.Plugin = &p
		}
		if po := strings.TrimSpace(asString(r["plugin_opts"])); po != "" {
			ps.PluginOpts = &po
		}

	case model.ProtocolVMess:
		tlsMode := asInt(r["tls"])
		ps.TLSMode = &tlsMode
		net := strings.TrimSpace(asString(r["network"]))
		if net == "" {
			net = "tcp"
		}
		ps.Network = &net
		ps.NetworkSettings = asJSONMap(netSettingsRaw)
		if ts := parseTLSSettingsFromAny(tlsSettingsRaw); ts != nil {
			ps.TLSSettings = ts
		}
		if rules := r["rules"]; rules != nil {
			var parsed any
			if err := json.Unmarshal([]byte(asString(rules)), &parsed); err == nil {
				ps.Rules = parsed
			}
		}

	case model.ProtocolTrojan:
		tlsMode := 1
		if r["tls"] != nil {
			if m := asInt(r["tls"]); m > 0 {
				tlsMode = m
			}
		}
		ps.TLSMode = &tlsMode
		net := strings.TrimSpace(asString(r["network"]))
		if net == "" {
			net = "tcp"
		}
		ps.Network = &net
		ps.NetworkSettings = asJSONMap(netSettingsRaw)
		sni := strings.TrimSpace(asString(r["server_name"]))
		allowInsecure := asBool(firstPresent(r, "allow_insecure", "insecure"))
		if sni != "" {
			ps.ServerName = &sni
		}
		ps.AllowInsecure = &allowInsecure
		ts := parseTLSSettingsFromAny(tlsSettingsRaw)
		if ts == nil {
			ts = &model.TLSSettings{}
		}
		if ts.ServerName == nil && sni != "" {
			ts.ServerName = &sni
		}
		if allowInsecure {
			ts.AllowInsecure = true
		}
		ps.TLSSettings = ts

	case model.ProtocolVLESS:
		tlsMode := asInt(r["tls"])
		ps.TLSMode = &tlsMode
		net := strings.TrimSpace(asString(r["network"]))
		if net == "" {
			net = "tcp"
		}
		ps.Network = &net
		ps.NetworkSettings = asJSONMap(netSettingsRaw)
		if flow := strings.TrimSpace(asString(r["flow"])); flow != "" {
			ps.Flow = &flow
		}
		if ts := parseTLSSettingsFromAny(tlsSettingsRaw); ts != nil {
			ps.TLSSettings = ts
		}
		if rs := parseRealitySettingsFromAny(realityRaw); rs != nil {
			ps.RealitySettings = rs
		}
		// Backfill uTLS for VLESS Reality (migration 2026_04_19).
		if tlsMode == 2 {
			ps.UTLS = &model.UTLSSettings{Enabled: true, Fingerprint: "chrome"}
		}

	case model.ProtocolHysteria:
		ver := asInt(r["version"])
		if ver == 0 {
			ver = 2
		}
		ps.Version = &ver
		up := asIntPtr(r["up_mbps"])
		down := asIntPtr(r["down_mbps"])
		if up != nil || down != nil {
			ps.Bandwidth = &model.HysteriaBandwidth{Up: up, Down: down}
		}
		obfsType := strings.TrimSpace(asString(r["obfs"]))
		obfsPass := strings.TrimSpace(asString(r["obfs_password"]))
		if obfsType != "" || obfsPass != "" {
			if obfsType == "" {
				obfsType = "salamander"
			}
			var passPtr *string
			if obfsPass != "" {
				passPtr = &obfsPass
			}
			ps.HysteriaObfs = &model.HysteriaObfs{
				Open:     true,
				Type:     obfsType,
				Password: passPtr,
			}
		}
		tlsObj := &model.TLSSettings{
			AllowInsecure: asBool(firstPresent(r, "insecure", "allow_insecure")),
		}
		if sni := strings.TrimSpace(asString(r["server_name"])); sni != "" {
			tlsObj.ServerName = &sni
		}
		ps.TLS = tlsObj

	case model.ProtocolTUIC:
		ver := asInt(r["version"])
		if ver == 0 {
			ver = 5
		}
		ps.Version = &ver
		cc := strings.TrimSpace(asString(r["congestion_control"]))
		if cc == "" {
			cc = "cubic"
		}
		ps.CongestionControl = &cc
		udpMode := strings.TrimSpace(asString(r["udp_relay_mode"]))
		if udpMode == "" {
			udpMode = "native"
		}
		ps.UDPRelayMode = &udpMode
		if alpn := asStringSlice(r["alpn"]); len(alpn) > 0 {
			ps.ALPN = []string(alpn)
		} else {
			ps.ALPN = []string{"h3"}
		}
		tlsObj := &model.TLSSettings{
			AllowInsecure: asBool(firstPresent(r, "insecure", "allow_insecure")),
		}
		if sni := strings.TrimSpace(asString(r["server_name"])); sni != "" {
			tlsObj.ServerName = &sni
		}
		ps.TLS = tlsObj
	}

	return ps
}

func firstPresent(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

func parseTLSSettingsFromAny(v any) *model.TLSSettings {
	if v == nil {
		return nil
	}
	var raw []byte
	switch t := v.(type) {
	case string:
		raw = []byte(strings.TrimSpace(t))
	case []byte:
		raw = t
	default:
		raw, _ = json.Marshal(t)
	}
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "[]" {
		return nil
	}
	var ts model.TLSSettings
	if err := json.Unmarshal(raw, &ts); err != nil {
		return nil
	}
	return &ts
}

func parseRealitySettingsFromAny(v any) *model.RealitySettings {
	if v == nil {
		return nil
	}
	var raw []byte
	switch t := v.(type) {
	case string:
		raw = []byte(strings.TrimSpace(t))
	case []byte:
		raw = t
	default:
		raw, _ = json.Marshal(t)
	}
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "[]" {
		return nil
	}
	var rs model.RealitySettings
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil
	}
	return &rs
}

// --- Mode A In-Place Evolution Helpers ---

// ensureMissingColumnsAccurate uses Migrator.ColumnTypes (PRAGMA table_info / information_schema)
// to add any missing GORM model columns on existing tables before database.Migrate creates indexes.
// This avoids false positives in glebarez/sqlite's substring-based HasColumn for 1-char columns like "t".
func ensureMissingColumnsAccurate(ctx context.Context, db *gorm.DB, prefix string) error {
	migrator := db.WithContext(ctx).Migrator()
	for _, m := range database.AllModels() {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil || stmt.Schema == nil {
			continue
		}
		tbl := stmt.Schema.Table
		if !migrator.HasTable(tbl) {
			continue
		}
		colSet, err := getColumnSet(ctx, db, tbl)
		if err != nil {
			continue
		}
		for _, field := range stmt.Schema.Fields {
			if field.DBName == "" || field.IgnoreMigration {
				continue
			}
			if !colSet[strings.ToLower(field.DBName)] {
				if err := migrator.AddColumn(m, field.DBName); err != nil {
					return fmt.Errorf("add column %s.%s: %w", tbl, field.DBName, err)
				}
			}
		}
	}
	return nil
}

func upgradeLegacyServerTablesInPlace(ctx context.Context, db *gorm.DB, prefix string) (map[string]int64, error) {
	dialect := database.Dialect(db)
	serverTable := prefix + "server"
	var maxID int64
	_ = db.WithContext(ctx).Raw(fmt.Sprintf("SELECT COALESCE(MAX(%s), 0) FROM %s", quoteIdent(dialect, "id"), quoteIdent(dialect, serverTable))).Scan(&maxID).Error

	existing := make(map[string]bool)
	if rows, err := scanRawQuery(ctx, db, fmt.Sprintf("SELECT %s, %s FROM %s", quoteIdent(dialect, "type"), quoteIdent(dialect, "code"), quoteIdent(dialect, serverTable))); err == nil {
		for _, r := range rows {
			if code := strings.TrimSpace(asString(r["code"])); code != "" {
				existing[model.NormalizeServerType(asString(r["type"]))+":"+code] = true
			}
		}
	}

	legacyServers, perProto, err := readLegacySplitServers(ctx, db, dialect, prefix, maxID)
	if err != nil {
		return nil, err
	}

	toInsert := make([]model.Server, 0, len(legacyServers))
	for _, srv := range legacyServers {
		key := srv.Type + ":"
		if srv.Code != nil {
			key += *srv.Code
		}
		if existing[key] {
			continue
		}
		toInsert = append(toInsert, srv)
	}

	if len(toInsert) > 0 {
		if err := insertServerRows(db.WithContext(ctx), serverTable, toInsert, 500, true); err != nil {
			return nil, err
		}
	}
	return perProto, nil
}

func migratePlanCentColumnsInPlace(ctx context.Context, db *gorm.DB, dialect, prefix string) (int64, error) {
	planTable := prefix + "plan"
	rows, err := readTableOrdered(ctx, db, dialect, planTable)
	if err != nil {
		return 0, err
	}
	var updated int64
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stmt := fmt.Sprintf("UPDATE %s SET %s = ?, %s = ? WHERE %s = ?",
			quoteIdent(dialect, planTable),
			quoteIdent(dialect, "prices"),
			quoteIdent(dialect, "sell"),
			quoteIdent(dialect, "id"),
		)
		for _, r := range rows {
			existingPrices := parsePlanPrices(r)
			if existingRaw := strings.TrimSpace(asString(r["prices"])); existingRaw != "" && existingRaw != "null" && existingRaw != "{}" && existingRaw != "[]" {
				continue
			}
			if len(existingPrices) == 0 {
				continue
			}
			encoded, err := json.Marshal(existingPrices)
			if err != nil {
				return err
			}
			sell := asBool(r["sell"])
			if r["sell"] == nil {
				sell = asBool(r["show"])
			}
			if err := tx.Exec(stmt, string(encoded), sell, asInt64(r["id"])).Error; err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	return updated, err
}

func normalizeOrderPeriodsInPlace(ctx context.Context, db *gorm.DB, dialect, prefix string) (int64, error) {
	orderTable := prefix + "order"
	var total int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for legacy, canonical := range legacyPlanPriceColumns {
			q := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?",
				quoteIdent(dialect, orderTable),
				quoteIdent(dialect, "period"),
				quoteIdent(dialect, "period"),
			)
			res := tx.Exec(q, canonical, legacy)
			if res.Error != nil {
				return res.Error
			}
			total += res.RowsAffected
		}
		return nil
	})
	return total, err
}

func fixLegacyTicketReplyStatusInPlace(ctx context.Context, db *gorm.DB, dialect, prefix string) error {
	ticketTable := prefix + "ticket"
	msgTable := prefix + "ticket_message"

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Invert 0 <-> 1 in a single atomic statement.
		invQ := fmt.Sprintf("UPDATE %s SET %s = CASE WHEN %s = 0 THEN 1 WHEN %s = 1 THEN 0 ELSE %s END",
			quoteIdent(dialect, ticketTable),
			quoteIdent(dialect, "reply_status"),
			quoteIdent(dialect, "reply_status"),
			quoteIdent(dialect, "reply_status"),
			quoteIdent(dialect, "reply_status"),
		)
		if err := tx.Exec(invQ).Error; err != nil {
			return err
		}

		if !tx.Migrator().HasTable(msgTable) {
			return nil
		}
		msgs, err := scanRawQuery(ctx, tx, fmt.Sprintf("SELECT %s, %s FROM %s ORDER BY %s ASC",
			quoteIdent(dialect, "ticket_id"),
			quoteIdent(dialect, "user_id"),
			quoteIdent(dialect, msgTable),
			quoteIdent(dialect, "id"),
		))
		if err != nil {
			return err
		}
		lastReplyByTicket := make(map[int64]int64)
		for _, m := range msgs {
			lastReplyByTicket[asInt64(m["ticket_id"])] = asInt64(m["user_id"])
		}
		updQ := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?",
			quoteIdent(dialect, ticketTable),
			quoteIdent(dialect, "last_reply_user_id"),
			quoteIdent(dialect, "id"),
		)
		for tid, uid := range lastReplyByTicket {
			if err := tx.Exec(updQ, uid, tid).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func normalizeServerProtocolSettingsInPlace(ctx context.Context, db *gorm.DB, dialect, prefix string) (int64, error) {
	serverTable := prefix + "server"
	rows, err := readTableOrdered(ctx, db, dialect, serverTable)
	if err != nil {
		return 0, err
	}

	var updated int64
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updQ := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?",
			quoteIdent(dialect, serverTable),
			quoteIdent(dialect, "protocol_settings"),
			quoteIdent(dialect, "id"),
		)
		for _, r := range rows {
			psRaw := r["protocol_settings"]
			if psRaw == nil {
				continue
			}
			var ps model.ProtocolSettings
			switch t := psRaw.(type) {
			case string, []byte:
				if err := ps.Scan(t); err != nil {
					continue
				}
			default:
				b, err := json.Marshal(t)
				if err != nil || ps.Scan(b) != nil {
					continue
				}
			}

			srvType := model.NormalizeServerType(asString(r["type"]))
			changed := false
			switch srvType {
			case model.ProtocolVLESS:
				if ps.TLSModeInt() == 2 && ps.UTLS == nil {
					ps.UTLS = &model.UTLSSettings{Enabled: true, Fingerprint: "chrome"}
					changed = true
				}
			case model.ProtocolTrojan:
				if (ps.ServerName != nil || ps.AllowInsecure != nil) && ps.TLSSettings == nil {
					ts := &model.TLSSettings{ServerName: ps.ServerName}
					if ps.AllowInsecure != nil {
						ts.AllowInsecure = *ps.AllowInsecure
					}
					ps.TLSSettings = ts
					changed = true
				}
			}
			if !changed {
				continue
			}
			val, err := ps.Value()
			if err != nil {
				return err
			}
			if err := tx.Exec(updQ, val, asInt64(r["id"])).Error; err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	return updated, err
}

func migrateLegacySubTemplatesInPlace(ctx context.Context, db *gorm.DB, dialect, prefix string) (int64, error) {
	settingsTable := prefix + "settings"
	tplTable := prefix + "subscribe_templates"
	if !db.WithContext(ctx).Migrator().HasTable(settingsTable) || !db.WithContext(ctx).Migrator().HasTable(tplTable) {
		return 0, nil
	}

	q := fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s LIKE ?",
		quoteIdent(dialect, "name"),
		quoteIdent(dialect, "value"),
		quoteIdent(dialect, settingsTable),
		quoteIdent(dialect, "name"),
	)
	rows, err := scanRawQuery(ctx, db, q, "subscribe_template_%")
	if err != nil || len(rows) == 0 {
		return 0, err
	}

	var migrated int64
	now := model.NowFlexibleTimePtr()
	for _, r := range rows {
		rawName := asString(r["name"])
		client := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(rawName)), "subscribe_template_")
		if client == "" {
			continue
		}
		var existing int64
		chkQ := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s = ?", quoteIdent(dialect, tplTable), quoteIdent(dialect, "name"))
		if err := db.WithContext(ctx).Raw(chkQ, client).Scan(&existing).Error; err == nil && existing > 0 {
			continue
		}
		content := asStringPtr(r["value"])
		tpl := model.SubscribeTemplate{
			Name:      client,
			Content:   content,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := db.WithContext(ctx).Table(tplTable).Session(&gorm.Session{SkipHooks: true}).Create(&tpl).Error; err != nil {
			return migrated, err
		}
		migrated++
	}
	return migrated, nil
}

// --- Truncation, Sequence Reset & Post-Import Verification ---

func truncateCanonicalTables(tx *gorm.DB, dialect, prefix string) error {
	migrator := tx.Migrator()
	// Delete in reverse dependency order so foreign keys (e.g. server_machine_load_history -> server_machine) stay valid.
	for i := len(canonicalTables) - 1; i >= 0; i-- {
		tbl := physicalTableName(prefix, canonicalTables[i])
		if !migrator.HasTable(tbl) {
			continue
		}
		q := fmt.Sprintf("DELETE FROM %s", quoteIdent(dialect, tbl))
		if err := tx.Exec(q).Error; err != nil {
			return fmt.Errorf("clear target table %s: %w", tbl, err)
		}
	}
	return nil
}

func resetPostgresSequences(tx *gorm.DB, prefix string) error {
	migrator := tx.Migrator()
	for _, td := range canonicalTables {
		tbl := physicalTableName(prefix, td)
		if !migrator.HasTable(tbl) {
			continue
		}
		q := fmt.Sprintf(
			`SELECT setval(pg_get_serial_sequence('%s', 'id'), COALESCE((SELECT MAX("id") FROM %s), 1), (SELECT COUNT(*) > 0 FROM %s))`,
			tbl, quoteIdent(database.DialectPostgres, tbl), quoteIdent(database.DialectPostgres, tbl),
		)
		if err := tx.Exec(q).Error; err != nil {
			// Ignore if table lacks serial sequence.
			continue
		}
	}
	return nil
}

func verifyImportIntegrity(
	ctx context.Context,
	sourceDB, targetDB *gorm.DB,
	srcPrefix, dstPrefix string,
	importReport *ImportReport,
) (*VerificationReport, error) {
	srcDialect := database.Dialect(sourceDB)
	dstDialect := database.Dialect(targetDB)

	ver := &VerificationReport{
		Passed:          true,
		RowCountMatches: map[string]bool{},
	}

	// 1. Compare expected imported row counts vs actual target counts.
	for dstTbl, expected := range importReport.TablesImported {
		actual, err := countTableRows(ctx, targetDB, dstDialect, dstTbl)
		if err != nil {
			ver.Passed = false
			ver.Mismatches = append(ver.Mismatches, fmt.Sprintf("%s: unable to count target rows: %v", dstTbl, err))
			continue
		}
		match := actual >= expected
		if expected == actual {
			match = true
		}
		ver.RowCountMatches[dstTbl] = match
		if !match {
			ver.Passed = false
			ver.Mismatches = append(ver.Mismatches, fmt.Sprintf("%s: expected >=%d rows, got %d", dstTbl, expected, actual))
		}
	}

	// 2. Compare user balance & traffic totals.
	srcUserTbl := srcPrefix + "user"
	dstUserTbl := dstPrefix + "user"
	if sourceDB.WithContext(ctx).Migrator().HasTable(srcUserTbl) && targetDB.WithContext(ctx).Migrator().HasTable(dstUserTbl) {
		var srcBal, dstBal, srcTraf, dstTraf int64
		_ = sourceDB.WithContext(ctx).Raw(fmt.Sprintf("SELECT COALESCE(SUM(%s), 0) FROM %s", quoteIdent(srcDialect, "balance"), quoteIdent(srcDialect, srcUserTbl))).Scan(&srcBal).Error
		_ = targetDB.WithContext(ctx).Raw(fmt.Sprintf("SELECT COALESCE(SUM(%s), 0) FROM %s", quoteIdent(dstDialect, "balance"), quoteIdent(dstDialect, dstUserTbl))).Scan(&dstBal).Error
		_ = sourceDB.WithContext(ctx).Raw(fmt.Sprintf("SELECT COALESCE(SUM(%s + %s), 0) FROM %s", quoteIdent(srcDialect, "u"), quoteIdent(srcDialect, "d"), quoteIdent(srcDialect, srcUserTbl))).Scan(&srcTraf).Error
		_ = targetDB.WithContext(ctx).Raw(fmt.Sprintf("SELECT COALESCE(SUM(%s + %s), 0) FROM %s", quoteIdent(dstDialect, "u"), quoteIdent(dstDialect, "d"), quoteIdent(dstDialect, dstUserTbl))).Scan(&dstTraf).Error

		ver.SourceUserBalanceSum = srcBal
		ver.TargetUserBalanceSum = dstBal
		ver.SourceUserTrafficSum = srcTraf
		ver.TargetUserTrafficSum = dstTraf

		if srcBal != dstBal {
			ver.Passed = false
			ver.Mismatches = append(ver.Mismatches, fmt.Sprintf("user balance sum mismatch: source=%d target=%d", srcBal, dstBal))
		}
		if srcTraf != dstTraf {
			ver.Passed = false
			ver.Mismatches = append(ver.Mismatches, fmt.Sprintf("user traffic sum mismatch: source=%d target=%d", srcTraf, dstTraf))
		}
	}

	// 3. Verify SS2022 server_key derivation parity between source and target servers.
	srcSrvTbl := srcPrefix + "server"
	dstSrvTbl := dstPrefix + "server"
	if sourceDB.WithContext(ctx).Migrator().HasTable(srcSrvTbl) && targetDB.WithContext(ctx).Migrator().HasTable(dstSrvTbl) {
		srcRows, err1 := readTableOrdered(ctx, sourceDB, srcDialect, srcSrvTbl)
		dstRows, err2 := readTableOrdered(ctx, targetDB, dstDialect, dstSrvTbl)
		if err1 == nil && err2 == nil {
			srcMap := make(map[int64]model.Server, len(srcRows))
			for _, r := range srcRows {
				s := mapRowToServer(r)
				srcMap[s.ID] = s
			}
			dstMap := make(map[int64]model.Server, len(dstRows))
			for _, r := range dstRows {
				s := mapRowToServer(r)
				dstMap[s.ID] = s
			}
			for id, srcSrv := range srcMap {
				var srcParent *model.Server
				if srcSrv.ParentID != nil {
					if p, ok := srcMap[*srcSrv.ParentID]; ok {
						srcParent = &p
					}
				}
				srcKey := protocol.DeriveSS2022ServerKeyForServer(&srcSrv, srcParent)
				if srcKey == "" {
					continue
				}
				dstSrv, ok := dstMap[id]
				if !ok {
					ver.Passed = false
					ver.Mismatches = append(ver.Mismatches, fmt.Sprintf("SS2022 server id=%d missing in target", id))
					continue
				}
				var dstParent *model.Server
				if dstSrv.ParentID != nil {
					if p, ok := dstMap[*dstSrv.ParentID]; ok {
						dstParent = &p
					}
				}
				dstKey := protocol.DeriveSS2022ServerKeyForServer(&dstSrv, dstParent)
				if srcKey != dstKey {
					ver.Passed = false
					ver.Mismatches = append(ver.Mismatches, fmt.Sprintf("SS2022 server_key mismatch on server id=%d: source=%s target=%s", id, srcKey, dstKey))
				} else {
					ver.SS2022KeysVerified++
				}
			}
		}
	}

	return ver, nil
}

// --- Canonical Row -> GORM Model Mappers (shared by Mode B Importer & Mode C Archive Restore) ---

func mapRowToServerGroup(r map[string]any) model.ServerGroup {
	return model.ServerGroup{
		ID:        asInt64(r["id"]),
		Name:      asString(r["name"]),
		CreatedAt: asInt64(r["created_at"]),
		UpdatedAt: asInt64(r["updated_at"]),
	}
}

func mapRowToServerRoute(r map[string]any) model.ServerRoute {
	return model.ServerRoute{
		ID:          asInt64(r["id"]),
		Remarks:     asString(r["remarks"]),
		Match:       asStringSlice(r["match"]),
		Action:      asString(r["action"]),
		ActionValue: asStringPtr(r["action_value"]),
		CreatedAt:   asInt64(r["created_at"]),
		UpdatedAt:   asInt64(r["updated_at"]),
	}
}

func parsePlanPrices(r map[string]any) model.PlanPrices {
	if rawPrices := r["prices"]; rawPrices != nil {
		var p model.PlanPrices
		switch t := rawPrices.(type) {
		case string, []byte:
			_ = p.Scan(t)
		default:
			if b, err := json.Marshal(t); err == nil {
				_ = p.Scan(b)
			}
		}
		if len(p) > 0 {
			return p
		}
	}
	// Fallback to legacy V2Board cent columns (month_price, quarter_price, etc. / 100.0).
	prices := make(model.PlanPrices)
	keys := make([]string, 0, len(legacyPlanPriceColumns))
	for k := range legacyPlanPriceColumns {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, col := range keys {
		canonical := legacyPlanPriceColumns[col]
		if cents := asInt64Ptr(r[col]); cents != nil && *cents >= 0 {
			prices[canonical] = math.Round(float64(*cents)) / 100.0
		}
	}
	if len(prices) == 0 {
		return nil
	}
	return prices
}

func mapRowToPlan(r map[string]any) model.Plan {
	sell := asBool(r["sell"])
	if r["sell"] == nil {
		sell = asBool(r["show"])
	}
	renew := true
	if r["renew"] != nil {
		renew = asBool(r["renew"])
	}
	return model.Plan{
		ID:                 asInt64(r["id"]),
		GroupID:            asInt64Ptr(r["group_id"]),
		TransferEnable:     asInt64Ptr(r["transfer_enable"]),
		Name:               asString(r["name"]),
		Prices:             parsePlanPrices(r),
		Sell:               sell,
		SpeedLimit:         asIntPtr(r["speed_limit"]),
		DeviceLimit:        asIntPtr(r["device_limit"]),
		Show:               asBool(r["show"]),
		Sort:               asIntPtr(r["sort"]),
		Renew:              renew,
		Content:            asStringPtr(r["content"]),
		Tags:               asStringSlice(r["tags"]),
		ResetTrafficMethod: asIntPtr(r["reset_traffic_method"]),
		CapacityLimit:      asIntPtr(r["capacity_limit"]),
		CreatedAt:          asInt64(r["created_at"]),
		UpdatedAt:          asInt64(r["updated_at"]),
	}
}

func mapRowToUser(r map[string]any) model.User {
	remindExpire := true
	if r["remind_expire"] != nil {
		remindExpire = asBool(r["remind_expire"])
	}
	remindTraffic := true
	if r["remind_traffic"] != nil {
		remindTraffic = asBool(r["remind_traffic"])
	}
	return model.User{
		ID:                asInt64(r["id"]),
		InviteUserID:      asInt64Ptr(r["invite_user_id"]),
		TelegramID:        asInt64Ptr(r["telegram_id"]),
		Email:             asString(r["email"]),
		Password:          asString(r["password"]),
		PasswordAlgo:      asStringPtr(r["password_algo"]),
		PasswordSalt:      asStringPtr(r["password_salt"]),
		Balance:           asInt64(r["balance"]),
		Discount:          asIntPtr(r["discount"]),
		CommissionType:    asInt(r["commission_type"]),
		CommissionRate:    asIntPtr(r["commission_rate"]),
		CommissionBalance: asInt64(r["commission_balance"]),
		T:                 asInt64(r["t"]),
		U:                 asInt64(r["u"]),
		D:                 asInt64(r["d"]),
		TransferEnable:    asInt64(r["transfer_enable"]),
		Banned:            asBool(r["banned"]),
		IsAdmin:           asBool(r["is_admin"]),
		LastLoginAt:       asInt64Ptr(r["last_login_at"]),
		IsStaff:           asBool(r["is_staff"]),
		LastLoginIP:       asInt64Ptr(r["last_login_ip"]),
		UUID:              asString(r["uuid"]),
		GroupID:           asInt64Ptr(r["group_id"]),
		PlanID:            asInt64Ptr(r["plan_id"]),
		SpeedLimit:        asIntPtr(r["speed_limit"]),
		RemindExpire:      remindExpire,
		RemindTraffic:     remindTraffic,
		Token:             asString(r["token"]),
		ExpiredAt:         asInt64Ptr(r["expired_at"]),
		NextResetAt:       asInt64Ptr(r["next_reset_at"]),
		LastResetAt:       asInt64Ptr(r["last_reset_at"]),
		ResetCount:        asInt(r["reset_count"]),
		DeviceLimit:       asIntPtr(r["device_limit"]),
		OnlineCount:       asIntPtr(r["online_count"]),
		LastOnlineAt:      asFlexibleTimePtr(r["last_online_at"]),
		Remarks:           asStringPtr(r["remarks"]),
		CreatedAt:         asInt64(r["created_at"]),
		UpdatedAt:         asInt64(r["updated_at"]),
	}
}

func mapRowToServerMachine(r map[string]any) model.ServerMachine {
	isActive := true
	if r["is_active"] != nil {
		isActive = asBool(r["is_active"])
	}
	var loadStatus *model.MachineLoadStatus
	if lsRaw := r["load_status"]; lsRaw != nil {
		var ls model.MachineLoadStatus
		switch t := lsRaw.(type) {
		case string, []byte:
			if err := ls.Scan(t); err == nil {
				loadStatus = &ls
			}
		default:
			if b, err := json.Marshal(t); err == nil {
				if err := ls.Scan(b); err == nil {
					loadStatus = &ls
				}
			}
		}
	}
	return model.ServerMachine{
		ID:         asInt64(r["id"]),
		Name:       asString(r["name"]),
		Token:      asString(r["token"]),
		Notes:      asStringPtr(r["notes"]),
		IsActive:   isActive,
		LastSeenAt: asInt64Ptr(r["last_seen_at"]),
		LoadStatus: loadStatus,
		CreatedAt:  asFlexibleTimePtr(r["created_at"]),
		UpdatedAt:  asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToServer(r map[string]any) model.Server {
	var ps *model.ProtocolSettings
	if psRaw := r["protocol_settings"]; psRaw != nil {
		var parsed model.ProtocolSettings
		switch t := psRaw.(type) {
		case string, []byte:
			if err := parsed.Scan(t); err == nil {
				ps = &parsed
			}
		default:
			if b, err := json.Marshal(t); err == nil {
				if err := parsed.Scan(b); err == nil {
					ps = &parsed
				}
			}
		}
	}

	var certCfg *model.CertConfig
	if ccRaw := r["cert_config"]; ccRaw != nil {
		var parsed model.CertConfig
		switch t := ccRaw.(type) {
		case string, []byte:
			if err := parsed.Scan(t); err == nil {
				certCfg = &parsed
			}
		default:
			if b, err := json.Marshal(t); err == nil {
				if err := parsed.Scan(b); err == nil {
					certCfg = &parsed
				}
			}
		}
	}

	var rateRanges model.RateTimeRanges
	if rrRaw := r["rate_time_ranges"]; rrRaw != nil {
		switch t := rrRaw.(type) {
		case string, []byte:
			_ = rateRanges.Scan(t)
		default:
			if b, err := json.Marshal(t); err == nil {
				_ = rateRanges.Scan(b)
			}
		}
	}

	enabled := asBoolPtr(r["enabled"])
	if enabled == nil {
		t := true
		enabled = &t
	}

	srvType := model.NormalizeServerType(asString(r["type"]))
	// Apply VLESS Reality uTLS & Trojan TLS normalizations automatically.
	if ps != nil {
		if srvType == model.ProtocolVLESS && ps.TLSModeInt() == 2 && ps.UTLS == nil {
			ps.UTLS = &model.UTLSSettings{Enabled: true, Fingerprint: "chrome"}
		}
		if srvType == model.ProtocolTrojan && (ps.ServerName != nil || ps.AllowInsecure != nil) && ps.TLSSettings == nil {
			ts := &model.TLSSettings{ServerName: ps.ServerName}
			if ps.AllowInsecure != nil {
				ts.AllowInsecure = *ps.AllowInsecure
			}
			ps.TLSSettings = ts
		}
	}

	return model.Server{
		ID:               asInt64(r["id"]),
		Type:             srvType,
		Code:             asStringPtr(r["code"]),
		ParentID:         asInt64Ptr(r["parent_id"]),
		MachineID:        asInt64Ptr(r["machine_id"]),
		GroupIDs:         asStringIDSlice(r["group_ids"]),
		RouteIDs:         asInt64Slice(r["route_ids"]),
		Name:             asString(r["name"]),
		Rate:             asFloat64(r["rate"]),
		TransferEnable:   asInt64Ptr(r["transfer_enable"]),
		U:                asInt64(r["u"]),
		D:                asInt64(r["d"]),
		RateTimeEnable:   asBool(r["rate_time_enable"]),
		RateTimeRanges:   rateRanges,
		Tags:             asStringSlice(r["tags"]),
		Host:             asString(r["host"]),
		Port:             asString(r["port"]),
		ServerPort:       asInt(r["server_port"]),
		ProtocolSettings: ps,
		CustomOutbounds:  asJSONArray(r["custom_outbounds"]),
		CustomRoutes:     asJSONArray(r["custom_routes"]),
		CertConfig:       certCfg,
		Show:             asBool(r["show"]),
		Enabled:          enabled,
		Sort:             asIntPtr(r["sort"]),
		CreatedAt:        asFlexibleTimePtr(r["created_at"]),
		UpdatedAt:        asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToServerMachineLoadHistory(r map[string]any) model.ServerMachineLoadHistory {
	return model.ServerMachineLoadHistory{
		ID:          asInt64(r["id"]),
		MachineID:   asInt64(r["machine_id"]),
		CPU:         asFloat64(r["cpu"]),
		MemTotal:    asUint64(r["mem_total"]),
		MemUsed:     asUint64(r["mem_used"]),
		DiskTotal:   asUint64(r["disk_total"]),
		DiskUsed:    asUint64(r["disk_used"]),
		NetInSpeed:  asFloat64Ptr(r["net_in_speed"]),
		NetOutSpeed: asFloat64Ptr(r["net_out_speed"]),
		RecordedAt:  asInt64(r["recorded_at"]),
		CreatedAt:   asFlexibleTimePtr(r["created_at"]),
		UpdatedAt:   asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToCoupon(r map[string]any) model.Coupon {
	limitPeriods := asStringSlice(r["limit_period"])
	for i, p := range limitPeriods {
		limitPeriods[i] = model.NormalizePeriodKey(p)
	}
	return model.Coupon{
		ID:               asInt64(r["id"]),
		Code:             asString(r["code"]),
		Name:             asString(r["name"]),
		Type:             asInt(r["type"]),
		Value:            asInt64(r["value"]),
		Show:             asBool(r["show"]),
		LimitUse:         asIntPtr(r["limit_use"]),
		LimitUseWithUser: asIntPtr(r["limit_use_with_user"]),
		LimitPlanIDs:     asStringIDSlice(r["limit_plan_ids"]),
		LimitPeriod:      limitPeriods,
		StartedAt:        asInt64(r["started_at"]),
		EndedAt:          asInt64(r["ended_at"]),
		CreatedAt:        asInt64(r["created_at"]),
		UpdatedAt:        asInt64(r["updated_at"]),
	}
}

func mapRowToPayment(r map[string]any) model.Payment {
	cfgMap := asJSONMap(r["config"])
	if cfgMap == nil {
		cfgMap = model.JSONMap{}
	}
	return model.Payment{
		ID:                 asInt64(r["id"]),
		UUID:               asString(r["uuid"]),
		Payment:            asString(r["payment"]),
		Name:               asString(r["name"]),
		Icon:               asStringPtr(r["icon"]),
		Config:             cfgMap,
		NotifyDomain:       asStringPtr(r["notify_domain"]),
		HandlingFeeFixed:   asInt64Ptr(r["handling_fee_fixed"]),
		HandlingFeePercent: asFloat64Ptr(r["handling_fee_percent"]),
		Enable:             asBool(r["enable"]),
		Sort:               asIntPtr(r["sort"]),
		CreatedAt:          asInt64(r["created_at"]),
		UpdatedAt:          asInt64(r["updated_at"]),
	}
}

func mapRowToOrder(r map[string]any) model.Order {
	surplusCredit := asInt64Ptr(r["surplus_credit"])
	if surplusCredit == nil && r["refund_amount"] != nil {
		surplusCredit = asInt64Ptr(r["refund_amount"])
	}
	return model.Order{
		ID:                      asInt64(r["id"]),
		InviteUserID:            asInt64Ptr(r["invite_user_id"]),
		UserID:                  asInt64(r["user_id"]),
		PlanID:                  asInt64(r["plan_id"]),
		CouponID:                asInt64Ptr(r["coupon_id"]),
		PaymentID:               asInt64Ptr(r["payment_id"]),
		Type:                    asInt(r["type"]),
		Period:                  model.NormalizePeriodKey(asString(r["period"])),
		TradeNo:                 asString(r["trade_no"]),
		CallbackNo:              asStringPtr(r["callback_no"]),
		TotalAmount:             asInt64(r["total_amount"]),
		HandlingAmount:          asInt64Ptr(r["handling_amount"]),
		DiscountAmount:          asInt64Ptr(r["discount_amount"]),
		SurplusAmount:           asInt64Ptr(r["surplus_amount"]),
		SurplusCredit:           surplusCredit,
		BalanceAmount:           asInt64Ptr(r["balance_amount"]),
		SurplusOrderIDs:         asInt64Slice(r["surplus_order_ids"]),
		Status:                  asInt(r["status"]),
		CommissionStatus:        asInt(r["commission_status"]),
		CommissionBalance:       asInt64(r["commission_balance"]),
		ActualCommissionBalance: asInt64Ptr(r["actual_commission_balance"]),
		PaidAt:                  asInt64Ptr(r["paid_at"]),
		CreatedAt:               asInt64(r["created_at"]),
		UpdatedAt:               asInt64(r["updated_at"]),
	}
}

func mapRowToInviteCode(r map[string]any) model.InviteCode {
	return model.InviteCode{
		ID:        asInt64(r["id"]),
		UserID:    asInt64(r["user_id"]),
		Code:      asString(r["code"]),
		Status:    asInt(r["status"]),
		PV:        asInt64(r["pv"]),
		CreatedAt: asInt64(r["created_at"]),
		UpdatedAt: asInt64(r["updated_at"]),
	}
}

func mapRowToCommissionLog(r map[string]any) model.CommissionLog {
	return model.CommissionLog{
		ID:           asInt64(r["id"]),
		InviteUserID: asInt64(r["invite_user_id"]),
		UserID:       asInt64(r["user_id"]),
		TradeNo:      asString(r["trade_no"]),
		OrderAmount:  asInt64(r["order_amount"]),
		GetAmount:    asInt64(r["get_amount"]),
		CreatedAt:    asInt64(r["created_at"]),
		UpdatedAt:    asInt64(r["updated_at"]),
	}
}

func mapRowToTicket(r map[string]any, invertReplyStatus bool) model.Ticket {
	replyStatus := asInt(r["reply_status"])
	if invertReplyStatus {
		switch replyStatus {
		case 0:
			replyStatus = 1
		case 1:
			replyStatus = 0
		}
	}
	return model.Ticket{
		ID:              asInt64(r["id"]),
		UserID:          asInt64(r["user_id"]),
		Subject:         asString(r["subject"]),
		Level:           asInt(r["level"]),
		Status:          asInt(r["status"]),
		ReplyStatus:     replyStatus,
		LastReplyUserID: asInt64Ptr(r["last_reply_user_id"]),
		CreatedAt:       asInt64(r["created_at"]),
		UpdatedAt:       asInt64(r["updated_at"]),
	}
}

func mapRowToTicketMessage(r map[string]any) model.TicketMessage {
	return model.TicketMessage{
		ID:        asInt64(r["id"]),
		UserID:    asInt64(r["user_id"]),
		TicketID:  asInt64(r["ticket_id"]),
		Message:   asString(r["message"]),
		CreatedAt: asInt64(r["created_at"]),
		UpdatedAt: asInt64(r["updated_at"]),
	}
}

func mapRowToNotice(r map[string]any) model.Notice {
	return model.Notice{
		ID:        asInt64(r["id"]),
		Sort:      asIntPtr(r["sort"]),
		Title:     asString(r["title"]),
		Content:   asString(r["content"]),
		Show:      asBool(r["show"]),
		ImgURL:    asStringPtr(r["img_url"]),
		Tags:      asStringSlice(r["tags"]),
		CreatedAt: asInt64(r["created_at"]),
		UpdatedAt: asInt64(r["updated_at"]),
	}
}

func mapRowToKnowledge(r map[string]any) model.Knowledge {
	return model.Knowledge{
		ID:        asInt64(r["id"]),
		Language:  asString(r["language"]),
		Category:  asString(r["category"]),
		Title:     asString(r["title"]),
		Body:      asString(r["body"]),
		Sort:      asIntPtr(r["sort"]),
		Show:      asBool(r["show"]),
		CreatedAt: asInt64(r["created_at"]),
		UpdatedAt: asInt64(r["updated_at"]),
	}
}

func mapRowToGiftCardTemplate(r map[string]any) model.GiftCardTemplate {
	rewards := asJSONMap(r["rewards"])
	if rewards == nil {
		rewards = model.JSONMap{}
	}
	themeColor := strings.TrimSpace(asString(r["theme_color"]))
	if themeColor == "" {
		themeColor = "#1890ff"
	}
	return model.GiftCardTemplate{
		ID:              asInt64(r["id"]),
		Name:            asString(r["name"]),
		Description:     asStringPtr(r["description"]),
		Type:            asInt(r["type"]),
		Status:          asBool(r["status"]),
		Conditions:      asJSONMap(r["conditions"]),
		Rewards:         rewards,
		Limits:          asJSONMap(r["limits"]),
		SpecialConfig:   asJSONMap(r["special_config"]),
		Icon:            asStringPtr(r["icon"]),
		BackgroundImage: asStringPtr(r["background_image"]),
		ThemeColor:      themeColor,
		Sort:            asInt(r["sort"]),
		AdminID:         asInt64(r["admin_id"]),
		CreatedAt:       asInt64(r["created_at"]),
		UpdatedAt:       asInt64(r["updated_at"]),
	}
}

func mapRowToGiftCardCode(r map[string]any) model.GiftCardCode {
	maxUsage := asInt(r["max_usage"])
	if maxUsage <= 0 {
		maxUsage = 1
	}
	return model.GiftCardCode{
		ID:            asInt64(r["id"]),
		TemplateID:    asInt64(r["template_id"]),
		Code:          asString(r["code"]),
		BatchID:       asStringPtr(r["batch_id"]),
		Status:        asInt(r["status"]),
		UserID:        asInt64Ptr(r["user_id"]),
		UsedAt:        asInt64Ptr(r["used_at"]),
		ExpiresAt:     asInt64Ptr(r["expires_at"]),
		ActualRewards: asJSONMap(r["actual_rewards"]),
		UsageCount:    asInt(r["usage_count"]),
		MaxUsage:      maxUsage,
		Metadata:      asJSONMap(r["metadata"]),
		CreatedAt:     asInt64(r["created_at"]),
		UpdatedAt:     asInt64(r["updated_at"]),
	}
}

func mapRowToGiftCardUsage(r map[string]any) model.GiftCardUsage {
	rewards := asJSONMap(r["rewards_given"])
	if rewards == nil {
		rewards = model.JSONMap{}
	}
	mult := asFloat64(r["multiplier_applied"])
	if mult <= 0 {
		mult = 1.0
	}
	return model.GiftCardUsage{
		ID:                asInt64(r["id"]),
		CodeID:            asInt64(r["code_id"]),
		TemplateID:        asInt64(r["template_id"]),
		UserID:            asInt64(r["user_id"]),
		InviteUserID:      asInt64Ptr(r["invite_user_id"]),
		RewardsGiven:      rewards,
		InviteRewards:     asJSONMap(r["invite_rewards"]),
		UserLevelAtUse:    asIntPtr(r["user_level_at_use"]),
		PlanIDAtUse:       asInt64Ptr(r["plan_id_at_use"]),
		MultiplierApplied: mult,
		IPAddress:         asStringPtr(r["ip_address"]),
		UserAgent:         asStringPtr(r["user_agent"]),
		Notes:             asStringPtr(r["notes"]),
		CreatedAt:         asInt64(r["created_at"]),
	}
}

func mapRowToStat(r map[string]any) model.Stat {
	transferTotal := strings.TrimSpace(asString(r["transfer_used_total"]))
	if transferTotal == "" {
		transferTotal = "0"
	}
	return model.Stat{
		ID:                asInt64(r["id"]),
		RecordAt:          asInt64(r["record_at"]),
		RecordType:        asString(r["record_type"]),
		OrderCount:        asInt64(r["order_count"]),
		OrderTotal:        asInt64(r["order_total"]),
		CommissionCount:   asInt64(r["commission_count"]),
		CommissionTotal:   asInt64(r["commission_total"]),
		PaidCount:         asInt64(r["paid_count"]),
		PaidTotal:         asInt64(r["paid_total"]),
		RegisterCount:     asInt64(r["register_count"]),
		InviteCount:       asInt64(r["invite_count"]),
		TransferUsedTotal: transferTotal,
		CreatedAt:         asInt64(r["created_at"]),
		UpdatedAt:         asInt64(r["updated_at"]),
	}
}

func mapRowToStatUser(r map[string]any) model.StatUser {
	return model.StatUser{
		ID:         asInt64(r["id"]),
		UserID:     asInt64(r["user_id"]),
		ServerRate: asFloat64(r["server_rate"]),
		U:          asInt64(r["u"]),
		D:          asInt64(r["d"]),
		RecordType: asString(r["record_type"]),
		RecordAt:   asInt64(r["record_at"]),
		CreatedAt:  asInt64(r["created_at"]),
		UpdatedAt:  asInt64(r["updated_at"]),
	}
}

func mapRowToStatServer(r map[string]any) model.StatServer {
	return model.StatServer{
		ID:         asInt64(r["id"]),
		ServerID:   asInt64(r["server_id"]),
		ServerType: asString(r["server_type"]),
		U:          asInt64(r["u"]),
		D:          asInt64(r["d"]),
		RecordType: asString(r["record_type"]),
		RecordAt:   asInt64(r["record_at"]),
		CreatedAt:  asInt64(r["created_at"]),
		UpdatedAt:  asInt64(r["updated_at"]),
	}
}

func mapRowToTrafficResetLog(r map[string]any) model.TrafficResetLog {
	var rt model.FlexibleTime
	if p := asFlexibleTimePtr(r["reset_time"]); p != nil {
		rt = *p
	}
	return model.TrafficResetLog{
		ID:            asInt64(r["id"]),
		UserID:        asInt64(r["user_id"]),
		ResetType:     asString(r["reset_type"]),
		ResetTime:     rt,
		OldUpload:     asInt64(r["old_upload"]),
		OldDownload:   asInt64(r["old_download"]),
		OldTotal:      asInt64(r["old_total"]),
		NewUpload:     asInt64(r["new_upload"]),
		NewDownload:   asInt64(r["new_download"]),
		NewTotal:      asInt64(r["new_total"]),
		TriggerSource: asString(r["trigger_source"]),
		Metadata:      asJSONMap(r["metadata"]),
		CreatedAt:     asFlexibleTimePtr(r["created_at"]),
		UpdatedAt:     asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToSetting(r map[string]any) model.Setting {
	return model.Setting{
		ID:        asInt64(r["id"]),
		Group:     asStringPtr(r["group"]),
		Type:      asStringPtr(r["type"]),
		Name:      strings.ToLower(strings.TrimSpace(asString(r["name"]))),
		Value:     asStringPtr(r["value"]),
		CreatedAt: asFlexibleTimePtr(r["created_at"]),
		UpdatedAt: asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToPlugin(r map[string]any) model.Plugin {
	pType := strings.TrimSpace(asString(r["type"]))
	if pType == "" {
		pType = "feature"
	}
	return model.Plugin{
		ID:          asInt64(r["id"]),
		Name:        asString(r["name"]),
		Code:        asString(r["code"]),
		Type:        pType,
		Version:     asString(r["version"]),
		IsEnabled:   asBool(r["is_enabled"]),
		Config:      asJSONMap(r["config"]),
		InstalledAt: asFlexibleTimePtr(r["installed_at"]),
		CreatedAt:   asFlexibleTimePtr(r["created_at"]),
		UpdatedAt:   asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToSubscribeTemplate(r map[string]any) model.SubscribeTemplate {
	return model.SubscribeTemplate{
		ID:        asInt64(r["id"]),
		Name:      asString(r["name"]),
		Content:   asStringPtr(r["content"]),
		CreatedAt: asFlexibleTimePtr(r["created_at"]),
		UpdatedAt: asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToMailTemplate(r map[string]any) model.MailTemplate {
	return model.MailTemplate{
		ID:        asInt64(r["id"]),
		Name:      asString(r["name"]),
		Subject:   asString(r["subject"]),
		Content:   asString(r["content"]),
		CreatedAt: asFlexibleTimePtr(r["created_at"]),
		UpdatedAt: asFlexibleTimePtr(r["updated_at"]),
	}
}

func mapRowToMailLog(r map[string]any) model.MailLog {
	return model.MailLog{
		ID:           asInt64(r["id"]),
		Email:        asString(r["email"]),
		Subject:      asString(r["subject"]),
		TemplateName: asString(r["template_name"]),
		Error:        asStringPtr(r["error"]),
		CreatedAt:    asInt64(r["created_at"]),
		UpdatedAt:    asInt64(r["updated_at"]),
	}
}

func mapRowToAdminAuditLog(r map[string]any) model.AdminAuditLog {
	return model.AdminAuditLog{
		ID:          asInt64(r["id"]),
		AdminID:     asInt64(r["admin_id"]),
		Action:      asString(r["action"]),
		Method:      asString(r["method"]),
		URI:         asString(r["uri"]),
		RequestData: asStringPtr(r["request_data"]),
		IP:          asStringPtr(r["ip"]),
		CreatedAt:   asInt64(r["created_at"]),
		UpdatedAt:   asInt64(r["updated_at"]),
	}
}

func mapRowToPersonalAccessToken(r map[string]any) model.PersonalAccessToken {
	return model.PersonalAccessToken{
		ID:            asUint64(r["id"]),
		TokenableType: asString(r["tokenable_type"]),
		TokenableID:   asInt64(r["tokenable_id"]),
		Name:          asString(r["name"]),
		Token:         asString(r["token"]),
		Abilities:     asStringPtr(r["abilities"]),
		LastUsedAt:    asFlexibleTimePtr(r["last_used_at"]),
		ExpiresAt:     asFlexibleTimePtr(r["expires_at"]),
		CreatedAt:     asFlexibleTimePtr(r["created_at"]),
		UpdatedAt:     asFlexibleTimePtr(r["updated_at"]),
	}
}
