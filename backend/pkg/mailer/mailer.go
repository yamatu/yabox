package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Config holds SMTP connection and authentication settings.
// Password is never emitted in logs, String(), or returned errors.
type Config struct {
	Host               string
	Port               int
	Username           string
	Password           string
	Encryption         string // "ssl", "tls", "starttls", "none", or ""
	FromAddress        string
	FromName           string
	Timeout            time.Duration
	InsecureSkipVerify bool
}

// String implements fmt.Stringer with credentials strictly redacted.
func (c Config) String() string {
	hasPass := c.Password != ""
	return fmt.Sprintf("SMTPConfig{host=%s port=%d user=%s has_password=%t encryption=%s from=%s}",
		c.Host, c.Port, c.Username, hasPass, c.Encryption, c.FromAddress)
}

// Redacted returns a safe metadata map without exposing Password.
func (c Config) Redacted() map[string]any {
	return map[string]any{
		"host":         c.Host,
		"port":         c.Port,
		"username":     c.Username,
		"has_password": c.Password != "",
		"encryption":   c.Encryption,
		"from_address": c.FromAddress,
		"from_name":    c.FromName,
	}
}

// Message represents an outbound email payload.
type Message struct {
	To       []string
	Subject  string
	HTMLBody string
	TextBody string
	ReplyTo  string
}

// Sender defines the email delivery contract implemented by SMTPMailer.
type Sender interface {
	Send(ctx context.Context, cfg Config, msg Message) error
}

// SMTPMailer delivers email over plain SMTP, STARTTLS, or implicit SMTPS.
type SMTPMailer struct{}

// NewSMTPMailer returns a new SMTPMailer instance.
func NewSMTPMailer() *SMTPMailer {
	return &SMTPMailer{}
}

// Send delivers msg using cfg. Any returned error is scrubbed so cfg.Password is never leaked.
func (m *SMTPMailer) Send(ctx context.Context, cfg Config, msg Message) error {
	err := m.sendInternal(ctx, cfg, msg)
	return SanitizeError(err, cfg.Password)
}

func (m *SMTPMailer) sendInternal(ctx context.Context, cfg Config, msg Message) error {
	if strings.TrimSpace(cfg.Host) == "" {
		return errors.New("smtp host is required")
	}
	port := cfg.Port
	if port <= 0 {
		if strings.EqualFold(cfg.Encryption, "ssl") {
			port = 465
		} else {
			port = 587
		}
	}
	fromAddr := strings.TrimSpace(cfg.FromAddress)
	if fromAddr == "" {
		fromAddr = strings.TrimSpace(cfg.Username)
	}
	if fromAddr == "" {
		return errors.New("from address is required")
	}
	if err := validateHeaderValue("from", fromAddr); err != nil {
		return err
	}
	if cfg.FromName != "" {
		if err := validateHeaderValue("from_name", cfg.FromName); err != nil {
			return err
		}
	}
	if len(msg.To) == 0 {
		return errors.New("at least one recipient is required")
	}
	recipients := make([]string, 0, len(msg.To))
	for _, rcpt := range msg.To {
		r := strings.TrimSpace(rcpt)
		if r == "" {
			continue
		}
		if err := validateHeaderValue("to", r); err != nil {
			return err
		}
		recipients = append(recipients, r)
	}
	if len(recipients) == 0 {
		return errors.New("at least one valid recipient is required")
	}
	if err := validateHeaderValue("subject", msg.Subject); err != nil {
		return err
	}
	if msg.ReplyTo != "" {
		if err := validateHeaderValue("reply-to", msg.ReplyTo); err != nil {
			return err
		}
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(port))
	tlsCfg := &tls.Config{
		ServerName:         cfg.Host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}

	dialer := &net.Dialer{Timeout: timeout}
	enc := strings.ToLower(strings.TrimSpace(cfg.Encryption))
	useImplicitTLS := enc == "ssl" || enc == "smtps" || (enc == "" && port == 465)

	var conn net.Conn
	var err error
	if useImplicitTLS {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial failed: %w", err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp client init failed: %w", err)
	}
	defer func() {
		_ = client.Quit()
	}()

	if !useImplicitTLS && enc != "none" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("smtp starttls failed: %w", err)
			}
		} else if enc == "tls" || enc == "starttls" {
			return errors.New("smtp server does not support STARTTLS")
		}
	}

	if cfg.Username != "" {
		auth, err := selectAuth(client, cfg)
		if err != nil {
			return err
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth failed: %w", err)
		}
	}

	if err := client.Mail(fromAddr); err != nil {
		return fmt.Errorf("smtp MAIL FROM failed: %w", err)
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtp RCPT TO failed: %w", err)
		}
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA failed: %w", err)
	}
	rawMsg := BuildMessage(fromAddr, cfg.FromName, recipients, msg)
	if _, err := w.Write(rawMsg); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp body write failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp data close failed: %w", err)
	}
	return nil
}

// BuildMessage constructs a standards-compliant RFC 5322 MIME email payload.
// All header fields are defensively scrubbed of CR/LF/NUL to guarantee zero SMTP header injection.
func BuildMessage(fromAddr, fromName string, recipients []string, msg Message) []byte {
	var buf bytes.Buffer

	safeFrom := stripHeaderCRLF(fromAddr)
	safeFromName := stripHeaderCRLF(fromName)
	safeSubject := stripHeaderCRLF(msg.Subject)
	safeReplyTo := stripHeaderCRLF(msg.ReplyTo)
	safeRecipients := make([]string, 0, len(recipients))
	for _, r := range recipients {
		if cleaned := stripHeaderCRLF(r); cleaned != "" {
			safeRecipients = append(safeRecipients, cleaned)
		}
	}

	fromHeader := safeFrom
	if safeFromName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", safeFromName), safeFrom)
	}

	buf.WriteString("From: " + fromHeader + "\r\n")
	buf.WriteString("To: " + strings.Join(safeRecipients, ", ") + "\r\n")
	if safeReplyTo != "" {
		buf.WriteString("Reply-To: " + safeReplyTo + "\r\n")
	}
	buf.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", safeSubject) + "\r\n")
	buf.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	buf.WriteString("Message-ID: <" + randomID() + "@" + extractDomain(safeFrom) + ">\r\n")
	buf.WriteString("MIME-Version: 1.0\r\n")

	switch {
	case msg.HTMLBody != "" && msg.TextBody != "":
		boundary := "yb_" + randomID()
		buf.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
		buf.WriteString("--" + boundary + "\r\n")
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
		buf.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
		buf.WriteString(msg.TextBody + "\r\n")
		buf.WriteString("--" + boundary + "\r\n")
		buf.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
		buf.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
		buf.WriteString(msg.HTMLBody + "\r\n")
		buf.WriteString("--" + boundary + "--\r\n")
	case msg.HTMLBody != "":
		buf.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
		buf.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
		buf.WriteString(msg.HTMLBody)
	default:
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
		buf.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
		buf.WriteString(msg.TextBody)
	}

	return buf.Bytes()
}

// SanitizeError scrubs secret material (such as SMTP passwords) from any error string.
func SanitizeError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	redacted := false
	for _, s := range secrets {
		if s != "" && strings.Contains(msg, s) {
			msg = strings.ReplaceAll(msg, s, "[REDACTED]")
			redacted = true
		}
	}
	if !redacted {
		return err
	}
	return errors.New(msg)
}

func validateHeaderValue(field, val string) error {
	if strings.ContainsAny(val, "\r\n\x00") {
		return fmt.Errorf("invalid %s header: contains control characters", field)
	}
	return nil
}

func stripHeaderCRLF(val string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return -1
		}
		return r
	}, val))
}

func selectAuth(client *smtp.Client, cfg Config) (smtp.Auth, error) {
	ok, mechanisms := client.Extension("AUTH")
	if !ok {
		return smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host), nil
	}
	upper := strings.ToUpper(mechanisms)
	if strings.Contains(upper, "PLAIN") {
		return smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host), nil
	}
	if strings.Contains(upper, "LOGIN") {
		return &loginAuth{username: cfg.Username, password: cfg.Password}, nil
	}
	if strings.Contains(upper, "CRAM-MD5") {
		return smtp.CRAMMD5Auth(cfg.Username, cfg.Password), nil
	}
	return smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host), nil
}

type loginAuth struct {
	username string
	password string
}

func (a *loginAuth) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", []byte(a.username), nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	if strings.Contains(prompt, "user") {
		return []byte(a.username), nil
	}
	if strings.Contains(prompt, "pass") {
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected smtp AUTH LOGIN challenge")
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func extractDomain(addr string) string {
	if at := strings.LastIndexByte(addr, '@'); at >= 0 && at+1 < len(addr) {
		return addr[at+1:]
	}
	return "localhost"
}
