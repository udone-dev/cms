package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogMailer_SendMagicLink(t *testing.T) {
	var out bytes.Buffer
	mailer := &LogMailer{Logger: slog.New(slog.NewJSONHandler(&out, nil))}
	require.NoError(t, mailer.SendMagicLink(context.Background(), "a@example.com\r\nlevel=ERROR", "https://cms.example.com/\nx"))

	var record struct{ Email, Link string }
	require.NoError(t, json.Unmarshal(out.Bytes(), &record))
	assert.Equal(t, "a@example.comlevel=ERROR", record.Email)
	assert.Equal(t, "https://cms.example.com/x", record.Link)
}

func TestLogMailer_SendMagicLink_NoLogger(t *testing.T) {
	assert.NoError(t, (&LogMailer{}).SendMagicLink(context.Background(), "a@example.com", "https://cms.example.com/"))
}

func TestNewSMTPMailer(t *testing.T) {
	tests := map[string]struct {
		cfg      SMTPConfig
		wantPort int
		wantErr  bool
	}{
		"port given":    {cfg: SMTPConfig{Host: "mail.example.com", From: "cms@example.com", Port: 25}, wantPort: 25},
		"default port":  {cfg: SMTPConfig{Host: "mail.example.com", From: "cms@example.com"}, wantPort: 587},
		"negative port": {cfg: SMTPConfig{Host: "mail.example.com", From: "cms@example.com", Port: -1}, wantPort: 587},
		"no host":       {cfg: SMTPConfig{From: "cms@example.com"}, wantErr: true},
		"no from":       {cfg: SMTPConfig{Host: "mail.example.com"}, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mailer, err := NewSMTPMailer(tt.cfg)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantPort, mailer.cfg.Port)
		})
	}
}

func TestSMTPMailer_SendMagicLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		user, pass string
		wantAuth   string
	}{
		"without credentials": {},
		"with credentials":    {user: "cms", pass: "secret", wantAuth: "\x00cms\x00secret"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			server := &fakeSMTPServer{}
			mailer, err := NewSMTPMailer(SMTPConfig{
				Host: "127.0.0.1", Port: server.start(t), User: tt.user, Pass: tt.pass, From: "cms@example.com",
			})
			require.NoError(t, err)

			const link = "https://cms.example.com/api/auth/verify?token=abc"
			require.NoError(t, mailer.SendMagicLink(ctx, "a@example.com", link))
			<-server.done

			auth, err := base64.StdEncoding.DecodeString(server.delivery.auth)
			require.NoError(t, err)
			assert.Equal(t, tt.wantAuth, string(auth))
			assert.Contains(t, server.delivery.from, "<cms@example.com>")
			assert.Contains(t, server.delivery.to, "<a@example.com>")
			header, body, found := strings.Cut(server.delivery.message, "\n\n")
			require.True(t, found)
			assert.Contains(t, header, "To: a@example.com")
			assert.Contains(t, body, link)
		})
	}
}

func TestSMTPMailer_SendMagicLink_Error(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cancelled, cancelNow := context.WithCancel(ctx)
	cancelNow()

	tests := map[string]struct {
		ctx     context.Context
		server  *fakeSMTPServer
		email   string
		wantErr error // nil accepts any error
	}{
		"cancelled": {
			ctx: cancelled, server: &fakeSMTPServer{}, email: "a@example.com", wantErr: context.Canceled,
		},
		"recipient rejected": {
			ctx: ctx, server: &fakeSMTPServer{rejectRecipient: true}, email: "a@example.com",
		},
		"line break in the address": {
			ctx: ctx, server: &fakeSMTPServer{}, email: "a@example.com>\r\nRCPT TO:<b@example.com",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mailer, err := NewSMTPMailer(SMTPConfig{Host: "127.0.0.1", Port: tt.server.start(t), From: "cms@example.com"})
			require.NoError(t, err)
			err = mailer.SendMagicLink(tt.ctx, tt.email, "https://cms.example.com/")
			require.Error(t, err)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			}
		})
	}
}
