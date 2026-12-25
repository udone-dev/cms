package auth

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/db"
)

func testAuthService(tb testing.TB) (*Service, *fakeMailer, *time.Time) {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := db.Open(ctx, ":memory:")
	require.NoError(tb, err)
	tb.Cleanup(func() { assert.NoError(tb, conn.Close()) })

	now := time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC)
	mailer := &fakeMailer{}
	svc, err := NewService(Config{
		DB:     conn,
		Origin: "http://127.0.0.1:4199",
		Mailer: mailer,
		Now:    func() time.Time { return now },
	})
	require.NoError(tb, err)
	return svc, mailer, &now
}

func extractToken(tb testing.TB, rawLink string) string {
	tb.Helper()
	u, err := url.Parse(rawLink)
	require.NoError(tb, err)
	tok := u.Query().Get("token")
	require.NotEmpty(tb, tok)
	return tok
}

func TestService_EnsureUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "Editor@FOALK.co.jp", "admin")
	require.NoError(t, err)
	assert.Equal(t, "editor@foalk.co.jp", user.Email)
	assert.Equal(t, "admin", user.Role)

	// Calling again returns the existing user without duplicating.
	same, err := svc.EnsureUser(ctx, "editor@foalk.co.jp", "editor")
	require.NoError(t, err)
	assert.Equal(t, user.ID, same.ID)
}

func TestService_RequestMagicLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		email    string
		preCount int
		wantSent int
		wantErr  error
	}{
		"known user sends magic link": {
			email:    "editor@foalk.co.jp",
			wantSent: 1,
		},
		"unknown user succeeds silently": {
			email:    "unknown@example.com",
			wantSent: 0,
		},
		"rate limit exceeded": {
			email:    "editor@foalk.co.jp",
			preCount: rateLimitMax,
			wantErr:  ErrRateLimited,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, mailer, _ := testAuthService(t)
			_, err := svc.EnsureUser(ctx, "editor@foalk.co.jp", "editor")
			require.NoError(t, err)

			for range tt.preCount {
				require.NoError(t, svc.RequestMagicLink(ctx, tt.email))
			}

			err = svc.RequestMagicLink(ctx, tt.email)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, mailer.messages(), tt.wantSent)
		})
	}
}

func TestService_VerifyMagicLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		setup   func(t *testing.T, svc *Service, mailer *fakeMailer, now *time.Time) string
		wantErr error
	}{
		"valid token": {
			setup: func(t *testing.T, svc *Service, mailer *fakeMailer, _ *time.Time) string {
				require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
				return extractToken(t, mailer.messages()[0].link)
			},
		},
		"empty token": {
			setup:   func(*testing.T, *Service, *fakeMailer, *time.Time) string { return "" },
			wantErr: ErrInvalidToken,
		},
		"unknown token": {
			setup:   func(*testing.T, *Service, *fakeMailer, *time.Time) string { return "does-not-exist" },
			wantErr: ErrInvalidToken,
		},
		"expired token": {
			setup: func(t *testing.T, svc *Service, mailer *fakeMailer, now *time.Time) string {
				require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
				tok := extractToken(t, mailer.messages()[0].link)
				*now = now.Add(16 * time.Minute)
				return tok
			},
			wantErr: ErrInvalidToken,
		},
		"reused token": {
			setup: func(t *testing.T, svc *Service, mailer *fakeMailer, _ *time.Time) string {
				require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
				tok := extractToken(t, mailer.messages()[0].link)
				_, _, err := svc.VerifyMagicLink(ctx, tok)
				require.NoError(t, err)
				return tok
			},
			wantErr: ErrInvalidToken,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, mailer, now := testAuthService(t)
			user, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
			require.NoError(t, err)

			tok := tt.setup(t, svc, mailer, now)
			sess, gotUser, err := svc.VerifyMagicLink(ctx, tok)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotEmpty(t, sess)
			assert.Equal(t, user.ID, gotUser.ID)
		})
	}
}

func TestService_AuthenticateSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "s@foalk.co.jp", "admin")
	require.NoError(t, err)
	require.NoError(t, svc.RequestMagicLink(ctx, "s@foalk.co.jp"))
	sess, _, err := svc.VerifyMagicLink(ctx, extractToken(t, mailer.messages()[0].link))
	require.NoError(t, err)

	authed, err := svc.AuthenticateSession(ctx, sess)
	require.NoError(t, err)
	assert.Equal(t, user.Email, authed.Email)

	require.NoError(t, svc.RevokeSession(ctx, sess))
	_, err = svc.AuthenticateSession(ctx, sess)
	assert.ErrorIs(t, err, ErrUnauthorized)
}

func TestService_BeginPasskeyRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
	require.NoError(t, err)

	regID, regOpts, err := svc.BeginPasskeyRegistration(ctx, user)
	require.NoError(t, err)
	assert.NotEmpty(t, regID)
	assert.NotEmpty(t, regOpts.Response.Challenge)

	count, err := svc.PasskeyCount(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, count)
}

func TestService_BeginPasskeyLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	loginID, loginOpts, err := svc.BeginPasskeyLogin(ctx, "")
	require.NoError(t, err)
	assert.NotEmpty(t, loginID)
	assert.NotEmpty(t, loginOpts.Response.Challenge)
}

func TestService_SetAuthor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "hanako@example.com", "editor")
	require.NoError(t, err)
	other, err := svc.EnsureUser(ctx, "taro@example.com", "editor")
	require.NoError(t, err)

	require.NoError(t, svc.SetAuthor(ctx, user.ID, "hanako"))

	stored, err := svc.EnsureUser(ctx, "hanako@example.com", "editor")
	require.NoError(t, err)
	assert.Equal(t, "hanako", stored.Author)
	unchanged, err := svc.EnsureUser(ctx, other.Email, "editor")
	require.NoError(t, err)
	assert.Empty(t, unchanged.Author)

	require.NoError(t, svc.RequestMagicLink(ctx, user.Email))
	token, signedIn, err := svc.VerifyMagicLink(ctx, extractToken(t, mailer.messages()[0].link))
	require.NoError(t, err)
	assert.Equal(t, "hanako", signedIn.Author)
	session, err := svc.AuthenticateSession(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, "hanako", session.Author)
}
