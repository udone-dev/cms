package auth

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/smtp"
	"strings"
)

// Mailer delivers authentication magic links to users.
type Mailer interface {
	SendMagicLink(ctx context.Context, email, link string) error
}

// LogMailer writes magic links to a structured logger for local development.
type LogMailer struct {
	Logger *slog.Logger
}

var _ Mailer = (*LogMailer)(nil)

// SendMagicLink logs the magic link URL with sanitized attributes.
func (m *LogMailer) SendMagicLink(_ context.Context, email, link string) error {
	logger := m.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	logger.Info("magic link issued",
		"email", sanitizeLog(email),
		"link", sanitizeLog(link),
	)
	return nil
}

// SMTPConfig configures SMTPMailer.
type SMTPConfig struct {
	Host string
	Port int
	User string
	Pass string
	From string
}

// SMTPMailer delivers magic links over SMTP.
type SMTPMailer struct {
	cfg SMTPConfig
}

var _ Mailer = (*SMTPMailer)(nil)

// NewSMTPMailer constructs an SMTPMailer.
func NewSMTPMailer(cfg SMTPConfig) (*SMTPMailer, error) {
	if cfg.Host == "" {
		return nil, fmt.Errorf("auth: smtp host must not be empty")
	}
	if cfg.From == "" {
		return nil, fmt.Errorf("auth: smtp from address must not be empty")
	}
	if cfg.Port <= 0 {
		cfg.Port = 587
	}
	return &SMTPMailer{cfg: cfg}, nil
}

// SendMagicLink sends a plain-text magic-link email via SMTP.
func (m *SMTPMailer) SendMagicLink(ctx context.Context, email, link string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	addr := fmt.Sprintf("%s:%d", m.cfg.Host, m.cfg.Port)
	var auth smtp.Auth
	if m.cfg.User != "" {
		auth = smtp.PlainAuth("", m.cfg.User, m.cfg.Pass, m.cfg.Host)
	}
	msg := strings.Join([]string{
		fmt.Sprintf("From: %s", sanitizeLog(m.cfg.From)),
		fmt.Sprintf("To: %s", sanitizeLog(email)),
		"Subject: Sign in to Udone CMS",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Use this link to sign in to Udone CMS (valid for 15 minutes):",
		"",
		link,
		"",
	}, "\r\n")
	if err := smtp.SendMail(addr, auth, m.cfg.From, []string{email}, []byte(msg)); err != nil {
		return fmt.Errorf("auth: send smtp mail: %w", err)
	}
	return nil
}

func sanitizeLog(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}
