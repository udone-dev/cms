package auth

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/db"
)

const testOrigin = "http://127.0.0.1:4199"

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
		Origin: testOrigin,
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

// countConcurrentSuccesses runs call n times at once and returns how many succeeded; the
// others must fail with wantErr.
func countConcurrentSuccesses(tb testing.TB, n int, wantErr error, call func(i int) error) int {
	tb.Helper()
	errs := make(chan error, n)
	for i := range n {
		go func() { errs <- call(i) }()
	}
	succeeded := 0
	for range n {
		if err := <-errs; err == nil {
			succeeded++
		} else {
			assert.ErrorIs(tb, err, wantErr)
		}
	}
	return succeeded
}

func TestNewService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := db.Open(ctx, ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })

	tests := map[string]struct {
		cfg      Config
		wantRPID string
		wantErr  bool
	}{
		"domain":             {cfg: Config{DB: conn, Origin: "https://cms.example.com"}, wantRPID: "cms.example.com"},
		"IP address":         {cfg: Config{DB: conn, Origin: "http://127.0.0.1:4199"}, wantRPID: "localhost"},
		"RPID given":         {cfg: Config{DB: conn, Origin: "https://cms.example.com", RPID: "example.com"}, wantRPID: "example.com"},
		"no database":        {cfg: Config{Origin: "https://cms.example.com"}, wantErr: true},
		"no origin":          {cfg: Config{DB: conn}, wantErr: true},
		"unparseable origin": {cfg: Config{DB: conn, Origin: "http://[::1"}, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, err := NewService(tt.cfg)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			_, options, err := svc.BeginPasskeyLogin(ctx, "")
			require.NoError(t, err)
			assert.Equal(t, tt.wantRPID, options.Response.RelyingPartyID)
		})
	}
}

func TestService_EnsureUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		email     string
		role      string
		wantEmail string
		wantRole  string
		wantErr   bool
	}{
		"normalizes the email": {email: " Editor@FOALK.co.jp ", role: "admin", wantEmail: "editor@foalk.co.jp", wantRole: "admin"},
		"default role":         {email: "a@foalk.co.jp", wantEmail: "a@foalk.co.jp", wantRole: "editor"},
		"empty email":          {email: " ", wantErr: true},
		"not an email":         {email: "editor", wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, _, _ := testAuthService(t)
			user, err := svc.EnsureUser(ctx, tt.email, tt.role)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantEmail, user.Email)
			assert.Equal(t, tt.wantRole, user.Role)
		})
	}
}

func TestService_EnsureUser_Existing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "editor@foalk.co.jp", "editor")
	require.NoError(t, err)

	// Inviting an account again neither duplicates it nor changes its role.
	same, err := svc.EnsureUser(ctx, "Editor@foalk.co.jp", "admin")
	require.NoError(t, err)
	assert.Equal(t, user, same)
}

func TestService_RequestMagicLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		email    string
		preEmail string // defaults to email
		preCount int
		wantSent int
		wantErr  error
		// anyErr accepts an error that has no sentinel.
		anyErr bool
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
		"rate limit ignores case and spaces": {
			email:    " Editor@FOALK.co.jp",
			preEmail: "editor@foalk.co.jp",
			preCount: rateLimitMax,
			wantErr:  ErrRateLimited,
		},
		"rate limit covers unknown users": {
			email:    "unknown@example.com",
			preCount: rateLimitMax,
			wantErr:  ErrRateLimited,
		},
		"rate limit of another user": {
			email:    "editor@foalk.co.jp",
			preEmail: "other@foalk.co.jp",
			preCount: rateLimitMax,
			wantSent: 1,
		},
		"empty email":  {email: " ", anyErr: true},
		"not an email": {email: "editor", anyErr: true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, mailer, _ := testAuthService(t)
			_, err := svc.EnsureUser(ctx, "editor@foalk.co.jp", "editor")
			require.NoError(t, err)

			preEmail := cmp.Or(tt.preEmail, tt.email)
			for range tt.preCount {
				require.NoError(t, svc.RequestMagicLink(ctx, preEmail))
			}
			before := len(mailer.messages())

			err = svc.RequestMagicLink(ctx, tt.email)
			if tt.anyErr {
				assert.Error(t, err)
				return
			}
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, mailer.messages(), before+tt.wantSent)
		})
	}
}

func TestService_RequestMagicLink_Link(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := db.Open(ctx, ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })
	mailer := &fakeMailer{}
	svc, err := NewService(Config{DB: conn, Origin: "https://cms.example.com/", Mailer: mailer})
	require.NoError(t, err)
	_, err = svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)

	require.NoError(t, svc.RequestMagicLink(ctx, " A@foalk.co.jp"))
	require.Len(t, mailer.messages(), 1)
	mail := mailer.messages()[0]
	assert.Equal(t, "a@foalk.co.jp", mail.email)
	assert.Equal(t, "https://cms.example.com/api/auth/verify?token="+extractToken(t, mail.link), mail.link)
}

func TestService_RequestMagicLink_DeliveryFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	_, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)
	mailer.err = errors.New("mail server down")

	assert.ErrorIs(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"), mailer.err)
}

func TestService_RequestMagicLink_RateLimitSlides(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, now := testAuthService(t)
	const email = "a@foalk.co.jp"
	require.NoError(t, svc.RequestMagicLink(ctx, email))
	*now = now.Add(time.Minute)
	for range rateLimitMax - 1 {
		require.NoError(t, svc.RequestMagicLink(ctx, email))
	}
	require.ErrorIs(t, svc.RequestMagicLink(ctx, email), ErrRateLimited)

	// Only the first request has left the window, so there is room for only one more.
	*now = now.Add(rateLimitSpan - time.Minute)
	require.NoError(t, svc.RequestMagicLink(ctx, email))
	assert.ErrorIs(t, svc.RequestMagicLink(ctx, email), ErrRateLimited)
}

// Anyone may ask for any address, so those of long ago are not kept.
func TestService_RequestMagicLink_ForgetsOldRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, now := testAuthService(t)
	require.NoError(t, svc.RequestMagicLink(ctx, "a@example.com"))
	require.NoError(t, svc.RequestMagicLink(ctx, "b@example.com"))
	*now = now.Add(rateLimitSpan)
	require.NoError(t, svc.RequestMagicLink(ctx, "c@example.com"))

	assert.Len(t, svc.rates, 1)
}

func TestService_DeletesExpiredLinksAndSessions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, now := testAuthService(t)
	_, err := svc.EnsureUser(ctx, "a@example.com", "editor")
	require.NoError(t, err)
	for i := range 2 {
		require.NoError(t, svc.RequestMagicLink(ctx, "a@example.com"))
		_, _, err = svc.VerifyMagicLink(ctx, extractToken(t, mailer.messages()[i].link))
		require.NoError(t, err)
		if i == 0 {
			*now = now.Add(sessionTTL + time.Second)
		}
	}

	var links, sessions int
	require.NoError(t, svc.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM magic_links), (SELECT COUNT(*) FROM sessions)`).Scan(&links, &sessions))
	assert.Equal(t, 1, links)
	assert.Equal(t, 1, sessions)
}

func TestService_RequestMagicLink_ConcurrentRateLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	allowed := countConcurrentSuccesses(t, 4*rateLimitMax, ErrRateLimited, func(int) error {
		return svc.RequestMagicLink(ctx, "a@foalk.co.jp")
	})
	assert.Equal(t, rateLimitMax, allowed)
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
				*now = now.Add(magicLinkTTL + time.Second)
				return tok
			},
			wantErr: ErrInvalidToken,
		},
		"token at its expiry": {
			setup: func(t *testing.T, svc *Service, mailer *fakeMailer, now *time.Time) string {
				require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
				*now = now.Add(magicLinkTTL)
				return extractToken(t, mailer.messages()[0].link)
			},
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

func TestService_VerifyMagicLink_ConcurrentReuse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	_, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)
	require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
	token := extractToken(t, mailer.messages()[0].link)

	succeeded := countConcurrentSuccesses(t, 8, ErrInvalidToken, func(int) error {
		_, _, err := svc.VerifyMagicLink(ctx, token)
		return err
	})
	assert.Equal(t, 1, succeeded)
}

func TestService_VerifyMagicLink_FailureKeepsLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	_, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)
	require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
	token := extractToken(t, mailer.messages()[0].link)

	_, err = svc.db.ExecContext(ctx, `CREATE TRIGGER full BEFORE INSERT ON sessions
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	require.NoError(t, err)
	_, _, err = svc.VerifyMagicLink(ctx, token)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrInvalidToken)

	// The link was not used up by a sign-in that did not happen.
	_, err = svc.db.ExecContext(ctx, `DROP TRIGGER full`)
	require.NoError(t, err)
	_, _, err = svc.VerifyMagicLink(ctx, token)
	assert.NoError(t, err)
}

// Reading the database must not be enough to sign in.
func TestService_StoresOnlyTokenHashes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	_, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)
	require.NoError(t, svc.RequestMagicLink(ctx, "a@foalk.co.jp"))
	link := extractToken(t, mailer.messages()[0].link)
	var storedLink, storedSession string
	require.NoError(t, svc.db.QueryRowContext(ctx, `SELECT token_hash FROM magic_links`).Scan(&storedLink))
	_, _, err = svc.VerifyMagicLink(ctx, storedLink)
	assert.ErrorIs(t, err, ErrInvalidToken)

	_, _, err = svc.VerifyMagicLink(ctx, link)
	require.NoError(t, err)
	require.NoError(t, svc.db.QueryRowContext(ctx, `SELECT token_hash FROM sessions`).Scan(&storedSession))
	_, err = svc.AuthenticateSession(ctx, storedSession)
	assert.ErrorIs(t, err, ErrUnauthorized)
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

func TestService_AuthenticateSession_Rejects(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, now := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "s@foalk.co.jp", "admin")
	require.NoError(t, err)
	token, err := svc.createSession(ctx, svc.db, user.ID)
	require.NoError(t, err)

	_, err = svc.AuthenticateSession(ctx, "")
	assert.ErrorIs(t, err, ErrUnauthorized)
	_, err = svc.AuthenticateSession(ctx, "unknown")
	assert.ErrorIs(t, err, ErrUnauthorized)

	*now = now.Add(sessionTTL)
	_, err = svc.AuthenticateSession(ctx, token)
	require.NoError(t, err)
	*now = now.Add(time.Second)
	_, err = svc.AuthenticateSession(ctx, token)
	assert.ErrorIs(t, err, ErrUnauthorized)
}

func TestService_RevokeSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "s@foalk.co.jp", "admin")
	require.NoError(t, err)
	laptop, err := svc.createSession(ctx, svc.db, user.ID)
	require.NoError(t, err)
	phone, err := svc.createSession(ctx, svc.db, user.ID)
	require.NoError(t, err)

	require.NoError(t, svc.RevokeSession(ctx, ""))
	require.NoError(t, svc.RevokeSession(ctx, laptop))
	require.NoError(t, svc.RevokeSession(ctx, laptop)) // signing out twice is fine

	_, err = svc.AuthenticateSession(ctx, laptop)
	assert.ErrorIs(t, err, ErrUnauthorized)
	_, err = svc.AuthenticateSession(ctx, phone)
	assert.NoError(t, err)
}

// A broken database must neither let anyone in nor look like bad credentials.
func TestService_DatabaseFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, mailer, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "a@foalk.co.jp", "editor")
	require.NoError(t, err)
	require.NoError(t, svc.db.Close())

	_, ensureErr := svc.EnsureUser(ctx, user.Email, "editor")
	_, _, verifyErr := svc.VerifyMagicLink(ctx, "token")
	_, sessionErr := svc.AuthenticateSession(ctx, "token")
	_, countErr := svc.PasskeyCount(ctx, user.ID)
	_, _, beginRegistrationErr := svc.BeginPasskeyRegistration(ctx, user)
	_, _, beginLoginErr := svc.BeginPasskeyLogin(ctx, user.Email)
	_, _, beginDiscoverableErr := svc.BeginPasskeyLogin(ctx, "")
	_, _, finishLoginErr := svc.FinishPasskeyLogin(ctx, "challenge", nil)
	for name, err := range map[string]error{
		"EnsureUser":                     ensureErr,
		"SetAuthor":                      svc.SetAuthor(ctx, user.ID, "a"),
		"RequestMagicLink":               svc.RequestMagicLink(ctx, user.Email),
		"VerifyMagicLink":                verifyErr,
		"AuthenticateSession":            sessionErr,
		"RevokeSession":                  svc.RevokeSession(ctx, "token"),
		"PasskeyCount":                   countErr,
		"BeginPasskeyRegistration":       beginRegistrationErr,
		"FinishPasskeyRegistration":      svc.FinishPasskeyRegistration(ctx, user, "challenge", "", nil),
		"BeginPasskeyLogin":              beginLoginErr,
		"BeginPasskeyLogin discoverable": beginDiscoverableErr,
		"FinishPasskeyLogin":             finishLoginErr,
	} {
		t.Run(name, func(t *testing.T) {
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrUnauthorized)
			assert.NotErrorIs(t, err, ErrInvalidToken)
		})
	}
	assert.Empty(t, mailer.messages())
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
