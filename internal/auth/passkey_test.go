package auth

import (
	"cmp"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// registerPasskey puts a new passkey on user's account and returns it.
func registerPasskey(ctx context.Context, tb testing.TB, svc *Service, user *User, credID string) *fakeAuthenticator {
	tb.Helper()
	device := testAuthenticator(tb, credID)
	id, options, err := svc.BeginPasskeyRegistration(ctx, user)
	require.NoError(tb, err)
	require.NoError(tb, svc.FinishPasskeyRegistration(ctx, user, id, "", device.create(tb, options)))
	return device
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

func TestService_FinishPasskeyRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		name     string
		wantName string
	}{
		"named":      {name: "  Work laptop ", wantName: "Work laptop"},
		"blank name": {name: "  ", wantName: "Passkey"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, _, _ := testAuthService(t)
			user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
			require.NoError(t, err)

			id, options, err := svc.BeginPasskeyRegistration(ctx, user)
			require.NoError(t, err)
			response := testAuthenticator(t, "cred-1").create(t, options)
			require.NoError(t, svc.FinishPasskeyRegistration(ctx, user, id, tt.name, response))

			count, err := svc.PasskeyCount(ctx, user.ID)
			require.NoError(t, err)
			assert.Equal(t, 1, count)
			var stored string
			require.NoError(t, svc.db.QueryRowContext(ctx, `SELECT name FROM passkeys`).Scan(&stored))
			assert.Equal(t, tt.wantName, stored)
		})
	}
}

func TestService_FinishPasskeyRegistration_Rejects(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		// arrange changes what a valid registration would submit.
		arrange func(t *testing.T, svc *Service, r *registration)
		wantErr error // nil accepts any error
	}{
		"no challenge": {
			arrange: func(_ *testing.T, _ *Service, r *registration) { r.challengeID = "" },
			wantErr: ErrInvalidToken,
		},
		"unknown challenge": {
			arrange: func(_ *testing.T, _ *Service, r *registration) { r.challengeID = "unknown" },
			wantErr: ErrInvalidToken,
		},
		"expired challenge": {
			arrange: func(_ *testing.T, _ *Service, r *registration) {
				*r.now = r.now.Add(webauthnTTL + time.Second)
			},
			wantErr: ErrInvalidToken,
		},
		"login challenge": {
			arrange: func(t *testing.T, svc *Service, r *registration) {
				id, _, err := svc.BeginPasskeyLogin(ctx, "")
				require.NoError(t, err)
				r.challengeID = id
			},
			wantErr: ErrInvalidToken,
		},
		"challenge of another user": {
			arrange: func(t *testing.T, svc *Service, r *registration) {
				other, err := svc.EnsureUser(ctx, "other@foalk.co.jp", "editor")
				require.NoError(t, err)
				r.user = other
			},
			wantErr: ErrUnauthorized,
		},
		"another site's origin": {
			arrange: func(_ *testing.T, _ *Service, r *registration) { r.device.origin = "https://evil.example" },
		},
		"credential of another user": {
			arrange: func(t *testing.T, svc *Service, r *registration) {
				other, err := svc.EnsureUser(ctx, "other@foalk.co.jp", "editor")
				require.NoError(t, err)
				registerPasskey(ctx, t, svc, other, string(r.device.credID))
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, _, now := testAuthService(t)
			owner, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
			require.NoError(t, err)
			id, options, err := svc.BeginPasskeyRegistration(ctx, owner)
			require.NoError(t, err)

			r := &registration{user: owner, challengeID: id, device: testAuthenticator(t, "cred-1"), now: now}
			tt.arrange(t, svc, r)
			err = svc.FinishPasskeyRegistration(ctx, r.user, r.challengeID, "", r.device.create(t, options))
			require.Error(t, err)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			}

			count, err := svc.PasskeyCount(ctx, owner.ID)
			require.NoError(t, err)
			assert.Zero(t, count)
		})
	}
}

type registration struct {
	user        *User
	challengeID string
	device      *fakeAuthenticator
	now         *time.Time
}

func TestService_BeginPasskeyLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct {
		email       string
		wantAllowed int
		wantErr     error
	}{
		"no email is discoverable": {email: " "},
		"user with a passkey":      {email: " PK@foalk.co.jp", wantAllowed: 1},
		"user without a passkey":   {email: "none@foalk.co.jp", wantErr: ErrUnauthorized},
		"email without an account": {email: "unknown@foalk.co.jp", wantErr: ErrUnauthorized},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, _, _ := testAuthService(t)
			user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
			require.NoError(t, err)
			registerPasskey(ctx, t, svc, user, "cred-1")
			_, err = svc.EnsureUser(ctx, "none@foalk.co.jp", "editor")
			require.NoError(t, err)

			id, options, err := svc.BeginPasskeyLogin(ctx, tt.email)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotEmpty(t, id)
			assert.NotEmpty(t, options.Response.Challenge)
			assert.Len(t, options.Response.AllowedCredentials, tt.wantAllowed)
		})
	}
}

// Anyone may ask for a challenge, so those never used are not kept.
func TestService_BeginPasskeyLogin_DeletesExpiredChallenges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, now := testAuthService(t)
	_, _, err := svc.BeginPasskeyLogin(ctx, "")
	require.NoError(t, err)
	*now = now.Add(webauthnTTL + time.Second)
	_, _, err = svc.BeginPasskeyLogin(ctx, "")
	require.NoError(t, err)

	var kept int
	require.NoError(t, svc.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_sessions`).Scan(&kept))
	assert.Equal(t, 1, kept)
}

func TestService_FinishPasskeyLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tests := map[string]struct{ email string }{
		"by email":     {email: "pk@foalk.co.jp"},
		"discoverable": {},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, _, _ := testAuthService(t)
			_, err := svc.EnsureUser(ctx, "other@foalk.co.jp", "editor")
			require.NoError(t, err)
			user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
			require.NoError(t, err)
			device := registerPasskey(ctx, t, svc, user, "cred-1")

			id, options, err := svc.BeginPasskeyLogin(ctx, tt.email)
			require.NoError(t, err)
			token, signedIn, err := svc.FinishPasskeyLogin(ctx, id, device.get(t, options))
			require.NoError(t, err)
			assert.Equal(t, user, signedIn)

			authed, err := svc.AuthenticateSession(ctx, token)
			require.NoError(t, err)
			assert.Equal(t, user, authed)

			// The stored signature counter follows the device's.
			stored, err := svc.loadWebAuthnUser(ctx, user)
			require.NoError(t, err)
			require.Len(t, stored.creds, 1)
			assert.Equal(t, device.signCount, stored.creds[0].Authenticator.SignCount)
		})
	}
}

type login struct {
	challengeID string
	device      *fakeAuthenticator
	now         *time.Time
}

func TestService_FinishPasskeyLogin_Rejects(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const email = "pk@foalk.co.jp"
	tests := map[string]struct {
		email string // empty for a discoverable login
		// arrange changes what a valid login would submit.
		arrange func(t *testing.T, svc *Service, l *login)
		wantErr error // nil accepts any error
	}{
		"no challenge": {
			email:   email,
			arrange: func(_ *testing.T, _ *Service, l *login) { l.challengeID = "" },
			wantErr: ErrInvalidToken,
		},
		"expired challenge": {
			email:   email,
			arrange: func(_ *testing.T, _ *Service, l *login) { *l.now = l.now.Add(webauthnTTL + time.Second) },
			wantErr: ErrInvalidToken,
		},
		"registration challenge": {
			email: email,
			arrange: func(t *testing.T, svc *Service, l *login) {
				user, err := svc.userByEmail(ctx, email)
				require.NoError(t, err)
				l.challengeID, _, err = svc.BeginPasskeyRegistration(ctx, user)
				require.NoError(t, err)
			},
			wantErr: ErrInvalidToken,
		},
		"challenge that cannot be used up": {
			email: email,
			arrange: func(t *testing.T, svc *Service, _ *login) {
				_, err := svc.db.ExecContext(ctx, `CREATE TRIGGER keep BEFORE DELETE ON webauthn_sessions
					BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
				require.NoError(t, err)
			},
		},
		"account deleted since": {
			email: email,
			arrange: func(t *testing.T, svc *Service, _ *login) {
				_, err := svc.db.ExecContext(ctx, `DELETE FROM users`)
				require.NoError(t, err)
			},
			wantErr: ErrUnauthorized,
		},
		"account deleted since, discoverable": {
			arrange: func(t *testing.T, svc *Service, _ *login) {
				_, err := svc.db.ExecContext(ctx, `DELETE FROM users`)
				require.NoError(t, err)
			},
		},
		"passkey of another user": {
			email: email,
			arrange: func(t *testing.T, svc *Service, l *login) {
				other, err := svc.EnsureUser(ctx, "other@foalk.co.jp", "editor")
				require.NoError(t, err)
				l.device = registerPasskey(ctx, t, svc, other, "cred-2")
			},
		},
		"another key": {
			email: email,
			arrange: func(t *testing.T, _ *Service, l *login) {
				l.device.key = testAuthenticator(t, "").key
			},
		},
		"another key, discoverable": {
			arrange: func(t *testing.T, _ *Service, l *login) {
				l.device.key = testAuthenticator(t, "").key
			},
		},
		"another site's origin": {
			email:   email,
			arrange: func(_ *testing.T, _ *Service, l *login) { l.device.origin = "https://evil.example" },
		},
		"another relying party": {
			email:   email,
			arrange: func(_ *testing.T, _ *Service, l *login) { l.device.rpID = "evil.example" },
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc, _, now := testAuthService(t)
			user, err := svc.EnsureUser(ctx, email, "admin")
			require.NoError(t, err)
			device := registerPasskey(ctx, t, svc, user, "cred-1")
			id, options, err := svc.BeginPasskeyLogin(ctx, tt.email)
			require.NoError(t, err)

			l := &login{challengeID: id, device: device, now: now}
			tt.arrange(t, svc, l)
			token, signedIn, err := svc.FinishPasskeyLogin(ctx, l.challengeID, l.device.get(t, options))
			require.Error(t, err)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			}
			assert.Empty(t, token)
			assert.Nil(t, signedIn)
		})
	}
}

func TestService_FinishPasskeyLogin_LookupFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, email := range []string{"pk@foalk.co.jp", ""} {
		for _, table := range []string{"users", "passkeys"} {
			t.Run(table+" for "+cmp.Or(email, "any account"), func(t *testing.T) {
				svc, _, _ := testAuthService(t)
				user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
				require.NoError(t, err)
				device := registerPasskey(ctx, t, svc, user, "cred-1")
				id, options, err := svc.BeginPasskeyLogin(ctx, email)
				require.NoError(t, err)
				_, err = svc.db.ExecContext(ctx, `ALTER TABLE `+table+` RENAME TO unreadable`)
				require.NoError(t, err)

				_, _, err = svc.FinishPasskeyLogin(ctx, id, device.get(t, options))
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrUnauthorized)
			})
		}
	}
}

func TestService_FinishPasskeyLogin_ChallengeIsSingleUse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
	require.NoError(t, err)
	device := registerPasskey(ctx, t, svc, user, "cred-1")
	id, options, err := svc.BeginPasskeyLogin(ctx, user.Email)
	require.NoError(t, err)

	// Even a failed attempt uses the challenge up.
	device.origin = "https://evil.example"
	_, _, err = svc.FinishPasskeyLogin(ctx, id, device.get(t, options))
	require.Error(t, err)

	device.origin = testOrigin
	_, _, err = svc.FinishPasskeyLogin(ctx, id, device.get(t, options))
	assert.ErrorIs(t, err, ErrInvalidToken)
}

func TestService_FinishPasskeyLogin_ConcurrentReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	svc, _, _ := testAuthService(t)
	user, err := svc.EnsureUser(ctx, "pk@foalk.co.jp", "admin")
	require.NoError(t, err)
	device := registerPasskey(ctx, t, svc, user, "cred-1")

	// A race does not show every time, so it is run repeatedly.
	for range 20 {
		id, options, err := svc.BeginPasskeyLogin(ctx, user.Email)
		require.NoError(t, err)
		requests := make([]*http.Request, 8)
		for i := range requests {
			requests[i] = device.get(t, options)
		}
		succeeded := countConcurrentSuccesses(t, len(requests), ErrInvalidToken, func(i int) error {
			_, _, err := svc.FinishPasskeyLogin(ctx, id, requests[i])
			return err
		})
		require.Equal(t, 1, succeeded)
	}
}
