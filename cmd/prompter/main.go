// Command prompter suggests how to continue when you stop to think while speaking English,
// and shows live captions in Spanish.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/doctor"
	"github.com/sevir/prompter/internal/ipc"
)

// version is set by the package build.
var version = "dev"

const usage = `Usage: prompter [command]

Without a command it opens the application, or shows its window when it is running.

Commands for the running application (bind them to keys in your desktop's settings):
  toggle                     start or pause listening
  suggest                    show suggestions now; again gives different ones
  dismiss                    hide the suggestions
  mode continue|translate    change the mode
  show                       open the main window
  status                     print what it is doing
  quit                       close the application

Other commands:
  doctor                     check what the application needs
  download                   download the speech models
  listen [options]           transcribe in the terminal; see "prompter listen -h"
  version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "prompter:", err)
		}
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return gui(ctx)
	}
	switch cmd := args[0]; cmd {
	case "toggle", "suggest", "dismiss", "show", "status", "quit":
		return send(ctx, out, ipc.Request{Command: cmd})
	case "mode":
		if len(args) != 2 || !config.Mode(args[1]).Valid() {
			return errors.New("use: prompter mode continue|translate")
		}
		return send(ctx, out, ipc.Request{Command: cmd, Arg: args[1]})
	case "doctor":
		return runDoctor(ctx, out)
	case "download":
		return download(ctx, out)
	case "listen":
		return listen(ctx, args[1:], out)
	case "version", "--version":
		_, err := fmt.Fprintln(out, "prompter", version)
		return err
	case "help", "-h", "--help":
		_, err := fmt.Fprint(out, usage)
		return err
	default:
		return fmt.Errorf("unknown command %q; see prompter help", cmd)
	}
}

func send(ctx context.Context, out io.Writer, req ipc.Request) error {
	path, err := ipc.Path()
	if err != nil {
		return err
	}
	r, err := ipc.Call(ctx, path, req)
	if err != nil {
		return err
	}
	if r.Text != "" {
		fmt.Fprintln(out, r.Text)
	}
	return nil
}

func runDoctor(ctx context.Context, out io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(out, "configuration:", err)
	}
	store, err := modelStore()
	if err != nil {
		return err
	}
	checks := doctor.Run(ctx, cfg.Claude)
	checks = append(checks, doctor.Check{ID: doctor.Model, OK: store.Installed(), Detail: store.Dir})
	fmt.Fprintf(out, "prompter %s, %s\n", version, doctor.Session())
	missing := 0
	for _, c := range checks {
		mark := "ok"
		switch {
		case !c.OK && c.Optional:
			mark = "warning"
		case !c.OK:
			mark = "MISSING"
			missing++
		}
		fmt.Fprintf(out, "  %-8s %-13s %s\n", mark, c.ID, c.Detail)
	}
	if missing > 0 {
		return fmt.Errorf("%d requirements are missing", missing)
	}
	return nil
}

func download(ctx context.Context, out io.Writer) error {
	store, err := modelStore()
	if err != nil {
		return err
	}
	var last time.Time
	err = store.Download(ctx, func(done, total int64) {
		if time.Since(last) > time.Second || done == total {
			last = time.Now()
			fmt.Fprintf(out, "\r%d of %d MB", done>>20, total>>20)
		}
	})
	fmt.Fprintln(out)
	return err
}

func loadConfig() (config.Config, error) {
	path, err := config.Path()
	if err != nil {
		return config.Default(), err
	}
	return config.Load(path)
}
