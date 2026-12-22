package store

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/schema"
)

func testGitRepo(tb testing.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	cmds := [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test User"},
		{"config", "user.email", "test@example.com"},
	}
	for _, args := range cmds {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(tb, err, "git %v: %s", args, string(out))
	}
	return dir
}

func testSchema() *schema.Schema {
	return &schema.Schema{
		I18n: schema.I18n{
			Structure:     "multiple_folders",
			Locales:       []string{"ja", "en"},
			DefaultLocale: "ja",
		},
		MediaFolder:  "src/content/uploads",
		PublicFolder: "/uploads",
		Collections: []schema.Collection{
			{
				Name:    "company",
				Folder:  "src/content/company",
				I18n:    true,
				Create:  false,
				Delete:  false,
				Summary: "{{title}}",
				Fields: []schema.Field{
					{Name: "title", Widget: "string", Required: true},
					{Name: "body", Widget: "markdown", Required: false},
				},
			},
			{
				Name:   "posts",
				Folder: "src/content/posts",
				Create: true,
				Fields: []schema.Field{
					{Name: "title", Widget: "string", Required: true},
				},
			},
		},
	}
}

func TestLocalGitStore_LifecycleAndErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	s, err := NewLocalGitStore(Options{
		RootDir:    dir,
		Schema:     testSchema(),
		AutoCommit: true,
		BuildCmd:   "echo build-ok",
	})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	// Seed company ja/en entries.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "src/content/company/ja"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "src/content/company/en"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "src/content/company/ja/index.md"),
		[]byte("---\ntitle: 株式会社FOALK\n---\n\n本文\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "src/content/company/en/index.md"),
		[]byte("---\ntitle: FOALK, Inc.\n---\n\nBody\n"),
		0o644,
	))

	// ListEntries
	list, err := s.ListEntries(ctx, "company")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "index", list[0].Slug)
	assert.Equal(t, "株式会社FOALK", list[0].Summary)
	assert.Equal(t, []string{"ja", "en"}, list[0].Locales)

	// GetEntry
	entry, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)
	assert.Equal(t, "株式会社FOALK", entry.Locales["ja"]["title"])
	assert.Equal(t, "FOALK, Inc.", entry.Locales["en"]["title"])

	// SaveEntry commits and runs build hook.
	entry.Locales["ja"]["title"] = "株式会社FOALK（更新）"
	res, err := s.SaveEntry(ctx, "company", "index", entry.Locales, false)
	require.NoError(t, err)
	assert.NotEmpty(t, res.Commit)
	assert.True(t, res.Build.Ran)
	assert.True(t, res.Build.OK)
	assert.Contains(t, res.Build.Output, "build-ok")

	// Create rejected when collection disallows it.
	_, err = s.SaveEntry(ctx, "company", "other", map[string]map[string]any{"ja": {"title": "x"}}, true)
	assert.ErrorIs(t, err, ErrNotAllowed)

	// Invalid slug rejected.
	_, err = s.GetEntry(ctx, "company", "../secret")
	assert.ErrorIs(t, err, ErrInvalidSlug)

	// SaveMedia sanitizes filename and returns public URL.
	pubURL, err := s.SaveMedia(ctx, `..\..\my photo.png`, []byte("pngdata"))
	require.NoError(t, err)
	assert.Equal(t, "/uploads/my-photo.png", pubURL)
}
