package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/suggest"
	"github.com/sevir/prompter/internal/translate"
	"github.com/sevir/prompter/internal/turn"
)

const (
	// A stream is renewed in a long silence after this time: reading its text costs more the
	// longer it gets.
	renewAfter   = 5 * time.Minute
	renewSilence = 3 * time.Second
	levelEvery   = 100 * time.Millisecond
	// levelStep is the smallest change of the level that is worth a redraw.
	levelStep = 0.02
	// Transcription is late from the first limit until it is under the second one.
	lateFrom  = 1500 * time.Millisecond
	lateUntil = 500 * time.Millisecond
)

type commandKind int

const (
	cmdSuggest commandKind = iota
	cmdDismiss
	cmdConfig
)

type command struct {
	kind commandKind
	cfg  config.Config
}

// run is one listening session, from Start to Stop. Its main goroutine owns the recogniser
// stream and the mode; only answers from Claude arrive on other goroutines.
type run struct {
	c        *Controller
	cfg      config.Config
	stop     context.CancelFunc
	done     chan struct{}
	commands chan command
}

func (r *run) ended() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *run) send(cmd command) {
	select {
	case r.commands <- cmd:
	case <-r.done:
	}
}

// mode is what differs between continue and translate. Times are positions in the audio.
type mode interface {
	speech(at time.Duration, active bool)
	text(at time.Duration, text string)
	tick(at time.Duration)
	// restart means that the recogniser begins again with empty text.
	restart()
	command(at time.Duration, cmd command)
	status() *llm.Error
	close()
}

func (r *run) main(ctx context.Context) error {
	input, device, language := audio.Microphone, r.cfg.Continue.Microphone, "en"
	if r.cfg.Mode == config.Translate {
		t := r.cfg.Translate
		device, language = t.Device, t.Language
		if t.Source == "system" {
			input = audio.System
		}
	}
	rec, err := r.c.recognizer(ctx, language == "en")
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	stream, err := rec.NewStream(language)
	if err != nil {
		return err
	}
	defer stream.Close()

	var m mode
	backend := r.c.deps.Backend(r.cfg.Claude)
	if r.cfg.Mode == config.Translate {
		m = newTranslating(r, backend)
	} else {
		m = newContinuing(r, backend)
	}
	defer m.close()

	r.c.update(func(s *State) { s.Phase = Listening })
	return r.listen(ctx, r.c.deps.Source(input, device), stream, m)
}

func (r *run) listen(ctx context.Context, src audio.Source, stream asr.Stream, m mode) error {
	ctx, cancel := context.WithCancel(ctx)
	events := src.Start(ctx)
	defer func() {
		cancel()
		for range events { // until the devices are released
		}
	}()
	var (
		at        time.Duration // position of the last sample
		began     time.Duration // of the recogniser stream
		text      string
		speaking  bool
		level     meter
		checkedAt time.Duration
		failure   error
		started   time.Time // when position 0 was captured
		late      bool
	)
	restart := func() {
		stream.Flush()
		if t := stream.Text(); t != text {
			m.text(at, t)
		}
		stream.Reset()
		m.restart()
		text, began = "", at
		if speaking {
			speaking = false
			m.speech(at, false)
			r.c.update(func(s *State) { s.Speaking = false })
		}
	}
	for {
		select {
		case <-ctx.Done():
			restart() // keeps the last words
			return nil
		case cmd := <-r.commands:
			m.command(at, cmd)
		case e, ok := <-events:
			if !ok || ctx.Err() != nil { // select picks at random when both are ready
				restart() // closes what is pending when a file ends
				if ctx.Err() != nil {
					return nil
				}
				return failure
			}
			if e.Status != nil {
				if e.Status.State == audio.Failed {
					failure = e.Status.Err
				}
				r.c.update(func(s *State) { s.Audio = *e.Status })
			}
			if len(e.Samples) == 0 {
				continue
			}
			if e.Gap {
				at = e.Pos // the lost audio is not silence
				restart()
			}
			if started.IsZero() {
				started = time.Now().Add(-e.Pos)
			}
			at = e.Pos + time.Duration(len(e.Samples))*time.Second/audio.SampleRate
			stream.Write(e.Samples)

			activity := stream.Activity()
			if activity.Speaking != speaking {
				speaking = activity.Speaking
				m.speech(at-activity.Quiet, speaking)
				r.c.update(func(s *State) { s.Speaking = speaking })
			}
			if t := stream.Text(); t != text {
				text = t
				m.text(at, t)
			}
			m.tick(at)

			if v, ok := level.add(at, e.Samples); ok {
				r.c.update(func(s *State) { s.Level = v })
			}
			if at-checkedAt >= time.Second {
				checkedAt = at
				r.checkStatus(m)
				if lag := time.Since(started) - at; late != (lag > lateFrom || late && lag > lateUntil) {
					late = !late
					r.c.deps.Log.Warn("transcription delay changed", "late", late, "lag", lag)
					r.c.update(func(s *State) { s.Late = late })
				}
			}
			if !speaking && activity.Quiet >= renewSilence && at-began >= renewAfter {
				restart()
			}
		}
	}
}

func (r *run) checkStatus(m mode) {
	p := m.status()
	if p != r.c.State().Problem {
		r.c.update(func(s *State) { s.Problem = p })
	}
}

func (r *run) trace(t Trace) {
	if f := r.c.deps.Trace; f != nil {
		t.Wall = time.Now()
		f(t)
	}
}

// meter follows the peak of the input for the level indicator.
type meter struct {
	peak  int
	since time.Duration
	last  float64
}

func (m *meter) add(at time.Duration, samples []int16) (float64, bool) {
	for _, s := range samples {
		m.peak = max(m.peak, int(s), -int(s))
	}
	if at-m.since < levelEvery {
		return 0, false
	}
	v := float64(m.peak) / 32768
	m.peak, m.since = 0, at
	if v-m.last < levelStep && m.last-v < levelStep {
		return 0, false
	}
	m.last = v
	return v, true
}

// continuing suggests how to go on.
type continuing struct {
	r        *run
	service  *suggest.Service
	detector *turn.Detector
	ctx      context.Context
	stop     context.CancelFunc
	wg       sync.WaitGroup

	cfg   config.ContinueConfig
	said  string // text of earlier recogniser streams
	whole string

	// Guarded by the controller's mutex.
	answers map[int]*answer
	visible int
	last    []string // the last lines shown
	lastFor string   // and the text they were for
}

type answer struct {
	lines  []string
	done   bool
	cancel context.CancelFunc
}

func detectorConfig(c config.ContinueConfig) turn.Config {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	d := turn.DefaultConfig()
	d.Ask, d.Show = ms(c.AskMS), ms(c.ShowMS)
	d.ShowUnfinished, d.ShowFinished = ms(c.ShowUnfinishedMS), ms(c.ShowFinishedMS)
	d.ManualOnly = c.ManualOnly
	return d
}

func newContinuing(r *run, b llm.Backend) *continuing {
	ctx, cancel := context.WithCancel(context.Background())
	return &continuing{
		r: r, service: suggest.New(b), detector: turn.New(detectorConfig(r.cfg.Continue)),
		ctx: ctx, stop: cancel, cfg: r.cfg.Continue, answers: map[int]*answer{},
	}
}

func (m *continuing) speech(at time.Duration, active bool) {
	m.detector.Speech(at, active)
	if !active {
		return
	}
	m.r.c.mu.Lock()
	an := m.answers[m.visible]
	empty := an != nil && len(an.lines) == 0
	m.r.c.mu.Unlock()
	if empty {
		m.do(m.detector.Withdraw(at))
	}
}

func (m *continuing) text(at time.Duration, text string) {
	m.whole = strings.TrimSpace(m.said + " " + strings.TrimSpace(text))
	m.r.trace(Trace{Kind: TraceText, At: at, Text: text})
	m.do(m.detector.Text(at, m.whole))
	m.r.c.update(func(s *State) { s.Transcript = m.whole })
}

func (m *continuing) tick(at time.Duration) { m.do(m.detector.Tick(at)) }
func (m *continuing) restart()              { m.said = m.whole }
func (m *continuing) status() *llm.Error    { return m.service.Status() }

func (m *continuing) command(at time.Duration, cmd command) {
	switch cmd.kind {
	case cmdSuggest:
		m.r.c.mu.Lock()
		for id, an := range m.answers {
			if an.done && len(an.lines) == 0 {
				m.detector.Failed(id)
			}
		}
		m.r.c.mu.Unlock()
		m.do(m.detector.Suggest(at))
	case cmdDismiss:
		m.do(m.detector.Dismiss(at))
	case cmdConfig:
		m.cfg = cmd.cfg.Continue
		m.detector.SetConfig(detectorConfig(m.cfg))
	}
}

func (m *continuing) close() {
	m.stop()
	m.wg.Wait()
	m.service.Close()
}

func (m *continuing) do(actions []turn.Action) {
	for _, a := range actions {
		m.r.trace(Trace{Kind: TraceKind(a.Kind.String()), ID: a.ID, At: a.At, Silence: a.Silence})
		if a.Kind == turn.Ask {
			m.ask(a)
			continue
		}
		m.r.c.update(func(s *State) {
			an := m.answers[a.ID]
			switch a.Kind {
			case turn.Show:
				m.visible = a.ID
			case turn.Withdraw:
				m.visible = 0
			case turn.Cancel, turn.Hide:
				an.cancel()
				delete(m.answers, a.ID)
				if m.visible == a.ID {
					m.visible = 0
				}
			}
			m.publish(s)
		})
	}
}

func (m *continuing) ask(a turn.Action) {
	in := suggest.Input{Notes: m.cfg.Notes}
	in.Said, in.Unfinished = suggest.Split(a.Text)
	ctx, cancel := context.WithCancel(m.ctx)
	an := &answer{cancel: cancel}
	m.r.c.mu.Lock()
	m.answers[a.ID] = an
	if m.lastFor == a.Text {
		in.Avoid = m.last
	}
	m.r.c.mu.Unlock()
	m.wg.Go(func() {
		defer cancel()
		st, err := m.service.Ask(ctx, in, func(line string) {
			m.r.trace(Trace{Kind: TraceLine, ID: a.ID, Text: line})
			m.r.c.update(func(s *State) {
				an.lines = append(an.lines, line)
				m.publish(s)
			})
		})
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		m.r.trace(Trace{Kind: TraceAnswer, ID: a.ID, Stats: st, Err: err})
		problem := m.service.Status()
		m.r.c.update(func(s *State) {
			an.done = true
			if len(an.lines) > 0 {
				m.last, m.lastFor = an.lines, a.Text
			}
			s.Problem = problem
			m.publish(s)
		})
	})
}

// publish copies the visible answer. The controller's mutex is held.
func (m *continuing) publish(s *State) {
	s.Suggestions = Suggestions{}
	if an := m.answers[m.visible]; an != nil {
		s.Suggestions = Suggestions{
			Visible: !an.done || len(an.lines) > 0,
			Waiting: !an.done,
			Lines:   an.lines[:len(an.lines):len(an.lines)],
		}
	}
}

// translating shows captions in Spanish.
type translating struct {
	r         *run
	service   *translate.Service // nil when the speech is Spanish already
	segmenter translate.Segmenter
}

func newTranslating(r *run, b llm.Backend) *translating {
	m := &translating{r: r}
	if r.cfg.Translate.Language != "es" {
		o := translate.Options{Glossary: r.cfg.Translate.Glossary, Drafts: r.cfg.Translate.Drafts}
		m.service = translate.New(b, o, m.result)
	}
	return m
}

func (m *translating) speech(at time.Duration, active bool) { m.segmenter.Speech(at, active) }

func (m *translating) text(at time.Duration, text string) {
	m.r.trace(Trace{Kind: TraceText, At: at, Text: text})
	m.add(at, m.segmenter.Text(at, text))
	open := m.segmenter.Open()
	m.r.c.update(func(s *State) {
		s.Open = open
		if open == "" {
			s.OpenSpanish = ""
		}
	})
	if m.service != nil && open != "" {
		m.service.Draft(open)
	}
}

func (m *translating) tick(at time.Duration) { m.add(at, m.segmenter.Tick(at)) }

func (m *translating) restart() { m.add(0, m.segmenter.Reset()) }

func (m *translating) command(time.Duration, command) {}

func (m *translating) status() *llm.Error {
	if m.service == nil {
		return nil
	}
	return m.service.Status()
}

// finishTime is how long Stop waits for the translation of the last sentences.
const finishTime = 2 * time.Second

func (m *translating) close() {
	if m.service != nil {
		m.service.Finish(finishTime)
		m.service.Close()
	}
}

func (m *translating) add(at time.Duration, segments []translate.Segment) {
	if len(segments) == 0 {
		return
	}
	open := m.segmenter.Open()
	m.r.c.update(func(s *State) {
		captions := s.Captions[:len(s.Captions):len(s.Captions)]
		for _, seg := range segments {
			captions = append(captions, Caption{ID: seg.ID, Original: seg.Text, Done: m.service == nil})
		}
		s.Captions, s.Open, s.OpenSpanish = captions, open, ""
	})
	for _, seg := range segments {
		m.r.trace(Trace{Kind: TraceSegment, ID: seg.ID, At: at, Text: seg.Text})
		if m.service != nil {
			m.service.Add(seg)
		}
	}
}

func (m *translating) result(res translate.Result) {
	kind := TraceSpanish
	if res.Draft {
		kind = TraceDraft
	}
	m.r.trace(Trace{Kind: kind, ID: res.Last, Text: res.Spanish, Stats: res.Stats, Err: res.Err})
	m.r.c.update(func(s *State) {
		if res.Draft {
			// A draft for a segment that has closed since then is of no use.
			if n := len(s.Captions); n == 0 || s.Captions[n-1].ID < res.ID {
				s.OpenSpanish = res.Spanish
			}
			return
		}
		for id := res.ID; id <= res.Last; id++ {
			setCaption(s, id, func(c *Caption) {
				c.Done, c.Err = true, res.Err
				if id == res.Last {
					c.Spanish = res.Spanish
				} else {
					c.Joined = true
				}
			})
		}
	})
}
