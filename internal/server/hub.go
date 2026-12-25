package server

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/udone-dev/cms/internal/auth"
)

// HubSite is one of the sites of a hub.
type HubSite struct {
	ID   string // its address is /s/<ID>/
	Name string
	// Allows reports whether the account with that email address may write.
	Allows func(email string) bool
	// Handler is from New, with the same Allows and authentication.
	Handler http.Handler
	// Its live page, served at LiveURL and answered by LiveTarget; both nil
	// without one.
	LiveURL, LiveTarget *url.URL
}

// HubConfig configures a hub.
type HubConfig struct {
	Origin string // the public address of the hub
	Auth   sessionAuthenticator
	Sites  []HubSite
	Logger *slog.Logger
}

type hub struct {
	origin *originSpec
	auth   sessionAuthenticator
	sites  []HubSite
	logger *slog.Logger
}

// NewHub serves several sites at one address, to people who have signed in: each
// sees the sites they may write. The live page of a site has an address of its
// own, as its paths are the site's.
func NewHub(cfg HubConfig) (http.Handler, error) {
	if len(cfg.Sites) == 0 {
		return nil, errors.New("server: a hub needs a site")
	}
	origin, err := parseOriginSpec(cfg.Origin)
	if err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}
	h := &hub{origin: origin, auth: cfg.Auth, sites: cfg.Sites, logger: cfg.Logger}
	if h.logger == nil {
		h.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	mux := http.NewServeMux()
	gates := make(map[string]http.Handler) // by host
	for _, site := range cfg.Sites {
		prefix := "/s/" + site.ID
		mux.Handle(prefix+"/", http.StripPrefix(prefix, site.Handler))
		if site.LiveURL == nil {
			continue
		}
		gate := newLiveGate(site, strings.TrimRight(cfg.Origin, "/"), cfg.Auth, h.logger)
		mux.HandleFunc("GET "+prefix+"/live", gate.admit)
		gates[strings.ToLower(site.LiveURL.Host)] = gate
	}
	// Signing in is the same at each site.
	first := cfg.Sites[0].Handler
	mux.Handle("/api/auth/", first)
	mux.HandleFunc("GET "+healthPath, h.handleHealth)
	mux.HandleFunc("GET /api/sites", h.handleSites)
	mux.HandleFunc("/api/", http.NotFound)
	mux.HandleFunc("GET /{$}", h.home)
	mux.Handle("/", first) // the editor's files

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gate, ok := gates[strings.ToLower(r.Host)]; ok {
			gate.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != healthPath && !hostMatchesSpec(r.Host, h.origin) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// No page may put the editor in a frame, and have its buttons clicked.
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	}), nil
}

// home opens the only site that the person may write. Else it is the editor's page,
// which lists them, or asks to sign in.
func (h *hub) home(w http.ResponseWriter, r *http.Request) {
	if allowed, err := h.sitesOf(r); err == nil && len(allowed) == 1 {
		http.Redirect(w, r, "/s/"+allowed[0].ID+"/", http.StatusFound)
		return
	}
	h.sites[0].Handler.ServeHTTP(w, r)
}

// sitesOf is the sites that the person who signed in may write.
func (h *hub) sitesOf(r *http.Request) ([]HubSite, error) {
	user, err := userOf(r, h.auth)
	if err != nil {
		return nil, err
	}
	var allowed []HubSite
	for _, site := range h.sites {
		if site.Allows(user.Email) {
			allowed = append(allowed, site)
		}
	}
	return allowed, nil
}

func (h *hub) handleSites(w http.ResponseWriter, r *http.Request) {
	allowed, err := h.sitesOf(r)
	if errors.Is(err, auth.ErrUnauthorized) {
		writeJSON(w, h.logger, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if err != nil {
		h.logger.Error("read the session", "err", err)
		writeJSON(w, h.logger, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	type site struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	sites := make([]site, 0, len(allowed))
	for _, s := range allowed {
		sites = append(sites, site{s.ID, s.Name})
	}
	writeJSON(w, h.logger, http.StatusOK, sites)
}

func (h *hub) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.logger, http.StatusOK, map[string]bool{"ok": true, "auth": true, "hub": true})
}

// userOf is who has signed in with the request's cookie.
func userOf(r *http.Request, sessions sessionAuthenticator) (*auth.User, error) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return nil, auth.ErrUnauthorized
	}
	return sessions.AuthenticateSession(r.Context(), c.Value)
}
