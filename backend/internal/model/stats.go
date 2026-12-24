package model

import (
	"time"

	"gorm.io/gorm"
)

const (
	StatRecordDay   = "d"
	StatRecordMonth = "m"

	ResetTypeMonthly       = "monthly"
	ResetTypeFirstDayMonth = "first_day_month"
	ResetTypeYearly        = "yearly"
	ResetTypeFirstDayYear  = "first_day_year"
	ResetTypeManual        = "manual"
	ResetTypePurchase      = "purchase"

	ResetSourceAuto       = "auto"
	ResetSourceManual     = "manual"
	ResetSourceAPI        = "api"
	ResetSourceCron       = "cron"
	ResetSourceUserAccess = "user_access"
	ResetSourceOrder      = "order"
	ResetSourceGiftCard   = "gift_card"
)

// Stat maps directly to Xboard's v2_stat table.
type Stat struct {
	ID                int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	RecordAt          int64  `gorm:"column:record_at;not null;uniqueIndex:idx_stat_record_at" json:"record_at"`
	RecordType        string `gorm:"column:record_type;size:1;not null" json:"record_type"`
	OrderCount        int64  `gorm:"column:order_count;not null;default:0" json:"order_count"`
	OrderTotal        int64  `gorm:"column:order_total;not null;default:0" json:"order_total"`
	CommissionCount   int64  `gorm:"column:commission_count;not null;default:0" json:"commission_count"`
	CommissionTotal   int64  `gorm:"column:commission_total;not null;default:0" json:"commission_total"`
	PaidCount         int64  `gorm:"column:paid_count;not null;default:0" json:"paid_count"`
	PaidTotal         int64  `gorm:"column:paid_total;not null;default:0" json:"paid_total"`
	RegisterCount     int64  `gorm:"column:register_count;not null;default:0" json:"register_count"`
	InviteCount       int64  `gorm:"column:invite_count;not null;default:0" json:"invite_count"`
	TransferUsedTotal string `gorm:"column:transfer_used_total;size:32;not null;default:'0'" json:"transfer_used_total"`
	CreatedAt         int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt         int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Stat) TableName() string {
	return TableName("stat")
}

// StatUser maps directly to Xboard's v2_stat_user table.
type StatUser struct {
	ID         int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID     int64   `gorm:"column:user_id;not null;uniqueIndex:server_rate_user_id_record_at,priority:2;index:idx_stat_user_record_user,priority:2" json:"user_id"`
	ServerRate float64 `gorm:"column:server_rate;type:decimal(10,2);not null;uniqueIndex:server_rate_user_id_record_at,priority:1" json:"server_rate"`
	U          int64   `gorm:"column:u;not null;default:0;index" json:"u"`
	D          int64   `gorm:"column:d;not null;default:0;index" json:"d"`
	RecordType string  `gorm:"column:record_type;size:2;not null" json:"record_type"`
	RecordAt   int64   `gorm:"column:record_at;not null;uniqueIndex:server_rate_user_id_record_at,priority:3;index:idx_stat_user_record_user,priority:1" json:"record_at"`
	CreatedAt  int64   `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt  int64   `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (StatUser) TableName() string {
	return TableName("stat_user")
}

// StatServer maps directly to Xboard's v2_stat_server table.
type StatServer struct {
	ID         int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	ServerID   int64  `gorm:"column:server_id;not null;index;uniqueIndex:server_id_server_type_record_at,priority:1" json:"server_id"`
	ServerType string `gorm:"column:server_type;size:11;not null;uniqueIndex:server_id_server_type_record_at,priority:2" json:"server_type"`
	U          int64  `gorm:"column:u;not null;default:0;index" json:"u"`
	D          int64  `gorm:"column:d;not null;default:0;index" json:"d"`
	RecordType string `gorm:"column:record_type;size:1;not null" json:"record_type"`
	RecordAt   int64  `gorm:"column:record_at;not null;index;uniqueIndex:server_id_server_type_record_at,priority:3" json:"record_at"`
	CreatedAt  int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt  int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (StatServer) TableName() string {
	return TableName("stat_server")
}

// TrafficResetLog maps directly to Xboard's v2_traffic_reset_logs table.
// ResetTime, CreatedAt, and UpdatedAt are SQL TIMESTAMP columns.
type TrafficResetLog struct {
	ID            int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID        int64         `gorm:"column:user_id;not null;index:idx_user_id;index:idx_user_reset_time,priority:1" json:"user_id"`
	ResetType     string        `gorm:"column:reset_type;size:50;not null" json:"reset_type"`
	ResetTime     FlexibleTime  `gorm:"column:reset_time;type:timestamp;not null;index:idx_reset_time;index:idx_user_reset_time,priority:2" json:"reset_time"`
	OldUpload     int64         `gorm:"column:old_upload;not null;default:0" json:"old_upload"`
	OldDownload   int64         `gorm:"column:old_download;not null;default:0" json:"old_download"`
	OldTotal      int64         `gorm:"column:old_total;not null;default:0" json:"old_total"`
	NewUpload     int64         `gorm:"column:new_upload;not null;default:0" json:"new_upload"`
	NewDownload   int64         `gorm:"column:new_download;not null;default:0" json:"new_download"`
	NewTotal      int64         `gorm:"column:new_total;not null;default:0" json:"new_total"`
	TriggerSource string        `gorm:"column:trigger_source;size:50;not null" json:"trigger_source"`
	Metadata      JSONMap       `gorm:"column:metadata;type:json" json:"metadata"`
	CreatedAt     *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt     *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (TrafficResetLog) TableName() string {
	return TableName("traffic_reset_logs")
}

func (l *TrafficResetLog) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if l.ResetTime.IsZero() {
		l.ResetTime = NewFlexibleTime(time.Now().UTC())
	}
	if l.CreatedAt == nil || l.CreatedAt.IsZero() {
		l.CreatedAt = now
	}
	if l.UpdatedAt == nil || l.UpdatedAt.IsZero() {
		l.UpdatedAt = now
	}
	return nil
}

func (l *TrafficResetLog) BeforeUpdate(_ *gorm.DB) error {
	l.UpdatedAt = NowFlexibleTimePtr()
	return nil
}
