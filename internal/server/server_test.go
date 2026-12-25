package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/store"
)

func testServerSchema() *schema.Schema {
	return &schema.Schema{
		Collections: []schema.Collection{
			{Name: "company", Folder: "src/content/company", Create: false},
		},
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
		"get entry not found": {
			store:      &fakeStore{err: store.ErrNotFound},
			method:     http.MethodGet,
			target:     "/api/collections/company/entries/missing",
			wantStatus: http.StatusNotFound,
			wantSubstr: "not found",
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
			h, err := New(Config{
				SiteID: "test",
				Schema: testServerSchema(),
				Store:  tt.store,
			})
			require.NoError(t, err)

			req := httptest.NewRequest(tt.method, tt.target, bytes.NewBufferString(tt.body))
			if tt.method != http.MethodGet && tt.method != http.MethodHead {
				req.Header.Set(csrfHeaderName, csrfHeaderValue)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
		})
	}
}

func TestNew_AuthAndCSRF(t *testing.T) {
	tests := map[string]struct {
		role       string
		method     string
		target     string
		body       string
		withCookie bool
		withCSRF   bool
		wantStatus int
		wantSubstr string
	}{
		"unauthenticated schema returns 401": {
			role:       "admin",
			method:     http.MethodGet,
			target:     "/api/schema",
			wantStatus: http.StatusUnauthorized,
			wantSubstr: "unauthorized",
		},
		"missing csrf header returns 403": {
			role:       "admin",
			method:     http.MethodPost,
			target:     "/api/auth/magic-link",
			body:       `{"email":"daichi@foalk.co.jp"}`,
			wantStatus: http.StatusForbidden,
			wantSubstr: "csrf",
		},
		"non-admin invite returns 403": {
			role:       "editor",
			method:     http.MethodPost,
			target:     "/api/auth/users",
			body:       `{"email":"new@foalk.co.jp"}`,
			withCookie: true,
			withCSRF:   true,
			wantStatus: http.StatusForbidden,
			wantSubstr: "admin role required",
		},
		"authenticated draft save succeeds": {
			role:       "admin",
			method:     http.MethodPut,
			target:     "/api/collections/company/entries/index/draft",
			body:       `{"locales":{"ja":{"title":"Draft"}}}`,
			withCookie: true,
			withCSRF:   true,
			wantStatus: http.StatusOK,
			wantSubstr: `"Draft"`,
		},
		"authenticated publish succeeds": {
			role:       "admin",
			method:     http.MethodPost,
			target:     "/api/collections/company/entries/index/publish",
			body:       `{"locales":{"ja":{"title":"Published"}}}`,
			withCookie: true,
			withCSRF:   true,
			wantStatus: http.StatusOK,
			wantSubstr: `"Published"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fa := &fakeAuth{
				user:  &auth.User{ID: "u1", Email: "daichi@foalk.co.jp", Role: tt.role},
				token: "valid-sess",
			}
			h, err := New(Config{
				Schema: testServerSchema(),
				Store:  &fakeStore{},
				Drafts: &fakeDraftStore{},
				Auth:   fa,
			})
			require.NoError(t, err)

			req := httptest.NewRequest(tt.method, tt.target, bytes.NewBufferString(tt.body))
			if tt.withCSRF {
				req.Header.Set(csrfHeaderName, csrfHeaderValue)
			}
			if tt.withCookie {
				req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "valid-sess"})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
		})
	}
}

func TestNew_UploadMedia(t *testing.T) {
	h, err := New(Config{
		Schema: testServerSchema(),
		Store:  &fakeStore{mediaURL: "/uploads/logo.png"},
	})
	require.NoError(t, err)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "logo.png")
	require.NoError(t, err)
	_, err = fw.Write([]byte("png-bytes"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/media", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusCreated, rec.Code)
	var out map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Equal(t, "/uploads/logo.png", out["url"])
}

func TestNew_PublishSingleLocalePreservesOtherDraft(t *testing.T) {
	ds := &fakeDraftStore{
		draft: &store.Draft{
			Collection: "company",
			Slug:       "index",
			Locales: map[string]map[string]any{
				"ja": {"title": "JA Draft"},
				"en": {"title": "EN Draft"},
			},
		},
	}
	h, err := New(Config{
		Schema: testServerSchema(),
		Store:  &fakeStore{},
		Drafts: ds,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/collections/company/entries/index/publish",
		bytes.NewBufferString(`{"locales":{"ja":{"title":"JA Published"}}}`),
	)
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, ds.draft)
	assert.NotContains(t, ds.draft.Locales, "ja")
	assert.Equal(t, "EN Draft", ds.draft.Locales["en"]["title"])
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
		"cross-origin request returns 403": {
			allowedOrigin: "http://127.0.0.1:4199",
			host:          "127.0.0.1:4199",
			origin:        "https://evil.example",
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
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h, err := New(Config{
				Schema:        testServerSchema(),
				Store:         &fakeStore{saveResult: &store.SaveResult{Commit: "ok"}},
				AllowedOrigin: tt.allowedOrigin,
			})
			require.NoError(t, err)

			req := httptest.NewRequest(
				http.MethodPost,
				"/api/collections/company/entries/index/publish",
				bytes.NewBufferString(`{"locales":{"ja":{"title":"FOALK"}}}`),
			)
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.csrf != "" {
				req.Header.Set(csrfHeaderName, tt.csrf)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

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
		"content for another host returns 403":   {host: "evil.example:4199", target: "/api/collections/company/entries", wantStatus: http.StatusForbidden},
		"admin UI for another host returns 403":  {host: "evil.example:4199", target: "/", wantStatus: http.StatusForbidden},
		"another port returns 403":               {host: "127.0.0.1:4200", target: "/api/schema", wantStatus: http.StatusForbidden},
		"health check for another host succeeds": {host: "10.0.0.5:4199", target: "/api/health", wantStatus: http.StatusOK},
		"content for this host succeeds":         {host: "127.0.0.1:4199", target: "/api/collections/company/entries", wantStatus: http.StatusOK},
		"content for localhost succeeds":         {host: "localhost:4199", target: "/api/schema", wantStatus: http.StatusOK},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h, err := New(Config{
				Schema:        testServerSchema(),
				Store:         &fakeStore{},
				AllowedOrigin: "http://127.0.0.1:4199",
			})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestNew_SetAuthor(t *testing.T) {
	tests := map[string]struct {
		author     string
		signedIn   bool
		wantStatus int
		wantAuthor string
	}{
		"a listed author":  {author: "taro", signedIn: true, wantStatus: http.StatusOK, wantAuthor: "taro"},
		"nobody":           {author: "", signedIn: true, wantStatus: http.StatusOK, wantAuthor: ""},
		"an unlisted name": {author: "jiro", signedIn: true, wantStatus: http.StatusBadRequest, wantAuthor: "hanako"},
		"not signed in":    {author: "taro", signedIn: false, wantStatus: http.StatusUnauthorized, wantAuthor: "hanako"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fa := &fakeAuth{user: &auth.User{ID: "u1", Role: "editor", Author: "hanako"}, token: "valid-sess"}
			sch := testServerSchema()
			sch.Authors = []schema.Author{{ID: "hanako", Name: "Hanako"}, {ID: "taro", Name: "Taro"}}
			h, err := New(Config{Schema: sch, Store: &fakeStore{}, Auth: fa})
			require.NoError(t, err)

			body, err := json.Marshal(map[string]string{"author": tt.author})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPut, "/api/auth/me/author", bytes.NewReader(body))
			req.Header.Set(csrfHeaderName, csrfHeaderValue)
			if tt.signedIn {
				req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "valid-sess"})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantAuthor, fa.user.Author)
		})
	}
}
