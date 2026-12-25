package model

const (
	ReleasePlatformWindows = "windows"
	ReleasePlatformAndroid = "android"
	ReleasePlatformMacOS   = "macos"
	ReleasePlatformLinux   = "linux"
	ReleasePlatformIOS     = "ios"

	ReleaseStorageLocal    = "local"
	ReleaseStorageExternal = "external"
)

// AppRelease stores locally uploaded or externally hosted client application releases
// in v2_app_releases for dynamic remote config.json, manifest.json, and check-update serving.
type AppRelease struct {
	ID             int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Platform       string `gorm:"column:platform;size:32;not null;index:idx_app_releases_platform_active,priority:1;index" json:"platform"`
	Version        string `gorm:"column:version;size:64;not null" json:"version"`
	Description    string `gorm:"column:description;size:255;not null;default:''" json:"description"`
	ReleaseNotes   string `gorm:"column:release_notes;type:text;not null" json:"release_notes"`
	ForceUpdate    bool   `gorm:"column:force_update;not null;default:false" json:"force_update"`
	DirectDownload bool   `gorm:"column:direct_download;not null;default:true" json:"direct_download"`
	Active         bool   `gorm:"column:active;not null;default:false;index:idx_app_releases_platform_active,priority:2;index" json:"active"`
	StorageMode    string `gorm:"column:storage_mode;size:16;not null;default:'local'" json:"storage_mode"`
	FileName       string `gorm:"column:file_name;size:255;not null;default:''" json:"file_name"`
	StoredPath     string `gorm:"column:stored_path;size:512;not null;default:''" json:"stored_path"`
	ExternalURL    string `gorm:"column:external_url;size:1024;not null;default:''" json:"external_url"`
	FileSize       int64  `gorm:"column:file_size;not null;default:0" json:"file_size"`
	SHA256         string `gorm:"column:sha256;size:64;not null;default:''" json:"sha256"`
	ContentType    string `gorm:"column:content_type;size:128;not null;default:''" json:"content_type"`
	DownloadCount  int64  `gorm:"column:download_count;not null;default:0" json:"download_count"`
	CreatedAt      int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt      int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (AppRelease) TableName() string {
	return TableName("app_releases")
}
