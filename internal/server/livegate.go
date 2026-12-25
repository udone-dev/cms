package server

import (
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// enterPath is where the live page's address takes a ticket.
	enterPath = "/@udonecms/enter"
	ticketTTL = 30 * time.Second
)

// liveGate serves a site's live page to those who may write the site. The page has
// another address than the editor, whose cookie the browser does not send there:
// the editor's address knows the person, and sends them back with a ticket that is
// good once.
type liveGate struct {
	site     HubSite
	hub      string // origin of the editor
	sessions sessionAuthenticator
	proxy    http.Handler

	mu      sync.Mutex
	tickets map[string]ticket
}

type ticket struct {
	session string
	expires time.Time
}

func newLiveGate(site HubSite, hubOrigin string, sessions sessionAuthenticator, logger *slog.Logger) *liveGate {
	target := site.LiveTarget
	return &liveGate{
		site:     site,
		hub:      hubOrigin,
		sessions: sessions,
		tickets:  make(map[string]ticket),
		proxy: &httputil.ReverseProxy{
			Rewrite: func(p *httputil.ProxyRequest) {
				p.SetURL(target)
				// udone dev answers to its own address alone, and needs no
				// session.
				p.Out.Header.Del("Cookie")
				if p.In.Header.Get("Origin") != "" {
					p.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
				}
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if r.Context().Err() == nil { // else the page was left
					logger.Error("the live page did not answer", "site_id", site.ID, "err", err)
				}
				w.WriteHeader(http.StatusBadGateway)
			},
			ModifyResponse: func(res *http.Response) error {
				res.Header.Set("Content-Security-Policy", "frame-ancestors "+hubOrigin)
				res.Header.Set("X-Robots-Tag", "noindex")
				return nil
			},
		},
	}
}

func (g *liveGate) allows(r *http.Request) bool {
	user, err := userOf(r, g.sessions)
	return err == nil && g.site.Allows(user.Email)
}

func (g *liveGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == enterPath {
		g.enter(w, r)
		return
	}
	if g.allows(r) {
		// From another site, a page could open the socket and read what is typed.
		if origin := r.Header.Get("Origin"); origin != "" && origin != g.origin() {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		g.proxy.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, g.hub+"/s/"+g.site.ID+"/live?to="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
}

// admit is asked at the editor's address: it gives a ticket to who may write.
func (g *liveGate) admit(w http.ResponseWriter, r *http.Request) {
	if !g.allows(r) {
		http.Error(w, "Sign in to the editor to see this page.", http.StatusForbidden)
		return
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := rand.Text()
	now := time.Now()
	g.mu.Lock()
	for old, t := range g.tickets {
		if now.After(t.expires) {
			delete(g.tickets, old)
		}
	}
	g.tickets[id] = ticket{session: c.Value, expires: now.Add(ticketTTL)}
	g.mu.Unlock()
	query := url.Values{"ticket": {id}, "to": {r.URL.Query().Get("to")}}
	http.Redirect(w, r, g.origin()+enterPath+"?"+query.Encode(), http.StatusFound)
}

// enter is asked at the live page's address, with a ticket.
func (g *liveGate) enter(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("ticket")
	g.mu.Lock()
	t, ok := g.tickets[id]
	delete(g.tickets, id)
	g.mu.Unlock()
	if !ok || time.Now().After(t.expires) {
		http.Error(w, "This link was used already. Reload the editor.", http.StatusForbidden)
		return
	}
	setSessionCookie(w, t.session, g.site.LiveURL.Scheme == "https")
	// After the origin, so that it is a path whatever it holds.
	http.Redirect(w, r, g.origin()+"/"+strings.TrimLeft(r.URL.Query().Get("to"), "/\\"), http.StatusFound)
}

func (g *liveGate) origin() string {
	return g.site.LiveURL.Scheme + "://" + g.site.LiveURL.Host
}
