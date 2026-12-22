// Command overlay is the M0 spike for prompter's windows: a layer-shell overlay,
// a tray icon and a normal window with MyGo, linked with sherpa-onnx.
//
//	overlay sherpa               print the sherpa-onnx version, no window
//	overlay displays             print the displays MyGo sees, no window
//	overlay overlay              scripted overlay test, closes itself
//	overlay main                 small normal window plus tray, closes itself
//	overlay manual -for 60s      overlay for a person to try (see docs/spikes/overlay.md)
//
// Run it with WAYLAND_DEBUG=1 to see the protocol.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"time"

	"github.com/egoist/mygo"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

var start = time.Now()

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "SPIKE %6.3f "+format+"\n", append([]any{time.Since(start).Seconds()}, a...)...)
}

func main() {
	mode := "sherpa"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	dur := fs.Duration("for", 60*time.Second, "how long manual mode stays up")
	through := fs.Bool("through", false, "manual: let every click through")
	region := fs.Bool("region", false, "manual: only the right-hand handle takes clicks")
	x := fs.Int("x", -1, "global x of the overlay, -1 centres it on the primary display")
	y := fs.Int("y", 40, "distance from the top of the display")
	keyboard := fs.String("keyboard", "none", "none: overlay that never takes the keyboard; mygo: MyGo's own mode")
	if len(os.Args) > 2 {
		_ = fs.Parse(os.Args[2:])
	}

	// Proves both libraries live in one process.
	logf("sherpa-onnx %s (%s), onnxruntime %s", sherpa.GetVersion(), sherpa.GetGitSha1(), sherpa.GetOnnxruntimeVersion())
	if mode == "sherpa" {
		return
	}
	mygo.App.WhenReady(func() {
		for _, d := range mygo.Screen.Displays() {
			logf("display %q bounds=%+v work=%+v scale=%v primary=%v", d.Label, d.Bounds, d.WorkArea, d.ScaleFactor, d.Primary)
		}
		switch mode {
		case "displays":
			mygo.App.Quit()
		case "overlay":
			scriptedOverlay(*keyboard)
		case "main":
			mainWindow()
		case "manual":
			manual(*dur, *x, *y, *through, *region, *keyboard)
		default:
			logf("unknown mode %q", mode)
			mygo.App.Quit()
		}
	})
	if err := mygo.App.Run(); err != nil {
		logf("run: %v", err)
		os.Exit(1)
	}
	logf("exit")
}

func trayPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			if dx, dy := x-16, y-16; dx*dx+dy*dy < 150 {
				img.Set(x, y, color.RGBA{230, 60, 60, 255})
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
