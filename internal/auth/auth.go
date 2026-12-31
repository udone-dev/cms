// Package auth provides magic-link, session, and WebAuthn passkey authentication.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// Sentinel errors returned by Service operations.
var (
	ErrUnauthorized = errors.New("auth: unauthorized")
	ErrInvalidToken = errors.New("auth: invalid or expired token")
	ErrRateLimited  = errors.New("auth: too many requests")
)

const (
	magicLinkTTL  = 15 * time.Minute
	sessionTTL    = 7 * 24 * time.Hour
	webauthnTTL   = 5 * time.Minute
	rateLimitMax  = 5
	rateLimitSpan = 15 * time.Minute
)

// User represents an authenticated CMS editor or administrator.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
	// Author is the config's author this account writes as, or empty.
	Author    string `json:"author"`
	CreatedAt int64  `json:"createdAt"`
}

// Config configures the authentication Service.
type Config struct {
	DB            *sql.DB
	Origin        string
	RPID          string
	RPDisplayName string
	Mailer        Mailer
	Logger        *slog.Logger
	Now           func() time.Time
}

// Service manages users, magic-link tokens, sessions, and WebAuthn passkeys.
type Service struct {
	db       *sql.DB
	origin   string
	webauthn *webauthn.WebAuthn
	mailer   Mailer
	logger   *slog.Logger
	now      func() time.Time

	rateMu sync.Mutex
	rates  map[string][]time.Time
	// ratesSwept is when addresses not asked for lately were last dropped from rates.
	ratesSwept time.Time
}

// NewService initializes a Service with SQLite storage and WebAuthn configuration.
func NewService(cfg Config) (*Service, error) {
	if cfg.DB == nil {
		return nil, fmt.Errorf("auth: db must not be nil")
	}
	if cfg.Origin == "" {
		return nil, fmt.Errorf("auth: origin must not be empty")
	}
	origin := strings.TrimRight(cfg.Origin, "/")
	parsed, err := url.Parse(cfg.Origin)
	if err != nil {
		return nil, fmt.Errorf("auth: parse origin %q: %w", cfg.Origin, err)
	}
	rpID := cfg.RPID
	if rpID == "" {
		rpID = parsed.Hostname()
		if net.ParseIP(rpID) != nil {
			// WebAuthn requires RPID to be a domain name, never a raw IP address.
			rpID = "localhost"
		}
	}
	displayName := cfg.RPDisplayName
	if displayName == "" {
		displayName = "Udone CMS"
	}

	wa, err := webauthn.New(&webauthn.Config{
		RPDisplayName: displayName,
		RPID:          rpID,
		RPOrigins:     []string{origin},
	})
	if err != nil {
		return nil, fmt.Errorf("auth: init webauthn: %w", err)
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	mailer := cfg.Mailer
	if mailer == nil {
		mailer = &LogMailer{Logger: logger}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Service{
		db:       cfg.DB,
		origin:   origin,
		webauthn: wa,
		mailer:   mailer,
		logger:   logger,
		now:      nowFn,
		rates:    make(map[string][]time.Time),
	}, nil
}

// EnsureUser inserts a user for email if absent and returns the stored User.
func (s *Service) EnsureUser(ctx context.Context, email, role string) (*User, error) {
	normalized := normalizeEmail(email)
	if !strings.Contains(normalized, "@") {
		return nil, fmt.Errorf("auth: invalid email %q", email)
	}
	if role == "" {
		role = "editor"
	}

	existing, err := s.userByEmail(ctx, normalized)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("auth: query user: %w", err)
	}

	u := &User{
		ID:        randomToken(16),
		Email:     normalized,
		Role:      role,
		CreatedAt: s.now().Unix(),
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, email, role, created_at) VALUES (?, ?, ?, ?)`,
		u.ID, u.Email, u.Role, u.CreatedAt,
	); err != nil {
		return nil, fmt.Errorf("auth: insert user: %w", err)
	}
	return u, nil
}

// SetAuthor records which of the config's authors an account writes as; an empty
// author clears it.
func (s *Service) SetAuthor(ctx context.Context, userID, author string) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET author = ? WHERE id = ?`,
		author, userID,
	); err != nil {
		return fmt.Errorf("auth: set author: %w", err)
	}
	return nil
}

// RequestMagicLink issues a single-use magic link for email if the user exists.
// Unknown emails return nil to avoid account enumeration.
func (s *Service) RequestMagicLink(ctx context.Context, email string) error {
	normalized := normalizeEmail(email)
	if !strings.Contains(normalized, "@") {
		return fmt.Errorf("auth: invalid email")
	}
	if !s.allowRate(normalized) {
		return ErrRateLimited
	}

	u, err := s.userByEmail(ctx, normalized)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("auth: lookup user: %w", err)
	}

	rawToken := randomToken(32)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM magic_links WHERE expires_at < ?`, s.now().Unix()); err != nil {
		return fmt.Errorf("auth: delete expired magic links: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO magic_links (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		hashToken(rawToken), u.ID, s.now().Add(magicLinkTTL).Unix(),
	); err != nil {
		return fmt.Errorf("auth: store magic link: %w", err)
	}

	link := fmt.Sprintf("%s/api/auth/verify?token=%s", s.origin, url.QueryEscape(rawToken))
	if err := s.mailer.SendMagicLink(ctx, u.Email, link); err != nil {
		return fmt.Errorf("auth: deliver magic link: %w", err)
	}
	return nil
}

// VerifyMagicLink consumes a magic-link token and creates a new session.
func (s *Service) VerifyMagicLink(ctx context.Context, rawToken string) (sessionToken string, user *User, retErr error) {
	if rawToken == "" {
		return "", nil, ErrInvalidToken
	}
	hash := hashToken(rawToken)
	now := s.now().Unix()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, fmt.Errorf("auth: begin tx: %w", err)
	}
	defer func() {
		if retErr != nil {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				retErr = errors.Join(retErr, rbErr)
			}
		}
	}()

	var userID string
	var expiresAt int64
	var usedAt sql.NullInt64
	err = tx.QueryRowContext(ctx,
		`SELECT user_id, expires_at, used_at FROM magic_links WHERE token_hash = ?`,
		hash,
	).Scan(&userID, &expiresAt, &usedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, ErrInvalidToken
		}
		return "", nil, fmt.Errorf("auth: read magic link: %w", err)
	}
	if usedAt.Valid || now > expiresAt {
		return "", nil, ErrInvalidToken
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE magic_links SET used_at = ? WHERE token_hash = ?`,
		now, hash,
	); err != nil {
		return "", nil, fmt.Errorf("auth: consume magic link: %w", err)
	}

	u, err := scanUser(tx.QueryRowContext(ctx, selectUser+`WHERE id = ?`, userID))
	if err != nil {
		return "", nil, fmt.Errorf("auth: load user: %w", err)
	}

	sessToken, err := s.createSession(ctx, tx, u.ID)
	if err != nil {
		return "", nil, err
	}
	if err := tx.Commit(); err != nil {
		return "", nil, fmt.Errorf("auth: commit tx: %w", err)
	}
	return sessToken, u, nil
}

// AuthenticateSession validates a raw session token and returns the associated User.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (*User, error) {
	if rawToken == "" {
		return nil, ErrUnauthorized
	}
	hash := hashToken(rawToken)
	now := s.now().Unix()

	var u User
	var expiresAt int64
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.email, u.role, u.author, u.created_at, s.expires_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?
	`, hash).Scan(&u.ID, &u.Email, &u.Role, &u.Author, &u.CreatedAt, &expiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUnauthorized
		}
		return nil, fmt.Errorf("auth: lookup session: %w", err)
	}
	if now > expiresAt {
		return nil, ErrUnauthorized
	}
	return &u, nil
}

// RevokeSession deletes a session by its raw token.
func (s *Service) RevokeSession(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE token_hash = ?`,
		hashToken(rawToken),
	); err != nil {
		return fmt.Errorf("auth: delete session: %w", err)
	}
	return nil
}

// PasskeyCount returns the number of registered passkeys for userID.
func (s *Service) PasskeyCount(ctx context.Context, userID string) (int, error) {
	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM passkeys WHERE user_id = ?`,
		userID,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("auth: count passkeys: %w", err)
	}
	return count, nil
}

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// createSession stores a session for userID through exec, the database or a transaction,
// and returns its raw token.
func (s *Service) createSession(ctx context.Context, exec sqlExecer, userID string) (string, error) {
	raw := randomToken(32)
	now := s.now()
	if _, err := exec.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now.Unix()); err != nil {
		return "", fmt.Errorf("auth: delete expired sessions: %w", err)
	}
	if _, err := exec.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		hashToken(raw), userID, now.Add(sessionTTL).Unix(), now.Unix(),
	); err != nil {
		return "", fmt.Errorf("auth: insert session: %w", err)
	}
	return raw, nil
}

func (s *Service) userByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, selectUser+`WHERE email = ?`, email))
}

func (s *Service) userByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, selectUser+`WHERE id = ?`, id))
}

// selectUser reads the columns scanUser expects.
const selectUser = `SELECT id, email, role, author, created_at FROM users `

func scanUser(row *sql.Row) (*User, error) {
	var u User
	if err := row.Scan(&u.ID, &u.Email, &u.Role, &u.Author, &u.CreatedAt); err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Service) allowRate(key string) bool {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	now := s.now()
	cutoff := now.Add(-rateLimitSpan)
	if !s.ratesSwept.After(cutoff) { // anyone may ask for any address, so they must not pile up
		maps.DeleteFunc(s.rates, func(_ string, asked []time.Time) bool { return !asked[len(asked)-1].After(cutoff) })
		s.ratesSwept = now
	}
	kept := slices.DeleteFunc(s.rates[key], func(ts time.Time) bool { return !ts.After(cutoff) })
	if len(kept) >= rateLimitMax {
		s.rates[key] = kept
		return false
	}
	s.rates[key] = append(kept, now)
	return true
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func randomToken(bytesLen int) string {
	buf := make([]byte, bytesLen)
	rand.Read(buf) // never fails: crypto/rand ends the program instead
	return base64.RawURLEncoding.EncodeToString(buf)
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
