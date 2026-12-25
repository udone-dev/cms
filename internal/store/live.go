package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// LiveCopy is a copy of the site that has the entry that each person writes as it
// is being written, and all else as the site does.
type LiveCopy struct {
	store *LocalGitStore
	dir   string

	mu      sync.Mutex
	entries map[string]entryKey // the entry each writer wrote last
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
	c := &LiveCopy{store: s, dir: dir, entries: make(map[string]entryKey)}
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

// Write writes the locales of an entry into the copy, for that writer. The entry
// they wrote before, if it is another, is again as the site has it, or gone if the
// site has none: it was left unsaved, renamed or deleted.
func (c *LiveCopy) Write(writer, collection, slug string, locales map[string]map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := entryKey{collection, slug}
	if left, ok := c.entries[writer]; ok && left != key {
		delete(c.entries, writer)
		if !c.isOpen(left) {
			if err := c.restore(left); err != nil {
				return err
			}
		}
	}
	if err := c.store.writeDraft(c.dir, collection, slug, locales); err != nil {
		return err
	}
	c.entries[writer] = key
	return nil
}

// isOpen reports whether anyone writes the entry.
func (c *LiveCopy) isOpen(key entryKey) bool {
	for _, open := range c.entries {
		if open == key {
			return true
		}
	}
	return false
}

// refresh makes the files as the site has them, but those of entries being
// written.
func (c *LiveCopy) refresh(relPaths []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	skip := make(map[string]bool)
	for _, key := range c.entries {
		if col, ok := c.store.schema.Collection(key.collection); ok {
			for _, locale := range c.store.collectionLocales(col) {
				skip[c.store.entryRelPath(col, locale, key.slug)] = true
			}
		}
	}
	for _, rel := range relPaths {
		if skip[rel] {
			continue
		}
		if err := c.copyFile(rel); err != nil {
			return err
		}
	}
	return nil
}

func (c *LiveCopy) restore(key entryKey) error {
	col, ok := c.store.schema.Collection(key.collection)
	if !ok {
		return fmt.Errorf("%w: collection %q", ErrNotFound, key.collection)
	}
	for _, locale := range c.store.collectionLocales(col) {
		if err := c.copyFile(c.store.entryRelPath(col, locale, key.slug)); err != nil {
			return err
		}
	}
	return nil
}

// copyFile makes one file as the site has it, or removes it if the site has none.
func (c *LiveCopy) copyFile(rel string) error {
	target := filepath.Join(c.dir, filepath.FromSlash(rel))
	content, err := c.store.root.ReadFile(rel)
	if errors.Is(err, fs.ErrNotExist) {
		err = os.Remove(target)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	} else if err == nil {
		err = writeFileIn(target, content)
	}
	if err != nil {
		return fmt.Errorf("store: copy %s to the live copy: %w", rel, err)
	}
	return nil
}

func writeFileIn(target string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, content, 0o644)
}

// addMedia writes an upload into the copy.
func (c *LiveCopy) addMedia(rel string, data []byte) error {
	return writeFileIn(filepath.Join(c.dir, filepath.FromSlash(rel)), data)
}
