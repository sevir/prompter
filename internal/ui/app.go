package ui

import (
	"context"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
	"github.com/sevir/prompter/internal/session"
)

const (
	// frame is the shortest time between two updates of the windows.
	frame = 16 * time.Millisecond
	// previewTime is how long the overlay stays after a change of its settings.
	previewTime = 3 * time.Second
)

// host is what needs real windows. Tests replace it.
type host interface {
	// post runs f on the UI thread later; sync waits for it.
	post(f func())
	sync(f func())
	// render brings the windows and the tray up to date. UI thread only.
	render()
	// layerShell reports whether the overlay can stay above other windows, once known.
	layerShell() (ok, known bool)
	// saveDialog asks for a file name. It blocks, so it is not for the UI thread.
	saveDialog(name string) (string, error)
	// overlayPlace returns where the overlay is, relative to the primary display.
	overlayPlace() (x, y int, ok bool)
	// show, hide and quit act on the main window and the application.
	show()
	hide()
	quit()
}

type page int

const (
	pageSession page = iota
	pageSettings
)

// app is the state of the interface. Fields after "UI thread" belong to that thread.
type app struct {
	o      Options
	host   host
	feed   feed
	worker *worker
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}
	now    func() time.Time

	downloaded, downloadSize atomic.Int64

	// UI thread.
	snap    snapshot
	cfg     config.Config
	lang    i18n.Lang
	page    page
	form    form
	toasts  []toast // shown with the next frame of the main window
	saveErr error

	checks     []Check
	checking   bool
	devices    []audio.Device
	devicesErr error

	modelReady  bool
	downloading bool
	downloadErr error
	cancelDown  context.CancelFunc

	moving       bool
	previewUntil time.Time
	previewTimer *time.Timer

	closing     bool // the question about closing shows
	closingSeen bool
	lists       [2]ui.ListState
}

type toast struct {
	text   string
	action string
	run    func()
}

func newApp(o Options, h host) *app {
	ctx, stop := context.WithCancel(context.Background())
	a := &app{o: o, host: h, ctx: ctx, stop: stop, wake: make(chan struct{}, 1), now: time.Now}
	a.worker = newWorker(o.Controller, o.SaveConfig, func(err error) {
		h.post(func() { a.saveErr = err; h.render() })
	})
	a.modelReady = o.Model.Installed()
	a.feed.observe(o.Controller.State)
	a.refresh()
	return a
}

// start begins to follow the controller. The UI thread must be running.
func (a *app) start() {
	a.o.Controller.OnChange(func() {
		a.feed.observe(a.o.Controller.State)
		a.changed()
	})
	a.feed.observe(a.o.Controller.State)
	a.changed()
	a.wg.Go(a.follow)
	a.wg.Go(a.commands)
	a.host.post(func() { a.runChecks(); a.loadDevices() })
}

// close ends all goroutines and saves the settings that wait. The UI thread must accept
// or drop calls, not hold them.
func (a *app) close() {
	a.o.Controller.OnChange(func() {})
	a.stop()
	a.wg.Wait()
	a.worker.close()
}

// changed asks for an update of the windows. It never blocks.
func (a *app) changed() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// follow updates the windows after changes, at most once per frame however many there are.
func (a *app) follow() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.wake:
		}
		a.host.sync(func() { a.refresh(); a.host.render() })
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(frame):
		}
	}
}

func (a *app) commands() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case c, ok := <-a.o.Commands:
			if !ok {
				return
			}
			a.host.post(func() {
				switch c {
				case CommandShow:
					a.host.show()
				case CommandQuit:
					a.host.quit()
				}
			})
		}
	}
}

// refresh reads the state again. UI thread only, as everything below.
func (a *app) refresh() {
	a.snap = a.feed.snapshot()
	a.cfg = a.worker.config()
	a.lang = i18n.Resolve(a.cfg.UILanguage)
}

func (a *app) t(k i18n.Key, args ...any) string { return a.lang.T(k, args...) }

// edit changes the settings: the views at once, the controller and the file soon after.
func (a *app) edit(f func(*config.Config)) { a.change(false, f) }

// editNow is for choices that are not repeated quickly.
func (a *app) editNow(f func(*config.Config)) { a.change(true, f) }

func (a *app) change(now bool, f func(*config.Config)) {
	a.worker.edit(now, func(c *config.Config) { f(c); c.Fix() })
	a.refresh()
	a.host.render()
}

func (a *app) listening() bool { return a.snap.Phase != session.Stopped }

// canStart says whether listening is allowed and possible.
func (a *app) canStart() bool { return a.cfg.PrivacyAccepted && a.modelReady }

func (a *app) toggle() {
	if a.listening() {
		a.worker.do(a.o.Controller.Stop)
		return
	}
	if !a.canStart() {
		a.page = pageSession // it says what is missing
		a.host.show()
		return
	}
	a.worker.do(a.o.Controller.Start)
}

func (a *app) setMode(m config.Mode) {
	if m != a.cfg.Mode {
		a.editNow(func(c *config.Config) { c.Mode = m })
	}
}

func (a *app) say(text string) { a.toasts = append(a.toasts, toast{text: text}) }

// overlay is what the overlay shows now, and whether it is visible.
func (a *app) overlay(displays []rect) (overlayContent, bool) {
	preview := a.moving || a.now().Before(a.previewUntil)
	o := overlayOf(a.snap, a.cfg, a.lang, preview, a.moving, a.now())
	o.Bottom = fromBottom(a.cfg.Overlay, displays, overlayHeight(a.cfg.Overlay, a.cfg.Mode))
	return o, a.snap.Phase == session.Listening || preview
}

// editOverlay changes the overlay and shows it for a moment.
func (a *app) editOverlay(f func(*config.OverlayConfig)) {
	a.previewUntil = a.now().Add(previewTime)
	if a.previewTimer != nil {
		a.previewTimer.Stop()
	}
	a.previewTimer = time.AfterFunc(previewTime+frame, a.changed)
	a.edit(func(c *config.Config) { f(&c.Overlay) })
}

func (a *app) startMoving() {
	a.moving = true
	a.host.render()
}

// stopMoving keeps the position if save is set.
func (a *app) stopMoving(save bool) {
	if !a.moving {
		return
	}
	x, y, ok := a.host.overlayPlace()
	a.moving = false
	if save && ok {
		a.editOverlay(func(o *config.OverlayConfig) { o.Position, o.X, o.Y = "custom", x, y })
		return
	}
	a.host.render()
}

// background runs f outside the UI thread and then done on it.
func (a *app) background(f func(context.Context), done func()) {
	a.wg.Go(func() {
		f(a.ctx)
		if a.ctx.Err() == nil {
			a.host.post(func() { done(); a.host.render() })
		}
	})
}

func (a *app) runChecks() {
	if a.checking {
		return
	}
	a.checking = true
	var got []Check
	var model bool
	a.background(func(ctx context.Context) {
		got = a.o.Checks(ctx)
		model = a.o.Model.Installed()
	}, func() {
		a.checks, a.checking = got, false
		if !a.downloading {
			a.modelReady = model
		}
	})
}

// results are the checks with what only the interface knows.
func (a *app) results() []Check {
	out := slices.Clone(a.checks)
	set := func(c Check) {
		i := slices.IndexFunc(out, func(x Check) bool { return x.ID == c.ID })
		if i < 0 {
			out = append(out, c)
		} else {
			out[i] = c
		}
	}
	if len(out) == 0 {
		return nil
	}
	set(Check{ID: CheckModel, OK: a.modelReady})
	if ok, known := a.host.layerShell(); known {
		set(Check{ID: CheckLayerShell, OK: ok, Optional: true})
	}
	return out
}

func (a *app) loadDevices() {
	var list []audio.Device
	var err error
	a.background(func(ctx context.Context) { list, err = a.o.Devices(ctx) }, func() {
		a.devicesErr = err
		if err == nil {
			a.devices = list
		}
	})
}

func (a *app) download() {
	if a.downloading {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.downloading, a.downloadErr, a.cancelDown = true, nil, cancel
	a.downloaded.Store(0)
	a.downloadSize.Store(a.o.Model.Size())
	var err error
	var installed bool
	a.background(func(context.Context) {
		err = a.o.Model.Download(ctx, func(done, total int64) {
			a.downloaded.Store(done)
			if total > 0 {
				a.downloadSize.Store(total)
			}
			a.changed()
		})
		if ctx.Err() != nil {
			err = nil // the user cancelled
		}
		cancel()
		installed = a.o.Model.Installed()
	}, func() {
		a.downloading, a.downloadErr, a.modelReady = false, err, installed
	})
}

func (a *app) saveText() {
	text, name := a.snap.text(a.cfg.Mode), "prompter-"+a.now().Format("2006-01-02-1504")+".txt"
	var path string
	var err error
	a.background(func(context.Context) {
		if path, err = a.host.saveDialog(name); err == nil && path != "" {
			err = os.WriteFile(path, []byte(text), 0o600)
		}
	}, func() {
		switch {
		case err != nil:
			a.say(a.t("text.save_failed", oneLine(err)))
		case path != "":
			a.say(a.t("text.saved", path))
		}
	})
}

// askClose is called when the user closes the window. It reports whether to hide it now;
// the first time it explains how to come back instead.
func (a *app) askClose() bool {
	if a.closingSeen {
		return true
	}
	a.closing = true
	return false
}
