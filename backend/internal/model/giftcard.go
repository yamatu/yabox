package model

const (
	GiftCardTypeGeneral = 1
	GiftCardTypePlan    = 2
	GiftCardTypeMystery = 3

	GiftCardCodeUnused   = 0
	GiftCardCodeUsed     = 1
	GiftCardCodeExpired  = 2
	GiftCardCodeDisabled = 3
)

// GiftCardTemplate maps directly to Xboard's v2_gift_card_template table.
type GiftCardTemplate struct {
	ID              int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name            string  `gorm:"column:name;size:255;not null" json:"name"`
	Description     *string `gorm:"column:description;type:text" json:"description"`
	Type            int     `gorm:"column:type;not null;index:idx_gift_template_type_status,priority:1" json:"type"`
	Status          bool    `gorm:"column:status;not null;default:true;index:idx_gift_template_type_status,priority:2" json:"status"`
	Conditions      JSONMap `gorm:"column:conditions;type:json" json:"conditions"`
	Rewards         JSONMap `gorm:"column:rewards;type:json;not null" json:"rewards"`
	Limits          JSONMap `gorm:"column:limits;type:json" json:"limits"`
	SpecialConfig   JSONMap `gorm:"column:special_config;type:json" json:"special_config"`
	Icon            *string `gorm:"column:icon;size:255" json:"icon"`
	BackgroundImage *string `gorm:"column:background_image;size:255" json:"background_image"`
	ThemeColor      string  `gorm:"column:theme_color;size:7;not null;default:'#1890ff'" json:"theme_color"`
	Sort            int     `gorm:"column:sort;not null;default:0" json:"sort"`
	AdminID         int64   `gorm:"column:admin_id;not null" json:"admin_id"`
	CreatedAt       int64   `gorm:"column:created_at;not null;autoCreateTime;index:idx_gift_template_created_at" json:"created_at"`
	UpdatedAt       int64   `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (GiftCardTemplate) TableName() string {
	return TableName("gift_card_template")
}

// GiftCardCode maps directly to Xboard's v2_gift_card_code table.
type GiftCardCode struct {
	ID            int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	TemplateID    int64   `gorm:"column:template_id;not null;index" json:"template_id"`
	Code          string  `gorm:"column:code;size:32;not null;uniqueIndex;index:idx_gift_code_lookup,priority:1" json:"code"`
	BatchID       *string `gorm:"column:batch_id;size:32;index" json:"batch_id"`
	Status        int     `gorm:"column:status;not null;default:0;index;index:idx_gift_code_lookup,priority:2" json:"status"`
	UserID        *int64  `gorm:"column:user_id;index" json:"user_id"`
	UsedAt        *int64  `gorm:"column:used_at" json:"used_at"`
	ExpiresAt     *int64  `gorm:"column:expires_at;index;index:idx_gift_code_lookup,priority:3" json:"expires_at"`
	ActualRewards JSONMap `gorm:"column:actual_rewards;type:json" json:"actual_rewards"`
	UsageCount    int     `gorm:"column:usage_count;not null;default:0" json:"usage_count"`
	MaxUsage      int     `gorm:"column:max_usage;not null;default:1" json:"max_usage"`
	Metadata      JSONMap `gorm:"column:metadata;type:json" json:"metadata"`
	CreatedAt     int64   `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt     int64   `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (GiftCardCode) TableName() string {
	return TableName("gift_card_code")
}

// GiftCardUsage maps directly to Xboard's immutable v2_gift_card_usage table.
// Note: intentionally has ONLY CreatedAt (no UpdatedAt column in Xboard schema).
type GiftCardUsage struct {
	ID                int64   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	CodeID            int64   `gorm:"column:code_id;not null;index" json:"code_id"`
	TemplateID        int64   `gorm:"column:template_id;not null;index;index:idx_gcu_template_created,priority:1" json:"template_id"`
	UserID            int64   `gorm:"column:user_id;not null;index;index:idx_gcu_user_created,priority:1" json:"user_id"`
	InviteUserID      *int64  `gorm:"column:invite_user_id;index" json:"invite_user_id"`
	RewardsGiven      JSONMap `gorm:"column:rewards_given;type:json;not null" json:"rewards_given"`
	InviteRewards     JSONMap `gorm:"column:invite_rewards;type:json" json:"invite_rewards"`
	UserLevelAtUse    *int    `gorm:"column:user_level_at_use" json:"user_level_at_use"`
	PlanIDAtUse       *int64  `gorm:"column:plan_id_at_use" json:"plan_id_at_use"`
	MultiplierApplied float64 `gorm:"column:multiplier_applied;type:decimal(3,2);not null;default:1.00" json:"multiplier_applied"`
	IPAddress         *string `gorm:"column:ip_address;size:45" json:"ip_address"`
	UserAgent         *string `gorm:"column:user_agent;type:text" json:"user_agent"`
	Notes             *string `gorm:"column:notes;type:text" json:"notes"`
	CreatedAt         int64   `gorm:"column:created_at;not null;autoCreateTime;index;index:idx_gcu_user_created,priority:2;index:idx_gcu_template_created,priority:2" json:"created_at"`
}

func (GiftCardUsage) TableName() string {
	return TableName("gift_card_usage")
}
