package ui

import (
	"testing"
	"time"

	"github.com/sevir/prompter/internal/asr/asrtest"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm/llmtest"
)

func ideas() llmtest.Reply {
	return llmtest.Reply{Lines: []string{"more time to test it with real users", "a second opinion before we commit to a date", "to start with something small"}, Delay: 300 * time.Millisecond}
}

func TestContinueMode(t *testing.T) {
	cfg := ready()
	words := append(asrtest.Say(time.Second, "I like the plan but before we announce it I think we need"), asrtest.Say(9*time.Second, "more people on this team now")...)
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(name, func(t *testing.T) {
			with(t, setup{cfg: cfg, words: words, replies: []llmtest.Reply{ideas()}, dark: dark}, func(r *rig) {
				if r.visible() {
					t.Error("the overlay shows while paused")
				}
				r.want(r.main, "Paused", "What you say appears here")
				r.click("Start listening")
				r.pass(3 * time.Second)
				r.want(r.main, "Listening", "Pause", "I like the plan but")
				r.want(r.over, "I like the plan but")
				r.wantNot(r.over, "more time")
				if !r.visible() {
					t.Fatal("no overlay")
				}
				shot(t, "overlay-continue-speaking-"+name, r.over)
				r.until(r.over, "something small")
				r.want(r.over, "more time to test it", "a second opinion", "something small")
				shot(t, "overlay-continue-"+name, r.over)
				shot(t, "main-continue-"+name, r.main)
				r.gone(r.over, "more time to test it")
				r.click("Pause")
				if r.visible() {
					t.Error("the overlay stays after pausing")
				}
			})
		})
	}
}

func TestTranslateMode(t *testing.T) {
	cfg := ready()
	cfg.Mode = config.Translate
	cfg.Translate.Drafts = true
	words := append(asrtest.Say(time.Second, "Thanks everyone for joining the call today."), asrtest.Say(4*time.Second, "We have three topics and the first one is the budget. Then we")...)
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(name, func(t *testing.T) {
			with(t, setup{cfg: cfg, words: words, dark: dark, replies: []llmtest.Reply{
				{Lines: []string{"Gracias a todos por uniros a la llamada de hoy."}, Delay: 100 * time.Millisecond},
			}}, func(r *rig) {
				r.want(r.main, "What to translate")
				r.click("Start listening")
				r.want(r.over, "Listening…")
				r.until(r.main, "Then we")
				r.until(r.over, "Gracias a todos")
				r.want(r.over, "Gracias a todos", "Thanks everyone")
				r.want(r.main, "Gracias a todos", "Thanks everyone", "Then we")
				shot(t, "overlay-translate-"+name, r.over)
				shot(t, "main-translate-"+name, r.main)
			})
		})
	}
}
