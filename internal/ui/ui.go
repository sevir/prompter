// Package ui is the desktop interface: the overlay, the main window and the tray icon.
//
// The state lives in app and in small values derived from it, apart from the views. Views
// run on the UI thread only; other goroutines reach it through host.post and host.sync.
package ui

import (
	"context"
	"log/slog"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/session"
)

// Options connect the interface to the rest of the application.
type Options struct {
	Controller *session.Controller
	Config     config.Config
	// ConfigErr says that the settings file could not be read and where its copy is.
	ConfigErr  error
	SaveConfig func(config.Config) error
	Devices    func(context.Context) ([]audio.Device, error)
	Model      Model
	Checks     func(context.Context) []Check
	// Commands receives CommandShow and CommandQuit from the socket.
	Commands <-chan string
	Log      *slog.Logger
	Version  string
}

// The values of Options.Commands.
const (
	CommandShow = "show"
	CommandQuit = "quit"
)

// Model is the speech model on this computer.
type Model interface {
	Installed() bool
	// Size is the size of the download in bytes.
	Size() int64
	// Download calls progress often, from any goroutine. It returns when ctx is cancelled.
	Download(ctx context.Context, progress func(done, total int64)) error
}

// Check is the result of one check of the system.
type Check struct {
	ID string
	OK bool
	// Optional means that the application works without it.
	Optional bool
	Detail   string
}

// The checks that the interface can explain. It finds out CheckLayerShell by itself, since
// only the window knows, and replaces what Options.Checks says about it.
const (
	CheckClaude     = "claude"
	CheckLogin      = "claude-login"
	CheckModel      = "model"
	CheckLayerShell = "layer-shell"
	CheckAudio      = "audio"
	CheckTray       = "tray"
)
