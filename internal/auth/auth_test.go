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

func TestService_MagicLinkFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "Editor@FOALK.co.jp", "admin")
	require.NoError(t, err)
	assert.Equal(t, "editor@foalk.co.jp", user.Email)

	// Unknown email returns nil and sends no mail.
	require.NoError(t, svc.RequestMagicLink(ctx, "unknown@example.com"))
	assert.Empty(t, mailer.messages())

	// Known email receives a magic link.
	require.NoError(t, svc.RequestMagicLink(ctx, "editor@foalk.co.jp"))
	msgs := mailer.messages()
	require.Len(t, msgs, 1)
	tok := extractToken(t, msgs[0].link)

	// Verify creates a session.
	sess, gotUser, err := svc.VerifyMagicLink(ctx, tok)
	require.NoError(t, err)
	assert.Equal(t, user.ID, gotUser.ID)
	assert.NotEmpty(t, sess)

	// Reusing the same magic link fails.
	_, _, err = svc.VerifyMagicLink(ctx, tok)
	assert.ErrorIs(t, err, ErrInvalidToken)

	// Session authenticates and revokes cleanly.
	authed, err := svc.AuthenticateSession(ctx, sess)
	require.NoError(t, err)
	assert.Equal(t, user.Email, authed.Email)

	require.NoError(t, svc.RevokeSession(ctx, sess))
	_, err = svc.AuthenticateSession(ctx, sess)
	assert.ErrorIs(t, err, ErrUnauthorized)
}

func TestService_MagicLinkExpiryAndRateLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, now := testAuthService(t)
	_, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)

	// Issue one link and let it expire.
	require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
	tok := extractToken(t, mailer.messages()[0].link)
	*now = now.Add(16 * time.Minute)
	_, _, err = svc.VerifyMagicLink(ctx, tok)
	assert.ErrorIs(t, err, ErrInvalidToken)

	// Rate limit after 5 requests within 15 minutes.
	for range rateLimitMax {
		require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
	}
	err = svc.RequestMagicLink(ctx, "a@foalk.co.jp")
	assert.ErrorIs(t, err, ErrRateLimited)
}

func TestService_PasskeyBeginChallenges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
	require.NoError(t, err)

	regID, regOpts, err := svc.BeginPasskeyRegistration(ctx, user)
	require.NoError(t, err)
	assert.NotEmpty(t, regID)
	assert.NotEmpty(t, regOpts.Response.Challenge)

	loginID, loginOpts, err := svc.BeginPasskeyLogin(ctx, "")
	require.NoError(t, err)
	assert.NotEmpty(t, loginID)
	assert.NotEmpty(t, loginOpts.Response.Challenge)

	count, err := svc.PasskeyCount(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, count)
}
