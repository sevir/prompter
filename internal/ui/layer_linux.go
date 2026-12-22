package ui

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

// MyGo shows an overlay with keyboard interactivity "on demand", and cosmic-comp gives the
// keyboard to any overlay that appears with a mode other than "none". It would take it from
// the meeting each time. MyGo has no option for it, so the window is shown here with the
// mode at "none". See docs/spikes/overlay.md.
var layer struct {
	once sync.Once
	err  error

	isLayer func(win uintptr) bool
	setMode func(win uintptr, mode int32)
	show    func(widget uintptr)
}

const keyboardNone = 0

func loadLayer() error {
	layer.once.Do(func() {
		open := func(name string) uintptr {
			lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil && layer.err == nil {
				layer.err = err
			}
			return lib
		}
		shell, gtk := open("libgtk-layer-shell.so.0"), open("libgtk-3.so.0")
		if layer.err != nil {
			return
		}
		purego.RegisterLibFunc(&layer.isLayer, shell, "gtk_layer_is_layer_window")
		purego.RegisterLibFunc(&layer.setMode, shell, "gtk_layer_set_keyboard_mode")
		purego.RegisterLibFunc(&layer.show, gtk, "gtk_widget_show")
	})
	return layer.err
}

// isLayer reports whether a window is a surface above all others. UI thread only.
func isLayer(win *mygo.Window) bool {
	h := win.NativeHandle()
	return h != 0 && loadLayer() == nil && layer.isLayer(h)
}

// showWithoutKeyboard shows a layer window that never takes the keyboard, not even when it
// is clicked. UI thread only.
func showWithoutKeyboard(win *mygo.Window) {
	h := win.NativeHandle()
	layer.setMode(h, keyboardNone)
	layer.show(h)                  // appears with the mode above
	win.ShowInactive()             // for MyGo's records; it sets "on demand" again
	layer.setMode(h, keyboardNone) // and back, before the next commit
}
