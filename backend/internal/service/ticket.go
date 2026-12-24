package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/cache"
)

const ticketEmailThrottleTTL = 30 * time.Minute

// TicketQueryConfig defines allowlisted columns for Operator Console ticket queries.
func TicketQueryConfig() database.QueryConfig {
	return database.QueryConfig{
		AllowedFilters: map[string]string{
			"id":           "id",
			"user_id":      "user_id",
			"subject":      "subject",
			"level":        "level",
			"status":       "status",
			"reply_status": "reply_status",
			"created_at":   "created_at",
		},
		AllowedSorts: map[string]string{
			"id":           "id",
			"level":        "level",
			"status":       "status",
			"reply_status": "reply_status",
			"created_at":   "created_at",
			"updated_at":   "updated_at",
		},
		SearchColumns:  []string{"subject"},
		DefaultSort:    "updated_at DESC, id DESC",
		DefaultPerPage: database.DefaultPerPage,
		MaxPerPage:     database.AdminMaxPerPage,
	}
}

// TicketMessageDTO represents a single message inside a ticket thread.
type TicketMessageDTO struct {
	ID        int64  `json:"id"`
	TicketID  int64  `json:"ticket_id"`
	UserID    int64  `json:"user_id"`
	IsMine    bool   `json:"is_mine"`
	IsAdmin   bool   `json:"is_admin"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
}

// TicketDetailDTO represents a ticket with its messages and owner email.
type TicketDetailDTO struct {
	model.Ticket
	UserEmail string             `json:"user_email,omitempty"`
	Messages  []TicketMessageDTO `json:"messages"`
}

// TicketService manages support tickets, wait-reply enforcement, auto-closing, and notifications.
type TicketService struct {
	db            *gorm.DB
	cache         cache.Store
	settings      *SettingService
	dispatcher    AsyncDispatcher
	onNotifyAdmin func(ctx context.Context, text string)
}

func NewTicketService(db *gorm.DB, cacheStore cache.Store, settings *SettingService) *TicketService {
	return &TicketService{
		db:         db,
		cache:      cacheStore,
		settings:   settings,
		dispatcher: NoopAsyncDispatcher{},
	}
}

func (s *TicketService) SetAsyncDispatcher(d AsyncDispatcher) {
	if d != nil {
		s.dispatcher = d
	}
}

func (s *TicketService) SetAdminNotifier(fn func(ctx context.Context, text string)) {
	s.onNotifyAdmin = fn
}

// Create opens a new support ticket (enforcing max 1 open ticket per user) and notifies admins.
func (s *TicketService) Create(ctx context.Context, userID int64, subject string, level int, message string) (*model.Ticket, error) {
	subject = strings.TrimSpace(subject)
	message = strings.TrimSpace(message)
	if subject == "" || message == "" {
		return nil, ErrValidation("Subject and message are required", map[string]string{
			"subject": "required",
			"message": "required",
		})
	}
	if level < model.TicketLevelLow || level > model.TicketLevelHigh {
		level = model.TicketLevelLow
	}

	var (
		created   model.Ticket
		userEmail string
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return ErrNotFound("User not found")
		}
		userEmail = user.Email

		var openCount int64
		if err := tx.Model(&model.Ticket{}).
			Where("user_id = ? AND status = ?", userID, model.TicketStatusOpen).
			Count(&openCount).Error; err != nil {
			return err
		}
		if openCount > 0 {
			return ErrConflict("You already have an open support ticket")
		}

		uid := userID
		t := model.Ticket{
			UserID:          userID,
			Subject:         truncateString(subject, 255),
			Level:           level,
			Status:          model.TicketStatusOpen,
			ReplyStatus:     model.TicketReplyWaiting,
			LastReplyUserID: &uid,
		}
		if err := tx.Create(&t).Error; err != nil {
			return err
		}

		msg := model.TicketMessage{
			UserID:   userID,
			TicketID: t.ID,
			Message:  message,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}
		created = t
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.notifyAdmins(ctx, fmt.Sprintf("📮 Ticket #%d\nUser: %s\nSubject: %s\nMessage: %s", created.ID, userEmail, created.Subject, message))
	return &created, nil
}

// ListForUser lists all tickets belonging to userID.
func (s *TicketService) ListForUser(ctx context.Context, userID int64, status *int) ([]model.Ticket, error) {
	q := s.db.WithContext(ctx).Where("user_id = ?", userID)
	if status != nil {
		q = q.Where("status = ?", *status)
	}
	var rows []model.Ticket
	if err := q.Order("updated_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListAdmin returns paginated tickets for the Operator Console with allowlisted filters.
func (s *TicketService) ListAdmin(ctx context.Context, params database.PageParams, status *int, replyStatuses []int, emailFilter string) ([]TicketDetailDTO, int64, error) {
	if status != nil {
		params.Filters = append(params.Filters, database.FilterRule{Field: "status", Op: "eq", Value: *status})
	}
	if len(replyStatuses) > 0 {
		vals := make([]any, len(replyStatuses))
		for i, rs := range replyStatuses {
			vals[i] = rs
		}
		params.Filters = append(params.Filters, database.FilterRule{Field: "reply_status", Op: "in", Value: vals})
	}
	if trimmed := strings.TrimSpace(emailFilter); trimmed != "" {
		var uids []int64
		_ = s.db.WithContext(ctx).Model(&model.User{}).
			Where("LOWER(email) LIKE ?", "%"+strings.ToLower(trimmed)+"%").
			Pluck("id", &uids).Error
		if len(uids) == 0 {
			return []TicketDetailDTO{}, 0, nil
		}
		vals := make([]any, len(uids))
		for i, id := range uids {
			vals[i] = id
		}
		params.Filters = append(params.Filters, database.FilterRule{Field: "user_id", Op: "in", Value: vals})
	}

	tickets, total, err := database.Paginate[model.Ticket](s.db.WithContext(ctx), params, TicketQueryConfig())
	if err != nil {
		return nil, 0, ErrInvalidInput(err.Error())
	}
	if len(tickets) == 0 {
		return []TicketDetailDTO{}, total, nil
	}

	uids := make([]int64, 0, len(tickets))
	for _, t := range tickets {
		uids = append(uids, t.UserID)
	}
	emailMap := map[int64]string{}
	var users []struct {
		ID    int64
		Email string
	}
	_ = s.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", uids).Scan(&users).Error
	for _, u := range users {
		emailMap[u.ID] = u.Email
	}

	out := make([]TicketDetailDTO, 0, len(tickets))
	for _, t := range tickets {
		out = append(out, TicketDetailDTO{
			Ticket:    t,
			UserEmail: emailMap[t.UserID],
		})
	}
	return out, total, nil
}

// GetDetail fetches a single ticket and its ordered messages. If viewerUserID is non-nil, enforces ownership.
func (s *TicketService) GetDetail(ctx context.Context, ticketID int64, viewerUserID *int64) (*TicketDetailDTO, error) {
	q := s.db.WithContext(ctx).Where("id = ?", ticketID)
	if viewerUserID != nil && *viewerUserID > 0 {
		q = q.Where("user_id = ?", *viewerUserID)
	}
	var ticket model.Ticket
	if err := q.First(&ticket).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Ticket not found")
		}
		return nil, err
	}

	var msgs []model.TicketMessage
	if err := s.db.WithContext(ctx).Where("ticket_id = ?", ticket.ID).Order("id ASC").Find(&msgs).Error; err != nil {
		return nil, err
	}

	var owner model.User
	_ = s.db.WithContext(ctx).Select("email").First(&owner, ticket.UserID).Error

	msgDTOs := make([]TicketMessageDTO, 0, len(msgs))
	for _, m := range msgs {
		isFromUser := m.UserID == ticket.UserID
		msgDTOs = append(msgDTOs, TicketMessageDTO{
			ID:        m.ID,
			TicketID:  m.TicketID,
			UserID:    m.UserID,
			IsMine:    isFromUser,
			IsAdmin:   !isFromUser,
			Message:   m.Message,
			CreatedAt: m.CreatedAt,
		})
	}

	return &TicketDetailDTO{
		Ticket:    ticket,
		UserEmail: owner.Email,
		Messages:  msgDTOs,
	}, nil
}

// ReplyByUser appends a user reply, enforcing ticket_must_wait_reply when enabled.
func (s *TicketService) ReplyByUser(ctx context.Context, userID, ticketID int64, message string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		return ErrValidation("Message cannot be empty", map[string]string{"message": "required"})
	}

	var (
		subject   string
		userEmail string
	)
	mustWaitReply := s.settings.GetBool(ctx, "ticket_must_wait_reply", false)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ticket model.Ticket
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", ticketID, userID).First(&ticket).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("Ticket not found")
			}
			return err
		}
		if ticket.Status != model.TicketStatusOpen {
			return ErrConflict("Ticket is already closed")
		}
		if mustWaitReply && ticket.ReplyStatus == model.TicketReplyWaiting {
			return ErrConflict("Please wait for a staff response before sending another message")
		}

		msg := model.TicketMessage{
			UserID:   userID,
			TicketID: ticket.ID,
			Message:  message,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}

		uid := userID
		if err := tx.Model(&model.Ticket{}).Where("id = ?", ticket.ID).Updates(map[string]any{
			"reply_status":       model.TicketReplyWaiting,
			"last_reply_user_id": &uid,
			"updated_at":         time.Now().Unix(),
		}).Error; err != nil {
			return err
		}
		subject = ticket.Subject
		var user model.User
		if err := tx.Select("email").First(&user, userID).Error; err == nil {
			userEmail = user.Email
		}
		return nil
	})
	if err != nil {
		return err
	}

	s.notifyAdmins(ctx, fmt.Sprintf("📮 Ticket #%d Reply\nUser: %s\nSubject: %s\nMessage: %s", ticketID, userEmail, subject, message))
	return nil
}

// ReplyByAdmin appends an admin/staff reply, updates reply_status=1, and dispatches a throttled email notification.
func (s *TicketService) ReplyByAdmin(ctx context.Context, adminID, ticketID int64, message string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		return ErrValidation("Message cannot be empty", map[string]string{"message": "required"})
	}

	var (
		ownerID    int64
		ownerEmail string
		subject    string
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ticket model.Ticket
		if err := lockForUpdate(tx).First(&ticket, ticketID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound("Ticket not found")
			}
			return err
		}
		if ticket.Status != model.TicketStatusOpen {
			return ErrConflict("Ticket is already closed")
		}

		msg := model.TicketMessage{
			UserID:   adminID,
			TicketID: ticket.ID,
			Message:  message,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}

		aid := adminID
		if err := tx.Model(&model.Ticket{}).Where("id = ?", ticket.ID).Updates(map[string]any{
			"reply_status":       model.TicketReplyReplied,
			"last_reply_user_id": &aid,
			"updated_at":         time.Now().Unix(),
		}).Error; err != nil {
			return err
		}

		ownerID = ticket.UserID
		subject = ticket.Subject
		var owner model.User
		if err := tx.Select("email").First(&owner, ticket.UserID).Error; err == nil {
			ownerEmail = owner.Email
		}
		return nil
	})
	if err != nil {
		return err
	}

	// Throttled email notification (max 1 per 30 minutes per user).
	if ownerEmail != "" {
		throttleKey := fmt.Sprintf("ticket_sendEmailNotify_%d", ownerID)
		shouldSend := true
		if s.cache != nil {
			if ok, err := s.cache.SetNX(ctx, throttleKey, "1", ticketEmailThrottleTTL); err == nil && !ok {
				shouldSend = false
			}
		}
		if shouldSend {
			s.dispatcher.EnqueueEmail(ctx, ownerEmail, "Ticket Reply: "+subject, MailTemplateNotify, map[string]any{
				"content": fmt.Sprintf("Your support ticket #%d (%s) has received a new reply.", ticketID, subject),
			})
		}
	}
	return nil
}

// Close marks a ticket as closed. When userID is non-nil, enforces ticket ownership.
func (s *TicketService) Close(ctx context.Context, ticketID int64, userID *int64) error {
	q := s.db.WithContext(ctx).Model(&model.Ticket{}).Where("id = ?", ticketID)
	if userID != nil && *userID > 0 {
		q = q.Where("user_id = ?", *userID)
	}
	res := q.Updates(map[string]any{
		"status":     model.TicketStatusClosed,
		"updated_at": time.Now().Unix(),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Ticket not found")
	}
	return nil
}

// AutoCloseInactive closes open tickets where an admin replied and the user has not responded for idleDuration (24h).
func (s *TicketService) AutoCloseInactive(ctx context.Context, idleDuration time.Duration) (int64, error) {
	if idleDuration <= 0 {
		idleDuration = 24 * time.Hour
	}
	cutoff := time.Now().Unix() - int64(idleDuration.Seconds())
	res := s.db.WithContext(ctx).Model(&model.Ticket{}).
		Where("status = ? AND reply_status = ? AND (last_reply_user_id IS NULL OR last_reply_user_id <> user_id) AND updated_at <= ?",
			model.TicketStatusOpen, model.TicketReplyReplied, cutoff).
		Updates(map[string]any{
			"status":     model.TicketStatusClosed,
			"updated_at": time.Now().Unix(),
		})
	return res.RowsAffected, res.Error
}

func (s *TicketService) notifyAdmins(ctx context.Context, text string) {
	if s.onNotifyAdmin != nil {
		s.onNotifyAdmin(ctx, text)
	}
}
