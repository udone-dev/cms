package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// ErrNotPublished is returned for a change that did not reach the remote. It is
// undone: the site is as before, and the draft stays.
var ErrNotPublished = errors.New("not published")

// Remote is the branch that a site's content is published to. A store with one
// has a clone of its own as its root, which is what the branch is: a change is
// published to the branch or not made at all.
type Remote struct {
	URL    string
	Branch string
	// Committer is the email address in the commits.
	Committer string
	// Env is the environment that lets git reach the URL.
	Env func(ctx context.Context) ([]string, error)
}

func (r *Remote) git(ctx context.Context, dir string, args ...string) (string, error) {
	env, err := r.Env(ctx)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %s: %w", args[0], strings.TrimSpace(string(out)), err)
	}
	return string(out), nil
}

// Clone clones the branch into dir, unless it is there already.
func (r *Remote) Clone(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Under another name until it is whole.
	partial := dir + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if _, err := r.git(ctx, filepath.Dir(dir), "clone", "--quiet", "--depth", "1", "--branch", r.Branch, r.URL, partial); err != nil {
		return err
	}
	for _, setting := range [][2]string{
		{"user.name", "UdoneCMS"},
		{"user.email", r.Committer},
		{"core.autocrlf", "false"},
	} {
		if _, err := r.git(ctx, partial, "config", setting[0], setting[1]); err != nil {
			return err
		}
	}
	return os.Rename(partial, dir)
}

// Sync makes the site as the remote's branch is.
func (s *LocalGitStore) Sync(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pull(ctx)
}

// pull is Sync, with mu held. Uploads that no entry has yet are in no commit, and
// stay.
func (s *LocalGitStore) pull(ctx context.Context) error {
	if s.remote == nil {
		return nil
	}
	if _, err := s.remote.git(ctx, s.rootDir, "fetch", "--quiet", "origin", s.remote.Branch); err != nil {
		return err
	}
	before, err := s.gitOutput(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	after, err := s.gitOutput(ctx, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return err
	}
	if before == after {
		return nil
	}
	changed, err := s.gitOutput(ctx, "diff", "--name-only", "--no-renames", "-z", before, after)
	if err != nil {
		return err
	}
	// Forced, for what a run that was killed while it published has left.
	if _, err := s.gitOutput(ctx, "checkout", "--quiet", "--force", "-B", s.remote.Branch, "FETCH_HEAD"); err != nil {
		return err
	}
	if s.live != nil {
		if err := s.live.refresh(splitNUL(changed)); err != nil {
			s.logger.Warn("the live page is not up to date with the branch", "err", err)
		}
	}
	return nil
}

// publish commits the files, and the uploads their content has, and pushes them.
// If that fails the commit is gone again; the files are the caller's to restore.
func (s *LocalGitStore) publish(ctx context.Context, relPaths []string, message string) (string, error) {
	uploads, err := s.newUploadsIn(ctx, relPaths)
	if err != nil {
		return "", err
	}
	before, err := s.gitOutput(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	sha, err := s.gitCommit(ctx, append(uploads, relPaths...), message)
	if err != nil || sha == "" {
		return "", errors.Join(err, s.uncommit(ctx, before))
	}
	if _, err := s.remote.git(ctx, s.rootDir, "push", "--quiet", "origin", "HEAD:refs/heads/"+s.remote.Branch); err != nil {
		s.logger.Error("push failed", "site_id", s.siteID, "err", err)
		return "", errors.Join(ErrNotPublished, s.uncommit(ctx, before))
	}
	return s.gitOutput(ctx, "rev-parse", "HEAD")
}

// uncommit takes commits and what is staged back, and leaves the files.
func (s *LocalGitStore) uncommit(ctx context.Context, before string) error {
	// Also when the request was given up, as that may be why.
	_, err := s.gitOutput(context.WithoutCancel(ctx), "reset", "--quiet", "--mixed", before)
	return err
}

// newUploadsIn is the uploads in no commit yet that the files have the URL of.
func (s *LocalGitStore) newUploadsIn(ctx context.Context, relPaths []string) ([]string, error) {
	folder := cleanSlash(s.schema.MediaFolder)
	if folder == "" {
		return nil, nil
	}
	listed, err := s.gitOutput(ctx, "ls-files", "--others", "-z", "--", folder)
	if err != nil {
		return nil, err
	}
	var used []string
	for _, upload := range splitNUL(listed) {
		publicURL := []byte(s.mediaURL(path.Base(upload)))
		for _, rel := range relPaths {
			content, err := s.root.ReadFile(rel)
			if errors.Is(err, os.ErrNotExist) {
				continue // an entry being deleted
			}
			if err != nil {
				return nil, err
			}
			if bytes.Contains(content, publicURL) {
				used = append(used, upload)
				break
			}
		}
	}
	return used, nil
}

// gitOutput is what git prints, which execGit mixes with what it warns of.
func (s *LocalGitStore) gitOutput(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = s.rootDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %s: %w", args[0], strings.TrimSpace(stderr.String()), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func splitNUL(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == 0 })
}
