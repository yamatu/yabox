package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

func runAdmin(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: yabox admin <create|reset-password|show-path> [flags]")
	}
	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "create":
		return runAdminCreate(subArgs)
	case "reset-password":
		return runAdminResetPassword(subArgs)
	case "show-path":
		return runAdminShowPath(subArgs)
	default:
		return fmt.Errorf("unknown admin subcommand %q (expected create, reset-password, or show-path)", sub)
	}
}

func runAdminCreate(args []string) error {
	fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
	var (
		cfgPath  string
		email    string
		password string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&email, "email", "", "administrator email address")
	fs.StringVar(&password, "password", "", "administrator password (8..72 chars; random if omitted)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	normEmail, err := crypto.NormalizeEmail(email)
	if err != nil {
		return fmt.Errorf("valid --email is required: %w", err)
	}
	generatedPass := false
	if strings.TrimSpace(password) == "" {
		randPass, err := crypto.RandomHex(12)
		if err != nil {
			return err
		}
		password = randPass
		generatedPass = true
	}
	if len(password) < 8 || len(password) > 72 {
		return errors.New("password must be between 8 and 72 characters")
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	db, err := database.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()

	if err := database.Migrate(db); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	hash, err := crypto.HashPassword(password)
	if err != nil {
		return err
	}

	var existing model.User
	tx := db.Where("email = ?", normEmail).Limit(1).Find(&existing)
	if tx.Error != nil {
		return tx.Error
	}
	if tx.RowsAffected > 0 {
		// Promote existing account to admin and update password cleanly.
		if err := db.Model(&model.User{}).Where("id = ?", existing.ID).Updates(map[string]any{
			"password":      hash,
			"password_algo": nil,
			"password_salt": nil,
			"is_admin":      true,
			"is_staff":      true,
			"banned":        false,
			"updated_at":    time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		fmt.Printf("Updated existing user #%d (%s) with administrator privileges.\n", existing.ID, normEmail)
	} else {
		subToken, err := crypto.GenerateSubToken()
		if err != nil {
			return err
		}
		zeroExp := int64(0)
		u := model.User{
			Email:         normEmail,
			Password:      hash,
			UUID:          crypto.GenerateUUID(),
			Token:         subToken,
			IsAdmin:       true,
			IsStaff:       true,
			RemindExpire:  true,
			RemindTraffic: true,
			ExpiredAt:     &zeroExp,
		}
		if err := db.Create(&u).Error; err != nil {
			return err
		}
		fmt.Printf("Created administrator account #%d (%s).\n", u.ID, normEmail)
	}

	if generatedPass {
		fmt.Printf("Generated password: %s\n", password)
	}
	fmt.Printf("Console URL path:   %s\n", cfg.Routes.ConsolePrefix)
	return nil
}

func runAdminResetPassword(args []string) error {
	fs := flag.NewFlagSet("admin reset-password", flag.ContinueOnError)
	var (
		cfgPath  string
		email    string
		password string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&email, "email", "", "account email address")
	fs.StringVar(&password, "password", "", "new password (8..72 chars)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	normEmail, err := crypto.NormalizeEmail(email)
	if err != nil {
		return fmt.Errorf("valid --email is required: %w", err)
	}
	if len(password) < 8 || len(password) > 72 {
		return errors.New("--password must be between 8 and 72 characters")
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	db, err := database.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()

	var user model.User
	if err := db.Where("email = ?", normEmail).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("user %q not found", normEmail)
		}
		return err
	}

	hash, err := crypto.HashPassword(password)
	if err != nil {
		return err
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
			"password":      hash,
			"password_algo": nil,
			"password_salt": nil,
			"updated_at":    time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		// Revoke all existing sessions on CLI password reset.
		return tx.Where("tokenable_type = ? AND tokenable_id = ?", model.TokenableTypeUser, user.ID).
			Delete(&model.PersonalAccessToken{}).Error
	}); err != nil {
		return err
	}

	fmt.Printf("Password reset for user #%d (%s) and all active sessions revoked.\n", user.ID, normEmail)
	return nil
}

func runAdminShowPath(args []string) error {
	fs := flag.NewFlagSet("admin show-path", flag.ContinueOnError)
	var cfgPath string
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	fmt.Printf("API Prefix:         %s\n", cfg.Routes.APIPrefix)
	fmt.Printf("Console Path:       %s\n", cfg.Routes.ConsolePrefix)
	fmt.Printf("Console API Prefix: %s\n", cfg.ConsoleAPIPrefix())
	fmt.Printf("Subscribe Prefix:   %s\n", cfg.Routes.SubPrefix)
	fmt.Printf("Node Sync Prefix:   %s\n", cfg.Routes.NodePrefix)
	fmt.Printf("Webhook Prefix:     %s\n", cfg.Routes.HookPrefix)
	fmt.Printf("Asset Prefix:       %s\n", cfg.Routes.AssetPrefix)
	return nil
}
