package session

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/asr/asrtest"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
)

// gapSource loses audio once. The positions after it are later, as in a real capture.
type gapSource struct{ at, lost time.Duration }

func (g gapSource) Start(ctx context.Context) <-chan audio.Event {
	out := make(chan audio.Event)
	go func() {
		defer close(out)
		const step = 20 * time.Millisecond
		lost := false
		for pos := time.Duration(0); ; pos += step {
			e := audio.Event{Samples: make([]int16, audio.SampleRate/50)}
			if !lost && pos >= g.at {
				lost, e.Gap = true, true
				time.Sleep(g.lost)
				pos += g.lost
			}
			e.Pos = pos
			time.Sleep(step)
			select {
			case out <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// talker hears one word each 300 ms until a position in the audio that arrives.
type talker struct{ until time.Duration }

type talk struct {
	r         *talker
	at, since time.Duration
}

func (r *talker) NewStream(string) (asr.Stream, error) { return &talk{r: r}, nil }
func (r *talker) Close()                               {}

func (s *talk) Write(x []int16) {
	d := time.Duration(len(x)) * time.Second / audio.SampleRate
	s.at += d
	s.since += d
}

func (s *talk) Text() string {
	text := ""
	for i := range int(min(s.since, s.r.until) / (300 * time.Millisecond)) {
		text += []string{"we ", "talk ", "about ", "plans "}[i%4]
	}
	return text
}

func (s *talk) Activity() asr.Activity { // it needs some audio to decide, like the real one
	return asr.Activity{Speaking: s.at < s.r.until && s.since > 160*time.Millisecond}
}

func (s *talk) Reset() { s.since = 0 }
func (s *talk) Flush() {}
func (s *talk) Close() {}

func newTalk(cfg config.Config, until time.Duration, src audio.Source, trace func(Trace), replies ...llmtest.Reply) *Controller {
	b := llmtest.New(replies...)
	return New(cfg, Deps{
		Recognizer: func(context.Context, bool) (asr.Recognizer, error) { return &talker{until}, nil },
		Source:     func(audio.Input, string) audio.Source { return src },
		Backend:    func(config.ClaudeConfig) llm.Backend { return b },
		Trace:      trace,
	})
}

func TestGapIsNotSilence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newTalk(config.Default(), time.Hour, gapSource{3 * time.Second, 1500 * time.Millisecond}, func(tr Trace) {
			if tr.Kind == TraceAsk || tr.Kind == TraceShow {
				t.Errorf("%s at %v while the user was speaking", tr.Kind, tr.At)
			}
		}, three())
		defer c.Close()
		c.Start()
		after(8 * time.Second)
	})
}

func TestSpeechEndsInAGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newTalk(config.Default(), 3*time.Second, gapSource{3 * time.Second, 1500 * time.Millisecond}, nil, three())
		defer c.Close()
		c.Start()
		after(10 * time.Second)
		if c.State().Speaking {
			t.Error("still speaking")
		}
	})
}

func TestStopKeepsTheLastSentence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Mode = config.Translate
		c := newTalk(cfg, time.Hour, gapSource{time.Hour, 0}, nil, llmtest.Reply{Lines: []string{"hablamos de planes"}, Delay: 400 * time.Millisecond})
		defer c.Close()
		c.Start()
		after(2 * time.Second)
		c.Stop()
		s := c.State()
		if n := len(s.Captions); n == 0 || s.Open != "" || s.Captions[n-1].Spanish != "hablamos de planes" {
			t.Errorf("captions %+v, open %q", s.Captions, s.Open)
		}
	})
}

func TestStopDoesNotWaitForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Mode = config.Translate
		c := newTalk(cfg, time.Hour, gapSource{time.Hour, 0}, nil, llmtest.Reply{Lines: []string{"tarde"}, Delay: time.Minute})
		defer c.Close()
		c.Start()
		after(2 * time.Second)
		began := time.Now()
		c.Stop()
		if d := time.Since(began); d > finishTime+100*time.Millisecond {
			t.Errorf("Stop took %v", d)
		}
	})
}

// Two presses while the recogniser is busy make two requests at almost the same time.
func TestDoublePress(t *testing.T) {
	for range 100 {
		synctest.Test(t, func(t *testing.T) {
			cfg := config.Default()
			cfg.Continue.ManualOnly = true
			r := newRig(cfg, asrtest.Say(time.Second, "I think we need"), three())
			r.rec.Slow = 15 * time.Millisecond
			defer r.Close()
			r.Start()
			after(3 * time.Second)
			r.Suggest()
			r.Suggest()
			after(2 * time.Second)
			if len(r.State().Suggestions.Lines) == 0 {
				t.Fatal("no suggestions")
			}
		})
	}
}

func TestSuggestAfterAFailedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Continue.ShowMS, cfg.Continue.ShowUnfinishedMS = 5000, 5000
		r := newRig(cfg, asrtest.Say(time.Second, "I think we need"), llmtest.Reply{Err: &llm.Error{Kind: llm.Temporary}}, three())
		defer r.Close()
		r.Start()
		after(3500 * time.Millisecond)
		if n := len(r.backend.Requests()); n != 1 {
			t.Fatalf("%d requests", n)
		}
		r.Suggest()
		after(time.Second)
		if s := r.State().Suggestions; len(s.Lines) != 3 {
			t.Errorf("one press gave %+v", s)
		}
	})
}

// A slow answer must not appear over the next words, and a noise must not cost a request.
func TestSlowAnswerWhenSpeechResumes(t *testing.T) {
	slow := llmtest.Reply{Lines: []string{"more time to test it"}, Delay: 1500 * time.Millisecond}
	for _, tt := range []struct {
		name  string
		next  []asrtest.Word
		shown bool
	}{
		{"speech", asrtest.Say(3300*time.Millisecond, "people on this team"), false},
		{"noise", []asrtest.Word{{Start: 3300 * time.Millisecond, End: 3400 * time.Millisecond}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(config.Default(), append(asrtest.Say(time.Second, "I think we need"), tt.next...), slow)
				defer r.Close()
				shown := false
				r.OnChange(func() {
					if s := r.State(); len(s.Suggestions.Lines) > 0 {
						shown = true
						if s.Speaking {
							t.Error("suggestions while speaking")
						}
					}
				})
				r.Start()
				after(3200 * time.Millisecond)
				if s := r.State().Suggestions; !s.Visible || !s.Waiting {
					t.Fatalf("before: %+v", s)
				}
				after(1500 * time.Millisecond)
				if n := len(r.backend.Requests()); shown != tt.shown || n != 1 {
					t.Errorf("shown %v after %d requests", shown, n)
				}
			})
		})
	}
}
