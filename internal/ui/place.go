package ui

import "github.com/sevir/prompter/internal/config"

// rect is a rectangle on the desktop.
type rect struct{ X, Y, W, H int }

func (r rect) contains(x, y int) bool { return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H }

const (
	// The overlay stays near the webcam at the top, below a panel, or above a dock.
	topMargin    = 44
	bottomMargin = 72
	sideMargin   = 8
)

// place returns where the overlay goes on the displays, the primary one first, for a wanted
// height. A custom position is relative to the primary display, and can lie on another one.
// It is moved as little as needed to be visible. Without displays there is no place.
func place(o config.OverlayConfig, displays []rect, height int) (rect, bool) {
	if len(displays) == 0 || displays[0].W <= 0 || displays[0].H <= 0 {
		return rect{}, false
	}
	d := displays[0]
	r := rect{W: o.Width, H: height}
	if o.Position == "custom" {
		r.X, r.Y = d.X+o.X, d.Y+o.Y
		for _, other := range displays {
			if other.contains(r.X+r.W/2, r.Y+r.H/2) {
				d = other
				break
			}
		}
	}
	r.W = min(r.W, d.W-2*sideMargin)
	r.H = min(r.H, d.H-2*sideMargin)
	switch o.Position {
	case "custom":
	case "bottom":
		r.X, r.Y = d.X+(d.W-r.W)/2, d.Y+d.H-r.H-bottomMargin
	default:
		r.X, r.Y = d.X+(d.W-r.W)/2, d.Y+topMargin
	}
	r.X = max(d.X, min(r.X, d.X+d.W-r.W))
	r.Y = max(d.Y, min(r.Y, d.Y+d.H-r.H))
	return r, true
}

// fromBottom reports whether the overlay grows upwards: its fixed line is then the last.
func fromBottom(o config.OverlayConfig, displays []rect, height int) bool {
	r, ok := place(o, displays, height)
	if !ok || o.Position != "custom" {
		return o.Position == "bottom"
	}
	for _, d := range displays {
		if d.contains(r.X+r.W/2, r.Y+r.H/2) {
			return r.Y+r.H/2 > d.Y+d.H/2
		}
	}
	return false
}
