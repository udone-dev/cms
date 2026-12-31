package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/udone-dev/cms/internal/schema"
)

func TestLocalGitStore_PreviewDraft_Isolated(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	previewDir := filepath.Join(t.TempDir(), "draft-dist")
	const live = "---\ntitle: LIVE\n---\n\nLive body.\n"
	writeTestFile(t, root, companyJA, live)
	writeTestFile(t, root, "dist/live.html", "built from live")
	writeTestFile(t, previewDir, "stale.html", "of an earlier draft")

	buildCmd := `mkdir -p dist && cp src/content/company/ja/index.md dist/index.html`
	if runtime.GOOS == "windows" {
		buildCmd = `New-Item -ItemType Directory -Force dist | Out-Null; Copy-Item src/content/company/ja/index.md dist/index.html`
	}
	s := testStore(t, Options{
		RootDir:         root,
		BuildCmd:        buildCmd,
		DraftPreviewDir: previewDir,
		DistRelDir:      "dist",
	})

	build, err := s.PreviewDraft(testContext(t), "company", "index", map[string]map[string]any{
		"ja": {"title": "DRAFT_ONLY", "body": "Draft body."},
	})

	require.NoError(t, err)
	assert.True(t, build.Ran)
	assert.True(t, build.OK, build.Output)
	assert.Contains(t, readTestFile(t, previewDir, "index.html"), "DRAFT_ONLY")
	assert.NoFileExists(t, filepath.Join(previewDir, "live.html"))
	assert.NoFileExists(t, filepath.Join(previewDir, "stale.html"))
	assert.Equal(t, live, readTestFile(t, root, companyJA))
	assert.Equal(t, "built from live", readTestFile(t, root, "dist/live.html"))
}

func TestLocalGitStore_PreviewDraft_BuildFailureKeepsLastPreview(t *testing.T) {
	t.Parallel()
	previewDir := t.TempDir()
	writeTestFile(t, previewDir, "index.html", "last preview")
	s := testStore(t, Options{RootDir: t.TempDir(), BuildCmd: "exit 1", DraftPreviewDir: previewDir})

	build, err := s.PreviewDraft(testContext(t), "posts", "a", post("Draft"))

	require.NoError(t, err)
	assert.True(t, build.Ran)
	assert.False(t, build.OK)
	assert.Equal(t, "last preview", readTestFile(t, previewDir, "index.html"))
}

func TestLocalGitStore_PreviewDraft_Rejected(t *testing.T) {
	tests := map[string]struct {
		noBuildCmd   bool
		noPreviewDir bool
		collection   string
		slug         string
		locales      map[string]map[string]any
		wantErr      error  // when there is a sentinel
		wantText     string // when there is none
	}{
		"no build command": {
			noBuildCmd: true,
			collection: "posts",
			slug:       "a",
			locales:    post("Draft"),
			wantErr:    ErrNotAllowed,
		},
		"no preview dir": {
			noPreviewDir: true,
			collection:   "posts",
			slug:         "a",
			locales:      post("Draft"),
			wantErr:      ErrNotAllowed,
		},
		"invalid slug": {
			collection: "posts",
			slug:       "../../a",
			locales:    post("Draft"),
			wantErr:    ErrInvalidSlug,
		},
		"unknown collection": {
			collection: "unknown",
			slug:       "a",
			locales:    post("Draft"),
			wantErr:    ErrNotFound,
		},
		"missing required field": {
			collection: "posts",
			slug:       "a",
			locales:    post(""),
			wantErr:    schema.ErrValidation,
		},
		"locale that leads out of the site": {
			collection: "company",
			slug:       "index",
			locales:    map[string]map[string]any{"../../../../outside": {"title": "OUT"}},
			wantText:   "unsupported locale",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			opts := Options{RootDir: t.TempDir(), BuildCmd: "exit 1", DraftPreviewDir: t.TempDir()}
			if tt.noBuildCmd {
				opts.BuildCmd = ""
			}
			if tt.noPreviewDir {
				opts.DraftPreviewDir = ""
			}
			s := testStore(t, opts)

			_, err := s.PreviewDraft(testContext(t), tt.collection, tt.slug, tt.locales)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			assert.ErrorContains(t, err, tt.wantText)
		})
	}
}

func TestLocalGitStore_writeDraft_FolderOutsideCopy(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "copy")
	require.NoError(t, os.Mkdir(dir, 0o755))
	sch := testSchema()
	sch.Collections[1].Folder = "../outside"
	s := testStore(t, Options{RootDir: t.TempDir(), Schema: sch})

	err := s.writeDraft(dir, "posts", "a", post("Draft"))

	assert.Error(t, err)
	assert.NoDirExists(t, filepath.Join(parent, "outside"))
}

func TestLocalGitStore_copySite(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"src/index.md",
		"src/dist/kept.md",
		".git/HEAD",
		"node_modules/a/index.js",
		"dist/index.html",
		"cms.db",
		"cms.db-wal",
		"cms.db-shm",
	} {
		writeTestFile(t, root, rel, rel)
	}
	s := testStore(t, Options{RootDir: root})
	dst := t.TempDir()

	require.NoError(t, s.copySite(dst))

	assert.Equal(t, "src/index.md", readTestFile(t, dst, "src/index.md"))
	assert.Equal(t, "src/dist/kept.md", readTestFile(t, dst, "src/dist/kept.md"))
	entries, err := os.ReadDir(dst)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "only src")
}
