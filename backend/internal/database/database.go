package database

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"yabox/internal/config"
	"yabox/internal/model"
)

// Dialect constants returned by Dialect(db).
const (
	DialectSQLite   = "sqlite"
	DialectMySQL    = "mysql"
	DialectPostgres = "postgres"
)

// Open initializes a GORM database connection for SQLite (pure-Go glebarez/sqlite),
// MySQL/MariaDB, or PostgreSQL, setting model.TablePrefix and connection pool options.
func Open(cfg config.DatabaseConfig) (*gorm.DB, error) {
	if cfg.TablePrefix != "" {
		model.TablePrefix = cfg.TablePrefix
	} else {
		model.TablePrefix = "v2_"
	}

	tz := strings.TrimSpace(cfg.Timezone)
	if tz == "" {
		tz = model.DefaultDBTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("load database timezone %q: %w", tz, err)
	}
	model.SetDBLocation(loc)

	gormCfg := &gorm.Config{
		Logger:                 parseLogLevel(cfg.LogLevel),
		SkipDefaultTransaction: false,
		PrepareStmt:            false,
	}

	driver := strings.ToLower(strings.TrimSpace(cfg.Driver))
	var (
		dialector gorm.Dialector
		isMemDB   bool
	)

	switch driver {
	case "", "sqlite", "sqlite3":
		dsn := strings.TrimSpace(cfg.DSN)
		if dsn == "" {
			return nil, errors.New("sqlite dsn must not be empty")
		}
		isMemDB = isSQLiteMemoryDSN(dsn)
		if !isMemDB {
			cleanPath := stripSQLiteQuery(dsn)
			if dir := filepath.Dir(cleanPath); dir != "" && dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return nil, fmt.Errorf("create sqlite dir %q: %w", dir, err)
				}
			}
		}
		dialector = sqlite.Open(enrichSQLiteDSN(dsn, isMemDB))

	case "mysql", "mariadb":
		if strings.TrimSpace(cfg.DSN) == "" {
			return nil, errors.New("mysql dsn must not be empty")
		}
		dialector = mysql.Open(enrichMySQLDSN(cfg.DSN, tz))

	case "postgres", "postgresql", "pg":
		if strings.TrimSpace(cfg.DSN) == "" {
			return nil, errors.New("postgres dsn must not be empty")
		}
		dialector = postgres.Open(cfg.DSN)

	default:
		return nil, fmt.Errorf("unsupported database driver %q", cfg.Driver)
	}

	db, err := gorm.Open(dialector, gormCfg)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", driver, err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get underlying sql.DB: %w", err)
	}

	if IsSQLite(db) {
		if isMemDB {
			// In-memory SQLite must keep a single connection so all goroutines see the same DB.
			sqlDB.SetMaxOpenConns(1)
			sqlDB.SetMaxIdleConns(1)
		} else {
			maxOpen := cfg.MaxOpen
			if maxOpen <= 0 {
				maxOpen = 10
			}
			maxIdle := cfg.MaxIdle
			if maxIdle <= 0 || maxIdle > maxOpen {
				maxIdle = min(4, maxOpen)
			}
			sqlDB.SetMaxOpenConns(maxOpen)
			sqlDB.SetMaxIdleConns(maxIdle)
		}
		sqlDB.SetConnMaxLifetime(time.Hour)

		if err := applySQLitePragmas(db, isMemDB); err != nil {
			_ = sqlDB.Close()
			return nil, err
		}
	} else {
		maxOpen := cfg.MaxOpen
		if maxOpen <= 0 {
			maxOpen = 50
		}
		maxIdle := cfg.MaxIdle
		if maxIdle <= 0 {
			maxIdle = 10
		}
		sqlDB.SetMaxOpenConns(maxOpen)
		sqlDB.SetMaxIdleConns(maxIdle)
		sqlDB.SetConnMaxLifetime(time.Hour)
	}

	return db, nil
}

// Close closes the underlying SQL connection pool cleanly.
func Close(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// Dialect returns the canonical dialect name ("sqlite", "mysql", or "postgres").
func Dialect(db *gorm.DB) string {
	if db == nil || db.Dialector == nil {
		return ""
	}
	switch strings.ToLower(db.Dialector.Name()) {
	case "sqlite", "sqlite3":
		return DialectSQLite
	case "mysql":
		return DialectMySQL
	case "postgres", "postgresql":
		return DialectPostgres
	default:
		return strings.ToLower(db.Dialector.Name())
	}
}

func IsSQLite(db *gorm.DB) bool   { return Dialect(db) == DialectSQLite }
func IsMySQL(db *gorm.DB) bool    { return Dialect(db) == DialectMySQL }
func IsPostgres(db *gorm.DB) bool { return Dialect(db) == DialectPostgres }

// JSONContainsString builds a cross-dialect SQL predicate matching a string element
// inside a JSON array column (such as v2_server.group_ids = '["1","2"]').
func JSONContainsString(db *gorm.DB, column string, value string) (string, []any) {
	switch Dialect(db) {
	case DialectMySQL:
		quoted := fmt.Sprintf("%q", value)
		return fmt.Sprintf("JSON_CONTAINS(%s, ?)", column), []any{quoted}
	case DialectPostgres:
		arr := fmt.Sprintf("[%q]", value)
		return fmt.Sprintf("(%s::jsonb @> ?::jsonb)", column), []any{arr}
	default: // SQLite
		return fmt.Sprintf("EXISTS (SELECT 1 FROM json_each(%s) WHERE CAST(json_each.value AS TEXT) = ?)", column), []any{value}
	}
}

// CaseInsensitiveLike builds a cross-dialect case-insensitive LIKE predicate.
func CaseInsensitiveLike(db *gorm.DB, column string, pattern string) (string, []any) {
	if IsPostgres(db) {
		return fmt.Sprintf("%s ILIKE ? ESCAPE '\\'", column), []any{pattern}
	}
	return fmt.Sprintf("LOWER(%s) LIKE LOWER(?) ESCAPE '\\'", column), []any{pattern}
}

// Upsert inserts or updates value on conflict of conflictCols across MySQL, PostgreSQL, and SQLite.
func Upsert(db *gorm.DB, conflictCols []string, updateCols []string, value any) error {
	cols := make([]clause.Column, len(conflictCols))
	for i, c := range conflictCols {
		cols[i] = clause.Column{Name: c}
	}
	onConflict := clause.OnConflict{
		Columns:   cols,
		DoUpdates: clause.AssignmentColumns(updateCols),
	}
	return db.Clauses(onConflict).Create(value).Error
}

// UpsertDoNothing inserts value while silently ignoring conflicts on conflictCols.
func UpsertDoNothing(db *gorm.DB, conflictCols []string, value any) error {
	cols := make([]clause.Column, len(conflictCols))
	for i, c := range conflictCols {
		cols[i] = clause.Column{Name: c}
	}
	onConflict := clause.OnConflict{
		Columns:   cols,
		DoNothing: true,
	}
	return db.Clauses(onConflict).Create(value).Error
}

func parseLogLevel(lvl string) logger.Interface {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "silent":
		return logger.Default.LogMode(logger.Silent)
	case "error":
		return logger.Default.LogMode(logger.Error)
	case "info":
		return logger.Default.LogMode(logger.Info)
	default:
		return logger.Default.LogMode(logger.Warn)
	}
}

func isSQLiteMemoryDSN(dsn string) bool {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	return lower == ":memory:" || strings.HasPrefix(lower, "file::memory:") || strings.Contains(lower, "mode=memory")
}

func stripSQLiteQuery(dsn string) string {
	s := strings.TrimPrefix(dsn, "file:")
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	return s
}

func enrichMySQLDSN(dsn, tz string) string {
	base := dsn
	var q url.Values
	if idx := strings.IndexByte(dsn, '?'); idx >= 0 {
		base = dsn[:idx]
		if parsed, err := url.ParseQuery(dsn[idx+1:]); err == nil {
			q = parsed
		}
	}
	if q == nil {
		q = url.Values{}
	}
	hasParam := func(name string) bool {
		for k := range q {
			if strings.EqualFold(k, name) {
				return true
			}
		}
		return false
	}
	if !hasParam("parseTime") {
		q.Set("parseTime", "true")
	}
	if tz != "" && !hasParam("loc") {
		q.Set("loc", tz)
	}
	if encoded := q.Encode(); encoded != "" {
		return base + "?" + encoded
	}
	return base
}

func enrichSQLiteDSN(dsn string, isMem bool) string {
	// Preserve existing query params while attaching standard pragmas for every pooled connection.
	base := dsn
	var q url.Values
	if idx := strings.IndexByte(dsn, '?'); idx >= 0 {
		base = dsn[:idx]
		parsed, err := url.ParseQuery(dsn[idx+1:])
		if err == nil {
			q = parsed
		}
	}
	if q == nil {
		q = url.Values{}
	}
	existing := strings.ToLower(q.Encode())
	if !strings.Contains(existing, "busy_timeout") {
		q.Add("_pragma", "busy_timeout(30000)")
	}
	if !strings.Contains(existing, "foreign_keys") {
		q.Add("_pragma", "foreign_keys(1)")
	}
	if !isMem {
		if !strings.Contains(existing, "journal_mode") {
			q.Add("_pragma", "journal_mode(WAL)")
		}
		if !strings.Contains(existing, "synchronous") {
			q.Add("_pragma", "synchronous(NORMAL)")
		}
	}
	if encoded := q.Encode(); encoded != "" {
		return base + "?" + encoded
	}
	return base
}

func applySQLitePragmas(db *gorm.DB, isMem bool) error {
	pragmas := []string{
		"PRAGMA busy_timeout = 30000",
		"PRAGMA foreign_keys = ON",
	}
	if !isMem {
		pragmas = append([]string{
			"PRAGMA journal_mode = WAL",
			"PRAGMA synchronous = NORMAL",
		}, pragmas...)
	}
	for _, p := range pragmas {
		if err := db.Exec(p).Error; err != nil {
			return fmt.Errorf("apply sqlite pragma %q: %w", p, err)
		}
	}
	return nil
}
