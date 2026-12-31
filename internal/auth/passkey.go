package auth

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

type waUser struct {
	user  *User
	creds []webauthn.Credential
}

var _ webauthn.User = (*waUser)(nil)

func (u *waUser) WebAuthnID() []byte                         { return []byte(u.user.ID) }
func (u *waUser) WebAuthnName() string                       { return u.user.Email }
func (u *waUser) WebAuthnDisplayName() string                { return u.user.Email }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// BeginPasskeyRegistration starts WebAuthn credential registration for user.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, user *User) (string, *protocol.CredentialCreation, error) {
	waU, err := s.loadWebAuthnUser(ctx, user)
	if err != nil {
		return "", nil, err
	}
	options, sessionData, err := s.webauthn.BeginRegistration(waU)
	if err != nil {
		return "", nil, fmt.Errorf("auth: begin passkey registration: %w", err)
	}
	challengeID, err := s.saveWebAuthnSession(ctx, user.ID, "register", sessionData)
	if err != nil {
		return "", nil, err
	}
	return challengeID, options, nil
}

// FinishPasskeyRegistration verifies and stores a newly registered passkey credential.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, user *User, challengeID, name string, r *http.Request) error {
	sessionData, storedUserID, err := s.consumeWebAuthnSession(ctx, challengeID, "register")
	if err != nil {
		return err
	}
	if storedUserID != user.ID {
		return ErrUnauthorized
	}
	waU, err := s.loadWebAuthnUser(ctx, user)
	if err != nil {
		return err
	}
	cred, err := s.webauthn.FinishRegistration(waU, *sessionData, r)
	if err != nil {
		return fmt.Errorf("%w: passkey registration: %w", ErrUnauthorized, err)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("auth: marshal credential: %w", err)
	}
	name = cmp.Or(strings.TrimSpace(name), "Passkey")
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO passkeys (credential_id, user_id, data_json, name, created_at) VALUES (?, ?, ?, ?, ?)`,
		cred.ID, user.ID, string(credJSON), name, s.now().Unix(),
	); err != nil {
		return fmt.Errorf("auth: store passkey: %w", err)
	}
	return nil
}

// BeginPasskeyLogin starts WebAuthn assertion login. If email is empty, a discoverable
// login challenge is returned.
func (s *Service) BeginPasskeyLogin(ctx context.Context, email string) (string, *protocol.CredentialAssertion, error) {
	normalized := normalizeEmail(email)
	if normalized == "" {
		options, sessionData, err := s.webauthn.BeginDiscoverableLogin()
		if err != nil {
			return "", nil, fmt.Errorf("auth: begin discoverable passkey login: %w", err)
		}
		challengeID, err := s.saveWebAuthnSession(ctx, "", "login", sessionData)
		if err != nil {
			return "", nil, err
		}
		return challengeID, options, nil
	}

	u, err := s.userByEmail(ctx, normalized)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, ErrUnauthorized
		}
		return "", nil, fmt.Errorf("auth: lookup user: %w", err)
	}
	waU, err := s.loadWebAuthnUser(ctx, u)
	if err != nil {
		return "", nil, err
	}
	if len(waU.creds) == 0 {
		return "", nil, ErrUnauthorized
	}
	options, sessionData, err := s.webauthn.BeginLogin(waU)
	if err != nil {
		return "", nil, fmt.Errorf("auth: begin passkey login: %w", err)
	}
	challengeID, err := s.saveWebAuthnSession(ctx, u.ID, "login", sessionData)
	if err != nil {
		return "", nil, err
	}
	return challengeID, options, nil
}

// FinishPasskeyLogin verifies a WebAuthn assertion and issues a session token.
func (s *Service) FinishPasskeyLogin(ctx context.Context, challengeID string, r *http.Request) (string, *User, error) {
	sessionData, storedUserID, err := s.consumeWebAuthnSession(ctx, challengeID, "login")
	if err != nil {
		return "", nil, err
	}

	var matchedUser *User
	var cred *webauthn.Credential
	if storedUserID == "" {
		var dbErr error // which the library would report as a wrong passkey
		cred, err = s.webauthn.FinishDiscoverableLogin(func(_, userHandle []byte) (webauthn.User, error) {
			u, loadErr := s.userByID(ctx, string(userHandle))
			if loadErr != nil {
				if !errors.Is(loadErr, sql.ErrNoRows) {
					dbErr = fmt.Errorf("auth: lookup user: %w", loadErr)
				}
				return nil, loadErr
			}
			matchedUser = u
			waU, loadErr := s.loadWebAuthnUser(ctx, u)
			dbErr = loadErr
			return waU, loadErr
		}, *sessionData, r)
		if dbErr != nil {
			return "", nil, dbErr
		}
		if err != nil {
			return "", nil, fmt.Errorf("%w: passkey login: %w", ErrUnauthorized, err)
		}
	} else {
		matchedUser, err = s.userByID(ctx, storedUserID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", nil, ErrUnauthorized
			}
			return "", nil, fmt.Errorf("auth: lookup user: %w", err)
		}
		waU, loadErr := s.loadWebAuthnUser(ctx, matchedUser)
		if loadErr != nil {
			return "", nil, loadErr
		}
		cred, err = s.webauthn.FinishLogin(waU, *sessionData, r)
		if err != nil {
			return "", nil, fmt.Errorf("%w: passkey login: %w", ErrUnauthorized, err)
		}
	}

	credJSON, err := json.Marshal(cred)
	if err == nil {
		_, err = s.db.ExecContext(ctx,
			`UPDATE passkeys SET data_json = ? WHERE credential_id = ?`,
			string(credJSON), cred.ID,
		)
	}
	if err != nil {
		s.logger.Warn("update passkey sign count failed", "err", err)
	}

	sessionToken, err := s.createSession(ctx, s.db, matchedUser.ID)
	if err != nil {
		return "", nil, err
	}
	return sessionToken, matchedUser, nil
}

func (s *Service) loadWebAuthnUser(ctx context.Context, user *User) (*waUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data_json FROM passkeys WHERE user_id = ?`, user.ID)
	if err != nil {
		return nil, fmt.Errorf("auth: load passkeys: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			s.logger.Warn("close passkey rows failed", "err", closeErr)
		}
	}()

	var creds []webauthn.Credential
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("auth: scan passkey: %w", err)
		}
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, fmt.Errorf("auth: unmarshal passkey: %w", err)
		}
		creds = append(creds, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: iterate passkeys: %w", err)
	}
	return &waUser{user: user, creds: creds}, nil
}

func (s *Service) saveWebAuthnSession(ctx context.Context, userID, kind string, data *webauthn.SessionData) (string, error) {
	id := randomToken(24)
	raw, err := json.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("auth: marshal webauthn session: %w", err)
	}
	// Anyone may ask for a challenge and not use it, so they must not pile up.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM webauthn_sessions WHERE expires_at < ?`, s.now().Unix()); err != nil {
		return "", fmt.Errorf("auth: delete expired webauthn sessions: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO webauthn_sessions (id, user_id, kind, data_json, expires_at) VALUES (?, ?, ?, ?, ?)`,
		id, userID, kind, string(raw), s.now().Add(webauthnTTL).Unix(),
	); err != nil {
		return "", fmt.Errorf("auth: store webauthn session: %w", err)
	}
	return id, nil
}

func (s *Service) consumeWebAuthnSession(ctx context.Context, id, kind string) (*webauthn.SessionData, string, error) {
	if id == "" {
		return nil, "", ErrInvalidToken
	}
	var userID, storedKind, raw string
	var expiresAt int64
	// One statement reads and deletes, so racing requests cannot both use a challenge.
	err := s.db.QueryRowContext(ctx,
		`DELETE FROM webauthn_sessions WHERE id = ? RETURNING user_id, kind, data_json, expires_at`,
		id,
	).Scan(&userID, &storedKind, &raw, &expiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrInvalidToken
		}
		return nil, "", fmt.Errorf("auth: consume webauthn session: %w", err)
	}
	if storedKind != kind || s.now().Unix() > expiresAt {
		return nil, "", ErrInvalidToken
	}
	var data webauthn.SessionData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, "", fmt.Errorf("auth: unmarshal webauthn session: %w", err)
	}
	return &data, userID, nil
}
