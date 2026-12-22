package ui

import (
	"bytes"
	"image/png"

	"github.com/egoist/mygo/ui"
)

func svg(body string) *ui.SVG {
	s, err := ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
	if err != nil {
		panic(err) // a constant of this file is wrong
	}
	return s
}

var (
	iconMove  = svg(`<path d="M12 3v18M3 12h18M9 6l3-3 3 3M9 18l3 3 3-3M6 9l-3 3 3 3M18 9l3 3-3 3"/>`)
	iconCheck = svg(`<path d="M5 12.5l4.5 4.5L19 7.5"/>`)
	iconAlert = svg(`<path d="M12 4L2.8 19.5h18.4zM12 10v4M12 17v.1"/>`)
	iconPlay  = svg(`<path d="M8 5.5v13l10.5-6.5z" fill="currentColor"/>`)
	iconPause = svg(`<path d="M9 6v12M15 6v12" stroke-width="3.2"/>`)

	bubble        = `M5 3.5h14a2.5 2.5 0 0 1 2.5 2.5v9a2.5 2.5 0 0 1-2.5 2.5h-7l-5 4v-4H5A2.5 2.5 0 0 1 2.5 15V6A2.5 2.5 0 0 1 5 3.5z`
	trayListening = svg(`<path d="` + bubble + `" fill="currentColor"/><path d="M7 10.5v0M12 10.5v0M17 10.5v0" stroke="#ffffff" stroke-width="2.8"/>`)
	trayPaused    = svg(`<path d="` + bubble + `"/><path d="M10 8.2v4.6M14 8.2v4.6"/>`)
	trayProblem   = svg(`<path d="` + bubble + `" fill="currentColor"/><path d="M12 6.8v4.4M12 14.4v.1" stroke="#1a1205" stroke-width="2.6"/>`)
)

// trayImage draws an icon of the tray as PNG. Panels can be light or dark and do not tell,
// so the colours stand out on both.
func trayImage(state trayState) []byte {
	icon, color := trayPaused, ui.Hex("#8f959f")
	switch state {
	case trayIsListening:
		icon, color = trayListening, ui.Hex("#12a071")
	case trayHasProblem:
		icon, color = trayProblem, ui.Hex("#f59e0b")
	}
	img := ui.Render(func(c *ui.Context) {
		c.Root().Background(ui.Transparent)
		ui.Column(c).Fill().Center().Children(func() { ui.Icon(c, icon).Size(24, 24).TextColor(color) })
	}, 24, 24, 2)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil
	}
	return b.Bytes()
}
