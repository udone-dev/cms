// Package server exposes the HTTP API, embedded admin UI, and optional preview handlers.
package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/store"
	"github.com/udone-dev/cms/internal/ui"
)

const (
	maxMediaBytes     = 10 << 20 // 10 MiB
	maxAuthBytes      = 4 << 10  // 4 KiB
	maxPasskeyBytes   = 64 << 10 // 64 KiB
	sessionCookieName = "udone_cms_session"
	sessionMaxAge     = 7 * 24 * 3600 // seconds
	csrfHeaderName    = "X-Requested-With"
	csrfHeaderValue   = "udone-cms"
	healthPath        = "/api/health"
)

type contentStore interface {
	ListEntries(ctx context.Context, collectionName string) ([]store.EntrySummary, error)
	GetEntry(ctx context.Context, collectionName, slug string) (*store.Entry, error)
	SaveEntry(ctx context.Context, collectionName, slug string, locales map[string]map[string]any, from map[string]string, create bool) (*store.SaveResult, error)
	DeleteEntry(ctx context.Context, collectionName, slug string) (*store.SaveResult, error)
	SaveMedia(ctx context.Context, filename string, data []byte) (string, error)
	GetMedia(ctx context.Context, name string) ([]byte, error)
	PreviewDraft(ctx context.Context, collectionName, slug string, locales map[string]map[string]any) (store.BuildResult, error)
}

type authService interface {
	EnsureUser(ctx context.Context, email, role string) (*auth.User, error)
	RequestMagicLink(ctx context.Context, email string) error
	VerifyMagicLink(ctx context.Context, rawToken string) (string, *auth.User, error)
	AuthenticateSession(ctx context.Context, rawToken string) (*auth.User, error)
	RevokeSession(ctx context.Context, rawToken string) error
	SetAuthor(ctx context.Context, userID, author string) error
	PasskeyCount(ctx context.Context, userID string) (int, error)
	BeginPasskeyRegistration(ctx context.Context, user *auth.User) (string, *protocol.CredentialCreation, error)
	FinishPasskeyRegistration(ctx context.Context, user *auth.User, challengeID, name string, r *http.Request) error
	BeginPasskeyLogin(ctx context.Context, email string) (string, *protocol.CredentialAssertion, error)
	FinishPasskeyLogin(ctx context.Context, challengeID string, r *http.Request) (string, *auth.User, error)
}

var (
	_ contentStore = (*store.LocalGitStore)(nil)
	_ authService  = (*auth.Service)(nil)
)

// Config configures the HTTP server handler.
type Config struct {
	SiteID          string
	Schema          *schema.Schema
	Store           contentStore
	Auth            authService
	DistDir         string
	DraftDistDir    string
	PreviewURL      string
	DraftPreviewURL string
	AllowedOrigin   string
	SecureCookie    bool
	Logger          *slog.Logger
}

type ctxKeyUser struct{}

type handler struct {
	siteID          string
	schema          *schema.Schema
	store           contentStore
	auth            authService
	previewURL      string
	draftPreviewURL string
	allowedOrigin   *originSpec
	secureCookie    bool
	logger          *slog.Logger
}

type originSpec struct {
	scheme string
	host   string
	port   string
}

func parseOriginSpec(raw string) (*originSpec, error) {
	if raw == "" || raw == "null" {
		return nil, fmt.Errorf("invalid origin %q", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid origin: %w", err)
	}
	if u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid origin %q", raw)
	}
	host, port := splitHostPortDefault(u.Host, u.Scheme)
	return &originSpec{
		scheme: strings.ToLower(u.Scheme),
		host:   host,
		port:   port,
	}, nil
}

// New builds the HTTP handler serving the CMS API, embedded admin UI, and optional preview handlers.
func New(cfg Config) (http.Handler, error) {
	if cfg.Schema == nil {
		return nil, fmt.Errorf("server: schema must not be nil")
	}
	if cfg.Store == nil {
		return nil, fmt.Errorf("server: store must not be nil")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	siteID := cfg.SiteID
	if siteID == "" {
		siteID = "default"
	}

	uiFS, err := ui.FS()
	if err != nil {
		return nil, fmt.Errorf("server: load embedded ui: %w", err)
	}

	previewURL := cfg.PreviewURL
	if previewURL == "" && cfg.DistDir != "" {
		previewURL = "/preview/"
	}
	draftPreviewURL := cfg.DraftPreviewURL
	if draftPreviewURL == "" && cfg.DraftDistDir != "" {
		draftPreviewURL = "/draft-preview/"
	}

	var allowedOrigin *originSpec
	if raw := strings.TrimSpace(cfg.AllowedOrigin); raw != "" {
		parsed, pErr := parseOriginSpec(raw)
		if pErr != nil {
			return nil, fmt.Errorf("server: %w", pErr)
		}
		allowedOrigin = parsed
	}

	h := &handler{
		siteID:          siteID,
		schema:          cfg.Schema,
		store:           cfg.Store,
		auth:            cfg.Auth,
		previewURL:      previewURL,
		draftPreviewURL: draftPreviewURL,
		allowedOrigin:   allowedOrigin,
		secureCookie:    cfg.SecureCookie,
		logger:          logger,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, h.handleHealth)

	// Auth routes
	mux.HandleFunc("GET /api/auth/me", h.handleAuthMe)
	mux.HandleFunc("PUT /api/auth/me/author", h.requireCSRF(h.requireAuthEnabled(h.requireAuth(h.handleSetAuthor))))
	mux.HandleFunc("POST /api/auth/magic-link", h.requireCSRF(h.requireAuthEnabled(h.handleMagicLinkRequest)))
	mux.HandleFunc("GET /api/auth/verify", h.handleMagicLinkVerify)
	mux.HandleFunc("POST /api/auth/logout", h.requireCSRF(h.handleLogout))
	mux.HandleFunc("POST /api/auth/users", h.requireCSRF(h.requireAuthEnabled(h.requireAdmin(h.handleInviteUser))))
	mux.HandleFunc("POST /api/auth/passkey/register/begin", h.requireCSRF(h.requireAuthEnabled(h.requireAuth(h.handlePasskeyRegisterBegin))))
	mux.HandleFunc("POST /api/auth/passkey/register/finish", h.requireCSRF(h.requireAuthEnabled(h.requireAuth(h.handlePasskeyRegisterFinish))))
	mux.HandleFunc("POST /api/auth/passkey/login/begin", h.requireCSRF(h.requireAuthEnabled(h.handlePasskeyLoginBegin)))
	mux.HandleFunc("POST /api/auth/passkey/login/finish", h.requireCSRF(h.requireAuthEnabled(h.handlePasskeyLoginFinish)))

	// CMS content routes (protected when Auth != nil)
	mux.HandleFunc("GET /api/schema", h.requireAuth(h.handleSchema))
	mux.HandleFunc("GET /api/collections/{collection}/entries", h.requireAuth(h.handleListEntries))
	mux.HandleFunc("POST /api/collections/{collection}/entries", h.requireCSRF(h.requireAuth(h.handleCreateEntry)))
	mux.HandleFunc("GET /api/collections/{collection}/entries/{slug}", h.requireAuth(h.handleGetEntry))
	mux.HandleFunc("PUT /api/collections/{collection}/entries/{slug}", h.requireCSRF(h.requireAuth(h.handleUpdateEntry)))
	mux.HandleFunc("DELETE /api/collections/{collection}/entries/{slug}", h.requireCSRF(h.requireAuth(h.handleDeleteEntry)))
	mux.HandleFunc("POST /api/collections/{collection}/entries/{slug}/preview", h.requireCSRF(h.requireAuth(h.handlePreviewDraft)))
	mux.HandleFunc("POST /api/collections/{collection}/entries/{slug}/publish", h.requireCSRF(h.requireAuth(h.handleUpdateEntry)))
	mux.HandleFunc("GET /api/media/{name}", h.requireAuth(h.handleGetMedia))
	mux.HandleFunc("POST /api/media", h.requireCSRF(h.requireAuth(h.handleUploadMedia)))

	if cfg.DistDir != "" {
		previewFS := http.FileServerFS(os.DirFS(cfg.DistDir))
		mux.Handle("/preview/", http.StripPrefix("/preview/", previewFS))
		mux.Handle("GET /preview", http.RedirectHandler("/preview/", http.StatusMovedPermanently))
	}
	if cfg.DraftDistDir != "" {
		draftFS := http.StripPrefix("/draft-preview/", http.FileServerFS(os.DirFS(cfg.DraftDistDir)))
		mux.HandleFunc("/draft-preview/", h.requireAuth(draftFS.ServeHTTP))
		mux.Handle("GET /draft-preview", http.RedirectHandler("/draft-preview/", http.StatusMovedPermanently))
	}

	mux.Handle("/", withStaticMIME(http.FileServerFS(uiFS)))
	return h.requireHost(mux), nil
}

func withStaticMIME(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.ToLower(path.Ext(r.URL.Path)) {
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		}
		next.ServeHTTP(w, r)
	})
}

// requireHost refuses requests for another host. Without it a website could
// point its own name at this server (DNS rebinding) and read the content as its
// own. The health check has no content, and probes often call it by IP address.
func (h *handler) requireHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.allowedOrigin != nil && r.URL.Path != healthPath && !hostMatchesSpec(r.Host, h.allowedOrigin) {
			h.refuse(w, http.StatusForbidden, "forbidden host")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handler) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !originAllowed(origin, r.Host, h.allowedOrigin) {
				h.refuse(w, http.StatusForbidden, "forbidden origin")
				return
			}
		}
		if r.Header.Get(csrfHeaderName) != csrfHeaderValue {
			h.refuse(w, http.StatusForbidden, "missing csrf header")
			return
		}
		next(w, r)
	}
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func splitHostPortDefault(rawHost, scheme string) (string, string) {
	if strings.Contains(rawHost, ":") {
		if h, p, err := net.SplitHostPort(rawHost); err == nil {
			return strings.ToLower(h), p
		}
	}
	port := "80"
	if scheme == "https" {
		port = "443"
	}
	return strings.ToLower(strings.Trim(rawHost, "[]")), port
}

func hostPortEquivalent(hostA, portA, hostB, portB string) bool {
	if portA != portB {
		return false
	}
	if hostA == hostB {
		return true
	}
	return isLoopbackHost(hostA) && isLoopbackHost(hostB)
}

func hostMatchesSpec(reqHost string, spec *originSpec) bool {
	rh, rp := splitHostPortDefault(reqHost, spec.scheme)
	return hostPortEquivalent(rh, rp, spec.host, spec.port)
}

func originAllowed(origin, reqHost string, allowed *originSpec) bool {
	spec, err := parseOriginSpec(origin)
	if err != nil {
		return false
	}
	if allowed != nil {
		return spec.scheme == allowed.scheme &&
			hostPortEquivalent(spec.host, spec.port, allowed.host, allowed.port)
	}
	rh, rp := splitHostPortDefault(reqHost, spec.scheme)
	return hostPortEquivalent(spec.host, spec.port, rh, rp)
}

// requireAuthEnabled guards the routes that have no meaning without accounts.
func (h *handler) requireAuthEnabled(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.auth == nil {
			h.refuse(w, http.StatusBadRequest, "auth is disabled")
			return
		}
		next(w, r)
	}
}

func (h *handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.auth == nil {
			next(w, r)
			return
		}
		u, err := h.currentUser(r)
		if err != nil {
			h.refuse(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser{}, u)
		next(w, r.WithContext(ctx))
	}
}

func (h *handler) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return h.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if u := userFromContext(r.Context()); u == nil || u.Role != "admin" {
			h.refuse(w, http.StatusForbidden, "admin role required")
			return
		}
		next(w, r)
	})
}

func (h *handler) currentUser(r *http.Request) (*auth.User, error) {
	if h.auth == nil {
		return nil, auth.ErrUnauthorized
	}
	u, err := sessionUser(r, h.auth)
	if err != nil && !errors.Is(err, auth.ErrUnauthorized) {
		// The caller only answers that nobody is signed in.
		h.logger.Error("authenticate session failed", "err", err)
	}
	return u, err
}

func userFromContext(ctx context.Context) *auth.User {
	u, _ := ctx.Value(ctxKeyUser{}).(*auth.User)
	return u
}

func (h *handler) setSessionCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookie,
		MaxAge:   maxAge,
	})
}

type sessionAuthenticator interface {
	AuthenticateSession(ctx context.Context, rawToken string) (*auth.User, error)
}

// sessionUser returns the account of the session cookie of r.
func sessionUser(r *http.Request, authSvc sessionAuthenticator) (*auth.User, error) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return nil, auth.ErrUnauthorized
	}
	return authSvc.AuthenticateSession(r.Context(), c.Value)
}

// NewPreviewHandler returns a handler serving dir at root "/", guarded by authSvc when
// non-nil. It answers only to the names of this computer, for the reason of requireHost.
func NewPreviewHandler(dir string, authSvc sessionAuthenticator) http.Handler {
	fsHandler := http.FileServerFS(os.DirFS(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host, _ := splitHostPortDefault(r.Host, "http"); !isLoopbackHost(host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if authSvc != nil {
			if _, err := sessionUser(r, authSvc); err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		fsHandler.ServeHTTP(w, r)
	})
}

func (h *handler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"siteId":          h.siteID,
		"preview":         h.previewURL != "",
		"draftPreview":    h.draftPreviewURL != "",
		"previewUrl":      h.previewURL,
		"draftPreviewUrl": h.draftPreviewURL,
		"auth":            h.auth != nil,
	})
}

func (h *handler) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		h.writeJSON(w, http.StatusOK, map[string]any{"authEnabled": false})
		return
	}
	u, err := h.currentUser(r)
	if err != nil {
		h.writeJSON(w, http.StatusOK, map[string]any{"authEnabled": true, "user": nil, "passkeyCount": 0})
		return
	}
	count, countErr := h.auth.PasskeyCount(r.Context(), u.ID)
	if countErr != nil {
		h.logger.Warn("count passkeys failed", "err", countErr)
	}
	h.writeJSON(w, http.StatusOK, map[string]any{
		"authEnabled":  true,
		"user":         u,
		"passkeyCount": count,
	})
}

func (h *handler) handleSetAuthor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Author string `json:"author"`
	}
	if err := decodeJSON(w, r, maxAuthBytes, &body); err != nil {
		h.refuse(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Author != "" && !h.schema.HasAuthor(body.Author) {
		h.refuse(w, http.StatusBadRequest, "unknown author")
		return
	}
	if err := h.auth.SetAuthor(r.Context(), userFromContext(r.Context()).ID, body.Author); err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]string{"author": body.Author})
}

func (h *handler) handleMagicLinkRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, maxAuthBytes, &body); err != nil {
		h.refuse(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := h.auth.RequestMagicLink(r.Context(), body.Email); err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) handleMagicLinkVerify(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	token := r.URL.Query().Get("token")
	sess, _, err := h.auth.VerifyMagicLink(r.Context(), token)
	if err != nil {
		if !errors.Is(err, auth.ErrInvalidToken) {
			h.logger.Error("verify magic link failed", "err", err)
		}
		http.Redirect(w, r, "/?authError=invalid_token", http.StatusFound)
		return
	}
	h.setSessionCookie(w, sess, sessionMaxAge)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (h *handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if h.auth != nil {
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
			if revErr := h.auth.RevokeSession(r.Context(), c.Value); revErr != nil {
				h.logger.Warn("revoke session failed", "err", revErr)
			}
		}
	}
	h.setSessionCookie(w, "", -1)
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) handleInviteUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := decodeJSON(w, r, maxAuthBytes, &body); err != nil {
		h.refuse(w, http.StatusBadRequest, "invalid json")
		return
	}
	u, err := h.auth.EnsureUser(r.Context(), body.Email, body.Role)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, u)
}

func (h *handler) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	u := userFromContext(r.Context())
	challengeID, options, err := h.auth.BeginPasskeyRegistration(r.Context(), u)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": challengeID,
		"options":     options,
	})
}

func (h *handler) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	u := userFromContext(r.Context())
	challengeID := r.URL.Query().Get("challengeId")
	name := r.URL.Query().Get("name")
	r.Body = http.MaxBytesReader(w, r.Body, maxPasskeyBytes)
	if err := h.auth.FinishPasskeyRegistration(r.Context(), u, challengeID, name, r); err != nil {
		h.refusePasskey(w, http.StatusBadRequest, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, maxAuthBytes, &body); err != nil && !errors.Is(err, io.EOF) {
		h.refuse(w, http.StatusBadRequest, "invalid json")
		return
	}
	challengeID, options, err := h.auth.BeginPasskeyLogin(r.Context(), body.Email)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": challengeID,
		"options":     options,
	})
}

func (h *handler) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	challengeID := r.URL.Query().Get("challengeId")
	r.Body = http.MaxBytesReader(w, r.Body, maxPasskeyBytes)
	sess, u, err := h.auth.FinishPasskeyLogin(r.Context(), challengeID, r)
	if err != nil {
		h.refusePasskey(w, http.StatusUnauthorized, err)
		return
	}
	h.setSessionCookie(w, sess, sessionMaxAge)
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

func (h *handler) handleSchema(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, h.schema)
}

func (h *handler) handleListEntries(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	entries, err := h.store.ListEntries(r.Context(), col)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, entries)
}

func (h *handler) handleGetEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	entry, err := h.store.GetEntry(r.Context(), col, slug)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, entry)
}

type savePayload struct {
	Slug    string                    `json:"slug"`
	Locales map[string]map[string]any `json:"locales"`
	// From has the versions that Locales were written from.
	From map[string]string `json:"from"`
}

func (h *handler) handleCreateEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	payload, ok := h.decodeEntry(w, r)
	if !ok {
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, strings.TrimSpace(payload.Slug), payload.Locales, nil, true)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, res)
}

// handleUpdateEntry also serves publish: to save an entry is to publish it.
func (h *handler) handleUpdateEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	payload, ok := h.decodeEntry(w, r)
	if !ok {
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, slug, payload.Locales, payload.From, false)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, res)
}

func (h *handler) handleDeleteEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	res, err := h.store.DeleteEntry(r.Context(), col, slug)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, res)
}

func (h *handler) decodeEntry(w http.ResponseWriter, r *http.Request) (savePayload, bool) {
	var payload savePayload
	if err := decodeJSON(w, r, maxMediaBytes, &payload); err != nil {
		h.refuse(w, http.StatusBadRequest, "invalid json payload")
		return savePayload{}, false
	}
	return payload, true
}

func (h *handler) handlePreviewDraft(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	payload, ok := h.decodeEntry(w, r)
	if !ok {
		return
	}
	build, err := h.store.PreviewDraft(r.Context(), col, slug, payload.Locales)
	if err != nil {
		h.writeError(w, err)
		return
	}
	previewURL := h.draftPreviewURL
	if previewURL == "" {
		previewURL = "/draft-preview/"
	}
	h.writeJSON(w, http.StatusOK, map[string]any{
		"build":      build,
		"previewUrl": previewURL,
	})
}

func (h *handler) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	data, err := h.store.GetMedia(r.Context(), r.PathValue("name"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	// An upload may be a page or an SVG with a script, which must not run here.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Type", cmp.Or(mime.TypeByExtension(path.Ext(r.PathValue("name"))), "application/octet-stream"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(data); err != nil {
		h.logger.Warn("write media response failed", "err", err)
	}
}

func (h *handler) handleUploadMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMediaBytes)
	if err := r.ParseMultipartForm(maxMediaBytes); err != nil {
		h.refuse(w, http.StatusBadRequest, "invalid multipart upload")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		h.refuse(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			h.logger.Warn("close uploaded file failed", "err", closeErr)
		}
	}()

	data, err := io.ReadAll(file)
	if err != nil {
		h.refuse(w, http.StatusBadRequest, "read upload failed")
		return
	}
	publicURL, err := h.store.SaveMedia(r.Context(), header.Filename, data)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, map[string]string{"url": publicURL})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
}

func (h *handler) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		h.refuse(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, auth.ErrRateLimited):
		h.refuse(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, auth.ErrInvalidToken), errors.Is(err, store.ErrInvalidSlug), errors.Is(err, schema.ErrValidation):
		h.refuse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		h.refuse(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrChanged):
		h.refuse(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrNotAllowed):
		h.refuse(w, http.StatusForbidden, err.Error())
	default:
		h.logger.Error("request failed", "err", err)
		h.refuse(w, http.StatusInternalServerError, "internal server error")
	}
}

// refusePasskey answers status and why if the passkey is what is wrong, and not this server.
func (h *handler) refusePasskey(w http.ResponseWriter, status int, err error) {
	if errors.Is(err, auth.ErrUnauthorized) || errors.Is(err, auth.ErrInvalidToken) {
		h.refuse(w, status, err.Error())
		return
	}
	h.writeError(w, err)
}

func (h *handler) refuse(w http.ResponseWriter, status int, message string) {
	h.writeJSON(w, status, map[string]string{"error": message})
}

func (h *handler) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		h.logger.Warn("write json response failed", "err", err)
	}
}
