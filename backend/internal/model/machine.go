package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

// MachineMetricPair holds total/used bytes for memory, swap, or disk.
type MachineMetricPair struct {
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

// MachineNetSpeed holds optional inbound/outbound network speed in bytes/sec.
type MachineNetSpeed struct {
	InSpeed  float64 `json:"in_speed"`
	OutSpeed float64 `json:"out_speed"`
}

// MachineLoadStatus matches v2_server_machine.load_status JSON structure.
type MachineLoadStatus struct {
	CPU       float64            `json:"cpu"`
	Mem       MachineMetricPair  `json:"mem"`
	Swap      MachineMetricPair  `json:"swap"`
	Disk      MachineMetricPair  `json:"disk"`
	Net       *MachineNetSpeed   `json:"net,omitempty"`
	UpdatedAt int64              `json:"updated_at"`
}

func (MachineLoadStatus) GormDataType() string { return "json" }

func (m MachineLoadStatus) Value() (driver.Value, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (m *MachineLoadStatus) Scan(src any) error {
	if src == nil {
		*m = MachineLoadStatus{}
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" || bytes.Equal(raw, []byte("[]")) {
		*m = MachineLoadStatus{}
		return nil
	}
	if err := json.Unmarshal(raw, m); err != nil {
		return fmt.Errorf("scan MachineLoadStatus: %w", err)
	}
	return nil
}

// ServerMachine maps directly to Xboard's v2_server_machine table.
// LastSeenAt is Unix epoch int64, while CreatedAt/UpdatedAt are SQL TIMESTAMP.
type ServerMachine struct {
	ID         int64              `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name       string             `gorm:"column:name;size:255;not null" json:"name"`
	Token      string             `gorm:"column:token;size:64;not null;uniqueIndex" json:"-"`
	Notes      *string            `gorm:"column:notes;type:text" json:"notes"`
	IsActive   bool               `gorm:"column:is_active;not null;default:true" json:"is_active"`
	LastSeenAt *int64             `gorm:"column:last_seen_at" json:"last_seen_at"`
	LoadStatus *MachineLoadStatus `gorm:"column:load_status;type:json" json:"load_status"`
	CreatedAt  *FlexibleTime      `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt  *FlexibleTime      `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (ServerMachine) TableName() string {
	return TableName("server_machine")
}

func (m *ServerMachine) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if m.CreatedAt == nil || m.CreatedAt.IsZero() {
		m.CreatedAt = now
	}
	if m.UpdatedAt == nil || m.UpdatedAt.IsZero() {
		m.UpdatedAt = now
	}
	return nil
}

func (m *ServerMachine) BeforeUpdate(_ *gorm.DB) error {
	m.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// ServerMachineLoadHistory maps directly to Xboard's v2_server_machine_load_history table.
// RecordedAt is Unix epoch int64, while CreatedAt/UpdatedAt are SQL TIMESTAMP.
type ServerMachineLoadHistory struct {
	ID          int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	MachineID   int64         `gorm:"column:machine_id;not null;index:idx_machine_recorded,priority:1" json:"machine_id"`
	CPU         float64       `gorm:"column:cpu;not null;default:0" json:"cpu"`
	MemTotal    uint64        `gorm:"column:mem_total;not null;default:0" json:"mem_total"`
	MemUsed     uint64        `gorm:"column:mem_used;not null;default:0" json:"mem_used"`
	DiskTotal   uint64        `gorm:"column:disk_total;not null;default:0" json:"disk_total"`
	DiskUsed    uint64        `gorm:"column:disk_used;not null;default:0" json:"disk_used"`
	NetInSpeed  *float64      `gorm:"column:net_in_speed" json:"net_in_speed"`
	NetOutSpeed *float64      `gorm:"column:net_out_speed" json:"net_out_speed"`
	RecordedAt  int64         `gorm:"column:recorded_at;not null;index:idx_machine_recorded,priority:2" json:"recorded_at"`
	CreatedAt   *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt   *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (ServerMachineLoadHistory) TableName() string {
	return TableName("server_machine_load_history")
}

func (h *ServerMachineLoadHistory) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if h.CreatedAt == nil || h.CreatedAt.IsZero() {
		h.CreatedAt = now
	}
	if h.UpdatedAt == nil || h.UpdatedAt.IsZero() {
		h.UpdatedAt = now
	}
	return nil
}

func (h *ServerMachineLoadHistory) BeforeUpdate(_ *gorm.DB) error {
	h.UpdatedAt = NowFlexibleTimePtr()
	return nil
}
