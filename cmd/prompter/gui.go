package main

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/doctor"
	"github.com/sevir/prompter/internal/ipc"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/model"
	"github.com/sevir/prompter/internal/session"
	"github.com/sevir/prompter/internal/ui"
)

func deps(store *model.Store, log *slog.Logger) session.Deps {
	return session.Deps{
		Recognizer: recognizers(store),
		Source: func(in audio.Input, device string) audio.Source {
			return audio.NewPipeWire(audio.Options{Input: in, Device: device, Log: log})
		},
		Backend: func(c config.ClaudeConfig) llm.Backend {
			return llm.NewClaude(llm.Options{Path: c.Path, Model: c.Model, ConfigDir: c.ConfigDir, Logger: log})
		},
		Log: log,
	}
}

func gui(ctx context.Context) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := loadConfig()
	if err != nil {
		// The broken file is kept until the user changes a setting.
		log.Error("using the default settings", "err", err)
	}
	cfgPath, err := config.Path()
	if err != nil {
		return err
	}
	store, err := modelStore()
	if err != nil {
		return err
	}
	socket, err := ipc.Path()
	if err != nil {
		return err
	}
	ctl := session.New(cfg, deps(store, log))
	defer ctl.Close()

	commands := make(chan string, 8)
	h := handler{ctl: ctl, ready: store.Installed, window: commands, save: func(c config.Config) error { return c.Save(cfgPath) }}
	server, err := ipc.Listen(socket, h.handle)
	if errors.Is(err, ipc.ErrRunning) {
		_, err := ipc.Call(ctx, socket, ipc.Request{Command: "show"})
		return err
	}
	if err != nil {
		return err
	}
	defer server.Close()
	defer context.AfterFunc(ctx, func() { commands <- ui.CommandQuit })()

	return ui.Run(ui.Options{
		Controller: ctl,
		Config:     cfg,
		SaveConfig: func(c config.Config) error { return c.Save(cfgPath) },
		Devices:    audio.ListDevices,
		Model:      store,
		Checks: func(ctx context.Context) []ui.Check {
			var out []ui.Check
			for _, c := range doctor.Run(ctx, ctl.Config().Claude) {
				out = append(out, ui.Check(c))
			}
			return out
		},
		Commands: commands,
		Log:      log,
		Version:  version,
	})
}

// handler runs the commands that arrive through the socket.
type handler struct {
	ctl    *session.Controller
	ready  func() bool // the speech models are installed
	window chan<- string
	save   func(config.Config) error
}

func (h handler) handle(r ipc.Request) ipc.Reply {
	fail := func(err error) ipc.Reply {
		if err != nil {
			return ipc.Reply{Error: err.Error()}
		}
		return ipc.Reply{}
	}
	show := func(c string) {
		select {
		case h.window <- c:
		default: // many are waiting already
		}
	}
	switch r.Command {
	case "toggle":
		// The first start needs the privacy notice and the models: the window explains it.
		if h.ctl.State().Phase == session.Stopped && (!h.ctl.Config().PrivacyAccepted || !h.ready()) {
			show(ui.CommandShow)
			return ipc.Reply{Error: "finish the first steps in the window"}
		}
		if h.ctl.Toggle() {
			return ipc.Reply{Text: "listening"}
		}
		return ipc.Reply{Text: "paused"}
	case "suggest":
		return fail(h.ctl.Suggest())
	case "dismiss":
		return fail(h.ctl.Dismiss())
	case "mode":
		m := config.Mode(r.Arg)
		if !m.Valid() {
			return ipc.Reply{Error: "unknown mode"}
		}
		return fail(h.save(h.ctl.EditConfig(func(c *config.Config) { c.Mode = m })))
	case "show":
		show(ui.CommandShow)
	case "quit":
		show(ui.CommandQuit)
	case "status":
		s := h.ctl.State()
		phase := map[session.Phase]string{session.Stopped: "paused", session.Loading: "loading", session.Listening: "listening"}[s.Phase]
		return ipc.Reply{Text: phase + ", " + string(s.Mode) + " mode"}
	default:
		return ipc.Reply{Error: "unknown command"}
	}
	return ipc.Reply{}
}
