package mailer_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"yabox/pkg/mailer"
)

func TestMailerPasswordNeverLeaks(t *testing.T) {
	secretPass := "UltraSecretSMTPPassword!9988"
	cfg := mailer.Config{
		Host:        "smtp.example.com",
		Port:        587,
		Username:    "bot@example.com",
		Password:    secretPass,
		Encryption:  "tls",
		FromAddress: "bot@example.com",
		FromName:    "Portal",
	}

	if strings.Contains(cfg.String(), secretPass) {
		t.Fatal("Config.String() leaked SMTP password")
	}
	for _, v := range cfg.Redacted() {
		if s, ok := v.(string); ok && strings.Contains(s, secretPass) {
			t.Fatal("Config.Redacted() leaked SMTP password")
		}
	}

	rawErr := errors.New("535 auth rejected for password " + secretPass)
	sanitized := mailer.SanitizeError(rawErr, secretPass)
	if strings.Contains(sanitized.Error(), secretPass) {
		t.Fatalf("SanitizeError failed to strip password: %v", sanitized)
	}
	if !strings.Contains(sanitized.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in %v", sanitized)
	}
}

func TestMailerBuildMessageAndHeaderInjection(t *testing.T) {
	raw := mailer.BuildMessage("noreply@example.com", "Portal Notice", []string{"user@example.com"}, mailer.Message{
		To:       []string{"user@example.com"},
		Subject:  "Verify Code",
		HTMLBody: "<p>Hello</p>",
		TextBody: "Hello",
	})
	body := string(raw)
	if !strings.Contains(body, "multipart/alternative") {
		t.Fatal("expected multipart/alternative when both HTML and text provided")
	}
	if !strings.Contains(body, "<p>Hello</p>") || !strings.Contains(body, "Hello") {
		t.Fatal("expected both HTML and text bodies in MIME output")
	}

	m := mailer.NewSMTPMailer()
	err := m.Send(context.Background(), mailer.Config{
		Host:        "127.0.0.1",
		Port:        25,
		FromAddress: "sender@example.com",
	}, mailer.Message{
		To:      []string{"victim@example.com\r\nBcc: evil@example.com"},
		Subject: "Test",
	})
	if err == nil {
		t.Fatal("expected CRLF injection in recipient to fail")
	}
}

func TestMailerSendRedactsAuthErrorFromMockSMTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	secretPass := "SmtpSecretEchoedByServer987"
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		w := bufio.NewWriter(conn)
		r := bufio.NewReader(conn)
		_, _ = w.WriteString("220 mock.smtp ESMTP\r\n")
		_ = w.Flush()
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			upper := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(upper, "EHLO"):
				_, _ = w.WriteString("250-mock.smtp\r\n250 AUTH LOGIN\r\n")
			case strings.HasPrefix(upper, "AUTH"):
				_, _ = w.WriteString("535 invalid password: " + secretPass + "\r\n")
			case strings.HasPrefix(upper, "QUIT"):
				_, _ = w.WriteString("221 bye\r\n")
				_ = w.Flush()
				return
			default:
				_, _ = w.WriteString("250 OK\r\n")
			}
			_ = w.Flush()
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	m := mailer.NewSMTPMailer()
	err = m.Send(context.Background(), mailer.Config{
		Host:        "127.0.0.1",
		Port:        tcpAddr.Port,
		Username:    "user",
		Password:    secretPass,
		Encryption:  "none",
		FromAddress: "from@example.com",
		Timeout:     2 * time.Second,
	}, mailer.Message{
		To:       []string{"to@example.com"},
		Subject:  "Test",
		TextBody: "Body",
	})
	if err == nil {
		t.Fatal("expected mock SMTP auth error")
	}
	if strings.Contains(err.Error(), secretPass) {
		t.Fatalf("SMTP error leaked password: %v", err)
	}
}
