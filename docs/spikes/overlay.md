# M0 spike · Overlay, tray and main window with MyGo

2026-12-22. Code: `spikes/overlay/`. Labels: **[measured]** seen in a run here, **[source]** read
in the source or docs of the exact version, **[not verified]** still open.

## Answers

| Question | Answer |
|---|---|
| MyGo version | Pin **v0.11.1**. Not v1.0.0-beta.14: its overlay is an ordinary window on this machine |
| Layer surface on COSMIC? | Yes, on the overlay layer [measured] |
| Stays out of keyboard focus? | **No, not as MyGo ships it.** Each show takes the keyboard. A small workaround fixes it [measured] |
| Move, resize, hide, show at runtime | Yes [measured] |
| Click-through | The right input regions reach the compositor [measured]. The effect with a real pointer is [not verified] |
| Above a full-screen app | [not verified], see the manual checks |
| MyGo and sherpa-onnx in one binary | Yes [measured] |
| Tray | Works with COSMIC's own status applet, menu included [measured, nested]. Not seen on the real panel |
| UI tests without a display | Yes, `ui.NewTester` [measured] |

## How it was tested

During the spike **no monitor was connected**: every DRM connector was `disconnected` and the
session's compositor advertised no `wl_output`. So there were two environments:

- **Real session** (`wayland-1`): protocol traces only. Nothing could be displayed.
- **Nested**: the same installed `cosmic-comp` (commit `78c4065`) with its winit backend inside a
  private Xvfb, one 1280x800 output at scale 1, with its own config and state directories. A small
  GTK window (the "victim") held the focus and logged when it lost it.

No synthetic input and no full-screen window were used in either. Not covered: real GPU output,
fractional scale, several monitors, unplugging a monitor.

## 1. MyGo version

| | v0.9.2 | v0.11.1 | v1.0.0-beta.14 |
|---|---|---|---|
| Date | 2026-11-16 | 2026-12-02 | 2026-12-17 (GitHub marks it "Latest") |
| Toolkit | GTK 3 | GTK 3 | GTK 4.14+, Vulkan |
| Layer shell library | `libgtk-layer-shell.so.0` | the same, installed (0.8.2) | `libgtk4-layer-shell.so.0`, **not installed**, no apt candidate here |
| UI model | immediate mode | immediate mode | retained, signals: views are rewritten |
| Overlay without the keyboard | no | no | `WindowOptions.DisableFocus` |

- The analysis says v0.11.1 is the latest. It is the latest **0.x**; 1.0 betas started on 2026-12-07.
- With beta.14 the same overlay became an `xdg_toplevel`, not a layer surface [measured, nested].
- v0.9.2 to v0.11.1, relevant to us: transparent frameless windows fixed on Linux, attached popups
  fit the window, stable tray identity, layer keyboard handling reworked for KWin and old
  gtk-layer-shell (no change for COSMIC) [source: release notes, diff of `internal/linux/layer.go`].
- Moving to 1.0 later means rewriting `internal/ui` views (`docs/ui/migration.md`, `mygo migrate-ui`)
  and shipping `libgtk4-layer-shell.so.0`. Keep view code thin and state outside the views.
  Look again when 1.0 is final.

## 2. Overlay

### It is a layer surface

`Frameless`, `Transparent`, `AlwaysOnTop`, `SkipTaskbar`, no `Parent`, no `Panel` [measured]:

```
get_layer_surface(…, wl_output, 3 /* overlay */, "overlay")   namespace = program name
set_keyboard_interactivity(2 /* on demand */)
set_exclusive_zone(-1)   set_anchor(5 /* top|left */)   set_margin(40, 0, 0, 430)
```

### It steals the keyboard, contrary to the analysis

MyGo's docs say it takes the keyboard "only when clicked". On COSMIC that is false:

- **[measured, both environments]** `wl_keyboard.enter` arrives as the surface maps, after
  `ShowInactive`, at the first show and at every show after a hide. In the nested run the victim
  lost the focus at once and got it back only when the overlay was hidden.
- **[source]** `cosmic-comp` `src/shell/mod.rs`, `map_layer`: a surface on the top or overlay layer
  gets the focus when it maps unless its interactivity is `None`. MyGo has the needed path (map with
  `None`) but uses it for KWin only, and v0.11.1 has no option for it.

**Workaround [measured, nested]**: map the surface ourselves with mode `None`
(`spikes/overlay/layerfix_linux.go`). The victim then kept the focus through show, 20 text
updates, move, resize, four input region changes, hide and show again.

```go
// UI thread. purego is already a dependency of MyGo.
h := win.NativeHandle() // GtkWindow*
if h == 0 || !gtkLayerIsLayerWindow(h) { return errNotLayer }
gtkLayerSetKeyboardMode(h, 0) // none
gtkWidgetShow(h)              // maps with "none"
win.ShowInactive()            // MyGo's bookkeeping; it sets "on demand" again
gtkLayerSetKeyboardMode(h, 0) // so set "none" again before the next commit
```

- Use this for **every** show. `win.Show()` or a bare `win.ShowInactive()` on a hidden overlay
  steals the keyboard again.
- With mode `None` the overlay can never take text input. Buttons should still work with the
  pointer [not verified]. Put every text field in the main window.
- MyGo's `OnShow` does not fire for these shows [measured].
- `Window.Update` never changed the focus [measured].
- Alternatives: a one-line fork through `replace`, or an upstream request to backport `DisableFocus`.
  The workaround uses public API only (`NativeHandle`), so it is preferred.

### Position, size, visibility

- MyGo always anchors top and left, and turns global coordinates into an output plus margins
  [source]. There is no API for other anchors, so compute "top centre" from
  `mygo.Screen.PrimaryDisplay().Bounds` or `Displays()`.
- `SetPosition` sends new margins and `SetSize` a new size, both on the live surface, without
  remapping [measured].
- The output is chosen by the point given: a position inside another display's `Bounds` selects that
  display [source]. Moving a visible overlay to another monitor is [not verified].
- `Hide` destroys the layer surface; the next show creates one with the same place, size and input
  region [measured].
- `Element.DragWindow()` moves layer surfaces by changing margins [source; dragging not verified].
- `SetAlwaysOnTop(false)` cannot turn it back into a normal window [source].

### Click-through

`SetInputRegion(rects)`, an empty slice (nothing takes clicks), `nil` (everything does) and
`SetIgnoreMouseEvents(true)` each sent the expected `wl_region` and a commit at once, also while the
overlay was idle [measured].

- `nil` and an empty slice mean **opposite** things.
- Rectangles are in window coordinates and do not follow the layout: set them again after a resize.

### No outputs

With no monitor, `Screen.Displays()` is empty and `PrimaryDisplay()` has zero bounds, so centring
gave x = -210 [measured]. Place the overlay only when a display exists, and again from
`Screen.OnDisplaysChanged`. What happens to a visible overlay when its monitor is unplugged is
[not verified]; recreate the window if `OnClosed` fires unexpectedly.

## 3. MyGo and sherpa-onnx together

- Links and runs: sherpa-onnx 1.13.8, onnxruntime 1.28.2, in the process that opened the windows
  [measured]. Only a version call was made, no recognition.
- MyGo needs no cgo (it loads GTK at run time with purego). sherpa-onnx does, so builds need `gcc`.
- Binary: 16 MB, 11.3 MB with `-s -w`. Libraries needed beside it: `libsherpa-onnx-c-api.so`
  (5.1 MB) and `libonnxruntime.so` (27 MB). `libsherpa-onnx-cxx-api.so` is not needed. Total 42 MB.
- **A plain `go build` only runs on the build machine**: its RUNPATH is the Go module cache.
  For packages, this works [measured: the loader took both files from `lib/`]:

  ```
  go build -ldflags '-s -w -r $ORIGIN/lib' -o dist/prompter ./cmd/prompter
  # copy the two .so files to dist/lib/
  ```

  The module cache path stays second in RUNPATH. It is harmless but shows the builder's home
  directory; strip it in the .deb build. `libonnxruntime.so` is found through the
  `$ORIGIN` RPATH of the sherpa library, so keep both in one directory.
- .deb dependencies: `libgtk-3-0t64`, `libgtk-layer-shell0`, `libayatana-appindicator3-1`.

## 4. Tray, main window, widgets, tests

**Tray.** With COSMIC's `cosmic-applet-status-area` on a private bus, the icon registered both
when the applet was already running and when it started later, exported its menu ("Pause", "Quit")
and unregistered at exit [measured, nested].

- `NewTray` returned **no error when no tray host existed** (the real session, without a panel).
  Never make the tray the only way back to the window; the socket commands cover it.
- `ToolTip` is not exported on Linux [measured]. Show state with `SetIcon` and menu labels.
- Give a fixed `TrayOptions.ID`. The published id is program name plus ID.

**Main window.** Opens, updates, and hides on close with `OnClose` + `PreventDefault` + `Hide`,
while a real quit closes it [measured].

- `ShowInactive` on a **normal** window still got the keyboard on COSMIC [measured, real session].
  Open it only when the user asks.
- With auto-tiling, COSMIC ignored the requested 380x360 and gave 1716x1354 [measured]. Views must
  handle any size.

**Widgets** used in the spike: `ui.TextArea` (multi-line), `ui.Select`, `ui.Slider`, `ui.Switch`,
`ui.Scroll`, `ui.Button`, `ui.Text`. Also available: `TextInput`, `Checkbox`, `NumberInput`,
`Combobox`, `Tabs`, `Segmented`, lists, toasts and the `ui/markdown` package [docs/ui].

**Goroutines.** `win.Update(func(){…})` runs on the UI thread, then redraws; it does not wait.
`mygo.RunOnMain` waits and does not redraw. In 20 updates 30 ms apart each one rebuilt the view,
so batch ASR partials to about one per frame.

**Tests.** `ui.NewTester(view, w, h)` renders in memory: `Click`, `Type`, `Key`, `Advance`, `HasText`,
`Image`. `ui_test.go` passes with `WAYLAND_DISPLAY` and `DISPLAY` unset [measured]. To imitate
`Window.Update`, change the state and call `tt.Frame()`. Focus and layer behaviour need a real
compositor; the nested `cosmic-comp` is a candidate for an opt-in test.

**Global shortcuts.** The `GlobalShortcuts` portal is absent on this desktop [measured], which
confirms the analysis: use the socket plus COSMIC's keyboard settings.

## Recommended design

```go
func (a *App) ready() {
	d := mygo.Screen.PrimaryDisplay().Bounds // zero when there is no monitor
	a.overlay = mygo.NewWindow(mygo.WindowOptions{
		Frameless: true, Transparent: true, AlwaysOnTop: true, SkipTaskbar: true, // layer shell
		Hidden:   true, // always show through showWithoutKeyboard
		Position: &mygo.Point{X: d.X + (d.Width-w)/2, Y: d.Y + 40}, Width: w, Height: h,
		Content:  ui.View(a.overlayView.Build), // starts with c.Root().Background(ui.Transparent)
	})
	a.overlay.SetIgnoreMouseEvents(true) // or SetInputRegion for a drag handle
	if err := showWithoutKeyboard(a.overlay); err != nil {
		// GNOME or library missing: tell the user; a normal window will take the focus
	}

	a.main = mygo.NewWindow(mygo.WindowOptions{Title: "prompter", Hidden: true, Content: ui.View(a.mainView.Build)})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.quitting = true })
	a.main.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting { e.PreventDefault(); a.main.Hide() }
	})
	a.tray, _ = mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: icon, Menu: menu}) // nil error proves nothing
}
```

Default to a fully click-through overlay controlled by the socket commands. It avoids covering the
meeting's controls. Make "move the overlay" an explicit mode that sets an input region.

Changes for `docs/01-analysis.md` 4.6: the version statement, and "takes the keyboard only when
clicked", which is false on COSMIC without the workaround.

## Manual checks for José

With a monitor connected, from a terminal in the COSMIC session:

```
cd /www/prompter/spikes/overlay && GOTOOLCHAIN=go1.27.3 go build -o overlay .
```

Every mode closes itself.

1. **Keyboard.** `sleep 3; ./overlay manual -for 30s`, then click into an editor within 3 seconds
   and keep typing. Expected: no key is lost when it appears. For contrast, add `-keyboard mygo`:
   typing should stop reaching the editor.
2. **Full screen.** Start `sleep 5; ./overlay manual -for 30s`, then put a video or call in full
   screen. Expected: the overlay is above it and the video does not leave full screen.
3. **Click-through.** `./overlay manual -for 30s -through` over a browser: links under it work, and
   so does the wheel. With `-region` instead, only the top right corner (drag, button) takes clicks.
4. **Pointer.** `./overlay manual -for 30s`: the button counts clicks while the editor keeps the
   keyboard, and dragging the word "drag" moves the overlay smoothly.
5. **Second monitor and scale.** `./overlay displays` lists the monitors; then
   `./overlay manual -x <x inside the other one>`. Expected: right monitor, sharp text. Unplug it
   while the overlay shows and note what happens.
6. **Tray.** `./overlay main` shows a red dot in the panel for about 4 seconds; its menu has "Pause"
   and "Quit".
