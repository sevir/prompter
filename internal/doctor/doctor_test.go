package doctor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sevir/prompter/internal/config"
)

// tools makes a PATH with only these scripts.
func tools(t *testing.T, scripts map[string]string) string {
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	return dir
}

func results(t *testing.T) map[string]Check {
	out := map[string]Check{}
	for _, c := range Run(t.Context(), config.ClaudeConfig{}) {
		out[c.ID] = c
	}
	if len(out) != 5 {
		t.Fatalf("%d checks: %v", len(out), out)
	}
	return out
}

func TestNothingInstalled(t *testing.T) {
	tools(t, nil)
	for id, c := range results(t) {
		if c.OK && id != LayerShell || !c.OK && c.Detail == "" {
			t.Errorf("%+v", c)
		}
	}
}

func TestClaudeAndMicrophone(t *testing.T) {
	const node = `[{"id":40,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Source","node.name":"mic","node.description":"Mic"}}}]`
	tools(t, map[string]string{
		"claude":    `case "$1" in --version) echo 2.1.0;; *) echo '{"loggedIn":true}';; esac`,
		"pw-record": "", "stdbuf": "", "pw-dump": "echo '" + node + "'",
	})
	r := results(t)
	for _, id := range []string{Claude, Login, Audio} {
		if !r[id].OK {
			t.Errorf("%+v", r[id])
		}
	}
	if r[Claude].Detail != "2.1.0" {
		t.Errorf("version %q", r[Claude].Detail)
	}
}
