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

// NewLiveCopy copies the site into dir, in place of what is there. Uploads go
// into the copy too until it is closed.
func (s *LocalGitStore) NewLiveCopy(dir string) (*LiveCopy, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, fmt.Errorf("store: clear the live copy: %w", err)
	}
	if err := s.copySite(dir); err != nil {
		return nil, fmt.Errorf("store: copy the site: %w", err)
	}
	c := &LiveCopy{store: s, dir: dir}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.live = c
	return c, nil
}

// Close removes the copy.
func (c *LiveCopy) Close() error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	c.store.live = nil
	return os.RemoveAll(c.dir)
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

// addMedia writes an upload into the copy.
func (c *LiveCopy) addMedia(rel string, data []byte) error {
	target := filepath.Join(c.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}
