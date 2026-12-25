// Package server exposes the HTTP API, embedded admin UI, and optional preview handlers.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/github"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/store"
	"github.com/udone-dev/cms/internal/ui"
)

const (
	maxMediaBytes     = 10 << 20 // 10 MiB
	sessionCookieName = "udone_cms_session"
	csrfHeaderName    = "X-Requested-With"
	csrfHeaderValue   = "udone-cms"
	healthPath        = "/api/health"
)

type contentStore interface {
	ListEntries(ctx context.Context, collectionName string) ([]store.EntrySummary, error)
	GetEntry(ctx context.Context, collectionName, slug string) (*store.Entry, error)
	SaveEntry(ctx context.Context, collectionName, slug string, locales map[string]map[string]any, create bool) (*store.SaveResult, error)
	DeleteEntry(ctx context.Context, collectionName, slug string) (*store.SaveResult, error)
	SaveMedia(ctx context.Context, filename string, data []byte) (string, error)
	PreviewDraft(ctx context.Context, collectionName, slug string, locales map[string]map[string]any) (store.BuildResult, error)
}

// liveCopy is the site's copy that is served at Config.LiveURL.
type liveCopy interface {
	Write(writer, collection, slug string, locales map[string]map[string]any) error
}

// publications knows how the site's host gets on with what was published.
type publications interface {
	State(ctx context.Context, commit string) (github.Checks, error)
}

type draftStore interface {
	GetDraft(ctx context.Context, collection, slug string) (*store.Draft, error)
	SaveDraft(ctx context.Context, collection, slug string, locales map[string]map[string]any, updatedBy string) (*store.Draft, error)
	DeleteDraft(ctx context.Context, collection, slug string) error
	DeleteDraftLocales(ctx context.Context, collection, slug string, locales []string) error
	ListDraftSlugs(ctx context.Context, collection string) (map[string]bool, error)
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
	_ draftStore   = (*store.DraftStore)(nil)
	_ authService  = (*auth.Service)(nil)
	_ liveCopy     = (*store.LiveCopy)(nil)
)

// Config configures the HTTP server handler.
type Config struct {
	SiteID          string
	Schema          *schema.Schema
	Store           contentStore
	Drafts          draftStore
	Auth            authService
	DistDir         string
	DraftDistDir    string
	PreviewURL      string
	DraftPreviewURL string
	Live            liveCopy // nil without a live page
	LiveURL         string   // where it is served
	AllowedOrigin   string
	SecureCookie    bool
	// Allows reports whether the account with that email address may write this
	// site; nil allows every account.
	Allows func(email string) bool
	// Publications has the site published by its host; nil if it is not.
	Publications publications
	Logger          *slog.Logger
}

type ctxKeyUser struct{}

type handler struct {
	siteID          string
	schema          *schema.Schema
	store           contentStore
	drafts          draftStore
	auth            authService
	preview         bool
	draftPreview    bool
	previewURL      string
	draftPreviewURL string
	liveURL         string
	live            liveCopy
	allowedOrigin   *originSpec
	secureCookie    bool
	allows          func(email string) bool
	publications    publications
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
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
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
		drafts:          cfg.Drafts,
		auth:            cfg.Auth,
		preview:         previewURL != "",
		draftPreview:    draftPreviewURL != "",
		previewURL:      previewURL,
		draftPreviewURL: draftPreviewURL,
		liveURL:         cfg.LiveURL,
		live:            cfg.Live,
		allowedOrigin:   allowedOrigin,
		secureCookie:    cfg.SecureCookie,
		allows:          cfg.Allows,
		publications:    cfg.Publications,
		logger:          logger,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, h.handleHealth)

	// Auth routes
	mux.HandleFunc("GET /api/auth/me", h.handleAuthMe)
	mux.HandleFunc("PUT /api/auth/me/author", h.requireCSRF(h.requireAuth(h.handleSetAuthor)))
	mux.HandleFunc("POST /api/auth/magic-link", h.requireCSRF(h.handleMagicLinkRequest))
	mux.HandleFunc("GET /api/auth/verify", h.handleMagicLinkVerify)
	mux.HandleFunc("POST /api/auth/logout", h.requireCSRF(h.handleLogout))
	mux.HandleFunc("POST /api/auth/users", h.requireCSRF(h.requireAdmin(h.handleInviteUser)))
	mux.HandleFunc("POST /api/auth/passkey/register/begin", h.requireCSRF(h.requireAuth(h.handlePasskeyRegisterBegin)))
	mux.HandleFunc("POST /api/auth/passkey/register/finish", h.requireCSRF(h.requireAuth(h.handlePasskeyRegisterFinish)))
	mux.HandleFunc("POST /api/auth/passkey/login/begin", h.requireCSRF(h.handlePasskeyLoginBegin))
	mux.HandleFunc("POST /api/auth/passkey/login/finish", h.requireCSRF(h.handlePasskeyLoginFinish))

	// CMS content routes (protected when Auth != nil)
	mux.HandleFunc("GET /api/schema", h.requireAuth(h.handleSchema))
	mux.HandleFunc("GET /api/collections/{collection}/entries", h.requireAuth(h.handleListEntries))
	mux.HandleFunc("POST /api/collections/{collection}/entries", h.requireCSRF(h.requireAuth(h.handleCreateEntry)))
	mux.HandleFunc("GET /api/collections/{collection}/entries/{slug}", h.requireAuth(h.handleGetEntry))
	mux.HandleFunc("PUT /api/collections/{collection}/entries/{slug}", h.requireCSRF(h.requireAuth(h.handleUpdateEntry)))
	mux.HandleFunc("DELETE /api/collections/{collection}/entries/{slug}", h.requireCSRF(h.requireAuth(h.handleDeleteEntry)))
	mux.HandleFunc("PUT /api/collections/{collection}/entries/{slug}/draft", h.requireCSRF(h.requireAuth(h.handleSaveDraft)))
	mux.HandleFunc("DELETE /api/collections/{collection}/entries/{slug}/draft", h.requireCSRF(h.requireAuth(h.handleDeleteDraft)))
	mux.HandleFunc("POST /api/collections/{collection}/entries/{slug}/preview", h.requireCSRF(h.requireAuth(h.handlePreviewDraft)))
	mux.HandleFunc("PUT /api/collections/{collection}/entries/{slug}/live", h.requireCSRF(h.requireAuth(h.handleLive)))
	mux.HandleFunc("POST /api/collections/{collection}/entries/{slug}/publish", h.requireCSRF(h.requireAuth(h.handlePublishEntry)))
	mux.HandleFunc("GET /api/publications/{commit}", h.requireAuth(h.handlePublication))
	mux.HandleFunc("POST /api/media", h.requireCSRF(h.requireAuth(h.handleUploadMedia)))

	if cfg.DistDir != "" {
		previewFS := http.FileServerFS(os.DirFS(cfg.DistDir))
		mux.Handle("/preview/", http.StripPrefix("/preview/", previewFS))
		mux.HandleFunc("GET /preview", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/preview/", http.StatusMovedPermanently)
		})
	}
	if cfg.DraftDistDir != "" {
		draftFS := http.StripPrefix("/draft-preview/", http.FileServerFS(os.DirFS(cfg.DraftDistDir)))
		mux.HandleFunc("/draft-preview/", h.requireAuth(func(w http.ResponseWriter, r *http.Request) {
			draftFS.ServeHTTP(w, r)
		}))
		mux.HandleFunc("GET /draft-preview", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/draft-preview/", http.StatusMovedPermanently)
		})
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
			h.writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden host"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handler) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !originAllowed(origin, r.Host, h.allowedOrigin) {
				h.writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden origin"})
				return
			}
		}
		if r.Header.Get(csrfHeaderName) != csrfHeaderValue {
			h.writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing csrf header"})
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

func (h *handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.auth == nil {
			next(w, r)
			return
		}
		u, err := h.currentUser(r)
		if err != nil {
			h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if h.allows != nil && !h.allows(u.Email) {
			h.writeJSON(w, http.StatusForbidden, map[string]string{"error": "you may not write this site"})
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser{}, u)
		next(w, r.WithContext(ctx))
	}
}

func (h *handler) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return h.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if h.auth != nil {
			u := userFromContext(r.Context())
			if u == nil || u.Role != "admin" {
				h.writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin role required"})
				return
			}
		}
		next(w, r)
	})
}

func (h *handler) currentUser(r *http.Request) (*auth.User, error) {
	if h.auth == nil {
		return nil, auth.ErrUnauthorized
	}
	return userOf(r, h.auth)
}

func userFromContext(ctx context.Context) *auth.User {
	u, _ := ctx.Value(ctxKeyUser{}).(*auth.User)
	return u
}

func setSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   7 * 24 * 3600,
	})
}

func (h *handler) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookie,
		MaxAge:   -1,
	})
}

type sessionAuthenticator interface {
	AuthenticateSession(ctx context.Context, rawToken string) (*auth.User, error)
}

// NewPreviewHandler returns a handler serving dir at root "/", guarded by authSvc when non-nil.
func NewPreviewHandler(dir string, authSvc sessionAuthenticator) http.Handler {
	fsHandler := http.FileServerFS(os.DirFS(dir))
	if authSvc == nil {
		return fsHandler
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := userOf(r, authSvc); err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fsHandler.ServeHTTP(w, r)
	})
}

func (h *handler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"siteId":          h.siteID,
		"preview":         h.preview,
		"draftPreview":    h.draftPreview,
		"previewUrl":      h.previewURL,
		"draftPreviewUrl": h.draftPreviewURL,
		"liveUrl":         h.liveURL,
		"drafts":          h.drafts != nil,
		"auth":            h.auth != nil,
		"publications":    h.publications != nil,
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
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
	var body struct {
		Author string `json:"author"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if body.Author != "" && !h.schema.HasAuthor(body.Author) {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown author"})
		return
	}
	if err := h.auth.SetAuthor(r.Context(), userFromContext(r.Context()).ID, body.Author); err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]string{"author": body.Author})
}

func (h *handler) handleMagicLinkRequest(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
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
		http.Redirect(w, r, "/?authError=invalid_token", http.StatusFound)
		return
	}
	setSessionCookie(w, sess, h.secureCookie)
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
	h.clearSessionCookie(w)
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) handleInviteUser(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
	var body struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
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
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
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
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
	u := userFromContext(r.Context())
	challengeID := r.URL.Query().Get("challengeId")
	name := r.URL.Query().Get("name")
	if err := h.auth.FinishPasskeyRegistration(r.Context(), u, challengeID, name, r); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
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
	if h.auth == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth is disabled"})
		return
	}
	challengeID := r.URL.Query().Get("challengeId")
	sess, u, err := h.auth.FinishPasskeyLogin(r.Context(), challengeID, r)
	if err != nil {
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	setSessionCookie(w, sess, h.secureCookie)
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
	if h.drafts != nil {
		slugs, draftErr := h.drafts.ListDraftSlugs(r.Context(), col)
		if draftErr != nil {
			h.logger.Warn("list draft slugs failed", "err", draftErr)
		} else {
			for i := range entries {
				entries[i].HasDraft = slugs[entries[i].Slug]
			}
		}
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
	publishedLocales := sortedLocaleKeys(entry.Locales)
	draftLocales := []string{}
	resp := map[string]any{
		"collection":       entry.Collection,
		"slug":             entry.Slug,
		"locales":          entry.Locales,
		"publishedLocales": publishedLocales,
		"draftLocales":     draftLocales,
		"hasDraft":         false,
	}
	if h.drafts != nil {
		draft, dErr := h.drafts.GetDraft(r.Context(), col, slug)
		if dErr == nil {
			resp["hasDraft"] = true
			resp["draft"] = draft
			resp["draftLocales"] = sortedLocaleKeys(draft.Locales)
		} else if !errors.Is(dErr, store.ErrNotFound) {
			h.logger.Warn("get draft failed", "err", dErr)
		}
	}
	h.writeJSON(w, http.StatusOK, resp)
}

func sortedLocaleKeys(m map[string]map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type savePayload struct {
	Slug    string                    `json:"slug"`
	Locales map[string]map[string]any `json:"locales"`
}

func (h *handler) handleCreateEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	var payload savePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMediaBytes)).Decode(&payload); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, strings.TrimSpace(payload.Slug), payload.Locales, true)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, res)
}

func (h *handler) handleUpdateEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	var payload savePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMediaBytes)).Decode(&payload); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, slug, payload.Locales, false)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if h.drafts != nil && (!res.Build.Ran || res.Build.OK) {
		if delErr := h.drafts.DeleteDraftLocales(r.Context(), col, slug, sortedLocaleKeys(payload.Locales)); delErr != nil {
			h.logger.Warn("delete draft after update failed", "err", delErr)
		}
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
	if h.drafts != nil && (!res.Build.Ran || res.Build.OK) {
		if delErr := h.drafts.DeleteDraft(r.Context(), col, slug); delErr != nil {
			h.logger.Warn("delete draft after entry delete failed", "err", delErr)
		}
	}
	h.writeJSON(w, http.StatusOK, res)
}

func (h *handler) handleSaveDraft(w http.ResponseWriter, r *http.Request) {
	if h.drafts == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "draft storage is not enabled"})
		return
	}
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	var payload savePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMediaBytes)).Decode(&payload); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	updatedBy := "local"
	if u := userFromContext(r.Context()); u != nil {
		updatedBy = u.Email
	}
	draft, err := h.drafts.SaveDraft(r.Context(), col, slug, payload.Locales, updatedBy)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, draft)
}

func (h *handler) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	if h.drafts == nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "draft storage is not enabled"})
		return
	}
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	var locs []string
	if loc := strings.TrimSpace(r.URL.Query().Get("locale")); loc != "" {
		locs = []string{loc}
	}
	if err := h.drafts.DeleteDraftLocales(r.Context(), col, slug, locs); err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) decodeLocalesOrDraft(w http.ResponseWriter, r *http.Request, col, slug string) (map[string]map[string]any, bool) {
	var payload savePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMediaBytes)).Decode(&payload); err != nil && !errors.Is(err, io.EOF) {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return nil, false
	}
	locales := payload.Locales
	if len(locales) == 0 && h.drafts != nil {
		draft, err := h.drafts.GetDraft(r.Context(), col, slug)
		if err != nil {
			h.writeError(w, err)
			return nil, false
		}
		locales = draft.Locales
	}
	return locales, true
}

// handleLive writes the entry as it is being written into the copy of the site
// that is served at liveURL.
func (h *handler) handleLive(w http.ResponseWriter, r *http.Request) {
	if h.live == nil {
		h.writeError(w, fmt.Errorf("%w: there is no live preview", store.ErrNotAllowed))
		return
	}
	col, slug := r.PathValue("collection"), r.PathValue("slug")
	locales, ok := h.decodeLocalesOrDraft(w, r, col, slug)
	if !ok {
		return
	}
	writer := ""
	if u := userFromContext(r.Context()); u != nil {
		writer = u.ID
	}
	if err := h.live.Write(writer, col, slug, locales); err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) handlePreviewDraft(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	locales, ok := h.decodeLocalesOrDraft(w, r, col, slug)
	if !ok {
		return
	}
	build, err := h.store.PreviewDraft(r.Context(), col, slug, locales)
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

func (h *handler) handlePublishEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	locales, ok := h.decodeLocalesOrDraft(w, r, col, slug)
	if !ok {
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, slug, locales, false)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if h.drafts != nil && (!res.Build.Ran || res.Build.OK) {
		if delErr := h.drafts.DeleteDraftLocales(r.Context(), col, slug, sortedLocaleKeys(locales)); delErr != nil {
			h.logger.Warn("delete draft after publish failed", "err", delErr)
		}
	}
	h.writeJSON(w, http.StatusOK, res)
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func (h *handler) handlePublication(w http.ResponseWriter, r *http.Request) {
	commit := r.PathValue("commit")
	if h.publications == nil || !commitPattern.MatchString(commit) {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such publication"})
		return
	}
	state, err := h.publications.State(r.Context(), commit)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, state)
}

func (h *handler) handleUploadMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMediaBytes)
	if err := r.ParseMultipartForm(maxMediaBytes); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart upload"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			h.logger.Warn("close uploaded file failed", "err", closeErr)
		}
	}()

	data, err := io.ReadAll(file)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read upload failed"})
		return
	}
	publicURL, err := h.store.SaveMedia(r.Context(), header.Filename, data)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, map[string]string{"url": publicURL})
}

func (h *handler) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
	case errors.Is(err, auth.ErrRateLimited):
		h.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
	case errors.Is(err, auth.ErrInvalidToken), errors.Is(err, store.ErrInvalidSlug), errors.Is(err, schema.ErrValidation):
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrNotFound):
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrNotPublished):
		h.logger.Error("not published", "err", err)
		h.writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "it did not reach the site, which is as before. Try again in a moment.",
		})
	case errors.Is(err, store.ErrNotAllowed):
		h.writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	default:
		h.logger.Error("request failed", "err", err)
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}

func (h *handler) writeJSON(w http.ResponseWriter, status int, v any) {
	writeJSON(w, h.logger, status, v)
}

func writeJSON(w http.ResponseWriter, logger *slog.Logger, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		logger.Warn("write json response failed", "err", err)
	}
}
