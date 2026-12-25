package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGitHub is a GitHub Enterprise Server with repositories that only a token
// of the app opens. Every commit's checks have passed.
type fakeGitHub struct {
	*httptest.Server
	key   []byte // of the app, in PEM
	repos string // directory with owner/name.git
}

func testGitHub(tb testing.TB) *fakeGitHub {
	tb.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(tb, err)
	execPath, err := exec.Command("git", "--exec-path").Output()
	require.NoError(tb, err)
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	g := &fakeGitHub{
		key:   pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
		repos: tb.TempDir(),
	}
	mux := http.NewServeMux()
	answer := func(pattern, body string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
			_, err := io.WriteString(w, body)
			assert.NoError(tb, err)
		})
	}
	answer("GET /api/v3/repos/{owner}/{name}/installation", `{"id": 1}`)
	answer("POST /api/v3/app/installations/1/access_tokens",
		fmt.Sprintf(`{"token": "secret", "expires_at": %q}`, time.Now().Add(time.Hour).Format(time.RFC3339)))
	answer("GET /api/v3/repos/{owner}/{name}/commits/{sha}/check-runs", `{"check_runs": [{"status": "completed", "conclusion": "success"}]}`)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:secret")) {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		(&cgi.Handler{
			Path: backend,
			Env:  []string{"GIT_PROJECT_ROOT=" + g.repos, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=app"},
		}).ServeHTTP(w, r)
	})
	g.Server = httptest.NewServer(mux)
	tb.Cleanup(g.Close)
	return g
}

// addRepo makes a repository of the files.
func (g *fakeGitHub) addRepo(tb testing.TB, repo string, files map[string]string) {
	tb.Helper()
	work := tb.TempDir()
	for name, content := range files {
		file := filepath.Join(work, name)
		require.NoError(tb, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(tb, os.WriteFile(file, []byte(content), 0o644))
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"add", "-A"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "seed"},
		{"clone", "--bare", ".", filepath.Join(g.repos, repo+".git")},
	} {
		g.git(tb, work, args...)
	}
}

// file is a file as the repository's main branch has it.
func (g *fakeGitHub) file(tb testing.TB, repo, name string) string {
	tb.Helper()
	return g.git(tb, filepath.Join(g.repos, repo+".git"), "show", "main:"+name)
}

func (g *fakeGitHub) git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(tb, err, "git %v: %s", args, string(out))
	return string(out)
}
