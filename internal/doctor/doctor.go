// Package doctor checks what the application needs from the computer.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/ebitengine/purego"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
)

// The names of the checks.
const (
	Claude     = "claude"
	Login      = "claude-login"
	Model      = "model"
	LayerShell = "layer-shell"
	Audio      = "audio"
	Tray       = "tray"
)

// Check is one result. Detail is technical and contains no account data.
type Check struct {
	ID string
	OK bool
	// Optional means that the application works without it.
	Optional bool
	Detail   string
}

const timeout = 10 * time.Second

// Run does all the checks except the speech model, which the caller knows.
func Run(ctx context.Context, c config.ClaudeConfig) []Check {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	checks := []func() Check{
		func() Check { return claude(ctx, c) },
		func() Check { return login(ctx, c) },
		func() Check { return capture(ctx) },
		func() Check { return library(LayerShell, "libgtk-layer-shell.so.0") },
		func() Check { return tray(ctx) },
	}
	out := make([]Check, len(checks))
	done := make(chan struct{})
	for i, f := range checks {
		go func() { out[i] = f(); done <- struct{}{} }()
	}
	for range checks {
		<-done
	}
	return out
}

func claude(ctx context.Context, c config.ClaudeConfig) Check {
	v, err := llm.Version(ctx, c.Path)
	if err != nil {
		return Check{ID: Claude, Detail: err.Error()}
	}
	return Check{ID: Claude, OK: true, Detail: v}
}

func login(ctx context.Context, c config.ClaudeConfig) Check {
	in, err := llm.SignedIn(ctx, c.Path, c.ConfigDir)
	var e *llm.Error
	switch {
	case errors.As(err, &e) && e.Kind == llm.Missing:
		return Check{ID: Login, Detail: "claude is not installed"}
	case err != nil:
		return Check{ID: Login, Detail: err.Error()}
	case !in:
		return Check{ID: Login, Detail: "run: claude auth login"}
	}
	return Check{ID: Login, OK: true}
}

func capture(ctx context.Context) Check {
	for _, tool := range []string{"pw-record", "pw-dump", "stdbuf"} {
		if _, err := exec.LookPath(tool); err != nil {
			return Check{ID: Audio, Detail: tool + " is not installed"}
		}
	}
	devices, err := audio.ListDevices(ctx)
	if err != nil {
		return Check{ID: Audio, Detail: err.Error()}
	}
	n := map[audio.Input]int{}
	for _, d := range devices {
		n[d.Input]++
	}
	return Check{ID: Audio, OK: n[audio.Microphone] > 0,
		Detail: fmt.Sprintf("%d microphones, %d outputs", n[audio.Microphone], n[audio.System])}
}

func library(id, name string) Check {
	c := Check{ID: id, Optional: true}
	if _, err := purego.Dlopen(name, purego.RTLD_LAZY); err != nil {
		c.Detail = name + " is not installed"
		return c
	}
	c.OK = true
	return c
}

// tray looks for a panel that shows icons, since creating one never fails.
func tray(ctx context.Context) Check {
	c := library(Tray, "libayatana-appindicator3.so.1")
	if !c.OK {
		return c
	}
	out, err := exec.CommandContext(ctx, "busctl", "--user", "--json=short", "get-property",
		"org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher",
		"org.kde.StatusNotifierWatcher", "IsStatusNotifierHostRegistered").Output()
	var v struct{ Data bool }
	if err != nil || json.Unmarshal(out, &v) != nil || !v.Data {
		c.OK, c.Detail = false, "no panel shows tray icons"
	}
	return c
}

// Session describes the desktop, for reports.
func Session() string {
	return strings.TrimSpace(os.Getenv("XDG_CURRENT_DESKTOP") + " " + os.Getenv("XDG_SESSION_TYPE"))
}
