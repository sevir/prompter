package main

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

// MyGo v0.11.1 shows an overlay with keyboard interactivity "on demand".
// cosmic-comp focuses any top or overlay layer surface that maps with an
// interactivity other than "none" (Shell::map_layer), so every ShowInactive
// takes the keyboard from the app in use. MyGo resets the mode at each show and
// has no option for it, so the surface is mapped here, with the mode at "none".
var layer struct {
	once sync.Once
	err  error

	isLayer func(win uintptr) bool
	setMode func(win uintptr, mode int32)
	getMode func(win uintptr) int32
	show    func(widget uintptr)
}

const keyboardNone = 0

func loadLayer() error {
	layer.once.Do(func() {
		ls, err := purego.Dlopen("libgtk-layer-shell.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			layer.err = err
			return
		}
		gtk, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			layer.err = err
			return
		}
		purego.RegisterLibFunc(&layer.isLayer, ls, "gtk_layer_is_layer_window")
		purego.RegisterLibFunc(&layer.setMode, ls, "gtk_layer_set_keyboard_mode")
		purego.RegisterLibFunc(&layer.getMode, ls, "gtk_layer_get_keyboard_mode")
		purego.RegisterLibFunc(&layer.show, gtk, "gtk_widget_show")
	})
	return layer.err
}

// showWithoutKeyboard shows an overlay that never takes the keyboard, not even
// when clicked. It returns an error, and shows nothing, where the window is not
// a layer surface: there the caller decides (GNOME, library missing).
func showWithoutKeyboard(win *mygo.Window) error {
	if err := loadLayer(); err != nil {
		return err
	}
	var err error
	mygo.RunOnMain(func() {
		h := win.NativeHandle()
		if h == 0 || !layer.isLayer(h) {
			err = errors.New("the overlay is not a layer surface")
			return
		}
		layer.setMode(h, keyboardNone)
		layer.show(h)                  // maps with the mode above
		win.ShowInactive()             // MyGo's own bookkeeping; asks for on demand again
		layer.setMode(h, keyboardNone) // and back, before the next commit
	})
	return err
}
