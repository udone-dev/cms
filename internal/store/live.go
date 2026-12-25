package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// LiveCopy is a copy of the site that has one entry as it is being written, and
// all else as the site does.
type LiveCopy struct {
	store *LocalGitStore
	dir   string

	mu    sync.Mutex
	entry entryKey // the entry written last, or none
}

type entryKey struct{ collection, slug string }

// NewLiveCopy copies the site into dir, in place of what is there.
func (s *LocalGitStore) NewLiveCopy(dir string) (*LiveCopy, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, fmt.Errorf("store: clear the live copy: %w", err)
	}
	if err := s.copySite(dir); err != nil {
		return nil, fmt.Errorf("store: copy the site: %w", err)
	}
	return &LiveCopy{store: s, dir: dir}, nil
}

// Write writes the locales of an entry into the copy. The entry written before,
// if it is another, is again as the site has it, or gone if the site has none:
// it was left unsaved, renamed or deleted.
func (c *LiveCopy) Write(collection, slug string, locales map[string]map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := entryKey{collection, slug}
	if c.entry != key && c.entry != (entryKey{}) {
		if err := c.restore(c.entry); err != nil {
			return err
		}
		c.entry = entryKey{}
	}
	if err := c.addMedia(); err != nil {
		return err
	}
	if err := c.store.writeDraft(c.dir, collection, slug, locales); err != nil {
		return err
	}
	c.entry = key
	return nil
}

func (c *LiveCopy) restore(key entryKey) error {
	col, ok := c.store.schema.Collection(key.collection)
	if !ok {
		return fmt.Errorf("%w: collection %q", ErrNotFound, key.collection)
	}
	for _, locale := range c.store.collectionLocales(col) {
		rel := c.store.entryRelPath(col, locale, key.slug)
		target := filepath.Join(c.dir, filepath.FromSlash(rel))
		content, err := c.store.root.ReadFile(rel)
		if errors.Is(err, fs.ErrNotExist) {
			err = os.Remove(target)
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		} else if err == nil {
			err = os.WriteFile(target, content, 0o644)
		}
		if err != nil {
			return fmt.Errorf("store: restore %s in the live copy: %w", rel, err)
		}
	}
	return nil
}

// addMedia copies the uploads that the copy lacks.
func (c *LiveCopy) addMedia() error {
	folder := cleanSlash(c.store.schema.MediaFolder)
	if folder == "" {
		return nil
	}
	err := fs.WalkDir(c.store.root.FS(), folder, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		target := filepath.Join(c.dir, filepath.FromSlash(name))
		if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		content, err := c.store.root.ReadFile(name)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("store: copy the uploads: %w", err)
	}
	return nil
}
