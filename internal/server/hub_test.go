package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/auth"
)

// fakeSessions has the email address of who has signed in, by session.
type fakeSessions map[string]string

var _ sessionAuthenticator = fakeSessions(nil)

func (f fakeSessions) AuthenticateSession(_ context.Context, token string) (*auth.User, error) {
	if email, ok := f[token]; ok {
		return &auth.User{ID: email, Email: email}, nil
	}
	return nil, auth.ErrUnauthorized
}

func testHub(tb testing.TB, sessions fakeSessions) http.Handler {
	tb.Helper()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.WriteString(w, "page "+r.URL.RequestURI()+" cookie="+r.Header.Get("Cookie")+" host="+r.Host)
		assert.NoError(tb, err)
	}))
	tb.Cleanup(page.Close)
	target, err := url.Parse(page.URL)
	require.NoError(tb, err)
	site := func(id string, writers ...string) HubSite {
		allows := func(email string) bool {
			for _, writer := range writers {
				if writer == email {
					return true
				}
			}
			return false
		}
		handler, err := New(Config{SiteID: id, Schema: testServerSchema(), Store: &fakeStore{}, AllowedOrigin: "https://cms.example.com", Allows: allows})
		require.NoError(tb, err)
		return HubSite{ID: id, Name: "Site " + id, Allows: allows, Handler: handler}
	}
	a := site("a", "ann", "both")
	a.LiveURL, a.LiveTarget = &url.URL{Scheme: "https", Host: "live.example.com"}, target
	hub, err := NewHub(HubConfig{Origin: "https://cms.example.com", Auth: sessions, Sites: []HubSite{a, site("b", "bob", "both")}})
	require.NoError(tb, err)
	return hub
}

func visit(hub http.Handler, address, session string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, address, nil)
	req.Header.Set("Accept", "text/html")
	if session != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res := httptest.NewRecorder()
	hub.ServeHTTP(res, req)
	return res
}

func TestHub_Home(t *testing.T) {
	hub := testHub(t, fakeSessions{"1": "ann", "2": "both", "3": "carol"})

	assert.Contains(t, visit(hub, "https://cms.example.com/", "").Body.String(), "login-view")
	assert.Equal(t, "/s/a/", visit(hub, "https://cms.example.com/", "1").Header().Get("Location"), "the only one")
	assert.Equal(t, http.StatusOK, visit(hub, "https://cms.example.com/", "2").Code)
	const sites = "https://cms.example.com/api/sites"
	assert.JSONEq(t, `[{"id": "a", "name": "Site a"}, {"id": "b", "name": "Site b"}]`, visit(hub, sites, "2").Body.String())
	assert.JSONEq(t, `[]`, visit(hub, sites, "3").Body.String())
	assert.Equal(t, http.StatusUnauthorized, visit(hub, sites, "").Code)

	assert.Equal(t, http.StatusForbidden, visit(hub, "https://evil.example.com/", "1").Code)
	assert.Equal(t, http.StatusNotFound, visit(hub, "https://cms.example.com/api/schema", "1").Code, "content is of a site")
	assert.Equal(t, "frame-ancestors 'none'", visit(hub, "https://cms.example.com/", "2").Header().Get("Content-Security-Policy"))
}

func TestHub_Live(t *testing.T) {
	sessions := fakeSessions{"1": "ann", "2": "bob"}
	hub := testHub(t, sessions)
	const page = "https://live.example.com/news/?a=1"

	toEditor := visit(hub, page, "").Header().Get("Location")
	require.Equal(t, "https://cms.example.com/s/a/live?to=%2Fnews%2F%3Fa%3D1", toEditor)
	assert.Equal(t, http.StatusForbidden, visit(hub, toEditor, "").Code)
	assert.Equal(t, http.StatusForbidden, visit(hub, toEditor, "2").Code, "of another site")

	withTicket := visit(hub, toEditor, "1").Header().Get("Location")
	entered := visit(hub, withTicket, "")
	require.Equal(t, page, entered.Header().Get("Location"))
	require.Len(t, entered.Result().Cookies(), 1)
	cookie := entered.Result().Cookies()[0]
	assert.True(t, cookie.HttpOnly && cookie.Secure)
	assert.Empty(t, cookie.Domain, "for this address alone")
	assert.Equal(t, http.StatusForbidden, visit(hub, withTicket, "").Code, "a ticket is good once")

	shown := visit(hub, page, cookie.Value)
	assert.Contains(t, shown.Body.String(), "page /news/?a=1 cookie= host=127.0.0.1", "udone dev is not told the session")
	assert.Equal(t, "frame-ancestors https://cms.example.com", shown.Header().Get("Content-Security-Policy"))
	assert.Equal(t, http.StatusForbidden, visit(hub, page, cookie.Value, "Origin", "https://evil.example.com").Code)
	assert.Equal(t, http.StatusUnauthorized, visit(hub, page, "", "Accept", "*/*").Code)

	delete(sessions, "1")
	assert.Equal(t, http.StatusFound, visit(hub, page, cookie.Value).Code, "signed out")

	away := visit(hub, "https://cms.example.com/s/a/live?to=//evil.example.com", "").Code
	assert.Equal(t, http.StatusForbidden, away)
}

func TestHub_LiveReturnsToItself(t *testing.T) {
	hub := testHub(t, fakeSessions{"1": "ann"})
	for _, to := range []string{"//evil.example.com", "https://evil.example.com", `/\evil.example.com`} {
		ticket := visit(hub, "https://cms.example.com/s/a/live?to="+url.QueryEscape(to), "1").Header().Get("Location")
		back, err := url.Parse(visit(hub, ticket, "").Header().Get("Location"))
		require.NoError(t, err)
		assert.Equal(t, "live.example.com", back.Host, to)
	}
}
