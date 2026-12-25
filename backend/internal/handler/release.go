package handler

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/service"
	"yabox/internal/stealth"
	"yabox/pkg/resp"
)

const (
	releaseUploadReadDeadline    = 15 * time.Minute
	releaseDownloadWriteDeadline = 30 * time.Minute
	maxMultipartTextFieldBytes   = 1 << 20 // 1 MiB cap per text field (e.g. release_notes)
)

// ReleaseHandler serves both Operator Console release management routes ({api}{console}/releases*)
// and Public download / dynamic remote config / manifest / Mode B check-update routes ({api}/pub/releases*).
type ReleaseHandler struct {
	cfg       *config.Config
	services  *service.Container
	responder *stealth.Responder
}

// NewReleaseHandler constructs a ReleaseHandler.
func NewReleaseHandler(cfg *config.Config, services *service.Container, responder *stealth.Responder) *ReleaseHandler {
	if cfg == nil {
		cfg = config.Default()
	}
	if responder == nil {
		responder = stealth.NewResponder(cfg)
	}
	return &ReleaseHandler{
		cfg:       cfg,
		services:  services,
		responder: responder,
	}
}

// RegisterConsoleRoutes mounts authenticated Operator Console release routes under {api}{console}.
func (h *ReleaseHandler) RegisterConsoleRoutes(rg *gin.RouterGroup) {
	rg.GET("/releases", h.ListReleases)
	rg.POST("/releases", h.CreateRelease)
	// Dispatches PUT /releases/client-config and PUT /releases/:id without Gin radix-tree param collision.
	rg.PUT("/releases/:id", h.PutReleaseOrClientConfig)
	rg.POST("/releases/:id/file", h.ReplaceReleaseFile)
	rg.POST("/releases/:id/activate", h.ActivateRelease)
	rg.DELETE("/releases/:id", h.DeleteRelease)
}

// RegisterPublicRoutes mounts unauthenticated public download & remote config routes under {api}/pub.
func (h *ReleaseHandler) RegisterPublicRoutes(rg *gin.RouterGroup) {
	rel := rg.Group("/releases")
	rel.GET("/dl/:id", h.DownloadRelease)
	rel.HEAD("/dl/:id", h.DownloadRelease)
	rel.GET("/dl/:id/:filename", h.DownloadRelease)
	rel.HEAD("/dl/:id/:filename", h.DownloadRelease)

	rel.GET("/latest/:platform", h.DownloadLatestPlatform)
	rel.HEAD("/latest/:platform", h.DownloadLatestPlatform)
	rel.GET("/latest/:platform/:filename", h.DownloadLatestPlatform)
	rel.HEAD("/latest/:platform/:filename", h.DownloadLatestPlatform)

	rel.GET("/config.json", h.ServeClientConfig)
	rel.GET("/panel.json", h.ServeClientConfig)
	rel.GET("/manifest.json", h.ServeManifest)
	rel.GET("/api/v1/check-update", h.CheckUpdate)
}

// =============================================================================
// Operator Console Admin Handlers
// =============================================================================

// ListReleases serves GET {api}{console}/releases.
func (h *ReleaseHandler) ListReleases(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	rows, err := h.services.Release.List(ctx, c.Query("platform"))
	if err != nil {
		writeErr(c, err)
		return
	}
	items := make([]service.AppReleaseDTO, 0, len(rows))
	for i := range rows {
		items = append(items, h.services.Release.ToDTO(ctx, origin, apiPrefix, &rows[i]))
	}

	clientCfg := h.services.Release.GetClientRemoteConfig(ctx, origin)
	genCfg, err := h.services.Release.BuildClientConfig(ctx, origin, apiPrefix)
	if err != nil {
		writeErr(c, err)
		return
	}

	pubBase := origin + apiPrefix + "/pub/releases"
	dlBase := h.services.Release.ResolveDownloadBase(ctx, origin)
	dlPubBase := dlBase + apiPrefix + "/pub/releases"
	if strings.HasSuffix(dlBase, apiPrefix+"/pub/releases") {
		dlPubBase = dlBase
	}

	resp.OK(c, gin.H{
		"items":            items,
		"client_config":    clientCfg,
		"generated_config": genCfg,
		"endpoints": gin.H{
			"config_json_url":       pubBase + "/config.json",
			"manifest_json_url":     pubBase + "/manifest.json",
			"check_update_base_url": pubBase,
			"latest_base_url":       dlPubBase + "/latest",
		},
		"storage_dir":      h.services.Release.StorageDir(),
		"max_upload_bytes": h.services.Release.MaxUploadBytes(),
	})
}

// CreateRelease serves POST {api}{console}/releases supporting BOTH multipart/form-data
// (streamed via MultipartReader without buffering to /tmp) AND application/json.
func (h *ReleaseHandler) CreateRelease(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	ct := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
	if strings.HasPrefix(ct, "multipart/") {
		h.createReleaseMultipart(c)
		return
	}
	h.createReleaseJSON(c)
}

func (h *ReleaseHandler) createReleaseMultipart(c *gin.Context) {
	ctx := c.Request.Context()
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Now().Add(releaseUploadReadDeadline))

	mr, err := c.Request.MultipartReader()
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid multipart upload request")
		return
	}

	fields := make(map[string]string)
	var staged *service.StagedUpload
	defer func() {
		if staged != nil {
			staged.Cleanup()
		}
	}()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if middleware.IsMaxBytesError(err) {
				resp.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size")
				return
			}
			resp.BadRequest(c, resp.CodeInvalidInput, "Failed to parse multipart stream")
			return
		}

		name := strings.TrimSpace(part.FormName())
		if name == "file" {
			if staged != nil {
				_ = part.Close()
				resp.BadRequest(c, resp.CodeInvalidInput, "Multiple file parts are not allowed")
				return
			}
			rawFilename := extractRawMultipartFilename(part.Header.Get("Content-Disposition"), part.FileName())
			sUpload, stageErr := h.services.Release.StageUpload(ctx, rawFilename, part)
			_ = part.Close()
			if stageErr != nil {
				writeErr(c, stageErr)
				return
			}
			staged = sUpload
			continue
		}

		rawVal, readErr := io.ReadAll(io.LimitReader(part, maxMultipartTextFieldBytes+1))
		_ = part.Close()
		if readErr != nil {
			if middleware.IsMaxBytesError(readErr) {
				resp.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size")
				return
			}
			resp.BadRequest(c, resp.CodeInvalidInput, "Failed to read multipart field")
			return
		}
		if len(rawVal) > maxMultipartTextFieldBytes {
			resp.BadRequest(c, resp.CodeInvalidInput, "Form field exceeds maximum allowed length")
			return
		}
		fields[name] = string(rawVal)
	}

	directDownload := true
	if raw, ok := fields["direct_download"]; ok && strings.TrimSpace(raw) != "" {
		if b, parsed := parseFormBool(raw); parsed {
			directDownload = b
		}
	}
	forceUpdate := false
	if raw, ok := fields["force_update"]; ok && strings.TrimSpace(raw) != "" {
		if b, parsed := parseFormBool(raw); parsed {
			forceUpdate = b
		}
	}
	active := false
	if raw, ok := fields["active"]; ok && strings.TrimSpace(raw) != "" {
		if b, parsed := parseFormBool(raw); parsed {
			active = b
		}
	}
	var fileSize int64
	if raw := strings.TrimSpace(fields["file_size"]); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			resp.BadRequest(c, resp.CodeInvalidInput, "Invalid file_size")
			return
		}
		fileSize = n
	}

	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	rel, err := h.services.Release.Create(ctx, service.CreateReleaseInput{
		Platform:       fields["platform"],
		Version:        fields["version"],
		Description:    fields["description"],
		ReleaseNotes:   fields["release_notes"],
		ForceUpdate:    forceUpdate,
		DirectDownload: directDownload,
		Active:         active,
		StorageMode:    fields["storage_mode"],
		FileName:       fields["file_name"],
		ExternalURL:    fields["external_url"],
		FileSize:       fileSize,
		SHA256:         fields["sha256"],
		ContentType:    fields["content_type"],
		Staged:         staged,
		Origin:         origin,
		APIPrefix:      apiPrefix,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, h.services.Release.ToDTO(ctx, origin, apiPrefix, rel))
}

func (h *ReleaseHandler) createReleaseJSON(c *gin.Context) {
	var body struct {
		Platform       string `json:"platform"`
		Version        string `json:"version"`
		Description    string `json:"description"`
		ReleaseNotes   string `json:"release_notes"`
		ForceUpdate    *bool  `json:"force_update"`
		DirectDownload *bool  `json:"direct_download"`
		Active         *bool  `json:"active"`
		StorageMode    string `json:"storage_mode"`
		FileName       string `json:"file_name"`
		ExternalURL    string `json:"external_url"`
		FileSize       int64  `json:"file_size"`
		SHA256         string `json:"sha256"`
		ContentType    string `json:"content_type"`
	}
	if !bindJSON(c, &body, "Invalid release payload") {
		return
	}

	directDownload := true
	if body.DirectDownload != nil {
		directDownload = *body.DirectDownload
	}
	forceUpdate := false
	if body.ForceUpdate != nil {
		forceUpdate = *body.ForceUpdate
	}
	active := false
	if body.Active != nil {
		active = *body.Active
	}
	storageMode := strings.TrimSpace(body.StorageMode)
	if storageMode == "" {
		storageMode = model.ReleaseStorageExternal
	}

	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	rel, err := h.services.Release.Create(ctx, service.CreateReleaseInput{
		Platform:       body.Platform,
		Version:        body.Version,
		Description:    body.Description,
		ReleaseNotes:   body.ReleaseNotes,
		ForceUpdate:    forceUpdate,
		DirectDownload: directDownload,
		Active:         active,
		StorageMode:    storageMode,
		FileName:       body.FileName,
		ExternalURL:    body.ExternalURL,
		FileSize:       body.FileSize,
		SHA256:         body.SHA256,
		ContentType:    body.ContentType,
		Origin:         origin,
		APIPrefix:      apiPrefix,
	})
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, h.services.Release.ToDTO(ctx, origin, apiPrefix, rel))
}

// PutReleaseOrClientConfig dispatches PUT {api}{console}/releases/client-config and PUT {api}{console}/releases/:id.
func (h *ReleaseHandler) PutReleaseOrClientConfig(c *gin.Context) {
	if strings.TrimSpace(c.Param("id")) == "client-config" {
		h.SaveClientRemoteConfig(c)
		return
	}
	h.UpdateRelease(c)
}

// UpdateRelease serves PUT {api}{console}/releases/:id.
func (h *ReleaseHandler) UpdateRelease(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var body service.UpdateReleaseInput
	if !bindJSON(c, &body, "Invalid release update payload") {
		return
	}
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")
	body.Origin = origin
	body.APIPrefix = apiPrefix

	rel, err := h.services.Release.Update(ctx, id, body)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, h.services.Release.ToDTO(ctx, origin, apiPrefix, rel))
}

// ReplaceReleaseFile serves POST {api}{console}/releases/:id/file using streaming MultipartReader.
func (h *ReleaseHandler) ReplaceReleaseFile(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := h.services.Release.GetByID(ctx, id); err != nil {
		writeErr(c, err)
		return
	}

	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Now().Add(releaseUploadReadDeadline))

	mr, err := c.Request.MultipartReader()
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Expected multipart/form-data file upload")
		return
	}

	var staged *service.StagedUpload
	defer func() {
		if staged != nil {
			staged.Cleanup()
		}
	}()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if middleware.IsMaxBytesError(err) {
				resp.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size")
				return
			}
			resp.BadRequest(c, resp.CodeInvalidInput, "Failed to parse multipart stream")
			return
		}
		if strings.TrimSpace(part.FormName()) == "file" {
			if staged != nil {
				_ = part.Close()
				resp.BadRequest(c, resp.CodeInvalidInput, "Multiple file parts are not allowed")
				return
			}
			rawFilename := extractRawMultipartFilename(part.Header.Get("Content-Disposition"), part.FileName())
			sUpload, stageErr := h.services.Release.StageUpload(ctx, rawFilename, part)
			_ = part.Close()
			if stageErr != nil {
				writeErr(c, stageErr)
				return
			}
			staged = sUpload
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(part, maxMultipartTextFieldBytes))
		_ = part.Close()
	}

	if staged == nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Missing 'file' part in multipart upload")
		return
	}

	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	rel, err := h.services.Release.ReplaceFile(ctx, id, staged, origin, apiPrefix)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, h.services.Release.ToDTO(ctx, origin, apiPrefix, rel))
}

// ActivateRelease serves POST {api}{console}/releases/:id/activate.
func (h *ReleaseHandler) ActivateRelease(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	rel, err := h.services.Release.Activate(ctx, id, origin, apiPrefix)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, h.services.Release.ToDTO(ctx, origin, apiPrefix, rel))
}

// DeleteRelease serves DELETE {api}{console}/releases/:id.
func (h *ReleaseHandler) DeleteRelease(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	if err := h.services.Release.Delete(ctx, id, origin, apiPrefix); err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{"deleted": true})
}

// SaveClientRemoteConfig serves PUT {api}{console}/releases/client-config.
func (h *ReleaseHandler) SaveClientRemoteConfig(c *gin.Context) {
	if _, ok := requireAdminActor(c); !ok {
		return
	}
	var body service.SaveClientRemoteConfigInput
	if !bindJSON(c, &body, "Invalid client remote config payload") {
		return
	}
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	savedCfg, err := h.services.Release.SaveClientRemoteConfig(ctx, body, origin, apiPrefix)
	if err != nil {
		writeErr(c, err)
		return
	}
	genCfg, err := h.services.Release.BuildClientConfig(ctx, origin, apiPrefix)
	if err != nil {
		writeErr(c, err)
		return
	}
	resp.OK(c, gin.H{
		"client_config":    savedCfg,
		"generated_config": genCfg,
	})
}

// =============================================================================
// Public Download, Remote Config, Manifest & Check-Update Handlers
// =============================================================================

// DownloadRelease serves GET/HEAD {api}/pub/releases/dl/:id and /dl/:id/:filename.
func (h *ReleaseHandler) DownloadRelease(c *gin.Context) {
	rawID := strings.TrimSpace(c.Param("id"))
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		h.responder.NeutralNotFound(c)
		return
	}
	if fn := c.Param("filename"); fn != "" && !isSafeURLFilename(fn) {
		h.responder.NeutralNotFound(c)
		return
	}

	rel, err := h.services.Release.GetByID(c.Request.Context(), id)
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	h.serveReleaseDownload(c, rel, false)
}

// DownloadLatestPlatform serves GET/HEAD {api}/pub/releases/latest/:platform and /latest/:platform/:filename.
func (h *ReleaseHandler) DownloadLatestPlatform(c *gin.Context) {
	if fn := c.Param("filename"); fn != "" && !isSafeURLFilename(fn) {
		h.responder.NeutralNotFound(c)
		return
	}
	platform, ok := service.NormalizeReleasePlatform(c.Param("platform"))
	if !ok {
		h.responder.NeutralNotFound(c)
		return
	}
	rel, err := h.services.Release.GetActiveByPlatform(c.Request.Context(), platform)
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	h.serveReleaseDownload(c, rel, true)
}

func (h *ReleaseHandler) serveReleaseDownload(c *gin.Context, rel *model.AppRelease, isLatestAlias bool) {
	ctx := c.Request.Context()
	if rel.StorageMode == model.ReleaseStorageExternal {
		target := strings.TrimSpace(rel.ExternalURL)
		if target == "" {
			h.responder.NeutralNotFound(c)
			return
		}
		if shouldCountDownload(c, "") {
			h.services.Release.IncrementDownloadCount(ctx, rel.ID)
		}
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusFound, target)
		return
	}

	f, fi, err := h.services.Release.OpenLocalFile(rel)
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	defer func() { _ = f.Close() }()

	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Now().Add(releaseDownloadWriteDeadline))

	safeName := strings.TrimSpace(rel.FileName)
	if safeName == "" || !isSafeURLFilename(safeName) {
		safeName = fmt.Sprintf("release-%s-%d.bin", rel.Platform, rel.ID)
	}
	contentType := strings.TrimSpace(rel.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": safeName})
	if disposition == "" {
		disposition = `attachment; filename="release.bin"`
	}

	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", disposition)
	etag := ""
	if sha := strings.ToLower(strings.TrimSpace(rel.SHA256)); sha != "" {
		etag = `"` + sha + `"`
		c.Header("ETag", etag)
	}
	if isLatestAlias {
		c.Header("Cache-Control", "no-cache")
	} else {
		c.Header("Cache-Control", "public, max-age=300")
	}

	if shouldCountDownload(c, etag) {
		h.services.Release.IncrementDownloadCount(ctx, rel.ID)
	}

	modTime := fi.ModTime().UTC()
	if rel.UpdatedAt > 0 {
		modTime = time.Unix(rel.UpdatedAt, 0).UTC()
	}
	http.ServeContent(c.Writer, c.Request, safeName, modTime, f)
}

// ServeClientConfig serves GET {api}/pub/releases/config.json and /panel.json.
func (h *ReleaseHandler) ServeClientConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	doc, err := h.services.Release.BuildClientConfig(ctx, origin, apiPrefix)
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	c.JSON(http.StatusOK, doc)
}

// ServeManifest serves GET {api}/pub/releases/manifest.json.
func (h *ReleaseHandler) ServeManifest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	doc, err := h.services.Release.BuildManifest(ctx, origin, apiPrefix)
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	c.JSON(http.StatusOK, doc)
}

// CheckUpdate serves GET {api}/pub/releases/api/v1/check-update (Mode B JSON schema).
func (h *ReleaseHandler) CheckUpdate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	origin := resolvePanelOrigin(ctx, h.services.Setting, c)
	apiPrefix := strings.TrimRight(h.cfg.Routes.APIPrefix, "/")

	res, err := h.services.Release.CheckUpdate(ctx, origin, apiPrefix, c.Query("version"), c.Query("platform"))
	if err != nil {
		h.responder.NeutralNotFound(c)
		return
	}
	c.JSON(http.StatusOK, res)
}

// =============================================================================
// Helpers
// =============================================================================

func extractRawMultipartFilename(contentDisposition, fallback string) string {
	if strings.TrimSpace(contentDisposition) != "" {
		if _, params, err := mime.ParseMediaType(contentDisposition); err == nil {
			if raw, ok := params["filename"]; ok && strings.TrimSpace(raw) != "" {
				return raw
			}
		}
	}
	return fallback
}

func parseFormBool(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func isSafeURLFilename(fn string) bool {
	if fn == "" || len(fn) > 255 {
		return false
	}
	if strings.Contains(fn, "..") || strings.ContainsAny(fn, `/\"`) || strings.ContainsAny(fn, "\r\n\x00") {
		return false
	}
	for _, r := range fn {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func shouldCountDownload(c *gin.Context, etag string) bool {
	if c == nil || c.Request == nil || c.Request.Method == http.MethodHead {
		return false
	}
	if etag != "" {
		if inm := strings.TrimSpace(c.GetHeader("If-None-Match")); inm != "" && (inm == etag || inm == "*") {
			return false
		}
	}
	rangeHdr := strings.TrimSpace(c.GetHeader("Range"))
	if rangeHdr != "" && !strings.HasPrefix(strings.ToLower(rangeHdr), "bytes=0-") {
		return false
	}
	return true
}
