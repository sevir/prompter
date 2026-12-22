package translate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/turn"
)

const (
	maxJoined     = 60 // words in one request made of waiting segments
	maxPrevious   = 40 // words
	minDraftWords = 3
	// retryPause gives a crashed process or a busy service some time.
	retryPause = 700 * time.Millisecond
)

// Options configures a Service. The zero value works, without drafts.
type Options struct {
	// Glossary has one term per line: "X" keeps X, and "X = Y" writes Y.
	Glossary string
	// Drafts enables Service.Draft.
	Drafts bool
	// DraftEvery is the shortest time between two drafts; default 1.2 s.
	DraftEvery time.Duration
}

// Result is the outcome for the segments ID to Last. They are the same unless segments
// had to wait: those are translated together, which is faster and keeps the context.
type Result struct {
	ID, Last int
	Spanish  string // empty without Err when the speech has only fillers, such as "um"
	// Draft marks a translation of open text. ID is then the ID that its segment will have.
	Draft bool
	// Err is set when there is no translation: an *llm.Error, ErrBadAnswer, or
	// context.Canceled for what was waiting at Close. Drafts that fail are not reported.
	Err   error
	Stats llm.Stats
}

// Service translates segments one request at a time.
type Service struct {
	o       Options
	session llm.Session
	report  func(Result)
	ctx     context.Context
	stop    context.CancelFunc
	wake    chan struct{}
	done    chan struct{}

	previous string // source text of the last segments; only for the worker

	mu          sync.Mutex
	queue       []item
	lastID      int
	open        int           // segments without a result
	settled     chan struct{} // closed when open is 0, and replaced when it is not any more
	draft       string        // open text waiting for a draft
	lastDraft   string
	draftAt     time.Time // start of the last draft
	cancelDraft context.CancelFunc
}

type item struct {
	Segment
	retry bool // it failed as part of a group, and has one attempt left, alone
}

// New opens a session. report gets the results in segment order, from one goroutine. It
// must not call Close.
func New(b llm.Backend, o Options, report func(Result)) *Service {
	if o.DraftEvery == 0 {
		o.DraftEvery = 1200 * time.Millisecond
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		o: o, session: b.Open(profile()), report: report, ctx: ctx, stop: cancel,
		wake: make(chan struct{}, 1), done: make(chan struct{}), cancelDraft: func() {},
		settled: make(chan struct{}),
	}
	close(s.settled)
	go s.run()
	return s
}

// Add queues a closed segment and drops any draft. It does not block. Every segment added
// before Close is covered by exactly one result that is not a draft.
func (s *Service) Add(seg Segment) {
	s.mu.Lock()
	s.queue = append(s.queue, item{Segment: seg})
	if s.open++; s.open == 1 {
		s.settled = make(chan struct{})
	}
	s.lastID = seg.ID
	s.draft, s.lastDraft = "", ""
	s.cancelDraft()
	s.mu.Unlock()
	s.signal()
}

// Draft offers the open text for a provisional translation. It does not block. Only the
// newest text is used, and only when no segment is waiting.
func (s *Service) Draft(text string) {
	if !s.o.Drafts || turn.WordCount(text) < minDraftWords {
		return
	}
	s.mu.Lock()
	s.draft = text
	s.mu.Unlock()
	s.signal()
}

// Status returns the last known problem, or nil.
func (s *Service) Status() *llm.Error { return s.session.Status() }

// Finish waits until every segment has its result, but not longer than limit.
func (s *Service) Finish(limit time.Duration) {
	s.mu.Lock()
	settled := s.settled
	s.mu.Unlock()
	select {
	case <-settled:
	case <-time.After(limit):
	}
}

// Close stops the work, reports what was waiting as cancelled and ends the session.
func (s *Service) Close() error {
	s.stop()
	<-s.done
	return s.session.Close()
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) run() {
	defer close(s.done)
	for {
		if group := s.nextGroup(); len(group) > 0 {
			s.translate(group)
			continue
		}
		if s.ctx.Err() != nil {
			return
		}
		wait := s.tryDraft()
		select {
		case <-s.ctx.Done():
		case <-s.wake:
		case <-wait:
		}
	}
}

// nextGroup takes the first waiting segment and those after it that fit in one request.
func (s *Service) nextGroup() []item {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, words := 0, 0
	for _, it := range s.queue {
		words += turn.WordCount(it.Text)
		if n > 0 && (it.retry || s.queue[0].retry || words > maxJoined) {
			break
		}
		n++
	}
	group := slices.Clone(s.queue[:n])
	s.queue = s.queue[n:]
	return group
}

func (s *Service) translate(group []item) {
	texts := make([]string, len(group))
	for i, it := range group {
		texts[i] = it.Text
	}
	text := strings.Join(texts, " ")
	r := Result{ID: group[0].ID, Last: group[len(group)-1].ID}
	in := input{s.o.Glossary, s.previous, text}
	r.Spanish, r.Stats, r.Err = s.ask(s.ctx, in)
	if errors.Is(r.Err, ErrBadAnswer) && len(group) > 1 {
		// One strange sentence must not spoil the others.
		for i := range group {
			group[i].retry = true
		}
		s.mu.Lock()
		s.queue = append(group, s.queue...)
		s.mu.Unlock()
		return
	}
	if !group[0].retry && s.shouldRetry(r.Err) {
		in.previous = "" // the context may be what confused the model
		r.Spanish, r.Stats, r.Err = s.ask(s.ctx, in)
	}
	w := strings.Fields(s.previous + " " + text)
	s.previous = strings.Join(w[max(0, len(w)-maxPrevious):], " ")
	s.report(r)
	s.mu.Lock()
	if s.open -= len(group); s.open == 0 {
		close(s.settled)
	}
	s.mu.Unlock()
}

// shouldRetry waits when the failure needs time to pass.
func (s *Service) shouldRetry(err error) bool {
	if errors.Is(err, ErrBadAnswer) {
		return true
	}
	var e *llm.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Kind {
	case llm.Slow:
		return true
	case llm.Temporary, llm.Crashed:
		select {
		case <-s.ctx.Done():
		case <-time.After(retryPause):
		}
		return true
	}
	return false
}

func (s *Service) ask(ctx context.Context, in input) (string, llm.Stats, error) {
	if !hasWords(in.segment) {
		return "", llm.Stats{}, nil
	}
	var lines []string
	st, err := s.session.Ask(ctx, in.message(), func(l string) { lines = append(lines, l) })
	if err != nil {
		return "", st, err
	}
	answer, err := check(in.segment, lines)
	return answer, st, err
}

// tryDraft translates the open text if it may do so now. Otherwise it returns a channel
// that tells when to try again, or nil.
func (s *Service) tryDraft() <-chan time.Time {
	s.mu.Lock()
	text := s.draft
	if text == "" || text == s.lastDraft || len(s.queue) > 0 {
		s.mu.Unlock()
		return nil
	}
	if wait := s.o.DraftEvery - time.Since(s.draftAt); wait > 0 {
		s.mu.Unlock()
		return time.After(wait)
	}
	s.draft, s.lastDraft, s.draftAt = "", text, time.Now()
	id := s.lastID + 1
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	s.cancelDraft = cancel
	s.mu.Unlock()

	if s.session.Status() == nil { // when there is a problem, segments find out if it is over
		spanish, st, err := s.ask(ctx, input{s.o.Glossary, s.previous, text})
		if err == nil && ctx.Err() == nil {
			s.report(Result{ID: id, Last: id, Spanish: spanish, Draft: true, Stats: st})
		}
	}
	s.signal() // look at the queue and at newer text
	return nil
}
