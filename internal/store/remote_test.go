package store

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// remoteSite is a store with a branch that others push to as well.
type remoteSite struct {
	store   *LocalGitStore
	root    string // the store's clone
	others  string // someone else's
	offline error
}

func testRemoteSite(tb testing.TB) *remoteSite {
	tb.Helper()
	site := &remoteSite{others: testGitRepo(tb), root: filepath.Join(tb.TempDir(), "sites", "acme")}
	bare := filepath.Join(tb.TempDir(), "acme.git")
	git(tb, site.others, "init", "--bare", "-b", "main", bare)
	seedCompanyEntry(tb, site.others)
	git(tb, site.others, "remote", "add", "origin", bare)
	site.push(tb, "seed")
	remote := &Remote{
		URL: bare, Branch: "main", Committer: "udonecms@example.com",
		Env: func(context.Context) ([]string, error) { return nil, site.offline },
	}
	require.NoError(tb, remote.Clone(tb.Context(), site.root))
	require.NoError(tb, remote.Clone(tb.Context(), site.root), "a clone that is there is used")
	s, err := NewLocalGitStore(Options{RootDir: site.root, Schema: testSchema(), Remote: remote})
	require.NoError(tb, err)
	tb.Cleanup(func() { assert.NoError(tb, s.Close()) })
	site.store = s
	return site
}

func git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(tb, err, "git %v: %s", args, string(out))
	return string(out)
}

func (r *remoteSite) push(tb testing.TB, message string) {
	tb.Helper()
	git(tb, r.others, "add", "-A")
	git(tb, r.others, "commit", "-m", message)
	git(tb, r.others, "push", "-u", "origin", "main")
}

// published is a file as the branch has it.
func (r *remoteSite) published(tb testing.TB, name string) string {
	tb.Helper()
	git(tb, r.others, "pull", "--ff-only")
	content, err := os.ReadFile(filepath.Join(r.others, name))
	require.NoError(tb, err)
	return string(content)
}

func company(title string) map[string]map[string]any {
	return map[string]map[string]any{"ja": {"title": title, "body": "本文"}}
}

func TestRemote_Publish(t *testing.T) {
	site := testRemoteSite(t)
	require.NoError(t, os.WriteFile(filepath.Join(site.others, "README.md"), []byte("theirs"), 0o644))
	site.push(t, "a change from elsewhere")

	res, err := site.store.SaveEntry(t.Context(), "company", "index", company("新しい"), false)

	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Len(t, res.Commit, 40)
	assert.Contains(t, site.published(t, "src/content/company/ja/index.md"), "title: 新しい")
	assert.FileExists(t, filepath.Join(site.root, "README.md"), "and has what was pushed before")

	res, err = site.store.SaveEntry(t.Context(), "company", "index", company("新しい"), false)
	require.NoError(t, err)
	assert.Empty(t, res.Commit, "the same again is no commit")
}

func TestRemote_NotPublished(t *testing.T) {
	site := testRemoteSite(t)
	entry := filepath.Join(site.root, "src/content/company/ja/index.md")
	before, err := os.ReadFile(entry)
	require.NoError(t, err)
	url, err := site.store.SaveMedia(t.Context(), "pic.png", []byte("picture"))
	require.NoError(t, err)
	asked := 0
	env := site.store.remote.Env
	// The branch can be read, and then not written.
	site.store.remote.Env = func(ctx context.Context) ([]string, error) {
		if asked++; asked == 2 {
			return nil, errors.New("offline")
		}
		return env(ctx)
	}

	_, err = site.store.SaveEntry(t.Context(), "company", "index", company("![]("+url+")"), false)

	require.ErrorIs(t, err, ErrNotPublished)
	after, err := os.ReadFile(entry)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "the entry is as before")
	assert.Equal(t, git(t, site.root, "rev-parse", "origin/main"), git(t, site.root, "rev-parse", "HEAD"), "and so is the branch")
	assert.FileExists(t, filepath.Join(site.root, "src/content", url), "the upload is there for the next try")

	_, err = site.store.SaveEntry(t.Context(), "company", "index", company("![]("+url+")"), false)
	require.NoError(t, err)
	assert.Equal(t, "picture", site.published(t, filepath.Join("src/content", url)))
}

func TestRemote_Offline(t *testing.T) {
	site := testRemoteSite(t)
	site.offline = errors.New("offline")

	_, err := site.store.SaveEntry(t.Context(), "company", "index", company("新しい"), false)

	require.ErrorIs(t, err, ErrNotPublished)
	entry, err := site.store.GetEntry(t.Context(), "company", "index")
	require.NoError(t, err)
	assert.Equal(t, "株式会社FOALK", entry.Locales["ja"]["title"])
}

func TestRemote_Uploads(t *testing.T) {
	site := testRemoteSite(t)
	first, err := site.store.SaveMedia(t.Context(), "pic.png", []byte("one"))
	require.NoError(t, err)
	second, err := site.store.SaveMedia(t.Context(), "pic.png", []byte("another"))
	require.NoError(t, err)
	require.NotEqual(t, first, second, "neither takes the place of the other")

	_, err = site.store.SaveEntry(t.Context(), "company", "index", company("![]("+second+")"), false)

	require.NoError(t, err)
	assert.Equal(t, "another", site.published(t, filepath.Join("src/content", second)))
	assert.NoFileExists(t, filepath.Join(site.others, "src/content", first), "no entry that is published has it")
}

func TestRemote_Sync(t *testing.T) {
	site := testRemoteSite(t)
	dir := filepath.Join(t.TempDir(), "live")
	live, err := site.store.NewLiveCopy(dir)
	require.NoError(t, err)
	require.NoError(t, live.Write("ann", "company", "index", company("Ann writes")))
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(site.others, name), []byte(content), 0o644))
	}
	write("src/content/company/ja/index.md", "---\ntitle: Theirs\n---\n")
	write("page.tsx", "new")
	require.NoError(t, os.Remove(filepath.Join(site.others, "src/content/company/en/index.md")))
	require.NoError(t, os.MkdirAll(filepath.Join(site.others, "src/content/posts"), 0o755))
	write("src/content/posts/a.md", "---\ntitle: A\n---\n")
	site.push(t, "changes")

	require.NoError(t, site.store.Sync(t.Context()))

	entry, err := site.store.GetEntry(t.Context(), "company", "index")
	require.NoError(t, err)
	assert.Equal(t, "Theirs", entry.Locales["ja"]["title"])
	assert.FileExists(t, filepath.Join(dir, "page.tsx"))
	assert.FileExists(t, filepath.Join(dir, "src/content/posts/a.md"))
	typed, err := os.ReadFile(filepath.Join(dir, "src/content/company/ja/index.md"))
	require.NoError(t, err)
	assert.Contains(t, string(typed), "Ann writes", "what is being written stays")
}

func TestLiveCopy_SeveralWriters(t *testing.T) {
	site := testRemoteSite(t)
	dir := filepath.Join(t.TempDir(), "live")
	live, err := site.store.NewLiveCopy(dir)
	require.NoError(t, err)
	title := func() string {
		content, err := os.ReadFile(filepath.Join(dir, "src/content/company/ja/index.md"))
		require.NoError(t, err)
		return string(content)
	}
	post := map[string]map[string]any{"default": {"title": "Post"}}

	require.NoError(t, live.Write("ann", "company", "index", company("Typed")))
	require.NoError(t, live.Write("bob", "company", "index", company("Typed")))
	require.NoError(t, live.Write("ann", "posts", "a", post))
	assert.Contains(t, title(), "Typed", "Bob still has it open")

	require.NoError(t, live.Write("bob", "posts", "b", post))
	assert.NotContains(t, title(), "Typed")
	assert.FileExists(t, filepath.Join(dir, "src/content/posts/a.md"), "Ann's is not Bob's to undo")
}
