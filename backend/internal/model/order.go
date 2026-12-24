package model

const (
	OrderTypeNewPurchase  = 1
	OrderTypeRenewal      = 2
	OrderTypeUpgrade      = 3
	OrderTypeResetTraffic = 4

	OrderStatusPending    = 0
	OrderStatusProcessing = 1
	OrderStatusCancelled  = 2
	OrderStatusCompleted  = 3
	OrderStatusDiscounted = 4

	CommissionStatusPending      = 0
	CommissionStatusDistributing = 1
	CommissionStatusValid        = 2
	CommissionStatusInvalid      = 3

	CouponTypeFixed   = 1
	CouponTypePercent = 2

	InviteCodeUnused = 0
	InviteCodeUsed   = 1
)

// Order maps directly to Xboard's v2_order table. All monetary amounts are in integer cents.
type Order struct {
	ID                      int64      `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	InviteUserID            *int64     `gorm:"column:invite_user_id;index" json:"invite_user_id"`
	UserID                  int64      `gorm:"column:user_id;not null;index" json:"user_id"`
	PlanID                  int64      `gorm:"column:plan_id;not null" json:"plan_id"`
	CouponID                *int64     `gorm:"column:coupon_id" json:"coupon_id"`
	PaymentID               *int64     `gorm:"column:payment_id" json:"payment_id"`
	Type                    int        `gorm:"column:type;not null" json:"type"`
	Period                  string     `gorm:"column:period;size:255;not null" json:"period"`
	TradeNo                 string     `gorm:"column:trade_no;size:36;not null;uniqueIndex:trade_no" json:"trade_no"`
	CallbackNo              *string    `gorm:"column:callback_no;size:255" json:"callback_no"`
	TotalAmount             int64      `gorm:"column:total_amount;not null;index" json:"total_amount"`
	HandlingAmount          *int64     `gorm:"column:handling_amount" json:"handling_amount"`
	DiscountAmount          *int64     `gorm:"column:discount_amount" json:"discount_amount"`
	SurplusAmount           *int64     `gorm:"column:surplus_amount" json:"surplus_amount"`
	SurplusCredit           *int64     `gorm:"column:surplus_credit" json:"surplus_credit"`
	BalanceAmount           *int64     `gorm:"column:balance_amount" json:"balance_amount"`
	SurplusOrderIDs         Int64Slice `gorm:"column:surplus_order_ids;type:text" json:"surplus_order_ids"`
	Status                  int        `gorm:"column:status;not null;default:0;index" json:"status"`
	CommissionStatus        int        `gorm:"column:commission_status;not null;default:0;index" json:"commission_status"`
	CommissionBalance       int64      `gorm:"column:commission_balance;not null;default:0;index" json:"commission_balance"`
	ActualCommissionBalance *int64     `gorm:"column:actual_commission_balance" json:"actual_commission_balance"`
	PaidAt                  *int64     `gorm:"column:paid_at" json:"paid_at"`
	CreatedAt               int64      `gorm:"column:created_at;not null;autoCreateTime;index" json:"created_at"`
	UpdatedAt               int64      `gorm:"column:updated_at;not null;autoUpdateTime;index" json:"updated_at"`
}

func (Order) TableName() string {
	return TableName("order")
}

// Payment maps directly to Xboard's v2_payment table.
type Payment struct {
	ID                 int64    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UUID               string   `gorm:"column:uuid;size:32;not null" json:"uuid"`
	Payment            string   `gorm:"column:payment;size:16;not null" json:"payment"`
	Name               string   `gorm:"column:name;size:255;not null" json:"name"`
	Icon               *string  `gorm:"column:icon;type:text" json:"icon"`
	Config             JSONMap  `gorm:"column:config;type:text;not null" json:"-"`
	NotifyDomain       *string  `gorm:"column:notify_domain;size:128" json:"notify_domain"`
	HandlingFeeFixed   *int64   `gorm:"column:handling_fee_fixed" json:"handling_fee_fixed"`
	HandlingFeePercent *float64 `gorm:"column:handling_fee_percent;type:decimal(5,2)" json:"handling_fee_percent"`
	Enable             bool     `gorm:"column:enable;not null;default:false" json:"enable"`
	Sort               *int     `gorm:"column:sort" json:"sort"`
	CreatedAt          int64    `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt          int64    `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Payment) TableName() string {
	return TableName("payment")
}

// Coupon maps directly to Xboard's v2_coupon table.
type Coupon struct {
	ID               int64         `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Code             string        `gorm:"column:code;size:255;not null" json:"code"`
	Name             string        `gorm:"column:name;size:255;not null" json:"name"`
	Type             int           `gorm:"column:type;not null" json:"type"`
	Value            int64         `gorm:"column:value;not null" json:"value"`
	Show             bool          `gorm:"column:show;not null;default:false" json:"show"`
	LimitUse         *int          `gorm:"column:limit_use" json:"limit_use"`
	LimitUseWithUser *int          `gorm:"column:limit_use_with_user" json:"limit_use_with_user"`
	LimitPlanIDs     StringIDSlice `gorm:"column:limit_plan_ids;size:255" json:"limit_plan_ids"`
	LimitPeriod      StringSlice   `gorm:"column:limit_period;size:255" json:"limit_period"`
	StartedAt        int64         `gorm:"column:started_at;not null" json:"started_at"`
	EndedAt          int64         `gorm:"column:ended_at;not null" json:"ended_at"`
	CreatedAt        int64         `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt        int64         `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Coupon) TableName() string {
	return TableName("coupon")
}

// CommissionLog maps directly to Xboard's v2_commission_log table.
type CommissionLog struct {
	ID           int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	InviteUserID int64  `gorm:"column:invite_user_id;not null;index" json:"invite_user_id"`
	UserID       int64  `gorm:"column:user_id;not null;index" json:"user_id"`
	TradeNo      string `gorm:"column:trade_no;size:36;not null" json:"trade_no"`
	OrderAmount  int64  `gorm:"column:order_amount;not null" json:"order_amount"`
	GetAmount    int64  `gorm:"column:get_amount;not null;index" json:"get_amount"`
	CreatedAt    int64  `gorm:"column:created_at;not null;autoCreateTime;index" json:"created_at"`
	UpdatedAt    int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (CommissionLog) TableName() string {
	return TableName("commission_log")
}

// InviteCode maps directly to Xboard's v2_invite_code table.
type InviteCode struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID    int64  `gorm:"column:user_id;not null;index" json:"user_id"`
	Code      string `gorm:"column:code;size:32;not null;index" json:"code"`
	Status    int    `gorm:"column:status;not null;default:0" json:"status"`
	PV        int64  `gorm:"column:pv;not null;default:0" json:"pv"`
	CreatedAt int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (InviteCode) TableName() string {
	return TableName("invite_code")
}
