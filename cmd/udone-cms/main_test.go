package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestFormatVersion(t *testing.T) {
	tests := map[string]struct {
		ver       string
		buildDate string
		want      string
	}{
		"dev without date": {ver: "dev", buildDate: "", want: "udone-cms dev"},
		"release with date": {
			ver:       "0.1.0",
			buildDate: "2026-12-23",
			want:      "udone-cms 0.1.0 (2026-12-23)",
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
			assert.Regexp(t, `^udone-cms \S+\n$`, stdout.String())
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
