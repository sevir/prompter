package ui

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
)

func TestPlace(t *testing.T) {
	one := []rect{{0, 0, 1920, 1080}}
	two := []rect{{1920, 0, 1920, 1080}, {0, 0, 1920, 1080}}
	at := func(pos string, x, y, w int) config.OverlayConfig {
		return config.OverlayConfig{Position: pos, X: x, Y: y, Width: w}
	}
	for _, x := range []struct {
		name     string
		o        config.OverlayConfig
		displays []rect
		want     rect
		bottom   bool
	}{
		{"top", at("top", 0, 0, 800), one, rect{560, topMargin, 800, 200}, false},
		{"bottom", at("bottom", 0, 0, 800), one, rect{560, 1080 - 200 - bottomMargin, 800, 200}, true},
		{"primary on the right", at("top", 0, 0, 800), two, rect{2480, topMargin, 800, 200}, false},
		{"custom on the other", at("custom", -1900, 800, 800), two, rect{20, 800, 800, 200}, true},
		{"custom outside", at("custom", 5000, 5000, 800), one, rect{1120, 880, 800, 200}, true},
		{"display smaller", at("top", 0, 0, 1600), []rect{{0, 0, 1280, 720}}, rect{8, topMargin, 1264, 200}, false},
	} {
		got, ok := place(x.o, x.displays, 200)
		if !ok || got != x.want {
			t.Errorf("%s: %+v, want %+v", x.name, got, x.want)
		}
		if b := fromBottom(x.o, x.displays, 200); b != x.bottom {
			t.Errorf("%s: from bottom %v", x.name, b)
		}
	}
	if _, ok := place(at("top", 0, 0, 800), nil, 200); ok {
		t.Error("a place without displays")
	}
}

func TestDeviceChoices(t *testing.T) {
	devices := []audio.Device{
		{Input: audio.Microphone, Name: "a", Label: "Same"},
		{Input: audio.Microphone, Name: "b", Label: "Same", Default: true},
		{Input: audio.System, Name: "c", Label: "Other"},
	}
	c := deviceChoices(i18n.English, devices, audio.Microphone, "gone")
	if len(c.Values) != 4 || c.label("a") == c.label("b") {
		t.Fatalf("%+v", c)
	}
	for _, v := range []string{"", "a", "b", "gone"} {
		if got, ok := c.value(c.label(v)); !ok || got != v {
			t.Errorf("%q comes back as %q", v, got)
		}
	}
}

func TestMeterSteps(t *testing.T) {
	for level, want := range map[float64]int{0: 0, 0.001: 0, 0.1: 6, 1: 10} {
		if got := meterSteps(level); got != want {
			t.Errorf("%v gives %d, want %d", level, got, want)
		}
	}
}

func TestTrayIconsDiffer(t *testing.T) {
	var last []byte
	for _, s := range []trayState{trayIsPaused, trayIsListening, trayHasProblem} {
		b := trayImage(s)
		if _, err := png.Decode(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(b, last) {
			t.Error("two states look the same")
		}
		last = b
	}
}

func TestTail(t *testing.T) {
	if got := tail("uno dos tres", 6); got != "tres" {
		t.Errorf("%q", got)
	}
	if got := tail("áéíóúáéíóú", 5); got == "" {
		t.Error("nothing left of a long word")
	}
}

func TestOverlayAppearsWithoutOldSuggestions(t *testing.T) {
	v := overlayView{content: overlayContent{Mode: config.Continue, Look: config.Default().Overlay, Suggesting: true, Lines: []string{"old idea"}}}
	tt := ui.NewTester(v.build, 760, 220)
	v.content.Suggesting, v.content.Lines = false, nil
	tt.Frame()
	if !contains(tt, "old idea") {
		t.Error("suggestions do not fade out")
	}
	v.content.Suggesting, v.content.Lines = true, []string{"old idea"}
	tt.Frame()
	v.reset()
	v.content.Suggesting, v.content.Lines = false, nil
	tt.Frame()
	if contains(tt, "old idea") {
		t.Error("a new session starts with the suggestions of the last one")
	}
}
