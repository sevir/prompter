package asr_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/audio"
)

func TestMissingFiles(t *testing.T) {
	if _, err := asr.Open(asr.Options{Model: t.TempDir(), VAD: "none"}); err == nil {
		t.Fatal("no error")
	}
}

// TestRealModel needs PROMPTER_MODELS: a folder with the models and testdata/, as
// docs/spikes/asr.md describes.
func TestRealModel(t *testing.T) {
	dir := os.Getenv("PROMPTER_MODELS")
	if dir == "" {
		t.Skip("set PROMPTER_MODELS to use the real models")
	}
	found, _ := filepath.Glob(filepath.Join(dir, "sherpa-onnx-nemotron-speech-streaming-en-*160ms*"))
	if len(found) == 0 {
		t.Fatal("the English model is not there")
	}
	rec, err := asr.Open(asr.Options{Model: found[0], VAD: filepath.Join(dir, "silero-vad", "silero_vad.onnx")})
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	s, err := rec.NewStream("en")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Speech, a pause of three seconds, and speech.
	var longest time.Duration
	var pauses, growing int
	last := ""
	for e := range audio.NewWAV(filepath.Join(dir, "testdata", "libri-1272-135031-0000-pause3s.wav"), false).Start(t.Context()) {
		if len(e.Samples) == 0 {
			continue
		}
		before := s.Activity()
		s.Write(e.Samples)
		a := s.Activity()
		if before.Speaking && !a.Speaking {
			pauses++
		}
		longest = max(longest, a.Quiet)
		if text := s.Text(); text != last {
			if !strings.HasPrefix(text, last) {
				t.Errorf("rewritten: %q, then %q", last, text)
			}
			last, growing = text, growing+1
		}
	}
	s.Flush()
	t.Logf("%d updates, %d pauses, longest %v: %s", growing, pauses, longest, s.Text())
	if !strings.Contains(strings.ToLower(s.Text()), "instead of conquering") || growing < 5 {
		t.Errorf("text %q", s.Text())
	}
	if longest < 2500*time.Millisecond || longest > 4*time.Second {
		t.Errorf("longest pause %v, want about 3 s", longest)
	}
	s.Reset()
	if s.Text() != "" || s.Activity().Speaking {
		t.Errorf("after reset: %q", s.Text())
	}
}
