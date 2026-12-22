package auth

import (
	"context"
	"sync"
)

type sentMail struct {
	email string
	link  string
}

type fakeMailer struct {
	mu   sync.Mutex
	sent []sentMail
	err  error
}

var _ Mailer = (*fakeMailer)(nil)

func (f *fakeMailer) SendMagicLink(_ context.Context, email, link string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, sentMail{email: email, link: link})
	return nil
}

func (f *fakeMailer) messages() []sentMail {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sentMail, len(f.sent))
	copy(out, f.sent)
	return out
}
