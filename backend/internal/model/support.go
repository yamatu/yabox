package model

const (
	TicketLevelLow    = 0
	TicketLevelMedium = 1
	TicketLevelHigh   = 2

	TicketStatusOpen   = 0
	TicketStatusClosed = 1

	// Post-2026_04_21 semantics: 0 = waiting for admin reply, 1 = admin replied.
	TicketReplyWaiting = 0
	TicketReplyReplied = 1
)

// Ticket maps directly to Xboard's v2_ticket table.
type Ticket struct {
	ID              int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID          int64  `gorm:"column:user_id;not null;index" json:"user_id"`
	Subject         string `gorm:"column:subject;size:255;not null" json:"subject"`
	Level           int    `gorm:"column:level;not null;default:0" json:"level"`
	Status          int    `gorm:"column:status;not null;default:0;index" json:"status"`
	ReplyStatus     int    `gorm:"column:reply_status;not null;default:0" json:"reply_status"`
	LastReplyUserID *int64 `gorm:"column:last_reply_user_id" json:"last_reply_user_id"`
	CreatedAt       int64  `gorm:"column:created_at;not null;autoCreateTime;index" json:"created_at"`
	UpdatedAt       int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Ticket) TableName() string {
	return TableName("ticket")
}

// TicketMessage maps directly to Xboard's v2_ticket_message table.
type TicketMessage struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID    int64  `gorm:"column:user_id;not null" json:"user_id"`
	TicketID  int64  `gorm:"column:ticket_id;not null;index" json:"ticket_id"`
	Message   string `gorm:"column:message;type:text;not null" json:"message"`
	CreatedAt int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (TicketMessage) TableName() string {
	return TableName("ticket_message")
}

// Notice maps directly to Xboard's v2_notice table.
type Notice struct {
	ID        int64       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Sort      *int        `gorm:"column:sort;index" json:"sort"`
	Title     string      `gorm:"column:title;size:255;not null" json:"title"`
	Content   string      `gorm:"column:content;type:text;not null" json:"content"`
	Show      bool        `gorm:"column:show;not null;default:false" json:"show"`
	ImgURL    *string     `gorm:"column:img_url;size:255" json:"img_url"`
	Tags      StringSlice `gorm:"column:tags;size:255" json:"tags"`
	CreatedAt int64       `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt int64       `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Notice) TableName() string {
	return TableName("notice")
}

// Knowledge maps directly to Xboard's v2_knowledge table.
type Knowledge struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Language  string `gorm:"column:language;size:5;not null" json:"language"`
	Category  string `gorm:"column:category;size:255;not null" json:"category"`
	Title     string `gorm:"column:title;size:255;not null" json:"title"`
	Body      string `gorm:"column:body;type:text;not null" json:"body"`
	Sort      *int   `gorm:"column:sort" json:"sort"`
	Show      bool   `gorm:"column:show;not null;default:false" json:"show"`
	CreatedAt int64  `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt int64  `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Knowledge) TableName() string {
	return TableName("knowledge")
}
