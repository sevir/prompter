package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	c, err := Load(path)
	if err != nil || c != Default() {
		t.Fatalf("missing file: %+v, %v", c, err)
	}
	c.Mode = Translate
	c.Continue.Notes = "sprint review\nkeep it informal"
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got != c {
		t.Fatalf("got %+v, %v", got, err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".config-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestLoadFixesValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"mode":"sing","continue":{"ask_ms":600,"show_ms":10},"overlay":{"text_size":900}}`), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != Continue || c.Continue.ShowMS != 600 || c.Overlay.TextSize != 64 || c.Overlay.Width != 760 {
		t.Errorf("got %+v", c)
	}
}

func TestLoadBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"mode":`), 0o600)
	c, err := Load(path)
	if err == nil || c != Default() {
		t.Errorf("got %+v, %v", c, err)
	}
}
