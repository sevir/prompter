// Package session runs the application without a user interface: it connects audio, speech
// recognition, pause detection and Claude, and publishes a State for the views.
package session

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
)

// Deps are the parts that tests and the command line replace.
type Deps struct {
	// Recognizer loads the speech model for English or the one for all languages. It is
	// kept until the other one is needed.
	Recognizer func(ctx context.Context, english bool) (asr.Recognizer, error)
	Source     func(audio.Input, string) audio.Source
	Backend    func(config.ClaudeConfig) llm.Backend
	Log        *slog.Logger
	// Trace, if set, receives each step with its timing. It may contain transcript text, so
	// it is for the command line only, never for logs.
	Trace func(Trace)
}

// Phase is the overall state of the application.
type Phase int

const (
	// Stopped means that nothing is captured.
	Stopped Phase = iota
	// Loading means that the speech model is being loaded.
	Loading
	// Listening means that audio is captured and transcribed.
	Listening
)

// State is what the views show. Slices are not modified after publication.
type State struct {
	Phase Phase
	Mode  config.Mode
	// Err explains why the last run ended by itself.
	Err error
	// Audio is the state of the capture while Listening.
	Audio    audio.Status
	Speaking bool
	// Level is the recent peak of the input, from 0 to 1.
	Level float64
	// Late means that the computer is too busy to transcribe in real time.
	Late bool
	// Problem is what prevents Claude from answering, or nil.
	Problem *llm.Error

	// Transcript is all the text of continue mode since Start.
	Transcript  string
	Suggestions Suggestions

	// Captions are the segments of translate mode since Start, the last one at the end.
	Captions []Caption
	// Open is the original text not closed yet, and OpenSpanish its draft translation.
	Open, OpenSpanish string
}

// Suggestions are ways to continue the sentence.
type Suggestions struct {
	Visible bool
	// Waiting means that more lines may come.
	Waiting bool
	Lines   []string
}

// Caption is a closed segment and its translation.
type Caption struct {
	ID       int
	Original string
	// Spanish is the translation. When segments were translated together, the last one of
	// the group has the text and the others have Joined set.
	Spanish string
	Joined  bool
	Done    bool
	Err     error
}

// TraceKind identifies a Trace.
type TraceKind string

// The steps reported to Deps.Trace.
const (
	TraceText     TraceKind = "text"
	TraceAsk      TraceKind = "ask"
	TraceShow     TraceKind = "show"
	TraceCancel   TraceKind = "cancel"
	TraceHide     TraceKind = "hide"
	TraceWithdraw TraceKind = "withdraw"
	TraceLine     TraceKind = "line"
	TraceAnswer   TraceKind = "answer"
	TraceSegment  TraceKind = "segment"
	TraceSpanish  TraceKind = "spanish"
	TraceDraft    TraceKind = "draft"
)

// Trace is one step. At is audio time; Wall is the time of the event.
type Trace struct {
	Kind    TraceKind
	ID      int
	At      time.Duration
	Silence time.Duration
	Wall    time.Time
	Text    string
	Stats   llm.Stats
	Err     error
}

// Controller owns the application state. All methods are safe for concurrent use.
type Controller struct {
	deps Deps

	mu       sync.Mutex
	cfg      config.Config
	state    State
	onChange func()
	run      *run

	// control serialises Start, Stop and configuration changes.
	control sync.Mutex
	model   struct {
		lock    chan struct{} // holds one value while the model is loaded or unloaded
		rec     asr.Recognizer
		english bool
	}
}

// New returns a stopped controller.
func New(cfg config.Config, deps Deps) *Controller {
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	c := &Controller{deps: deps, cfg: cfg, state: State{Mode: cfg.Mode}, onChange: func() {}}
	c.model.lock = make(chan struct{}, 1)
	return c
}

// OnChange sets the function called after each change of the state, from any goroutine.
// It must return quickly and may call State.
func (c *Controller) OnChange(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onChange = f
}

// State returns the current state.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Config returns the settings in use.
func (c *Controller) Config() config.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// update changes the state and tells the views.
func (c *Controller) update(f func(*State)) {
	c.mu.Lock()
	f(&c.state)
	changed := c.onChange
	c.mu.Unlock()
	changed()
}

// Start begins to listen. It does nothing when it is listening already.
func (c *Controller) Start() {
	c.control.Lock()
	defer c.control.Unlock()
	c.start()
}

func (c *Controller) start() {
	if c.run != nil && !c.run.ended() {
		return
	}
	cfg := c.Config()
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{c: c, cfg: cfg, stop: cancel, done: make(chan struct{}), commands: make(chan command, 8)}
	c.mu.Lock()
	c.run = r
	c.mu.Unlock()
	c.update(func(s *State) { *s = State{Phase: Loading, Mode: cfg.Mode} })
	go func() {
		defer close(r.done)
		err := r.main(ctx)
		cancel()
		if err != nil {
			c.deps.Log.Error("session ended", "err", err)
		}
		c.update(func(s *State) {
			s.Phase, s.Speaking, s.Level, s.Late = Stopped, false, 0, false
			s.Suggestions = Suggestions{}
			s.Err = err
		})
	}()
}

// Stop ends the capture and waits until the devices and processes are released. The
// transcript stays in the state until the next Start.
func (c *Controller) Stop() {
	c.control.Lock()
	defer c.control.Unlock()
	c.stop()
}

func (c *Controller) stop() {
	if c.run != nil {
		c.run.stop()
		<-c.run.done
	}
}

// Toggle starts or stops, and reports whether it is listening now.
func (c *Controller) Toggle() bool {
	c.control.Lock()
	defer c.control.Unlock()
	if c.run != nil && !c.run.ended() {
		c.stop()
		return false
	}
	c.start()
	return true
}

// SetConfig applies new settings. A running session restarts only when it has to.
func (c *Controller) SetConfig(cfg config.Config) {
	c.EditConfig(func(old *config.Config) { *old = cfg })
}

// EditConfig changes the current settings as one step, since the window and the socket can
// both do it. It returns the result.
func (c *Controller) EditConfig(f func(*config.Config)) config.Config {
	c.control.Lock()
	defer c.control.Unlock()
	old := c.Config()
	cfg := old
	f(&cfg)
	c.applyConfig(old, cfg)
	return cfg
}

func (c *Controller) applyConfig(old, cfg config.Config) {
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
	if c.run == nil || c.run.ended() {
		c.update(func(s *State) { s.Mode = cfg.Mode })
		return
	}
	if needsRestart(old, cfg) {
		c.stop()
		c.start()
		return
	}
	c.run.send(command{kind: cmdConfig, cfg: cfg})
}

// needsRestart reports whether a change cannot be applied to a running session.
func needsRestart(a, b config.Config) bool {
	if a.Mode != b.Mode || a.Claude != b.Claude {
		return true
	}
	if a.Mode == config.Continue {
		return a.Continue.Microphone != b.Continue.Microphone
	}
	return a.Translate != b.Translate
}

// Suggest shows suggestions now. Calling it again gives different ones.
func (c *Controller) Suggest() error { return c.command(cmdSuggest) }

// Dismiss hides the suggestions until the speaker says something new.
func (c *Controller) Dismiss() error { return c.command(cmdDismiss) }

// ErrNotListening means that the command needs a running session.
var ErrNotListening = errors.New("prompter is not listening")

// ErrWrongMode means that the command only exists in continue mode.
var ErrWrongMode = errors.New("suggestions are only available in continue mode")

func (c *Controller) command(k commandKind) error {
	c.mu.Lock()
	r := c.run
	c.mu.Unlock()
	if r == nil || r.ended() {
		return ErrNotListening
	}
	if r.cfg.Mode != config.Continue {
		return ErrWrongMode
	}
	r.send(command{kind: k})
	return nil
}

// Wait blocks until the current run ends by itself or is stopped.
func (c *Controller) Wait() {
	c.mu.Lock()
	r := c.run
	c.mu.Unlock()
	if r != nil {
		<-r.done
	}
}

// Close stops and unloads the model.
func (c *Controller) Close() {
	c.Stop()
	c.model.lock <- struct{}{}
	defer func() { <-c.model.lock }()
	c.unload()
}

func (c *Controller) unload() {
	if c.model.rec != nil {
		c.model.rec.Close()
		c.model.rec = nil
	}
}

// recognizer returns the speech model. Loading cannot be interrupted: when ctx ends, it
// goes on in the background and the model is kept for the next Start.
func (c *Controller) recognizer(ctx context.Context, english bool) (asr.Recognizer, error) {
	type result struct {
		rec asr.Recognizer
		err error
	}
	loaded := make(chan result, 1)
	go func() {
		rec, err := c.load(ctx, english)
		loaded <- result{rec, err}
	}()
	select {
	case r := <-loaded:
		return r.rec, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Controller) load(ctx context.Context, english bool) (asr.Recognizer, error) {
	select {
	case c.model.lock <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.model.lock }()
	if ctx.Err() != nil { // another run may be using the model now
		return nil, ctx.Err()
	}
	if c.model.rec != nil && c.model.english == english {
		return c.model.rec, nil
	}
	c.unload() // each model takes about 1 GB
	began := time.Now()
	rec, err := c.deps.Recognizer(ctx, english)
	if err != nil {
		return nil, err
	}
	c.deps.Log.Info("speech model loaded", "took", time.Since(began))
	c.model.rec, c.model.english = rec, english
	return rec, nil
}

// setCaption changes one caption in a copy, because published slices are read by the views.
func setCaption(s *State, id int, f func(*Caption)) {
	i, ok := slices.BinarySearchFunc(s.Captions, id, func(c Caption, id int) int { return c.ID - id })
	if ok {
		s.Captions = slices.Clone(s.Captions)
		f(&s.Captions[i])
	}
}
