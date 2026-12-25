package github

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApp(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	issued, lifetime := 0, time.Hour
	mux := http.NewServeMux()
	asApp := func(r *http.Request) {
		signed := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := jwt.ParseWithClaims(signed, &jwt.RegisteredClaims{}, func(*jwt.Token) (any, error) { return &key.PublicKey, nil })
		if assert.NoError(t, err) {
			issuer, err := claims.Claims.GetIssuer()
			assert.NoError(t, err)
			assert.Equal(t, "42", issuer)
		}
	}
	mux.HandleFunc("GET /api/v3/repos/acme/site/installation", func(w http.ResponseWriter, r *http.Request) {
		asApp(r)
		_, err := io.WriteString(w, `{"id": 7}`)
		assert.NoError(t, err)
	})
	mux.HandleFunc("POST /api/v3/app/installations/7/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		asApp(r)
		var asked struct{ Repositories []string }
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&asked))
		assert.Equal(t, []string{"site"}, asked.Repositories, "a token for one repository alone")
		issued++
		_, err := fmt.Fprintf(w, `{"token": "t%d", "expires_at": %q}`, issued, time.Now().Add(lifetime).Format(time.RFC3339))
		assert.NoError(t, err)
	})
	mux.HandleFunc("GET /api/v3/repos/acme/site/commits/abc/check-runs", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer t1", r.Header.Get("Authorization"))
		_, err := io.WriteString(w, `{"check_runs": [{"status": "completed", "conclusion": "success"}]}`)
		assert.NoError(t, err)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message": "Not Found"}`, http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := NewApp(42, encoded, srv.URL+"/")
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/acme/site.git", app.RepoURL("acme/site"))

	env, err := app.GitEnv(t.Context(), "acme/site")
	require.NoError(t, err)
	assert.Contains(t, env, "GIT_CONFIG_VALUE_0=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:t1")))
	assert.Contains(t, env, "GIT_CONFIG_KEY_0=http."+srv.URL+"/.extraheader")

	checks, err := app.Checks(t.Context(), "acme/site", "abc")
	require.NoError(t, err)
	assert.Equal(t, Checks{State: Passed}, checks)
	assert.Equal(t, 1, issued, "the token is used until near its end")

	_, err = app.GitEnv(t.Context(), "acme/other")
	require.ErrorContains(t, err, "Not Found")

	lifetime = time.Minute
	app.tokens = map[string]token{}
	for range 2 {
		_, err = app.GitEnv(t.Context(), "acme/site")
		require.NoError(t, err)
	}
	assert.Equal(t, 3, issued, "one about to end is not used")
}

func TestSummarize(t *testing.T) {
	const done = "completed"
	tests := map[string]struct {
		runs []checkRun
		want Checks
	}{
		"none yet":           {nil, Checks{State: Running}},
		"one still running":  {[]checkRun{{done, "success", ""}, {"in_progress", "", ""}}, Checks{State: Running}},
		"all passed":         {[]checkRun{{done, "success", ""}, {done, "skipped", ""}}, Checks{State: Passed}},
		"a failure is final": {[]checkRun{{"queued", "", ""}, {done, "failure", "u"}}, Checks{State: Failed, URL: "u"}},
		"stopped":            {[]checkRun{{done, "cancelled", "u"}, {done, "success", ""}}, Checks{State: Stopped, URL: "u"}},
		"timed out":          {[]checkRun{{done, "cancelled", "a"}, {done, "timed_out", "u"}}, Checks{State: Failed, URL: "u"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, summarize(tt.runs))
		})
	}
}
