// Package config loads and saves the user's settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Mode is what the application does with the transcript.
type Mode string

const (
	// Continue suggests how to go on when the speaker pauses.
	Continue Mode = "continue"
	// Translate shows captions in Spanish.
	Translate Mode = "translate"
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool { return m == Continue || m == Translate }

// Config is the content of config.json. Durations are in milliseconds.
type Config struct {
	Mode Mode `json:"mode"`
	// UILanguage is "es", "en" or empty to follow the system.
	UILanguage string `json:"ui_language"`

	Continue  ContinueConfig  `json:"continue"`
	Translate TranslateConfig `json:"translate"`
	Claude    ClaudeConfig    `json:"claude"`
	Overlay   OverlayConfig   `json:"overlay"`

	// PrivacyAccepted is set once the user has read what is sent to Anthropic.
	PrivacyAccepted bool `json:"privacy_accepted"`
}

// ContinueConfig configures continue mode. An empty device follows the system default.
type ContinueConfig struct {
	Microphone       string `json:"microphone"`
	AskMS            int    `json:"ask_ms"`
	ShowMS           int    `json:"show_ms"`
	ShowUnfinishedMS int    `json:"show_unfinished_ms"`
	ShowFinishedMS   int    `json:"show_finished_ms"`
	ManualOnly       bool   `json:"manual_only"`
	Notes            string `json:"notes"`
}

// TranslateConfig configures translate mode.
type TranslateConfig struct {
	// Source is "system" or "microphone".
	Source string `json:"source"`
	// Device is a node name, or empty for the system default.
	Device string `json:"device"`
	// Language is the spoken language ("en", "es", ...) or "auto".
	Language string `json:"language"`
	// Drafts translates unfinished sentences too. It uses more requests.
	Drafts bool `json:"drafts"`
	// Glossary has one term per line: "X" keeps X, "X = Y" always writes Y.
	Glossary string `json:"glossary"`
}

// ClaudeConfig configures the Claude Code process.
type ClaudeConfig struct {
	// Path is the executable. Empty searches PATH and ~/.local/bin.
	Path  string `json:"path"`
	Model string `json:"model"`
	// ConfigDir selects a Claude Code profile (CLAUDE_CONFIG_DIR). Empty is the default one.
	ConfigDir string `json:"config_dir"`
}

// OverlayConfig configures the overlay.
type OverlayConfig struct {
	// Position is "top", "bottom" or "custom" (X and Y, relative to the display).
	Position string `json:"position"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Width    int    `json:"width"`
	TextSize int    `json:"text_size"`
	// Opacity of the background, in percent.
	Opacity int `json:"opacity"`
}

// Default returns the settings of a new installation.
func Default() Config {
	return Config{
		Mode: Continue,
		Continue: ContinueConfig{
			AskMS: 350, ShowMS: 900, ShowUnfinishedMS: 700, ShowFinishedMS: 1600,
		},
		Translate: TranslateConfig{Source: "system", Language: "auto"},
		Claude:    ClaudeConfig{Model: "claude-haiku-5-5"},
		Overlay:   OverlayConfig{Position: "top", Width: 760, TextSize: 22, Opacity: 85},
	}
}

// Path returns the location of the configuration file.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "prompter", "config.json"), nil
}

// Load reads path. A missing file gives the defaults; fields missing in the file keep
// their default. Values out of range are corrected.
func Load(path string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Default(), fmt.Errorf("%s: %w", path, err)
	}
	c.Fix()
	return c, nil
}

// Backup keeps the file at path under another name, so that Save does not destroy a file
// that Load could not read. It returns the new name.
func Backup(path string) (string, error) {
	name := path + ".broken-" + time.Now().Format("20060102-150405")
	if err := os.Link(path, name); err != nil {
		return name, os.Rename(path, name) // some file systems have no links
	}
	return name, nil
}

// Save writes the settings through a temporary file, so a crash never leaves half a file.
// Notes can be private, so only the user can read it.
func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Fix replaces invalid values with valid ones.
func (c *Config) Fix() {
	d := Default()
	if !c.Mode.Valid() {
		c.Mode = d.Mode
	}
	if c.UILanguage != "es" && c.UILanguage != "en" {
		c.UILanguage = ""
	}
	t := &c.Continue
	t.AskMS = clamp(t.AskMS, 150, 5000)
	t.ShowMS = clamp(t.ShowMS, t.AskMS, 10000)
	t.ShowUnfinishedMS = clamp(t.ShowUnfinishedMS, t.AskMS, 10000)
	t.ShowFinishedMS = clamp(t.ShowFinishedMS, t.AskMS, 10000)
	if s := c.Translate.Source; s != "system" && s != "microphone" {
		c.Translate.Source = d.Translate.Source
	}
	if c.Translate.Language == "" {
		c.Translate.Language = d.Translate.Language
	}
	if c.Claude.Model == "" {
		c.Claude.Model = d.Claude.Model
	}
	o := &c.Overlay
	if o.Position != "top" && o.Position != "bottom" && o.Position != "custom" {
		o.Position = d.Overlay.Position
	}
	o.Width = clamp(o.Width, 320, 2400)
	o.TextSize = clamp(o.TextSize, 12, 64)
	o.Opacity = clamp(o.Opacity, 20, 100)
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
