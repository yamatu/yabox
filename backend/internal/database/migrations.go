package database

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	"yabox/internal/model"
)

// AllModels returns the complete ordered list of Yabox/Xboard GORM models.
func AllModels() []any {
	return []any{
		&model.User{},
		&model.PersonalAccessToken{},
		&model.Plan{},
		&model.Order{},
		&model.Payment{},
		&model.Coupon{},
		&model.CommissionLog{},
		&model.InviteCode{},
		&model.ServerMachine{},
		&model.ServerMachineLoadHistory{},
		&model.ServerGroup{},
		&model.ServerRoute{},
		&model.Server{},
		&model.GiftCardTemplate{},
		&model.GiftCardCode{},
		&model.GiftCardUsage{},
		&model.Ticket{},
		&model.TicketMessage{},
		&model.Notice{},
		&model.Knowledge{},
		&model.Stat{},
		&model.StatUser{},
		&model.StatServer{},
		&model.TrafficResetLog{},
		&model.Setting{},
		&model.Plugin{},
		&model.SubscribeTemplate{},
		&model.MailTemplate{},
		&model.MailLog{},
		&model.AdminAuditLog{},
		&model.AppRelease{},
	}
}

// Migrate creates any missing v2_* tables (plus personal_access_tokens and v2_admin_audit_log)
// and applies strictly ADDITIVE column/index upgrades to existing Xboard tables.
// It NEVER drops columns, alters existing column types, or mutates existing rows.
func Migrate(db *gorm.DB) error {
	migrator := db.Migrator()

	for _, m := range AllModels() {
		if !migrator.HasTable(m) {
			if err := migrator.CreateTable(m); err != nil {
				return fmt.Errorf("create table for %T: %w", m, err)
			}
			continue
		}

		// Safe additive-only column and index additions on existing Xboard tables.
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			return fmt.Errorf("parse schema for %T: %w", m, err)
		}
		if stmt.Schema == nil {
			continue
		}

		for _, field := range stmt.Schema.Fields {
			if field.DBName == "" || field.IgnoreMigration {
				continue
			}
			if !migrator.HasColumn(m, field.DBName) {
				if err := migrator.AddColumn(m, field.DBName); err != nil {
					return fmt.Errorf("add column %s.%s: %w", stmt.Schema.Table, field.DBName, err)
				}
			}
		}

		for _, idx := range stmt.Schema.ParseIndexes() {
			if idx == nil || idx.Name == "" {
				continue
			}
			if !migrator.HasIndex(m, idx.Name) {
				if err := migrator.CreateIndex(m, idx.Name); err != nil {
					if !isBenignIndexError(err) {
						return fmt.Errorf("create index %s on %s: %w", idx.Name, stmt.Schema.Table, err)
					}
				}
			}
		}
	}

	// Ensure Xboard's composite node user-pull index exists on v2_user.
	userTable := model.TableName("user")
	if err := ensureCompositeIndex(db, userTable, "idx_user_node_pull", []string{"u", "d", "expired_at", "group_id", "banned", "transfer_enable"}); err != nil {
		return err
	}

	return nil
}

func ensureCompositeIndex(db *gorm.DB, table, indexName string, cols []string) error {
	if db.Migrator().HasIndex(table, indexName) {
		return nil
	}
	colList := strings.Join(cols, ", ")
	var sql string
	switch Dialect(db) {
	case DialectSQLite, DialectPostgres:
		sql = fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (%s)", indexName, table, colList)
	default:
		sql = fmt.Sprintf("CREATE INDEX %s ON %s (%s)", indexName, table, colList)
	}
	if err := db.Exec(sql).Error; err != nil && !isBenignIndexError(err) {
		return fmt.Errorf("create composite index %s on %s: %w", indexName, table, err)
	}
	return nil
}

func isBenignIndexError(err error) bool {
	if err == nil {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") ||
		strings.Contains(msg, "duplicate key name") ||
		strings.Contains(msg, "duplicate index")
}
