// Package asrtest provides a scripted recogniser and audio source for tests. Speech is
// given as words with times, so tests need no model and no sound.
package asrtest

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/audio"
)

// Word is spoken from Start to End. The recogniser shows it at End.
type Word struct {
	Text       string
	Start, End time.Duration
}

// Say returns words of 200 ms with 100 ms between them, starting at start.
func Say(start time.Duration, text string) []Word {
	var out []Word
	for _, w := range strings.Fields(text) {
		out = append(out, Word{w, start, start + 200*time.Millisecond})
		start += 300 * time.Millisecond
	}
	return out
}

// Recognizer implements asr.Recognizer. It records what happened to it.
type Recognizer struct {
	Words []Word
	// Slow is how long each Write takes.
	Slow time.Duration

	mu        sync.Mutex
	languages []string
	resets    int
	open      int
	closed    bool
}

// NewStream implements asr.Recognizer.
func (r *Recognizer) NewStream(language string) (asr.Stream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.languages = append(r.languages, language)
	r.open++
	return &stream{r: r}, nil
}

// Close implements asr.Recognizer.
func (r *Recognizer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
}

// Languages returns the language of each stream opened.
func (r *Recognizer) Languages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.languages...)
}

// Resets returns how many times a stream was reset.
func (r *Recognizer) Resets() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resets
}

// Open returns the number of streams not closed, and whether the recogniser is closed.
func (r *Recognizer) Open() (streams int, closed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.open, r.closed
}

type stream struct {
	r    *Recognizer
	at   time.Duration
	next int // first word not given yet
	text []string
}

func (s *stream) Write(samples []int16) {
	time.Sleep(s.r.Slow)
	s.at += time.Duration(len(samples)) * time.Second / audio.SampleRate
	for s.next < len(s.r.Words) && s.r.Words[s.next].End <= s.at {
		s.text = append(s.text, s.r.Words[s.next].Text)
		s.next++
	}
}

func (s *stream) Text() string { return strings.Join(s.text, " ") }

func (s *stream) Activity() asr.Activity {
	quiet := s.at
	for _, w := range s.r.Words {
		if w.Start <= s.at {
			quiet = max(0, s.at-w.End)
		}
	}
	// Like the real detector, ignore the short gaps between words.
	if quiet < 150*time.Millisecond && len(s.r.Words) > 0 && s.at >= s.r.Words[0].Start {
		return asr.Activity{Speaking: true}
	}
	return asr.Activity{Quiet: quiet}
}

func (s *stream) Reset() {
	s.text = nil
	s.r.mu.Lock()
	s.r.resets++
	s.r.mu.Unlock()
}

func (s *stream) Flush() {}

func (s *stream) Close() {
	s.r.mu.Lock()
	s.r.open--
	s.r.mu.Unlock()
}

// Source is an audio.Source of silence. Real time runs with the clock of the test, so use
// it inside testing/synctest.
type Source struct {
	Length time.Duration
	// Gaps are positions where one second of audio is lost.
	Gaps []time.Duration
	// Drift is the part of the audio that is lost without a Gap, like many small losses.
	Drift float64
	// Err ends the capture with audio.Failed.
	Err error
}

// Start implements audio.Source.
func (s *Source) Start(ctx context.Context) <-chan audio.Event {
	out := make(chan audio.Event)
	go func() {
		defer close(out)
		send := func(e audio.Event) bool {
			select {
			case out <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if s.Err != nil {
			send(audio.Event{Status: &audio.Status{State: audio.Failed, Err: s.Err}})
			return
		}
		if !send(audio.Event{Status: &audio.Status{State: audio.Capturing, Device: audio.Device{Name: "fake"}}}) {
			return
		}
		const step = 20 * time.Millisecond
		gaps := s.Gaps
		began := time.Now()
		for at := time.Duration(0); at < s.Length; at += step {
			select {
			case <-time.After(step):
			case <-ctx.Done():
				return
			}
			captured := began.Add(at + step)
			if s.Drift > 0 {
				captured = captured.Add(time.Duration(float64(at) * s.Drift))
				time.Sleep(time.Until(captured))
			}
			e := audio.Event{Pos: at, Samples: make([]int16, audio.SampleRate/50), Captured: captured}
			if len(gaps) > 0 && at >= gaps[0] {
				gaps, e.Gap = gaps[1:], true
			}
			if !send(e) {
				return
			}
		}
	}()
	return out
}
