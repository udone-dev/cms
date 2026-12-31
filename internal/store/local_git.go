package store

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/udone-dev/cms/internal/schema"
)

// Sentinel errors returned by LocalGitStore operations.
var (
	ErrNotFound    = errors.New("store: entry not found")
	ErrNotAllowed  = errors.New("store: operation not allowed")
	ErrInvalidSlug = errors.New("store: invalid slug")
	ErrExists      = errors.New("store: there is an entry of this name already")
	ErrChanged     = errors.New("store: the entry was published by someone else meanwhile")
)

var (
	slugPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	templatePattern = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)
	mediaBadChars   = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// EntrySummary represents one entry in a collection listing.
type EntrySummary struct {
	Slug    string   `json:"slug"`
	Summary string   `json:"summary"`
	Date    string   `json:"date,omitempty"`
	Locales []string `json:"locales"`
}

// Entry holds all locale documents for a single collection entry.
type Entry struct {
	Collection string                    `json:"collection"`
	Slug       string                    `json:"slug"`
	Locales    map[string]map[string]any `json:"locales"`
	// Versions tells, by locale, whether a file is still the one that was read.
	Versions map[string]string `json:"versions,omitempty"`
}

// BuildResult records the outcome of the optional post-save build command.
type BuildResult struct {
	Ran        bool   `json:"ran"`
	OK         bool   `json:"ok"`
	DurationMs int64  `json:"durationMs"`
	Output     string `json:"output,omitempty"`
}

// SaveResult contains the saved entry plus optional Git commit, push, and build status.
type SaveResult struct {
	Entry     Entry       `json:"entry"`
	Commit    string      `json:"commit,omitempty"`
	Pushed    bool        `json:"pushed,omitempty"`
	PushError string      `json:"pushError,omitempty"`
	Build     BuildResult `json:"build"`
	// Versions are those of the files written, by locale.
	Versions map[string]string `json:"versions,omitempty"`
}

// Options configures a LocalGitStore instance.
type Options struct {
	SiteID          string
	RootDir         string
	Schema          *schema.Schema
	AutoCommit      bool
	AutoPush        bool
	BuildCmd        string
	DraftPreviewDir string
	DistRelDir      string
	Logger          *slog.Logger
}

// LocalGitStore persists entries as Markdown/YAML files inside a local site root,
// optionally committing to Git and running a build hook on save.
type LocalGitStore struct {
	root            *os.Root
	rootDir         string
	siteID          string
	schema          *schema.Schema
	autoCommit      bool
	autoPush        bool
	buildCmd        string
	draftPreviewDir string
	distRelDir      string
	logger          *slog.Logger
	mu              sync.Mutex
}

// NewLocalGitStore opens rootDir via os.Root and returns a configured store.
func NewLocalGitStore(opts Options) (*LocalGitStore, error) {
	if opts.RootDir == "" {
		return nil, fmt.Errorf("store: root directory must not be empty")
	}
	if opts.Schema == nil {
		return nil, fmt.Errorf("store: schema must not be nil")
	}
	absRoot, err := filepath.Abs(opts.RootDir)
	if err != nil {
		return nil, fmt.Errorf("store: resolve root dir: %w", err)
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, fmt.Errorf("store: open root dir %q: %w", absRoot, err)
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	siteID := opts.SiteID
	if siteID == "" {
		siteID = "default"
	}
	distRel := cleanSlash(opts.DistRelDir)
	if distRel == "" {
		distRel = "dist"
	}
	return &LocalGitStore{
		root:            root,
		rootDir:         absRoot,
		siteID:          siteID,
		schema:          opts.Schema,
		autoCommit:      opts.AutoCommit,
		autoPush:        opts.AutoPush,
		buildCmd:        strings.TrimSpace(opts.BuildCmd),
		draftPreviewDir: opts.DraftPreviewDir,
		distRelDir:      distRel,
		logger:          logger,
	}, nil
}

// Close releases the underlying os.Root handle.
func (s *LocalGitStore) Close() error {
	return s.root.Close()
}

// ListEntries returns summaries for all Markdown entries in the given collection.
func (s *LocalGitStore) ListEntries(ctx context.Context, collectionName string) ([]EntrySummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	col, ok := s.schema.Collection(collectionName)
	if !ok {
		return nil, fmt.Errorf("%w: collection %q", ErrNotFound, collectionName)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	locales := make(map[string][]string) // that each entry has, by slug, the main one first
	for _, loc := range s.collectionLocales(col) {
		dir := s.entryDir(col, loc)
		files, err := fs.ReadDir(s.root.FS(), dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read collection dir %q: %w", dir, err)
		}
		for _, file := range files {
			if slug, ok := strings.CutSuffix(file.Name(), ".md"); ok && !file.IsDir() {
				locales[slug] = append(locales[slug], loc)
			}
		}
	}

	summaries := make([]EntrySummary, 0, len(locales))
	for slug, present := range locales {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item := EntrySummary{Slug: slug, Summary: slug, Locales: present}
		if raw, err := s.root.ReadFile(s.entryRelPath(col, present[0], slug)); err == nil {
			if fields, _, err := ParseDocument(raw); err == nil {
				item.Summary = renderSummary(col.Summary, fields, slug)
				date, _ := fields["date"].(string)
				item.Date = strings.TrimSpace(date)
			}
		}
		summaries = append(summaries, item)
	}
	slices.SortFunc(summaries, func(a, b EntrySummary) int {
		return cmp.Or(cmp.Compare(b.Date, a.Date), cmp.Compare(a.Slug, b.Slug)) // the newest first
	})
	return summaries, nil
}

// GetEntry loads all existing locale documents for a collection entry.
func (s *LocalGitStore) GetEntry(ctx context.Context, collectionName, slug string) (*Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !slugPattern.MatchString(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
	}
	col, ok := s.schema.Collection(collectionName)
	if !ok {
		return nil, fmt.Errorf("%w: collection %q", ErrNotFound, collectionName)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	result := make(map[string]map[string]any)
	versions := make(map[string]string)
	for _, loc := range s.collectionLocales(col) {
		relPath := s.entryRelPath(col, loc, slug)
		raw, err := s.root.ReadFile(relPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read entry %q: %w", relPath, err)
		}
		versions[loc] = versionOf(raw)
		fields, body, err := ParseDocument(raw)
		if err != nil {
			return nil, fmt.Errorf("parse entry %q: %w", relPath, err)
		}
		fields["body"] = body
		result[loc] = fields
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("%w: %s/%s", ErrNotFound, collectionName, slug)
	}
	return &Entry{
		Collection: collectionName,
		Slug:       slug,
		Locales:    result,
		Versions:   versions,
	}, nil
}

func versionOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

// checkVersion returns ErrChanged if a file is neither of the version from, where
// "" is that there is no file, nor what is to be written, as after a commit that failed.
func (s *LocalGitStore) checkVersion(relPath, from, written string) error {
	current := ""
	raw, err := s.root.ReadFile(relPath)
	if err == nil {
		current = versionOf(raw)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read entry %q: %w", relPath, err)
	}
	if current != from && current != written {
		return fmt.Errorf("%w: %s", ErrChanged, relPath)
	}
	return nil
}

// SaveEntry validates and writes locale documents, runs the build hook before
// committing (rolling back files on build failure), and optionally commits and pushes to Git.
// It writes over no version other than those in from, by locale; for one not in it, over none.
func (s *LocalGitStore) SaveEntry(
	ctx context.Context,
	collectionName, slug string,
	locales map[string]map[string]any,
	from map[string]string,
	create bool,
) (*SaveResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	col, ok := s.schema.Collection(collectionName)
	if !ok {
		return nil, fmt.Errorf("%w: collection %q", ErrNotFound, collectionName)
	}
	if len(locales) == 0 {
		return nil, fmt.Errorf("store: no locale data provided")
	}

	if create && slug == "" && col.Slug != "" {
		primary := s.collectionLocales(col)[0]
		primaryData := locales[primary]
		if primaryData == nil {
			for _, d := range locales {
				primaryData = d
				break
			}
		}
		slug = schema.ExpandSlug(col.Slug, primaryData, "", time.Now())
	}
	if !slugPattern.MatchString(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if create && !col.Create {
		return nil, fmt.Errorf("%w: creating entries in %q is disabled", ErrNotAllowed, collectionName)
	}
	if create {
		for _, loc := range s.collectionLocales(col) {
			if _, err := s.root.Stat(s.entryRelPath(col, loc, slug)); err == nil {
				return nil, fmt.Errorf("%w: %s", ErrExists, slug)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
	}

	if err := s.checkLocales(col, locales); err != nil {
		return nil, err
	}
	sortedLocales := slices.Sorted(maps.Keys(locales))

	// Validate and format every locale before touching disk.
	type preparedWrite struct {
		relPath string
		content []byte
	}
	writes := make([]preparedWrite, 0, len(sortedLocales))
	relPaths := make([]string, 0, len(sortedLocales))
	versions := make(map[string]string, len(sortedLocales))
	for _, loc := range sortedLocales {
		data := locales[loc]
		if err := schema.ValidateEntry(col, data); err != nil {
			return nil, err
		}
		body, _ := data["body"].(string)
		formatted, err := FormatDocument(data, col.Fields, body)
		if err != nil {
			return nil, fmt.Errorf("format %s/%s (%s): %w", collectionName, slug, loc, err)
		}
		relPath := s.entryRelPath(col, loc, slug)
		writes = append(writes, preparedWrite{relPath: relPath, content: formatted})
		relPaths = append(relPaths, relPath)
		versions[loc] = versionOf(formatted)
		if err := s.checkVersion(relPath, from[loc], versions[loc]); err != nil {
			return nil, err
		}
	}

	if err := s.checkNoMerge(ctx); err != nil {
		return nil, err
	}
	snaps, err := s.snapshotFiles(relPaths)
	if err != nil {
		return nil, err
	}
	for _, w := range writes {
		if err := writeFile(s.root, w.relPath, w.content); err != nil {
			return nil, errors.Join(err, s.restoreSnapshots(snaps))
		}
	}

	build := s.buildOrRestore(ctx, snaps)
	if build.Ran && !build.OK {
		s.logger.Info("entry save aborted: build failed",
			"site_id", s.siteID,
			"collection", collectionName,
			"slug", slug,
			"build_ok", false,
		)
		return &SaveResult{
			Entry: Entry{
				Collection: collectionName,
				Slug:       slug,
				Locales:    locales,
			},
			Build: build,
		}, nil
	}

	commitSHA, pushed, pushErrMsg, err := s.commitAndPush(ctx, stageWritten, relPaths, fmt.Sprintf("cms(%s): update %s", collectionName, slug))
	if err != nil {
		return nil, errors.Join(err, s.rollBack(ctx, snaps, relPaths, build))
	}

	s.logger.Info("entry saved",
		"site_id", s.siteID,
		"collection", collectionName,
		"slug", slug,
		"commit", commitSHA,
		"pushed", pushed,
		"build_ran", build.Ran,
		"build_ok", build.OK,
	)

	return &SaveResult{
		Entry: Entry{
			Collection: collectionName,
			Slug:       slug,
			Locales:    locales,
		},
		Commit:    commitSHA,
		Pushed:    pushed,
		PushError: pushErrMsg,
		Build:     build,
		Versions:  versions,
	}, nil
}

// DeleteEntry removes all existing locale files for a collection entry, runs the
// build hook before committing, and optionally commits and pushes the deletion to
// Git. The files are put back if the build or the commit fails.
func (s *LocalGitStore) DeleteEntry(ctx context.Context, collectionName, slug string) (*SaveResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !slugPattern.MatchString(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
	}
	col, ok := s.schema.Collection(collectionName)
	if !ok {
		return nil, fmt.Errorf("%w: collection %q", ErrNotFound, collectionName)
	}
	if !col.Delete {
		return nil, fmt.Errorf("%w: deleting entries in %q is disabled", ErrNotAllowed, collectionName)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var removed []string
	var candidates []string
	for _, loc := range s.collectionLocales(col) {
		candidates = append(candidates, s.entryRelPath(col, loc, slug))
	}
	if err := s.checkNoMerge(ctx); err != nil {
		return nil, err
	}
	snaps, err := s.snapshotFiles(candidates)
	if err != nil {
		return nil, err
	}
	for _, relPath := range candidates {
		if err := s.root.Remove(relPath); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, errors.Join(fmt.Errorf("remove %q: %w", relPath, err), s.restoreSnapshots(snaps))
		}
		removed = append(removed, relPath)
	}
	if len(removed) == 0 {
		return nil, fmt.Errorf("%w: %s/%s", ErrNotFound, collectionName, slug)
	}

	build := s.buildOrRestore(ctx, snaps)
	if build.Ran && !build.OK {
		s.logger.Info("entry delete aborted: build failed",
			"site_id", s.siteID,
			"collection", collectionName,
			"slug", slug,
			"build_ok", false,
		)
		return &SaveResult{
			Entry: Entry{Collection: collectionName, Slug: slug},
			Build: build,
		}, nil
	}

	commitSHA, pushed, pushErrMsg, err := s.commitAndPush(ctx, stageRemoved, removed, fmt.Sprintf("cms(%s): delete %s", collectionName, slug))
	if err != nil {
		return nil, errors.Join(err, s.rollBack(ctx, snaps, removed, build))
	}

	s.logger.Info("entry deleted",
		"site_id", s.siteID,
		"collection", collectionName,
		"slug", slug,
		"commit", commitSHA,
		"pushed", pushed,
		"build_ran", build.Ran,
		"build_ok", build.OK,
	)

	return &SaveResult{
		Entry:     Entry{Collection: collectionName, Slug: slug},
		Commit:    commitSHA,
		Pushed:    pushed,
		PushError: pushErrMsg,
		Build:     build,
	}, nil
}

// SaveMedia writes an uploaded media file under schema.MediaFolder and returns its public URL path.
func (s *LocalGitStore) SaveMedia(ctx context.Context, filename string, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.schema.MediaFolder == "" {
		return "", fmt.Errorf("%w: media_folder is not configured", ErrNotAllowed)
	}
	base := strings.TrimRight(path.Base(strings.ReplaceAll(filename, "\\", "/")), ".")
	ext := strings.TrimSuffix(mediaBadChars.ReplaceAllString(path.Ext(base), ""), ".") // no dot alone, as of photo.写真
	stem := strings.Trim(mediaBadChars.ReplaceAllString(strings.TrimSuffix(base, path.Ext(base)), "-"), "-.")
	stem = cmp.Or(stem, "file") // as of 写真.png

	// Of a name for its content: screenshots are all image.png, and the second
	// would take the place of the first.
	safe := fmt.Sprintf("%s-%.4x%s", stem, sha256.Sum256(data), ext)

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkNoMerge(ctx); err != nil {
		return "", err
	}
	relPath := path.Join(cleanSlash(s.schema.MediaFolder), safe)
	if err := writeFile(s.root, relPath, data); err != nil {
		return "", err
	}

	if s.autoCommit && s.hasGitDir() {
		if _, err := s.gitCommit(ctx, stageWritten, []string{relPath}, fmt.Sprintf("cms(media): upload %s", safe)); err != nil {
			return "", err
		}
	}

	publicFolder := cleanSlash(s.schema.PublicFolder)
	if publicFolder == "" {
		return "/" + safe, nil
	}
	return "/" + strings.TrimLeft(path.Join(publicFolder, safe), "/"), nil
}

// GetMedia reads an uploaded file by its name.
func (s *LocalGitStore) GetMedia(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.schema.MediaFolder == "" || path.Base(name) != name {
		return nil, fmt.Errorf("%w: media %q", ErrNotFound, name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.root.ReadFile(path.Join(cleanSlash(s.schema.MediaFolder), name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: media %q", ErrNotFound, name)
	}
	return data, err
}

func (s *LocalGitStore) collectionLocales(col *schema.Collection) []string {
	if col.I18n && len(s.schema.I18n.Locales) > 0 {
		out := make([]string, 0, len(s.schema.I18n.Locales))
		if s.schema.I18n.DefaultLocale != "" {
			out = append(out, s.schema.I18n.DefaultLocale)
		}
		for _, loc := range s.schema.I18n.Locales {
			if loc != s.schema.I18n.DefaultLocale {
				out = append(out, loc)
			}
		}
		return out
	}
	return []string{"default"}
}

// checkLocales reports a locale that col does not have. A locale names a folder,
// so one that comes with a request may not be taken as it is.
func (s *LocalGitStore) checkLocales(col *schema.Collection, locales map[string]map[string]any) error {
	allowed := s.collectionLocales(col)
	for loc := range locales {
		if !slices.Contains(allowed, loc) {
			return fmt.Errorf("store: unsupported locale %q for collection %q", loc, col.Name)
		}
	}
	return nil
}

func (s *LocalGitStore) entryDir(col *schema.Collection, locale string) string {
	folder := cleanSlash(col.Folder)
	if col.I18n && len(s.schema.I18n.Locales) > 0 {
		return path.Join(folder, locale)
	}
	return folder
}

func (s *LocalGitStore) entryRelPath(col *schema.Collection, locale, slug string) string {
	return path.Join(s.entryDir(col, locale), slug+".md")
}

// writeFile writes a file and the directories it is in, none of them outside root.
func writeFile(root *os.Root, relPath string, data []byte) error {
	dir := path.Dir(relPath)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %q: %w", dir, err)
	}
	if err := root.WriteFile(relPath, data, 0o644); err != nil {
		return fmt.Errorf("write %q: %w", relPath, err)
	}
	return nil
}

func (s *LocalGitStore) hasGitDir() bool {
	_, err := s.root.Stat(".git")
	return err == nil
}

type fileSnapshot struct {
	relPath string
	existed bool
	data    []byte
}

func (s *LocalGitStore) snapshotFiles(relPaths []string) ([]fileSnapshot, error) {
	snaps := make([]fileSnapshot, 0, len(relPaths))
	for _, relPath := range relPaths {
		data, err := s.root.ReadFile(relPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				snaps = append(snaps, fileSnapshot{relPath: relPath, existed: false})
				continue
			}
			return nil, fmt.Errorf("snapshot %q: %w", relPath, err)
		}
		snaps = append(snaps, fileSnapshot{relPath: relPath, existed: true, data: data})
	}
	return snaps, nil
}

func (s *LocalGitStore) restoreSnapshots(snaps []fileSnapshot) error {
	var joined error
	for _, snap := range snaps {
		if snap.existed {
			if err := s.root.WriteFile(snap.relPath, snap.data, 0o644); err != nil {
				joined = errors.Join(joined, fmt.Errorf("restore %q: %w", snap.relPath, err))
			}
			continue
		}
		if err := s.root.Remove(snap.relPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			joined = errors.Join(joined, fmt.Errorf("remove rolled-back %q: %w", snap.relPath, err))
		}
	}
	return joined
}

// buildOrRestore builds the site, and puts the files of snaps back if that fails.
func (s *LocalGitStore) buildOrRestore(ctx context.Context, snaps []fileSnapshot) BuildResult {
	build := s.runBuildIn(ctx, s.rootDir)
	if build.Ran && !build.OK {
		if err := s.restoreSnapshots(snaps); err != nil {
			s.logger.Warn("rollback files after build failure failed", "err", err)
		}
	}
	return build
}

// finishLimit is how long a commit with its push, or its undoing, may take once whoever asked for
// it has left: a hook that hangs must not keep the store locked for ever.
const finishLimit = 5 * time.Minute

// rollBack undoes a change of relPaths that Git did not commit, in the built site
// too if it was built with the change.
func (s *LocalGitStore) rollBack(ctx context.Context, snaps []fileSnapshot, relPaths []string, build BuildResult) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishLimit) // half undone is worse than late
	defer cancel()
	err := errors.Join(s.restoreSnapshots(snaps), s.unstage(ctx, relPaths))
	if build.Ran {
		if again := s.runBuildIn(ctx, s.rootDir); !again.OK {
			s.logger.Warn("build after rollback failed", "output", again.Output)
		}
	}
	return err
}

func (s *LocalGitStore) commitAndPush(ctx context.Context, stage stageCommand, relPaths []string, message string) (commitSHA string, pushed bool, pushErrMsg string, err error) {
	if !s.autoCommit || !s.hasGitDir() {
		return "", false, "", nil
	}
	// Whoever asked may leave meanwhile, and a commit that is made must not be taken
	// for one that failed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishLimit)
	defer cancel()
	sha, err := s.gitCommit(ctx, stage, relPaths, message)
	if err != nil {
		return "", false, "", err
	}
	if s.autoPush && sha != "" {
		if out, pErr := s.gitPushCurrentBranch(ctx); pErr != nil {
			pushErrMsg = cmp.Or(strings.TrimSpace(out), pErr.Error())
			s.logger.Warn("push failed", "commit", sha, "err", pushErrMsg)
			return sha, false, pushErrMsg, nil
		}
		return sha, true, "", nil
	}
	return sha, false, "", nil
}

func (s *LocalGitStore) gitPushCurrentBranch(ctx context.Context) (string, error) {
	if _, err := s.execGit(ctx, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); err == nil {
		return s.execGit(ctx, "push")
	}
	branchOut, err := s.execGit(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return branchOut, err
	}
	branch := strings.TrimSpace(branchOut)
	if branch == "" || branch == "HEAD" {
		return "", fmt.Errorf("cannot push detached HEAD")
	}
	return s.execGit(ctx, "push", "-u", "origin", branch)
}

// stageCommand is the Git command that stages what became of files.
type stageCommand string

const (
	stageWritten stageCommand = "add"
	stageRemoved stageCommand = "rm --cached --quiet --ignore-unmatch" // Git may not know the file
)

// gitCommit commits relPaths and nothing else, whatever is staged beside them. It
// returns "" if Git has them so already.
func (s *LocalGitStore) gitCommit(ctx context.Context, stage stageCommand, relPaths []string, message string) (string, error) {
	if out, err := s.execGit(ctx, slices.Concat(strings.Fields(string(stage)), []string{"--"}, relPaths)...); err != nil {
		return "", fmt.Errorf("git %s: %s: %w", stage, strings.TrimSpace(out), err)
	}

	// Of the paths, commit takes only those that Git knows.
	var changed []string
	for _, relPath := range relPaths {
		_, err := s.execGit(ctx, "diff", "--cached", "--quiet", "--", relPath)
		if err == nil {
			continue
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return "", fmt.Errorf("git diff --cached: %w", err)
		}
		changed = append(changed, relPath)
	}
	if len(changed) == 0 {
		return "", nil
	}

	if out, err := s.execGit(ctx, slices.Concat([]string{"commit", "-m", message, "--"}, changed)...); err != nil {
		return "", fmt.Errorf("git commit: %s: %w", strings.TrimSpace(out), err)
	}
	sha, err := s.execGit(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse: %w", err)
	}
	return strings.TrimSpace(sha), nil
}

// checkNoMerge refuses a change that is to be committed during a merge: Git commits
// no files alone then, and to stage them would replace what the merge has of them.
func (s *LocalGitStore) checkNoMerge(ctx context.Context) error {
	if !s.autoCommit || !s.hasGitDir() {
		return nil
	}
	for _, head := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD"} {
		if _, err := s.execGit(ctx, "rev-parse", "--quiet", "--verify", head); err == nil {
			return fmt.Errorf("%w: finish the merge or cherry-pick in the site's repository first", ErrNotAllowed)
		}
	}
	return nil
}

// unstage takes relPaths out of the next commit.
func (s *LocalGitStore) unstage(ctx context.Context, relPaths []string) error {
	if out, err := s.execGit(ctx, slices.Concat([]string{"reset", "--quiet", "--"}, relPaths)...); err != nil {
		return fmt.Errorf("git reset: %s: %w", strings.TrimSpace(out), err)
	}
	return nil
}

func (s *LocalGitStore) execGit(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = s.rootDir
	cmd.WaitDelay = 5 * time.Second // a hook may outlive Git and hold its output open
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// PreviewDraft builds the site in an isolated temporary workspace with the draft
// overlaid, copying the built output into DraftPreviewDir without touching live files.
func (s *LocalGitStore) PreviewDraft(
	ctx context.Context,
	collectionName, slug string,
	locales map[string]map[string]any,
) (BuildResult, error) {
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	if s.buildCmd == "" {
		return BuildResult{}, fmt.Errorf("%w: build command is not configured", ErrNotAllowed)
	}
	if s.draftPreviewDir == "" {
		return BuildResult{}, fmt.Errorf("%w: draft preview dir is not configured", ErrNotAllowed)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tmpDir, err := os.MkdirTemp("", "udonecms-build-*")
	if err != nil {
		return BuildResult{}, fmt.Errorf("store: create temp build dir: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(tmpDir); rmErr != nil {
			s.logger.Warn("remove temp build dir failed", "dir", tmpDir, "err", rmErr)
		}
	}()

	if err := s.copySite(tmpDir); err != nil {
		return BuildResult{}, fmt.Errorf("store: copy site to temp dir: %w", err)
	}
	if err := s.writeDraft(tmpDir, collectionName, slug, locales); err != nil {
		return BuildResult{}, err
	}

	build := s.runBuildIn(ctx, tmpDir)
	if !build.OK {
		return build, nil
	}

	builtDist := filepath.Join(tmpDir, filepath.FromSlash(s.distRelDir))
	if err := os.RemoveAll(s.draftPreviewDir); err != nil {
		return build, fmt.Errorf("store: clear draft preview dir: %w", err)
	}
	if err := copyDirFiltered(builtDist, s.draftPreviewDir, nil); err != nil {
		return build, fmt.Errorf("store: copy built draft preview: %w", err)
	}
	return build, nil
}

// copySite copies the site to dir, without what is made from it or is Git's.
func (s *LocalGitStore) copySite(dir string) error {
	return copyDirFiltered(s.rootDir, dir, map[string]bool{".git": true, "node_modules": true, s.distRelDir: true})
}

// writeDraft writes the locales of an entry into dir, a copy of the site.
func (s *LocalGitStore) writeDraft(dir, collectionName, slug string, locales map[string]map[string]any) (retErr error) {
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
	}
	col, ok := s.schema.Collection(collectionName)
	if !ok {
		return fmt.Errorf("%w: collection %q", ErrNotFound, collectionName)
	}
	if err := s.checkLocales(col, locales); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("store: write draft: %w", err)
	}
	defer func() { retErr = errors.Join(retErr, root.Close()) }()
	for loc, data := range locales {
		if err := schema.ValidateEntry(col, data); err != nil {
			return err
		}
		body, _ := data["body"].(string)
		formatted, err := FormatDocument(data, col.Fields, body)
		if err != nil {
			return fmt.Errorf("store: format %s/%s (%s): %w", collectionName, slug, loc, err)
		}
		if err := writeFile(root, s.entryRelPath(col, loc, slug), formatted); err != nil {
			return fmt.Errorf("store: write draft: %w", err)
		}
	}
	return nil
}

func (s *LocalGitStore) runBuildIn(ctx context.Context, dir string) BuildResult {
	if s.buildCmd == "" {
		return BuildResult{Ran: false}
	}
	start := time.Now()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "pwsh", "-NoProfile", "-Command", s.buildCmd)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", s.buildCmd)
	}
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return BuildResult{
		Ran:        true,
		OK:         err == nil,
		DurationMs: time.Since(start).Milliseconds(),
		Output:     strings.TrimSpace(buf.String()),
	}
}

func copyDirFiltered(src, dst string, skip map[string]bool) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		if skip[top] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Skip SQLite database files inside root when cloning into temp workspace.
		if strings.HasSuffix(d.Name(), ".db") || strings.HasSuffix(d.Name(), ".db-wal") || strings.HasSuffix(d.Name(), ".db-shm") {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func renderSummary(tmpl string, fields map[string]any, fallback string) string {
	rendered := templatePattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		key := templatePattern.FindStringSubmatch(match)[1]
		if key == "slug" {
			return fallback
		}
		if v, ok := fields[key]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	})
	return cmp.Or(strings.TrimSpace(rendered), fallback)
}

func cleanSlash(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.Trim(path.Clean(p), "/")
	if p == "." {
		return ""
	}
	return p
}
