package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Draft stores unpublished edits for a collection entry inside SQLite.
type Draft struct {
	Collection string                    `json:"collection"`
	Slug       string                    `json:"slug"`
	Locales    map[string]map[string]any `json:"locales"`
	UpdatedBy  string                    `json:"updatedBy"`
	UpdatedAt  int64                     `json:"updatedAt"`
}

// DraftStore persists unpublished entry drafts in SQLite.
type DraftStore struct {
	db     *sql.DB
	siteID string
}

// NewDraftStore returns a DraftStore scoped to siteID.
func NewDraftStore(db *sql.DB, siteID string) *DraftStore {
	if siteID == "" {
		siteID = "default"
	}
	return &DraftStore{db: db, siteID: siteID}
}

// GetDraft retrieves the saved draft for collection/slug or ErrNotFound.
func (d *DraftStore) GetDraft(ctx context.Context, collection, slug string) (*Draft, error) {
	var raw, updatedBy string
	var updatedAt int64
	err := d.db.QueryRowContext(ctx, `
		SELECT locales_json, updated_by, updated_at
		FROM drafts
		WHERE site_id = ? AND collection = ? AND slug = ?
	`, d.siteID, collection, slug).Scan(&raw, &updatedBy, &updatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("store: get draft: %w", err)
	}
	var locales map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &locales); err != nil {
		return nil, fmt.Errorf("store: decode draft json: %w", err)
	}
	return &Draft{
		Collection: collection,
		Slug:       slug,
		Locales:    locales,
		UpdatedBy:  updatedBy,
		UpdatedAt:  updatedAt,
	}, nil
}

// SaveDraft merges locales into any existing draft for collection/slug.
func (d *DraftStore) SaveDraft(ctx context.Context, collection, slug string, locales map[string]map[string]any, updatedBy string) (*Draft, error) {
	merged := make(map[string]map[string]any, len(locales))
	if existing, err := d.GetDraft(ctx, collection, slug); err == nil {
		for loc, doc := range existing.Locales {
			merged[loc] = doc
		}
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	for loc, doc := range locales {
		merged[loc] = doc
	}

	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("store: encode draft json: %w", err)
	}
	now := time.Now().Unix()
	if _, err := d.db.ExecContext(ctx, `
		INSERT INTO drafts (site_id, collection, slug, locales_json, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (site_id, collection, slug)
		DO UPDATE SET locales_json = excluded.locales_json, updated_by = excluded.updated_by, updated_at = excluded.updated_at
	`, d.siteID, collection, slug, string(raw), updatedBy, now); err != nil {
		return nil, fmt.Errorf("store: save draft: %w", err)
	}
	return &Draft{
		Collection: collection,
		Slug:       slug,
		Locales:    merged,
		UpdatedBy:  updatedBy,
		UpdatedAt:  now,
	}, nil
}

// DeleteDraftLocales removes only the given locale keys from a draft, deleting the row
// when no locales remain or when locales is empty.
func (d *DraftStore) DeleteDraftLocales(ctx context.Context, collection, slug string, locales []string) error {
	if len(locales) == 0 {
		return d.DeleteDraft(ctx, collection, slug)
	}
	existing, err := d.GetDraft(ctx, collection, slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	for _, loc := range locales {
		delete(existing.Locales, loc)
	}
	if len(existing.Locales) == 0 {
		return d.DeleteDraft(ctx, collection, slug)
	}
	raw, err := json.Marshal(existing.Locales)
	if err != nil {
		return fmt.Errorf("store: encode draft json: %w", err)
	}
	if _, err := d.db.ExecContext(ctx, `
		UPDATE drafts SET locales_json = ?, updated_at = ?
		WHERE site_id = ? AND collection = ? AND slug = ?
	`, string(raw), time.Now().Unix(), d.siteID, collection, slug); err != nil {
		return fmt.Errorf("store: update draft locales: %w", err)
	}
	return nil
}

// DeleteDraft removes any draft for collection/slug.
func (d *DraftStore) DeleteDraft(ctx context.Context, collection, slug string) error {
	if _, err := d.db.ExecContext(ctx, `
		DELETE FROM drafts WHERE site_id = ? AND collection = ? AND slug = ?
	`, d.siteID, collection, slug); err != nil {
		return fmt.Errorf("store: delete draft: %w", err)
	}
	return nil
}

// ListDraftSlugs returns a set of slugs that currently have drafts in collection.
func (d *DraftStore) ListDraftSlugs(ctx context.Context, collection string) (slugs map[string]bool, retErr error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT slug FROM drafts WHERE site_id = ? AND collection = ?
	`, d.siteID, collection)
	if err != nil {
		return nil, fmt.Errorf("store: list draft slugs: %w", err)
	}
	defer func() {
		retErr = errors.Join(retErr, rows.Close())
	}()
	slugs = make(map[string]bool)
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("store: scan draft slug: %w", err)
		}
		slugs[s] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate draft slugs: %w", err)
	}
	return slugs, nil
}
