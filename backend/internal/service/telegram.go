package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

const defaultTelegramAPIBase = "https://api.telegram.org"

var (
	subTokenHexRegex  = regexp.MustCompile(`(?i)\b([a-f0-9]{32})\b`)
	ticketIDReplyRegex = regexp.MustCompile(`(?i)(?:ticket\s*#|工单提醒.*?#?|工单ID:\s*)(\d+)`)
)

// TelegramBotInfo holds basic bot metadata from getMe.
type TelegramBotInfo struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

// TelegramUpdate models incoming Telegram Bot webhook updates.
type TelegramUpdate struct {
	UpdateID        int64                    `json:"update_id"`
	Message         *TelegramMessage         `json:"message,omitempty"`
	ChatJoinRequest *TelegramChatJoinRequest `json:"chat_join_request,omitempty"`
}

type TelegramUser struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
}

type TelegramChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // "private", "group", "supergroup", "channel"
}

type TelegramMessage struct {
	MessageID      int64            `json:"message_id"`
	From           *TelegramUser    `json:"from,omitempty"`
	Chat           TelegramChat     `json:"chat"`
	Text           string           `json:"text"`
	ReplyToMessage *TelegramMessage `json:"reply_to_message,omitempty"`
}

type TelegramChatJoinRequest struct {
	Chat TelegramChat `json:"chat"`
	From TelegramUser `json:"from"`
}

// TelegramService implements Telegram Bot API calls, webhook verification, subscription-gated
// chat_join_request handling, bot commands, and hardened admin/staff-only ticket replies.
type TelegramService struct {
	db         *gorm.DB
	cfg        *config.Config
	settings   *SettingService
	tickets    *TicketService
	dispatcher AsyncDispatcher
	httpClient *http.Client
	apiBase    string
}

func NewTelegramService(
	db *gorm.DB,
	cfg *config.Config,
	settings *SettingService,
	tickets *TicketService,
) *TelegramService {
	if cfg == nil {
		cfg = config.Default()
	}
	return &TelegramService{
		db:         db,
		cfg:        cfg,
		settings:   settings,
		tickets:    tickets,
		dispatcher: NoopAsyncDispatcher{},
		httpClient: &http.Client{Timeout: 15 * time.Second},
		apiBase:    defaultTelegramAPIBase,
	}
}

func (s *TelegramService) SetAsyncDispatcher(d AsyncDispatcher) {
	if d != nil {
		s.dispatcher = d
	}
}

// SetHTTPClient overrides the Bot API base URL and HTTP client (for unit testing).
func (s *TelegramService) SetHTTPClient(client *http.Client, apiBase string) {
	if client != nil {
		s.httpClient = client
	}
	if strings.TrimSpace(apiBase) != "" {
		s.apiBase = strings.TrimRight(strings.TrimSpace(apiBase), "/")
	}
}

// WebhookSecret derives the primary HMAC-SHA256 webhook secret for the configured bot token.
func (s *TelegramService) WebhookSecret(ctx context.Context) string {
	botToken := strings.TrimSpace(s.settings.GetString(ctx, "telegram_bot_token", ""))
	if botToken == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.Auth.JWTSecret))
	mac.Write([]byte(botToken))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhookSecret verifies an incoming webhook path secret or X-Telegram-Bot-Api-Secret-Token
// header against HMAC-SHA256(jwt_secret, bot_token) OR legacy md5(bot_token) in constant time.
func (s *TelegramService) VerifyWebhookSecret(ctx context.Context, secret string) bool {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return false
	}
	botToken := strings.TrimSpace(s.settings.GetString(ctx, "telegram_bot_token", ""))
	if botToken == "" {
		return false
	}

	primary := s.WebhookSecret(ctx)
	if crypto.ConstantTimeEqual(strings.ToLower(trimmed), primary) {
		return true
	}

	// Legacy Xboard md5(bot_token) compatibility.
	legacySum := md5.Sum([]byte(botToken))
	legacy := hex.EncodeToString(legacySum[:])
	return crypto.ConstantTimeEqual(strings.ToLower(trimmed), legacy)
}

// SendMessage sends a message via Telegram Bot API sendMessage.
func (s *TelegramService) SendMessage(ctx context.Context, chatID int64, text string, parseMode string) error {
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
	}
	if strings.TrimSpace(parseMode) != "" {
		payload["parse_mode"] = parseMode
	}
	_, err := s.callBotAPI(ctx, "sendMessage", payload)
	return err
}

// SetWebhook registers the webhook URL and secret_token with Telegram Bot API.
func (s *TelegramService) SetWebhook(ctx context.Context, customBaseURL string) (string, error) {
	secret := s.WebhookSecret(ctx)
	if secret == "" {
		return "", ErrInvalidInput("Telegram bot token is not configured")
	}

	base := strings.TrimRight(strings.TrimSpace(customBaseURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, "telegram_webhook_url", "")), "/")
	}
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(s.settings.GetString(ctx, "app_url", "")), "/")
	}
	if base == "" {
		return "", ErrInvalidInput("Webhook base URL or app_url must be configured")
	}

	hookPrefix := "/cb"
	if s.cfg != nil && strings.TrimSpace(s.cfg.Routes.HookPrefix) != "" {
		hookPrefix = strings.TrimRight(s.cfg.Routes.HookPrefix, "/")
	}
	webhookURL := fmt.Sprintf("%s%s/tg/%s", base, hookPrefix, secret)

	_, err := s.callBotAPI(ctx, "setWebhook", map[string]any{
		"url":          webhookURL,
		"secret_token": secret,
	})
	if err != nil {
		return "", err
	}
	return webhookURL, nil
}

// GetMe returns the configured bot's username and profile.
func (s *TelegramService) GetMe(ctx context.Context) (*TelegramBotInfo, error) {
	raw, err := s.callBotAPI(ctx, "getMe", nil)
	if err != nil {
		return nil, err
	}
	var info TelegramBotInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// ApproveChatJoinRequest approves a user joining a subscription-gated Telegram group/channel.
func (s *TelegramService) ApproveChatJoinRequest(ctx context.Context, chatID, userID int64) error {
	_, err := s.callBotAPI(ctx, "approveChatJoinRequest", map[string]any{
		"chat_id": chatID,
		"user_id": userID,
	})
	return err
}

// DeclineChatJoinRequest declines a user joining a subscription-gated Telegram group/channel.
func (s *TelegramService) DeclineChatJoinRequest(ctx context.Context, chatID, userID int64) error {
	_, err := s.callBotAPI(ctx, "declineChatJoinRequest", map[string]any{
		"chat_id": chatID,
		"user_id": userID,
	})
	return err
}

// NotifyAdmins dispatches a Telegram message to every non-banned admin or staff user with a bound telegram_id.
func (s *TelegramService) NotifyAdmins(ctx context.Context, text string) {
	if !s.settings.GetBool(ctx, "telegram_bot_enable", false) {
		return
	}
	var tgIDs []int64
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Where("(is_admin = ? OR is_staff = ?) AND banned = ? AND telegram_id IS NOT NULL", true, true, false).
		Pluck("telegram_id", &tgIDs).Error

	for _, chatID := range tgIDs {
		if chatID <= 0 {
			continue
		}
		if _, isNoop := s.dispatcher.(NoopAsyncDispatcher); !isNoop && s.dispatcher != nil {
			s.dispatcher.EnqueueTelegram(ctx, chatID, text)
		} else {
			_ = s.SendMessage(ctx, chatID, text, "")
		}
	}
}

// HandleWebhook processes an incoming Telegram update (chat_join_request, ticket replies, and commands).
func (s *TelegramService) HandleWebhook(ctx context.Context, update *TelegramUpdate) error {
	if update == nil {
		return nil
	}

	// 1. Subscription-gated chat_join_request.
	if update.ChatJoinRequest != nil {
		return s.handleChatJoinRequest(ctx, update.ChatJoinRequest)
	}

	msg := update.Message
	if msg == nil || msg.From == nil {
		return nil
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return nil
	}

	// 2. Ticket reply via reply-to-message (HARDENED ADMIN/STAFF AUTHZ CHECK!).
	if msg.ReplyToMessage != nil && msg.ReplyToMessage.Text != "" {
		if ticketID, ok := extractTicketIDFromText(msg.ReplyToMessage.Text); ok {
			return s.HandleTicketReply(ctx, msg.From.ID, msg.Chat.ID, ticketID, text)
		}
	}

	// 3. Bot commands (private chat).
	if strings.HasPrefix(text, "/") {
		return s.handleCommand(ctx, msg)
	}

	return nil
}

// HandleTicketReply replies to a support ticket from Telegram.
// CRITICAL SECURITY FIX: Strictly requires the Telegram sender to be bound to a non-banned
// admin or staff user (user.IsAdmin || user.IsStaff); regular users are rejected immediately!
func (s *TelegramService) HandleTicketReply(ctx context.Context, telegramUserID, chatID, ticketID int64, replyText string) error {
	if ticketID <= 0 || strings.TrimSpace(replyText) == "" {
		return nil
	}

	var sender model.User
	if err := s.db.WithContext(ctx).Where("telegram_id = ?", telegramUserID).First(&sender).Error; err != nil {
		return ErrForbidden("Unauthorized Telegram ticket reply")
	}

	// CRITICAL AUTHORIZATION CHECK (fixing upstream Xboard vulnerability!).
	if sender.Banned || (!sender.IsAdmin && !sender.IsStaff) {
		return ErrForbidden("Only administrators or staff members can reply to tickets via Telegram")
	}

	if s.tickets == nil {
		return nil
	}
	if err := s.tickets.ReplyByAdmin(ctx, sender.ID, ticketID, replyText); err != nil {
		return err
	}
	_ = s.SendMessage(ctx, chatID, fmt.Sprintf("Ticket #%d reply sent.", ticketID), "")
	return nil
}

func (s *TelegramService) handleChatJoinRequest(ctx context.Context, req *TelegramChatJoinRequest) error {
	var user model.User
	err := s.db.WithContext(ctx).Where("telegram_id = ?", req.From.ID).First(&user).Error
	if err == nil && user.IsAvailable(time.Now().Unix()) {
		return s.ApproveChatJoinRequest(ctx, req.Chat.ID, req.From.ID)
	}
	return s.DeclineChatJoinRequest(ctx, req.Chat.ID, req.From.ID)
}

func (s *TelegramService) handleCommand(ctx context.Context, msg *TelegramMessage) error {
	parts := strings.Fields(strings.TrimSpace(msg.Text))
	if len(parts) == 0 {
		return nil
	}
	cmd := strings.ToLower(parts[0])
	if at := strings.IndexByte(cmd, '@'); at >= 0 {
		cmd = cmd[:at]
	}
	args := parts[1:]
	chatID := msg.Chat.ID
	tgUserID := msg.From.ID

	switch cmd {
	case "/start", "/help":
		helpText := "Available commands:\n" +
			"/bind <subscribe_url> - Bind your account\n" +
			"/unbind - Unbind your account\n" +
			"/traffic - View remaining traffic & expiry\n" +
			"/getlatesturl - Get your subscription URL\n" +
			"/help - Show this help message"
		return s.SendMessage(ctx, chatID, helpText, "")

	case "/bind":
		if msg.Chat.Type != "" && msg.Chat.Type != "private" {
			return s.SendMessage(ctx, chatID, "Please send /bind in a private message to protect your token.", "")
		}
		if len(args) == 0 {
			return s.SendMessage(ctx, chatID, "Usage: /bind <subscribe_url>", "")
		}
		token := extractSubToken(args[0])
		if token == "" {
			return s.SendMessage(ctx, chatID, "Could not find a valid subscription token in the provided URL.", "")
		}

		var user model.User
		if err := s.db.WithContext(ctx).Where("token = ?", token).First(&user).Error; err != nil {
			return s.SendMessage(ctx, chatID, "Account not found for that subscription token.", "")
		}
		if user.Banned {
			return s.SendMessage(ctx, chatID, "This account is currently disabled.", "")
		}
		var otherCount int64
		_ = s.db.WithContext(ctx).Model(&model.User{}).
			Where("telegram_id = ? AND id <> ?", tgUserID, user.ID).
			Count(&otherCount).Error
		if otherCount > 0 {
			return s.SendMessage(ctx, chatID, "Your Telegram account is already bound to another user. Run /unbind first.", "")
		}
		if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).Update("telegram_id", tgUserID).Error; err != nil {
			return err
		}
		return s.SendMessage(ctx, chatID, "Account bound successfully.", "")

	case "/unbind":
		res := s.db.WithContext(ctx).Model(&model.User{}).
			Where("telegram_id = ?", tgUserID).
			Update("telegram_id", nil)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return s.SendMessage(ctx, chatID, "No account is currently bound to your Telegram user.", "")
		}
		return s.SendMessage(ctx, chatID, "Account unbound successfully.", "")

	case "/traffic":
		var user model.User
		if err := s.db.WithContext(ctx).Where("telegram_id = ?", tgUserID).First(&user).Error; err != nil {
			return s.SendMessage(ctx, chatID, "Account not bound. Use /bind <subscribe_url> first.", "")
		}
		used := user.U + user.D
		rem := user.RemainingTraffic()
		expStr := "Never"
		if user.ExpiredAt != nil {
			if *user.ExpiredAt <= 0 {
				expStr = "Inactive"
			} else {
				expStr = time.Unix(*user.ExpiredAt, 0).UTC().Format("2006-01-02")
			}
		}
		reply := fmt.Sprintf("Traffic Summary\nTotal: %s\nUsed: %s (Up %s / Down %s)\nRemaining: %s\nExpires: %s",
			formatBytesHuman(user.TransferEnable),
			formatBytesHuman(used),
			formatBytesHuman(user.U),
			formatBytesHuman(user.D),
			formatBytesHuman(rem),
			expStr,
		)
		return s.SendMessage(ctx, chatID, reply, "")

	case "/getlatesturl":
		if msg.Chat.Type != "" && msg.Chat.Type != "private" {
			return s.SendMessage(ctx, chatID, "Please run /getlatesturl in a private chat.", "")
		}
		var user model.User
		if err := s.db.WithContext(ctx).Where("telegram_id = ?", tgUserID).First(&user).Error; err != nil {
			return s.SendMessage(ctx, chatID, "Account not bound. Use /bind <subscribe_url> first.", "")
		}
		subURL := s.settings.SubscribeURL(ctx, user.Token)
		return s.SendMessage(ctx, chatID, "Your subscription URL:\n"+subURL, "")
	}

	return nil
}

func (s *TelegramService) callBotAPI(ctx context.Context, method string, payload map[string]any) (json.RawMessage, error) {
	botToken := strings.TrimSpace(s.settings.GetString(ctx, "telegram_bot_token", ""))
	if botToken == "" {
		return nil, ErrInvalidInput("Telegram bot token is not configured")
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", s.apiBase, botToken, method)
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram %s failed: %w", method, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode telegram response: %w", err)
	}
	if !parsed.OK {
		return nil, errors.New("telegram api error: " + parsed.Description)
	}
	return parsed.Result, nil
}

func extractTicketIDFromText(text string) (int64, bool) {
	m := ticketIDReplyRegex.FindStringSubmatch(text)
	if len(m) < 2 {
		return 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func extractSubToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if u, err := url.Parse(trimmed); err == nil {
		if qTok := strings.TrimSpace(u.Query().Get("token")); len(qTok) == 32 && subTokenHexRegex.MatchString(qTok) {
			return strings.ToLower(qTok)
		}
		pathParts := strings.Split(strings.Trim(u.Path, "/"), "/")
		for i := len(pathParts) - 1; i >= 0; i-- {
			seg := strings.TrimSpace(pathParts[i])
			if len(seg) == 32 && subTokenHexRegex.MatchString(seg) {
				return strings.ToLower(seg)
			}
		}
	}
	if m := subTokenHexRegex.FindStringSubmatch(trimmed); len(m) >= 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

func formatBytesHuman(b int64) string {
	if b < 0 {
		b = 0
	}
	const (
		kb = 1024.0
		mb = kb * 1024
		gb = mb * 1024
		tb = gb * 1024
	)
	fb := float64(b)
	switch {
	case fb >= tb:
		return fmt.Sprintf("%.2f TB", fb/tb)
	case fb >= gb:
		return fmt.Sprintf("%.2f GB", fb/gb)
	case fb >= mb:
		return fmt.Sprintf("%.2f MB", fb/mb)
	case fb >= kb:
		return fmt.Sprintf("%.2f KB", fb/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}
