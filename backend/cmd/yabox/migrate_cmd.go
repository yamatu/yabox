package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/migrate"
)

func runMigrate(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: yabox migrate <check|upgrade|import|fix-email|fix-reset> [flags]")
	}
	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "check":
		return runMigrateCheck(subArgs)
	case "upgrade":
		return runMigrateUpgrade(subArgs)
	case "import":
		return runMigrateImport(subArgs)
	case "fix-email":
		return runMigrateFixEmail(subArgs)
	case "fix-reset":
		return runMigrateFixReset(subArgs)
	default:
		return fmt.Errorf("unknown migrate subcommand %q (expected check, upgrade, import, fix-email, or fix-reset)", sub)
	}
}

func runMigrateCheck(args []string) error {
	fs := flag.NewFlagSet("migrate check", flag.ContinueOnError)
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
	db, err := database.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()

	report, err := migrate.NewInspector().InspectDB(context.Background(), db, cfg.Database.TablePrefix)
	if err != nil {
		return err
	}
	return printJSON(report)
}

func runMigrateUpgrade(args []string) error {
	fs := flag.NewFlagSet("migrate upgrade", flag.ContinueOnError)
	var (
		cfgPath    string
		backupPath string
		dryRun     bool
		fixEmail   bool
		fixReset   bool
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&backupPath, "backup", "", "optional path to write a pre-upgrade .jsonl.gz snapshot backup")
	fs.BoolVar(&dryRun, "dry-run", false, "preview upgrade steps without mutating the database")
	fs.BoolVar(&fixEmail, "fix-email", false, "also normalize and deduplicate colliding user emails")
	fs.BoolVar(&fixReset, "fix-reset", false, "also backfill NULL next_reset_at on active users")
	if err := fs.Parse(args); err != nil {
		return err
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

	report, err := migrate.NewImporter().UpgradeInPlace(context.Background(), db, migrate.UpgradeOptions{
		TablePrefix: cfg.Database.TablePrefix,
		DryRun:      dryRun,
		BackupPath:  backupPath,
		FixEmails:   fixEmail,
		FixResetAt:  fixReset,
	})
	if report != nil {
		_ = printJSON(report)
	}
	return err
}

func runMigrateImport(args []string) error {
	fs := flag.NewFlagSet("migrate import", flag.ContinueOnError)
	var (
		cfgPath    string
		fromDriver string
		fromDSN    string
		fromPrefix string
		dryRun     bool
		truncate   bool
		verify     bool
		batchSize  int
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to target config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to target config.yaml")
	fs.StringVar(&cfgPath, "to-config", "config.yaml", "path to target config.yaml")
	fs.StringVar(&fromDriver, "from-driver", "", "source DB driver (mysql|postgres|sqlite)")
	fs.StringVar(&fromDSN, "from-dsn", "", "source DB DSN or sqlite path")
	fs.StringVar(&fromPrefix, "from-prefix", "v2_", "source table prefix")
	fs.BoolVar(&dryRun, "dry-run", false, "validate source without writing to target")
	fs.BoolVar(&truncate, "truncate", false, "truncate target tables before importing")
	fs.BoolVar(&verify, "verify", false, "run post-import row count, balance, traffic, and SS2022 verification")
	fs.IntVar(&batchSize, "batch-size", 1000, "rows per insert batch")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(fromDriver) == "" || strings.TrimSpace(fromDSN) == "" {
		return errors.New("--from-driver and --from-dsn are required")
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	targetDB, err := database.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(targetDB) }()

	report, err := migrate.NewImporter().ImportFromDSN(context.Background(), targetDB, migrate.ImportOptions{
		SourceDriver:      fromDriver,
		SourceDSN:         fromDSN,
		SourceTablePrefix: fromPrefix,
		TargetTablePrefix: cfg.Database.TablePrefix,
		DryRun:            dryRun,
		BatchSize:         batchSize,
		TruncateTarget:    truncate,
		Verify:            verify,
	})
	if report != nil {
		_ = printJSON(report)
	}
	return err
}

func runMigrateFixEmail(args []string) error {
	fs := flag.NewFlagSet("migrate fix-email", flag.ContinueOnError)
	var (
		cfgPath string
		dryRun  bool
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.BoolVar(&dryRun, "dry-run", false, "preview changes without writing")
	if err := fs.Parse(args); err != nil {
		return err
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

	report, err := migrate.FixEmailCollisionsWithPrefix(context.Background(), db, cfg.Database.TablePrefix, dryRun)
	if err != nil {
		return err
	}
	return printJSON(report)
}

func runMigrateFixReset(args []string) error {
	fs := flag.NewFlagSet("migrate fix-reset", flag.ContinueOnError)
	var (
		cfgPath string
		dryRun  bool
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.BoolVar(&dryRun, "dry-run", false, "preview changes without writing")
	if err := fs.Parse(args); err != nil {
		return err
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

	report, err := migrate.FixNextResetAtWithPrefix(context.Background(), db, cfg.Database.TablePrefix, dryRun)
	if err != nil {
		return err
	}
	return printJSON(report)
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	var (
		cfgPath     string
		outPath     string
		maskSecrets bool
		encryptKey  string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&outPath, "o", "snapshot.jsonl.gz", "output snapshot file path")
	fs.StringVar(&outPath, "output", "snapshot.jsonl.gz", "output snapshot file path")
	fs.BoolVar(&maskSecrets, "mask-secrets", false, "redact passwords, tokens, and gateway credentials")
	fs.StringVar(&encryptKey, "encrypt-key", "", "optional AES-256-GCM passphrase")
	if err := fs.Parse(args); err != nil {
		return err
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

	if dir := filepath.Dir(outPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
	}
	f, err := os.Create(outPath)
	if err != nil {
		return fmt.Errorf("create export file: %w", err)
	}
	report, expErr := migrate.ExportArchive(context.Background(), db, f, migrate.ExportOptions{
		TablePrefix: cfg.Database.TablePrefix,
		MaskSecrets: maskSecrets,
		EncryptKey:  encryptKey,
	})
	closeErr := f.Close()
	if expErr != nil {
		return expErr
	}
	if closeErr != nil {
		return closeErr
	}
	return printJSON(report)
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	var (
		cfgPath      string
		inPath       string
		dryRun       bool
		truncate     bool
		encryptKey   string
		skipChecksum bool
		batchSize    int
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&inPath, "i", "", "input snapshot file path")
	fs.StringVar(&inPath, "input", "", "input snapshot file path")
	fs.BoolVar(&dryRun, "dry-run", false, "validate snapshot integrity without writing to DB")
	fs.BoolVar(&truncate, "truncate", false, "truncate target tables before importing")
	fs.StringVar(&encryptKey, "encrypt-key", "", "AES-256-GCM passphrase if snapshot is encrypted")
	fs.BoolVar(&skipChecksum, "skip-checksum", false, "skip checksum trailer validation")
	fs.IntVar(&batchSize, "batch-size", 1000, "rows per insert batch")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(inPath) == "" {
		return errors.New("-i / --input snapshot path is required")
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

	f, err := os.Open(inPath)
	if err != nil {
		return fmt.Errorf("open snapshot file: %w", err)
	}
	defer f.Close()

	report, err := migrate.ImportArchive(context.Background(), db, f, migrate.ArchiveImportOptions{
		TargetTablePrefix: cfg.Database.TablePrefix,
		DryRun:            dryRun,
		TruncateTarget:    truncate,
		BatchSize:         batchSize,
		EncryptKey:        encryptKey,
		SkipChecksum:      skipChecksum,
	})
	if report != nil {
		_ = printJSON(report)
	}
	return err
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
