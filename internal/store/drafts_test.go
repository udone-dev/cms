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

	"github.com/udone-dev/cms/internal/db"
)

func TestDraftStore_SaveDraft(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := db.Open(ctx, ":memory:")
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()

	ds := NewDraftStore(conn, "site-a")

	_, err = ds.GetDraft(ctx, "company", "index")
	assert.ErrorIs(t, err, ErrNotFound)

	saved, err := ds.SaveDraft(ctx, "company", "index", map[string]map[string]any{
		"ja": {"title": "Draft Title"},
	}, "daichi@foalk.co.jp")
	require.NoError(t, err)
	assert.Equal(t, "daichi@foalk.co.jp", saved.UpdatedBy)

	slugs, err := ds.ListDraftSlugs(ctx, "company")
	require.NoError(t, err)
	assert.True(t, slugs["index"])

	got, err := ds.GetDraft(ctx, "company", "index")
	require.NoError(t, err)
	assert.Equal(t, "Draft Title", got.Locales["ja"]["title"])

	require.NoError(t, ds.DeleteDraft(ctx, "company", "index"))
	_, err = ds.GetDraft(ctx, "company", "index")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestDraftStore_DeleteDraftLocales(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := db.Open(ctx, ":memory:")
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()

	ds := NewDraftStore(conn, "site-a")

	_, err = ds.SaveDraft(ctx, "posts", "launch", map[string]map[string]any{
		"ja": {"title": "公開"},
	}, "editor@foalk.co.jp")
	require.NoError(t, err)

	merged, err := ds.SaveDraft(ctx, "posts", "launch", map[string]map[string]any{
		"en": {"title": "Launch"},
	}, "editor@foalk.co.jp")
	require.NoError(t, err)
	assert.Equal(t, "公開", merged.Locales["ja"]["title"])
	assert.Equal(t, "Launch", merged.Locales["en"]["title"])

	require.NoError(t, ds.DeleteDraftLocales(ctx, "posts", "launch", []string{"ja"}))
	remaining, err := ds.GetDraft(ctx, "posts", "launch")
	require.NoError(t, err)
	assert.NotContains(t, remaining.Locales, "ja")
	assert.Equal(t, "Launch", remaining.Locales["en"]["title"])

	require.NoError(t, ds.DeleteDraftLocales(ctx, "posts", "launch", []string{"en"}))
	_, err = ds.GetDraft(ctx, "posts", "launch")
	assert.ErrorIs(t, err, ErrNotFound)
}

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
