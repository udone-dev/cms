package server

import (
	"context"
	"maps"

	"github.com/udone-dev/cms/internal/store"
)

type fakeStore struct {
	summaries     []store.EntrySummary
	entry         *store.Entry
	saveResult    *store.SaveResult
	previewResult store.BuildResult
	// versions are those of the entry now; an update from others is refused.
	versions map[string]string
	media    map[string][]byte
	err      error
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

func (f *fakeStore) SaveEntry(_ context.Context, col, slug string, locales map[string]map[string]any, from map[string]string, create bool) (*store.SaveResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	if !create && !maps.Equal(from, f.versions) {
		return nil, store.ErrChanged
	}
	if f.saveResult != nil {
		return f.saveResult, nil
	}
	return &store.SaveResult{
		Entry: store.Entry{Collection: col, Slug: slug, Locales: locales},
	}, nil
}

func (f *fakeStore) DeleteEntry(_ context.Context, col, slug string) (*store.SaveResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.saveResult != nil {
		return f.saveResult, nil
	}
	return &store.SaveResult{
		Entry: store.Entry{Collection: col, Slug: slug},
	}, nil
}

func (f *fakeStore) SaveMedia(_ context.Context, filename string, data []byte) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if f.media == nil {
		f.media = map[string][]byte{}
	}
	f.media[filename] = data
	return "/uploads/" + filename, nil
}

func (f *fakeStore) GetMedia(_ context.Context, name string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	data, ok := f.media[name]
	if !ok {
		return nil, store.ErrNotFound
	}
	return data, nil
}

func (f *fakeStore) PreviewDraft(_ context.Context, _, _ string, _ map[string]map[string]any) (store.BuildResult, error) {
	if f.err != nil {
		return store.BuildResult{}, f.err
	}
	if f.previewResult.Ran {
		return f.previewResult, nil
	}
	return store.BuildResult{Ran: true, OK: true}, nil
}
