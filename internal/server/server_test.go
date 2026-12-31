package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/store"
	"github.com/udone-dev/cms/internal/ui"
)

const testSession = "valid-sess"

func testServerSchema() *schema.Schema {
	return &schema.Schema{
		Collections: []schema.Collection{
			{Name: "company", Folder: "src/content/company", Create: false},
		},
	}
}

// testHandler builds the handler of cfg, with a schema and an empty store if it has none.
func testHandler(tb testing.TB, cfg Config) http.Handler {
	tb.Helper()
	if cfg.Schema == nil {
		cfg.Schema = testServerSchema()
	}
	if cfg.Store == nil {
		cfg.Store = &fakeStore{}
	}
	h, err := New(cfg)
	require.NoError(tb, err)
	return h
}

// testRequest is a request as the editor sends it, so with the CSRF header.
func testRequest(tb testing.TB, method, target, body string) *http.Request {
	tb.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	return req
}

func addSession(req *http.Request, token string) {
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// testSite writes a built site with a page, and a file next to it that no
// request may read. It returns the directory of the site.
func testSite(tb testing.TB) string {
	tb.Helper()
	parent := tb.TempDir()
	dir := filepath.Join(parent, "dist")
	require.NoError(tb, os.Mkdir(dir, 0o755))
	require.NoError(tb, os.WriteFile(filepath.Join(dir, "index.html"), []byte("built page"), 0o600))
	require.NoError(tb, os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("top secret"), 0o600))
	return dir
}

func testUpload(tb testing.TB, field, filename string, data []byte) *http.Request {
	tb.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	require.NoError(tb, err)
	_, err = fw.Write(data)
	require.NoError(tb, err)
	require.NoError(tb, mw.Close())

	req := testRequest(tb, http.MethodPost, "/api/media", buf.String())
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestNew_InvalidConfig(t *testing.T) {
	tests := map[string]struct {
		cfg     Config
		wantErr string
	}{
		"no schema":             {cfg: Config{Store: &fakeStore{}}, wantErr: "schema must not be nil"},
		"no store":              {cfg: Config{Schema: testServerSchema()}, wantErr: "store must not be nil"},
		"origin without scheme": {cfg: Config{Schema: testServerSchema(), Store: &fakeStore{}, AllowedOrigin: "cms.foalk.co.jp"}, wantErr: "invalid origin"},
		"origin of a file":      {cfg: Config{Schema: testServerSchema(), Store: &fakeStore{}, AllowedOrigin: "file:///etc"}, wantErr: "invalid origin"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := New(tt.cfg)

			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestNew_ContentEndpoints(t *testing.T) {
	tests := map[string]struct {
		store      *fakeStore
		method     string
		target     string
		body       string
		wantStatus int
		wantSubstr string
	}{
		"health": {
			store:      &fakeStore{},
			method:     http.MethodGet,
			target:     "/api/health",
			wantStatus: http.StatusOK,
			wantSubstr: `"ok":true`,
		},
		"schema": {
			store:      &fakeStore{},
			method:     http.MethodGet,
			target:     "/api/schema",
			wantStatus: http.StatusOK,
			wantSubstr: `"company"`,
		},
		"list entries": {
			store: &fakeStore{
				summaries: []store.EntrySummary{{Slug: "index", Summary: "FOALK"}},
			},
			method:     http.MethodGet,
			target:     "/api/collections/company/entries",
			wantStatus: http.StatusOK,
			wantSubstr: `"FOALK"`,
		},
		"list entries of an unknown collection": {
			store:      &fakeStore{err: store.ErrNotFound},
			method:     http.MethodGet,
			target:     "/api/collections/missing/entries",
			wantStatus: http.StatusNotFound,
			wantSubstr: "not found",
		},
		"get entry": {
			store:      &fakeStore{entry: &store.Entry{Slug: "index", Versions: map[string]string{"ja": "v1"}}},
			method:     http.MethodGet,
			target:     "/api/collections/company/entries/index",
			wantStatus: http.StatusOK,
			wantSubstr: `"versions":{"ja":"v1"}`,
		},
		"get entry not found": {
			store:      &fakeStore{},
			method:     http.MethodGet,
			target:     "/api/collections/company/entries/missing",
			wantStatus: http.StatusNotFound,
			wantSubstr: "not found",
		},
		"create entry trims the slug": {
			store:      &fakeStore{},
			method:     http.MethodPost,
			target:     "/api/collections/company/entries",
			body:       `{"slug":" other ","locales":{"default":{"title":"x"}}}`,
			wantStatus: http.StatusCreated,
			wantSubstr: `"slug":"other"`,
		},
		"create disallowed": {
			store:      &fakeStore{err: store.ErrNotAllowed},
			method:     http.MethodPost,
			target:     "/api/collections/company/entries",
			body:       `{"slug":"other","locales":{"default":{"title":"x"}}}`,
			wantStatus: http.StatusForbidden,
			wantSubstr: "not allowed",
		},
		"validation error maps to 400": {
			store:      &fakeStore{err: schema.ErrValidation},
			method:     http.MethodPut,
			target:     "/api/collections/company/entries/index",
			body:       `{"locales":{"ja":{}}}`,
			wantStatus: http.StatusBadRequest,
			wantSubstr: "validation failed",
		},
		"update entry": {
			store: &fakeStore{
				saveResult: &store.SaveResult{
					Commit: "abc1234",
					Build:  store.BuildResult{Ran: true, OK: true},
				},
			},
			method:     http.MethodPut,
			target:     "/api/collections/company/entries/index",
			body:       `{"locales":{"ja":{"title":"FOALK"}}}`,
			wantStatus: http.StatusOK,
			wantSubstr: `"abc1234"`,
		},
		"delete entry": {
			store: &fakeStore{
				saveResult: &store.SaveResult{Commit: "del1234"},
			},
			method:     http.MethodDelete,
			target:     "/api/collections/company/entries/index",
			wantStatus: http.StatusOK,
			wantSubstr: `"del1234"`,
		},
		"delete entry disallowed": {
			store:      &fakeStore{err: store.ErrNotAllowed},
			method:     http.MethodDelete,
			target:     "/api/collections/company/entries/index",
			wantStatus: http.StatusForbidden,
			wantSubstr: "not allowed",
		},
		"embedded admin html": {
			store:      &fakeStore{},
			method:     http.MethodGet,
			target:     "/",
			wantStatus: http.StatusOK,
			wantSubstr: "Udone CMS",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{SiteID: "test", Store: tt.store})

			rec := serve(h, testRequest(t, tt.method, tt.target, tt.body))

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
		})
	}
}

func TestNew_ErrorStatus(t *testing.T) {
	tests := map[string]struct {
		err        error
		wantStatus int
	}{
		"unauthorized":  {err: auth.ErrUnauthorized, wantStatus: http.StatusUnauthorized},
		"rate limited":  {err: auth.ErrRateLimited, wantStatus: http.StatusTooManyRequests},
		"invalid token": {err: auth.ErrInvalidToken, wantStatus: http.StatusBadRequest},
		"invalid slug":  {err: store.ErrInvalidSlug, wantStatus: http.StatusBadRequest},
		"validation":    {err: schema.ErrValidation, wantStatus: http.StatusBadRequest},
		"not found":     {err: store.ErrNotFound, wantStatus: http.StatusNotFound},
		"exists":        {err: store.ErrExists, wantStatus: http.StatusConflict},
		"changed":       {err: store.ErrChanged, wantStatus: http.StatusConflict},
		"not allowed":   {err: store.ErrNotAllowed, wantStatus: http.StatusForbidden},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Store: &fakeStore{err: tt.err}})

			rec := serve(h, testRequest(t, http.MethodGet, "/api/collections/company/entries/index", ""))

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.err.Error())
		})
	}
}

func TestNew_InternalErrorIsNotShown(t *testing.T) {
	h := testHandler(t, Config{Store: &fakeStore{err: errors.New("open /srv/site/secret: denied")}})

	rec := serve(h, testRequest(t, http.MethodGet, "/api/collections/company/entries/index", ""))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.JSONEq(t, `{"error":"internal server error"}`, rec.Body.String())
}

func TestNew_MalformedBody(t *testing.T) {
	tests := map[string]struct {
		method string
		target string
		body   string
	}{
		"create":                    {method: http.MethodPost, target: "/api/collections/company/entries", body: `{`},
		"update":                    {method: http.MethodPut, target: "/api/collections/company/entries/index", body: `{"locales":[]}`},
		"publish":                   {method: http.MethodPost, target: "/api/collections/company/entries/index/publish", body: ``},
		"publish over the limit":    {method: http.MethodPost, target: "/api/collections/company/entries/index/publish", body: `{"slug":"` + strings.Repeat("a", maxMediaBytes) + `"}`},
		"preview":                   {method: http.MethodPost, target: "/api/collections/company/entries/index/preview", body: `not json`},
		"set author":                {method: http.MethodPut, target: "/api/auth/me/author", body: `{"author":1}`},
		"magic link":                {method: http.MethodPost, target: "/api/auth/magic-link", body: `{`},
		"magic link over the limit": {method: http.MethodPost, target: "/api/auth/magic-link", body: `{"email":"` + strings.Repeat("a", 4096) + `"}`},
		"invite":                    {method: http.MethodPost, target: "/api/auth/users", body: `{`},
		"passkey login":             {method: http.MethodPost, target: "/api/auth/passkey/login/begin", body: `{`},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Auth: &fakeAuth{user: &auth.User{ID: "u1", Role: "admin"}, token: testSession}})
			req := testRequest(t, tt.method, tt.target, tt.body)
			addSession(req, testSession)

			rec := serve(h, req)

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), "invalid json")
		})
	}
}

func TestNew_VersionConflict(t *testing.T) {
	tests := map[string]struct {
		body       string
		wantStatus int
	}{
		"from the version there is now": {body: `{"locales":{"ja":{}},"from":{"ja":"v2"}}`, wantStatus: http.StatusOK},
		"from an older version":         {body: `{"locales":{"ja":{}},"from":{"ja":"v1"}}`, wantStatus: http.StatusConflict},
		"from no version":               {body: `{"locales":{"ja":{}}}`, wantStatus: http.StatusConflict},
	}
	routes := map[string]struct{ method, target string }{
		"publish": {http.MethodPost, "/api/collections/company/entries/index/publish"},
		"update":  {http.MethodPut, "/api/collections/company/entries/index"},
	}

	for routeName, route := range routes {
		for name, tt := range tests {
			t.Run(routeName+" "+name, func(t *testing.T) {
				h := testHandler(t, Config{Store: &fakeStore{versions: map[string]string{"ja": "v2"}}})

				rec := serve(h, testRequest(t, route.method, route.target, tt.body))

				assert.Equal(t, tt.wantStatus, rec.Code)
			})
		}
	}
}

func TestNew_PreviewDraft(t *testing.T) {
	const target = "/api/collections/company/entries/index/preview"
	failed := store.BuildResult{Ran: true, OK: false, Output: "build broke"}
	tests := map[string]struct {
		cfg        Config
		wantStatus int
		wantSubstr []string
	}{
		"links to the draft preview": {
			cfg:        Config{},
			wantStatus: http.StatusOK,
			wantSubstr: []string{`"ok":true`, `"previewUrl":"/draft-preview/"`},
		},
		"links to a preview server of its own": {
			cfg:        Config{DraftPreviewURL: "http://127.0.0.1:5000/"},
			wantStatus: http.StatusOK,
			wantSubstr: []string{`"previewUrl":"http://127.0.0.1:5000/"`},
		},
		"a build that failed is a result": {
			cfg:        Config{Store: &fakeStore{previewResult: failed}},
			wantStatus: http.StatusOK,
			wantSubstr: []string{`"ok":false`, "build broke"},
		},
		"a store error is not": {
			cfg:        Config{Store: &fakeStore{err: store.ErrInvalidSlug}},
			wantStatus: http.StatusBadRequest,
			wantSubstr: []string{"invalid slug"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rec := serve(testHandler(t, tt.cfg), testRequest(t, http.MethodPost, target, `{"locales":{"ja":{}}}`))

			assert.Equal(t, tt.wantStatus, rec.Code)
			for _, want := range tt.wantSubstr {
				assert.Contains(t, rec.Body.String(), want)
			}
		})
	}
}

// protectedRoutes are those that need an account.
var protectedRoutes = []struct{ method, target string }{
	{http.MethodPut, "/api/auth/me/author"},
	{http.MethodPost, "/api/auth/users"},
	{http.MethodPost, "/api/auth/passkey/register/begin"},
	{http.MethodPost, "/api/auth/passkey/register/finish"},
	{http.MethodGet, "/api/schema"},
	{http.MethodGet, "/api/collections/company/entries"},
	{http.MethodPost, "/api/collections/company/entries"},
	{http.MethodGet, "/api/collections/company/entries/index"},
	{http.MethodPut, "/api/collections/company/entries/index"},
	{http.MethodDelete, "/api/collections/company/entries/index"},
	{http.MethodPost, "/api/collections/company/entries/index/preview"},
	{http.MethodPost, "/api/collections/company/entries/index/publish"},
	{http.MethodGet, "/api/media/logo.png"},
	{http.MethodPost, "/api/media"},
	{http.MethodGet, "/draft-preview/"},
}

func TestNew_ProtectedRoutesNeedSession(t *testing.T) {
	sessions := map[string]struct {
		cookie     string
		sessionErr error
	}{
		"no cookie":                        {},
		"unknown session":                  {cookie: "forged"},
		"session that cannot be looked up": {cookie: testSession, sessionErr: errors.New("database is locked")},
	}

	for name, tt := range sessions {
		for _, route := range protectedRoutes {
			t.Run(name+" "+route.method+" "+route.target, func(t *testing.T) {
				h := testHandler(t, Config{
					Auth: &fakeAuth{
						user:       &auth.User{ID: "u1", Role: "admin"},
						token:      testSession,
						sessionErr: tt.sessionErr,
					},
					DraftDistDir: testSite(t),
				})
				req := testRequest(t, route.method, route.target, "{}")
				if tt.cookie != "" {
					addSession(req, tt.cookie)
				}

				rec := serve(h, req)

				assert.Equal(t, http.StatusUnauthorized, rec.Code)
				assert.JSONEq(t, `{"error":"unauthorized"}`, rec.Body.String())
			})
		}
	}
}

func TestNew_WritesNeedCSRFHeader(t *testing.T) {
	routes := []struct{ method, target string }{
		{http.MethodPost, "/api/auth/magic-link"},
		{http.MethodPost, "/api/auth/logout"},
		{http.MethodPost, "/api/auth/passkey/login/begin"},
		{http.MethodPost, "/api/auth/passkey/login/finish"},
	}
	for _, route := range protectedRoutes {
		if route.method != http.MethodGet {
			routes = append(routes, route)
		}
	}

	for _, route := range routes {
		t.Run(route.method+" "+route.target, func(t *testing.T) {
			h := testHandler(t, Config{Auth: &fakeAuth{user: &auth.User{ID: "u1", Role: "admin"}, token: testSession}})
			req := testRequest(t, route.method, route.target, "{}")
			req.Header.Del(csrfHeaderName)
			addSession(req, testSession)

			rec := serve(h, req)

			assert.Equal(t, http.StatusForbidden, rec.Code)
			assert.Contains(t, rec.Body.String(), "missing csrf header")
		})
	}
}

func TestNew_SignedInPublish(t *testing.T) {
	h := testHandler(t, Config{Auth: &fakeAuth{user: &auth.User{ID: "u1", Role: "editor"}, token: testSession}})
	req := testRequest(t, http.MethodPost, "/api/collections/company/entries/index/publish", `{"locales":{"ja":{"title":"Published"}}}`)
	addSession(req, testSession)

	rec := serve(h, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"Published"`)
}

func TestNew_InviteUser(t *testing.T) {
	tests := map[string]struct {
		role       string
		err        error
		wantStatus int
		wantSubstr string
	}{
		"by an admin":         {role: "admin", wantStatus: http.StatusCreated, wantSubstr: `"new@foalk.co.jp"`},
		"by an editor":        {role: "editor", wantStatus: http.StatusForbidden, wantSubstr: "admin role required"},
		"by nobody's role":    {role: "", wantStatus: http.StatusForbidden, wantSubstr: "admin role required"},
		"that cannot be kept": {role: "admin", err: errors.New("disk full"), wantStatus: http.StatusInternalServerError, wantSubstr: "internal server error"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Auth: &fakeAuth{user: &auth.User{ID: "u1", Role: tt.role}, token: testSession, err: tt.err}})
			req := testRequest(t, http.MethodPost, "/api/auth/users", `{"email":"new@foalk.co.jp","role":"editor"}`)
			addSession(req, testSession)

			rec := serve(h, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
		})
	}
}

func TestNew_AuthMe(t *testing.T) {
	user := &auth.User{ID: "u1", Email: "daichi@foalk.co.jp", Role: "editor"}
	tests := map[string]struct {
		auth authService
		want string
	}{
		"auth is off":     {want: `{"authEnabled":false}`},
		"not signed in":   {auth: &fakeAuth{user: user, token: "another"}, want: `{"authEnabled":true,"user":null,"passkeyCount":0}`},
		"signed in":       {auth: &fakeAuth{user: user, token: testSession, passkeys: []string{"laptop"}}, want: `{"authEnabled":true,"passkeyCount":1,"user":{"id":"u1","email":"daichi@foalk.co.jp","role":"editor","author":"","createdAt":0}}`},
		"without a count": {auth: &fakeAuth{user: user, token: testSession, err: errors.New("locked")}, want: `{"authEnabled":true,"passkeyCount":0,"user":{"id":"u1","email":"daichi@foalk.co.jp","role":"editor","author":"","createdAt":0}}`},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req := testRequest(t, http.MethodGet, "/api/auth/me", "")
			addSession(req, testSession)

			rec := serve(testHandler(t, Config{Auth: tt.auth}), req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.JSONEq(t, tt.want, rec.Body.String())
		})
	}
}

func TestNew_MagicLinkRequest(t *testing.T) {
	tests := map[string]struct {
		err        error
		wantStatus int
	}{
		"sent":         {wantStatus: http.StatusOK},
		"rate limited": {err: auth.ErrRateLimited, wantStatus: http.StatusTooManyRequests},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Auth: &fakeAuth{err: tt.err}})

			rec := serve(h, testRequest(t, http.MethodPost, "/api/auth/magic-link", `{"email":"daichi@foalk.co.jp"}`))

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestNew_MagicLinkVerify(t *testing.T) {
	tests := map[string]struct {
		target       string
		secure       bool
		err          error
		wantLocation string
		wantCookie   bool
	}{
		"the link sent":              {target: "/api/auth/verify?token=link", wantLocation: "/", wantCookie: true},
		"the link sent on https":     {target: "/api/auth/verify?token=link", secure: true, wantLocation: "/", wantCookie: true},
		"another link":               {target: "/api/auth/verify?token=forged", wantLocation: "/?authError=invalid_token"},
		"no token":                   {target: "/api/auth/verify", wantLocation: "/?authError=invalid_token"},
		"a link that cannot be read": {target: "/api/auth/verify?token=link", err: errors.New("database is locked"), wantLocation: "/?authError=invalid_token"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{
				Auth:         &fakeAuth{user: &auth.User{ID: "u1"}, token: testSession, linkToken: "link", err: tt.err},
				SecureCookie: tt.secure,
			})

			rec := serve(h, httptest.NewRequest(http.MethodGet, tt.target, nil))

			assert.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tt.wantLocation, rec.Header().Get("Location"))
			cookies := rec.Result().Cookies()
			if !tt.wantCookie {
				assert.Empty(t, cookies)
				return
			}
			require.Len(t, cookies, 1)
			assert.Equal(t, testSession, cookies[0].Value)
			assert.True(t, cookies[0].HttpOnly)
			assert.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)
			assert.Equal(t, tt.secure, cookies[0].Secure)
		})
	}
}

func TestNew_Logout(t *testing.T) {
	tests := map[string]struct {
		err         error
		wantRevoked bool
	}{
		"revokes the session":                      {wantRevoked: true},
		"clears the cookie if it cannot revoke it": {err: errors.New("database is locked")},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Auth: &fakeAuth{user: &auth.User{ID: "u1"}, token: testSession, err: tt.err}})
			logout := testRequest(t, http.MethodPost, "/api/auth/logout", "")
			addSession(logout, testSession)

			rec := serve(h, logout)

			assert.Equal(t, http.StatusOK, rec.Code)
			cookies := rec.Result().Cookies()
			require.Len(t, cookies, 1)
			assert.Equal(t, sessionCookieName, cookies[0].Name)
			assert.Negative(t, cookies[0].MaxAge)

			after := testRequest(t, http.MethodGet, "/api/schema", "")
			addSession(after, testSession)
			assert.Equal(t, tt.wantRevoked, serve(h, after).Code == http.StatusUnauthorized)
		})
	}
}

func TestNew_PasskeyRegister(t *testing.T) {
	const finish = "/api/auth/passkey/register/finish?name=laptop&challengeId="
	tests := map[string]struct {
		target       string
		body         string
		err          error
		wantStatus   int
		wantSubstr   string
		wantPasskeys []string
	}{
		"begin":                       {target: "/api/auth/passkey/register/begin", wantStatus: http.StatusOK, wantSubstr: `"challengeId":"` + fakeRegisterChallenge + `"`},
		"begin fails":                 {target: "/api/auth/passkey/register/begin", err: errors.New("locked"), wantStatus: http.StatusInternalServerError, wantSubstr: "internal server error"},
		"finish":                      {target: finish + fakeRegisterChallenge, body: `{}`, wantStatus: http.StatusOK, wantSubstr: `"ok":true`, wantPasskeys: []string{"laptop"}},
		"finish of another challenge": {target: finish + "forged", body: `{}`, wantStatus: http.StatusBadRequest, wantSubstr: "invalid or expired token"},
		"finish fails":                {target: finish + fakeRegisterChallenge, body: `{}`, err: errors.New("locked"), wantStatus: http.StatusInternalServerError, wantSubstr: `"internal server error"`},
		"finish over the limit":       {target: finish + fakeRegisterChallenge, body: strings.Repeat(" ", maxPasskeyBytes+1), wantStatus: http.StatusBadRequest, wantSubstr: "too large"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fa := &fakeAuth{user: &auth.User{ID: "u1"}, token: testSession, err: tt.err}
			req := testRequest(t, http.MethodPost, tt.target, tt.body)
			addSession(req, testSession)

			rec := serve(testHandler(t, Config{Auth: fa}), req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
			assert.Equal(t, tt.wantPasskeys, fa.passkeys)
		})
	}
}

func TestNew_PasskeyLogin(t *testing.T) {
	const (
		begin  = "/api/auth/passkey/login/begin"
		finish = "/api/auth/passkey/login/finish?challengeId="
	)
	tests := map[string]struct {
		target     string
		body       string
		err        error
		wantStatus int
		wantSubstr string
		wantCookie bool
	}{
		"begin for an account":        {target: begin, body: `{"email":"daichi@foalk.co.jp"}`, wantStatus: http.StatusOK, wantSubstr: `"challengeId":"` + fakeLoginChallenge + `"`},
		"begin for any account":       {target: begin, wantStatus: http.StatusOK, wantSubstr: `"challengeId":"` + fakeLoginChallenge + `"`},
		"begin without a passkey":     {target: begin, err: auth.ErrUnauthorized, wantStatus: http.StatusUnauthorized, wantSubstr: "unauthorized"},
		"finish":                      {target: finish + fakeLoginChallenge, body: `{}`, wantStatus: http.StatusOK, wantSubstr: `"id":"u1"`, wantCookie: true},
		"finish of another challenge": {target: finish + "forged", body: `{}`, wantStatus: http.StatusUnauthorized, wantSubstr: "invalid or expired token"},
		"finish fails":                {target: finish + fakeLoginChallenge, body: `{}`, err: errors.New("locked"), wantStatus: http.StatusInternalServerError, wantSubstr: `"internal server error"`},
		"finish over the limit":       {target: finish + fakeLoginChallenge, body: strings.Repeat(" ", maxPasskeyBytes+1), wantStatus: http.StatusUnauthorized, wantSubstr: "too large"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Auth: &fakeAuth{user: &auth.User{ID: "u1"}, token: testSession, err: tt.err}})

			rec := serve(h, testRequest(t, http.MethodPost, tt.target, tt.body))

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
			assert.Equal(t, tt.wantCookie, len(rec.Result().Cookies()) == 1)
		})
	}
}

func TestNew_AuthRoutesWithoutAuth(t *testing.T) {
	routes := []struct{ method, target string }{
		{http.MethodPut, "/api/auth/me/author"},
		{http.MethodPost, "/api/auth/magic-link"},
		{http.MethodPost, "/api/auth/users"},
		{http.MethodPost, "/api/auth/passkey/register/begin"},
		{http.MethodPost, "/api/auth/passkey/register/finish"},
		{http.MethodPost, "/api/auth/passkey/login/begin"},
		{http.MethodPost, "/api/auth/passkey/login/finish"},
	}

	for _, route := range routes {
		t.Run(route.method+" "+route.target, func(t *testing.T) {
			rec := serve(testHandler(t, Config{}), testRequest(t, route.method, route.target, "{}"))

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.JSONEq(t, `{"error":"auth is disabled"}`, rec.Body.String())
		})
	}
}

func TestNew_MagicLinkVerifyWithoutAuth(t *testing.T) {
	rec := serve(testHandler(t, Config{}), httptest.NewRequest(http.MethodGet, "/api/auth/verify?token=link", nil))

	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/", rec.Header().Get("Location"))
	assert.Empty(t, rec.Result().Cookies())
}

func TestNew_UploadMedia(t *testing.T) {
	st := &fakeStore{}

	rec := serve(testHandler(t, Config{Store: st}), testUpload(t, "file", "logo.png", []byte("png-bytes")))

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.JSONEq(t, `{"url":"/uploads/logo.png"}`, rec.Body.String())
	assert.Equal(t, []byte("png-bytes"), st.media["logo.png"])
}

func TestNew_UploadMediaRefused(t *testing.T) {
	tests := map[string]struct {
		req        *http.Request
		err        error
		wantStatus int
		wantSubstr string
	}{
		"not multipart":  {req: testRequest(t, http.MethodPost, "/api/media", "png-bytes"), wantStatus: http.StatusBadRequest, wantSubstr: "invalid multipart upload"},
		"another field":  {req: testUpload(t, "image", "logo.png", nil), wantStatus: http.StatusBadRequest, wantSubstr: "missing file field"},
		"over the limit": {req: testUpload(t, "file", "logo.png", make([]byte, maxMediaBytes)), wantStatus: http.StatusBadRequest, wantSubstr: "invalid multipart upload"},
		"by the store":   {req: testUpload(t, "file", "logo.png", nil), err: store.ErrNotAllowed, wantStatus: http.StatusForbidden, wantSubstr: "not allowed"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			st := &fakeStore{err: tt.err}

			rec := serve(testHandler(t, Config{Store: st}), tt.req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
			assert.Empty(t, st.media)
		})
	}
}

// An upload may hold a script, so a browser must neither run it on this origin
// nor guess that it is a page.
func TestNew_GetMedia(t *testing.T) {
	tests := map[string]struct {
		name     string
		wantType string
	}{
		"a page":            {name: "page.html", wantType: "text/html"},
		"without extension": {name: "page", wantType: "application/octet-stream"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{Store: &fakeStore{media: map[string][]byte{tt.name: []byte("<script>")}}})

			rec := serve(h, httptest.NewRequest(http.MethodGet, "/api/media/"+tt.name, nil))

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "<script>", rec.Body.String())
			assert.Contains(t, rec.Header().Get("Content-Type"), tt.wantType)
			assert.Equal(t, "sandbox", rec.Header().Get("Content-Security-Policy"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		})
	}
}

func TestNew_GetMediaNotFound(t *testing.T) {
	rec := serve(testHandler(t, Config{}), httptest.NewRequest(http.MethodGet, "/api/media/missing.png", nil))

	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestNew_CSRFAndOriginWithoutAuth(t *testing.T) {
	tests := map[string]struct {
		allowedOrigin string
		host          string
		origin        string
		csrf          string
		wantStatus    int
		wantSubstr    string
	}{
		"missing csrf header returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "missing csrf header",
		},
		"another csrf header value returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			csrf:          "XMLHttpRequest",
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "missing csrf header",
		},
		"cross-origin request returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			origin:        "https://evil.example",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "forbidden origin",
		},
		"another port of this host returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			origin:        "http://127.0.0.1:5000",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "forbidden origin",
		},
		"null origin returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			origin:        "null",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "forbidden origin",
		},
		"mismatched host returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "evil.example:4199",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "forbidden host",
		},
		"http downgrade rejected for https origin": {
			allowedOrigin: "https://cms.foalk.co.jp",
			host:          "cms.foalk.co.jp",
			origin:        "http://cms.foalk.co.jp",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusForbidden,
			wantSubstr:    "forbidden origin",
		},
		"matching https origin succeeds": {
			allowedOrigin: "https://cms.foalk.co.jp",
			host:          "cms.foalk.co.jp",
			origin:        "https://cms.foalk.co.jp",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusOK,
			wantSubstr:    `"ok"`,
		},
		"same origin loopback ip succeeds": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			origin:        "http://127.0.0.1:4199",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusOK,
			wantSubstr:    `"ok"`,
		},
		"equivalent localhost origin succeeds": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "localhost:4199",
			origin:        "http://localhost:4199",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusOK,
			wantSubstr:    `"ok"`,
		},
		"equivalent ipv6 loopback origin succeeds": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "[::1]:4199",
			origin:        "http://[::1]:4199",
			csrf:          csrfHeaderValue,
			wantStatus:    http.StatusOK,
			wantSubstr:    `"ok"`,
		},
		"no origin set, cross-origin request returns 403": {
			host:       "cms.foalk.co.jp",
			origin:     "https://evil.example",
			csrf:       csrfHeaderValue,
			wantStatus: http.StatusForbidden,
			wantSubstr: "forbidden origin",
		},
		"no origin set, same host succeeds": {
			host:       "cms.foalk.co.jp",
			origin:     "https://cms.foalk.co.jp",
			csrf:       csrfHeaderValue,
			wantStatus: http.StatusOK,
			wantSubstr: `"ok"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{
				Store:         &fakeStore{saveResult: &store.SaveResult{Commit: "ok"}},
				AllowedOrigin: tt.allowedOrigin,
			})
			req := testRequest(t, http.MethodPost, "/api/collections/company/entries/index/publish", `{"locales":{"ja":{"title":"FOALK"}}}`)
			req.Host = tt.host
			req.Header.Set(csrfHeaderName, tt.csrf)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}

			rec := serve(h, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
		})
	}
}

func TestNew_Host(t *testing.T) {
	tests := map[string]struct {
		host       string
		target     string
		wantStatus int
	}{
		"content for another host returns 403":       {host: "evil.example:4199", target: "/api/collections/company/entries", wantStatus: http.StatusForbidden},
		"admin UI for another host returns 403":      {host: "evil.example:4199", target: "/", wantStatus: http.StatusForbidden},
		"preview for another host returns 403":       {host: "evil.example:4199", target: "/preview/", wantStatus: http.StatusForbidden},
		"draft preview for another host returns 403": {host: "evil.example:4199", target: "/draft-preview/", wantStatus: http.StatusForbidden},
		"another port returns 403":                   {host: "127.0.0.1:4200", target: "/api/schema", wantStatus: http.StatusForbidden},
		"health check for another host succeeds":     {host: "10.0.0.5:4199", target: "/api/health", wantStatus: http.StatusOK},
		"content for this host succeeds":             {host: "127.0.0.1:4199", target: "/api/collections/company/entries", wantStatus: http.StatusOK},
		"content for localhost succeeds":             {host: "localhost:4199", target: "/api/schema", wantStatus: http.StatusOK},
		"preview for this host succeeds":             {host: "127.0.0.1:4199", target: "/preview/", wantStatus: http.StatusOK},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := testSite(t)
			h := testHandler(t, Config{DistDir: dir, DraftDistDir: dir, AllowedOrigin: "http://127.0.0.1:4199"})
			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			req.Host = tt.host

			rec := serve(h, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestNew_SetAuthor(t *testing.T) {
	tests := map[string]struct {
		author     string
		signedIn   bool
		err        error
		wantStatus int
		wantAuthor string
	}{
		"a listed author":     {author: "taro", signedIn: true, wantStatus: http.StatusOK, wantAuthor: "taro"},
		"nobody":              {author: "", signedIn: true, wantStatus: http.StatusOK, wantAuthor: ""},
		"an unlisted name":    {author: "jiro", signedIn: true, wantStatus: http.StatusBadRequest, wantAuthor: "hanako"},
		"not signed in":       {author: "taro", signedIn: false, wantStatus: http.StatusUnauthorized, wantAuthor: "hanako"},
		"that cannot be kept": {author: "taro", signedIn: true, err: errors.New("disk full"), wantStatus: http.StatusInternalServerError, wantAuthor: "hanako"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fa := &fakeAuth{user: &auth.User{ID: "u1", Role: "editor", Author: "hanako"}, token: testSession, err: tt.err}
			sch := testServerSchema()
			sch.Authors = []schema.Author{{ID: "hanako", Name: "Hanako"}, {ID: "taro", Name: "Taro"}}
			body, err := json.Marshal(map[string]string{"author": tt.author})
			require.NoError(t, err)
			req := testRequest(t, http.MethodPut, "/api/auth/me/author", string(body))
			if tt.signedIn {
				addSession(req, testSession)
			}

			rec := serve(testHandler(t, Config{Schema: sch, Auth: fa}), req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantAuthor, fa.user.Author)
		})
	}
}

func TestNew_Previews(t *testing.T) {
	tests := map[string]struct {
		target       string
		signedIn     bool
		wantStatus   int
		wantLocation string
		wantBody     string
	}{
		"the built site is public":          {target: "/preview/", wantStatus: http.StatusOK, wantBody: "built page"},
		"the built site without slash":      {target: "/preview", wantStatus: http.StatusMovedPermanently, wantLocation: "/preview/"},
		"a page that is not there":          {target: "/preview/missing", wantStatus: http.StatusNotFound},
		"the draft when signed in":          {target: "/draft-preview/", signedIn: true, wantStatus: http.StatusOK, wantBody: "built page"},
		"the draft when not signed in":      {target: "/draft-preview/", wantStatus: http.StatusUnauthorized},
		"the draft page when not signed in": {target: "/draft-preview/index.html", wantStatus: http.StatusUnauthorized},
		"the draft without slash":           {target: "/draft-preview", wantStatus: http.StatusMovedPermanently, wantLocation: "/draft-preview/"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{
				DistDir:      testSite(t),
				DraftDistDir: testSite(t),
				Auth:         &fakeAuth{user: &auth.User{ID: "u1"}, token: testSession},
			})
			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			if tt.signedIn {
				addSession(req, testSession)
			}

			rec := serve(h, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantLocation, rec.Header().Get("Location"))
			assert.Contains(t, rec.Body.String(), tt.wantBody)
			assert.NotContains(t, rec.Body.String(), "top secret")
		})
	}
}

// The status of a path that is not valid differs by platform.
func TestNew_PreviewStaysInSite(t *testing.T) {
	tests := map[string]string{
		"dots":           "/preview/../secret.txt",
		"encoded dots":   "/preview/%2e%2e/secret.txt",
		"encoded slash":  "/preview/..%2Fsecret.txt",
		"with backslash": "/preview/..%5Csecret.txt",
	}

	for name, target := range tests {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t, Config{DistDir: testSite(t)})

			rec := serve(h, httptest.NewRequest(http.MethodGet, target, nil))

			assert.NotEqual(t, http.StatusOK, rec.Code)
			assert.NotContains(t, rec.Body.String(), "top secret")
		})
	}
}

func TestNew_HealthPreviewURLs(t *testing.T) {
	tests := map[string]struct {
		cfg  Config
		want string
	}{
		"none": {
			want: `{"ok":true,"siteId":"default","auth":false,"preview":false,"previewUrl":"","draftPreview":false,"draftPreviewUrl":""}`,
		},
		"on this server": {
			cfg:  Config{SiteID: "foalk", DistDir: "dist", DraftDistDir: "draft", Auth: &fakeAuth{}},
			want: `{"ok":true,"siteId":"foalk","auth":true,"preview":true,"previewUrl":"/preview/","draftPreview":true,"draftPreviewUrl":"/draft-preview/"}`,
		},
		"on servers of their own": {
			cfg:  Config{DistDir: "dist", PreviewURL: "http://127.0.0.1:5000/", DraftDistDir: "draft", DraftPreviewURL: "http://127.0.0.1:5001/"},
			want: `{"ok":true,"siteId":"default","auth":false,"preview":true,"previewUrl":"http://127.0.0.1:5000/","draftPreview":true,"draftPreviewUrl":"http://127.0.0.1:5001/"}`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rec := serve(testHandler(t, tt.cfg), httptest.NewRequest(http.MethodGet, "/api/health", nil))

			assert.JSONEq(t, tt.want, rec.Body.String())
		})
	}
}

// A browser runs no module that comes with another type, and Windows may have
// one of its own for these extensions.
func TestNew_AssetTypes(t *testing.T) {
	assets, err := ui.FS()
	require.NoError(t, err)
	tests := map[string]struct {
		pattern  string
		wantType string
	}{
		"script":     {pattern: "src/*.js", wantType: "application/javascript; charset=utf-8"},
		"stylesheet": {pattern: "src/*.css", wantType: "text/css; charset=utf-8"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			names, err := fs.Glob(assets, tt.pattern)
			require.NoError(t, err)
			require.NotEmpty(t, names)

			rec := serve(testHandler(t, Config{}), httptest.NewRequest(http.MethodGet, "/"+names[0], nil))

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tt.wantType, rec.Header().Get("Content-Type"))
		})
	}
}

func TestNewPreviewHandler(t *testing.T) {
	signedIn := &fakeAuth{user: &auth.User{ID: "u1"}, token: testSession}
	tests := map[string]struct {
		auth       sessionAuthenticator
		host       string // 127.0.0.1 with a port unless given
		target     string
		cookie     string
		wantStatus int
		wantBody   string
	}{
		"open":                 {target: "/", wantStatus: http.StatusOK, wantBody: "built page"},
		"by name":              {host: "localhost:50123", target: "/", wantStatus: http.StatusOK, wantBody: "built page"},
		"by IPv6 address":      {host: "[::1]:50123", target: "/", wantStatus: http.StatusOK, wantBody: "built page"},
		"another host":         {host: "evil.example:50123", target: "/", wantStatus: http.StatusForbidden, wantBody: "forbidden host"},
		"another, signed in":   {auth: signedIn, host: "evil.example:50123", target: "/", cookie: testSession, wantStatus: http.StatusForbidden, wantBody: "forbidden host"},
		"open, file outside":   {target: "/../secret.txt", wantStatus: http.StatusNotFound},
		"signed in":            {auth: signedIn, target: "/", cookie: testSession, wantStatus: http.StatusOK, wantBody: "built page"},
		"no cookie":            {auth: signedIn, target: "/", wantStatus: http.StatusUnauthorized},
		"unknown session":      {auth: signedIn, target: "/", cookie: "forged", wantStatus: http.StatusUnauthorized},
		"session lookup fails": {auth: &fakeAuth{sessionErr: errors.New("database is locked")}, target: "/", cookie: testSession, wantStatus: http.StatusUnauthorized},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			req.Host = cmp.Or(tt.host, "127.0.0.1:50123")
			if tt.cookie != "" {
				addSession(req, tt.cookie)
			}

			rec := serve(NewPreviewHandler(testSite(t), tt.auth), req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantBody)
			assert.NotContains(t, rec.Body.String(), "top secret")
		})
	}
}
