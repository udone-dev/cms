package server

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/go-webauthn/webauthn/protocol"

	"github.com/udone-dev/cms/internal/auth"
)

const (
	fakeRegisterChallenge = "register-challenge"
	fakeLoginChallenge    = "login-challenge"
)

// fakeAuth has one account with one session. err fails every operation but
// AuthenticateSession, which sessionErr fails, so that a signed-in request can
// reach an operation that fails.
type fakeAuth struct {
	user       *auth.User
	token      string // of the session; "" is that there is none
	linkToken  string // of the magic link that was sent
	passkeys   []string
	err        error
	sessionErr error
}

var _ authService = (*fakeAuth)(nil)

func (f *fakeAuth) EnsureUser(_ context.Context, email, role string) (*auth.User, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &auth.User{ID: "invited", Email: email, Role: role}, nil
}

func (f *fakeAuth) RequestMagicLink(_ context.Context, _ string) error {
	return f.err
}

func (f *fakeAuth) VerifyMagicLink(_ context.Context, rawToken string) (string, *auth.User, error) {
	if f.err != nil {
		return "", nil, f.err
	}
	if rawToken == "" || rawToken != f.linkToken {
		return "", nil, auth.ErrInvalidToken
	}
	return f.token, f.user, nil
}

func (f *fakeAuth) AuthenticateSession(_ context.Context, rawToken string) (*auth.User, error) {
	if f.sessionErr != nil {
		return nil, f.sessionErr
	}
	if rawToken == "" || rawToken != f.token {
		return nil, auth.ErrUnauthorized
	}
	return f.user, nil
}

func (f *fakeAuth) RevokeSession(_ context.Context, rawToken string) error {
	if f.err != nil {
		return f.err
	}
	if rawToken == f.token {
		f.token = ""
	}
	return nil
}

func (f *fakeAuth) SetAuthor(_ context.Context, _, author string) error {
	if f.err != nil {
		return f.err
	}
	f.user.Author = author
	return nil
}

func (f *fakeAuth) PasskeyCount(_ context.Context, _ string) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	return len(f.passkeys), nil
}

func (f *fakeAuth) BeginPasskeyRegistration(_ context.Context, _ *auth.User) (string, *protocol.CredentialCreation, error) {
	if f.err != nil {
		return "", nil, f.err
	}
	return fakeRegisterChallenge, &protocol.CredentialCreation{}, nil
}

func (f *fakeAuth) FinishPasskeyRegistration(_ context.Context, _ *auth.User, challengeID, name string, r *http.Request) error {
	if err := f.finishPasskey(challengeID, fakeRegisterChallenge, r); err != nil {
		return err
	}
	f.passkeys = append(f.passkeys, name)
	return nil
}

func (f *fakeAuth) BeginPasskeyLogin(_ context.Context, _ string) (string, *protocol.CredentialAssertion, error) {
	if f.err != nil {
		return "", nil, f.err
	}
	return fakeLoginChallenge, &protocol.CredentialAssertion{}, nil
}

func (f *fakeAuth) FinishPasskeyLogin(_ context.Context, challengeID string, r *http.Request) (string, *auth.User, error) {
	if err := f.finishPasskey(challengeID, fakeLoginChallenge, r); err != nil {
		return "", nil, err
	}
	return f.token, f.user, nil
}

// finishPasskey reads the whole body, as the WebAuthn library does.
func (f *fakeAuth) finishPasskey(challengeID, want string, r *http.Request) error {
	if f.err != nil {
		return f.err
	}
	if challengeID != want {
		return auth.ErrInvalidToken
	}
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		return fmt.Errorf("%w: %w", auth.ErrUnauthorized, err)
	}
	return nil
}
