package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/live"
	"github.com/udone-dev/cms/internal/schema"
)

func TestRun_NoAuthDisablesAuth(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "admin"), 0o755))
	cfg := `collections:
  - name: company
    folder: src/content/company
    fields:
      - { name: title, widget: string }
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "admin", "config.yml"), []byte(cfg), 0o644))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(ctx, []string{
			"serve",
			"-root", dir,
			"-config", "admin/config.yml",
			"-db", "",
			"-addr", addr,
		}, &stdout, &stderr)
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	var healthResp *http.Response
	require.Eventually(t, func() bool {
		resp, getErr := client.Get("http://" + addr + "/api/health")
		if getErr != nil {
			return false
		}
		healthResp = resp
		return true
	}, 2*time.Second, 25*time.Millisecond, "server did not start on %s", addr)
	defer func() { assert.NoError(t, healthResp.Body.Close()) }()

	var health map[string]any
	require.NoError(t, json.NewDecoder(healthResp.Body).Decode(&health))
	assert.Equal(t, false, health["auth"])

	meResp, err := client.Get("http://" + addr + "/api/auth/me")
	require.NoError(t, err)
	defer func() { assert.NoError(t, meResp.Body.Close()) }()

	var me map[string]any
	require.NoError(t, json.NewDecoder(meResp.Body).Decode(&me))
	assert.Equal(t, false, me["authEnabled"])

	cancel()
	require.NoError(t, <-errCh)
}

// TestRun_WithoutLivePage serves sites whose live page cannot be had: the
// editor works all the same.
func TestRun_WithoutLivePage(t *testing.T) {
	tests := map[string]struct {
		manifest string
		warning  string
	}{
		"the site cannot be copied":  {manifest: `{"udone":{}}`, warning: "the live page is off"},
		"package.json has a comment": {manifest: "{\n// for another tool\n}", warning: "not taken as a site built with udone"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			root := testSite(t, tt.manifest)
			// Nothing can be made below a file.
			file := filepath.Join(root, "package.json")
			for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(name, file)
			}
			addr := freeAddr(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var stdout, stderr bytes.Buffer
			done := make(chan error, 1)
			go func() { done <- run(ctx, []string{"serve", "-root", root, "-db", "", "-addr", addr}, &stdout, &stderr) }()

			require.Eventually(t, func() bool {
				res, err := http.Get("http://" + addr + "/api/health")
				return err == nil && res.Body.Close() == nil
			}, 5*time.Second, 25*time.Millisecond)

			cancel()
			require.NoError(t, <-done)
			assert.Contains(t, stderr.String(), tt.warning)
		})
	}
}

// TestRun_AddressTaken starts an editor where another one is, whose copy of the
// site must stay.
func TestRun_AddressTaken(t *testing.T) {
	root := testSite(t, `{"udone":{}}`)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { assert.NoError(t, ln.Close()) }()
	addr := ln.Addr().String()
	dir := live.Dir(root, addr)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	defer func() { assert.NoError(t, os.RemoveAll(dir)) }()

	err = run(t.Context(), []string{"serve", "-root", root, "-db", "", "-addr", addr}, io.Discard, io.Discard)

	require.Error(t, err)
	assert.DirExists(t, dir)
}

// testSite is a site with the package.json manifest.
func testSite(t *testing.T, manifest string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "admin"), 0o755))
	const config = "collections:\n  - name: news\n    folder: news\n    fields:\n      - { name: title, widget: string }\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "admin", "config.yml"), []byte(config), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "package.json"), []byte(manifest), 0o644))
	return root
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())
	return ln.Addr().String()
}

func TestRun_Types(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "admin"), 0o755))
	cfg := `collections:
  - name: posts
    folder: content/posts
    fields:
      - { name: title, widget: string }
      - { name: date, widget: datetime, time_format: false }
      - { name: summary, widget: text, required: false }
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "admin", "config.yml"), []byte(cfg), 0o644))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	err := run(ctx, []string{
		"types",
		"-root", dir,
		"-config", "admin/config.yml",
	}, &stdout, &stderr)
	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "export interface PostsEntry {")
	assert.Contains(t, stdout.String(), "readonly title: string;")
	assert.Contains(t, stdout.String(), "readonly summary?: string;")
	assert.Contains(t, stdout.String(), "export interface Collections {")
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
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
			command := fs.String("build", "", "")
			output := fs.String("dist", "", "")
			require.NoError(t, fs.Parse(tt.args))

			assert.Equal(t, tt.want, buildSettings(fs, schema.Build{Command: *command, Output: *output}, config))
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
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, defaultOriginURL(tt.addr))
		})
	}
}
