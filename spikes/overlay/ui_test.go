package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// These run without a display: ui.Tester renders in memory.
func TestMainView(t *testing.T) {
	v := &mainView{mode: "continue", pause: 700}
	tt := ui.NewTester(v.build, 380, 360)
	if err := tt.Click("Start"); err != nil || v.starts != 1 {
		t.Fatalf("start: %v, %d", err, v.starts)
	}
	if err := tt.Click("Notes"); err != nil {
		t.Fatal(err)
	}
	tt.Type("one\ntwo")
	if v.notes != "one\ntwo" {
		t.Errorf("notes %q", v.notes)
	}
	v.history = append(v.history, "hello") // what Window.Update does
	tt.Frame()
	if !tt.HasText("hello") {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestOverlayView(t *testing.T) {
	v := &overlayView{live: "listening", suggestions: []string{"a", "b"}}
	tt := ui.NewTester(v.build, 420, 130)
	if !tt.HasText("listening") || !tt.HasText("b") {
		t.Errorf("texts %q", tt.Texts())
	}
}
