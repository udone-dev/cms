package server

import (
	"context"
	"net/http"
	"sync"

	"github.com/go-webauthn/webauthn/protocol"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/store"
)

type fakeStore struct {
	summaries     []store.EntrySummary
	entry         *store.Entry
	saveResult    *store.SaveResult
	previewResult store.BuildResult
	mediaURL      string
	err           error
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

func (f *fakeStore) SaveMedia(_ context.Context, filename string, _ []byte) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if f.mediaURL != "" {
		return f.mediaURL, nil
	}
	return "/uploads/" + filename, nil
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

type fakeDraftStore struct {
	mu    sync.Mutex
	draft *store.Draft
	slugs map[string]bool
	err   error
}

var _ draftStore = (*fakeDraftStore)(nil)

func (f *fakeDraftStore) GetDraft(_ context.Context, _, _ string) (*store.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if f.draft == nil {
		return nil, store.ErrNotFound
	}
	return f.draft, nil
}

func (f *fakeDraftStore) SaveDraft(_ context.Context, col, slug string, locales map[string]map[string]any, by string) (*store.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.draft = &store.Draft{Collection: col, Slug: slug, Locales: locales, UpdatedBy: by}
	return f.draft, nil
}

func (f *fakeDraftStore) DeleteDraft(_ context.Context, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.draft = nil
	return nil
}

func (f *fakeDraftStore) DeleteDraftLocales(_ context.Context, _, _ string, locales []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	if len(locales) == 0 || f.draft == nil {
		f.draft = nil
		return nil
	}
	for _, loc := range locales {
		delete(f.draft.Locales, loc)
	}
	if len(f.draft.Locales) == 0 {
		f.draft = nil
	}
	return nil
}

func (f *fakeDraftStore) ListDraftSlugs(_ context.Context, _ string) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if f.slugs == nil {
		return map[string]bool{}, nil
	}
	return f.slugs, nil
}

type fakeAuth struct {
	user  *auth.User
	token string
	err   error
}

var _ authService = (*fakeAuth)(nil)

func (f *fakeAuth) EnsureUser(_ context.Context, email, role string) (*auth.User, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &auth.User{ID: "u1", Email: email, Role: role}, nil
}

func (f *fakeAuth) RequestMagicLink(_ context.Context, _ string) error {
	return f.err
}

func (f *fakeAuth) VerifyMagicLink(_ context.Context, _ string) (string, *auth.User, error) {
	if f.err != nil {
		return "", nil, f.err
	}
	return f.token, f.user, nil
}

func (f *fakeAuth) AuthenticateSession(_ context.Context, tok string) (*auth.User, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.user != nil && f.token != "" && tok == f.token {
		return f.user, nil
	}
	return nil, auth.ErrUnauthorized
}

func (f *fakeAuth) RevokeSession(_ context.Context, _ string) error {
	return f.err
}

func (f *fakeAuth) SetAuthor(_ context.Context, _, author string) error {
	if f.err != nil {
		return f.err
	}
	f.user.Author = author
	return nil
}

func (f *fakeAuth) PasskeyCount(_ context.Context, _ string) (int, error) {
	return 0, f.err
}

func (f *fakeAuth) BeginPasskeyRegistration(_ context.Context, _ *auth.User) (string, *protocol.CredentialCreation, error) {
	return "c1", &protocol.CredentialCreation{}, f.err
}

func (f *fakeAuth) FinishPasskeyRegistration(_ context.Context, _ *auth.User, _, _ string, _ *http.Request) error {
	return f.err
}

func (f *fakeAuth) BeginPasskeyLogin(_ context.Context, _ string) (string, *protocol.CredentialAssertion, error) {
	return "c2", &protocol.CredentialAssertion{}, f.err
}

func (f *fakeAuth) FinishPasskeyLogin(_ context.Context, _ string, _ *http.Request) (string, *auth.User, error) {
	return f.token, f.user, f.err
}
