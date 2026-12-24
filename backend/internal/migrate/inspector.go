package migrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

// SchemaGeneration identifies the detected database lineage.
const (
	GenerationYabox      = "yabox"
	GenerationXboardV2   = "xboard-v2"
	GenerationV2Board17x = "v2board-1.7.x"
	GenerationUnknown    = "unknown"
)

// PlanPriceFormat identifies how v2_plan prices are stored in the inspected DB.
const (
	PlanPriceFormatModernJSON   = "modern_json_yuan"
	PlanPriceFormatLegacyCents  = "legacy_cent_columns"
	PlanPriceFormatMixed        = "mixed"
	PlanPriceFormatEmpty        = "empty"
	PlanPriceFormatNone         = "none"
)

// Canonical table dependency order (parents before children).
// Unprefixed table personal_access_tokens is tracked explicitly alongside v2_* tables.
type tableDef struct {
	Key        string // logical key, e.g. "user", "personal_access_tokens"
	Unprefixed bool   // true only for personal_access_tokens
	Required   bool   // true for core tables needed for a valid migration source
}

var canonicalTables = []tableDef{
	{Key: "server_group", Required: false},
	{Key: "server_route", Required: false},
	{Key: "plan", Required: false},
	{Key: "user", Required: true},
	{Key: "server_machine", Required: false},
	{Key: "server", Required: false},
	{Key: "server_machine_load_history", Required: false},
	{Key: "coupon", Required: false},
	{Key: "payment", Required: false},
	{Key: "order", Required: false},
	{Key: "invite_code", Required: false},
	{Key: "commission_log", Required: false},
	{Key: "ticket", Required: false},
	{Key: "ticket_message", Required: false},
	{Key: "notice", Required: false},
	{Key: "knowledge", Required: false},
	{Key: "gift_card_template", Required: false},
	{Key: "gift_card_code", Required: false},
	{Key: "gift_card_usage", Required: false},
	{Key: "stat", Required: false},
	{Key: "stat_user", Required: false},
	{Key: "stat_server", Required: false},
	{Key: "traffic_reset_logs", Required: false},
	{Key: "settings", Required: false},
	{Key: "plugins", Required: false},
	{Key: "subscribe_templates", Required: false},
	{Key: "mail_templates", Required: false},
	{Key: "mail_log", Required: false},
	{Key: "admin_audit_log", Required: false},
	{Key: "personal_access_tokens", Unprefixed: true, Required: false},
}

// Legacy V2Board 1.7.x per-type server table suffixes mapped to canonical protocol type.
var legacyServerTableSpecs = []struct {
	Suffix   string
	Protocol string
}{
	{Suffix: "server_shadowsocks", Protocol: model.ProtocolShadowsocks},
	{Suffix: "server_vmess", Protocol: model.ProtocolVMess},
	{Suffix: "server_trojan", Protocol: model.ProtocolTrojan},
	{Suffix: "server_hysteria", Protocol: model.ProtocolHysteria},
	{Suffix: "server_vless", Protocol: model.ProtocolVLESS},
	{Suffix: "server_tuic", Protocol: model.ProtocolTUIC},
}

// Expected modern columns per logical table key for additive schema auditing.
var expectedModernColumns = map[string][]string{
	"user": {
		"password_algo", "password_salt", "next_reset_at", "last_reset_at",
		"reset_count", "device_limit", "online_count", "last_online_at", "remarks",
	},
	"plan": {
		"prices", "sell", "tags", "reset_traffic_method", "capacity_limit",
	},
	"order": {
		"surplus_credit", "actual_commission_balance", "surplus_order_ids",
	},
	"server": {
		"code", "machine_id", "transfer_enable", "u", "d",
		"rate_time_enable", "rate_time_ranges", "protocol_settings",
		"custom_outbounds", "custom_routes", "cert_config", "enabled",
	},
	"ticket": {
		"last_reply_user_id",
	},
	"notice": {
		"sort", "tags",
	},
	"server_machine_load_history": {
		"net_in_speed", "net_out_speed",
	},
}

var legacyPlanPriceColumns = map[string]string{
	"month_price":      model.PeriodMonthly,
	"quarter_price":    model.PeriodQuarterly,
	"half_year_price":  model.PeriodHalfYearly,
	"year_price":       model.PeriodYearly,
	"two_year_price":   model.PeriodTwoYearly,
	"three_year_price": model.PeriodThreeYearly,
	"onetime_price":    model.PeriodOnetime,
	"reset_price":      model.PeriodResetTraffic,
}

var safePrefixRE = regexp.MustCompile(`^[A-Za-z0-9_]*$`)

// InspectRequest configures an external database inspection via DSN.
type InspectRequest struct {
	Driver      string `json:"driver"`                 // mysql | postgres | sqlite
	DSN         string `json:"dsn"`                    // connection string or sqlite file path
	TablePrefix string `json:"table_prefix,omitempty"` // defaults to "v2_"
}

// EmailCollision represents two or more v2_user rows whose canonical NFC+IDNA email collides.
type EmailCollision struct {
	Normalized string   `json:"normalized"`
	Emails     []string `json:"emails"`
	UserIDs    []int64  `json:"user_ids,omitempty"`
}

// InvalidEmailRow records a user row whose email fails RFC/UTS46 validation.
type InvalidEmailRow struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
}

// InspectionReport is the comprehensive pre-flight diagnostic returned by Inspector.
// Its JSON keys align 1-to-1 with Console UI MigrationInspectReportDTO plus CLI details.
type InspectionReport struct {
	Driver                    string             `json:"driver"`
	DBVersion                 string             `json:"db_version,omitempty"`
	TablePrefix               string             `json:"table_prefix"`
	SchemaGeneration          string             `json:"schema_generation"`
	PresentTables             []string           `json:"present_tables"`
	MissingTables             []string           `json:"missing_tables"`
	MissingColumns            []string           `json:"missing_columns"`
	TableCounts               map[string]int64   `json:"table_counts"`
	LegacyServerTables        map[string]int64   `json:"legacy_server_tables,omitempty"`
	PasswordAlgos             map[string]int64   `json:"password_algos"`
	EmailCollisions           []EmailCollision   `json:"email_collisions"`
	InvalidEmails             []InvalidEmailRow  `json:"invalid_emails,omitempty"`
	NonNormalizedEmails       int64              `json:"non_normalized_emails"`
	PlanPriceFormat           string             `json:"plan_price_format"`
	MissingNextResetAtCount   int64              `json:"missing_next_reset_at_count"`
	TicketNeedsReplyInversion bool               `json:"ticket_needs_reply_inversion"`
	HasLegacyRefundAmount     bool               `json:"has_legacy_refund_amount"`
	HasLegacySubTemplates     bool               `json:"has_legacy_sub_templates"`
	Ready                     bool               `json:"ready"`
	Warnings                  []string           `json:"warnings"`
	Errors                    []string           `json:"errors"`
}

// EmailFixChange describes a single planned or applied email normalization/deduplication mutation.
type EmailFixChange struct {
	UserID   int64  `json:"user_id"`
	OldEmail string `json:"old_email"`
	NewEmail string `json:"new_email"`
	Reason   string `json:"reason"` // "normalize" | "deduplicate"
}

// EmailFixReport summarizes FixEmailCollisions execution.
type EmailFixReport struct {
	DryRun            bool             `json:"dry_run"`
	NormalizedCount   int              `json:"normalized_count"`
	DeduplicatedCount int              `json:"deduplicated_count"`
	SkippedInvalid    int              `json:"skipped_invalid"`
	Changes           []EmailFixChange `json:"changes"`
}

// ResetFixChange describes a single user's next_reset_at backfill.
type ResetFixChange struct {
	UserID         int64  `json:"user_id"`
	Email          string `json:"email"`
	ResetMethod    int    `json:"reset_method"`
	OldNextResetAt *int64 `json:"old_next_reset_at"`
	NewNextResetAt *int64 `json:"new_next_reset_at"`
}

// ResetFixReport summarizes FixNextResetAt execution.
type ResetFixReport struct {
	DryRun       bool             `json:"dry_run"`
	CheckedUsers int              `json:"checked_users"`
	FixedUsers   int              `json:"fixed_users"`
	Changes      []ResetFixChange `json:"changes"`
}

// Inspector performs read-only pre-flight schema & data diagnostics against any Xboard/V2Board/Yabox DB
// and provides safe repair utilities (FixEmailCollisions, FixNextResetAt).
type Inspector struct{}

// NewInspector constructs an Inspector service.
func NewInspector() *Inspector {
	return &Inspector{}
}

// InspectDSN opens an isolated connection to the requested source DB, runs a full read-only
// inspection, and closes the connection cleanly before returning.
func (ins *Inspector) InspectDSN(ctx context.Context, req InspectRequest) (*InspectionReport, error) {
	prefix, err := normalizePrefix(req.TablePrefix)
	if err != nil {
		return nil, err
	}
	srcDB, err := openIsolatedDB(req.Driver, req.DSN)
	if err != nil {
		return nil, err
	}
	defer func() { _ = database.Close(srcDB) }()

	return ins.InspectDB(ctx, srcDB, prefix)
}

// InspectDB performs a full read-only inspection on an already-open *gorm.DB
// (used for Mode A in-place attach checks and internally by InspectDSN).
func (ins *Inspector) InspectDB(ctx context.Context, db *gorm.DB, tablePrefix string) (*InspectionReport, error) {
	if db == nil {
		return nil, errors.New("database handle is nil")
	}
	prefix, err := normalizePrefix(tablePrefix)
	if err != nil {
		return nil, err
	}

	dialect := database.Dialect(db)
	report := &InspectionReport{
		Driver:             dialect,
		DBVersion:          queryDBVersion(ctx, db, dialect),
		TablePrefix:        prefix,
		SchemaGeneration:   GenerationUnknown,
		PresentTables:      []string{},
		MissingTables:      []string{},
		MissingColumns:     []string{},
		TableCounts:        map[string]int64{},
		LegacyServerTables: map[string]int64{},
		PasswordAlgos:      map[string]int64{},
		EmailCollisions:    []EmailCollision{},
		InvalidEmails:      []InvalidEmailRow{},
		PlanPriceFormat:    PlanPriceFormatNone,
		Warnings:           []string{},
		Errors:             []string{},
	}

	migrator := db.WithContext(ctx).Migrator()
	presentMap := make(map[string]bool, len(canonicalTables))

	// 1. Enumerate canonical tables and exact row counts.
	for _, td := range canonicalTables {
		tbl := physicalTableName(prefix, td)
		if migrator.HasTable(tbl) {
			presentMap[td.Key] = true
			report.PresentTables = append(report.PresentTables, tbl)
			cnt, err := countTableRows(ctx, db, dialect, tbl)
			if err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("failed counting rows in %s: %v", tbl, err))
			} else {
				report.TableCounts[tbl] = cnt
			}
		} else {
			report.MissingTables = append(report.MissingTables, tbl)
			if td.Required {
				report.Errors = append(report.Errors, fmt.Sprintf("required core table %s is missing", tbl))
			}
		}
	}

	// Also count legacy v2_log if present (informational).
	legacyLogTable := prefix + "log"
	if migrator.HasTable(legacyLogTable) {
		if cnt, err := countTableRows(ctx, db, dialect, legacyLogTable); err == nil {
			report.TableCounts[legacyLogTable] = cnt
		}
	}

	// 2. Detect legacy V2Board 1.7.x per-type server tables.
	var totalLegacyServerRows int64
	for _, spec := range legacyServerTableSpecs {
		tbl := prefix + spec.Suffix
		if migrator.HasTable(tbl) {
			cnt, err := countTableRows(ctx, db, dialect, tbl)
			if err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("unable to count legacy server table %s: %v", tbl, err))
				continue
			}
			report.LegacyServerTables[tbl] = cnt
			report.TableCounts[tbl] = cnt
			totalLegacyServerRows += cnt
		}
	}
	if len(report.LegacyServerTables) > 0 {
		report.Warnings = append(report.Warnings, fmt.Sprintf(
			"detected %d legacy V2Board 1.7.x split server table(s) containing %d row(s); Yabox will automatically unify them into %sserver",
			len(report.LegacyServerTables), totalLegacyServerRows, prefix,
		))
	}

	// 3. Audit missing modern columns on present tables.
	tableColSets := make(map[string]map[string]bool)
	for key, expectedCols := range expectedModernColumns {
		if !presentMap[key] {
			continue
		}
		tbl := prefix + key
		colSet, err := getColumnSet(ctx, db, tbl)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("unable to inspect columns of %s: %v", tbl, err))
			continue
		}
		tableColSets[key] = colSet
		for _, col := range expectedCols {
			if !colSet[strings.ToLower(col)] {
				report.MissingColumns = append(report.MissingColumns, tbl+"."+col)
			}
		}
	}
	sort.Strings(report.MissingColumns)

	if len(report.MissingTables) > 0 {
		report.Warnings = append(report.Warnings, fmt.Sprintf(
			"%d optional/newer table(s) missing; safe additive migration will create them automatically",
			len(report.MissingTables),
		))
	}
	if len(report.MissingColumns) > 0 {
		report.Warnings = append(report.Warnings, fmt.Sprintf(
			"%d newer column(s) missing on existing tables; safe additive migration will backfill them without altering existing data",
			len(report.MissingColumns),
		))
	}

	// 4. Inspect v2_plan price storage format.
	planHasLegacyCents := false
	if presentMap["plan"] {
		planCols := tableColSets["plan"]
		if planCols == nil {
			planCols, _ = getColumnSet(ctx, db, prefix+"plan")
		}
		hasPricesCol := planCols["prices"]
		for legacyCol := range legacyPlanPriceColumns {
			if planCols[legacyCol] {
				planHasLegacyCents = true
				break
			}
		}
		planTable := prefix + "plan"
		planCount := report.TableCounts[planTable]
		switch {
		case planCount == 0:
			report.PlanPriceFormat = PlanPriceFormatEmpty
		case hasPricesCol && !planHasLegacyCents:
			report.PlanPriceFormat = PlanPriceFormatModernJSON
		case !hasPricesCol && planHasLegacyCents:
			report.PlanPriceFormat = PlanPriceFormatLegacyCents
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"%s uses legacy cent price columns (month_price, etc.); Yabox will convert them to prices JSON (major units)",
				planTable,
			))
		case hasPricesCol && planHasLegacyCents:
			report.PlanPriceFormat = PlanPriceFormatMixed
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"%s contains both prices JSON and legacy cent columns; rows with empty prices will be backfilled from cent columns",
				planTable,
			))
		default:
			report.PlanPriceFormat = PlanPriceFormatModernJSON
		}
	}

	// 5. Inspect v2_order refund_amount -> surplus_credit status.
	if presentMap["order"] {
		orderCols := tableColSets["order"]
		if orderCols["refund_amount"] && !orderCols["surplus_credit"] {
			report.HasLegacyRefundAmount = true
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"%sorder uses legacy refund_amount column (pre-2026-05 Xboard); upgrade will copy values into surplus_credit",
				prefix,
			))
		}
	}

	// 6. Inspect v2_ticket reply_status inversion status.
	if presentMap["ticket"] {
		ticketCols := tableColSets["ticket"]
		if !ticketCols["last_reply_user_id"] {
			report.TicketNeedsReplyInversion = true
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"%sticket lacks last_reply_user_id (pre-2026-04 Xboard); upgrade will add it and normalize reply_status semantics (0=waiting, 1=replied)",
				prefix,
			))
		}
	}

	// 7. Inspect legacy subscribe_template_* rows in v2_settings.
	if presentMap["settings"] {
		var cnt int64
		q := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s LIKE ?", quoteIdent(dialect, prefix+"settings"), quoteIdent(dialect, "name"))
		if err := db.WithContext(ctx).Raw(q, "subscribe_template_%").Scan(&cnt).Error; err == nil && cnt > 0 {
			report.HasLegacySubTemplates = true
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"found %d legacy subscribe_template_* entries in %ssettings; upgrade will migrate them into %ssubscribe_templates",
				cnt, prefix, prefix,
			))
		}
	}

	// 8. Inspect v2_user: password algorithm census, email NFC+IDNA collisions, and next_reset_at audit.
	if presentMap["user"] {
		userCols := tableColSets["user"]
		if userCols == nil {
			userCols, _ = getColumnSet(ctx, db, prefix+"user")
		}

		algos, err := scanPasswordAlgos(ctx, db, dialect, prefix+"user", userCols["password_algo"])
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("password algorithm census failed: %v", err))
		} else {
			report.PasswordAlgos = algos
			var legacyCount int64
			for k, v := range algos {
				if !strings.HasPrefix(k, "bcrypt-") {
					legacyCount += v
				}
			}
			if legacyCount > 0 {
				report.Warnings = append(report.Warnings, fmt.Sprintf(
					"%d user(s) use legacy non-bcrypt password hashes; Yabox verifies them in constant-time and transparently rehashes to bcrypt on login",
					legacyCount,
				))
			}
		}

		collisions, invalidEmails, nonNormalized, err := FindEmailCollisions(ctx, db, prefix)
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("email collision scan failed: %v", err))
		} else {
			report.EmailCollisions = collisions
			report.InvalidEmails = invalidEmails
			report.NonNormalizedEmails = nonNormalized
			if len(collisions) > 0 {
				report.Errors = append(report.Errors, fmt.Sprintf(
					"detected %d canonical NFC+IDNA email collision group(s); run `yabox migrate fix-email` before cutover",
					len(collisions),
				))
			}
			if len(invalidEmails) > 0 {
				report.Warnings = append(report.Warnings, fmt.Sprintf(
					"%d user row(s) contain malformed email addresses",
					len(invalidEmails),
				))
			}
			if nonNormalized > 0 && len(collisions) == 0 {
				report.Warnings = append(report.Warnings, fmt.Sprintf(
					"%d user email(s) are not yet in canonical NFC+lowercase+IDNA form; safe to normalize with `yabox migrate fix-email`",
					nonNormalized,
				))
			}
		}

		missingReset, err := countMissingNextResetAt(ctx, db, dialect, prefix, userCols)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("next_reset_at audit skipped: %v", err))
		} else {
			report.MissingNextResetAtCount = missingReset
			if missingReset > 0 {
				report.Warnings = append(report.Warnings, fmt.Sprintf(
					"%d active user(s) have NULL/missing next_reset_at; run `yabox migrate fix-reset` to backfill",
					missingReset,
				))
			}
		}
	}

	// 9. Determine detected panel generation.
	report.SchemaGeneration = detectGeneration(migrator, prefix, presentMap, report, planHasLegacyCents)

	// 10. Final readiness verdict.
	report.Ready = len(report.Errors) == 0
	return report, nil
}

// FindEmailCollisions scans {prefix}user and returns canonical NFC+IDNA email duplicate groups,
// malformed email rows, and the total count of non-normalized emails.
func FindEmailCollisions(ctx context.Context, db *gorm.DB, tablePrefix string) ([]EmailCollision, []InvalidEmailRow, int64, error) {
	prefix, err := normalizePrefix(tablePrefix)
	if err != nil {
		return nil, nil, 0, err
	}
	dialect := database.Dialect(db)
	tbl := prefix + "user"
	query := fmt.Sprintf("SELECT %s, %s FROM %s ORDER BY %s ASC",
		quoteIdent(dialect, "id"),
		quoteIdent(dialect, "email"),
		quoteIdent(dialect, tbl),
		quoteIdent(dialect, "id"),
	)

	rows, err := db.WithContext(ctx).Raw(query).Rows()
	if err != nil {
		return nil, nil, 0, fmt.Errorf("query user emails: %w", err)
	}
	defer rows.Close()

	type entry struct {
		id  int64
		raw string
	}
	groups := make(map[string][]entry)
	var invalid []InvalidEmailRow
	var nonNormalized int64

	for rows.Next() {
		var id int64
		var rawEmail string
		if err := rows.Scan(&id, &rawEmail); err != nil {
			return nil, nil, 0, fmt.Errorf("scan user email: %w", err)
		}
		norm, err := crypto.NormalizeEmail(rawEmail)
		if err != nil {
			invalid = append(invalid, InvalidEmailRow{UserID: id, Email: rawEmail})
			continue
		}
		if norm != rawEmail {
			nonNormalized++
		}
		groups[norm] = append(groups[norm], entry{id: id, raw: rawEmail})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}

	collisions := make([]EmailCollision, 0)
	for norm, list := range groups {
		if len(list) < 2 {
			continue
		}
		c := EmailCollision{
			Normalized: norm,
			Emails:     make([]string, 0, len(list)),
			UserIDs:    make([]int64, 0, len(list)),
		}
		for _, e := range list {
			c.Emails = append(c.Emails, e.raw)
			c.UserIDs = append(c.UserIDs, e.id)
		}
		collisions = append(collisions, c)
	}
	sort.Slice(collisions, func(i, j int) bool {
		return collisions[i].Normalized < collisions[j].Normalized
	})

	return collisions, invalid, nonNormalized, nil
}

// FixEmailCollisions normalizes user emails to canonical NFC+IDNA form and resolves
// duplicate collisions safely (preserving the highest-priority account and suffixing
// secondary colliding accounts as <local>+dup<id>@<domain>).
func (ins *Inspector) FixEmailCollisions(ctx context.Context, db *gorm.DB, dryRun bool) (*EmailFixReport, error) {
	return FixEmailCollisions(ctx, db, dryRun)
}

// FixEmailCollisions normalizes emails and resolves NFC+IDNA collisions on the default prefix (model.TablePrefix).
func FixEmailCollisions(ctx context.Context, db *gorm.DB, dryRun bool) (*EmailFixReport, error) {
	return FixEmailCollisionsWithPrefix(ctx, db, model.TablePrefix, dryRun)
}

// FixEmailCollisionsWithPrefix executes canonical email normalization and collision repair for a specific table prefix.
func FixEmailCollisionsWithPrefix(ctx context.Context, db *gorm.DB, tablePrefix string, dryRun bool) (*EmailFixReport, error) {
	if db == nil {
		return nil, errors.New("database handle is nil")
	}
	prefix, err := normalizePrefix(tablePrefix)
	if err != nil {
		return nil, err
	}
	dialect := database.Dialect(db)
	tbl := prefix + "user"
	colSet, err := getColumnSet(ctx, db, tbl)
	if err != nil {
		return nil, fmt.Errorf("inspect %s columns: %w", tbl, err)
	}

	// Read relevant fields for priority ranking.
	selectCols := []string{"id", "email"}
	optionalCols := []string{"is_admin", "is_staff", "banned", "plan_id", "expired_at", "balance", "commission_balance", "remarks"}
	for _, c := range optionalCols {
		if colSet[c] {
			selectCols = append(selectCols, c)
		}
	}
	quotedCols := make([]string, len(selectCols))
	for i, c := range selectCols {
		quotedCols[i] = quoteIdent(dialect, c)
	}
	rawRows, err := scanRawQuery(ctx, db, fmt.Sprintf("SELECT %s FROM %s ORDER BY %s ASC",
		strings.Join(quotedCols, ", "),
		quoteIdent(dialect, tbl),
		quoteIdent(dialect, "id"),
	))
	if err != nil {
		return nil, err
	}

	type userRow struct {
		id        int64
		email     string
		norm      string
		isAdmin   bool
		isStaff   bool
		banned    bool
		active    bool
		balance   int64
		remarks   string
	}

	now := time.Now().Unix()
	usedEmails := make(map[string]bool, len(rawRows))
	groups := make(map[string][]userRow)
	report := &EmailFixReport{
		DryRun:  dryRun,
		Changes: []EmailFixChange{},
	}

	for _, r := range rawRows {
		id := asInt64(r["id"])
		rawEmail := asString(r["email"])
		usedEmails[rawEmail] = true
		norm, err := crypto.NormalizeEmail(rawEmail)
		if err != nil {
			report.SkippedInvalid++
			continue
		}
		usedEmails[norm] = true
		planID := asInt64Ptr(r["plan_id"])
		exp := asInt64Ptr(r["expired_at"])
		banned := asBool(r["banned"])
		active := !banned && planID != nil && *planID > 0 && (exp == nil || *exp > now)
		groups[norm] = append(groups[norm], userRow{
			id:      id,
			email:   rawEmail,
			norm:    norm,
			isAdmin: asBool(r["is_admin"]),
			isStaff: asBool(r["is_staff"]),
			banned:  banned,
			active:  active,
			balance: asInt64(r["balance"]) + asInt64(r["commission_balance"]),
			remarks: asString(r["remarks"]),
		})
	}

	// Deterministic group processing order.
	normKeys := make([]string, 0, len(groups))
	for k := range groups {
		normKeys = append(normKeys, k)
	}
	sort.Strings(normKeys)

	type plannedUpdate struct {
		change     EmailFixChange
		newRemarks string
		hasRemarks bool
	}
	var updates []plannedUpdate

	for _, norm := range normKeys {
		list := groups[norm]
		// Sort candidates so index 0 is the canonical owner to keep.
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.isAdmin != b.isAdmin {
				return a.isAdmin
			}
			if a.isStaff != b.isStaff {
				return a.isStaff
			}
			if a.active != b.active {
				return a.active
			}
			if a.banned != b.banned {
				return !a.banned
			}
			if a.balance != b.balance {
				return a.balance > b.balance
			}
			return a.id < b.id
		})

		// Primary owner: normalize if raw email differs from canonical norm.
		primary := list[0]
		if primary.email != norm {
			ch := EmailFixChange{
				UserID:   primary.id,
				OldEmail: primary.email,
				NewEmail: norm,
				Reason:   "normalize",
			}
			report.NormalizedCount++
			report.Changes = append(report.Changes, ch)
			updates = append(updates, plannedUpdate{change: ch})
		}

		// Secondary colliding users: assign unique deterministic fallback email.
		for _, dup := range list[1:] {
			candidate := buildDedupEmail(norm, dup.id, usedEmails)
			usedEmails[candidate] = true
			ch := EmailFixChange{
				UserID:   dup.id,
				OldEmail: dup.email,
				NewEmail: candidate,
				Reason:   "deduplicate",
			}
			report.DeduplicatedCount++
			report.Changes = append(report.Changes, ch)

			note := fmt.Sprintf("[yabox-migrate: dedup original_email=%s]", dup.email)
			newRemarks := note
			if strings.TrimSpace(dup.remarks) != "" {
				newRemarks = dup.remarks + "\n" + note
			}
			updates = append(updates, plannedUpdate{
				change:     ch,
				newRemarks: newRemarks,
				hasRemarks: colSet["remarks"],
			})
		}
	}

	if dryRun || len(updates) == 0 {
		return report, nil
	}

	// Apply in a single transaction: rename deduplicated rows FIRST to free up canonical email slots,
	// then apply canonical normalizations!
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		qTbl := quoteIdent(dialect, tbl)
		qEmail := quoteIdent(dialect, "email")
		qRemarks := quoteIdent(dialect, "remarks")
		qID := quoteIdent(dialect, "id")

		for _, u := range updates {
			if u.change.Reason != "deduplicate" {
				continue
			}
			if u.hasRemarks {
				stmt := fmt.Sprintf("UPDATE %s SET %s = ?, %s = ? WHERE %s = ?", qTbl, qEmail, qRemarks, qID)
				if err := tx.Exec(stmt, u.change.NewEmail, u.newRemarks, u.change.UserID).Error; err != nil {
					return fmt.Errorf("deduplicate user %d: %w", u.change.UserID, err)
				}
			} else {
				stmt := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?", qTbl, qEmail, qID)
				if err := tx.Exec(stmt, u.change.NewEmail, u.change.UserID).Error; err != nil {
					return fmt.Errorf("deduplicate user %d: %w", u.change.UserID, err)
				}
			}
		}

		for _, u := range updates {
			if u.change.Reason != "normalize" {
				continue
			}
			stmt := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?", qTbl, qEmail, qID)
			if err := tx.Exec(stmt, u.change.NewEmail, u.change.UserID).Error; err != nil {
				return fmt.Errorf("normalize user %d: %w", u.change.UserID, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return report, nil
}

// FixNextResetAt audits active users with missing/invalid next_reset_at and backfills
// month-end-safe timestamps honoring plan and global reset_traffic_method.
func (ins *Inspector) FixNextResetAt(ctx context.Context, db *gorm.DB, dryRun bool) (*ResetFixReport, error) {
	return FixNextResetAt(ctx, db, dryRun)
}

// FixNextResetAt backfills missing/invalid v2_user.next_reset_at on model.TablePrefix.
func FixNextResetAt(ctx context.Context, db *gorm.DB, dryRun bool) (*ResetFixReport, error) {
	return FixNextResetAtWithPrefix(ctx, db, model.TablePrefix, dryRun)
}

// FixNextResetAtWithPrefix backfills missing/invalid next_reset_at for a specific table prefix.
func FixNextResetAtWithPrefix(ctx context.Context, db *gorm.DB, tablePrefix string, dryRun bool) (*ResetFixReport, error) {
	if db == nil {
		return nil, errors.New("database handle is nil")
	}
	prefix, err := normalizePrefix(tablePrefix)
	if err != nil {
		return nil, err
	}
	dialect := database.Dialect(db)
	userTable := prefix + "user"
	colSet, err := getColumnSet(ctx, db, userTable)
	if err != nil {
		return nil, fmt.Errorf("inspect %s columns: %w", userTable, err)
	}
	if !colSet["next_reset_at"] {
		return nil, fmt.Errorf("column %s.next_reset_at does not exist; run additive migration first", userTable)
	}

	globalResetMethod := loadGlobalResetMethod(ctx, db, dialect, prefix)
	planResetMethods := loadPlanResetMethods(ctx, db, dialect, prefix)

	rawUsers, err := scanRawQuery(ctx, db, fmt.Sprintf(
		"SELECT %s, %s, %s, %s, %s, %s, %s FROM %s ORDER BY %s ASC",
		quoteIdent(dialect, "id"),
		quoteIdent(dialect, "email"),
		quoteIdent(dialect, "plan_id"),
		quoteIdent(dialect, "banned"),
		quoteIdent(dialect, "expired_at"),
		quoteIdent(dialect, "next_reset_at"),
		quoteIdent(dialect, "created_at"),
		quoteIdent(dialect, userTable),
		quoteIdent(dialect, "id"),
	))
	if err != nil {
		return nil, err
	}

	nowTime := time.Now().UTC()
	nowUnix := nowTime.Unix()
	report := &ResetFixReport{
		DryRun:  dryRun,
		Changes: []ResetFixChange{},
	}

	for _, r := range rawUsers {
		planID := asInt64Ptr(r["plan_id"])
		banned := asBool(r["banned"])
		exp := asInt64Ptr(r["expired_at"])
		if banned || planID == nil || *planID <= 0 {
			continue
		}
		if exp != nil && *exp <= nowUnix {
			continue
		}
		report.CheckedUsers++

		method := globalResetMethod
		if pm, ok := planResetMethods[*planID]; ok && pm != nil {
			method = *pm
		}

		oldReset := asInt64Ptr(r["next_reset_at"])
		if method == model.ResetMethodNever {
			// If method is never, leave nil alone; clear stale <=0 values.
			if oldReset != nil && *oldReset <= 0 {
				report.Changes = append(report.Changes, ResetFixChange{
					UserID:         asInt64(r["id"]),
					Email:          asString(r["email"]),
					ResetMethod:    method,
					OldNextResetAt: oldReset,
					NewNextResetAt: nil,
				})
			}
			continue
		}

		// Fix missing (nil or <= 0) or invalidly past next_reset_at.
		if oldReset != nil && *oldReset > nowUnix {
			continue
		}

		anchorUnix := asInt64(r["created_at"])
		if exp != nil && *exp > 0 {
			anchorUnix = *exp
		}
		if anchorUnix <= 0 {
			anchorUnix = nowUnix
		}

		computed := computeNextResetAt(method, anchorUnix, nowTime)
		if computed == nil {
			continue
		}
		// Do not schedule a reset at or after subscription expiration.
		if exp != nil && *exp > 0 && *computed >= *exp {
			continue
		}

		report.Changes = append(report.Changes, ResetFixChange{
			UserID:         asInt64(r["id"]),
			Email:          asString(r["email"]),
			ResetMethod:    method,
			OldNextResetAt: oldReset,
			NewNextResetAt: computed,
		})
	}

	report.FixedUsers = len(report.Changes)
	if dryRun || len(report.Changes) == 0 {
		return report, nil
	}

	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stmt := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?",
			quoteIdent(dialect, userTable),
			quoteIdent(dialect, "next_reset_at"),
			quoteIdent(dialect, "id"),
		)
		for _, ch := range report.Changes {
			var val any
			if ch.NewNextResetAt != nil {
				val = *ch.NewNextResetAt
			}
			if err := tx.Exec(stmt, val, ch.UserID).Error; err != nil {
				return fmt.Errorf("update next_reset_at for user %d: %w", ch.UserID, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return report, nil
}

// computeNextResetAt calculates the next reset Unix timestamp safely across month-ends and leap years.
func computeNextResetAt(method int, anchorUnix int64, now time.Time) *int64 {
	nowUTC := now.UTC()
	anchor := time.Unix(anchorUnix, 0).UTC()

	var target time.Time
	switch method {
	case model.ResetMethodFirstDayMonth:
		// 1st of next month 00:00:00 UTC.
		target = time.Date(nowUTC.Year(), nowUTC.Month()+1, 1, 0, 0, 0, 0, time.UTC)

	case model.ResetMethodMonthly:
		// Monthly anniversary clamped to target month's max day.
		day := anchor.Day()
		y, m := nowUTC.Year(), nowUTC.Month()
		clamped := min(day, daysInMonth(y, m))
		target = time.Date(y, m, clamped, anchor.Hour(), anchor.Minute(), anchor.Second(), 0, time.UTC)
		if !target.After(nowUTC) {
			nextMonth := time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC)
			ny, nm := nextMonth.Year(), nextMonth.Month()
			clamped = min(day, daysInMonth(ny, nm))
			target = time.Date(ny, nm, clamped, anchor.Hour(), anchor.Minute(), anchor.Second(), 0, time.UTC)
		}

	case model.ResetMethodFirstDayYear:
		// Jan 1 of next year 00:00:00 UTC.
		target = time.Date(nowUTC.Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC)

	case model.ResetMethodYearly:
		// Yearly anniversary clamped to month's max day (Feb 29 -> Feb 28 on non-leap years).
		y := nowUTC.Year()
		m := anchor.Month()
		clamped := min(anchor.Day(), daysInMonth(y, m))
		target = time.Date(y, m, clamped, anchor.Hour(), anchor.Minute(), anchor.Second(), 0, time.UTC)
		if !target.After(nowUTC) {
			y++
			clamped = min(anchor.Day(), daysInMonth(y, m))
			target = time.Date(y, m, clamped, anchor.Hour(), anchor.Minute(), anchor.Second(), 0, time.UTC)
		}

	default:
		return nil
	}

	ts := target.Unix()
	return &ts
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func buildDedupEmail(canonical string, userID int64, used map[string]bool) string {
	at := strings.LastIndexByte(canonical, '@')
	local := canonical[:at]
	domain := canonical[at+1:]
	for attempt := 0; attempt < 100; attempt++ {
		suffix := fmt.Sprintf("+dup%d", userID)
		if attempt > 0 {
			suffix = fmt.Sprintf("+dup%d_%d", userID, attempt)
		}
		maxLocal := 64 - 1 - len(domain) - len(suffix)
		trimmedLocal := local
		if maxLocal < 1 {
			maxLocal = 1
		}
		if len(trimmedLocal) > maxLocal {
			trimmedLocal = trimmedLocal[:maxLocal]
		}
		cand := trimmedLocal + suffix + "@" + domain
		if !used[cand] {
			return cand
		}
	}
	return fmt.Sprintf("u%d@%s", userID, domain)
}

func detectGeneration(migrator gorm.Migrator, prefix string, present map[string]bool, report *InspectionReport, planHasLegacyCents bool) string {
	if !present["user"] {
		return GenerationUnknown
	}
	hasLegacyServers := len(report.LegacyServerTables) > 0
	unifiedServerCount := report.TableCounts[prefix+"server"]
	var legacyRows int64
	for _, c := range report.LegacyServerTables {
		legacyRows += c
	}

	if (hasLegacyServers && (!present["server"] || (unifiedServerCount == 0 && legacyRows > 0))) ||
		(planHasLegacyCents && report.PlanPriceFormat == PlanPriceFormatLegacyCents) {
		return GenerationV2Board17x
	}

	// Modern unified schema: distinguish Yabox vs Xboard v2.
	// Laravel/Xboard creates a `migrations` table; Yabox does not.
	hasLaravelMigrations := migrator.HasTable("migrations")
	if !hasLaravelMigrations &&
		present["server"] &&
		present["admin_audit_log"] &&
		present["server_machine"] &&
		present["mail_templates"] &&
		present["subscribe_templates"] &&
		len(report.MissingColumns) == 0 &&
		!report.TicketNeedsReplyInversion &&
		!report.HasLegacyRefundAmount {
		return GenerationYabox
	}

	return GenerationXboardV2
}

func scanPasswordAlgos(ctx context.Context, db *gorm.DB, dialect, userTable string, hasAlgoCol bool) (map[string]int64, error) {
	var query string
	if hasAlgoCol {
		query = fmt.Sprintf("SELECT %s, %s FROM %s",
			quoteIdent(dialect, "password"),
			quoteIdent(dialect, "password_algo"),
			quoteIdent(dialect, userTable),
		)
	} else {
		query = fmt.Sprintf("SELECT %s, NULL FROM %s",
			quoteIdent(dialect, "password"),
			quoteIdent(dialect, userTable),
		)
	}

	rows, err := db.WithContext(ctx).Raw(query).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var pass sql.NullString
		var algo sql.NullString
		if err := rows.Scan(&pass, &algo); err != nil {
			return nil, err
		}
		bucket := classifyPasswordAlgo(pass.String, algo.String)
		counts[bucket]++
	}
	return counts, rows.Err()
}

func classifyPasswordAlgo(hash, algo string) string {
	normAlgo := strings.ToLower(strings.TrimSpace(algo))
	if normAlgo != "" && normAlgo != "bcrypt" {
		switch normAlgo {
		case "md5", "sha256", "md5salt", "sha256salt":
			return normAlgo
		default:
			return "other:" + normAlgo
		}
	}
	switch {
	case strings.HasPrefix(hash, "$2y$"):
		return "bcrypt-$2y$"
	case strings.HasPrefix(hash, "$2a$"):
		return "bcrypt-$2a$"
	case strings.HasPrefix(hash, "$2b$"):
		return "bcrypt-$2b$"
	default:
		return "unknown"
	}
}

func countMissingNextResetAt(ctx context.Context, db *gorm.DB, dialect, prefix string, userCols map[string]bool) (int64, error) {
	if !userCols["next_reset_at"] {
		// Count active users with a plan since the column itself is missing.
		now := time.Now().Unix()
		q := fmt.Sprintf(
			"SELECT COUNT(*) FROM %s WHERE %s = 0 AND %s IS NOT NULL AND %s > 0 AND (%s IS NULL OR %s > ?)",
			quoteIdent(dialect, prefix+"user"),
			quoteIdent(dialect, "banned"),
			quoteIdent(dialect, "plan_id"),
			quoteIdent(dialect, "plan_id"),
			quoteIdent(dialect, "expired_at"),
			quoteIdent(dialect, "expired_at"),
		)
		var cnt int64
		if err := db.WithContext(ctx).Raw(q, now).Scan(&cnt).Error; err != nil {
			return 0, err
		}
		return cnt, nil
	}

	globalReset := loadGlobalResetMethod(ctx, db, dialect, prefix)
	planMethods := loadPlanResetMethods(ctx, db, dialect, prefix)

	now := time.Now().Unix()
	q := fmt.Sprintf(
		"SELECT %s, %s, %s FROM %s WHERE (%s = 0 OR %s IS NULL) AND %s IS NOT NULL AND %s > 0 AND (%s IS NULL OR %s > ?)",
		quoteIdent(dialect, "plan_id"),
		quoteIdent(dialect, "next_reset_at"),
		quoteIdent(dialect, "expired_at"),
		quoteIdent(dialect, prefix+"user"),
		quoteIdent(dialect, "banned"),
		quoteIdent(dialect, "banned"),
		quoteIdent(dialect, "plan_id"),
		quoteIdent(dialect, "plan_id"),
		quoteIdent(dialect, "expired_at"),
		quoteIdent(dialect, "expired_at"),
	)
	rawRows, err := scanRawQuery(ctx, db, q, now)
	if err != nil {
		return 0, err
	}

	var missing int64
	for _, r := range rawRows {
		pid := asInt64(r["plan_id"])
		method := globalReset
		if pm, ok := planMethods[pid]; ok && pm != nil {
			method = *pm
		}
		if method == model.ResetMethodNever {
			continue
		}
		nra := asInt64Ptr(r["next_reset_at"])
		if nra == nil || *nra <= 0 {
			missing++
		}
	}
	return missing, nil
}

func loadGlobalResetMethod(ctx context.Context, db *gorm.DB, dialect, prefix string) int {
	tbl := prefix + "settings"
	if !db.WithContext(ctx).Migrator().HasTable(tbl) {
		return model.ResetMethodFirstDayMonth
	}
	q := fmt.Sprintf("SELECT %s FROM %s WHERE %s = ? LIMIT 1",
		quoteIdent(dialect, "value"),
		quoteIdent(dialect, tbl),
		quoteIdent(dialect, "name"),
	)
	var raw sql.NullString
	if err := db.WithContext(ctx).Raw(q, "reset_traffic_method").Scan(&raw).Error; err != nil || !raw.Valid {
		return model.ResetMethodFirstDayMonth
	}
	trimmed := strings.Trim(strings.TrimSpace(raw.String), `"`)
	if v, err := strconv.Atoi(trimmed); err == nil {
		return v
	}
	return model.ResetMethodFirstDayMonth
}

func loadPlanResetMethods(ctx context.Context, db *gorm.DB, dialect, prefix string) map[int64]*int {
	out := make(map[int64]*int)
	tbl := prefix + "plan"
	if !db.WithContext(ctx).Migrator().HasTable(tbl) {
		return out
	}
	colSet, err := getColumnSet(ctx, db, tbl)
	if err != nil || !colSet["reset_traffic_method"] {
		return out
	}
	q := fmt.Sprintf("SELECT %s, %s FROM %s",
		quoteIdent(dialect, "id"),
		quoteIdent(dialect, "reset_traffic_method"),
		quoteIdent(dialect, tbl),
	)
	rows, err := scanRawQuery(ctx, db, q)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[asInt64(r["id"])] = asIntPtr(r["reset_traffic_method"])
	}
	return out
}

// --- Shared cross-dialect SQL & conversion helpers for package migrate ---

func normalizePrefix(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "v2_", nil
	}
	if !safePrefixRE.MatchString(trimmed) {
		return "", fmt.Errorf("invalid table prefix %q: only letters, digits, and underscores allowed", p)
	}
	return trimmed, nil
}

func physicalTableName(prefix string, td tableDef) string {
	if td.Unprefixed {
		return td.Key
	}
	return prefix + td.Key
}

// ValidateMigrationDSN validates external source database driver & DSN inputs before opening
// a migration connection, preventing SQLite PRAGMA/query/traversal injections, arbitrary file
// creation on disk, and MySQL LOAD DATA LOCAL INFILE (allowAllFiles=true) file exfiltration.
func ValidateMigrationDSN(driver, dsn string) (string, string, error) {
	normDriver := strings.ToLower(strings.TrimSpace(driver))
	rawDSN := strings.TrimSpace(dsn)
	if rawDSN == "" {
		return "", "", errors.New("source dsn must not be empty")
	}
	if strings.ContainsAny(rawDSN, "\x00\r\n") {
		return "", "", errors.New("source dsn contains disallowed control characters")
	}

	switch normDriver {
	case "", "sqlite", "sqlite3":
		normDriver = database.DialectSQLite
		lower := strings.ToLower(rawDSN)
		if strings.HasPrefix(lower, "file:") || strings.Contains(rawDSN, "?") {
			// Strictly disallow arbitrary SQLite URI query parameters (_pragma, load_extension, vfs, mode=rwc, etc.).
			return "", "", errors.New("sqlite migration dsn must be a plain file path without URI query parameters or pragmas")
		}
		if lower == ":memory:" {
			return "", "", errors.New("sqlite migration dsn must reference an existing database file")
		}
		// Reject path traversal segments ("..") cleanly across Windows and POSIX separators.
		for _, seg := range strings.FieldsFunc(rawDSN, func(r rune) bool { return r == '/' || r == '\\' }) {
			if seg == ".." {
				return "", "", errors.New("sqlite migration path must not contain '..' traversal segments")
			}
		}
		cleanPath := filepath.Clean(rawDSN)
		info, err := os.Stat(cleanPath)
		if err != nil {
			return "", "", fmt.Errorf("sqlite source file is not accessible: %w", err)
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return "", "", errors.New("sqlite migration path must reference an existing regular file")
		}
		return normDriver, cleanPath, nil

	case "mysql", "mariadb":
		normDriver = database.DialectMySQL
		if idx := strings.IndexByte(rawDSN, '?'); idx >= 0 {
			params, err := url.ParseQuery(rawDSN[idx+1:])
			if err != nil {
				return "", "", fmt.Errorf("invalid mysql dsn query parameters: %w", err)
			}
			for k, vals := range params {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "allowallfiles" || lk == "multistatements" {
					for _, v := range vals {
						lv := strings.ToLower(strings.TrimSpace(v))
						if lv != "" && lv != "false" && lv != "0" {
							return "", "", fmt.Errorf("mysql dsn parameter %q is disallowed for security", k)
						}
					}
				}
			}
		}
		return normDriver, rawDSN, nil

	case "postgres", "postgresql", "pg":
		normDriver = database.DialectPostgres
		return normDriver, rawDSN, nil

	default:
		return "", "", fmt.Errorf("unsupported source database driver %q (expected sqlite, mysql, or postgres)", driver)
	}
}

func openIsolatedDB(driver, dsn string) (*gorm.DB, error) {
	normDriver, safeDSN, err := ValidateMigrationDSN(driver, dsn)
	if err != nil {
		return nil, err
	}

	// Preserve global model.TablePrefix and model.DBLocation while opening isolated source DB connection.
	savedPrefix := model.TablePrefix
	savedLoc := model.DBLocation()
	tzName := model.DefaultDBTimezone
	if savedLoc != nil && savedLoc.String() != "" {
		tzName = savedLoc.String()
	}

	// Open SQLite source databases strictly read-only without creating files/directories or mutating WAL state.
	if normDriver == database.DialectSQLite {
		roURI := "file:" + filepath.ToSlash(safeDSN) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(10000)"
		db, err := gorm.Open(sqlite.Open(roURI), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		model.TablePrefix = savedPrefix
		model.SetDBLocation(savedLoc)
		if err != nil {
			return nil, fmt.Errorf("open read-only sqlite source: %w", err)
		}
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.SetMaxOpenConns(2)
			sqlDB.SetMaxIdleConns(1)
		}
		return db, nil
	}

	db, err := database.Open(config.DatabaseConfig{
		Driver:      normDriver,
		DSN:         safeDSN,
		TablePrefix: savedPrefix,
		Timezone:    tzName,
		MaxOpen:     5,
		MaxIdle:     2,
		LogLevel:    "silent",
	})
	model.TablePrefix = savedPrefix
	model.SetDBLocation(savedLoc)
	return db, err
}

func quoteIdent(dialect, ident string) string {
	switch dialect {
	case database.DialectMySQL:
		return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
	default: // sqlite, postgres
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	}
}

func queryDBVersion(ctx context.Context, db *gorm.DB, dialect string) string {
	var q string
	switch dialect {
	case database.DialectSQLite:
		q = "SELECT sqlite_version()"
	case database.DialectPostgres:
		q = "SELECT current_setting('server_version')"
	default:
		q = "SELECT VERSION()"
	}
	var ver string
	if err := db.WithContext(ctx).Raw(q).Scan(&ver).Error; err != nil {
		return ""
	}
	return strings.TrimSpace(ver)
}

func countTableRows(ctx context.Context, db *gorm.DB, dialect, tableName string) (int64, error) {
	var cnt int64
	q := fmt.Sprintf("SELECT COUNT(*) FROM %s", quoteIdent(dialect, tableName))
	if err := db.WithContext(ctx).Raw(q).Scan(&cnt).Error; err != nil {
		return 0, err
	}
	return cnt, nil
}

func getColumnSet(ctx context.Context, db *gorm.DB, tableName string) (map[string]bool, error) {
	colTypes, err := db.WithContext(ctx).Migrator().ColumnTypes(tableName)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(colTypes))
	for _, ct := range colTypes {
		out[strings.ToLower(ct.Name())] = true
	}
	return out, nil
}

func scanRawQuery(ctx context.Context, db *gorm.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.WithContext(ctx).Raw(query, args...).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	var result []map[string]any
	for rows.Next() {
		dest := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range cols {
			ptrs[i] = &dest[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		rowMap := make(map[string]any, len(cols))
		for i, col := range cols {
			val := dest[i]
			if b, ok := val.([]byte); ok {
				rowMap[strings.ToLower(col)] = string(b)
			} else {
				rowMap[strings.ToLower(col)] = val
			}
		}
		result = append(result, rowMap)
	}
	return result, rows.Err()
}

// Type-safe coercion helpers for heterogeneous SQL drivers (SQLite/MySQL/Postgres) and JSON maps.

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	case json.Number:
		return t.String()
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case int:
		return strconv.Itoa(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "1"
		}
		return "0"
	case time.Time:
		return model.NormalizeDBTime(t).Format(time.RFC3339)
	default:
		return fmt.Sprint(t)
	}
}

func asStringPtr(v any) *string {
	if v == nil {
		return nil
	}
	s := asString(v)
	return &s
}

func asInt64(v any) int64 {
	p := asInt64Ptr(v)
	if p == nil {
		return 0
	}
	return *p
}

func asInt64Ptr(v any) *int64 {
	if v == nil {
		return nil
	}
	var out int64
	switch t := v.(type) {
	case int64:
		out = t
	case int32:
		out = int64(t)
	case int:
		out = int64(t)
	case uint64:
		out = int64(t)
	case uint32:
		out = int64(t)
	case uint:
		out = int64(t)
	case float64:
		out = int64(t)
	case float32:
		out = int64(t)
	case bool:
		if t {
			out = 1
		}
	case json.Number:
		if n, err := t.Int64(); err == nil {
			out = n
		} else if f, err := t.Float64(); err == nil {
			out = int64(f)
		} else {
			return nil
		}
	case []byte:
		return parseInt64String(string(t))
	case string:
		return parseInt64String(t)
	case time.Time:
		if t.IsZero() {
			return nil
		}
		out = model.NormalizeDBTime(t).Unix()
	default:
		return parseInt64String(fmt.Sprint(t))
	}
	return &out
}

func parseInt64String(s string) *int64 {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.EqualFold(trimmed, "null") {
		return nil
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return &n
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
		n := int64(f)
		return &n
	}
	var ft model.FlexibleTime
	if err := ft.Scan(trimmed); err == nil && !ft.IsZero() {
		n := ft.Unix()
		return &n
	}
	return nil
}

func asUint64(v any) uint64 {
	p := asInt64Ptr(v)
	if p == nil || *p < 0 {
		return 0
	}
	return uint64(*p)
}

func asInt(v any) int {
	return int(asInt64(v))
}

func asIntPtr(v any) *int {
	p := asInt64Ptr(v)
	if p == nil {
		return nil
	}
	n := int(*p)
	return &n
}

func asFloat64(v any) float64 {
	p := asFloat64Ptr(v)
	if p == nil {
		return 0
	}
	return *p
}

func asFloat64Ptr(v any) *float64 {
	if v == nil {
		return nil
	}
	var out float64
	switch t := v.(type) {
	case float64:
		out = t
	case float32:
		out = float64(t)
	case int64:
		out = float64(t)
	case int:
		out = float64(t)
	case uint64:
		out = float64(t)
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return nil
		}
		out = f
	case []byte:
		f, err := strconv.ParseFloat(strings.TrimSpace(string(t)), 64)
		if err != nil {
			return nil
		}
		out = f
	case string:
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			return nil
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return nil
		}
		out = f
	default:
		return nil
	}
	return &out
}

func asBool(v any) bool {
	p := asBoolPtr(v)
	if p == nil {
		return false
	}
	return *p
}

func asBoolPtr(v any) *bool {
	if v == nil {
		return nil
	}
	var out bool
	switch t := v.(type) {
	case bool:
		out = t
	case int64:
		out = t != 0
	case int:
		out = t != 0
	case uint64:
		out = t != 0
	case float64:
		out = t != 0
	case json.Number:
		n, _ := t.Int64()
		out = n != 0
	case []byte:
		return parseBoolString(string(t))
	case string:
		return parseBoolString(t)
	default:
		return nil
	}
	return &out
}

func parseBoolString(s string) *bool {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var out bool
	switch trimmed {
	case "1", "true", "t", "yes", "on":
		out = true
	case "0", "false", "f", "no", "off":
		out = false
	default:
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return nil
		}
		out = n != 0
	}
	return &out
}

func asFlexibleTimePtr(v any) *model.FlexibleTime {
	if v == nil {
		return nil
	}
	var ft model.FlexibleTime
	if n, ok := v.(json.Number); ok {
		if iv, err := n.Int64(); err == nil {
			if iv == 0 {
				return nil
			}
			t := model.NewFlexibleTime(time.Unix(iv, 0).UTC())
			return &t
		}
	}
	if err := ft.Scan(v); err != nil || ft.IsZero() {
		return nil
	}
	return &ft
}

func asStringSlice(v any) model.StringSlice {
	if v == nil {
		return nil
	}
	var out model.StringSlice
	switch t := v.(type) {
	case string, []byte:
		_ = out.Scan(t)
	default:
		if b, err := json.Marshal(t); err == nil {
			_ = out.Scan(b)
		}
	}
	return out
}

func asStringIDSlice(v any) model.StringIDSlice {
	if v == nil {
		return nil
	}
	var out model.StringIDSlice
	switch t := v.(type) {
	case string, []byte:
		_ = out.Scan(t)
	default:
		if b, err := json.Marshal(t); err == nil {
			_ = out.Scan(b)
		}
	}
	return out
}

func asInt64Slice(v any) model.Int64Slice {
	if v == nil {
		return nil
	}
	var out model.Int64Slice
	switch t := v.(type) {
	case string, []byte:
		_ = out.Scan(t)
	default:
		if b, err := json.Marshal(t); err == nil {
			_ = out.Scan(b)
		}
	}
	return out
}

func asJSONMap(v any) model.JSONMap {
	if v == nil {
		return nil
	}
	var out model.JSONMap
	switch t := v.(type) {
	case string, []byte:
		_ = out.Scan(t)
	default:
		if b, err := json.Marshal(t); err == nil {
			_ = out.Scan(b)
		}
	}
	return out
}

func asJSONArray(v any) model.JSONArray {
	if v == nil {
		return nil
	}
	var out model.JSONArray
	switch t := v.(type) {
	case string, []byte:
		_ = out.Scan(t)
	default:
		if b, err := json.Marshal(t); err == nil {
			_ = out.Scan(b)
		}
	}
	return out
}
