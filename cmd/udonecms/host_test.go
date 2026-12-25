package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hostedConfig = `
collections:
  - name: news
    folder: news
    summary: "{{title}}"
    create: true
    fields:
      - { name: title, widget: string }
      - { name: body, widget: markdown }
`

// log is what a program has written so far.
type log struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// browser is a person at the editor.
type browser struct {
	tb     testing.TB
	client *http.Client
	origin string
}

func (b *browser) do(method, path, body string) (int, string) {
	b.tb.Helper()
	req, err := http.NewRequestWithContext(b.tb.Context(), method, b.origin+path, strings.NewReader(body))
	require.NoError(b.tb, err)
	req.Header.Set("X-Requested-With", "udone-cms")
	res, err := b.client.Do(req)
	require.NoError(b.tb, err)
	content, err := io.ReadAll(res.Body)
	require.NoError(b.tb, err)
	require.NoError(b.tb, res.Body.Close())
	return res.StatusCode, string(content)
}

func TestRunHost(t *testing.T) {
	github := testGitHub(t)
	for _, repo := range []string{"acme/site", "acme/blog"} {
		github.addRepo(t, repo, map[string]string{
			"admin/config.yml": hostedConfig,
			"news/first.md":    "---\ntitle: First at " + repo + "\n---\n\nText\n",
		})
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := free.Addr().String()
	require.NoError(t, free.Close())
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.pem"), github.key, 0o600))
	config := filepath.Join(dir, "udonecms.yml")
	require.NoError(t, os.WriteFile(config, fmt.Appendf(nil, `
origin: http://%s
github: { app_id: 1, key: app.pem, url: %q }
sites:
  - { id: site, name: Acme, repo: acme/site, writers: [Ann@example.com] }
  - { id: blog, repo: acme/blog, writers: [bob@example.com] }
`, addr, github.URL), 0o600))

	ctx, stop := context.WithCancel(t.Context())
	var output log
	ended := make(chan error, 1)
	go func() {
		ended <- run(ctx, []string{"host", "-config", config, "-data", filepath.Join(dir, "data"), "-addr", addr}, &output, &output)
	}()
	t.Cleanup(func() {
		stop()
		assert.NoError(t, <-ended)
	})
	require.Eventually(t, func() bool { return strings.Contains(output.String(), "hosts 2 site(s)") }, 20*time.Second, 20*time.Millisecond, "%s", &output)

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	ann := &browser{t, &http.Client{Jar: jar}, "http://" + addr}

	status, _ := ann.do(http.MethodGet, "/s/site/api/schema", "")
	assert.Equal(t, http.StatusUnauthorized, status, "before signing in")
	status, page := ann.do(http.MethodGet, "/", "")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, page, "login-view")

	status, _ = ann.do(http.MethodPost, "/api/auth/magic-link", `{"email": "ann@example.com"}`)
	require.Equal(t, http.StatusOK, status)
	link := regexp.MustCompile(`/api/auth/verify\?token=[\w%-]+`).FindString(output.String())
	require.NotEmpty(t, link, "%s", &output)
	status, page = ann.do(http.MethodGet, link, "")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, page, "app-shell", "the only site she writes is open")

	status, found := ann.do(http.MethodGet, "/s/site/api/collections/news/entries", "")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, found, "First at acme/site")
	status, _ = ann.do(http.MethodGet, "/s/blog/api/collections/news/entries", "")
	assert.Equal(t, http.StatusForbidden, status, "Bob's site")

	status, saved := ann.do(http.MethodPost, "/s/site/api/collections/news/entries",
		`{"slug": "second", "locales": {"default": {"title": "Second", "body": "Text"}}}`)
	require.Equal(t, http.StatusCreated, status, saved)
	var result struct{ Commit string }
	require.NoError(t, json.Unmarshal([]byte(saved), &result))
	assert.Contains(t, github.file(t, "acme/site", "news/second.md"), "title: Second")
	status, state := ann.do(http.MethodGet, "/s/site/api/publications/"+result.Commit, "")
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"state": "passed"}`, state)
	assert.NotContains(t, output.String(), "secret", "no token in the log")
}

func TestReadHostConfig(t *testing.T) {
	const head = "origin: https://cms.example.com\ngithub: { app_id: 1, key: k }\nsites:\n"
	const site = "  - { id: a, repo: acme/a, writers: [ann@example.com], live: https://live.example.com }\n"
	tests := map[string]struct{ content, wantErr string }{
		"complete":             {head + site, ""},
		"unknown key":          {head + site + "writer: x\n", "field writer not found"},
		"no site":              {head, "there is none"},
		"no writer":            {head + "  - { id: a, repo: acme/a }\n", "writers"},
		"an ID used twice":     {head + site + "  - { id: a, repo: acme/b, writers: [x@example.com] }\n", "of one site"},
		"an ID with a slash":   {head + "  - { id: a/b, repo: acme/a, writers: [x@example.com] }\n", "lowercase"},
		"not a repository":     {head + "  - { id: a, repo: ../a, writers: [x@example.com] }\n", "owner/name"},
		"live at the editor's": {head + "  - { id: a, repo: acme/a, writers: [x@example.com], live: https://cms.example.com }\n", "of its own"},
		"origin with a path":   {strings.Replace(head, ".com\n", ".com/cms\n", 1) + site, "origin"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := readHostConfig([]byte(tt.content))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "main", cfg.Sites[0].Branch)
			assert.True(t, cfg.Sites[0].allows("ann@example.com"))
			assert.False(t, cfg.Sites[0].allows("bob@example.com"))
		})
	}
}
