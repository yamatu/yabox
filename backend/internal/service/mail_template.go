package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/cache"
	"yabox/pkg/mailer"
)

const (
	MailTemplateVerify        = "verify"
	MailTemplateMailLogin     = "mailLogin"
	MailTemplateRemindExpire  = "remindExpire"
	MailTemplateRemindTraffic = "remindTraffic"
	MailTemplateNotify        = "notify"

	cacheKeyMailTemplatePrefix = "mail_template:"
	mailTemplateCacheTTL       = time.Hour
)

// MailTemplateMeta describes a built-in email template and its placeholder contract.
type MailTemplateMeta struct {
	Name         string   `json:"name"`
	Label        string   `json:"label"`
	RequiredVars []string `json:"required_vars"`
	OptionalVars []string `json:"optional_vars"`
	Subject      string   `json:"subject"`
	Content      string   `json:"content"`
}

// MailTemplateDTO is returned to the Operator Console mail template editor.
type MailTemplateDTO struct {
	Name         string   `json:"name"`
	Label        string   `json:"label"`
	RequiredVars []string `json:"required_vars"`
	OptionalVars []string `json:"optional_vars"`
	Customized   bool     `json:"customized"`
	Subject      string   `json:"subject"`
	Content      string   `json:"content"`
	UpdatedAt    int64    `json:"updated_at"`
}

// TestMailResult is returned by SendTestMail and NEVER exposes SMTP passwords or credentials.
type TestMailResult struct {
	Sent  bool   `json:"sent"`
	LogID int64  `json:"log_id"`
	Error string `json:"error,omitempty"`
}

var builtinMailTemplatesOrder = []string{
	MailTemplateVerify,
	MailTemplateMailLogin,
	MailTemplateRemindExpire,
	MailTemplateRemindTraffic,
	MailTemplateNotify,
}

var builtinMailTemplates = map[string]MailTemplateMeta{
	MailTemplateVerify: {
		Name:         MailTemplateVerify,
		Label:        "Verification Code",
		RequiredVars: []string{"code"},
		OptionalVars: []string{"name", "url"},
		Subject:      "{{name}} - Verification Code",
		Content: wrapNeutralEmailHTML(
			"Verification Code",
			`<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.6;">Use the one-time verification code below to complete your request. This code expires in 5 minutes.</p>
<div style="margin:24px 0;padding:18px;background:#f8fafc;border:1px solid #e2e8f0;border-radius:10px;text-align:center;">
  <span style="font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:30px;font-weight:700;letter-spacing:6px;color:#0f172a;">{{code}}</span>
</div>
<p style="margin:0;color:#64748b;font-size:13px;">If you did not request this code, you can safely ignore this message.</p>`,
		),
	},
	MailTemplateMailLogin: {
		Name:         MailTemplateMailLogin,
		Label:        "Sign-In Link",
		RequiredVars: []string{"link"},
		OptionalVars: []string{"name", "url"},
		Subject:      "{{name}} - Sign-In Link",
		Content: wrapNeutralEmailHTML(
			"Sign In to Your Account",
			`<p style="margin:0 0 20px;color:#334155;font-size:15px;line-height:1.6;">Click the button below to sign in to your account. This single-use link expires in 5 minutes.</p>
<div style="margin:24px 0;text-align:center;">
  <a href="{{link}}" style="display:inline-block;padding:12px 28px;background:#0f172a;color:#ffffff;text-decoration:none;border-radius:8px;font-size:14px;font-weight:600;">Sign In</a>
</div>
<p style="margin:0;color:#64748b;font-size:12px;word-break:break-all;">Or copy this URL into your browser: {{link}}</p>`,
		),
	},
	MailTemplateRemindExpire: {
		Name:         MailTemplateRemindExpire,
		Label:        "Expiration Reminder",
		RequiredVars: []string{},
		OptionalVars: []string{"name", "url"},
		Subject:      "{{name}} - Plan Expiration Notice",
		Content: wrapNeutralEmailHTML(
			"Subscription Expiring Soon",
			`<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.6;">Your current service plan will expire within the next 24 hours. Renew early to avoid service interruption.</p>
<div style="margin:24px 0;text-align:center;">
  <a href="{{url}}" style="display:inline-block;padding:12px 28px;background:#0f172a;color:#ffffff;text-decoration:none;border-radius:8px;font-size:14px;font-weight:600;">Manage Plan</a>
</div>`,
		),
	},
	MailTemplateRemindTraffic: {
		Name:         MailTemplateRemindTraffic,
		Label:        "Usage Reminder",
		RequiredVars: []string{},
		OptionalVars: []string{"name", "url"},
		Subject:      "{{name}} - Traffic Usage Notice",
		Content: wrapNeutralEmailHTML(
			"Traffic Usage Alert",
			`<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.6;">You have used more than 80% of your allocated data quota for the current billing cycle.</p>
<div style="margin:24px 0;text-align:center;">
  <a href="{{url}}" style="display:inline-block;padding:12px 28px;background:#0f172a;color:#ffffff;text-decoration:none;border-radius:8px;font-size:14px;font-weight:600;">View Usage</a>
</div>`,
		),
	},
	MailTemplateNotify: {
		Name:         MailTemplateNotify,
		Label:        "General Notification",
		RequiredVars: []string{"content"},
		OptionalVars: []string{"name", "url"},
		Subject:      "{{name}} - Notification",
		Content: wrapNeutralEmailHTML(
			"Account Notification",
			`<div style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.6;">{{content}}</div>`,
		),
	},
}

func wrapNeutralEmailHTML(heading, bodyHTML string) string {
	return `<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"></head>
<body style="margin:0;padding:32px 16px;background:#f1f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <div style="max-width:560px;margin:0 auto;background:#ffffff;border-radius:12px;border:1px solid #e2e8f0;overflow:hidden;">
    <div style="padding:24px 28px;border-bottom:1px solid #e2e8f0;">
      <div style="font-size:16px;font-weight:700;color:#0f172a;">{{name}}</div>
    </div>
    <div style="padding:28px;">
      <h1 style="margin:0 0 14px;font-size:20px;font-weight:600;color:#0f172a;">` + heading + `</h1>
      ` + bodyHTML + `
    </div>
    <div style="padding:16px 28px;background:#f8fafc;border-top:1px solid #e2e8f0;font-size:12px;color:#94a3b8;">
      This automated email was sent by {{name}}.
    </div>
  </div>
</body>
</html>`
}

var templateVarRegex = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_]+)(?:\|([^}]*))?\s*\}\}`)

// MailTemplateService manages built-in and DB-overridden HTML email templates and safe SMTP dispatch.
type MailTemplateService struct {
	db       *gorm.DB
	cache    cache.Store
	settings *SettingService
	mailer   mailer.Sender
}

// NewMailTemplateService constructs a MailTemplateService.
func NewMailTemplateService(db *gorm.DB, cacheStore cache.Store, settings *SettingService, sender mailer.Sender) *MailTemplateService {
	if sender == nil {
		sender = mailer.NewSMTPMailer()
	}
	return &MailTemplateService{
		db:       db,
		cache:    cacheStore,
		settings: settings,
		mailer:   sender,
	}
}

// ListTemplates returns all 5 supported email templates with customization status.
func (s *MailTemplateService) ListTemplates(ctx context.Context) ([]MailTemplateDTO, error) {
	var rows []model.MailTemplate
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	overrides := make(map[string]model.MailTemplate, len(rows))
	for _, r := range rows {
		overrides[r.Name] = r
	}

	out := make([]MailTemplateDTO, 0, len(builtinMailTemplatesOrder))
	for _, name := range builtinMailTemplatesOrder {
		meta := builtinMailTemplates[name]
		dto := MailTemplateDTO{
			Name:         meta.Name,
			Label:        meta.Label,
			RequiredVars: meta.RequiredVars,
			OptionalVars: meta.OptionalVars,
			Customized:   false,
			Subject:      meta.Subject,
			Content:      meta.Content,
		}
		if ov, ok := overrides[name]; ok {
			dto.Customized = true
			dto.Subject = ov.Subject
			dto.Content = ov.Content
			if ov.UpdatedAt != nil && !ov.UpdatedAt.IsZero() {
				dto.UpdatedAt = ov.UpdatedAt.Unix()
			}
		}
		out = append(out, dto)
	}
	return out, nil
}

// GetTemplate resolves a template by name from cache -> DB -> built-in default.
func (s *MailTemplateService) GetTemplate(ctx context.Context, name string) (*MailTemplateDTO, error) {
	meta, ok := builtinMailTemplates[name]
	if !ok {
		return nil, ErrNotFound("email template not found")
	}

	if s.cache != nil {
		if raw, found, err := s.cache.Get(ctx, cacheKeyMailTemplatePrefix+name); err == nil && found {
			if raw == "none" {
				return &MailTemplateDTO{
					Name:         meta.Name,
					Label:        meta.Label,
					RequiredVars: meta.RequiredVars,
					OptionalVars: meta.OptionalVars,
					Customized:   false,
					Subject:      meta.Subject,
					Content:      meta.Content,
				}, nil
			}
			var cached MailTemplateDTO
			if err := json.Unmarshal([]byte(raw), &cached); err == nil {
				return &cached, nil
			}
		}
	}

	var row model.MailTemplate
	err := s.db.WithContext(ctx).Where("name = ?", name).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if s.cache != nil {
				_ = s.cache.Set(ctx, cacheKeyMailTemplatePrefix+name, "none", mailTemplateCacheTTL)
			}
			return &MailTemplateDTO{
				Name:         meta.Name,
				Label:        meta.Label,
				RequiredVars: meta.RequiredVars,
				OptionalVars: meta.OptionalVars,
				Customized:   false,
				Subject:      meta.Subject,
				Content:      meta.Content,
			}, nil
		}
		return nil, err
	}

	dto := &MailTemplateDTO{
		Name:         meta.Name,
		Label:        meta.Label,
		RequiredVars: meta.RequiredVars,
		OptionalVars: meta.OptionalVars,
		Customized:   true,
		Subject:      row.Subject,
		Content:      row.Content,
	}
	if row.UpdatedAt != nil && !row.UpdatedAt.IsZero() {
		dto.UpdatedAt = row.UpdatedAt.Unix()
	}
	if s.cache != nil {
		if b, err := json.Marshal(dto); err == nil {
			_ = s.cache.Set(ctx, cacheKeyMailTemplatePrefix+name, string(b), mailTemplateCacheTTL)
		}
	}
	return dto, nil
}

// SaveTemplate validates required placeholders, upserts v2_mail_templates, and invalidates cache.
func (s *MailTemplateService) SaveTemplate(ctx context.Context, name, subject, content string) error {
	meta, ok := builtinMailTemplates[name]
	if !ok {
		return ErrNotFound("email template not found")
	}
	subject = strings.TrimSpace(subject)
	if subject == "" || strings.TrimSpace(content) == "" {
		return ErrInvalidInput("subject and content are required")
	}
	for _, reqVar := range meta.RequiredVars {
		placeholder := "{{" + reqVar
		if !strings.Contains(content, placeholder) {
			return ErrValidation("missing required template variable: "+reqVar, map[string]string{
				"content": "must include {{" + reqVar + "}}",
			})
		}
	}

	tpl := model.MailTemplate{
		Name:    name,
		Subject: subject,
		Content: content,
	}
	if err := database.Upsert(s.db.WithContext(ctx), []string{"name"}, []string{"subject", "content", "updated_at"}, &tpl); err != nil {
		return err
	}
	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeyMailTemplatePrefix+name)
	}
	return nil
}

// ResetTemplate deletes any DB override for name and reverts to the built-in default.
func (s *MailTemplateService) ResetTemplate(ctx context.Context, name string) error {
	if _, ok := builtinMailTemplates[name]; !ok {
		return ErrNotFound("email template not found")
	}
	if err := s.db.WithContext(ctx).Where("name = ?", name).Delete(&model.MailTemplate{}).Error; err != nil {
		return err
	}
	if s.cache != nil {
		_ = s.cache.Del(ctx, cacheKeyMailTemplatePrefix+name)
	}
	return nil
}

// Render renders a template's subject and HTML body with {{key|default}} substitution.
func (s *MailTemplateService) Render(ctx context.Context, name string, vars map[string]any) (string, string, error) {
	tpl, err := s.GetTemplate(ctx, name)
	if err != nil {
		return "", "", err
	}

	merged := make(map[string]string, len(vars)+2)
	merged["name"] = s.settings.EffectiveBrandName(ctx)
	merged["url"] = strings.TrimSpace(s.settings.GetString(ctx, "app_url", ""))
	for k, v := range vars {
		if v != nil {
			merged[k] = fmt.Sprint(v)
		}
	}

	subject := substituteTemplateVars(tpl.Subject, merged, false)
	body := substituteTemplateVars(tpl.Content, merged, true)
	return subject, body, nil
}

// SendTemplateEmail renders and delivers an email using current SMTP settings and logs to v2_mail_log.
// SECURITY FIX: NEVER logs, stores, or returns SMTP passwords or raw SMTP config.
func (s *MailTemplateService) SendTemplateEmail(ctx context.Context, to, subjectOverride, templateName string, vars map[string]any) (*model.MailLog, error) {
	if templateName == "" {
		templateName = MailTemplateNotify
	}
	renderedSubject, htmlBody, err := s.Render(ctx, templateName, vars)
	if err != nil {
		return nil, err
	}
	subject := strings.TrimSpace(subjectOverride)
	if subject == "" {
		subject = renderedSubject
	}

	smtpCfg := s.loadSMTPConfig(ctx)
	sendErr := s.mailer.Send(ctx, smtpCfg, mailer.Message{
		To:       []string{to},
		Subject:  subject,
		HTMLBody: htmlBody,
	})

	var errPtr *string
	if sendErr != nil {
		safeErr := mailer.SanitizeError(sendErr, smtpCfg.Password).Error()
		errPtr = &safeErr
	}

	logRow := &model.MailLog{
		Email:        truncateString(strings.TrimSpace(to), 64),
		Subject:      truncateString(subject, 255),
		TemplateName: truncateString(templateName, 255),
		Error:        errPtr,
	}
	_ = s.db.WithContext(ctx).Create(logRow).Error

	if sendErr != nil {
		return logRow, mailer.SanitizeError(sendErr, smtpCfg.Password)
	}
	return logRow, nil
}

// SendTestMail delivers a sample email for templateName (defaulting to notify) without ever exposing SMTP credentials.
func (s *MailTemplateService) SendTestMail(ctx context.Context, to, templateName string) (*TestMailResult, error) {
	if strings.TrimSpace(to) == "" {
		return nil, ErrInvalidInput("recipient email is required")
	}
	if strings.TrimSpace(templateName) == "" {
		templateName = MailTemplateNotify
	}
	if _, ok := builtinMailTemplates[templateName]; !ok {
		return nil, ErrNotFound("email template not found")
	}

	sampleVars := map[string]any{
		"code":    "123456",
		"link":    strings.TrimRight(s.settings.GetString(ctx, "app_url", "https://example.com"), "/") + "/auth/exchange?code=sample",
		"content": "This is a test notification email confirming your SMTP settings are working.",
	}
	logRow, err := s.SendTemplateEmail(ctx, to, "", templateName, sampleVars)
	res := &TestMailResult{Sent: err == nil}
	if logRow != nil {
		res.LogID = logRow.ID
	}
	if err != nil {
		res.Error = err.Error()
	}
	return res, nil
}

func (s *MailTemplateService) loadSMTPConfig(ctx context.Context) mailer.Config {
	return mailer.Config{
		Host:        strings.TrimSpace(s.settings.GetString(ctx, "email_host", "")),
		Port:        s.settings.GetInt(ctx, "email_port", 587),
		Username:    strings.TrimSpace(s.settings.GetString(ctx, "email_username", "")),
		Password:    s.settings.GetString(ctx, "email_password", ""),
		Encryption:  strings.TrimSpace(s.settings.GetString(ctx, "email_encryption", "tls")),
		FromAddress: strings.TrimSpace(s.settings.GetString(ctx, "email_from_address", "")),
		FromName:    s.settings.EffectiveBrandName(ctx),
		Timeout:     15 * time.Second,
	}
}

func substituteTemplateVars(tpl string, vars map[string]string, escapeHTML bool) string {
	return templateVarRegex.ReplaceAllStringFunc(tpl, func(match string) string {
		groups := templateVarRegex.FindStringSubmatch(match)
		if len(groups) < 2 {
			return match
		}
		key := groups[1]
		defVal := ""
		if len(groups) >= 3 {
			defVal = groups[2]
		}
		val, ok := vars[key]
		if !ok || val == "" {
			val = defVal
		}
		if escapeHTML && key != "content" {
			return html.EscapeString(val)
		}
		return val
	})
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
