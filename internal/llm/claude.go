package llm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Options configures the Claude Code backend. The zero value works.
type Options struct {
	Path      string // executable; default "claude" from PATH or ~/.local/bin
	Model     string // default claude-haiku-5-5
	Effort    string // default low
	ConfigDir string // CLAUDE_CONFIG_DIR, to choose an account; default is the CLI's own
	// Dir is the working directory. Its path is sent to the model, so its name must say
	// nothing, and it must be empty. The default is a private directory for this purpose.
	Dir string

	FirstText time.Duration // deadline for the first text; default 2.5 s
	Total     time.Duration // deadline for the whole answer; default 5 s

	// Logger receives sizes, timings and error categories, never text.
	Logger *slog.Logger
}

const (
	poolSize       = 2 // one process answers while the other resets, restarts or waits
	interruptGrace = 300 * time.Millisecond
	// maxTurns is how long a history may grow when /clear does not work. Speed is not the
	// reason: old answers start to repeat in new ones.
	maxTurns = 20
	// healthyAfter is how long a process must live for its end not to count as a repeated failure.
	healthyAfter = time.Minute
)

var backoff = []time.Duration{500 * time.Millisecond, 2 * time.Second, 10 * time.Second}

type claude struct{ o Options }

// NewClaude returns a backend that runs the Claude Code CLI with the user's own login.
func NewClaude(o Options) Backend {
	o.Model = cmp.Or(o.Model, "claude-haiku-5-5")
	o.Effort = cmp.Or(o.Effort, "low")
	o.FirstText = cmp.Or(o.FirstText, 2500*time.Millisecond)
	o.Total = cmp.Or(o.Total, 5*time.Second)
	if o.Dir == "" {
		// A fixed path, because it is part of the cached prompt.
		if run := os.Getenv("XDG_RUNTIME_DIR"); run != "" {
			o.Dir = filepath.Join(run, "prompter-cwd")
		} else {
			o.Dir = filepath.Join(os.TempDir(), fmt.Sprintf("prompter-cwd-%d", os.Getuid()))
		}
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	return &claude{o}
}

func (c *claude) Open(p Profile) Session {
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{
		o: c.o, profile: p, log: c.o.Logger.With("profile", p.Name),
		ctx: ctx, stop: cancel,
		requests: make(chan *request), changed: make(chan struct{}),
	}
	for i := range poolSize {
		s.wg.Go(func() { s.worker(i) })
	}
	return s
}

// session shares one unbuffered channel of requests between workers, each with its own
// process. A worker receives only while its process is ready, so a request always goes to
// a ready process and no other code has to choose one.
type session struct {
	o        Options
	profile  Profile
	log      *slog.Logger
	ctx      context.Context
	stop     context.CancelFunc
	wg       sync.WaitGroup
	requests chan *request

	mu         sync.Mutex
	cancelLast context.CancelFunc
	down       [poolSize]*Error // why each worker has no process; nil while it has one
	changed    chan struct{}    // closed and replaced when down changes
	problem    *Error           // from the last answer, when the process survived it
	slow       int              // deadlines missed in a row
	stalled    int              // resets without an answer in a row
	noClear    bool
	noSeed     bool
}

type request struct {
	ctx     context.Context
	content string
	updates chan update
}

// update reports the first text, one line, or the end of the answer.
type update struct {
	at    time.Time
	line  string
	done  bool
	stats Stats
	err   error
}

func (r *request) report(u update) {
	select {
	case r.updates <- u:
	case <-r.ctx.Done():
	}
}

// Ask implements Session. Lines are trimmed and blank ones are left out. A call that is
// replaced by a newer one, or ended by Close, returns context.Canceled.
func (s *session) Ask(ctx context.Context, content string, onLine func(string)) (Stats, error) {
	start := time.Now()
	if strings.HasPrefix(strings.TrimSpace(content), "/") {
		return Stats{}, &Error{Kind: Misconfigured, Detail: "a request cannot start with a slash: the CLI would run it as a command"}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // also tells the worker to interrupt an answer that we gave up on
	defer context.AfterFunc(s.ctx, cancel)()
	s.mu.Lock()
	if ctx.Err() != nil { // a cancelled call that starts late must not end a newer one
		s.mu.Unlock()
		return Stats{}, ctx.Err()
	}
	if s.cancelLast != nil {
		s.cancelLast()
	}
	s.cancelLast = cancel
	s.mu.Unlock()

	deadline := time.NewTimer(min(s.o.FirstText, s.o.Total))
	defer deadline.Stop()
	req := &request{ctx: ctx, content: content, updates: make(chan update, 16)}
	for queued := true; queued; {
		if ctx.Err() != nil {
			return Stats{}, ctx.Err()
		}
		err, changed := s.unavailable()
		if err != nil {
			return Stats{}, err
		}
		select {
		case s.requests <- req:
			queued = false
		case <-changed:
		case <-ctx.Done():
		case <-deadline.C:
			return Stats{}, s.finish(Stats{}, &Error{Kind: Slow, Detail: "no process was ready"})
		}
	}

	var st Stats
	for {
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-deadline.C:
			what := "first text"
			if st.FirstText > 0 {
				what = "whole answer"
			}
			st.Total = time.Since(start)
			return st, s.finish(st, &Error{Kind: Slow, Detail: what})
		case u := <-req.updates:
			if ctx.Err() != nil { // select picks at random when both are ready
				return st, ctx.Err()
			}
			took := u.at.Sub(start)
			if u.done {
				st.Total = took
				st.Reported, st.InputTokens, st.OutputTokens = u.stats.Reported, u.stats.InputTokens, u.stats.OutputTokens
				return st, s.finish(st, u.err)
			}
			if st.FirstText == 0 {
				st.FirstText = took
				deadline.Reset(time.Until(start.Add(s.o.Total)))
			}
			if u.line != "" {
				if st.FirstLine == 0 {
					st.FirstLine = took
				}
				onLine(u.line)
			}
		}
	}
}

// finish logs an answer and updates the status. It returns err.
func (s *session) finish(st Stats, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var e *Error
	kind := "ok"
	if errors.As(err, &e) {
		kind = e.Kind.String()
	}
	switch {
	case e == nil:
		s.problem, s.slow = nil, 0
	case e.Kind == Slow:
		// One late answer is common, for example when the model stops to think.
		if s.slow++; s.slow >= 2 {
			s.problem = e
		}
	case e.Kind != Crashed: // a dead process is reported through down
		s.problem, s.slow = e, 0
	}
	s.log.Info("answer", "outcome", kind, "first_text", st.FirstText, "first_line", st.FirstLine, "total", st.Total,
		"reported", st.Reported, "input_tokens", st.InputTokens, "output_tokens", st.OutputTokens)
	return err
}

// unavailable returns an error when no worker has a process or is starting its first one,
// and a channel that is closed when that may have changed.
func (s *session) unavailable() (error, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.allDown(); e != nil {
		return e, nil
	}
	return nil, s.changed
}

func (s *session) allDown() *Error {
	for _, e := range s.down {
		if e == nil {
			return nil
		}
	}
	return s.down[0]
}

func (s *session) Status() *Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.allDown(); e != nil {
		return e
	}
	return s.problem
}

func (s *session) setDown(i int, e *Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down[i] == e {
		return
	}
	s.down[i] = e
	close(s.changed)
	s.changed = make(chan struct{})
}

// Close ends the processes and waits for them.
func (s *session) Close() error {
	s.stop()
	s.wg.Wait()
	return nil
}

// Reasons to replace a process at once, without counting a failure.
var (
	errRecycle = errors.New("recycle")
	errStuck   = errors.New("interrupt was ignored")
)

// worker keeps one process running until the session is closed.
func (s *session) worker(i int) {
	failures := 0
	for {
		began := time.Now()
		answered, err := s.runProcess(i)
		if s.ctx.Err() != nil {
			return
		}
		s.log.Info("process ended", "worker", i, "lived", time.Since(began), "reason", reason(err))
		var e *Error
		if !errors.As(err, &e) {
			continue
		}
		if answered || time.Since(began) > healthyAfter {
			failures = 0
		}
		s.setDown(i, e)
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(backoff[min(failures, len(backoff)-1)]):
		}
		failures++
	}
}

func reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind.String()
	}
	return err.Error()
}

// runProcess starts a process and answers requests with it until it has to be replaced.
// An *Error means that it failed; answered tells whether it had worked before.
func (s *session) runProcess(i int) (answered bool, err error) {
	began := time.Now()
	p, err := startProc(s.o, s.profile.System)
	if err != nil {
		return false, err
	}
	defer func() { p.stop(errors.Is(err, errStuck)) }()
	if err := p.initialize(s.ctx); err != nil {
		return false, err
	}
	if err := s.seed(p); err != nil {
		return false, err
	}
	s.log.Info("process ready", "worker", i, "took", time.Since(began))
	s.setDown(i, nil)

	var resetsAt time.Time
	for turns := 1; ; turns++ {
		req, err := s.next(p)
		if err != nil {
			return answered, err
		}
		ok, err := s.answer(p, req, &resetsAt)
		answered = answered || ok
		if err != nil {
			return answered, err
		}
		if err := s.reset(p, turns); err != nil {
			return answered, err
		}
	}
}

// next waits for a request.
func (s *session) next(p *proc) (*request, error) {
	for {
		select {
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		case req := <-s.requests:
			return req, nil
		case e, ok := <-p.events:
			if !ok {
				return nil, p.exitError()
			}
			if e.callsModel() {
				// Its text could be taken for the answer to our next request.
				return nil, &Error{Kind: Crashed, Detail: "the process started a turn by itself"}
			}
		}
	}
}

// answer runs one request. ok reports a complete answer; err means that the process must
// be replaced.
func (s *session) answer(p *proc, req *request, resetsAt *time.Time) (ok bool, err error) {
	if req.ctx.Err() != nil {
		return false, nil
	}
	fail := func(e *Error) (bool, error) {
		req.report(update{at: time.Now(), done: true, err: e})
		return false, e
	}
	if err := p.send(userMessage(req.content)); err != nil {
		return fail(p.crash(err))
	}
	var (
		text      strings.Builder // the current line
		started   bool
		category  string
		cancelled = req.ctx.Done()
		grace     <-chan time.Time
	)
	flush := func(at time.Time) {
		if line := strings.TrimSpace(text.String()); line != "" {
			req.report(update{at: at, line: line})
		}
		text.Reset()
	}
	add := func(at time.Time, t string) {
		if !started && strings.TrimSpace(t) != "" {
			started = true
			req.report(update{at: at})
		}
		for {
			line, rest, found := strings.Cut(t, "\n")
			text.WriteString(line)
			if !found {
				return
			}
			flush(at)
			t = rest
		}
	}
	for {
		select {
		case <-cancelled:
			cancelled, grace = nil, time.After(interruptGrace)
			if _, err := p.control("interrupt"); err != nil {
				return false, errStuck
			}
		case <-grace:
			return false, errStuck
		case e, open := <-p.events:
			if !open {
				return fail(p.exitError())
			}
			switch {
			case e.Type == "stream_event" && e.Event.Delta.Type == "text_delta":
				add(e.at, e.Event.Delta.Text)
			case e.Type == "stream_event" && e.Event.Type == "content_block_stop":
				flush(e.at)
			case e.Type == "assistant" && e.Error != "":
				category = e.Error
			case e.Type == "rate_limit_event" && !strings.HasPrefix(e.RateLimit.Status, "allowed") && e.RateLimit.ResetsAt > 0:
				*resetsAt = time.Unix(e.RateLimit.ResetsAt, 0)
			case e.Type == "result":
				return s.end(req, e, category, *resetsAt, func() {
					if !started { // the CLI falls back to a request without streaming
						add(e.at, e.Result)
					}
					flush(e.at)
				})
			}
		}
	}
}

// end handles the result of a turn. rest delivers text that has not been reported.
func (s *session) end(req *request, e event, category string, resetsAt time.Time, rest func()) (bool, error) {
	if req.ctx.Err() != nil {
		return false, nil
	}
	u := update{at: e.at, done: true}
	if e.IsError {
		failure := classify(e, category, resetsAt)
		u.err = failure
		req.report(u)
		if failure.Kind == SignedOut {
			return false, errRecycle // a new process is sure to read a new login
		}
		return false, nil
	}
	rest()
	u.stats = Stats{
		Reported:     time.Duration(e.Duration) * time.Millisecond,
		InputTokens:  e.Usage.Input + e.Usage.CacheCreate + e.Usage.CacheRead,
		OutputTokens: e.Usage.Output,
	}
	req.report(u)
	return true, nil
}

// reset removes the last exchange from the conversation. If this CLI cannot do it, the
// history stays and the process is replaced after maxTurns.
func (s *session) reset(p *proc, turns int) error {
	s.mu.Lock()
	keep := s.noClear || s.noSeed
	s.mu.Unlock()
	if keep {
		if turns >= maxTurns {
			return errRecycle
		}
		return nil
	}
	began := time.Now()
	if err := p.clear(s.ctx); err != nil {
		return s.refused(err, "/clear", &s.noClear)
	}
	if err := s.seed(p); err != nil {
		return err
	}
	s.log.Debug("conversation reset", "took", time.Since(began))
	return nil
}

func (s *session) seed(p *proc) error {
	s.mu.Lock()
	skip := s.noSeed
	s.mu.Unlock()
	if skip {
		return nil
	}
	return s.refused(p.seed(s.ctx, s.profile.Seeds), "seeding", &s.noSeed)
}

// refused remembers that this CLI lacks a feature, and asks for a new process, because
// the failed attempt may have left something in the conversation.
func (s *session) refused(err error, what string, flag *bool) error {
	s.mu.Lock()
	if err == nil {
		s.stalled = 0
	}
	if errors.Is(err, errStalled) {
		// A busy computer explains one, but not one after another.
		if s.stalled++; s.stalled < maxStalled {
			s.mu.Unlock()
			s.log.Warn("no answer to a local command, replacing the process", "feature", what)
			return errRecycle
		}
		err = errRefused
	}
	s.mu.Unlock()
	if !errors.Is(err, errRefused) {
		return err
	}
	s.log.Warn("not accepted by this CLI, keeping the history", "feature", what)
	s.mu.Lock()
	*flag = true
	s.mu.Unlock()
	return errRecycle
}
