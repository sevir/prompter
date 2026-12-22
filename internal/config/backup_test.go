package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	const broken = `{"mode": "translate",}`
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("loaded")
	}
	name, err := Backup(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Default().Save(path); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(name); err != nil || string(b) != broken {
		t.Errorf("copy: %q, %v", b, err)
	}
	if _, err := Load(path); err != nil {
		t.Error(err)
	}
}
