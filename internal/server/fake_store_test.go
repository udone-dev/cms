package server

import (
	"context"

	"github.com/udone-dev/cms/internal/store"
)

type fakeStore struct {
	summaries  []store.EntrySummary
	entry      *store.Entry
	saveResult *store.SaveResult
	mediaURL   string
	err        error
}

var _ contentStore = (*fakeStore)(nil)

func (f *fakeStore) ListEntries(_ context.Context, _ string) ([]store.EntrySummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.summaries == nil {
		return []store.EntrySummary{}, nil
	}
	return f.summaries, nil
}

func (f *fakeStore) GetEntry(_ context.Context, _, _ string) (*store.Entry, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.entry == nil {
		return nil, store.ErrNotFound
	}
	return f.entry, nil
}

func (f *fakeStore) SaveEntry(_ context.Context, col, slug string, locales map[string]map[string]any, _ bool) (*store.SaveResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.saveResult != nil {
		return f.saveResult, nil
	}
	return &store.SaveResult{
		Entry: store.Entry{Collection: col, Slug: slug, Locales: locales},
	}, nil
}

func (f *fakeStore) SaveMedia(_ context.Context, filename string, _ []byte) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if f.mediaURL != "" {
		return f.mediaURL, nil
	}
	return "/uploads/" + filename, nil
}
