package handler

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/migrate"
	"yabox/internal/nodesvc"
	"yabox/internal/protocol"
	"yabox/internal/scheduler"
	"yabox/internal/service"
	"yabox/internal/stealth"
	"yabox/pkg/cache"
)

// Dependencies aggregates every runtime subsystem required to wire the complete Yabox HTTP/WS router.
type Dependencies struct {
	Config        *config.Config
	DB            *gorm.DB
	Cache         cache.Store
	Services      *service.Container
	ServerSvc     *nodesvc.ServerService
	MachineSvc    *nodesvc.MachineService
	DeviceSvc     *nodesvc.DeviceStateService
	SyncSvc       *nodesvc.NodeSyncService
	SubEngine     *protocol.SubEngine
	TemplateStore *protocol.TemplateStore
	Workers       *scheduler.WorkerPool
	Scheduler     *scheduler.Scheduler
	Inspector     *migrate.Inspector
	Importer      *migrate.Importer
	Responder     *stealth.Responder
	Favicon       *stealth.FaviconHandler
	SPA           *stealth.SPAHandler
}

// NewRouter constructs the production Gin HTTP + WebSocket engine enforcing Yabox's
// 12-layer stealth architecture, configurable route prefixes, dual-transport auth,
// 404-masked Operator Console RBAC, and zero-legacy-exposure default posture.
func NewRouter(deps Dependencies) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)

	cfg := deps.Config
	if cfg == nil {
		cfg = config.Default()
		_ = cfg.Normalize()
	}

	responder := deps.Responder
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	favicon := deps.Favicon
	if favicon == nil {
		favicon = stealth.NewFaviconHandler(cfg)
	}
	if deps.Services != nil && deps.Services.Setting != nil {
		_ = favicon.LoadFromSettings(context.Background(), deps.Services.Setting)
	}

	var settingLookup middleware.SettingLookup
	var protoSettingReader protocol.SettingReader
	if deps.Services != nil && deps.Services.Setting != nil {
		settingLookup = deps.Services.Setting
		protoSettingReader = deps.Services.Setting
	}

	tplStore := deps.TemplateStore
	if tplStore == nil {
		tplStore = protocol.NewTemplateStore(deps.DB, deps.Cache)
	}

	subEngine := deps.SubEngine
	if subEngine == nil {
		brandFallback := "Profile"
		if t := strings.TrimSpace(cfg.Stealth.BrandTitle); t != "" && !strings.EqualFold(t, "Portal") {
			brandFallback = t
		}
		subEngine = protocol.NewSubEngine(deps.DB, protoSettingReader, tplStore, brandFallback)
	}

	spa := deps.SPA
	if spa == nil && strings.TrimSpace(cfg.Server.FrontendDist) != "" {
		titleFn := func() string {
			if deps.Services != nil && deps.Services.Setting != nil {
				return deps.Services.Setting.EffectiveBrandName(context.Background())
			}
			return cfg.Stealth.BrandTitle
		}
		if loaded, err := stealth.NewSPAHandler(cfg, responder, titleFn); err == nil {
			spa = loaded
		}
	}
	if spa != nil {
		spa.SetFaviconHandler(favicon)
	}

	r := gin.New()
	r.HandleMethodNotAllowed = true
	if len(cfg.Server.TrustedProxies) > 0 {
		_ = r.SetTrustedProxies(cfg.Server.TrustedProxies)
	} else {
		_ = r.SetTrustedProxies(nil)
	}

	// Global anti-fingerprint headers, panic recovery, strict same-origin CORS, and locale negotiation.
	r.Use(
		responder.HeadersMiddleware(),
		responder.Recovery(),
		middleware.StrictCORS(cfg),
		middleware.LanguageNegotiation(),
	)

	// Method-not-allowed and catch-all route isolation (all unknown/legacy/probe paths -> NeutralNotFound).
	r.NoMethod(responder.NoMethod)
	if spa != nil {
		r.NoRoute(spa.HandleNoRoute)
	} else {
		r.NoRoute(responder.NeutralNotFound)
	}

	// Unique deployment favicon endpoints (eliminates missing /favicon.ico 404 fingerprint).
	r.GET("/favicon.ico", favicon.ServeICO)
	r.HEAD("/favicon.ico", favicon.ServeICO)
	r.GET("/favicon.svg", favicon.ServeSVG)
	r.HEAD("/favicon.svg", favicon.ServeSVG)

	// Static hashed SPA assets and Console SPA entry (IP-allowlisted).
	if spa != nil {
		assetPrefix := strings.TrimRight(cfg.Routes.AssetPrefix, "/")
		if assetPrefix != "" {
			r.GET(assetPrefix+"/*filepath", spa.ServeAsset)
			r.HEAD(assetPrefix+"/*filepath", spa.ServeAsset)
		}
		consolePrefix := strings.TrimRight(cfg.Routes.ConsolePrefix, "/")
		if consolePrefix != "" {
			r.GET(consolePrefix, spa.ServeConsole)
			r.HEAD(consolePrefix, spa.ServeConsole)
			r.GET(consolePrefix+"/*path", spa.ServeConsole)
			r.HEAD(consolePrefix+"/*path", spa.ServeConsole)
		}
	}

	// Build auth, node-auth, and rate-limiter middlewares.
	authMW, _ := middleware.NewAuthMiddleware(deps.DB, cfg, responder)
	nodeAuthMW, _ := middleware.NewNodeAuthMiddleware(deps.DB, cfg, settingLookup, responder)
	rateLimiter := middleware.NewRateLimiter(deps.Cache)

	// Mount JSON API routes under {api} (default /gw).
	apiPrefix := strings.TrimRight(cfg.Routes.APIPrefix, "/")
	if deps.Services != nil && apiPrefix != "" {
		consoleSeg := cfg.Routes.ConsolePrefix
		if !strings.HasPrefix(consoleSeg, "/") {
			consoleSeg = "/" + consoleSeg
		}
		consoleBase := apiPrefix + strings.TrimRight(consoleSeg, "/")
		migImportPath := consoleBase + "/migration/import"
		migArchivePath := consoleBase + "/migration/archive-import"
		releasesPath := consoleBase + "/releases"
		releasesPrefix := releasesPath + "/"

		apiGroup := r.Group(apiPrefix, middleware.DynamicBodySizeLimit(
			middleware.DefaultAPIBodyLimit,
			func(c *gin.Context) int64 {
				p := c.Request.URL.Path
				if c.Request.Method == http.MethodPost &&
					strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type"))), "multipart/") {
					if p == releasesPath {
						return middleware.AppReleaseBodyLimit
					}
					if strings.HasPrefix(p, releasesPrefix) && strings.HasSuffix(p, "/file") {
						mid := strings.TrimSuffix(strings.TrimPrefix(p, releasesPrefix), "/file")
						if mid != "" && !strings.Contains(mid, "/") {
							return middleware.AppReleaseBodyLimit
						}
					}
				}
				if p == migImportPath || p == migArchivePath {
					return middleware.MigrationArchiveBodyLimit
				}
				return middleware.DefaultAPIBodyLimit
			},
		))

		// Public endpoints: {api}/pub/*
		pubGroup := apiGroup.Group("/pub")
		pubHandler := NewPublicHandler(cfg, deps.Services)
		pubHandler.SetFaviconHandler(favicon)
		pubHandler.RegisterRoutes(pubGroup)

		releaseHandler := NewReleaseHandler(cfg, deps.Services, responder)
		releaseHandler.RegisterPublicRoutes(pubGroup)

		// Session & auth endpoints: {api}/session/*
		authHandler := NewAuthHandler(cfg, deps.Services, authMW)
		authHandler.SetRateLimiter(rateLimiter)
		authHandler.RegisterRoutes(apiGroup.Group("/session"))

		// User Portal endpoints: {api}/me/* (requires authenticated non-banned user)
		meGroup := apiGroup.Group("/me", authMW.UserAuth())
		NewPortalAccountHandler(cfg, deps.Services).RegisterRoutes(meGroup)
		portalCommerce := NewPortalCommerceHandler(cfg, deps.Services)
		portalCommerce.SetRateLimiter(rateLimiter)
		portalCommerce.RegisterRoutes(meGroup)
		NewPortalSupportHandler(cfg, deps.Services, deps.ServerSvc, deps.DeviceSvc).RegisterRoutes(meGroup)

		// Operator Console endpoints: {api}{console}/* (404-masked AdminAuth + AdminAudit)
		consoleGroup := apiGroup.Group(consoleSeg, authMW.AdminAuth(), middleware.AdminAudit(deps.DB))
		consoleSys := NewConsoleSystemHandler(
			cfg, deps.DB, deps.Services, deps.ServerSvc, deps.SyncSvc,
			tplStore, deps.Workers, deps.Scheduler, deps.Inspector, deps.Importer,
		)
		consoleSys.SetFaviconHandler(favicon)
		consoleSys.RegisterRoutes(consoleGroup)
		NewConsoleUsersHandler(cfg, deps.DB, deps.Services).RegisterRoutes(consoleGroup)
		NewConsoleCommerceHandler(deps.DB, deps.Services).RegisterRoutes(consoleGroup)
		releaseHandler.RegisterConsoleRoutes(consoleGroup)
		if deps.ServerSvc != nil && deps.MachineSvc != nil {
			NewConsoleNodesHandler(cfg, deps.Services, deps.ServerSvc, deps.MachineSvc).RegisterRoutes(consoleGroup)
		}
	}

	// Mount Subscription feed endpoints under {sub} (default /feed).
	subHandler := NewSubHandler(deps.DB, cfg, protoSettingReader, subEngine, responder, deps.Cache)
	if subPrefix := strings.TrimRight(cfg.Routes.SubPrefix, "/"); subPrefix != "" {
		subHandler.RegisterRoutes(r.Group(subPrefix))
	}

	// Mount Proxy Node HTTP sync & WebSocket stream endpoints under {node} (default /edge).
	var trafficRec nodesvc.TrafficRecorder
	if deps.Workers != nil {
		trafficRec = deps.Workers
	}
	nodeHandler := NewNodeHandler(
		cfg, protoSettingReader, deps.ServerSvc, deps.MachineSvc,
		deps.DeviceSvc, deps.SyncSvc, trafficRec, nodeAuthMW, responder,
	)
	wsHandler := NewNodeWSHandler(cfg, nodeAuthMW, deps.SyncSvc, responder)
	if nodePrefix := strings.TrimRight(cfg.Routes.NodePrefix, "/"); nodePrefix != "" && nodeAuthMW != nil {
		nodeGroup := r.Group(nodePrefix, middleware.BodySizeLimit(middleware.NodeTelemetryBodyLimit))
		nodeHandler.RegisterRoutes(nodeGroup)
		wsHandler.RegisterRoutes(nodeGroup)
	}

	// Mount Payment & Telegram webhook endpoints under {hook} (default /cb).
	if hookPrefix := strings.TrimRight(cfg.Routes.HookPrefix, "/"); hookPrefix != "" && deps.Services != nil {
		NewWebhookHandler(cfg, deps.Services, responder).RegisterRoutes(
			r.Group(hookPrefix, middleware.BodySizeLimit(middleware.DefaultAPIBodyLimit)),
		)
	}

	// Build Xboard V1 Client Compatibility Handler (mounted ONLY when routes.client_prefix != ""
	// OR opt-in legacy_bridge.client_bridge.enabled == true; disabled by default for 0/12 FOFA!).
	var clientV1Handler *ClientV1Handler
	if deps.Services != nil && authMW != nil {
		clientV1Handler = NewClientV1Handler(cfg, deps.Services, authMW, deps.ServerSvc, subHandler)
		clientV1Handler.SetRateLimiter(rateLimiter)
		if clientPrefix := strings.TrimRight(cfg.Routes.ClientPrefix, "/"); clientPrefix != "" {
			clientV1Handler.RegisterRoutes(
				r.Group(clientPrefix, middleware.BodySizeLimit(middleware.DefaultAPIBodyLimit)),
				ClientV1MountOptions{
					IncludeSubRoutes: true,
					IsLegacyBridge:   false,
				},
			)
		}
	}

	// Mount opt-in Legacy Transition Bridges ONLY when explicitly enabled in config (disabled by default!).
	if cfg.LegacyBridge.NodeBridge.Enabled || cfg.LegacyBridge.SubBridge.Enabled || cfg.LegacyBridge.ClientBridge.Enabled {
		lb := NewLegacyBridgeHandler(cfg, nodeAuthMW, subHandler, nodeHandler, wsHandler, responder)
		lb.SetClientV1Handler(clientV1Handler)
		lb.RegisterRoutes(r)
	}

	return r
}
