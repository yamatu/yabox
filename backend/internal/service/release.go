package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

const (
	// MaxAppReleaseUploadBytes is the maximum allowed size for a locally uploaded release package (512 MiB).
	MaxAppReleaseUploadBytes int64 = 512 << 20
	// MinAppReleaseFileBytes is the minimum valid release package size (1 KiB).
	MinAppReleaseFileBytes int64 = 1024

	settingKeyClientPanelType       = "client_config_panel_type"
	settingKeyClientPanelsJSON      = "client_config_panels_json"
	settingKeyClientOnlineSupport   = "client_config_online_support_json"
	settingKeyClientDownloadBaseURL = "client_config_download_base_url"
	settingKeyClientExtraJSON       = "client_config_extra_json"
)

var (
	releasePlatformOrder = []string{
		model.ReleasePlatformWindows,
		model.ReleasePlatformAndroid,
		model.ReleasePlatformMacOS,
		model.ReleasePlatformLinux,
		model.ReleasePlatformIOS,
	}

	releasePlatformRank = map[string]int{
		model.ReleasePlatformWindows: 0,
		model.ReleasePlatformAndroid: 1,
		model.ReleasePlatformMacOS:   2,
		model.ReleasePlatformLinux:   3,
		model.ReleasePlatformIOS:     4,
	}

	// Longest extensions first so compound suffixes (.tar.gz, .msixbundle, .appxbundle) match cleanly.
	allowedReleaseExtensions = []string{
		".msixbundle",
		".appxbundle",
		".AppImage",
		".tar.gz",
		".msix",
		".appx",
		".exe",
		".apk",
		".zip",
		".dmg",
		".pkg",
		".deb",
		".rpm",
		".ipa",
	}

	reSHA256Hex     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reParsedVersion = regexp.MustCompile(`(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:[+\-\s]+(\d+)|\.(\d{4,}))?`)
)

// ReleaseService manages client application releases, streaming local package storage,
// dynamic remote client config.json / manifest.json generation, Mode B check-update,
// and legacy v2_settings synchronization.
type ReleaseService struct {
	db             *gorm.DB
	settings       *SettingService
	cfg            *config.Config
	releasesDir    string
	maxUploadBytes int64
}

// NewReleaseService constructs a ReleaseService.
func NewReleaseService(db *gorm.DB, settings *SettingService, cfg *config.Config) *ReleaseService {
	if cfg == nil {
		cfg = config.Default()
	}
	return &ReleaseService{
		db:             db,
		settings:       settings,
		cfg:            cfg,
		releasesDir:    cfg.ResolveReleasesDir(),
		maxUploadBytes: MaxAppReleaseUploadBytes,
	}
}

// StorageDir returns the configured persistent directory for locally stored release packages.
func (s *ReleaseService) StorageDir() string {
	return s.releasesDir
}

// MaxUploadBytes returns the maximum allowed upload size in bytes.
func (s *ReleaseService) MaxUploadBytes() int64 {
	return s.maxUploadBytes
}

// StagedUpload holds a validated, streamed temporary package inside releases_dir/.tmp-*
// awaiting atomic promotion on DB commit.
type StagedUpload struct {
	TmpPath     string
	FileName    string
	Ext         string
	FileSize    int64
	SHA256      string
	ContentType string
	promoted    bool
}

// Cleanup removes the temporary file if it has not been promoted.
func (u *StagedUpload) Cleanup() {
	if u == nil || u.promoted || u.TmpPath == "" {
		return
	}
	_ = os.Remove(u.TmpPath)
	u.TmpPath = ""
}

// AppReleaseDTO is the admin wire representation matching Console AppReleaseItem.
type AppReleaseDTO struct {
	ID                int64  `json:"id"`
	Platform          string `json:"platform"`
	Version           string `json:"version"`
	Description       string `json:"description"`
	ReleaseNotes      string `json:"release_notes"`
	ForceUpdate       bool   `json:"force_update"`
	DirectDownload    bool   `json:"direct_download"`
	Active            bool   `json:"active"`
	StorageMode       string `json:"storage_mode"`
	FileName          string `json:"file_name"`
	ExternalURL       string `json:"external_url"`
	FileSize          int64  `json:"file_size"`
	SHA256            string `json:"sha256"`
	ContentType       string `json:"content_type"`
	DownloadCount     int64  `json:"download_count"`
	FileExists        bool   `json:"file_exists"`
	DownloadURL       string `json:"download_url"`
	StableDownloadURL string `json:"stable_download_url"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
}

// ClientPanelEntry represents an item in config.json panels.<provider>[].
type ClientPanelEntry struct {
	URL         string `json:"url"`
	Description string `json:"description"`
}

// ClientOnlineSupportEntry represents an item in config.json onlineSupport[].
// All 4 keys (url, description, apiBaseUrl, wsBaseUrl) are required by Xboard-Mihomo's ConfigValidator.
type ClientOnlineSupportEntry struct {
	URL         string `json:"url"`
	Description string `json:"description"`
	APIBaseURL  string `json:"apiBaseUrl"`
	WSBaseURL   string `json:"wsBaseUrl"`
}

// ClientRemoteConfigSettings represents the editable remote client config settings.
type ClientRemoteConfigSettings struct {
	PanelType       string                        `json:"panel_type"`
	Panels          map[string][]ClientPanelEntry `json:"panels"`
	OnlineSupport   []ClientOnlineSupportEntry    `json:"online_support"`
	DownloadBaseURL string                        `json:"download_base_url"`
	ExtraJSON       string                        `json:"extra_json"`
}

// SaveClientRemoteConfigInput is the update payload for PUT {api}{console}/releases/client-config.
type SaveClientRemoteConfigInput struct {
	PanelType       string                        `json:"panel_type"`
	Panels          map[string][]ClientPanelEntry `json:"panels"`
	OnlineSupport   []ClientOnlineSupportEntry    `json:"online_support"`
	DownloadBaseURL string                        `json:"download_base_url"`
	ExtraJSON       string                        `json:"extra_json"`
}

// CreateReleaseInput holds parameters for creating a local or external release.
type CreateReleaseInput struct {
	Platform       string
	Version        string
	Description    string
	ReleaseNotes   string
	ForceUpdate    bool
	DirectDownload bool
	Active         bool
	StorageMode    string
	FileName       string
	ExternalURL    string
	FileSize       int64
	SHA256         string
	ContentType    string
	Staged         *StagedUpload
	Origin         string
	APIPrefix      string
}

// UpdateReleaseInput holds partial or full metadata updates for PUT {api}{console}/releases/:id.
type UpdateReleaseInput struct {
	Platform       *string `json:"platform"`
	Version        *string `json:"version"`
	Description    *string `json:"description"`
	ReleaseNotes   *string `json:"release_notes"`
	ForceUpdate    *bool   `json:"force_update"`
	DirectDownload *bool   `json:"direct_download"`
	Active         *bool   `json:"active"`
	StorageMode    *string `json:"storage_mode"`
	FileName       *string `json:"file_name"`
	ExternalURL    *string `json:"external_url"`
	FileSize       *int64  `json:"file_size"`
	SHA256         *string `json:"sha256"`
	ContentType    *string `json:"content_type"`
	Origin         string  `json:"-"`
	APIPrefix      string  `json:"-"`
}

// CheckUpdateResponse matches Xboard-Mihomo Mode B /api/v1/check-update JSON schema verbatim.
type CheckUpdateResponse struct {
	UpdateAvailable bool   `json:"update_available"`
	LatestVersion   string `json:"latest_version"`
	DownloadURL     string `json:"download_url"`
	SHA256          string `json:"sha256"`
	ReleaseNotes    string `json:"release_notes"`
	ForceUpdate     bool   `json:"force_update"`
}

// =============================================================================
// Streaming Upload & File Storage Containment
// =============================================================================

func (s *ReleaseService) ensureStorageDir() error {
	if strings.TrimSpace(s.releasesDir) == "" {
		return ErrInvalidInput("Release storage directory is not configured")
	}
	if err := os.MkdirAll(s.releasesDir, 0o755); err != nil {
		return fmt.Errorf("create releases directory: %w", err)
	}
	return nil
}

// StageUpload streams a release package directly from r into releases_dir/.tmp-* while
// tee-hashing SHA-256 and validating extension, path safety, min/max size, and magic bytes.
// Never buffers into memory or writes to /tmp.
func (s *ReleaseService) StageUpload(ctx context.Context, originalFilename string, r io.Reader) (*StagedUpload, error) {
	if r == nil {
		return nil, ErrInvalidInput("Uploaded file stream is missing")
	}
	cleanName, ext, err := sanitizeAndValidateUploadFilename(originalFilename)
	if err != nil {
		return nil, err
	}
	if err := s.ensureStorageDir(); err != nil {
		return nil, err
	}

	tmpFile, err := os.CreateTemp(s.releasesDir, ".tmp-*")
	if err != nil {
		return nil, fmt.Errorf("create release temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	closed := false
	cleanup := true
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(r, s.maxUploadBytes+1)
	buf := make([]byte, 64*1024)
	var header [16]byte
	headerLen := 0
	var total int64

	for {
		if err := ctx.Err(); err != nil {
			return nil, ErrInvalidInput("Upload cancelled")
		}
		n, readErr := limited.Read(buf)
		if n > 0 {
			if headerLen < len(header) {
				copied := copy(header[headerLen:], buf[:n])
				headerLen += copied
			}
			total += int64(n)
			if total > s.maxUploadBytes {
				return nil, newAppError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Uploaded package exceeds maximum allowed size")
			}
			if _, err := tmpFile.Write(buf[:n]); err != nil {
				return nil, fmt.Errorf("write release temp file: %w", err)
			}
			_, _ = hasher.Write(buf[:n])
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if middleware.IsMaxBytesError(readErr) {
				return nil, newAppError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Uploaded package exceeds maximum allowed size")
			}
			return nil, ErrInvalidInput("Failed to read uploaded file stream")
		}
	}

	if err := tmpFile.Close(); err != nil {
		closed = true
		return nil, fmt.Errorf("close release temp file: %w", err)
	}
	closed = true

	if total < MinAppReleaseFileBytes {
		return nil, ErrInvalidInput(fmt.Sprintf("Release package is too small (minimum %d bytes)", MinAppReleaseFileBytes))
	}
	if err := validatePackageMagicBytes(ext, header[:headerLen]); err != nil {
		return nil, err
	}

	cleanup = false
	return &StagedUpload{
		TmpPath:     tmpPath,
		FileName:    cleanName,
		Ext:         ext,
		FileSize:    total,
		SHA256:      hex.EncodeToString(hasher.Sum(nil)),
		ContentType: contentTypeForExt(ext),
	}, nil
}

func (s *ReleaseService) promoteStagedUpload(staged *StagedUpload) (string, error) {
	if staged == nil || staged.TmpPath == "" {
		return "", ErrInvalidInput("No staged release package to promote")
	}
	randHex, err := crypto.RandomHex(16)
	if err != nil {
		return "", fmt.Errorf("generate stored release filename: %w", err)
	}
	storedName := "rel_" + randHex + staged.Ext
	targetPath, err := s.resolveContainedPath(storedName)
	if err != nil {
		return "", err
	}
	_ = os.Chmod(staged.TmpPath, 0o644)
	if err := os.Rename(staged.TmpPath, targetPath); err != nil {
		return "", fmt.Errorf("finalize release package: %w", err)
	}
	staged.promoted = true
	staged.TmpPath = ""
	return storedName, nil
}

func (s *ReleaseService) removeStoredFile(storedName string) {
	if strings.TrimSpace(storedName) == "" {
		return
	}
	fullPath, err := s.resolveContainedPath(storedName)
	if err != nil {
		return
	}
	_ = os.Remove(fullPath)
}

// resolveContainedPath enforces strict path containment inside releases_dir.
func (s *ReleaseService) resolveContainedPath(storedName string) (string, error) {
	name := strings.TrimSpace(storedName)
	if name == "" ||
		strings.Contains(name, "..") ||
		strings.ContainsAny(name, `/\`) ||
		strings.ContainsRune(name, 0) ||
		filepath.Base(name) != name {
		return "", ErrInvalidInput("Invalid stored package path")
	}
	absBase, err := filepath.Abs(s.releasesDir)
	if err != nil {
		return "", fmt.Errorf("resolve releases dir: %w", err)
	}
	absTarget, err := filepath.Abs(filepath.Join(absBase, name))
	if err != nil {
		return "", fmt.Errorf("resolve stored package path: %w", err)
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", ErrInvalidInput("Stored package path escapes releases directory")
	}
	return absTarget, nil
}

// FileExists reports whether the release's underlying package is available.
func (s *ReleaseService) FileExists(rel *model.AppRelease) bool {
	if rel == nil {
		return false
	}
	if rel.StorageMode == model.ReleaseStorageExternal {
		return strings.TrimSpace(rel.ExternalURL) != ""
	}
	if strings.TrimSpace(rel.StoredPath) == "" {
		return false
	}
	fullPath, err := s.resolveContainedPath(rel.StoredPath)
	if err != nil {
		return false
	}
	fi, err := os.Lstat(fullPath)
	if err != nil {
		return false
	}
	return fi.Mode().IsRegular()
}

// OpenLocalFile safely opens a locally stored release package after verifying containment and regular-file type.
func (s *ReleaseService) OpenLocalFile(rel *model.AppRelease) (*os.File, os.FileInfo, error) {
	if rel == nil || rel.StorageMode != model.ReleaseStorageLocal || strings.TrimSpace(rel.StoredPath) == "" {
		return nil, nil, ErrNotFound("Release file not found")
	}
	fullPath, err := s.resolveContainedPath(rel.StoredPath)
	if err != nil {
		return nil, nil, ErrNotFound("Release file not found")
	}
	lfi, err := os.Lstat(fullPath)
	if err != nil || !lfi.Mode().IsRegular() {
		return nil, nil, ErrNotFound("Release file not found")
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, nil, ErrNotFound("Release file not found")
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, ErrNotFound("Release file not found")
	}
	return f, fi, nil
}

// =============================================================================
// CRUD, Activation & Legacy v2_settings Synchronization
// =============================================================================

// List returns all releases ordered by platform, active DESC, id DESC.
func (s *ReleaseService) List(ctx context.Context, platformFilter string) ([]model.AppRelease, error) {
	q := s.db.WithContext(ctx).Model(&model.AppRelease{})
	if pf := strings.TrimSpace(platformFilter); pf != "" {
		norm, ok := NormalizeReleasePlatform(pf)
		if !ok {
			return nil, ErrInvalidInput("Unsupported platform: " + pf)
		}
		q = q.Where("platform = ?", norm)
	}
	var rows []model.AppRelease
	if err := q.Order("active DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	sortReleasesPredictably(rows)
	return rows, nil
}

// ListActive returns all currently active releases ordered predictably (windows, android, macos, linux, ios).
func (s *ReleaseService) ListActive(ctx context.Context) ([]model.AppRelease, error) {
	var rows []model.AppRelease
	if err := s.db.WithContext(ctx).
		Where("active = ?", true).
		Order("id DESC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	sortReleasesPredictably(rows)
	return rows, nil
}

// GetByID fetches a single release by ID.
func (s *ReleaseService) GetByID(ctx context.Context, id int64) (*model.AppRelease, error) {
	if id <= 0 {
		return nil, ErrNotFound("Release not found")
	}
	var row model.AppRelease
	if err := s.db.WithContext(ctx).First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Release not found")
		}
		return nil, err
	}
	return &row, nil
}

// GetActiveByPlatform returns the active release for a canonical platform.
func (s *ReleaseService) GetActiveByPlatform(ctx context.Context, platform string) (*model.AppRelease, error) {
	norm, ok := NormalizeReleasePlatform(platform)
	if !ok {
		return nil, ErrNotFound("Release not found")
	}
	var row model.AppRelease
	if err := s.db.WithContext(ctx).
		Where("platform = ? AND active = ?", norm, true).
		Order("id DESC").
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Release not found")
		}
		return nil, err
	}
	return &row, nil
}

// Create inserts a new local or external release and synchronizes active state + legacy settings.
func (s *ReleaseService) Create(ctx context.Context, in CreateReleaseInput) (*model.AppRelease, error) {
	platform, ok := NormalizeReleasePlatform(in.Platform)
	if !ok {
		return nil, ErrInvalidInput("Platform must be one of: windows, android, macos, linux, ios")
	}
	version := strings.TrimSpace(in.Version)
	if version == "" || len(version) > 64 || strings.ContainsAny(version, "\r\n\x00") {
		return nil, ErrInvalidInput("Version is required and must be at most 64 characters")
	}
	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		desc = DefaultPlatformDescription(platform)
	}
	if len(desc) > 255 {
		desc = desc[:255]
	}

	mode := strings.ToLower(strings.TrimSpace(in.StorageMode))
	if mode == "" {
		if in.Staged != nil {
			mode = model.ReleaseStorageLocal
		} else if strings.TrimSpace(in.ExternalURL) != "" {
			mode = model.ReleaseStorageExternal
		} else {
			mode = model.ReleaseStorageLocal
		}
	}
	if mode != model.ReleaseStorageLocal && mode != model.ReleaseStorageExternal {
		return nil, ErrInvalidInput("storage_mode must be 'local' or 'external'")
	}

	rel := &model.AppRelease{
		Platform:       platform,
		Version:        version,
		Description:    desc,
		ReleaseNotes:   strings.TrimSpace(in.ReleaseNotes),
		ForceUpdate:    in.ForceUpdate,
		DirectDownload: in.DirectDownload,
		Active:         in.Active,
		StorageMode:    mode,
	}

	var promotedStoredPath string
	if mode == model.ReleaseStorageLocal {
		if in.Staged == nil {
			return nil, ErrInvalidInput("Local release requires an uploaded package file")
		}
		storedName, err := s.promoteStagedUpload(in.Staged)
		if err != nil {
			return nil, err
		}
		promotedStoredPath = storedName
		rel.FileName = in.Staged.FileName
		rel.StoredPath = storedName
		rel.ExternalURL = ""
		rel.FileSize = in.Staged.FileSize
		rel.SHA256 = in.Staged.SHA256
		rel.ContentType = in.Staged.ContentType
	} else {
		extURL, err := validateExternalReleaseURL(in.ExternalURL)
		if err != nil {
			return nil, err
		}
		normSHA, err := normalizeOptionalSHA256(in.SHA256)
		if err != nil {
			return nil, err
		}
		if in.FileSize < 0 {
			return nil, ErrInvalidInput("file_size must be non-negative")
		}
		fileName := strings.TrimSpace(in.FileName)
		if fileName == "" {
			fileName = inferFileNameFromURL(extURL, platform, version)
		} else if err := validateDisplayFileName(fileName); err != nil {
			return nil, err
		}
		ct := strings.TrimSpace(in.ContentType)
		if ct == "" {
			if ext, ok := extractAllowedExtension(fileName); ok {
				ct = contentTypeForExt(ext)
			} else {
				ct = "application/octet-stream"
			}
		}
		rel.ExternalURL = extURL
		rel.FileName = fileName
		rel.StoredPath = ""
		rel.FileSize = in.FileSize
		rel.SHA256 = normSHA
		rel.ContentType = ct
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if rel.Active {
			if err := tx.Model(&model.AppRelease{}).
				Where("platform = ? AND active = ?", rel.Platform, true).
				Update("active", false).Error; err != nil {
				return err
			}
		}
		return tx.Create(rel).Error
	})
	if err != nil {
		if promotedStoredPath != "" {
			s.removeStoredFile(promotedStoredPath)
		}
		return nil, err
	}

	if rel.Active {
		_ = s.syncLegacyPlatformSettings(ctx, in.Origin, in.APIPrefix, rel.Platform)
	}
	return rel, nil
}

// Update modifies metadata for an existing release and synchronizes active status + legacy settings.
func (s *ReleaseService) Update(ctx context.Context, id int64, in UpdateReleaseInput) (*model.AppRelease, error) {
	existing, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	oldPlatform := existing.Platform
	oldStoredPath := existing.StoredPath
	oldMode := existing.StorageMode
	wasActive := existing.Active

	updated := *existing

	if in.Platform != nil {
		norm, ok := NormalizeReleasePlatform(*in.Platform)
		if !ok {
			return nil, ErrInvalidInput("Platform must be one of: windows, android, macos, linux, ios")
		}
		updated.Platform = norm
	}
	if in.Version != nil {
		v := strings.TrimSpace(*in.Version)
		if v == "" || len(v) > 64 || strings.ContainsAny(v, "\r\n\x00") {
			return nil, ErrInvalidInput("Version is required and must be at most 64 characters")
		}
		updated.Version = v
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if d == "" {
			d = DefaultPlatformDescription(updated.Platform)
		}
		if len(d) > 255 {
			d = d[:255]
		}
		updated.Description = d
	}
	if in.ReleaseNotes != nil {
		updated.ReleaseNotes = strings.TrimSpace(*in.ReleaseNotes)
	}
	if in.ForceUpdate != nil {
		updated.ForceUpdate = *in.ForceUpdate
	}
	if in.DirectDownload != nil {
		updated.DirectDownload = *in.DirectDownload
	}
	if in.Active != nil {
		updated.Active = *in.Active
	}
	if in.StorageMode != nil {
		m := strings.ToLower(strings.TrimSpace(*in.StorageMode))
		if m != model.ReleaseStorageLocal && m != model.ReleaseStorageExternal {
			return nil, ErrInvalidInput("storage_mode must be 'local' or 'external'")
		}
		updated.StorageMode = m
	}

	if updated.StorageMode == model.ReleaseStorageLocal {
		if strings.TrimSpace(updated.StoredPath) == "" {
			return nil, ErrInvalidInput("Local storage mode requires an uploaded package file")
		}
		updated.ExternalURL = ""
		if in.FileName != nil {
			cleanName, ext, err := sanitizeAndValidateUploadFilename(*in.FileName)
			if err != nil {
				return nil, err
			}
			updated.FileName = cleanName
			updated.ContentType = contentTypeForExt(ext)
		}
	} else {
		if in.ExternalURL != nil {
			extURL, err := validateExternalReleaseURL(*in.ExternalURL)
			if err != nil {
				return nil, err
			}
			updated.ExternalURL = extURL
		} else {
			if _, err := validateExternalReleaseURL(updated.ExternalURL); err != nil {
				return nil, err
			}
		}
		updated.StoredPath = ""
		if in.FileName != nil {
			fn := strings.TrimSpace(*in.FileName)
			if fn != "" {
				if err := validateDisplayFileName(fn); err != nil {
					return nil, err
				}
				updated.FileName = fn
			} else {
				updated.FileName = inferFileNameFromURL(updated.ExternalURL, updated.Platform, updated.Version)
			}
		} else if updated.FileName == "" {
			updated.FileName = inferFileNameFromURL(updated.ExternalURL, updated.Platform, updated.Version)
		}
		if in.FileSize != nil {
			if *in.FileSize < 0 {
				return nil, ErrInvalidInput("file_size must be non-negative")
			}
			updated.FileSize = *in.FileSize
		}
		if in.SHA256 != nil {
			normSHA, err := normalizeOptionalSHA256(*in.SHA256)
			if err != nil {
				return nil, err
			}
			updated.SHA256 = normSHA
		}
		if in.ContentType != nil {
			updated.ContentType = strings.TrimSpace(*in.ContentType)
		}
		if updated.ContentType == "" {
			if ext, ok := extractAllowedExtension(updated.FileName); ok {
				updated.ContentType = contentTypeForExt(ext)
			} else {
				updated.ContentType = "application/octet-stream"
			}
		}
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if updated.Active {
			if err := tx.Model(&model.AppRelease{}).
				Where("platform = ? AND id <> ? AND active = ?", updated.Platform, updated.ID, true).
				Update("active", false).Error; err != nil {
				return err
			}
		}
		return tx.Save(&updated).Error
	})
	if err != nil {
		return nil, err
	}

	// Clean up replaced local binary if switched from local -> external.
	if oldMode == model.ReleaseStorageLocal && updated.StorageMode == model.ReleaseStorageExternal && oldStoredPath != "" {
		s.removeStoredFile(oldStoredPath)
	}

	// Sync legacy v2_settings whenever active state or an active release's metadata changed.
	if wasActive || updated.Active {
		_ = s.syncLegacyPlatformSettings(ctx, in.Origin, in.APIPrefix, updated.Platform)
		if oldPlatform != updated.Platform {
			_ = s.syncLegacyPlatformSettings(ctx, in.Origin, in.APIPrefix, oldPlatform)
		}
	}
	return &updated, nil
}

// ReplaceFile swaps the stored binary for an existing release atomically and removes the old binary.
func (s *ReleaseService) ReplaceFile(ctx context.Context, id int64, staged *StagedUpload, origin, apiPrefix string) (*model.AppRelease, error) {
	if staged == nil {
		return nil, ErrInvalidInput("Replacement package file is required")
	}
	existing, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	oldStoredPath := existing.StoredPath

	newStoredPath, err := s.promoteStagedUpload(staged)
	if err != nil {
		return nil, err
	}

	existing.StorageMode = model.ReleaseStorageLocal
	existing.FileName = staged.FileName
	existing.StoredPath = newStoredPath
	existing.ExternalURL = ""
	existing.FileSize = staged.FileSize
	existing.SHA256 = staged.SHA256
	existing.ContentType = staged.ContentType

	if err := s.db.WithContext(ctx).Save(existing).Error; err != nil {
		s.removeStoredFile(newStoredPath)
		return nil, err
	}

	if oldStoredPath != "" && oldStoredPath != newStoredPath {
		s.removeStoredFile(oldStoredPath)
	}
	if existing.Active {
		_ = s.syncLegacyPlatformSettings(ctx, origin, apiPrefix, existing.Platform)
	}
	return existing, nil
}

// Activate sets Active=true on the target release and Active=false on all other releases
// for the same platform inside a transaction, then auto-syncs legacy v2_settings.
func (s *ReleaseService) Activate(ctx context.Context, id int64, origin, apiPrefix string) (*model.AppRelease, error) {
	var target model.AppRelease
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&target, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("Release not found")
			}
			return err
		}
		if err := tx.Model(&model.AppRelease{}).
			Where("platform = ? AND id <> ? AND active = ?", target.Platform, target.ID, true).
			Update("active", false).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.AppRelease{}).
			Where("id = ?", target.ID).
			Update("active", true).Error; err != nil {
			return err
		}
		target.Active = true
		return nil
	})
	if err != nil {
		return nil, err
	}

	_ = s.syncLegacyPlatformSettings(ctx, origin, apiPrefix, target.Platform)
	return &target, nil
}

// Delete removes a release from the database, deletes its stored binary if local,
// and synchronizes legacy v2_settings if it was active.
func (s *ReleaseService) Delete(ctx context.Context, id int64, origin, apiPrefix string) error {
	existing, err := s.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Delete(&model.AppRelease{}, existing.ID).Error; err != nil {
		return err
	}
	if existing.StorageMode == model.ReleaseStorageLocal && existing.StoredPath != "" {
		s.removeStoredFile(existing.StoredPath)
	}
	if existing.Active {
		_ = s.syncLegacyPlatformSettings(ctx, origin, apiPrefix, existing.Platform)
	}
	return nil
}

// IncrementDownloadCount atomically increments download_count for a release.
func (s *ReleaseService) IncrementDownloadCount(ctx context.Context, id int64) {
	if id <= 0 || s.db == nil {
		return
	}
	_ = s.db.WithContext(ctx).Model(&model.AppRelease{}).
		Where("id = ?", id).
		UpdateColumn("download_count", gorm.Expr("download_count + 1")).Error
}

func (s *ReleaseService) syncLegacyPlatformSettings(ctx context.Context, origin, apiPrefix, platform string) error {
	if s.settings == nil {
		return nil
	}
	var verKey, urlKey string
	switch platform {
	case model.ReleasePlatformWindows:
		verKey, urlKey = "windows_version", "windows_download_url"
	case model.ReleasePlatformAndroid:
		verKey, urlKey = "android_version", "android_download_url"
	case model.ReleasePlatformMacOS:
		verKey, urlKey = "macos_version", "macos_download_url"
	default:
		return nil
	}

	activeRel, err := s.GetActiveByPlatform(ctx, platform)
	if err != nil {
		return s.settings.SaveBatch(ctx, map[string]any{
			verKey: "",
			urlKey: "",
		})
	}
	return s.settings.SaveBatch(ctx, map[string]any{
		verKey: activeRel.Version,
		urlKey: s.BuildDownloadURL(ctx, origin, apiPrefix, activeRel),
	})
}

// =============================================================================
// DTO & URL Builders
// =============================================================================

// ResolveDownloadBase returns the base origin for release download links:
// explicit client_config_download_base_url if set, else the resolved panel origin.
func (s *ReleaseService) ResolveDownloadBase(ctx context.Context, origin string) string {
	if s.settings != nil {
		if custom := strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, settingKeyClientDownloadBaseURL, "")), "/"); custom != "" {
			return custom
		}
	}
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	if base == "" && s.settings != nil {
		base = strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, "app_url", "")), "/")
		if base != "" && s.settings.GetBool(ctx, "force_https", false) {
			base = strings.TrimRight(UpgradeURLToHTTPS(base), "/")
		}
	}
	return base
}

func normalizeAPIPrefix(apiPrefix string, cfg *config.Config) string {
	p := strings.TrimRight(strings.TrimSpace(apiPrefix), "/")
	if p == "" && cfg != nil {
		p = strings.TrimRight(strings.TrimSpace(cfg.Routes.APIPrefix), "/")
	}
	if p == "" {
		p = "/gw"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

// BuildDownloadURL constructs the direct download URL for a release.
// Local releases end with the safe filename (e.g. .../pub/releases/dl/{id}/{fileName}).
func (s *ReleaseService) BuildDownloadURL(ctx context.Context, origin, apiPrefix string, rel *model.AppRelease) string {
	if rel == nil {
		return ""
	}
	if rel.StorageMode == model.ReleaseStorageExternal && strings.TrimSpace(rel.ExternalURL) != "" {
		return strings.TrimSpace(rel.ExternalURL)
	}
	base := s.ResolveDownloadBase(ctx, origin)
	prefix := normalizeAPIPrefix(apiPrefix, s.cfg)
	fileName := strings.TrimSpace(rel.FileName)
	if fileName == "" {
		fileName = fmt.Sprintf("release-%s-%d", rel.Platform, rel.ID)
	}
	relPath := fmt.Sprintf("%s/pub/releases/dl/%d/%s", prefix, rel.ID, url.PathEscape(fileName))
	if base == "" {
		return relPath
	}
	if strings.HasSuffix(base, prefix+"/pub/releases") {
		return fmt.Sprintf("%s/dl/%d/%s", base, rel.ID, url.PathEscape(fileName))
	}
	return base + relPath
}

// BuildStableDownloadURL constructs the stable per-platform download URL (.../pub/releases/latest/{platform}).
func (s *ReleaseService) BuildStableDownloadURL(ctx context.Context, origin, apiPrefix, platform string) string {
	base := s.ResolveDownloadBase(ctx, origin)
	prefix := normalizeAPIPrefix(apiPrefix, s.cfg)
	relPath := fmt.Sprintf("%s/pub/releases/latest/%s", prefix, platform)
	if base == "" {
		return relPath
	}
	if strings.HasSuffix(base, prefix+"/pub/releases") {
		return fmt.Sprintf("%s/latest/%s", base, platform)
	}
	return base + relPath
}

// ToDTO converts an AppRelease model into the Admin Console AppReleaseItem wire format.
func (s *ReleaseService) ToDTO(ctx context.Context, origin, apiPrefix string, rel *model.AppRelease) AppReleaseDTO {
	if rel == nil {
		return AppReleaseDTO{}
	}
	return AppReleaseDTO{
		ID:                rel.ID,
		Platform:          rel.Platform,
		Version:           rel.Version,
		Description:       effectiveDescription(rel.Description, rel.Platform),
		ReleaseNotes:      rel.ReleaseNotes,
		ForceUpdate:       rel.ForceUpdate,
		DirectDownload:    rel.DirectDownload,
		Active:            rel.Active,
		StorageMode:       rel.StorageMode,
		FileName:          rel.FileName,
		ExternalURL:       rel.ExternalURL,
		FileSize:          rel.FileSize,
		SHA256:            strings.ToLower(rel.SHA256),
		ContentType:       rel.ContentType,
		DownloadCount:     rel.DownloadCount,
		FileExists:        s.FileExists(rel),
		DownloadURL:       s.BuildDownloadURL(ctx, origin, apiPrefix, rel),
		StableDownloadURL: s.BuildStableDownloadURL(ctx, origin, apiPrefix, rel.Platform),
		CreatedAt:         rel.CreatedAt,
		UpdatedAt:         rel.UpdatedAt,
	}
}

// =============================================================================
// Remote Client Config Settings & Generators (config.json, manifest.json, check-update)
// =============================================================================

// GetClientRemoteConfig loads remote client config settings from v2_settings with dynamic defaults.
func (s *ReleaseService) GetClientRemoteConfig(ctx context.Context, panelOrigin string) ClientRemoteConfigSettings {
	origin := strings.TrimRight(strings.TrimSpace(panelOrigin), "/")
	if origin == "" && s.settings != nil {
		origin = strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, "app_url", "")), "/")
		if origin != "" && s.settings.GetBool(ctx, "force_https", false) {
			origin = strings.TrimRight(UpgradeURLToHTTPS(origin), "/")
		}
	}

	panelType := "xboard"
	if s.settings != nil {
		if v := strings.TrimSpace(s.settings.GetString(ctx, settingKeyClientPanelType, "")); v != "" {
			panelType = v
		}
	}

	var panels map[string][]ClientPanelEntry
	hasCustomPanels := false
	if s.settings != nil {
		if raw, ok := s.settings.GetRaw(ctx, settingKeyClientPanelsJSON); ok && raw != nil {
			if str, isStr := raw.(string); !isStr || strings.TrimSpace(str) != "" {
				var decoded map[string][]ClientPanelEntry
				if s.settings.GetJSON(ctx, settingKeyClientPanelsJSON, &decoded) && decoded != nil {
					panels = decoded
					hasCustomPanels = true
				}
			}
		}
	}
	if !hasCustomPanels {
		panels = map[string][]ClientPanelEntry{
			"mihomo": {
				{
					URL:         origin,
					Description: "主面板",
				},
			},
		}
	}

	var onlineSupport []ClientOnlineSupportEntry
	hasCustomSupport := false
	if s.settings != nil {
		if raw, ok := s.settings.GetRaw(ctx, settingKeyClientOnlineSupport); ok && raw != nil {
			if str, isStr := raw.(string); !isStr || strings.TrimSpace(str) != "" {
				var decoded []ClientOnlineSupportEntry
				if s.settings.GetJSON(ctx, settingKeyClientOnlineSupport, &decoded) && decoded != nil {
					onlineSupport = normalizeOnlineSupportList(decoded)
					hasCustomSupport = true
				}
			}
		}
	}
	if !hasCustomSupport {
		onlineSupport = []ClientOnlineSupportEntry{
			{
				URL:         origin,
				Description: "在线客服",
				APIBaseURL:  origin,
				WSBaseURL:   httpOriginToWSOrigin(origin),
			},
		}
	}

	downloadBase := ""
	extraJSON := ""
	if s.settings != nil {
		downloadBase = strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, settingKeyClientDownloadBaseURL, "")), "/")
		if raw, ok := s.settings.GetRaw(ctx, settingKeyClientExtraJSON); ok && raw != nil {
			if str, isStr := raw.(string); isStr {
				extraJSON = strings.TrimSpace(str)
			} else if encoded, err := json.Marshal(raw); err == nil {
				extraJSON = string(encoded)
			}
		}
	}

	return ClientRemoteConfigSettings{
		PanelType:       panelType,
		Panels:          panels,
		OnlineSupport:   onlineSupport,
		DownloadBaseURL: downloadBase,
		ExtraJSON:       extraJSON,
	}
}

// SaveClientRemoteConfig validates and persists remote client config settings into v2_settings.
func (s *ReleaseService) SaveClientRemoteConfig(ctx context.Context, in SaveClientRemoteConfigInput, origin, apiPrefix string) (ClientRemoteConfigSettings, error) {
	panelType := strings.TrimSpace(in.PanelType)
	if panelType == "" {
		panelType = "xboard"
	}
	if len(panelType) > 64 || strings.ContainsAny(panelType, "\r\n\x00") {
		return ClientRemoteConfigSettings{}, ErrInvalidInput("Invalid panel_type")
	}

	downloadBase := strings.TrimRight(strings.TrimSpace(in.DownloadBaseURL), "/")
	if downloadBase != "" {
		if _, err := validateExternalReleaseURL(downloadBase); err != nil {
			return ClientRemoteConfigSettings{}, ErrInvalidInput("download_base_url must be a valid http:// or https:// URL")
		}
	}

	extraJSON := strings.TrimSpace(in.ExtraJSON)
	if extraJSON != "" {
		var extraObj map[string]any
		if err := json.Unmarshal([]byte(extraJSON), &extraObj); err != nil || extraObj == nil {
			return ClientRemoteConfigSettings{}, ErrInvalidInput("extra_json must be a valid JSON object")
		}
	}

	panelsVal := ""
	if in.Panels != nil {
		cleaned := make(map[string][]ClientPanelEntry, len(in.Panels))
		for provider, entries := range in.Panels {
			p := strings.TrimSpace(provider)
			if p == "" {
				continue
			}
			list := make([]ClientPanelEntry, 0, len(entries))
			for _, item := range entries {
				u := strings.TrimRight(strings.TrimSpace(item.URL), "/")
				if u == "" {
					continue
				}
				desc := strings.TrimSpace(item.Description)
				if desc == "" {
					desc = "主面板"
				}
				list = append(list, ClientPanelEntry{
					URL:         u,
					Description: desc,
				})
			}
			cleaned[p] = list
		}
		if b, err := json.Marshal(cleaned); err == nil {
			panelsVal = string(b)
		}
	}

	supportVal := ""
	if in.OnlineSupport != nil {
		cleaned := normalizeOnlineSupportList(in.OnlineSupport)
		if b, err := json.Marshal(cleaned); err == nil {
			supportVal = string(b)
		}
	}

	if err := s.settings.SaveBatch(ctx, map[string]any{
		settingKeyClientPanelType:       panelType,
		settingKeyClientPanelsJSON:      panelsVal,
		settingKeyClientOnlineSupport:   supportVal,
		settingKeyClientDownloadBaseURL: downloadBase,
		settingKeyClientExtraJSON:       extraJSON,
	}); err != nil {
		return ClientRemoteConfigSettings{}, err
	}

	// Keep legacy v2_settings download URLs in sync if download_base_url changed.
	for _, plat := range []string{model.ReleasePlatformWindows, model.ReleasePlatformAndroid, model.ReleasePlatformMacOS} {
		if _, err := s.GetActiveByPlatform(ctx, plat); err == nil {
			_ = s.syncLegacyPlatformSettings(ctx, origin, apiPrefix, plat)
		}
	}

	return s.GetClientRemoteConfig(ctx, origin), nil
}

// BuildClientConfig renders the exact Xboard-Mihomo remote config.json document.
// Guarantees top-level panelType, panels, onlineSupport, safe extra_json merge (never overriding update),
// and update[] entries satisfying ConfigValidator and UpdateInfo.fromJson.
func (s *ReleaseService) BuildClientConfig(ctx context.Context, origin, apiPrefix string) (map[string]any, error) {
	rc := s.GetClientRemoteConfig(ctx, origin)
	activeReleases, err := s.ListActive(ctx)
	if err != nil {
		return nil, err
	}

	out := make(map[string]any)
	if rc.ExtraJSON != "" {
		var extra map[string]any
		if err := json.Unmarshal([]byte(rc.ExtraJSON), &extra); err == nil && extra != nil {
			for k, v := range extra {
				if k == "update" || k == "panelType" || k == "panels" || k == "onlineSupport" {
					continue
				}
				out[k] = v
			}
		}
	}

	panelType := strings.TrimSpace(rc.PanelType)
	if panelType == "" {
		panelType = "xboard"
	}
	out["panelType"] = panelType
	out["panels"] = rc.Panels
	out["onlineSupport"] = normalizeOnlineSupportList(rc.OnlineSupport)

	updates := make([]map[string]any, 0, len(activeReleases))
	for i := range activeReleases {
		rel := &activeReleases[i]
		dlURL := s.BuildDownloadURL(ctx, origin, apiPrefix, rel)
		if strings.TrimSpace(dlURL) == "" {
			continue
		}
		entry := map[string]any{
			"url":            dlURL,
			"description":    effectiveDescription(rel.Description, rel.Platform),
			"platform":       rel.Platform,
			"version":        rel.Version,
			"releaseNotes":   rel.ReleaseNotes,
			"forceUpdate":    rel.ForceUpdate,
			"directDownload": rel.DirectDownload,
		}
		if sha := strings.ToLower(strings.TrimSpace(rel.SHA256)); reSHA256Hex.MatchString(sha) {
			entry["checksum"] = sha
		}
		if rel.FileSize > 0 {
			entry["fileSize"] = rel.FileSize
		}
		updates = append(updates, entry)
	}
	out["update"] = updates

	return out, nil
}

// BuildManifest renders a uziport-update-pan compatible manifest.json document.
func (s *ReleaseService) BuildManifest(ctx context.Context, origin, apiPrefix string) (map[string]any, error) {
	activeReleases, err := s.ListActive(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"generatedAt": time.Now().UTC().Format(time.RFC3339Nano),
	}
	for i := range activeReleases {
		rel := &activeReleases[i]
		dlURL := s.BuildDownloadURL(ctx, origin, apiPrefix, rel)
		ct := strings.TrimSpace(rel.ContentType)
		if ct == "" {
			ct = "application/octet-stream"
		}
		ts := rel.UpdatedAt
		if ts <= 0 {
			ts = rel.CreatedAt
		}
		updatedAt := ""
		if ts > 0 {
			updatedAt = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		}
		out[rel.Platform] = map[string]any{
			"url":         dlURL,
			"version":     rel.Version,
			"fileName":    rel.FileName,
			"size":        rel.FileSize,
			"sha256":      strings.ToLower(strings.TrimSpace(rel.SHA256)),
			"contentType": ct,
			"updatedAt":   updatedAt,
		}
	}
	return out, nil
}

// CheckUpdate implements Xboard-Mihomo Mode B (/api/v1/check-update) using exact _ParsedVersion comparison.
func (s *ReleaseService) CheckUpdate(ctx context.Context, origin, apiPrefix, currentVersion, platform string) (CheckUpdateResponse, error) {
	normPlat, ok := normalizeCheckUpdatePlatform(platform)
	if !ok {
		return CheckUpdateResponse{}, nil
	}
	rel, err := s.GetActiveByPlatform(ctx, normPlat)
	if err != nil {
		if ae, isAE := AsAppError(err); isAE && ae.HTTPStatus == http.StatusNotFound {
			return CheckUpdateResponse{}, nil
		}
		return CheckUpdateResponse{}, err
	}

	dlURL := s.BuildDownloadURL(ctx, origin, apiPrefix, rel)
	hasUpdate := false
	if strings.TrimSpace(currentVersion) == "" {
		hasUpdate = true
	} else {
		hasUpdate = CompareAppVersions(rel.Version, currentVersion) > 0
	}

	return CheckUpdateResponse{
		UpdateAvailable: hasUpdate,
		LatestVersion:   rel.Version,
		DownloadURL:     dlURL,
		SHA256:          strings.ToLower(strings.TrimSpace(rel.SHA256)),
		ReleaseNotes:    rel.ReleaseNotes,
		ForceUpdate:     rel.ForceUpdate,
	}, nil
}

// =============================================================================
// Version Comparison (exact Xboard-Mihomo _ParsedVersion parity) & Helpers
// =============================================================================

type parsedAppVersion struct {
	major int
	minor int
	patch int
	build int64
	valid bool
}

func parseAppVersion(raw string) parsedAppVersion {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	s = strings.TrimSpace(s)
	if s == "" {
		return parsedAppVersion{}
	}
	m := reParsedVersion.FindStringSubmatch(s)
	if len(m) < 6 {
		return parsedAppVersion{}
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return parsedAppVersion{}
	}
	minor := 0
	if m[2] != "" {
		minor, _ = strconv.Atoi(m[2])
	}
	patch := 0
	if m[3] != "" {
		patch, _ = strconv.Atoi(m[3])
	}
	var build int64
	if m[4] != "" {
		build, _ = strconv.ParseInt(m[4], 10, 64)
	} else if m[5] != "" {
		build, _ = strconv.ParseInt(m[5], 10, 64)
	}
	return parsedAppVersion{
		major: major,
		minor: minor,
		patch: patch,
		build: build,
		valid: true,
	}
}

// CompareAppVersions compares two version strings using Xboard-Mihomo's _ParsedVersion logic:
// strips leading v/V, compares major, minor, patch, then numeric build ?? 0.
// Returns +1 if a > b, -1 if a < b, 0 if equal.
func CompareAppVersions(a, b string) int {
	va := parseAppVersion(a)
	vb := parseAppVersion(b)
	if !va.valid && !vb.valid {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	if !va.valid {
		return -1
	}
	if !vb.valid {
		return 1
	}
	if va.major != vb.major {
		if va.major > vb.major {
			return 1
		}
		return -1
	}
	if va.minor != vb.minor {
		if va.minor > vb.minor {
			return 1
		}
		return -1
	}
	if va.patch != vb.patch {
		if va.patch > vb.patch {
			return 1
		}
		return -1
	}
	if va.build != vb.build {
		if va.build > vb.build {
			return 1
		}
		return -1
	}
	return 0
}

// NormalizeReleasePlatform validates and canonicalizes a platform identifier.
func NormalizeReleasePlatform(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case model.ReleasePlatformWindows:
		return model.ReleasePlatformWindows, true
	case model.ReleasePlatformAndroid:
		return model.ReleasePlatformAndroid, true
	case model.ReleasePlatformMacOS:
		return model.ReleasePlatformMacOS, true
	case model.ReleasePlatformLinux:
		return model.ReleasePlatformLinux, true
	case model.ReleasePlatformIOS:
		return model.ReleasePlatformIOS, true
	default:
		return "", false
	}
}

func normalizeCheckUpdatePlatform(raw string) (string, bool) {
	if p, ok := NormalizeReleasePlatform(raw); ok {
		return p, true
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "win", "win32", "win64":
		return model.ReleasePlatformWindows, true
	case "darwin", "osx", "mac":
		return model.ReleasePlatformMacOS, true
	default:
		return "", false
	}
}

// DefaultPlatformDescription returns a guaranteed non-empty description per platform.
func DefaultPlatformDescription(platform string) string {
	switch platform {
	case model.ReleasePlatformWindows:
		return "Windows 安装包"
	case model.ReleasePlatformAndroid:
		return "Android 安装包"
	case model.ReleasePlatformMacOS:
		return "macOS 安装包"
	case model.ReleasePlatformLinux:
		return "Linux 安装包"
	case model.ReleasePlatformIOS:
		return "iOS 安装包"
	default:
		return "客户端安装包"
	}
}

func effectiveDescription(desc, platform string) string {
	if d := strings.TrimSpace(desc); d != "" {
		return d
	}
	return DefaultPlatformDescription(platform)
}

func sortReleasesPredictably(rows []model.AppRelease) {
	sort.SliceStable(rows, func(i, j int) bool {
		ri, okI := releasePlatformRank[rows[i].Platform]
		if !okI {
			ri = 99
		}
		rj, okJ := releasePlatformRank[rows[j].Platform]
		if !okJ {
			rj = 99
		}
		if ri != rj {
			return ri < rj
		}
		if rows[i].Active != rows[j].Active {
			return rows[i].Active
		}
		return rows[i].ID > rows[j].ID
	})
}

func sanitizeAndValidateUploadFilename(raw string) (string, string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", "", ErrInvalidInput("Package filename is required")
	}
	if strings.Contains(name, "..") || strings.ContainsAny(name, `/\"`) || strings.ContainsAny(name, "\r\n\x00") {
		return "", "", ErrInvalidInput("Invalid package filename")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", "", ErrInvalidInput("Invalid package filename")
		}
	}
	if len(name) > 200 {
		return "", "", ErrInvalidInput("Package filename is too long")
	}
	ext, ok := extractAllowedExtension(name)
	if !ok {
		return "", "", ErrInvalidInput("Unsupported package file extension")
	}
	return name, ext, nil
}

func validateDisplayFileName(raw string) error {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 200 {
		return ErrInvalidInput("Invalid file_name")
	}
	if strings.Contains(name, "..") || strings.ContainsAny(name, `/\"`) || strings.ContainsAny(name, "\r\n\x00") {
		return ErrInvalidInput("Invalid file_name")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidInput("Invalid file_name")
		}
	}
	return nil
}

func extractAllowedExtension(filename string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(filename))
	for _, ext := range allowedReleaseExtensions {
		if strings.HasSuffix(lower, strings.ToLower(ext)) {
			return ext, true
		}
	}
	return "", false
}

func validatePackageMagicBytes(ext string, header []byte) error {
	switch strings.ToLower(ext) {
	case ".exe":
		if len(header) < 2 || header[0] != 'M' || header[1] != 'Z' {
			return ErrInvalidInput("Invalid .exe package header (expected MZ executable)")
		}
	case ".apk", ".zip", ".msix", ".msixbundle", ".appx", ".appxbundle":
		if len(header) < 4 || header[0] != 'P' || header[1] != 'K' || header[2] != 0x03 || header[3] != 0x04 {
			return ErrInvalidInput("Invalid archive package header (expected PK zip signature)")
		}
	}
	return nil
}

func contentTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".exe":
		return "application/vnd.microsoft.portable-executable"
	case ".apk":
		return "application/vnd.android.package-archive"
	case ".zip":
		return "application/zip"
	case ".dmg":
		return "application/x-apple-diskimage"
	case ".deb":
		return "application/vnd.debian.binary-package"
	case ".rpm":
		return "application/x-rpm"
	case ".tar.gz":
		return "application/gzip"
	case ".msix", ".msixbundle":
		return "application/msix"
	default:
		return "application/octet-stream"
	}
}

func validateExternalReleaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 1024 || strings.ContainsAny(s, "\r\n\x00 ") {
		return "", ErrInvalidInput("external_url must be a valid http:// or https:// URL")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return "", ErrInvalidInput("external_url must be a valid http:// or https:// URL")
	}
	return s, nil
}

func normalizeOptionalSHA256(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	lower := strings.ToLower(s)
	lower = strings.TrimPrefix(lower, "sha256:")
	lower = strings.TrimSpace(lower)
	if !reSHA256Hex.MatchString(lower) {
		return "", ErrInvalidInput("sha256 must be a 64-character lowercase hexadecimal digest")
	}
	return lower, nil
}

func inferFileNameFromURL(rawURL, platform, version string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
		base := path.Base(strings.TrimRight(u.Path, "/"))
		if base != "" && base != "." && base != "/" && validateDisplayFileName(base) == nil {
			return base
		}
	}
	safeVer := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' || r == '+' {
			return r
		}
		return '-'
	}, version)
	return fmt.Sprintf("app-%s-%s", platform, safeVer)
}

func httpOriginToWSOrigin(origin string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(origin), "/")
	if strings.HasPrefix(trimmed, "https://") {
		return "wss://" + strings.TrimPrefix(trimmed, "https://")
	}
	if strings.HasPrefix(trimmed, "http://") {
		return "ws://" + strings.TrimPrefix(trimmed, "http://")
	}
	return ""
}

func normalizeOnlineSupportEntry(item ClientOnlineSupportEntry) (ClientOnlineSupportEntry, bool) {
	u := strings.TrimRight(strings.TrimSpace(item.URL), "/")
	apiBase := strings.TrimRight(strings.TrimSpace(item.APIBaseURL), "/")
	wsBase := strings.TrimRight(strings.TrimSpace(item.WSBaseURL), "/")
	if u == "" && apiBase == "" && wsBase == "" {
		return ClientOnlineSupportEntry{}, false
	}
	if u == "" && apiBase != "" {
		u = apiBase
	}
	if apiBase == "" {
		apiBase = u
	}
	if wsBase == "" {
		wsBase = httpOriginToWSOrigin(apiBase)
		if wsBase == "" {
			wsBase = httpOriginToWSOrigin(u)
		}
	}
	desc := strings.TrimSpace(item.Description)
	if desc == "" {
		desc = "在线客服"
	}
	return ClientOnlineSupportEntry{
		URL:         u,
		Description: desc,
		APIBaseURL:  apiBase,
		WSBaseURL:   wsBase,
	}, true
}

func normalizeOnlineSupportList(entries []ClientOnlineSupportEntry) []ClientOnlineSupportEntry {
	cleaned := make([]ClientOnlineSupportEntry, 0, len(entries))
	for _, item := range entries {
		if norm, ok := normalizeOnlineSupportEntry(item); ok {
			cleaned = append(cleaned, norm)
		}
	}
	return cleaned
}
