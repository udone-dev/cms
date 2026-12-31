package store

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/schema"
)

const (
	companyJA = "src/content/company/ja/index.md"
	companyEN = "src/content/company/en/index.md"
)

func testContext(tb testing.TB) context.Context {
	tb.Helper()
	// Long, as shells and Git start slowly on a busy machine.
	ctx, cancel := context.WithTimeout(tb.Context(), time.Minute)
	tb.Cleanup(cancel)
	return ctx
}

func runGit(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	cmd := exec.CommandContext(testContext(tb), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(tb, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func testGitRepo(tb testing.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	runGit(tb, dir, "init", "-b", "main")
	runGit(tb, dir, "config", "user.name", "Test User")
	runGit(tb, dir, "config", "user.email", "test@example.com")
	return dir
}

func commitAll(tb testing.TB, dir string) {
	tb.Helper()
	runGit(tb, dir, "add", "-A")
	runGit(tb, dir, "commit", "-m", "seed")
}

func writeTestFile(tb testing.TB, dir, rel, content string) {
	tb.Helper()
	name := filepath.Join(dir, rel)
	require.NoError(tb, os.MkdirAll(filepath.Dir(name), 0o755))
	require.NoError(tb, os.WriteFile(name, []byte(content), 0o644))
}

func readTestFile(tb testing.TB, dir, rel string) string {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join(dir, rel))
	require.NoError(tb, err)
	return string(data)
}

// testStore opens a store of testSchema, unless opts has another schema.
func testStore(tb testing.TB, opts Options) *LocalGitStore {
	tb.Helper()
	if opts.Schema == nil {
		opts.Schema = testSchema()
	}
	s, err := NewLocalGitStore(opts)
	require.NoError(tb, err)
	tb.Cleanup(func() { assert.NoError(tb, s.Close()) })
	return s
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
	writeTestFile(tb, dir, companyJA, "---\ntitle: 株式会社FOALK\n---\n\n本文\n")
	writeTestFile(tb, dir, companyEN, "---\ntitle: FOALK, Inc.\n---\n\nBody\n")
}

func post(title string) map[string]map[string]any {
	return map[string]map[string]any{"default": {"title": title}}
}

func TestNewLocalGitStore_InvalidOptions(t *testing.T) {
	tests := map[string]Options{
		"no root":      {Schema: testSchema()},
		"no schema":    {RootDir: t.TempDir()},
		"missing root": {RootDir: filepath.Join(t.TempDir(), "missing"), Schema: testSchema()},
	}

	for name, opts := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := NewLocalGitStore(opts)
			assert.Error(t, err)
		})
	}
}

func TestLocalGitStore_ListEntries(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	s := testStore(t, Options{RootDir: dir})

	list, err := s.ListEntries(testContext(t), "company")

	require.NoError(t, err)
	assert.Equal(t, []EntrySummary{
		{Slug: "index", Summary: "株式会社FOALK", Locales: []string{"ja", "en"}},
	}, list)
}

// An entry is told by the main language, or else by the first it has.
func TestLocalGitStore_ListEntries_WithoutMainLanguage(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	writeTestFile(t, dir, "src/content/company/en/abroad.md", "---\ntitle: Abroad\ndate: 2026-02-01\n---\n")
	s := testStore(t, Options{RootDir: dir})

	list, err := s.ListEntries(testContext(t), "company")

	require.NoError(t, err)
	assert.Equal(t, []EntrySummary{
		{Slug: "abroad", Summary: "Abroad", Date: "2026-02-01", Locales: []string{"en"}},
		{Slug: "index", Summary: "株式会社FOALK", Locales: []string{"ja", "en"}},
	}, list)
}

func TestLocalGitStore_ListEntries_DateOrder(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "src/content/posts/a-old.md", "---\ntitle: Old\ndate: 2026-01-01\n---\n")
	writeTestFile(t, dir, "src/content/posts/z-new.md", "---\ntitle: New\ndate: 2026-12-23\n---\n")
	writeTestFile(t, dir, "src/content/posts/b-old.md", "---\ntitle: Old\ndate: 2026-01-01\n---\n")
	s := testStore(t, Options{RootDir: dir})

	list, err := s.ListEntries(testContext(t), "posts")

	require.NoError(t, err)
	require.Len(t, list, 3)
	assert.Equal(t, "z-new", list[0].Slug)
	assert.Equal(t, "2026-12-23", list[0].Date)
	assert.Equal(t, "a-old", list[1].Slug)
	assert.Equal(t, "b-old", list[2].Slug)
}

func TestLocalGitStore_ListEntries_Summary(t *testing.T) {
	const entry = "---\ntitle: Hello\nyear: 2026\n---\n"
	tests := map[string]struct {
		template string
		content  string
		want     string
	}{
		"no template":             {template: " ", content: entry, want: "a"},
		"fields and slug":         {template: "{{ title }} ({{year}}, {{slug}})", content: entry, want: "Hello (2026, a)"},
		"only a missing field":    {template: "{{none}}", content: entry, want: "a"},
		"entry that is malformed": {template: "{{title}}", content: "---\ntitle: [\n---\n", want: "a"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, dir, "src/content/posts/a.md", tt.content)
			sch := testSchema()
			sch.Collections[1].Summary = tt.template
			s := testStore(t, Options{RootDir: dir, Schema: sch})

			list, err := s.ListEntries(testContext(t), "posts")

			require.NoError(t, err)
			require.Len(t, list, 1)
			assert.Equal(t, tt.want, list[0].Summary)
		})
	}
}

func TestLocalGitStore_ListEntries_NoEntries(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "src/content/company/ja/notes.txt", "not an entry")
	writeTestFile(t, dir, "src/content/company/ja/folder.md/file", "not an entry")
	s := testStore(t, Options{RootDir: dir})

	for _, collection := range []string{"company", "posts"} { // the folder of posts is missing
		list, err := s.ListEntries(testContext(t), collection)
		require.NoError(t, err)
		assert.Equal(t, []EntrySummary{}, list, "%s: a list in JSON, not null", collection)
	}

	_, err := s.ListEntries(testContext(t), "unknown")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestLocalGitStore_GetEntry(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	s := testStore(t, Options{RootDir: dir})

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
		"unknown collection": {
			collection: "unknown",
			slug:       "index",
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
			entry, err := s.GetEntry(testContext(t), tt.collection, tt.slug)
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

// An entry of which one locale cannot be read must not look like one without that locale.
func TestLocalGitStore_GetEntry_MalformedLocale(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	writeTestFile(t, dir, companyEN, "---\ntitle: [\n---\n")
	s := testStore(t, Options{RootDir: dir})

	_, err := s.GetEntry(testContext(t), "company", "index")

	assert.ErrorContains(t, err, companyEN)
}

func TestLocalGitStore_SaveEntry(t *testing.T) {
	t.Parallel()
	ctx := testContext(t)
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	s := testStore(t, Options{RootDir: dir, AutoCommit: true, BuildCmd: "echo build-ok"})
	opened, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)

	res, err := s.SaveEntry(ctx, "company", "index", map[string]map[string]any{
		"ja": {"title": "株式会社FOALK（更新）", "body": "本文"},
		"en": {"title": "FOALK, Inc.", "body": "Body"},
	}, opened.Versions, false)

	require.NoError(t, err)
	assert.True(t, res.Build.Ran)
	assert.True(t, res.Build.OK)
	assert.Contains(t, res.Build.Output, "build-ok")
	assert.Equal(t, runGit(t, dir, "rev-parse", "--short", "HEAD"), res.Commit)
	assert.False(t, res.Pushed)
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))
	assert.Equal(t, "---\ntitle: 株式会社FOALK（更新）\n---\n\n本文\n", readTestFile(t, dir, companyJA))
}

func TestLocalGitStore_SaveEntry_Rejected(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	s := testStore(t, Options{RootDir: dir})
	opened, err := s.GetEntry(testContext(t), "company", "index")
	require.NoError(t, err)
	before := readTestFile(t, dir, companyJA)

	tests := map[string]struct {
		collection string
		slug       string
		locales    map[string]map[string]any
		create     bool
		wantErr    error  // when there is a sentinel
		wantText   string // when there is none
	}{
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
			wantErr:    schema.ErrValidation,
		},
		"missing required field in one locale of two": {
			collection: "company",
			slug:       "index",
			locales:    map[string]map[string]any{"ja": {"title": "x"}, "en": {"body": "only body"}},
			wantErr:    schema.ErrValidation,
		},
		"invalid slug": {
			collection: "company",
			slug:       "../bad",
			locales:    map[string]map[string]any{"ja": {"title": "x"}},
			wantErr:    ErrInvalidSlug,
		},
		"unknown collection": {
			collection: "unknown",
			slug:       "index",
			locales:    map[string]map[string]any{"ja": {"title": "x"}},
			wantErr:    ErrNotFound,
		},
		"no locales": {
			collection: "company",
			slug:       "index",
			wantText:   "no locale data",
		},
		"locale that leads out of the site": {
			collection: "company",
			slug:       "index",
			locales:    map[string]map[string]any{"../../../../outside": {"title": "x"}},
			wantText:   "unsupported locale",
		},
		"locale of a collection without them": {
			collection: "posts",
			slug:       "a",
			locales:    map[string]map[string]any{"ja": {"title": "x"}},
			wantText:   "unsupported locale",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := s.SaveEntry(testContext(t), tt.collection, tt.slug, tt.locales, opened.Versions, tt.create)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				assert.ErrorContains(t, err, tt.wantText)
			}
			assert.Equal(t, before, readTestFile(t, dir, companyJA))
		})
	}
}

func TestLocalGitStore_OutsideRoot(t *testing.T) {
	tests := map[string]struct {
		folder string
		link   bool // from folder to the directory outside
	}{
		"folder of the config": {folder: "../outside"},
		"symbolic link":        {folder: "posts", link: true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			outside := filepath.Join(parent, "outside")
			writeTestFile(t, outside, "a.md", "---\ntitle: Secret\n---\n")
			dir := filepath.Join(parent, "site")
			require.NoError(t, os.Mkdir(dir, 0o755))
			if tt.link {
				if err := os.Symlink(outside, filepath.Join(dir, tt.folder)); err != nil {
					t.Skipf("symbolic links are not available: %v", err)
				}
			}
			sch := testSchema()
			sch.MediaFolder = tt.folder
			sch.Collections[1].Folder = tt.folder
			sch.Collections[1].Delete = true
			s := testStore(t, Options{RootDir: dir, Schema: sch})
			ctx := testContext(t)

			_, err := s.GetEntry(ctx, "posts", "a")
			assert.Error(t, err)
			_, err = s.GetMedia(ctx, "a.md")
			assert.Error(t, err)
			_, err = s.SaveEntry(ctx, "posts", "a", post("Mine"), nil, false)
			assert.Error(t, err)
			_, err = s.SaveEntry(ctx, "posts", "b", post("Mine"), nil, true)
			assert.Error(t, err)
			_, err = s.DeleteEntry(ctx, "posts", "a")
			assert.Error(t, err)
			_, err = s.SaveMedia(ctx, "b.png", []byte("x"))
			assert.Error(t, err)

			entries, err := os.ReadDir(outside)
			require.NoError(t, err)
			assert.Len(t, entries, 1)
			assert.Equal(t, "---\ntitle: Secret\n---\n", readTestFile(t, outside, "a.md"))
		})
	}
}

func TestLocalGitStore_SaveEntry_CreateSlug(t *testing.T) {
	tests := map[string]struct {
		title    string
		wantSlug string
		wantErr  error
	}{
		"from a field":             {title: "Hello, World", wantSlug: "hello-world"},
		"from a field with a path": {title: "../../etc/passwd", wantSlug: "etc-passwd"},
		"nothing left for a slug":  {title: "写真", wantErr: ErrInvalidSlug},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			sch := testSchema()
			sch.Collections[1].Slug = "{{fields.title}}"
			s := testStore(t, Options{RootDir: t.TempDir(), Schema: sch})

			res, err := s.SaveEntry(testContext(t), "posts", "", post(tt.title), nil, true)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantSlug, res.Entry.Slug)
			entry, err := s.GetEntry(testContext(t), "posts", tt.wantSlug)
			require.NoError(t, err)
			assert.Equal(t, tt.title, entry.Locales["default"]["title"])
		})
	}
}

func TestLocalGitStore_SaveEntry_From(t *testing.T) {
	s := testStore(t, Options{RootDir: t.TempDir()})
	save := func(title string, from map[string]string) (*SaveResult, error) {
		return s.SaveEntry(t.Context(), "posts", "a", post(title), from, false)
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

func TestLocalGitStore_SaveEntry_ConflictInOneLocale(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	s := testStore(t, Options{RootDir: dir})
	opened, err := s.GetEntry(t.Context(), "company", "index")
	require.NoError(t, err)
	enBefore := readTestFile(t, dir, companyEN)
	const theirs = "---\ntitle: Theirs\n---\n"
	writeTestFile(t, dir, companyJA, theirs)

	_, err = s.SaveEntry(t.Context(), "company", "index", map[string]map[string]any{
		"ja": {"title": "Mine"},
		"en": {"title": "Mine"},
	}, opened.Versions, false)

	require.ErrorIs(t, err, ErrChanged)
	assert.Equal(t, theirs, readTestFile(t, dir, companyJA))
	assert.Equal(t, enBefore, readTestFile(t, dir, companyEN), "the other locale is not saved alone")
}

func TestLocalGitStore_SaveEntry_CreateTaken(t *testing.T) {
	s := testStore(t, Options{RootDir: t.TempDir()})
	_, err := s.SaveEntry(t.Context(), "posts", "a", post("Theirs"), nil, true)
	require.NoError(t, err)

	_, err = s.SaveEntry(t.Context(), "posts", "a", post("Mine"), nil, true)

	require.ErrorIs(t, err, ErrExists)
	entry, err := s.GetEntry(t.Context(), "posts", "a")
	require.NoError(t, err)
	assert.Equal(t, "Theirs", entry.Locales["default"]["title"])
}

func TestLocalGitStore_SaveEntry_BuildFailureSkipsCommitAndRestoresFiles(t *testing.T) {
	t.Parallel()
	ctx := testContext(t)
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	require.NoError(t, os.Remove(filepath.Join(dir, companyEN)))
	commitAll(t, dir)
	head := runGit(t, dir, "rev-parse", "HEAD")
	before := readTestFile(t, dir, companyJA)
	s := testStore(t, Options{RootDir: dir, AutoCommit: true, BuildCmd: "exit 1"})
	opened, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)

	res, err := s.SaveEntry(ctx, "company", "index", map[string]map[string]any{
		"ja": {"title": "Broken Update", "body": "Should roll back."},
		"en": {"title": "New Locale"},
	}, opened.Versions, false)

	require.NoError(t, err)
	assert.True(t, res.Build.Ran)
	assert.False(t, res.Build.OK)
	assert.Empty(t, res.Commit)
	assert.False(t, res.Pushed)
	assert.Equal(t, head, runGit(t, dir, "rev-parse", "HEAD"))
	assert.Equal(t, before, readTestFile(t, dir, companyJA))
	assert.NoFileExists(t, filepath.Join(dir, companyEN))
}

func TestLocalGitStore_SaveEntry_WriteFailureRestoresFiles(t *testing.T) {
	skipIfRoot(t)
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	s := testStore(t, Options{RootDir: dir})
	opened, err := s.GetEntry(t.Context(), "company", "index")
	require.NoError(t, err)
	before := readTestFile(t, dir, companyEN)
	require.NoError(t, os.Chmod(filepath.Join(dir, companyJA), 0o444)) // en is written first

	_, err = s.SaveEntry(t.Context(), "company", "index", map[string]map[string]any{
		"ja": {"title": "Mine"},
		"en": {"title": "Mine"},
	}, opened.Versions, false)

	require.Error(t, err)
	assert.Equal(t, before, readTestFile(t, dir, companyEN))
}

// skipIfRoot skips a test that needs a file it may not change.
func skipIfRoot(tb testing.TB) {
	tb.Helper()
	if os.Geteuid() == 0 {
		tb.Skip("root may change any file")
	}
}

// refuseCommits has Git refuse every commit in dir while the hook it returns exists.
func refuseCommits(tb testing.TB, dir string) string {
	tb.Helper()
	hooks := tb.TempDir()
	runGit(tb, dir, "config", "core.hooksPath", filepath.ToSlash(hooks))
	hook := filepath.Join(hooks, "pre-commit")
	require.NoError(tb, os.WriteFile(hook, []byte("#!/bin/sh\necho hook-says-no\nexit 1\n"), 0o755))
	return hook
}

// A save that is not committed leaves nothing, so that it can be tried again.
func TestLocalGitStore_SaveEntry_CommitFailure(t *testing.T) {
	t.Parallel()
	ctx := testContext(t)
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	commitAll(t, dir)
	hook := refuseCommits(t, dir)
	s := testStore(t, Options{RootDir: dir, AutoCommit: true})
	opened, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)
	save := func() (*SaveResult, error) {
		return s.SaveEntry(ctx, "company", "index", map[string]map[string]any{"ja": {"title": "Mine"}}, opened.Versions, false)
	}

	_, err = save()
	require.ErrorContains(t, err, "hook-says-no")
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))
	_, err = s.SaveEntry(ctx, "posts", "new", post("New"), nil, true)
	require.ErrorContains(t, err, "hook-says-no")
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))

	require.NoError(t, os.Remove(hook))
	res, err := save()
	require.NoError(t, err)
	assert.NotEmpty(t, res.Commit)
	_, err = s.SaveEntry(ctx, "posts", "new", post("New"), nil, true)
	require.NoError(t, err)
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))
}

// What the merge has staged of the entry must be there when it is finished.
func TestLocalGitStore_DuringMerge(t *testing.T) {
	t.Parallel()
	ctx := testContext(t)
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	commitAll(t, dir)
	runGit(t, dir, "switch", "-c", "side")
	writeTestFile(t, dir, companyJA, "---\ntitle: Theirs\n---\n")
	commitAll(t, dir)
	runGit(t, dir, "switch", "main")
	runGit(t, dir, "merge", "--no-ff", "--no-commit", "side")
	sch := testSchema()
	sch.Collections[0].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true})
	opened, err := s.GetEntry(ctx, "company", "index")
	require.NoError(t, err)

	_, saveErr := s.SaveEntry(ctx, "company", "index", map[string]map[string]any{"ja": {"title": "Mine"}}, opened.Versions, false)
	_, deleteErr := s.DeleteEntry(ctx, "company", "index")
	_, mediaErr := s.SaveMedia(ctx, "a.png", []byte("x"))

	for _, err := range []error{saveErr, deleteErr, mediaErr} {
		require.ErrorIs(t, err, ErrNotAllowed)
		assert.ErrorContains(t, err, "finish the merge")
	}
	assert.Equal(t, "M  "+companyJA, runGit(t, dir, "status", "--porcelain"), "the merge is as it was")
}

// Whoever asked may close the page while Git works.
func TestLocalGitStore_DeleteEntry_LeftDuringCommit(t *testing.T) {
	t.Parallel()
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	commitAll(t, dir)
	remote := t.TempDir()
	runGit(t, remote, "init", "--bare", "-b", "main")
	runGit(t, dir, "remote", "add", "origin", remote)
	hook := refuseCommits(t, dir)
	started, left := hook+"-started", hook+"-left"
	require.NoError(t, os.WriteFile(hook, []byte(fmt.Sprintf("#!/bin/sh\ntouch '%s'\nuntil [ -e '%s' ]; do sleep 0.1; done\n",
		filepath.ToSlash(started), filepath.ToSlash(left))), 0o755))
	sch := testSchema()
	sch.Collections[0].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true, AutoPush: true})
	ctx, leave := context.WithCancel(testContext(t))
	defer leave()
	type result struct {
		res *SaveResult
		err error
	}
	deleted := make(chan result, 1)

	go func() {
		res, err := s.DeleteEntry(ctx, "company", "index")
		deleted <- result{res, err}
	}()
	begun := assert.Eventually(t, func() bool {
		_, err := os.Stat(started)
		return err == nil
	}, 30*time.Second, 10*time.Millisecond, "the hook is not run")
	leave()
	require.NoError(t, os.WriteFile(left, nil, 0o600)) // lets the hook end, whatever came before
	got := <-deleted

	require.True(t, begun)
	require.NoError(t, got.err)
	assert.NotEmpty(t, got.res.Commit)
	assert.True(t, got.res.Pushed, got.res.PushError)
	assert.NoFileExists(t, filepath.Join(dir, companyJA))
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))
}

func TestLocalGitStore_SaveEntry_Push(t *testing.T) {
	t.Parallel()
	ctx := testContext(t)
	dir := testGitRepo(t)
	remote := t.TempDir()
	runGit(t, remote, "init", "--bare", "-b", "main")
	runGit(t, dir, "remote", "add", "origin", remote)
	s := testStore(t, Options{RootDir: dir, AutoCommit: true, AutoPush: true})

	for _, slug := range []string{"sets-upstream", "has-upstream"} {
		res, err := s.SaveEntry(ctx, "posts", slug, post(slug), nil, true)
		require.NoError(t, err)
		assert.True(t, res.Pushed, res.PushError)
		assert.Equal(t, runGit(t, dir, "rev-parse", "HEAD"), runGit(t, remote, "rev-parse", "main"))
	}
}

func TestLocalGitStore_SaveEntry_PushFailureKeepsCommit(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		setup     func(tb testing.TB, dir string)
		wantError string
	}{
		"no remote": {
			setup:     func(testing.TB, string) {},
			wantError: "origin",
		},
		"detached head": {
			setup: func(tb testing.TB, dir string) {
				writeTestFile(tb, dir, "README.md", "seed")
				commitAll(tb, dir)
				runGit(tb, dir, "checkout", "--detach")
			},
			wantError: "detached HEAD",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := testGitRepo(t)
			tt.setup(t, dir)
			s := testStore(t, Options{RootDir: dir, AutoCommit: true, AutoPush: true})

			res, err := s.SaveEntry(testContext(t), "posts", "a", post("Mine"), nil, true)

			require.NoError(t, err)
			assert.False(t, res.Pushed)
			assert.Contains(t, res.PushError, tt.wantError)
			assert.Equal(t, runGit(t, dir, "rev-parse", "--short", "HEAD"), res.Commit)
			assert.Equal(t, "---\ntitle: Mine\n---\n", readTestFile(t, dir, "src/content/posts/a.md"))
		})
	}
}

func TestLocalGitStore_DeleteEntry(t *testing.T) {
	t.Parallel()
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	commitAll(t, dir)
	sch := testSchema()
	sch.Collections[0].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true})

	res, err := s.DeleteEntry(testContext(t), "company", "index")

	require.NoError(t, err)
	assert.Equal(t, runGit(t, dir, "rev-parse", "--short", "HEAD"), res.Commit)
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))
	assert.NoFileExists(t, filepath.Join(dir, companyJA))
	assert.NoFileExists(t, filepath.Join(dir, companyEN))
}

// What someone staged by hand is theirs to commit.
func TestLocalGitStore_CommitsOnlyItsFiles(t *testing.T) {
	t.Parallel()
	const slug, file = "a", "src/content/posts/a.md"
	tests := map[string]struct {
		do func(ctx context.Context, s *LocalGitStore) error
	}{
		"save": {do: func(ctx context.Context, s *LocalGitStore) error {
			opened, err := s.GetEntry(ctx, "posts", slug)
			if err != nil {
				return err
			}
			_, err = s.SaveEntry(ctx, "posts", slug, post("New"), opened.Versions, false)
			return err
		}},
		"save of what is there": {do: func(ctx context.Context, s *LocalGitStore) error {
			_, err := s.SaveEntry(ctx, "posts", slug, post("Old"), nil, false)
			return err
		}},
		"delete": {do: func(ctx context.Context, s *LocalGitStore) error {
			_, err := s.DeleteEntry(ctx, "posts", slug)
			return err
		}},
		"upload": {do: func(ctx context.Context, s *LocalGitStore) error {
			_, err := s.SaveMedia(ctx, "a.png", []byte("png"))
			return err
		}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := testGitRepo(t)
			writeTestFile(t, dir, file, "---\ntitle: Old\n---\n")
			writeTestFile(t, dir, "edited.txt", "before")
			commitAll(t, dir)
			writeTestFile(t, dir, "edited.txt", "after")
			writeTestFile(t, dir, "new.txt", "new")
			runGit(t, dir, "add", "edited.txt", "new.txt")
			sch := testSchema()
			sch.Collections[1].Delete = true
			s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true})

			require.NoError(t, tt.do(testContext(t), s))

			assert.Equal(t, "M  edited.txt\nA  new.txt", runGit(t, dir, "status", "--porcelain"))
		})
	}
}

func TestLocalGitStore_DeleteEntry_NotInGit(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		track      func(tb testing.TB, dir string)
		wantCommit bool
	}{
		"no language": {track: func(testing.TB, string) {}},
		"one language": {
			track: func(tb testing.TB, dir string) {
				runGit(tb, dir, "add", companyJA)
				runGit(tb, dir, "commit", "-m", "ja")
			},
			wantCommit: true,
		},
		"staged and not committed": {track: func(tb testing.TB, dir string) { runGit(tb, dir, "add", "-A") }},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := testGitRepo(t)
			writeTestFile(t, dir, "README.md", "seed")
			commitAll(t, dir)
			seedCompanyEntry(t, dir)
			tt.track(t, dir)
			sch := testSchema()
			sch.Collections[0].Delete = true
			s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true})

			res, err := s.DeleteEntry(testContext(t), "company", "index")

			require.NoError(t, err)
			assert.Equal(t, tt.wantCommit, res.Commit != "")
			assert.NoFileExists(t, filepath.Join(dir, companyJA))
			assert.NoFileExists(t, filepath.Join(dir, companyEN))
			assert.Empty(t, runGit(t, dir, "status", "--porcelain"))
		})
	}
}

func TestLocalGitStore_DeleteEntry_CommitFailureRestoresFiles(t *testing.T) {
	t.Parallel()
	ctx := testContext(t)
	dir := testGitRepo(t)
	seedCompanyEntry(t, dir)
	commitAll(t, dir)
	hook := refuseCommits(t, dir)
	writeTestFile(t, dir, ".git/info/exclude", "dist\n")
	sch := testSchema()
	sch.Collections[0].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true, BuildCmd: "git ls-files --deleted -- src > dist"})

	_, err := s.DeleteEntry(ctx, "company", "index")
	require.ErrorContains(t, err, "hook-says-no")
	assert.Empty(t, readTestFile(t, dir, "dist"), "the site is built again, with nothing deleted")
	assert.Empty(t, runGit(t, dir, "status", "--porcelain"))

	require.NoError(t, os.Remove(hook))
	res, err := s.DeleteEntry(ctx, "company", "index")
	require.NoError(t, err)
	assert.NotEmpty(t, res.Commit)
}

func TestLocalGitStore_DeleteEntry_Rejected(t *testing.T) {
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	sch := testSchema()
	sch.Collections[1].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch})

	tests := map[string]struct {
		collection string
		slug       string
		wantErr    error
	}{
		"disallowed collection": {collection: "company", slug: "index", wantErr: ErrNotAllowed},
		"unknown collection":    {collection: "unknown", slug: "index", wantErr: ErrNotFound},
		"missing entry":         {collection: "posts", slug: "missing", wantErr: ErrNotFound},
		"invalid slug":          {collection: "posts", slug: "../company/ja/index", wantErr: ErrInvalidSlug},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := s.DeleteEntry(testContext(t), tt.collection, tt.slug)

			assert.ErrorIs(t, err, tt.wantErr)
			assert.FileExists(t, filepath.Join(dir, companyJA))
		})
	}
}

func TestLocalGitStore_DeleteEntry_BuildFailureRestoresFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	ja, en := readTestFile(t, dir, companyJA), readTestFile(t, dir, companyEN)
	sch := testSchema()
	sch.Collections[0].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch, BuildCmd: "exit 1"})

	res, err := s.DeleteEntry(testContext(t), "company", "index")

	require.NoError(t, err)
	assert.True(t, res.Build.Ran)
	assert.False(t, res.Build.OK)
	assert.Equal(t, ja, readTestFile(t, dir, companyJA))
	assert.Equal(t, en, readTestFile(t, dir, companyEN))
}

func TestLocalGitStore_DeleteEntry_RemoveFailureRestoresFiles(t *testing.T) {
	skipIfRoot(t)
	dir := t.TempDir()
	seedCompanyEntry(t, dir)
	before := readTestFile(t, dir, companyJA)
	sch := testSchema()
	sch.Collections[0].Delete = true
	s := testStore(t, Options{RootDir: dir, Schema: sch})
	// Of en, which is removed second: an open file cannot be removed on Windows,
	// nor elsewhere one in a directory that is read-only.
	enDir := filepath.Dir(filepath.Join(dir, companyEN))
	open, err := os.Open(filepath.Join(dir, companyEN))
	require.NoError(t, err)
	require.NoError(t, os.Chmod(enDir, 0o555))
	t.Cleanup(func() {
		assert.NoError(t, open.Close())
		assert.NoError(t, os.Chmod(enDir, 0o755))
	})

	_, err = s.DeleteEntry(t.Context(), "company", "index")

	require.Error(t, err)
	assert.Equal(t, before, readTestFile(t, dir, companyJA))
}

func TestLocalGitStore_SaveMedia(t *testing.T) {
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
		"kind without a letter for a URL": {
			mediaFolder: "src/content/uploads",
			filename:    "photo.写真",
			wantURL:     "/uploads/photo-58e4709c",
		},
		"hidden file": {
			mediaFolder: "src/content/uploads",
			filename:    ".htaccess",
			wantURL:     "/uploads/file-58e4709c.htaccess",
		},
		"parent directory": {
			mediaFolder: "src/content/uploads",
			filename:    "..",
			wantURL:     "/uploads/file-58e4709c",
		},
		"no name": {
			mediaFolder: "src/content/uploads",
			filename:    "",
			wantURL:     "/uploads/file-58e4709c",
		},
		"media folder unset": {
			mediaFolder: "",
			filename:    "logo.png",
			wantErr:     ErrNotAllowed,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			sch := testSchema()
			sch.MediaFolder = tt.mediaFolder
			dir := t.TempDir()
			s := testStore(t, Options{RootDir: dir, Schema: sch})

			got, err := s.SaveMedia(testContext(t), tt.filename, []byte("pngdata"))

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, got)
			entries, err := os.ReadDir(filepath.Join(dir, tt.mediaFolder))
			require.NoError(t, err)
			require.Len(t, entries, 1)
			assert.Equal(t, path.Base(tt.wantURL), entries[0].Name())
		})
	}
}

func TestLocalGitStore_SaveMedia_Commit(t *testing.T) {
	t.Parallel()
	dir := testGitRepo(t)
	sch := testSchema()
	sch.PublicFolder = ""
	s := testStore(t, Options{RootDir: dir, Schema: sch, AutoCommit: true})

	url, err := s.SaveMedia(testContext(t), "logo.png", []byte("pngdata"))

	require.NoError(t, err)
	assert.Equal(t, "/logo-58e4709c.png", url)
	assert.Equal(t, "src/content/uploads/logo-58e4709c.png", runGit(t, dir, "ls-tree", "-r", "--name-only", "HEAD"))
}

func TestLocalGitStore_SaveMedia_SameName(t *testing.T) {
	dir := t.TempDir()
	s := testStore(t, Options{RootDir: dir})

	for _, content := range []string{"first screenshot", "second screenshot"} {
		url, err := s.SaveMedia(t.Context(), "image.png", []byte(content))
		require.NoError(t, err)
		got, err := s.GetMedia(t.Context(), path.Base(url))
		require.NoError(t, err)
		assert.Equal(t, content, string(got))
	}
	entries, err := os.ReadDir(filepath.Join(dir, "src/content/uploads"))
	require.NoError(t, err)
	assert.Len(t, entries, 2, "neither takes the place of the other")
}

func TestLocalGitStore_GetMedia_NotFound(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "config.yml", "secret")
	s := testStore(t, Options{RootDir: dir})

	for _, name := range []string{"none.png", "../../../config.yml"} {
		_, err := s.GetMedia(t.Context(), name)
		assert.ErrorIs(t, err, ErrNotFound, name)
	}
}
