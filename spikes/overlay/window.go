package main

import (
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type mainView struct {
	notes, mode string
	pause       float64
	on          bool
	history     []string
	starts      int
}

func (m *mainView) build(c *ui.Context) {
	ui.Column(c).Grow(1).Padding(12).Gap(8).Children(func() {
		ui.Select(c, &m.mode, []string{"continue", "translate"}).Label("Mode")
		ui.Slider(c, &m.pause, 200, 2000).Label("Pause")
		ui.Switch(c, &m.on).Label("Listening")
		ui.TextArea(c, &m.notes).Label("Notes").Placeholder("Session notes").Height(70)
		if ui.Button(c, "Start").Clicked() {
			m.starts++
		}
		ui.Scroll(c).Grow(1).Gap(2).Children(func() {
			for i, h := range m.history {
				ui.Text(c, h).Key(i)
			}
		})
	})
}

func mainWindow() {
	v := &mainView{mode: "continue", pause: 700}
	// Hidden, then ShowInactive: the test must not take José's keyboard.
	win := mygo.NewWindow(mygo.WindowOptions{Title: "prompter main spike", Width: 380, Height: 360, Hidden: true, Content: ui.View(v.build)})
	quitting := false
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
	win.OnClose(func(e *mygo.CloseEvent) {
		logf("EVENT close quitting=%v", quitting)
		if !quitting {
			e.PreventDefault()
			win.Hide()
		}
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID: "prompter-spike", Icon: trayPNG(), ToolTip: "prompter spike",
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: "Pause", Click: func(*mygo.MenuItem, *mygo.Window) { logf("tray pause") }},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}),
	})
	logf("tray err=%v", err)
	win.ShowInactive()
	go func() {
		for i := range 10 {
			win.Update(func() { v.history = append(v.history, fmt.Sprintf("line %d", i)) })
			time.Sleep(150 * time.Millisecond)
		}
		logf("STEP main: visible=%v focused=%v bounds=%+v", win.IsVisible(), win.IsFocused(), win.Bounds())
		if path := os.Getenv("SPIKE_CAPTURE"); path != "" {
			b, err := win.CapturePage()
			logf("capture %d bytes err=%v", len(b), err)
			_ = os.WriteFile(path, b, 0o600)
		}
		time.Sleep(1500 * time.Millisecond)
		win.Close() // hides to the tray
		time.Sleep(700 * time.Millisecond)
		logf("STEP closed to tray: visible=%v destroyed=%v", win.IsVisible(), win.IsDestroyed())
		if tray != nil {
			tray.Destroy()
		}
		mygo.App.Quit()
	}()
}
