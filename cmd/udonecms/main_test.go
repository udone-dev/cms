package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/schema"
)

// TestMain runs the command itself when TestMain_ExitCode starts this binary again.
func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

const runMainEnv = "UDONECMS_TEST_RUN_MAIN"

func TestMain_ExitCode(t *testing.T) {
	tests := map[string]struct {
		args       []string
		wantCode   int
		wantStderr string
	}{
		"success":                 {args: []string{"version"}},
		"asking for serve's help": {args: []string{"serve", "-h"}, wantStderr: "-admin-email"},
		"asking for types' help":  {args: []string{"types", "-h"}, wantStderr: "-out"},
		"unknown command":         {args: []string{"edit"}, wantCode: 1, wantStderr: `udonecms: unknown command "edit"`},
		"unknown flag":            {args: []string{"serve", "-nope"}, wantCode: 1, wantStderr: "flag provided but not defined: -nope"},
		"site without a config":   {args: []string{"serve", "-root", t.TempDir()}, wantCode: 1, wantStderr: "udonecms: read config"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			exe, err := os.Executable()
			require.NoError(t, err)
			cmd := exec.CommandContext(ctx, exe, tt.args...)
			cmd.Env = append(os.Environ(), runMainEnv+"=1")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr

			err = cmd.Run()

			if tt.wantCode == 0 {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCode, cmd.ProcessState.ExitCode())
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}

func TestRun_ServeWithoutAuth(t *testing.T) {
	root := testSite(t, "", "")
	site := startServe(t, "-root", root)

	assert.Equal(t, false, site.getJSON(t, "/api/health")["auth"])
	assert.Equal(t, false, site.getJSON(t, "/api/auth/me")["authEnabled"])
	require.NoError(t, site.stop())
	assert.NoFileExists(t, filepath.Join(root, ".udone-cms.db"))
}

// TestRun_ServeAdminEmail signs in as the admin that -admin-email names, without -auth.
func TestRun_ServeAdminEmail(t *testing.T) {
	tests := map[string]struct {
		args       []string
		host       string
		wantSecure bool
	}{
		"on this machine":     {},
		"behind HTTPS origin": {args: []string{"-origin", "https://cms.example.com"}, host: "cms.example.com", wantSecure: true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			root := testSite(t, "", "")
			site := startServe(t, append([]string{"-root", root, "-admin-email", "admin@example.com"}, tt.args...)...)
			site.host = tt.host

			res := site.do(t, http.MethodGet, "/api/schema", "")
			assert.Equal(t, http.StatusUnauthorized, res.StatusCode)

			res = site.do(t, http.MethodPost, "/api/auth/magic-link", `{"email":"admin@example.com"}`)
			require.Equal(t, http.StatusOK, res.StatusCode)
			token := regexp.MustCompile(`token=([\w-]+)`).FindStringSubmatch(site.stderr.String())
			require.NotNil(t, token, "no link in the log")

			res = site.do(t, http.MethodGet, "/api/auth/verify?token="+token[1], "")
			require.Len(t, res.Cookies(), 1)
			assert.Equal(t, tt.wantSecure, res.Cookies()[0].Secure)

			require.NoError(t, site.stop())
			assert.FileExists(t, filepath.Join(root, ".udone-cms.db"))
		})
	}
}

func TestRun_ServeBuild(t *testing.T) {
	const (
		ownBuild      = "build:\n  command: make site\n  output: public\n"
		udoneManifest = `{"udone":{}}`
	)
	tests := map[string]struct {
		config      string
		manifest    string
		args        []string
		wantBuild   string // the command in the startup banner, or empty for none
		wantPreview bool
	}{
		"no build":                      {},
		"config":                        {config: ownBuild, wantBuild: "make site", wantPreview: true},
		"-build wins over config":       {config: ownBuild, args: []string{"-build", "make all"}, wantBuild: "make all", wantPreview: true},
		"empty -build turns it off":     {config: ownBuild, args: []string{"-build", ""}, wantPreview: true},
		"empty -dist has no preview":    {config: ownBuild, args: []string{"-dist", ""}, wantBuild: "make site"},
		"udone site":                    {manifest: udoneManifest, wantBuild: "udone build", wantPreview: true},
		"udone site with its own build": {config: ownBuild, manifest: udoneManifest, wantBuild: "make site", wantPreview: true},
		"-build \"\" on a udone site":   {manifest: udoneManifest, args: []string{"-build", ""}, wantPreview: true},
		"another tool's package.json":   {manifest: "{\n// a comment\n}"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			site := startServe(t, append([]string{"-root", testSite(t, tt.config, tt.manifest)}, tt.args...)...)

			health := site.getJSON(t, "/api/health")
			require.NoError(t, site.stop())

			assert.Equal(t, tt.wantPreview, health["preview"])
			assert.Equal(t, tt.wantBuild != "", health["draftPreview"])
			if tt.wantBuild == "" {
				assert.NotContains(t, site.stdout.String(), "build:")
			} else {
				assert.Contains(t, site.stdout.String(), "build:  "+tt.wantBuild+"\n")
			}
		})
	}
}

// TestRun_ServeUnreadableManifest says why the defaults of udone are not used.
func TestRun_ServeUnreadableManifest(t *testing.T) {
	site := startServe(t, "-root", testSite(t, "", "{\n// for another tool\n}"))

	require.NoError(t, site.stop())
	assert.Contains(t, site.stderr.String(), "not taken as a site built with udone")
}

func TestRun_ServePreview(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			root := testSite(t, "build:\n  output: public\n", "")
			writeFile(t, filepath.Join(root, "public", "index.html"), "built page")
			site := startServe(t, "-root", root, "-addr", freeAddr(t, host))

			previewURL, _ := site.getJSON(t, "/api/health")["previewUrl"].(string)
			res, err := testClient.Get(previewURL)
			require.NoError(t, err)
			body, err := io.ReadAll(res.Body)
			require.NoError(t, errors.Join(err, res.Body.Close()))
			assert.Equal(t, "built page", string(body))
		})
	}
}

// TestRun_ServeDraftPreviewAuth keeps drafts to those who are signed in.
func TestRun_ServeDraftPreviewAuth(t *testing.T) {
	root := testSite(t, "build:\n  command: make site\n", "")
	site := startServe(t, "-root", root, "-auth")

	draftURL, _ := site.getJSON(t, "/api/health")["draftPreviewUrl"].(string)
	res, err := testClient.Get(draftURL)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	assert.Equal(t, http.StatusUnauthorized, res.StatusCode)
}

// TestRun_ServeSiteIDWithSlashes keeps the draft directory, which a preview
// deletes first, inside the temporary one.
func TestRun_ServeSiteIDWithSlashes(t *testing.T) {
	root := testSite(t, "build:\n  command: make site\n", "")
	site := startServe(t, "-root", root, "-site-id", "a/../../outside")

	assert.Equal(t, "a/../../outside", site.getJSON(t, "/api/health")["siteId"])
	require.NoError(t, site.stop())
	assert.NoDirExists(t, filepath.Join(filepath.Dir(os.TempDir()), "outside"))
}

// TestRun_ServeShutdown stops while a request is being read, which still gets
// its answer.
func TestRun_ServeShutdown(t *testing.T) {
	root := testSite(t, "", "")
	site := startServe(t, "-root", root)

	// The body is asked for once the handler reads it, so a write that returns
	// means that the request is in progress.
	transport := &http.Transport{ExpectContinueTimeout: time.Minute}
	defer transport.CloseIdleConnections()
	body, bodyWriter := io.Pipe()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, site.url+"/api/collections/news/entries", body)
	require.NoError(t, err)
	req.Header.Set("X-Requested-With", "udone-cms")
	req.Header.Set("Expect", "100-continue")
	type result struct {
		status int
		err    error
	}
	answered := make(chan result, 1)
	go func() {
		res, err := transport.RoundTrip(req)
		if err != nil {
			answered <- result{err: errors.Join(err, body.CloseWithError(err))}
			return
		}
		answered <- result{status: res.StatusCode, err: res.Body.Close()}
	}()
	_, err = io.WriteString(bodyWriter, `{"slug":"hello",`)
	require.NoError(t, err)

	site.cancel()
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", strings.TrimPrefix(site.url, "http://"), 200*time.Millisecond)
		return err != nil || conn.Close() != nil
	}, 3*time.Second, 10*time.Millisecond, "still takes connections")
	_, err = io.WriteString(bodyWriter, `"locales":{"default":{"title":"Hello"}}}`)
	require.NoError(t, errors.Join(err, bodyWriter.Close()))

	got := <-answered
	require.NoError(t, got.err)
	assert.Equal(t, http.StatusCreated, got.status)
	require.NoError(t, site.stop())
	assert.FileExists(t, filepath.Join(root, "news", "hello.md"))
}

// TestRun_ServeShutdownUnusedConnection stops while a connection is open that
// has sent nothing, as browsers open them ahead of need.
func TestRun_ServeShutdownUnusedConnection(t *testing.T) {
	if testing.Short() {
		t.Skip("net/http takes over 5 seconds to give up the connection")
	}
	site := startServe(t, "-root", testSite(t, "", ""))
	conn, err := net.Dial("tcp", strings.TrimPrefix(site.url, "http://"))
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()
	// The connection is accepted before the one of this later request.
	site.getJSON(t, "/api/health")

	assert.NoError(t, site.stop())
}

func TestRun_ServeAddressInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { assert.NoError(t, ln.Close()) }()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	root := testSite(t, "build:\n  output: public\n", "")

	var stdout, stderr bytes.Buffer
	err = run(ctx, []string{"serve", "-root", root, "-addr", ln.Addr().String()}, &stdout, &stderr)

	var opErr *net.OpError
	require.ErrorAs(t, err, &opErr)
	assert.Equal(t, "listen", opErr.Op)
	assert.Empty(t, stdout.String(), "says that it is listening")
}

func TestRun_ServeBannerNotWritten(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	reader, stdout := io.Pipe()
	require.NoError(t, reader.Close())

	err := run(ctx, []string{"serve", "-root", testSite(t, "", ""), "-addr", freeAddr(t, "127.0.0.1")}, stdout, io.Discard)

	assert.ErrorIs(t, err, io.ErrClosedPipe)
}

func TestRun_BadArguments(t *testing.T) {
	tests := map[string]struct {
		config  string
		args    []string
		wantErr string
	}{
		"serve: no config":            {args: []string{"serve", "-config", "none.yml"}, wantErr: "read config"},
		"serve: config is no YAML":    {config: "\t", args: []string{"serve"}, wantErr: "parse config"},
		"serve: origin is no web URL": {args: []string{"serve", "-origin", "ftp://example.com"}, wantErr: `invalid origin "ftp://example.com"`},
		"serve: admin is no email":    {args: []string{"serve", "-admin-email", "admin"}, wantErr: "seed admin user"},
		"serve: SMTP without a From":  {args: []string{"serve", "-auth", "-smtp-host", "mail.example.com"}, wantErr: "smtp from address"},
		"serve: not a flag":           {args: []string{"serve", "site", "-auth"}, wantErr: `unexpected argument "site"`},
		"serve: value of a switch":    {args: []string{"serve", "-auth", "true"}, wantErr: `unexpected argument "true"`},
		"types: not a flag":           {args: []string{"types", "site"}, wantErr: `unexpected argument "site"`},
		"types: unknown flag":         {args: []string{"types", "-nope"}, wantErr: "-nope"},
		"types: no config":            {args: []string{"types", "-config", "none.yml"}, wantErr: "read config"},
		"types: config is no YAML":    {config: "\t", args: []string{"types"}, wantErr: "parse config"},
		"types: no such directory":    {args: []string{"types", "-out", filepath.Join(t.TempDir(), "none", "cms.d.ts")}, wantErr: "write"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			args := append(tt.args, "-root", testSite(t, tt.config, ""))
			if args[0] == "serve" {
				args = append(args, "-addr", freeAddr(t, "127.0.0.1"))
			}

			var stdout bytes.Buffer
			err := run(ctx, args, &stdout, io.Discard)

			assert.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, stdout.String())
		})
	}
}

func TestRun_Types(t *testing.T) {
	root := testSite(t, "", "")
	out := filepath.Join(t.TempDir(), "cms.d.ts")

	var printed, silent bytes.Buffer
	require.NoError(t, run(t.Context(), []string{"types", "-root", root}, &printed, io.Discard))
	require.NoError(t, run(t.Context(), []string{"types", "-root", root, "-out", out}, &silent, io.Discard))

	assert.Contains(t, printed.String(), "export interface NewsEntry {\n  readonly title: string;\n")
	assert.Empty(t, silent.String())
	written, err := os.ReadFile(out)
	require.NoError(t, err)
	assert.Equal(t, printed.String(), string(written))
}

func TestBuiltWithUdone(t *testing.T) {
	tests := map[string]struct {
		manifest string
		want     bool
		wantErr  bool
	}{
		"udone's settings": {manifest: `{"udone":{"plugins":["solid"]}}`, want: true},
		"another tool's":   {manifest: `{"scripts":{"build":"astro build"}}`},
		"no package.json":  {},
		"not JSON":         {manifest: `{`, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := builtWithUdone(testSite(t, "", tt.manifest))

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// testSite is a site with a "news" collection. config goes before it in
// admin/config.yml, and manifest is its package.json, if any.
func testSite(tb testing.TB, config, manifest string) string {
	tb.Helper()
	root := tb.TempDir()
	const news = "collections:\n  - name: news\n    folder: news\n    create: true\n    fields:\n      - { name: title, widget: string }\n"
	writeFile(tb, filepath.Join(root, "admin", "config.yml"), config+news)
	if manifest != "" {
		writeFile(tb, filepath.Join(root, "package.json"), manifest)
	}
	return root
}

func writeFile(tb testing.TB, name, content string) {
	tb.Helper()
	require.NoError(tb, os.MkdirAll(filepath.Dir(name), 0o755))
	require.NoError(tb, os.WriteFile(name, []byte(content), 0o644))
}

// freeAddr is an address at host that nothing listens on.
func freeAddr(tb testing.TB, host string) string {
	tb.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil && host == "::1" {
		tb.Skip("no IPv6 on this machine")
	}
	require.NoError(tb, err)
	require.NoError(tb, ln.Close())
	return ln.Addr().String()
}

// testClient keeps no connections: one that it opened and did not need would
// delay the shutdown of the server.
var testClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

// servedSite is "udonecms serve" running in this process.
type servedSite struct {
	url    string
	host   string       // the Host header to send, if not that of url
	stdout bytes.Buffer // to be read after stop
	stderr lockedBuffer
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// startServe runs "udonecms serve" with args until the test ends, with its own
// temporary directory, and waits for it to answer.
func startServe(tb testing.TB, args ...string) *servedSite {
	tb.Helper()
	tmp := filepath.Join(tb.TempDir(), "tmp")
	require.NoError(tb, os.Mkdir(tmp, 0o755))
	tb.Setenv("TMPDIR", tmp)
	tb.Setenv("TMP", tmp) // on Windows

	addr := freeAddr(tb, "127.0.0.1")
	if i := slices.Index(args, "-addr"); i >= 0 {
		addr = args[i+1]
	}
	ctx, cancel := context.WithCancel(context.Background())
	site := &servedSite{url: "http://" + addr, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(site.done)
		site.err = run(ctx, slices.Concat([]string{"serve", "-addr", addr}, args), &site.stdout, &site.stderr)
	}()
	tb.Cleanup(func() { assert.NoError(tb, site.stop()) })

	require.Eventually(tb, func() bool {
		select {
		case <-site.done:
			return true
		default:
		}
		res, err := testClient.Get(site.url + "/api/health")
		return err == nil && res.Body.Close() == nil
	}, 10*time.Second, 10*time.Millisecond, "no answer at %s", addr)
	return site
}

// stop is what an interrupt does. It returns the error of run.
func (s *servedSite) stop() error {
	s.cancel()
	<-s.done
	return s.err
}

// do sends a request as the editor would, and reads no body and follows no redirect.
func (s *servedSite) do(tb testing.TB, method, path, body string) *http.Response {
	tb.Helper()
	req, err := http.NewRequestWithContext(tb.Context(), method, s.url+path, strings.NewReader(body))
	require.NoError(tb, err)
	req.Host = s.host
	req.Header.Set("X-Requested-With", "udone-cms")
	res, err := testClient.Transport.RoundTrip(req)
	require.NoError(tb, err)
	require.NoError(tb, res.Body.Close())
	return res
}

func (s *servedSite) getJSON(tb testing.TB, path string) map[string]any {
	tb.Helper()
	res, err := testClient.Get(s.url + path)
	require.NoError(tb, err)
	var got map[string]any
	err = json.NewDecoder(res.Body).Decode(&got)
	require.NoError(tb, errors.Join(err, res.Body.Close()))
	return got
}

// lockedBuffer can be read while the server logs to it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRun_Commands(t *testing.T) {
	tests := map[string]struct {
		args       []string
		wantStdout string
		wantErr    string
	}{
		"no command prints the usage": {args: nil, wantStdout: "Usage: udonecms <command>"},
		"help prints the usage":       {args: []string{"help"}, wantStdout: "Usage: udonecms <command>"},
		"flags without a command":     {args: []string{"-root", "."}, wantErr: `unknown command "-root"`},
		"unknown command":             {args: []string{"edit"}, wantErr: `unknown command "edit"`},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			var stdout, stderr bytes.Buffer
			err := run(ctx, tt.args, &stdout, &stderr)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, stdout.String(), tt.wantStdout)
		})
	}
}

func TestBuildSettings(t *testing.T) {
	config := schema.Build{Command: "udone build", Output: "dist"}
	tests := map[string]struct {
		args []string
		want schema.Build
	}{
		"the config applies without flags":  {args: nil, want: config},
		"flags win":                         {args: []string{"-build", "make", "-dist", "out"}, want: schema.Build{Command: "make", Output: "out"}},
		"one flag keeps the other":          {args: []string{"-build", "make"}, want: schema.Build{Command: "make", Output: "dist"}},
		"an empty flag turns the build off": {args: []string{"-build", ""}, want: schema.Build{Output: "dist"}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			fs.String("build", "", "")
			fs.String("dist", "", "")
			require.NoError(t, fs.Parse(tt.args))

			assert.Equal(t, tt.want, buildSettings(fs, config))
		})
	}
}

func TestFormatVersion(t *testing.T) {
	tests := map[string]struct {
		ver       string
		buildDate string
		want      string
	}{
		"dev without date": {ver: "dev", buildDate: "", want: "udonecms dev"},
		"release with date": {
			ver:       "0.1.0",
			buildDate: "2026-12-23",
			want:      "udonecms 0.1.0 (2026-12-23)",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, formatVersion(tt.ver, tt.buildDate))
		})
	}
}

func TestInstalledVersion(t *testing.T) {
	tests := map[string]struct {
		linked string
		info   *debug.BuildInfo
		want   string
	}{
		"release build keeps its linked version": {linked: "0.1.1", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.1.0"}}, want: "0.1.1"},
		"go install uses the module version":     {linked: "dev", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.1.1"}}, want: "0.1.1"},
		"local build without a version":          {linked: "dev", info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, want: "dev"},
		"empty module version":                   {linked: "dev", info: &debug.BuildInfo{}, want: "dev"},
		"no build info":                          {linked: "dev", info: nil, want: "dev"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, installedVersion(tt.linked, tt.info))
		})
	}
}

func TestRun_Version(t *testing.T) {
	tests := map[string]struct {
		arg string
	}{
		"subcommand":  {arg: "version"},
		"single dash": {arg: "-version"},
		"double dash": {arg: "--version"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			var stdout, stderr bytes.Buffer
			err := run(ctx, []string{tt.arg}, &stdout, &stderr)
			require.NoError(t, err)
			assert.Regexp(t, `^udonecms \S+\n$`, stdout.String())
		})
	}
}

func TestDefaultOriginURL(t *testing.T) {
	tests := map[string]struct {
		addr string
		want string
	}{
		"explicit loopback": {addr: "127.0.0.1:4199", want: "http://127.0.0.1:4199"},
		"empty wildcard":    {addr: ":4199", want: "http://127.0.0.1:4199"},
		"ipv4 wildcard":     {addr: "0.0.0.0:4199", want: "http://127.0.0.1:4199"},
		"ipv6 wildcard":     {addr: "[::]:4199", want: "http://127.0.0.1:4199"},
		"ipv6 loopback":     {addr: "[::1]:4199", want: "http://[::1]:4199"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, defaultOriginURL(tt.addr))
		})
	}
}
