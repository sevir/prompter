package session

import (
	"context"
	"errors"
	"slices"
	"strings"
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

type rig struct {
	*Controller
	rec     *asrtest.Recognizer
	src     *asrtest.Source
	backend *llmtest.Backend
	input   audio.Input
	device  string
}

func newRig(cfg config.Config, words []asrtest.Word, replies ...llmtest.Reply) *rig {
	r := &rig{rec: &asrtest.Recognizer{Words: words}, src: &asrtest.Source{Length: time.Hour}, backend: llmtest.New(replies...)}
	r.Controller = New(cfg, Deps{
		Recognizer: func(context.Context, bool) (asr.Recognizer, error) { return r.rec, nil },
		Source: func(i audio.Input, d string) audio.Source {
			r.input, r.device = i, d
			return r.src
		},
		Backend: func(config.ClaudeConfig) llm.Backend { return r.backend },
	})
	return r
}

// after waits until the session has processed audio up to d since Start.
func after(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func three() llmtest.Reply {
	return llmtest.Reply{Lines: []string{"more time to test it", "a second opinion on this", "to start with something small"}, Delay: 100 * time.Millisecond}
}

func TestContinue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Speech from 1.0 to 2.1 s, and again from 5 s.
		words := append(asrtest.Say(time.Second, "I think we need"), asrtest.Say(5*time.Second, "more people on this team now")...)
		r := newRig(config.Default(), words, three())
		defer r.Close()
		r.Start()
		after(1500 * time.Millisecond)
		if s := r.State(); s.Phase != Listening || !s.Speaking || s.Transcript != "I think" || s.Audio.State != audio.Capturing {
			t.Fatalf("while speaking: %+v", s)
		}
		after(1100 * time.Millisecond) // 2.6 s: asked, not shown
		if s := r.State(); s.Suggestions.Visible || len(r.backend.Requests()) != 1 {
			t.Fatalf("too early: %+v, %d requests", s, len(r.backend.Requests()))
		}
		after(600 * time.Millisecond) // 3.2 s
		s := r.State()
		if !s.Suggestions.Visible || s.Suggestions.Waiting || len(s.Suggestions.Lines) != 3 {
			t.Fatalf("suggestions: %+v", s.Suggestions)
		}
		after(3500 * time.Millisecond) // four new words
		if s := r.State(); s.Suggestions.Visible {
			t.Errorf("still visible: %+v", s.Suggestions)
		}
		if c := r.backend.Requests()[0].Content; !strings.Contains(c, "<unfinished>I think we need</unfinished>") {
			t.Errorf("request %q", c)
		}
		if got := r.rec.Languages(); !slices.Equal(got, []string{"en"}) {
			t.Errorf("languages %v", got)
		}
	})
}

func TestSuggestAndDismiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Continue.ManualOnly = true
		other := llmtest.Reply{Lines: []string{"another idea for this"}}
		r := newRig(cfg, asrtest.Say(time.Second, "I think we need"), three(), other)
		defer r.Close()
		if err := r.Suggest(); !errors.Is(err, ErrNotListening) {
			t.Errorf("stopped: %v", err)
		}
		r.Start()
		after(6 * time.Second)
		if len(r.backend.Requests()) != 0 {
			t.Fatal("asked without being told")
		}
		r.Suggest()
		after(time.Second)
		if s := r.State().Suggestions; len(s.Lines) != 3 {
			t.Fatalf("got %+v", s)
		}
		r.Suggest()
		after(time.Second)
		if s := r.State().Suggestions; !slices.Equal(s.Lines, other.Lines) {
			t.Errorf("second time: %+v", s)
		}
		if c := r.backend.Requests()[1].Content; !strings.Contains(c, "<rejected>more time to test it / ") {
			t.Errorf("request %q", c)
		}
		r.Dismiss()
		after(time.Second)
		if s := r.State().Suggestions; s.Visible {
			t.Errorf("after dismiss: %+v", s)
		}
	})
}

func TestTranslate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Mode = config.Translate
		cfg.Translate.Device = "speakers"
		words := append(asrtest.Say(time.Second, "We are done. Now"), asrtest.Say(2200*time.Millisecond, "we rest")...)
		r := newRig(cfg, words,
			llmtest.Reply{Lines: []string{"Hemos terminado."}, Delay: 200 * time.Millisecond},
			llmtest.Reply{Lines: []string{"Ahora descansamos."}, Delay: 200 * time.Millisecond})
		defer r.Close()
		r.Start()
		after(2250 * time.Millisecond)
		s := r.State()
		if len(s.Captions) != 1 || s.Captions[0].Done || s.Captions[0].Original != "We are done." || s.Open != "Now" {
			t.Fatalf("first segment: %+v", s)
		}
		after(4 * time.Second)
		s = r.State()
		if len(s.Captions) != 2 || s.Captions[0].Spanish != "Hemos terminado." || s.Captions[1].Spanish != "Ahora descansamos." || s.Open != "" {
			t.Fatalf("captions: %+v", s)
		}
		if r.input != audio.System || r.device != "speakers" || r.rec.Languages()[0] != "auto" {
			t.Errorf("source %v %q, language %v", r.input, r.device, r.rec.Languages())
		}
		if err := r.Suggest(); !errors.Is(err, ErrWrongMode) {
			t.Errorf("suggest: %v", err)
		}
	})
}

func TestSpanishIsNotTranslated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Mode, cfg.Translate.Language = config.Translate, "es"
		r := newRig(cfg, asrtest.Say(time.Second, "Hola a todos"))
		defer r.Close()
		r.Start()
		after(4 * time.Second)
		if s := r.State(); len(s.Captions) != 1 || !s.Captions[0].Done {
			t.Errorf("captions: %+v", s.Captions)
		}
		if r.backend.OpenSessions() != 0 {
			t.Error("a session was opened")
		}
	})
}

func TestGapKeepsText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		words := append(asrtest.Say(time.Second, "I think we need"), asrtest.Say(4*time.Second, "more time")...)
		r := newRig(config.Default(), words, three())
		r.src.Gaps = []time.Duration{3500 * time.Millisecond}
		defer r.Close()
		r.Start()
		after(5 * time.Second)
		if s := r.State(); s.Transcript != "I think we need more time" || r.rec.Resets() != 1 {
			t.Errorf("transcript %q, %d resets", s.Transcript, r.rec.Resets())
		}
	})
}

func TestEndsAndRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(config.Default(), nil)
		r.src.Err = audio.ErrMissingTool
		r.Start()
		r.Wait()
		if s := r.State(); s.Phase != Stopped || !errors.Is(s.Err, audio.ErrMissingTool) {
			t.Fatalf("failed: %+v", s)
		}
		r.src.Err = nil
		if !r.Toggle() {
			t.Fatal("did not start")
		}
		after(time.Second)
		if s := r.State(); s.Phase != Listening || s.Err != nil {
			t.Fatalf("restarted: %+v", s)
		}
		cfg := r.Config()
		cfg.Mode = config.Translate
		r.SetConfig(cfg)
		after(time.Second)
		if s := r.State(); s.Phase != Listening || s.Mode != config.Translate {
			t.Fatalf("other mode: %+v", s)
		}
		if r.Toggle() {
			t.Fatal("did not stop")
		}
		if s := r.State(); s.Phase != Stopped || s.Err != nil {
			t.Errorf("stopped: %+v", s)
		}
		r.Close()
		if n, closed := r.rec.Open(); n != 0 || !closed || r.backend.OpenSessions() != 0 {
			t.Errorf("left open: %d streams, closed %v, %d sessions", n, closed, r.backend.OpenSessions())
		}
	})
}

func TestProblemIsShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &llm.Error{Kind: llm.SignedOut}
		r := newRig(config.Default(), asrtest.Say(time.Second, "I think we need"), llmtest.Reply{Err: e})
		defer r.Close()
		r.backend.SetStatus(e)
		r.Start()
		after(5 * time.Second)
		if s := r.State(); s.Problem != e || s.Suggestions.Visible || s.Transcript == "" {
			t.Errorf("got %+v", s)
		}
	})
}

func TestLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(config.Default(), nil)
		r.rec.Slow = 30 * time.Millisecond // for each 20 ms of audio
		defer r.Close()
		r.Start()
		after(2 * time.Second)
		if r.State().Late {
			t.Error("late too early")
		}
		after(6 * time.Second)
		if !r.State().Late {
			t.Error("not late")
		}
	})
}

// Small losses make the positions fall behind the clock, but the text is not late.
func TestSmallLossesAreNotLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(config.Default(), nil)
		r.src.Drift = 0.01
		defer r.Close()
		r.Start()
		after(5 * time.Minute)
		if r.State().Late {
			t.Error("late")
		}
	})
}

func TestStopWhileLoading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(config.Default(), nil)
		defer r.Close()
		loads := 0
		r.deps.Recognizer = func(context.Context, bool) (asr.Recognizer, error) {
			loads++
			time.Sleep(3 * time.Second)
			return r.rec, nil
		}
		for range 3 { // the later ones wait for the first load
			r.Start()
			after(100 * time.Millisecond)
			began := time.Now()
			r.Stop()
			if d := time.Since(began); d > 0 || r.State().Phase != Stopped {
				t.Errorf("Stop took %v, phase %v", d, r.State().Phase)
			}
		}
		r.Start()
		after(4 * time.Second)
		if loads != 1 || r.State().Phase != Listening {
			t.Errorf("%d loads, phase %v", loads, r.State().Phase)
		}
	})
}

func TestModelForLanguage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.Mode, cfg.Translate.Language = config.Translate, "en"
		r := newRig(cfg, nil)
		defer r.Close()
		var english []bool
		r.deps.Recognizer = func(_ context.Context, e bool) (asr.Recognizer, error) {
			english = append(english, e)
			return r.rec, nil
		}
		r.Start()
		after(time.Second)
		r.EditConfig(func(c *config.Config) { c.Mode = config.Continue })
		after(time.Second)
		r.EditConfig(func(c *config.Config) { c.Mode, c.Translate.Language = config.Translate, "auto" })
		after(time.Second)
		if !slices.Equal(english, []bool{true, false}) {
			t.Errorf("models loaded: %v", english)
		}
	})
}
