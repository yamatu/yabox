package model

import "gorm.io/gorm"

// Setting maps directly to Xboard's v2_settings key-value store (SQL TIMESTAMP).
type Setting struct {
	ID        int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Group     *string       `gorm:"column:group;size:255" json:"group"`
	Type      *string       `gorm:"column:type;size:255" json:"type"`
	Name      string        `gorm:"column:name;size:255;not null;uniqueIndex:idx_setting_name" json:"name"`
	Value     *string       `gorm:"column:value;type:mediumtext" json:"value"`
	CreatedAt *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (Setting) TableName() string {
	return TableName("settings")
}

func (s *Setting) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if s.CreatedAt == nil || s.CreatedAt.IsZero() {
		s.CreatedAt = now
	}
	if s.UpdatedAt == nil || s.UpdatedAt.IsZero() {
		s.UpdatedAt = now
	}
	return nil
}

func (s *Setting) BeforeUpdate(_ *gorm.DB) error {
	s.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// Plugin maps directly to Xboard's v2_plugins table (SQL TIMESTAMP).
type Plugin struct {
	ID          int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name        string        `gorm:"column:name;size:255;not null" json:"name"`
	Code        string        `gorm:"column:code;size:255;not null;uniqueIndex" json:"code"`
	Type        string        `gorm:"column:type;size:20;not null;default:'feature';index:idx_plugins_type_enabled,priority:1" json:"type"`
	Version     string        `gorm:"column:version;size:50;not null" json:"version"`
	IsEnabled   bool          `gorm:"column:is_enabled;not null;default:false;index:idx_plugins_type_enabled,priority:2" json:"is_enabled"`
	Config      JSONMap       `gorm:"column:config;type:json" json:"config"`
	InstalledAt *FlexibleTime `gorm:"column:installed_at;type:timestamp" json:"installed_at"`
	CreatedAt   *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt   *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (Plugin) TableName() string {
	return TableName("plugins")
}

func (p *Plugin) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if p.CreatedAt == nil || p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	if p.UpdatedAt == nil || p.UpdatedAt.IsZero() {
		p.UpdatedAt = now
	}
	return nil
}

func (p *Plugin) BeforeUpdate(_ *gorm.DB) error {
	p.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// SubscribeTemplate maps directly to Xboard's v2_subscribe_templates table (SQL TIMESTAMP).
type SubscribeTemplate struct {
	ID        int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name      string        `gorm:"column:name;size:255;not null;uniqueIndex" json:"name"`
	Content   *string       `gorm:"column:content;type:mediumtext" json:"content"`
	CreatedAt *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (SubscribeTemplate) TableName() string {
	return TableName("subscribe_templates")
}

func (t *SubscribeTemplate) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if t.CreatedAt == nil || t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	if t.UpdatedAt == nil || t.UpdatedAt.IsZero() {
		t.UpdatedAt = now
	}
	return nil
}

func (t *SubscribeTemplate) BeforeUpdate(_ *gorm.DB) error {
	t.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// MailTemplate maps directly to Xboard's v2_mail_templates table (SQL TIMESTAMP).
type MailTemplate struct {
	ID        int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name      string        `gorm:"column:name;size:64;not null;uniqueIndex" json:"name"`
	Subject   string        `gorm:"column:subject;size:255;not null" json:"subject"`
	Content   string        `gorm:"column:content;type:longtext;not null" json:"content"`
	CreatedAt *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (MailTemplate) TableName() string {
	return TableName("mail_templates")
}

func (t *MailTemplate) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if t.CreatedAt == nil || t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	if t.UpdatedAt == nil || t.UpdatedAt.IsZero() {
		t.UpdatedAt = now
	}
	return nil
}

func (t *MailTemplate) BeforeUpdate(_ *gorm.DB) error {
	t.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// MailLog maps directly to Xboard's v2_mail_log table (Unix int64 timestamps).
type MailLog struct {
	ID           int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Email        string  `gorm:"column:email;size:64;not null" json:"email"`
	Subject      string  `gorm:"column:subject;size:255;not null" json:"subject"`
	TemplateName string  `gorm:"column:template_name;size:255;not null" json:"template_name"`
	Error        *string `gorm:"column:error;type:text" json:"error"`
	CreatedAt    int64   `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt    int64   `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (MailLog) TableName() string {
	return TableName("mail_log")
}

// AdminAuditLog maps directly to Xboard's v2_admin_audit_log table (Unix int64 timestamps).
type AdminAuditLog struct {
	ID          int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	AdminID     int64   `gorm:"column:admin_id;not null;index" json:"admin_id"`
	Action      string  `gorm:"column:action;size:64;not null;index" json:"action"`
	Method      string  `gorm:"column:method;size:10;not null" json:"method"`
	URI         string  `gorm:"column:uri;size:512;not null" json:"uri"`
	RequestData *string `gorm:"column:request_data;type:text" json:"request_data"`
	IP          *string `gorm:"column:ip;size:128" json:"ip"`
	CreatedAt   int64   `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt   int64   `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (AdminAuditLog) TableName() string {
	return TableName("admin_audit_log")
}
