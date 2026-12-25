package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/store"
)

func TestLiveCopy_Write(t *testing.T) {
	sch, err := schema.ParseDecapConfig([]byte(`
media_folder: uploads
collections:
  - name: news
    folder: news
    create: true
    fields:
      - { name: title, widget: string }
      - { name: body, widget: markdown }
`))
	require.NoError(t, err)
	root, dir := t.TempDir(), filepath.Join(t.TempDir(), "copy")
	write := func(name, content string) {
		t.Helper()
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
	}
	read := func(dir, name string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		return string(content)
	}
	const saved = "---\ntitle: Saved\n---\n\nSaved\n"
	write("news/a.md", saved)
	s, err := store.NewLocalGitStore(store.Options{RootDir: root, Schema: sch})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "left"), 0o755))
	live, err := s.NewLiveCopy(dir)
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(dir, "left"), "the copy of the run before is replaced")
	entry := func(title string) map[string]map[string]any {
		return map[string]map[string]any{"default": {"title": title, "body": "Text"}}
	}

	require.NoError(t, live.Write("", "news", "a", entry("Typed")))
	assert.Contains(t, read(dir, "news/a.md"), "title: Typed")
	assert.Equal(t, saved, read(root, "news/a.md"), "the site's own file stays")

	require.NoError(t, live.Write("", "news", "new-1", entry("New")))
	assert.Equal(t, saved, read(dir, "news/a.md"), "another entry is open: the one before is as saved")

	require.NoError(t, live.Write("", "news", "new-2", entry("New")))
	assert.NoFileExists(t, filepath.Join(dir, "news", "new-1.md"), "a new entry renamed")

	require.ErrorIs(t, live.Write("", "news", "../a", entry("Out")), store.ErrInvalidSlug)
	require.ErrorContains(t, live.Write("", "news", "a", map[string]map[string]any{"../../out": {"title": "Out", "body": "Text"}}), "unsupported locale")
	require.Error(t, live.Write("", "news", "new-3", map[string]map[string]any{"default": {"body": "No title"}}))
	assert.NoFileExists(t, filepath.Join(dir, "news", "new-3.md"))

	for _, picture := range []string{"first", "in its place"} {
		_, err := s.SaveMedia(t.Context(), "new.png", []byte(picture))
		require.NoError(t, err)
		assert.Equal(t, picture, read(dir, "uploads/new.png"))
	}

	require.NoError(t, live.Close())
	_, err = s.SaveMedia(t.Context(), "new.png", []byte("after"))
	require.NoError(t, err)
	assert.NoDirExists(t, dir, "closed, the copy does not come back with an upload")
}
