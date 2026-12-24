package model

import (
	"time"

	"gorm.io/gorm"
)

const (
	CommissionTypeSystem  = 0
	CommissionTypePeriod  = 1
	CommissionTypeOnetime = 2

	TokenableTypeUser = `App\Models\User`
)

// User maps directly to Xboard's v2_user table.
// Timestamps are Unix epoch integers EXCEPT LastOnlineAt which is SQL TIMESTAMP.
type User struct {
	ID                int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	InviteUserID      *int64        `gorm:"column:invite_user_id" json:"invite_user_id"`
	TelegramID        *int64        `gorm:"column:telegram_id" json:"telegram_id"`
	Email             string        `gorm:"column:email;size:64;not null;uniqueIndex:email" json:"email"`
	Password          string        `gorm:"column:password;size:64;not null" json:"-"`
	PasswordAlgo      *string       `gorm:"column:password_algo;size:10" json:"-"`
	PasswordSalt      *string       `gorm:"column:password_salt;size:10" json:"-"`
	Balance           int64         `gorm:"column:balance;not null;default:0" json:"balance"`
	Discount          *int          `gorm:"column:discount" json:"discount"`
	CommissionType    int           `gorm:"column:commission_type;not null;default:0" json:"commission_type"`
	CommissionRate    *int          `gorm:"column:commission_rate" json:"commission_rate"`
	CommissionBalance int64         `gorm:"column:commission_balance;not null;default:0" json:"commission_balance"`
	T                 int64         `gorm:"column:t;not null;default:0;index" json:"t"`
	U                 int64         `gorm:"column:u;not null;default:0" json:"u"`
	D                 int64         `gorm:"column:d;not null;default:0" json:"d"`
	TransferEnable    int64         `gorm:"column:transfer_enable;not null;default:0" json:"transfer_enable"`
	Banned            bool          `gorm:"column:banned;not null;default:false" json:"banned"`
	IsAdmin           bool          `gorm:"column:is_admin;not null;default:false" json:"is_admin"`
	LastLoginAt       *int64        `gorm:"column:last_login_at" json:"last_login_at"`
	IsStaff           bool          `gorm:"column:is_staff;not null;default:false" json:"is_staff"`
	LastLoginIP       *int64        `gorm:"column:last_login_ip" json:"last_login_ip"`
	UUID              string        `gorm:"column:uuid;size:36;not null" json:"uuid"`
	GroupID           *int64        `gorm:"column:group_id" json:"group_id"`
	PlanID            *int64        `gorm:"column:plan_id" json:"plan_id"`
	SpeedLimit        *int          `gorm:"column:speed_limit" json:"speed_limit"`
	RemindExpire      bool          `gorm:"column:remind_expire;default:true" json:"remind_expire"`
	RemindTraffic     bool          `gorm:"column:remind_traffic;default:true" json:"remind_traffic"`
	Token             string        `gorm:"column:token;size:32;not null" json:"token"`
	ExpiredAt         *int64        `gorm:"column:expired_at;default:0" json:"expired_at"`
	NextResetAt       *int64        `gorm:"column:next_reset_at;index:idx_next_reset_at" json:"next_reset_at"`
	LastResetAt       *int64        `gorm:"column:last_reset_at" json:"last_reset_at"`
	ResetCount        int           `gorm:"column:reset_count;not null;default:0" json:"reset_count"`
	DeviceLimit       *int          `gorm:"column:device_limit" json:"device_limit"`
	OnlineCount       *int          `gorm:"column:online_count;index" json:"online_count"`
	LastOnlineAt      *FlexibleTime `gorm:"column:last_online_at;type:timestamp" json:"last_online_at"`
	Remarks           *string       `gorm:"column:remarks;type:text" json:"remarks"`
	CreatedAt         int64         `gorm:"column:created_at;not null;autoCreateTime;index" json:"created_at"`
	UpdatedAt         int64         `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (User) TableName() string {
	return TableName("user")
}

// Role returns the canonical role label used in API responses.
func (u *User) Role() string {
	if u.IsAdmin {
		return "admin"
	}
	if u.IsStaff {
		return "staff"
	}
	return "user"
}

// IsActive matches Xboard User::isActive(): not banned, has a plan, and not expired.
func (u *User) IsActive(now int64) bool {
	if u.Banned || u.PlanID == nil {
		return false
	}
	return u.ExpiredAt == nil || *u.ExpiredAt > now
}

// RemainingTraffic returns remaining bytes in the current quota (>= 0).
func (u *User) RemainingTraffic() int64 {
	rem := u.TransferEnable - (u.U + u.D)
	if rem < 0 {
		return 0
	}
	return rem
}

// IsAvailable matches Xboard User::isAvailable(): active with positive remaining traffic.
func (u *User) IsAvailable(now int64) bool {
	return u.IsActive(now) && u.RemainingTraffic() > 0
}

// ShouldResetTraffic matches Xboard User::shouldResetTraffic().
func (u *User) ShouldResetTraffic(now int64) bool {
	return u.IsActive(now) && u.NextResetAt != nil && *u.NextResetAt <= now
}

// PersonalAccessToken maps directly to Laravel Sanctum's personal_access_tokens table
// (note: intentionally unprefixed for drop-in Xboard session compatibility).
type PersonalAccessToken struct {
	ID            uint64        `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	TokenableType string        `gorm:"column:tokenable_type;size:255;not null;index:idx_pat_tokenable" json:"tokenable_type"`
	TokenableID   int64         `gorm:"column:tokenable_id;not null;index:idx_pat_tokenable" json:"tokenable_id"`
	Name          string        `gorm:"column:name;size:255;not null" json:"name"`
	Token         string        `gorm:"column:token;size:64;not null;uniqueIndex" json:"-"`
	Abilities     *string       `gorm:"column:abilities;type:text" json:"abilities"`
	LastUsedAt    *FlexibleTime `gorm:"column:last_used_at;type:timestamp" json:"last_used_at"`
	ExpiresAt     *FlexibleTime `gorm:"column:expires_at;type:timestamp" json:"expires_at"`
	CreatedAt     *FlexibleTime `gorm:"column:created_at;type:timestamp" json:"created_at"`
	UpdatedAt     *FlexibleTime `gorm:"column:updated_at;type:timestamp" json:"updated_at"`
}

func (PersonalAccessToken) TableName() string {
	return "personal_access_tokens"
}

func (t *PersonalAccessToken) BeforeCreate(_ *gorm.DB) error {
	now := NowFlexibleTimePtr()
	if t.CreatedAt == nil || t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	if t.UpdatedAt == nil || t.UpdatedAt.IsZero() {
		t.UpdatedAt = now
	}
	return nil
}

func (t *PersonalAccessToken) BeforeUpdate(_ *gorm.DB) error {
	t.UpdatedAt = NowFlexibleTimePtr()
	return nil
}

// IsExpired reports whether the token has passed its expiration time.
func (t *PersonalAccessToken) IsExpired(now time.Time) bool {
	if t.ExpiresAt == nil || t.ExpiresAt.IsZero() {
		return false
	}
	return !now.Before(t.ExpiresAt.Time)
}
