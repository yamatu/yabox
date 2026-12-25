package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/handler"
	"yabox/internal/migrate"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/scheduler"
	"yabox/internal/service"
	"yabox/internal/stealth"
	"yabox/pkg/cache"
	"yabox/pkg/mailer"
)

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var cfgPath string
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to YAML configuration file")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to YAML configuration file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	configureLogger(cfg.Server.LogLevel)

	// 1. Open database and run safe additive migration.
	db, err := database.Open(cfg.Database)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = database.Close(db) }()

	if err := database.Migrate(db); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	// 2. Initialize cache backend (Redis or pure-Go in-memory).
	var store cache.Store
	if cfg.Cache.Driver == "redis" {
		rs := cache.NewRedisStore(cache.RedisOptions{
			Addr:     cfg.Cache.Addr,
			Password: cfg.Cache.Password,
			DB:       cfg.Cache.DB,
			Prefix:   cfg.Cache.Prefix,
		})
		pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pingErr := rs.Ping(pingCtx)
		cancel()
		if pingErr != nil {
			_ = rs.Close()
			return fmt.Errorf("connect redis (%s): %w", cfg.Cache.Addr, pingErr)
		}
		store = rs
	} else {
		store = cache.NewMemoryStore(cfg.Cache.Prefix)
	}
	defer func() { _ = store.Close() }()

	// 3. Wire core domain services & seed protected built-in extensions.
	if relDir, err := cfg.EnsureReleasesDir(); err != nil {
		slog.Warn("ensure releases storage directory warning", "dir", relDir, "error", err)
	}
	services := service.NewContainer(db, store, cfg, mailer.NewSMTPMailer())
	if err := services.PluginExt.EnsureDefaults(context.Background()); err != nil {
		slog.Warn("ensure default plugins warning", "error", err)
	}

	// 4. Wire protocol engine, node services, and WebSocket hub.
	tplStore := protocol.NewTemplateStore(db, store)
	brandFallback := "Profile"
	if t := strings.TrimSpace(cfg.Stealth.BrandTitle); t != "" && !strings.EqualFold(t, "Portal") {
		brandFallback = t
	}
	subEngine := protocol.NewSubEngine(db, services.Setting, tplStore, brandFallback)

	deviceSvc := nodesvc.NewDeviceStateService(db, store)
	serverSvc := nodesvc.NewServerService(db, store, services.Setting, nil)
	machineSvc := nodesvc.NewMachineService(db, store, nil)
	syncSvc := nodesvc.NewNodeSyncService(db, store, serverSvc, machineSvc, deviceSvc, nil)

	serverSvc.SetNotifier(syncSvc)
	machineSvc.SetNotifier(syncSvc)
	machineSvc.SetServerService(serverSvc)
	services.SetNodeSync(syncSvc)

	// 5. Wire worker pool and cron scheduler.
	workers := scheduler.NewWorkerPool(db, store, services, scheduler.DefaultWorkerPoolConfig())
	services.SetAsyncDispatcher(workers)
	syncSvc.SetTrafficRecorder(workers)

	sched := scheduler.NewScheduler(db, store, services, workers)

	// 6. Wire stealth responder, unique favicon handler (restoring persisted state), and in-memory SPA host.
	responder := stealth.NewResponder(cfg)
	favicon := stealth.NewFaviconHandler(cfg)
	if err := favicon.LoadFromSettings(context.Background(), services.Setting); err != nil {
		slog.Warn("load persisted favicon warning", "error", err)
	}
	spa, err := stealth.NewSPAHandler(cfg, responder, func() string {
		return services.Setting.EffectiveBrandName(context.Background())
	})
	if err != nil {
		return fmt.Errorf("initialize SPA handler: %w", err)
	}
	spa.SetFaviconHandler(favicon)

	// 7. Build complete Gin HTTP/WS router.
	router := handler.NewRouter(handler.Dependencies{
		Config:        cfg,
		DB:            db,
		Cache:         store,
		Services:      services,
		ServerSvc:     serverSvc,
		MachineSvc:    machineSvc,
		DeviceSvc:     deviceSvc,
		SyncSvc:       syncSvc,
		SubEngine:     subEngine,
		TemplateStore: tplStore,
		Workers:       workers,
		Scheduler:     sched,
		Inspector:     migrate.NewInspector(),
		Importer:      migrate.NewImporter(),
		Responder:     responder,
		Favicon:       favicon,
		SPA:           spa,
	})

	// 8. Start background workers, WS hub maintenance/pubsub, and cron scheduler.
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	workers.Start(appCtx)
	syncSvc.Start(appCtx)
	if err := sched.Start(appCtx); err != nil {
		return fmt.Errorf("start scheduler: %w", err)
	}

	srv := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Duration(cfg.Server.ReadTimeoutSec) * time.Second,
		WriteTimeout:      time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("server listening",
			"listen", cfg.Server.Listen,
			"db_driver", database.Dialect(db),
			"cache_driver", cfg.Cache.Driver,
			"api_prefix", cfg.Routes.APIPrefix,
			"console_prefix", cfg.Routes.ConsolePrefix,
		)
		if listenErr := srv.ListenAndServe(); listenErr != nil && !errors.Is(listenErr, http.ErrServerClosed) {
			errCh <- listenErr
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)

	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			return fmt.Errorf("http server error: %w", serveErr)
		}
	case sig := <-sigCh:
		slog.Info("shutdown signal received", "signal", sig.String())
	}

	// Graceful shutdown sequence.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Warn("http server shutdown warning", "error", err)
	}

	sched.Stop()
	syncSvc.Stop()

	workerCtx, workerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer workerCancel()
	workers.Stop(workerCtx)

	appCancel()
	slog.Info("server stopped cleanly")
	return nil
}

func configureLogger(level string) {
	var lvl slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})
	slog.SetDefault(slog.New(h))
}
