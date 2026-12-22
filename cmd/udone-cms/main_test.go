package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
	for range 40 {
		resp, getErr := client.Get("http://" + addr + "/api/health")
		if getErr == nil {
			healthResp = resp
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.NotNil(t, healthResp, "server did not start on %s", addr)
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

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{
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
