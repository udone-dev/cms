package store

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalGitStore_PreviewDraft_Isolated(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	root := t.TempDir()
	previewDir := filepath.Join(t.TempDir(), "draft-dist")

	jaDir := filepath.Join(root, "src/content/company/ja")
	require.NoError(t, os.MkdirAll(jaDir, 0o755))
	liveFile := filepath.Join(jaDir, "index.md")
	require.NoError(t, os.WriteFile(liveFile, []byte("---\ntitle: LIVE\n---\n\nLive body.\n"), 0o644))

	buildCmd := `mkdir -p dist && cp src/content/company/ja/index.md dist/index.html`
	if runtime.GOOS == "windows" {
		buildCmd = `New-Item -ItemType Directory -Force dist | Out-Null; Copy-Item src/content/company/ja/index.md dist/index.html`
	}
	s, err := NewLocalGitStore(Options{
		RootDir:         root,
		Schema:          testSchema(),
		BuildCmd:        buildCmd,
		DraftPreviewDir: previewDir,
		DistRelDir:      "dist",
	})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	build, err := s.PreviewDraft(ctx, "company", "index", map[string]map[string]any{
		"ja": {"title": "DRAFT_ONLY", "body": "Draft body."},
	})
	require.NoError(t, err)
	assert.True(t, build.Ran)
	assert.True(t, build.OK, build.Output)

	// Draft preview contains DRAFT_ONLY while live file remains untouched.
	previewBytes, err := os.ReadFile(filepath.Join(previewDir, "index.html"))
	require.NoError(t, err)
	assert.Contains(t, string(previewBytes), "DRAFT_ONLY")

	liveBytes, err := os.ReadFile(liveFile)
	require.NoError(t, err)
	assert.Contains(t, string(liveBytes), "LIVE")
	assert.NotContains(t, string(liveBytes), "DRAFT_ONLY")

	_, err = s.PreviewDraft(ctx, "company", "index", map[string]map[string]any{
		"../../../../outside": {"title": "OUT", "body": "Out."},
	})
	require.ErrorContains(t, err, "unsupported locale")
}
