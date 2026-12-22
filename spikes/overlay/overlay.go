package main

import (
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// overlayView is UI-thread state: goroutines change it inside Window.Update.
type overlayView struct {
	live        string
	suggestions []string
	builds      int
	clicks      int
	win         *mygo.Window
}

func (o *overlayView) build(c *ui.Context) {
	o.builds++
	// The root paints the theme's background unless told not to.
	c.Root().Background(ui.Transparent)
	ui.Column(c).Grow(1).Padding(10, 14).Gap(4).Radius(12).Background(ui.RGBA(12, 14, 20, 0.86)).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, o.live).FontSize(12).TextColor(ui.RGB(170, 180, 195)).MaxLines(1).Grow(1)
			ui.Row(c).DragWindow().Children(func() {
				ui.Text(c, "drag").FontSize(11).TextColor(ui.RGB(120, 130, 145))
			})
			if ui.Button(c, fmt.Sprintf("clicked %d", o.clicks)).Clicked() {
				o.clicks++
				logf("button clicked")
			}
		})
		for _, s := range o.suggestions {
			ui.Text(c, s).FontSize(18).TextColor(ui.RGB(255, 255, 255)).MaxLines(1)
		}
	})
}

func newOverlay(x, y, w, h int) (*mygo.Window, *overlayView) {
	v := &overlayView{live: "listening", suggestions: []string{"first suggestion", "second suggestion", "third suggestion"}}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: "prompter overlay spike",
		// These four, with no Parent and no Panel, select layer shell.
		Frameless: true, Transparent: true, AlwaysOnTop: true, SkipTaskbar: true,
		Hidden: true, Width: w, Height: h,
		Position: &mygo.Point{X: x, Y: y},
		Content:  ui.View(v.build),
	})
	v.win = win
	win.OnFocus(func() { logf("EVENT focus") })
	win.OnBlur(func() { logf("EVENT blur") })
	win.OnShow(func() { logf("EVENT show") })
	win.OnHide(func() { logf("EVENT hide") })
	win.OnMove(func() { logf("EVENT move bounds=%+v", win.Bounds()) })
	win.OnResize(func() { logf("EVENT resize bounds=%+v", win.Bounds()) })
	return win, v
}

// showOverlay shows it MyGo's way, or with the keyboard fix (-keyboard none).
func showOverlay(win *mygo.Window, keyboard string) {
	if keyboard == "mygo" {
		win.ShowInactive()
		return
	}
	if err := showWithoutKeyboard(win); err != nil {
		logf("showWithoutKeyboard: %v", err)
		win.ShowInactive()
	}
}

func scriptedOverlay(keyboard string) {
	p := mygo.Screen.PrimaryDisplay().Bounds
	const w, h = 420, 130
	win, v := newOverlay(p.X+(p.Width-w)/2, p.Y+40, w, h)
	state := func(step string) {
		logf("STEP %s: visible=%v focused=%v top=%v bounds=%+v builds=%d", step, win.IsVisible(), win.IsFocused(), win.IsAlwaysOnTop(), win.Bounds(), v.builds)
	}
	go func() {
		pause := func() { time.Sleep(700 * time.Millisecond) }
		logf("DO ShowInactive")
		showOverlay(win, keyboard)
		pause()
		state("shown")
		if path := os.Getenv("SPIKE_CAPTURE"); path != "" {
			if b, err := win.CapturePage(); err != nil {
				logf("capture: %v", err)
			} else {
				_ = os.WriteFile(path, b, 0o600)
			}
		}
		logf("DO 20 updates")
		for i := range 20 {
			win.Update(func() { v.live = fmt.Sprintf("update %d", i) })
			time.Sleep(30 * time.Millisecond)
		}
		state("updated")
		logf("DO SetPosition")
		win.SetPosition(p.X+60, p.Y+90)
		pause()
		state("moved")
		logf("DO SetSize")
		win.SetSize(500, 170)
		pause()
		state("resized")
		logf("DO SetInputRegion(handle)")
		win.SetInputRegion([]mygo.Rectangle{{X: 400, Y: 0, Width: 100, Height: 40}})
		pause()
		logf("DO SetInputRegion(empty)")
		win.SetInputRegion([]mygo.Rectangle{})
		pause()
		logf("DO SetInputRegion(nil)")
		win.SetInputRegion(nil)
		pause()
		logf("DO SetIgnoreMouseEvents(true)")
		win.SetIgnoreMouseEvents(true)
		pause()
		logf("DO Hide")
		win.Hide()
		pause()
		state("hidden")
		logf("DO ShowInactive again")
		showOverlay(win, keyboard)
		pause()
		state("shown again")
		for _, d := range mygo.Screen.Displays() {
			if !d.Primary {
				logf("DO move to display %q", d.Label)
				win.SetPosition(d.Bounds.X+60, d.Bounds.Y+60)
				pause()
				state("other display")
				break
			}
		}
		logf("DO Hide, Show")
		win.Hide()
		pause()
		win.Show()
		pause()
		state("Show()")
		logf("DO Close")
		win.Close()
		mygo.App.Quit()
	}()
}

func manual(d time.Duration, x, y int, through, region bool, keyboard string) {
	p := mygo.Screen.PrimaryDisplay().Bounds
	const w, h = 640, 150
	if x < 0 {
		x = p.X + (p.Width-w)/2
	}
	win, v := newOverlay(x, p.Y+y, w, h)
	if through {
		win.SetIgnoreMouseEvents(true)
	}
	if region {
		win.SetInputRegion([]mygo.Rectangle{{X: w - 160, Y: 0, Width: 160, Height: 45}})
	}
	showOverlay(win, keyboard)
	go func() {
		for left := d; left > 0; left -= time.Second {
			win.Update(func() { v.live = fmt.Sprintf("closes in %v", left) })
			time.Sleep(time.Second)
		}
		mygo.App.Quit()
	}()
}
