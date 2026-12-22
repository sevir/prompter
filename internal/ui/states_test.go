package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/asr/asrtest"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
	"github.com/sevir/prompter/internal/session"
)

// inject shows a state that the controller does not have. It is stopped, so it does not
// replace it.
func (r *rig) inject(s session.State) {
	r.host.run(func() {
		r.a.feed.observe(func() session.State { return s })
		r.a.refresh()
		r.host.render()
	})
	r.host.run(func() {
		r.main.Frame()
		r.over.Frame()
		r.over.Advance(time.Second)
	})
}

func TestEveryProblemIsExplained(t *testing.T) {
	kinds := []llm.ErrorKind{llm.Missing, llm.Incompatible, llm.SignedOut, llm.Limited, llm.Temporary, llm.Offline, llm.Slow, llm.Misconfigured, llm.Crashed}
	for _, mode := range []config.Mode{config.Continue, config.Translate} {
		cfg := ready()
		cfg.Mode = mode
		with(t, setup{cfg: cfg}, func(r *rig) {
			seen := map[string]bool{}
			for _, k := range kinds {
				if problemTitles[k] == "" || problemFixes[k] == "" {
					t.Fatalf("no text for %v", k)
				}
				s := session.State{
					Phase: session.Listening, Mode: mode, Transcript: "still writing this down",
					Audio:   audio.Status{State: audio.Capturing, Device: audio.Device{Label: "Blue Yeti"}},
					Problem: &llm.Error{Kind: k, ResetsAt: r.a.now().Add(90 * time.Minute)},
				}
				if mode == config.Translate {
					s.Transcript = ""
					s.Captions = []session.Caption{{ID: 1, Original: "still writing this down", Done: true, Err: s.Problem}}
				}
				r.inject(s)
				n := claudeNotice(i18n.English, s.Problem, r.a.now())
				r.want(r.main, n.Text, n.Fix)
				r.want(r.over, n.Text, "still writing this down")
				if seen[n.Text] {
					t.Errorf("two problems say %q", n.Text)
				}
				seen[n.Text] = true
				if k == llm.Limited {
					if at := r.a.now().Add(90 * time.Minute).Format("15:04"); !contains(r.over, at) {
						t.Errorf("no reset time %s in %q", at, r.over.Texts())
					}
					shot(t, "overlay-problem-"+string(mode), r.over)
					shot(t, "main-problem-"+string(mode), r.main)
				}
			}
		})
	}
}

func TestAudioProblems(t *testing.T) {
	with(t, setup{cfg: ready()}, func(r *rig) {
		for state, text := range map[audio.State]i18n.Key{audio.DeviceLost: "audio.lost", audio.Stalled: "audio.stalled", audio.Failed: "audio.failed_short"} {
			r.inject(session.State{Phase: session.Listening, Mode: config.Continue, Transcript: "before the problem", Audio: audio.Status{State: state, Err: errTest}})
			r.want(r.main, i18n.English.T(text))
			r.want(r.over, i18n.English.T(text), "before the problem")
			r.host.run(func() {
				if l := r.a.trayLook(); l.state != trayHasProblem {
					t.Errorf("%v: the tray shows %v", state, l.state)
				}
			})
		}
		r.inject(session.State{Phase: session.Stopped, Err: errTest})
		r.want(r.main, errTest.Error())
		if r.visible() {
			t.Error("the overlay shows after the end")
		}
	})
}

func TestClaudeFailsWhileListening(t *testing.T) {
	cfg := ready()
	cfg.Mode = config.Translate
	with(t, setup{
		cfg: cfg, words: asrtest.Say(time.Second, "This sentence has no translation."),
		replies: []llmtest.Reply{{Err: &llm.Error{Kind: llm.Misconfigured}}},
	}, func(r *rig) {
		r.click("Start listening")
		r.until(r.over, i18n.English.T("overlay.untranslated"))
		r.want(r.over, "This sentence has no translation.")
		r.want(r.main, "This sentence has no translation.", i18n.English.T("overlay.untranslated"))
	})
}

func TestFirstRun(t *testing.T) {
	cfg := config.Default()
	cfg.UILanguage = "es"
	with(t, setup{cfg: cfg, noModel: true}, func(r *rig) {
		r.checks[0].OK = false
		r.model.errs = []error{errTest}
		es := i18n.Spanish
		r.want(r.main, es.T("welcome.title"), es.T("welcome.sent_text"), es.T("welcome.tell_text"))
		shot(t, "main-welcome", r.main)
		r.host.run(r.a.toggle)
		r.pass(time.Second)
		if r.listening() {
			t.Fatal("it listens before the user accepts")
		}
		if see(r, func() int { return r.host.shown }) == 0 {
			t.Error("a refused start does not open the window")
		}
		r.click(es.T("welcome.accept"))
		if !r.last().PrivacyAccepted {
			t.Error("not saved")
		}
		r.host.run(r.a.toggle)
		r.pass(time.Second)
		if r.listening() {
			t.Fatal("it listens without a model")
		}

		download := es.T("model.download", size(640e6))
		r.click(download)
		r.pass(200 * time.Millisecond)
		r.want(r.main, es.T("action.cancel"))
		shot(t, "main-download", r.main)
		r.click(es.T("action.cancel"))
		r.want(r.main, download)
		r.click(download)
		r.pass(2 * time.Second)
		r.want(r.main, es.T("model.failed", errTest))
		r.click(es.T("action.retry"))
		r.pass(2 * time.Second)
		r.wantNot(r.main, es.T("model.why"))
		r.click(es.T("action.start"))
		r.pass(time.Second)
		if !r.listening() {
			t.Error("it does not start")
		}
	})
}

func TestSettingsRoundTrip(t *testing.T) {
	with(t, setup{cfg: ready(), height: 4000, width: 900}, func(r *rig) {
		r.click("Settings")
		shot(t, "main-settings", r.main)
		r.want(r.main, "prompter toggle", "System default (Blue Yeti)")

		choose := func(label, option string) {
			t.Helper()
			r.click(label)
			r.click(option)
		}
		choose("System default (Blue Yeti)", "Built-in Microphone")
		if got := r.last().Continue.Microphone; got != "alsa_input.pci" {
			t.Errorf("microphone %q", got)
		}
		r.flip(i18n.English.T("settings.manual"))
		if !r.last().Continue.ManualOnly {
			t.Error("manual only was not saved")
		}
		r.wantNot(r.main, i18n.English.T("settings.ask"))
		r.flip(i18n.English.T("settings.manual"))
		r.want(r.main, i18n.English.T("settings.ask"))

		r.click(i18n.English.T("settings.bottom"))
		if !r.visible() || !see(r, func() bool { return r.host.view.content.Bottom }) {
			t.Error("no preview at the new position")
		}
		r.want(r.over, i18n.English.T("overlay.sample_1"))
		r.pass(previewTime + 100*time.Millisecond)
		if r.visible() {
			t.Error("the preview does not end")
		}

		// Moving: the handle is only there meanwhile, and Done keeps the place.
		r.click(i18n.English.T("settings.move"))
		r.pass(time.Millisecond)
		r.want(r.over, i18n.English.T("overlay.move"))
		shot(t, "overlay-moving", r.over)
		r.host.run(func() {
			r.host.at.X, r.host.at.Y = 123, 456
			if err := r.over.Click(i18n.English.T("action.done")); err != nil {
				t.Error(err)
			}
		})
		r.pass(time.Second)
		if o := r.last().Overlay; o.Position != "custom" || o.X != 123 || o.Y != 456 {
			t.Errorf("saved %+v", o)
		}
		r.wantNot(r.over, i18n.English.T("overlay.move"))

		// A command from the socket is not undone by a change made here.
		c := r.ctrl.Config()
		c.Mode = config.Translate
		r.ctrl.SetConfig(c)
		r.click("Español")
		if got := r.last(); got.UILanguage != "es" || got.Mode != config.Translate {
			t.Errorf("saved %q %q", got.UILanguage, got.Mode)
		}
		r.want(r.main, i18n.Spanish.T("settings.devices"))

		r.mu.Lock()
		r.saveErr = errTest
		r.mu.Unlock()
		r.click("English")
		r.want(r.main, i18n.English.T("settings.save_failed", errTest))
	})
}

func TestSliderSavesOnce(t *testing.T) {
	with(t, setup{cfg: ready()}, func(r *rig) {
		for v := range 40 {
			r.host.run(func() { r.a.editOverlay(func(o *config.OverlayConfig) { o.TextSize = 14 + v/2 }) })
			time.Sleep(20 * time.Millisecond)
		}
		if n := see(r, func() int { return r.a.cfg.Overlay.TextSize }); n != 33 {
			t.Errorf("the view has %d", n)
		}
		r.pass(time.Second)
		if n := len(r.saved); n != 1 || r.last().Overlay.TextSize != 33 {
			t.Errorf("%d saves", n)
		}
	})
}

func TestTextSurvivesARestart(t *testing.T) {
	with(t, setup{cfg: ready(), words: asrtest.Say(time.Second, "first part")}, func(r *rig) {
		r.click("Start listening")
		r.until(r.main, "first part")
		r.click("Pause")
		r.click("Start listening")
		r.want(r.main, "first part")
		r.click("Pause")

		file := filepath.Join(t.TempDir(), "text.txt")
		r.host.run(func() { r.host.file = file })
		r.click("Save as…")
		b, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(b), "first part") {
			t.Errorf("saved %q, %v", b, err)
		}
		r.click("Clear")
		r.wantNot(r.main, "first part")
		r.click("Undo")
		r.want(r.main, "first part")
	})
}

func TestCloseExplainsOnce(t *testing.T) {
	with(t, setup{cfg: ready()}, func(r *rig) {
		var hide bool
		r.host.run(func() { hide = r.a.askClose() })
		if hide {
			t.Fatal("no explanation")
		}
		r.pass(time.Millisecond)
		shot(t, "main-close", r.main)
		r.click(i18n.English.T("action.hide"))
		if see(r, func() int { return r.host.hidden }) != 1 {
			t.Error("not hidden")
		}
		r.host.run(func() { hide = r.a.askClose() })
		if !hide {
			t.Error("explained twice")
		}
		r.command <- CommandShow
		r.command <- CommandQuit
		r.pass(time.Millisecond)
		if n := see(r, func() [2]int { return [2]int{r.host.shown, r.host.quitted} }); n != [2]int{1, 1} {
			t.Errorf("shown and quit %d", n)
		}
	})
}

func TestLongTextsAndSizes(t *testing.T) {
	long := strings.Repeat("an extraordinarily long explanation of the third quarter forecast ", 12)
	for _, width := range []int{340, 700, 1600} {
		for _, mode := range []config.Mode{config.Continue, config.Translate} {
			cfg := ready()
			cfg.Mode = mode
			cfg.Overlay.Width = min(width, 1600)
			with(t, setup{cfg: cfg, width: width, height: 700, dark: width == 700}, func(r *rig) {
				s := session.State{
					Phase: session.Listening, Mode: mode, Transcript: long, Speaking: true, Level: 0.2,
					Audio:       audio.Status{State: audio.Capturing, Device: audio.Device{Label: strings.Repeat("Long device name ", 8)}},
					Suggestions: session.Suggestions{Visible: true, Lines: []string{long, long, long}},
				}
				if mode == config.Translate {
					s.Transcript = ""
					s.Captions = []session.Caption{{ID: 1, Original: long, Spanish: long, Done: true}, {ID: 2, Original: long, Spanish: long, Done: true}}
				}
				r.a.feed.observe(func() session.State { return s })
				r.host.run(func() { r.a.refresh(); r.host.render() })
				r.pass(time.Millisecond)
				inside(t, r.over)
				name := string(mode) + "-" + map[int]string{340: "narrow", 700: "medium", 1600: "wide"}[width]
				shot(t, "overlay-long-"+name, r.over)
				shot(t, "main-long-"+name, r.main)
				r.host.run(func() { r.a.page = pageSettings })
				r.pass(time.Millisecond)
				if width == 340 {
					shot(t, "main-settings-narrow", r.main)
				}
			})
		}
	}
}

// inside checks that nothing touches the last row of pixels: the content fits the window.
func inside(t *testing.T, tt *ui.Tester) {
	t.Helper()
	img := tt.Image()
	b := img.Bounds()
	for x := b.Min.X; x < b.Max.X; x++ {
		if img.RGBAAt(x, b.Max.Y-1).A != 0 && img.RGBAAt(x, b.Min.Y).A != 0 {
			t.Fatalf("the overlay fills its window from top to bottom at %d of %v", x, b)
		}
	}
}

func TestHiddenOverlayIsNotLeftWithOldText(t *testing.T) {
	with(t, setup{cfg: ready(), words: asrtest.Say(time.Second, "secret words")}, func(r *rig) {
		r.click("Start listening")
		r.until(r.over, "secret words")
		r.click("Pause")
		r.wantNot(r.over, "secret words")
	})
}

// flip clicks a switch.
func (r *rig) flip(label string) {
	r.t.Helper()
	r.host.run(func() {
		x, ok := r.main.AccessByRole(ui.RoleSwitch, label)
		if !ok {
			r.t.Fatalf("no switch %q", label)
		}
		r.main.ClickAt(x.Bounds.X+x.Bounds.W/2, x.Bounds.Y+x.Bounds.H/2)
	})
	r.pass(50 * time.Millisecond)
}
