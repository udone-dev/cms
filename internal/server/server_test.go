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

func TestServer_Endpoints(t *testing.T) {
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
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantSubstr)
		})
	}
}

func TestServer_AuthAndCSRF(t *testing.T) {
	fa := &fakeAuth{
		user:  &auth.User{ID: "u1", Email: "daichi@foalk.co.jp", Role: "admin"},
		token: "valid-sess",
	}
	h, err := New(Config{
		Schema: testServerSchema(),
		Store:  &fakeStore{},
		Drafts: &fakeDraftStore{},
		Auth:   fa,
	})
	require.NoError(t, err)

	// Unauthenticated schema request returns 401.
	req := httptest.NewRequest(http.MethodGet, "/api/schema", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Mutating request without CSRF header returns 403.
	req = httptest.NewRequest(http.MethodPost, "/api/auth/magic-link", bytes.NewBufferString(`{"email":"daichi@foalk.co.jp"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Authenticated draft save with CSRF header succeeds.
	req = httptest.NewRequest(http.MethodPut, "/api/collections/company/entries/index/draft", bytes.NewBufferString(`{"locales":{"ja":{"title":"Draft"}}}`))
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "valid-sess"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"Draft"`)

	// Publish clears draft and returns commit/build result.
	req = httptest.NewRequest(http.MethodPost, "/api/collections/company/entries/index/publish", nil)
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "valid-sess"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestServer_UploadMedia(t *testing.T) {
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
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusCreated, rec.Code)
	var out map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Equal(t, "/uploads/logo.png", out["url"])
}
