package ui

import (
	"embed"
	"io/fs"
	"log/slog"
	"slices"
	"time"

	"github.com/egoist/mygo"
	mygoi18n "github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// controls has the few words that MyGo itself says, such as the menu of a text field.
//
//go:embed controls
var controls embed.FS

// Run shows the interface and blocks until the user quits. It must be called from the main
// goroutine. The caller closes the controller afterwards.
func Run(o Options) error { return runWith(o, func(*windows) {}) }

// runWith calls ready on the UI thread once the windows exist.
func runWith(o Options, ready func(*windows)) error {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	files, err := fs.Sub(controls, "controls")
	if err != nil {
		return err
	}
	catalog, err := mygoi18n.NewCatalog(files, "en")
	if err != nil {
		return err
	}
	mygoi18n.Register(catalog)
	mygo.App.SetName("prompter")

	w := &windows{log: o.Log}
	mygo.App.OnWindowAllClosed(func() {}) // the tray and the socket keep it alive
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { w.leave() })
	mygo.App.WhenReady(func() { w.open(o); ready(w) })
	err = mygo.App.Run()
	w.leave()
	if w.a != nil {
		w.a.close()
	}
	return err
}

// windows owns what is native: two windows and the tray icon. It implements host.
// All fields belong to the UI thread.
type windows struct {
	a   *app
	log *slog.Logger

	main *mygo.Window

	over      *mygo.Window
	view      overlayView
	at        rect
	overShown bool
	overLayer bool
	through   bool
	displays  []rect
	// retryAt is when a lost overlay can be made again.
	retryAt time.Time

	tray     *mygo.Tray
	trayLook trayLook
	trayBad  bool
	locale   string
	leaving  bool
}

func (w *windows) open(o Options) {
	w.a = newApp(o, w)
	w.view.done = func() { w.a.stopMoving(true) }
	w.displays = displays()
	mygo.Screen.OnDisplaysChanged(func() { w.displaysChanged() })
	if len(w.displays) > 0 {
		w.openOverlay() // hidden: it tells whether there is a layer shell
	}
	w.show()
	w.a.start()
}

// leave prepares the end: nothing is drawn after it.
func (w *windows) leave() {
	w.leaving = true
	if w.tray != nil {
		w.tray.Destroy()
		w.tray = nil
	}
}

func (w *windows) post(f func()) {
	mygo.App.WhenReady(func() { // once it is ready, this only queues f
		if !w.leaving {
			f()
		}
	})
}

func (w *windows) sync(f func()) {
	mygo.RunOnMain(func() {
		if !w.leaving {
			f()
		}
	})
}

func (w *windows) quit() { mygo.App.Quit() }

func (w *windows) saveDialog(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: w.main, DefaultPath: name})
}

// render brings everything up to date with the state.
func (w *windows) render() {
	if w.leaving || w.a == nil {
		return
	}
	if l := w.a.cfg.UILanguage; l != w.locale {
		w.locale = l
		mygo.App.SetLocale(l)
	}
	w.renderOverlay()
	w.renderTray()
	if w.main != nil && w.main.IsVisible() {
		w.main.Invalidate()
	}
}

// Main window.

func (w *windows) show() {
	if w.leaving {
		return
	}
	if w.main == nil {
		w.openMain()
	}
	w.main.Invalidate()
	w.main.Show()
	w.main.Focus()
}

func (w *windows) hide() {
	if w.main != nil {
		w.main.Hide()
	}
}

func (w *windows) openMain() {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: "Prompter", Width: 980, Height: 680, MinWidth: 340, MinHeight: 360,
		Hidden: true, Content: ui.View(w.a.build),
	})
	w.main = win
	win.OnClose(func(e *mygo.CloseEvent) {
		if w.leaving {
			return
		}
		e.PreventDefault()
		if w.a.askClose() {
			win.Hide()
		} else {
			win.Invalidate()
		}
	})
	win.OnClosed(func() {
		if w.main == win {
			w.main = nil
		}
	})
}

// Overlay.

func displays() []rect {
	var out []rect
	for _, d := range mygo.Screen.Displays() {
		r := rect{d.Bounds.X, d.Bounds.Y, d.Bounds.Width, d.Bounds.Height}
		if d.Primary {
			out = slices.Insert(out, 0, r)
		} else {
			out = append(out, r)
		}
	}
	return out
}

func (w *windows) displaysChanged() {
	if w.leaving {
		return
	}
	now := displays()
	if slices.Equal(now, w.displays) {
		return
	}
	w.log.Info("displays changed", "count", len(now))
	w.displays = now
	// A surface can stay on a display that is gone: it is shown again on a current one.
	w.hideOverlay()
	w.a.moving = w.a.moving && len(now) > 0
	if w.over == nil && len(now) > 0 {
		w.openOverlay()
	}
	w.render()
}

func (w *windows) layerShell() (ok, known bool) { return w.overLayer, w.over != nil }

func (w *windows) overlayPlace() (x, y int, ok bool) {
	if len(w.displays) == 0 {
		return 0, 0, false
	}
	at := w.at
	if w.over != nil && w.overShown {
		b := w.over.Bounds()
		at = rect{b.X, b.Y, b.Width, b.Height}
	}
	return at.X - w.displays[0].X, at.Y - w.displays[0].Y, true
}

func (w *windows) openOverlay() {
	w.placeOverlay()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: "Prompter overlay",
		// These four, without a parent, make it a layer above all windows.
		Frameless: true, Transparent: true, AlwaysOnTop: true, SkipTaskbar: true,
		DisableShadow: true, DisableResize: true, Hidden: true, IgnoreMouseEvents: true,
		Position: &mygo.Point{X: w.at.X, Y: w.at.Y}, Width: max(w.at.W, 320), Height: max(w.at.H, 80),
		Content: ui.View(w.view.build),
	})
	w.over, w.overShown, w.through = win, false, true
	w.overLayer = isLayer(win)
	w.log.Info("overlay created", "layer_shell", w.overLayer)
	win.OnClosed(func() {
		if w.over != win || w.leaving {
			return
		}
		w.log.Warn("the overlay was closed; it will be opened again")
		w.over, w.overShown = nil, false
		w.retryAt = time.Now().Add(time.Second)
		time.AfterFunc(time.Second+frame, w.a.changed)
	})
}

// placeOverlay computes where the overlay goes. It reports false without displays.
func (w *windows) placeOverlay() bool {
	cfg := w.a.cfg
	at, ok := place(cfg.Overlay, w.displays, overlayHeight(cfg.Overlay, cfg.Mode))
	if ok {
		w.at = at
	}
	return ok
}

func (w *windows) hideOverlay() {
	if w.over != nil && w.overShown {
		w.overShown = false
		w.over.Hide()
	}
}

func (w *windows) renderOverlay() {
	content, visible := w.a.overlay(w.displays)
	if visible && w.over == nil {
		if len(w.displays) == 0 || time.Now().Before(w.retryAt) {
			return
		}
		w.openOverlay()
	}
	if w.over == nil {
		return
	}
	before := w.at
	placed := w.placeOverlay()
	if !placed || !visible {
		w.hideOverlay()
		return
	}
	if !w.a.moving && (before != w.at || w.bounds() != w.at) {
		w.over.SetBounds(mygo.Rectangle{X: w.at.X, Y: w.at.Y, Width: w.at.W, Height: w.at.H})
	}
	if !w.overShown {
		w.view.reset()
	}
	if !content.equal(w.view.content) || !w.overShown {
		w.view.content = content
		w.over.Invalidate()
	}
	if through := !w.a.moving; through != w.through {
		w.through = through
		w.over.SetIgnoreMouseEvents(through)
	}
	if !w.overShown {
		w.overShown = true
		if w.overLayer {
			showWithoutKeyboard(w.over)
		} else {
			w.over.ShowInactive()
		}
	}
}

// bounds is where the overlay is. An ordinary window does not know its position.
func (w *windows) bounds() rect {
	if !w.overLayer {
		return w.at
	}
	b := w.over.Bounds()
	return rect{b.X, b.Y, b.Width, b.Height}
}

// Tray.

func (w *windows) renderTray() {
	look := w.a.trayLook()
	if w.trayBad || w.tray != nil && look == w.trayLook {
		return
	}
	icon, tip, menu := trayImage(look.state), look.tip(), w.a.trayMenu(look)
	if w.tray == nil {
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: icon, ToolTip: tip, Menu: menu})
		if err != nil {
			w.trayBad = true
			w.log.Warn("no tray icon", "err", err)
			return
		}
		w.tray, w.trayLook = tray, look
		return
	}
	if look.state != w.trayLook.state {
		if err := w.tray.SetIcon(icon, false); err != nil {
			w.log.Warn("tray icon", "err", err)
		}
		w.tray.SetToolTip(tip)
	}
	w.tray.SetMenu(menu)
	w.trayLook = look
}
