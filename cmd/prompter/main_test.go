package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/asr/asrtest"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/ipc"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
	"github.com/sevir/prompter/internal/session"
	"github.com/sevir/prompter/internal/ui"
)

func TestHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctl := session.New(config.Default(), session.Deps{
			Recognizer: func(context.Context, bool) (asr.Recognizer, error) { return &asrtest.Recognizer{}, nil },
			Source:     func(audio.Input, string) audio.Source { return &asrtest.Source{Length: time.Hour} },
			Backend:    func(config.ClaudeConfig) llm.Backend { return llmtest.New() },
		})
		defer ctl.Close()
		window := make(chan string, 1)
		var saved config.Config
		installed := false
		h := handler{ctl: ctl, ready: func() bool { return installed }, window: window,
			save: func(c config.Config) error { saved = c; return nil }}
		do := func(cmd, arg string) ipc.Reply { return h.handle(ipc.Request{Command: cmd, Arg: arg}) }

		// Nothing is captured before the privacy notice and the models.
		for _, step := range []func(){
			func() {},
			func() { ctl.EditConfig(func(c *config.Config) { c.PrivacyAccepted = true }) },
		} {
			step()
			if r := do("toggle", ""); r.Error == "" || <-window != ui.CommandShow || ctl.State().Phase != session.Stopped {
				t.Fatalf("started too early: %+v", r)
			}
		}
		installed = true
		if r := do("toggle", ""); r.Text != "listening" {
			t.Fatalf("toggle: %+v", r)
		}
		time.Sleep(time.Second)
		if r := do("status", ""); r.Text != "listening, continue mode" {
			t.Errorf("status: %+v", r)
		}
		if r := do("mode", "translate"); r.Error != "" || saved.Mode != config.Translate || !saved.PrivacyAccepted {
			t.Errorf("mode: %+v, saved %+v", r, saved)
		}
		if r := do("suggest", ""); r.Error == "" {
			t.Error("suggest worked in translate mode")
		}
		if r := do("mode", "sing"); r.Error == "" {
			t.Error("bad mode accepted")
		}
		if r := do("toggle", ""); r.Text != "paused" {
			t.Errorf("second toggle: %+v", r)
		}
		do("quit", "")
		do("quit", "") // must not block when nobody reads
	})
}

func TestPadded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var end time.Duration
		for e := range (padded{&asrtest.Source{Length: time.Second}, 2 * time.Second}).Start(t.Context()) {
			if e.Status == nil && e.Pos != end {
				t.Fatalf("position %v, want %v", e.Pos, end)
			}
			end = e.Pos + time.Duration(len(e.Samples))*time.Second/audio.SampleRate
		}
		if end != 3*time.Second {
			t.Errorf("ended at %v", end)
		}
	})
}

func TestArguments(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	var out bytes.Buffer
	if err := run(t.Context(), []string{"help"}, &out); err != nil || !strings.Contains(out.String(), "toggle") {
		t.Errorf("help: %v", err)
	}
	for _, args := range [][]string{{"mode"}, {"mode", "sing"}, {"dance"}, {"toggle"}} {
		if err := run(t.Context(), args, &out); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

// The checksums are the only protection against a changed download.
func TestAssetsArePinned(t *testing.T) {
	for _, a := range assets {
		if len(a.SHA256) != 64 || !strings.HasPrefix(a.URL, "https://") || a.Size == 0 || a.Unpacked == 0 || len(a.Files) == 0 {
			t.Errorf("incomplete: %+v", a)
		}
	}
}
