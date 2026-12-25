package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/pkg/cache"
)

const (
	releaseSettingKeyPanelsJSON    = "client_config_panels_json"
	releaseSettingKeyOnlineSupport = "client_config_online_support_json"
)

var reCLIReleaseSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

type releasePublishOutput struct {
	service.AppReleaseDTO
	Action string `json:"action"`
}

type releaseListOutput struct {
	Items           []service.AppReleaseDTO            `json:"items"`
	ClientConfig    service.ClientRemoteConfigSettings `json:"client_config"`
	GeneratedConfig map[string]any                     `json:"generated_config"`
	StorageDir      string                             `json:"storage_dir"`
}

type releaseCLIEnv struct {
	cfg        *config.Config
	db         *gorm.DB
	cacheStore cache.Store
	settings   *service.SettingService
	releases   *service.ReleaseService
}

func (e *releaseCLIEnv) Close() {
	if e == nil {
		return
	}
	if e.cacheStore != nil {
		_ = e.cacheStore.Close()
	}
	if e.db != nil {
		_ = database.Close(e.db)
	}
}

func openReleaseCLIEnv(cfgPath string, ensureDir bool) (*releaseCLIEnv, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	if ensureDir {
		if _, err := cfg.EnsureReleasesDir(); err != nil {
			return nil, fmt.Errorf("ensure releases directory: %w", err)
		}
	}

	db, err := database.Open(cfg.Database)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := database.Migrate(db); err != nil {
		_ = database.Close(db)
		return nil, fmt.Errorf("migrate database: %w", err)
	}

	// Best-effort connect to Redis when configured so SettingService.SaveBatch
	// invalidates the running server's shared admin_settings cache immediately.
	var store cache.Store
	if cfg.Cache.Driver == "redis" {
		rs := cache.NewRedisStore(cache.RedisOptions{
			Addr:     cfg.Cache.Addr,
			Password: cfg.Cache.Password,
			DB:       cfg.Cache.DB,
			Prefix:   cfg.Cache.Prefix,
		})
		pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		pingErr := rs.Ping(pingCtx)
		cancel()
		if pingErr == nil {
			store = rs
		} else {
			_ = rs.Close()
			store = cache.NewMemoryStore(cfg.Cache.Prefix)
		}
	} else {
		store = cache.NewMemoryStore(cfg.Cache.Prefix)
	}

	settingSvc := service.NewSettingService(db, store, cfg)
	releaseSvc := service.NewReleaseService(db, settingSvc, cfg)

	return &releaseCLIEnv{
		cfg:        cfg,
		db:         db,
		cacheStore: store,
		settings:   settingSvc,
		releases:   releaseSvc,
	}, nil
}

func runRelease(args []string) error {
	return runReleaseTo(args, os.Stdout)
}

func runReleaseTo(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: yabox release <publish|set-config|list> [flags]")
	}
	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "publish":
		return runReleasePublishTo(subArgs, out)
	case "set-config":
		return runReleaseSetConfigTo(subArgs, out)
	case "list":
		return runReleaseListTo(subArgs, out)
	case "help", "-h", "--help":
		printReleaseUsage(out)
		return nil
	default:
		return fmt.Errorf("unknown release subcommand %q (expected publish, set-config, or list)", sub)
	}
}

func printReleaseUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, `Usage: yabox release <subcommand> [flags]

Subcommands:
  publish     Stage and publish a local or external client release package
  set-config  Merge and save client remote config.json settings
  list        List stored releases and print live remote config.json`)
}

func runReleasePublishTo(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("release publish", flag.ContinueOnError)
	var (
		cfgPath     string
		platform    string
		version     string
		description string
		notes       string
		force       bool
		direct      bool
		active      bool
		filePath    string
		externalURL string
		fileName    string
		sha256Flag  string
		fileSize    int64
		contentType string
		origin      string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&platform, "platform", "", "target platform (windows|android|macos|linux|ios)")
	fs.StringVar(&version, "version", "", "release version string (e.g. 1.2.3)")
	fs.StringVar(&description, "description", "", "release display description")
	fs.StringVar(&notes, "notes", "", "release notes text")
	fs.StringVar(&notes, "release-notes", "", "release notes text (alias for --notes)")
	fs.BoolVar(&force, "force", false, "mark release as force update")
	fs.BoolVar(&direct, "direct", true, "enable direct download in client config.json")
	fs.BoolVar(&active, "active", true, "activate this release for its platform")
	fs.StringVar(&filePath, "file", "", "local release package file path")
	fs.StringVar(&externalURL, "external-url", "", "external release download URL")
	fs.StringVar(&fileName, "file-name", "", "override download/package file name")
	fs.StringVar(&sha256Flag, "sha256", "", "optional SHA-256 hex digest (verified for --file, stored for --external-url)")
	fs.Int64Var(&fileSize, "file-size", 0, "optional package size in bytes (for --external-url)")
	fs.StringVar(&contentType, "content-type", "", "optional MIME content type (for --external-url)")
	fs.StringVar(&origin, "origin", "", "optional panel origin URL (https://...)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}

	visited := collectVisitedFlags(fs)

	normPlatform, ok := service.NormalizeReleasePlatform(platform)
	if !ok {
		return errors.New("--platform is required and must be one of: windows, android, macos, linux, ios")
	}
	normVersion := strings.TrimSpace(version)
	if normVersion == "" {
		return errors.New("--version is required")
	}

	filePath = strings.TrimSpace(filePath)
	externalURL = strings.TrimSpace(externalURL)
	if filePath != "" && externalURL != "" {
		return errors.New("specify only one of --file or --external-url")
	}
	if filePath == "" && externalURL == "" {
		return errors.New("either --file or --external-url is required")
	}

	normOrigin, err := normalizeCLIOrigin(origin)
	if err != nil {
		return err
	}

	normSHA, err := normalizeOptionalCLISHA256(sha256Flag)
	if err != nil {
		return err
	}

	env, err := openReleaseCLIEnv(cfgPath, true)
	if err != nil {
		return err
	}
	defer env.Close()

	ctx := context.Background()
	apiPrefix := strings.TrimRight(env.cfg.Routes.APIPrefix, "/")

	if filePath != "" {
		return publishLocalRelease(ctx, env, out, localPublishParams{
			platform:    normPlatform,
			version:     normVersion,
			description: description,
			notes:       notes,
			force:       force,
			direct:      direct,
			active:      active,
			filePath:    filePath,
			fileName:    strings.TrimSpace(fileName),
			expectedSHA: normSHA,
			origin:      normOrigin,
			apiPrefix:   apiPrefix,
			visited:     visited,
		})
	}

	return publishExternalRelease(ctx, env, out, externalPublishParams{
		platform:    normPlatform,
		version:     normVersion,
		description: description,
		notes:       notes,
		force:       force,
		direct:      direct,
		active:      active,
		externalURL: externalURL,
		fileName:    strings.TrimSpace(fileName),
		fileSize:    fileSize,
		sha256:      normSHA,
		contentType: strings.TrimSpace(contentType),
		origin:      normOrigin,
		apiPrefix:   apiPrefix,
		visited:     visited,
	})
}

type localPublishParams struct {
	platform    string
	version     string
	description string
	notes       string
	force       bool
	direct      bool
	active      bool
	filePath    string
	fileName    string
	expectedSHA string
	origin      string
	apiPrefix   string
	visited     map[string]bool
}

func publishLocalRelease(ctx context.Context, env *releaseCLIEnv, out io.Writer, p localPublishParams) error {
	f, err := os.Open(p.filePath)
	if err != nil {
		return fmt.Errorf("open release file %q: %w", p.filePath, err)
	}
	fi, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close()
		return fmt.Errorf("stat release file %q: %w", p.filePath, statErr)
	}
	if fi.IsDir() {
		_ = f.Close()
		return fmt.Errorf("release file %q is a directory", p.filePath)
	}

	uploadFileName := p.fileName
	if uploadFileName == "" {
		uploadFileName = filepath.Base(p.filePath)
	}

	staged, stageErr := env.releases.StageUpload(ctx, uploadFileName, f)
	_ = f.Close()
	if stageErr != nil {
		return fmt.Errorf("stage release package: %w", stageErr)
	}
	defer staged.Cleanup()

	if p.expectedSHA != "" && !strings.EqualFold(staged.SHA256, p.expectedSHA) {
		return fmt.Errorf("sha256 mismatch: expected %s, got %s", p.expectedSHA, staged.SHA256)
	}

	existing, err := findExistingReleaseByIdentity(ctx, env.releases, p.platform, p.version, staged.SHA256, "")
	if err != nil {
		return err
	}

	var (
		rel    *model.AppRelease
		action string
	)

	if existing != nil {
		// If the existing record's local file is missing or was previously external,
		// promote the newly staged file atomically to self-heal storage.
		if existing.StorageMode != model.ReleaseStorageLocal || !env.releases.FileExists(existing) {
			if _, err := env.releases.ReplaceFile(ctx, existing.ID, staged, p.origin, p.apiPrefix); err != nil {
				return fmt.Errorf("restore existing release package #%d: %w", existing.ID, err)
			}
		}

		updateIn := service.UpdateReleaseInput{
			Active:    &p.active,
			Origin:    p.origin,
			APIPrefix: p.apiPrefix,
		}
		if p.visited["description"] {
			updateIn.Description = &p.description
		}
		if p.visited["notes"] || p.visited["release-notes"] {
			updateIn.ReleaseNotes = &p.notes
		}
		if p.visited["force"] {
			updateIn.ForceUpdate = &p.force
		}
		if p.visited["direct"] {
			updateIn.DirectDownload = &p.direct
		}
		if p.visited["file-name"] && p.fileName != "" {
			updateIn.FileName = &p.fileName
		}

		rel, err = env.releases.Update(ctx, existing.ID, updateIn)
		if err != nil {
			return fmt.Errorf("update existing release #%d: %w", existing.ID, err)
		}
		action = "updated"
	} else {
		rel, err = env.releases.Create(ctx, service.CreateReleaseInput{
			Platform:       p.platform,
			Version:        p.version,
			Description:    p.description,
			ReleaseNotes:   p.notes,
			ForceUpdate:    p.force,
			DirectDownload: p.direct,
			Active:         p.active,
			StorageMode:    model.ReleaseStorageLocal,
			FileName:       staged.FileName,
			Staged:         staged,
			Origin:         p.origin,
			APIPrefix:      p.apiPrefix,
		})
		if err != nil {
			return fmt.Errorf("create release: %w", err)
		}
		if !p.direct && rel.DirectDownload {
			rel, err = env.releases.Update(ctx, rel.ID, service.UpdateReleaseInput{
				DirectDownload: &p.direct,
				Origin:         p.origin,
				APIPrefix:      p.apiPrefix,
			})
			if err != nil {
				return fmt.Errorf("apply --direct=false on release #%d: %w", rel.ID, err)
			}
		}
		action = "created"
	}

	dto := env.releases.ToDTO(ctx, p.origin, p.apiPrefix, rel)
	return writeReleaseJSON(out, releasePublishOutput{
		AppReleaseDTO: dto,
		Action:        action,
	})
}

type externalPublishParams struct {
	platform    string
	version     string
	description string
	notes       string
	force       bool
	direct      bool
	active      bool
	externalURL string
	fileName    string
	fileSize    int64
	sha256      string
	contentType string
	origin      string
	apiPrefix   string
	visited     map[string]bool
}

func publishExternalRelease(ctx context.Context, env *releaseCLIEnv, out io.Writer, p externalPublishParams) error {
	existing, err := findExistingReleaseByIdentity(ctx, env.releases, p.platform, p.version, p.sha256, p.externalURL)
	if err != nil {
		return err
	}

	var (
		rel    *model.AppRelease
		action string
	)

	if existing != nil {
		extMode := model.ReleaseStorageExternal
		updateIn := service.UpdateReleaseInput{
			StorageMode: &extMode,
			ExternalURL: &p.externalURL,
			Active:      &p.active,
			Origin:      p.origin,
			APIPrefix:   p.apiPrefix,
		}
		if p.visited["description"] {
			updateIn.Description = &p.description
		}
		if p.visited["notes"] || p.visited["release-notes"] {
			updateIn.ReleaseNotes = &p.notes
		}
		if p.visited["force"] {
			updateIn.ForceUpdate = &p.force
		}
		if p.visited["direct"] {
			updateIn.DirectDownload = &p.direct
		}
		if p.visited["file-name"] {
			updateIn.FileName = &p.fileName
		}
		if p.visited["file-size"] {
			updateIn.FileSize = &p.fileSize
		}
		if p.visited["sha256"] {
			updateIn.SHA256 = &p.sha256
		}
		if p.visited["content-type"] {
			updateIn.ContentType = &p.contentType
		}

		rel, err = env.releases.Update(ctx, existing.ID, updateIn)
		if err != nil {
			return fmt.Errorf("update existing external release #%d: %w", existing.ID, err)
		}
		action = "updated"
	} else {
		rel, err = env.releases.Create(ctx, service.CreateReleaseInput{
			Platform:       p.platform,
			Version:        p.version,
			Description:    p.description,
			ReleaseNotes:   p.notes,
			ForceUpdate:    p.force,
			DirectDownload: p.direct,
			Active:         p.active,
			StorageMode:    model.ReleaseStorageExternal,
			FileName:       p.fileName,
			ExternalURL:    p.externalURL,
			FileSize:       p.fileSize,
			SHA256:         p.sha256,
			ContentType:    p.contentType,
			Origin:         p.origin,
			APIPrefix:      p.apiPrefix,
		})
		if err != nil {
			return fmt.Errorf("create external release: %w", err)
		}
		if !p.direct && rel.DirectDownload {
			rel, err = env.releases.Update(ctx, rel.ID, service.UpdateReleaseInput{
				DirectDownload: &p.direct,
				Origin:         p.origin,
				APIPrefix:      p.apiPrefix,
			})
			if err != nil {
				return fmt.Errorf("apply --direct=false on external release #%d: %w", rel.ID, err)
			}
		}
		action = "created"
	}

	dto := env.releases.ToDTO(ctx, p.origin, p.apiPrefix, rel)
	return writeReleaseJSON(out, releasePublishOutput{
		AppReleaseDTO: dto,
		Action:        action,
	})
}

// findExistingReleaseByIdentity locates an existing release matching platform + version + sha256
// (or for external releases without a sha256, matching platform + version + external_url).
func findExistingReleaseByIdentity(
	ctx context.Context,
	releases *service.ReleaseService,
	platform, version, sha256Hex, externalURL string,
) (*model.AppRelease, error) {
	rows, err := releases.List(ctx, platform)
	if err != nil {
		return nil, fmt.Errorf("list releases for idempotency check: %w", err)
	}
	normSHA := strings.ToLower(strings.TrimSpace(sha256Hex))
	normURL := strings.TrimSpace(externalURL)

	for i := range rows {
		r := &rows[i]
		if r.Platform != platform || strings.TrimSpace(r.Version) != version {
			continue
		}
		if normSHA != "" {
			if strings.EqualFold(strings.TrimSpace(r.SHA256), normSHA) {
				return r, nil
			}
			continue
		}
		if normURL != "" && r.StorageMode == model.ReleaseStorageExternal && strings.TrimSpace(r.ExternalURL) == normURL {
			return r, nil
		}
	}
	return nil, nil
}

func runReleaseSetConfigTo(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("release set-config", flag.ContinueOnError)
	var (
		cfgPath           string
		panelType         string
		panelsJSON        string
		onlineSupportJSON string
		downloadBaseURL   string
		extraJSON         string
		origin            string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&panelType, "panel-type", "", "client remote config panelType (e.g. xboard)")
	fs.StringVar(&panelsJSON, "panels-json", "", "JSON object for panels (pass empty string to reset to dynamic default)")
	fs.StringVar(&onlineSupportJSON, "online-support-json", "", "JSON array for onlineSupport (pass empty string to reset to dynamic default)")
	fs.StringVar(&downloadBaseURL, "download-base-url", "", "base URL for release downloads (pass empty string to clear)")
	fs.StringVar(&extraJSON, "extra-json", "", "extra top-level JSON object merged into config.json (pass empty string to clear)")
	fs.StringVar(&origin, "origin", "", "optional panel origin URL (https://...)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}

	visited := collectVisitedFlags(fs)

	normOrigin, err := normalizeCLIOrigin(origin)
	if err != nil {
		return err
	}

	env, err := openReleaseCLIEnv(cfgPath, false)
	if err != nil {
		return err
	}
	defer env.Close()

	ctx := context.Background()
	apiPrefix := strings.TrimRight(env.cfg.Routes.APIPrefix, "/")

	current := env.releases.GetClientRemoteConfig(ctx, normOrigin)

	// Start from existing persisted settings so unset flags never overwrite custom values
	// and never freeze synthesized empty defaults into v2_settings.
	in := service.SaveClientRemoteConfigInput{
		PanelType:       current.PanelType,
		DownloadBaseURL: current.DownloadBaseURL,
		ExtraJSON:       current.ExtraJSON,
	}
	if hasPersistedSettingValue(ctx, env.settings, releaseSettingKeyPanelsJSON) {
		in.Panels = current.Panels
	}
	if hasPersistedSettingValue(ctx, env.settings, releaseSettingKeyOnlineSupport) {
		in.OnlineSupport = current.OnlineSupport
	}

	if visited["panel-type"] {
		in.PanelType = panelType
	}
	if visited["panels-json"] {
		trimmed := strings.TrimSpace(panelsJSON)
		if trimmed == "" {
			in.Panels = nil
		} else {
			var parsed map[string][]service.ClientPanelEntry
			if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || parsed == nil {
				return fmt.Errorf("invalid --panels-json: must be a JSON object mapping provider names to panel entry arrays")
			}
			in.Panels = parsed
		}
	}
	if visited["online-support-json"] {
		trimmed := strings.TrimSpace(onlineSupportJSON)
		if trimmed == "" {
			in.OnlineSupport = nil
		} else {
			var parsed []service.ClientOnlineSupportEntry
			if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || parsed == nil {
				return fmt.Errorf("invalid --online-support-json: must be a JSON array of online support entries")
			}
			in.OnlineSupport = parsed
		}
	}
	if visited["download-base-url"] {
		in.DownloadBaseURL = downloadBaseURL
	}
	if visited["extra-json"] {
		in.ExtraJSON = extraJSON
	}

	if _, err := env.releases.SaveClientRemoteConfig(ctx, in, normOrigin, apiPrefix); err != nil {
		return fmt.Errorf("save client remote config: %w", err)
	}

	genCfg, err := env.releases.BuildClientConfig(ctx, normOrigin, apiPrefix)
	if err != nil {
		return fmt.Errorf("build client config: %w", err)
	}
	return writeReleaseJSON(out, genCfg)
}

func runReleaseListTo(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("release list", flag.ContinueOnError)
	var (
		cfgPath  string
		platform string
		origin   string
	)
	fs.StringVar(&cfgPath, "c", "config.yaml", "path to config.yaml")
	fs.StringVar(&cfgPath, "config", "config.yaml", "path to config.yaml")
	fs.StringVar(&platform, "platform", "", "optional platform filter (windows|android|macos|linux|ios)")
	fs.StringVar(&origin, "origin", "", "optional panel origin URL (https://...)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}

	normOrigin, err := normalizeCLIOrigin(origin)
	if err != nil {
		return err
	}

	env, err := openReleaseCLIEnv(cfgPath, false)
	if err != nil {
		return err
	}
	defer env.Close()

	ctx := context.Background()
	apiPrefix := strings.TrimRight(env.cfg.Routes.APIPrefix, "/")

	rows, err := env.releases.List(ctx, platform)
	if err != nil {
		return fmt.Errorf("list releases: %w", err)
	}

	items := make([]service.AppReleaseDTO, 0, len(rows))
	for i := range rows {
		items = append(items, env.releases.ToDTO(ctx, normOrigin, apiPrefix, &rows[i]))
	}

	clientCfg := env.releases.GetClientRemoteConfig(ctx, normOrigin)
	genCfg, err := env.releases.BuildClientConfig(ctx, normOrigin, apiPrefix)
	if err != nil {
		return fmt.Errorf("build client config: %w", err)
	}

	return writeReleaseJSON(out, releaseListOutput{
		Items:           items,
		ClientConfig:    clientCfg,
		GeneratedConfig: genCfg,
		StorageDir:      env.releases.StorageDir(),
	})
}

func collectVisitedFlags(fs *flag.FlagSet) map[string]bool {
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	return visited
}

func hasPersistedSettingValue(ctx context.Context, settings *service.SettingService, key string) bool {
	if settings == nil {
		return false
	}
	raw, ok := settings.GetRaw(ctx, key)
	if !ok || raw == nil {
		return false
	}
	if str, isStr := raw.(string); isStr {
		return strings.TrimSpace(str) != ""
	}
	return true
}

func normalizeCLIOrigin(raw string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("invalid --origin %q: must be a valid http:// or https:// URL", raw)
	}
	return s, nil
}

func normalizeOptionalCLISHA256(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	lower := strings.ToLower(s)
	lower = strings.TrimPrefix(lower, "sha256:")
	lower = strings.TrimSpace(lower)
	if !reCLIReleaseSHA256.MatchString(lower) {
		return "", errors.New("invalid --sha256: must be a 64-character hexadecimal digest")
	}
	return lower, nil
}

func writeReleaseJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
