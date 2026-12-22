// Package llmtest provides a scripted llm.Backend for the tests of other packages.
package llmtest

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sevir/prompter/internal/llm"
)

// Reply is one scripted answer.
type Reply struct {
	Lines []string
	Delay time.Duration // before each line and before the end
	Err   error         // returned after the lines
}

// Request is one call to Ask.
type Request struct {
	Profile string
	Content string
}

// Backend answers requests with its replies in order and then repeats the last one.
// All its sessions share the script and the record.
type Backend struct {
	mu       sync.Mutex
	replies  []Reply
	requests []Request
	status   *llm.Error
	open     int
}

// New returns a backend with a script. Without replies, every answer is empty.
func New(replies ...Reply) *Backend {
	if len(replies) == 0 {
		replies = []Reply{{}}
	}
	return &Backend{replies: replies}
}

// Requests returns the calls to Ask so far, including cancelled ones.
func (b *Backend) Requests() []Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.requests)
}

// SetStatus sets what Status returns in every session.
func (b *Backend) SetStatus(e *llm.Error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status = e
}

// OpenSessions returns the number of sessions that have not been closed.
func (b *Backend) OpenSessions() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.open
}

// Open implements llm.Backend.
func (b *Backend) Open(p llm.Profile) llm.Session {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.open++
	ctx, cancel := context.WithCancel(context.Background())
	return &session{b: b, profile: p.Name, ctx: ctx, stop: cancel}
}

type session struct {
	b          *Backend
	profile    string
	ctx        context.Context
	stop       context.CancelFunc
	cancelLast context.CancelFunc // guarded by b.mu
}

func (s *session) Ask(ctx context.Context, content string, onLine func(string)) (llm.Stats, error) {
	start := time.Now()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()

	s.b.mu.Lock()
	if ctx.Err() != nil {
		s.b.mu.Unlock()
		return llm.Stats{}, ctx.Err()
	}
	if s.cancelLast != nil {
		s.cancelLast()
	}
	s.cancelLast = cancel
	r := s.b.replies[min(len(s.b.requests), len(s.b.replies)-1)]
	s.b.requests = append(s.b.requests, Request{s.profile, content})
	s.b.mu.Unlock()

	var st llm.Stats
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
		case <-time.After(r.Delay):
		}
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		st.Total = time.Since(start)
		if i == len(r.Lines) {
			return st, r.Err
		}
		if i == 0 {
			st.FirstText, st.FirstLine = st.Total, st.Total
		}
		onLine(r.Lines[i])
	}
}

func (s *session) Status() *llm.Error {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	return s.b.status
}

func (s *session) Close() error {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	if s.ctx.Err() == nil {
		s.b.open--
		s.stop()
	}
	return nil
}
