package store

import (
	"context"
	"os"
	"os/exec"
	"path"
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

func seedCompanyEntry(tb testing.TB, dir string) {
	tb.Helper()
	require.NoError(tb, os.MkdirAll(filepath.Join(dir, "src/content/company/ja"), 0o755))
	require.NoError(tb, os.MkdirAll(filepath.Join(dir, "src/content/company/en"), 0o755))
	require.NoError(tb, os.WriteFile(
		filepath.Join(dir, "src/content/company/ja/index.md"),
		[]byte("---\ntitle: 株式会社FOALK\n---\n\n本文\n"),
		0o644,
	))
	require.NoError(tb, os.WriteFile(
		filepath.Join(dir, "src/content/company/en/index.md"),
		[]byte("---\ntitle: FOALK, Inc.\n---\n\nBody\n"),
		0o644,
	))
}

func TestLocalGitStore_ListEntries(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)

	s, err := NewLocalGitStore(Options{RootDir: dir, Schema: testSchema()})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	list, err := s.ListEntries(ctx, "company")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "index", list[0].Slug)
	assert.Equal(t, "株式会社FOALK", list[0].Summary)
	assert.Equal(t, []string{"ja", "en"}, list[0].Locales)
}

func TestLocalGitStore_GetEntry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)

	s, err := NewLocalGitStore(Options{RootDir: dir, Schema: testSchema()})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	tests := map[string]struct {
		collection string
		slug       string
		wantErr    error
		wantTitle  string
	}{
		"existing entry": {
			collection: "company",
			slug:       "index",
			wantTitle:  "株式会社FOALK",
		},
		"missing entry": {
			collection: "company",
			slug:       "missing",
			wantErr:    ErrNotFound,
		},
		"invalid slug": {
			collection: "company",
			slug:       "../secret",
			wantErr:    ErrInvalidSlug,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			entry, err := s.GetEntry(ctx, tt.collection, tt.slug)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTitle, entry.Locales["ja"]["title"])
			assert.Equal(t, "FOALK, Inc.", entry.Locales["en"]["title"])
		})
	}
}

func TestLocalGitStore_SaveEntry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)

	s, err := NewLocalGitStore(Options{
		RootDir:    dir,
		Schema:     testSchema(),
		AutoCommit: true,
		BuildCmd:   "echo build-ok",
	})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()
	opened, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)

	tests := map[string]struct {
		collection string
		slug       string
		locales    map[string]map[string]any
		create     bool
		wantErr    error
		wantBuild  bool
	}{
		"update commits and runs build hook": {
			collection: "company",
			slug:       "index",
			locales: map[string]map[string]any{
				"ja": {"title": "株式会社FOALK（更新）", "body": "本文"},
				"en": {"title": "FOALK, Inc.", "body": "Body"},
			},
			create:    false,
			wantBuild: true,
		},
		"create disallowed": {
			collection: "company",
			slug:       "other",
			locales:    map[string]map[string]any{"ja": {"title": "x"}},
			create:     true,
			wantErr:    ErrNotAllowed,
		},
		"missing required field": {
			collection: "company",
			slug:       "index",
			locales:    map[string]map[string]any{"ja": {"body": "only body"}},
			create:     false,
			wantErr:    schema.ErrValidation,
		},
		"invalid slug": {
			collection: "company",
			slug:       "../bad",
			locales:    map[string]map[string]any{"ja": {"title": "x"}},
			create:     false,
			wantErr:    ErrInvalidSlug,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			res, err := s.SaveEntry(ctx, tt.collection, tt.slug, tt.locales, opened.Versions, tt.create)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotEmpty(t, res.Commit)
			assert.Equal(t, tt.wantBuild, res.Build.Ran)
			assert.True(t, res.Build.OK)
			assert.Contains(t, res.Build.Output, "build-ok")
		})
	}
}

func TestLocalGitStore_DeleteEntry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	postsDir := filepath.Join(dir, "src/content/posts")
	require.NoError(t, os.MkdirAll(postsDir, 0o755))
	helloPath := filepath.Join(postsDir, "hello.md")
	require.NoError(t, os.WriteFile(helloPath, []byte("---\ntitle: Hello\n---\n"), 0o644))
	for _, args := range [][]string{{"add", "src/content/posts/hello.md"}, {"commit", "-m", "seed hello"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, cErr := cmd.CombinedOutput()
		require.NoError(t, cErr, "git %v: %s", args, string(out))
	}

	sch := testSchema()
	sch.Collections[1].Delete = true
	s, err := NewLocalGitStore(Options{RootDir: dir, Schema: sch, AutoCommit: true})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	tests := map[string]struct {
		collection string
		slug       string
		wantErr    error
	}{
		"delete existing allowed entry": {
			collection: "posts",
			slug:       "hello",
		},
		"delete disallowed collection": {
			collection: "company",
			slug:       "index",
			wantErr:    ErrNotAllowed,
		},
		"delete missing entry": {
			collection: "posts",
			slug:       "missing",
			wantErr:    ErrNotFound,
		},
		"delete invalid slug": {
			collection: "posts",
			slug:       "../bad",
			wantErr:    ErrInvalidSlug,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			res, err := s.DeleteEntry(ctx, tt.collection, tt.slug)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotEmpty(t, res.Commit)
			_, statErr := os.Stat(filepath.Join(postsDir, "hello.md"))
			assert.True(t, os.IsNotExist(statErr))
		})
	}
}

func TestLocalGitStore_ListEntries_DateOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	postsDir := filepath.Join(dir, "src/content/posts")
	require.NoError(t, os.MkdirAll(postsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(postsDir, "a-old.md"), []byte("---\ntitle: Old\ndate: 2026-01-01\n---\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(postsDir, "z-new.md"), []byte("---\ntitle: New\ndate: 2026-12-23\n---\n"), 0o644))

	s, err := NewLocalGitStore(Options{RootDir: dir, Schema: testSchema()})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	list, err := s.ListEntries(ctx, "posts")
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "z-new", list[0].Slug)
	assert.Equal(t, "2026-12-23", list[0].Date)
	assert.Equal(t, "a-old", list[1].Slug)
}

func TestLocalGitStore_SaveMedia(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tests := map[string]struct {
		mediaFolder string
		filename    string
		wantURL     string
		wantErr     error
	}{
		"normal upload": {
			mediaFolder: "src/content/uploads",
			filename:    "logo.png",
			wantURL:     "/uploads/logo-58e4709c.png",
		},
		"path traversal sanitized": {
			mediaFolder: "src/content/uploads",
			filename:    `..\..\my photo.png`,
			wantURL:     "/uploads/my-photo-58e4709c.png",
		},
		"name without a letter for a URL keeps its kind": {
			mediaFolder: "src/content/uploads",
			filename:    "写真.png",
			wantURL:     "/uploads/file-58e4709c.png",
		},
		"media folder unset": {
			mediaFolder: "",
			filename:    "logo.png",
			wantErr:     ErrNotAllowed,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := testGitRepo(t)
			sch := testSchema()
			sch.MediaFolder = tt.mediaFolder
			s, err := NewLocalGitStore(Options{RootDir: dir, Schema: sch, AutoCommit: true})
			require.NoError(t, err)
			defer func() { assert.NoError(t, s.Close()) }()

			got, err := s.SaveMedia(ctx, tt.filename, []byte("pngdata"))
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, got)
		})
	}
}

func TestLocalGitStore_SaveEntry_BuildFailureSkipsCommitAndRestoresFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	require.NoError(t, exec.CommandContext(ctx, "git", "-C", dir, "add", "--", "src/content/company/ja/index.md").Run())
	require.NoError(t, exec.CommandContext(ctx, "git", "-C", dir, "commit", "-m", "seed").Run())

	jaPath := filepath.Join(dir, "src/content/company/ja/index.md")
	beforeBytes, err := os.ReadFile(jaPath)
	require.NoError(t, err)
	beforeCount, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-list", "--count", "HEAD").Output()
	require.NoError(t, err)

	s, err := NewLocalGitStore(Options{
		RootDir:    dir,
		Schema:     testSchema(),
		AutoCommit: true,
		BuildCmd:   "exit 1",
	})
	require.NoError(t, err)
	defer func() { assert.NoError(t, s.Close()) }()

	opened, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)
	res, err := s.SaveEntry(ctx, "company", "index", map[string]map[string]any{
		"ja": {"title": "Broken Update", "body": "Should roll back."},
	}, opened.Versions, false)
	require.NoError(t, err)
	assert.True(t, res.Build.Ran)
	assert.False(t, res.Build.OK)
	assert.Empty(t, res.Commit)
	assert.False(t, res.Pushed)

	afterCount, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-list", "--count", "HEAD").Output()
	require.NoError(t, err)
	assert.Equal(t, string(beforeCount), string(afterCount))

	afterBytes, err := os.ReadFile(jaPath)
	require.NoError(t, err)
	assert.Equal(t, string(beforeBytes), string(afterBytes))
}

func TestLocalGitStore_SaveMedia_SameName(t *testing.T) {
	s, err := NewLocalGitStore(Options{RootDir: t.TempDir(), Schema: testSchema()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })

	for _, content := range []string{"first screenshot", "second screenshot"} {
		url, err := s.SaveMedia(t.Context(), "image.png", []byte(content))
		require.NoError(t, err)
		got, err := s.GetMedia(t.Context(), path.Base(url))
		require.NoError(t, err)
		assert.Equal(t, content, string(got))
	}
	entries, err := os.ReadDir(filepath.Join(s.rootDir, "src/content/uploads"))
	require.NoError(t, err)
	assert.Len(t, entries, 2, "neither takes the place of the other")

	for _, name := range []string{"none.png", "../../../config.yml"} {
		_, err := s.GetMedia(t.Context(), name)
		require.ErrorIs(t, err, ErrNotFound)
	}
}

func TestLocalGitStore_SaveEntry_From(t *testing.T) {
	s, err := NewLocalGitStore(Options{RootDir: t.TempDir(), Schema: testSchema()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	save := func(title string, from map[string]string) (*SaveResult, error) {
		return s.SaveEntry(t.Context(), "posts", "a", map[string]map[string]any{"default": {"title": title}}, from, false)
	}
	created, err := save("First", map[string]string{"default": ""})
	require.NoError(t, err)
	opened, err := s.GetEntry(t.Context(), "posts", "a")
	require.NoError(t, err)
	require.Equal(t, created.Versions, opened.Versions)
	for range 2 { // again, as when the answer was lost
		_, err = save("Theirs", opened.Versions)
		require.NoError(t, err)
	}

	for name, from := range map[string]map[string]string{
		"begun before theirs":           opened.Versions,
		"begun when there was no entry": {"default": ""},
		"of no version":                 nil,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := save("Mine", from)

			require.ErrorIs(t, err, ErrChanged)
			entry, err := s.GetEntry(t.Context(), "posts", "a")
			require.NoError(t, err)
			assert.Equal(t, "Theirs", entry.Locales["default"]["title"])
		})
	}
}

func TestLocalGitStore_SaveEntry_CreateTaken(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalGitStore(Options{RootDir: dir, Schema: testSchema()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	post := func(title string) map[string]map[string]any { return map[string]map[string]any{"default": {"title": title}} }
	_, err = s.SaveEntry(t.Context(), "posts", "a", post("Theirs"), nil, true)
	require.NoError(t, err)

	_, err = s.SaveEntry(t.Context(), "posts", "a", post("Mine"), nil, true)

	require.ErrorIs(t, err, ErrExists)
	entry, err := s.GetEntry(t.Context(), "posts", "a")
	require.NoError(t, err)
	assert.Equal(t, "Theirs", entry.Locales["default"]["title"])
}
