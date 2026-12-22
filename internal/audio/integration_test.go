package audio

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// lab is a private PipeWire server without hardware: its own socket and state, and a
// WirePlumber profile that loads no device monitors. No real device can be captured.
type lab struct {
	t           *testing.T
	wireplumber *exec.Cmd
}

func newLab(t *testing.T) *lab {
	if os.Getenv("PROMPTER_REAL_PIPEWIRE") != "1" {
		t.Skip("set PROMPTER_REAL_PIPEWIRE=1 to run against a private PipeWire server")
	}
	dir, err := os.MkdirTemp("", "prompter-lab-") // short: it holds a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, v := range []string{"XDG_RUNTIME_DIR", "PIPEWIRE_RUNTIME_DIR", "XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(v, dir)
	}
	t.Setenv("PIPEWIRE_REMOTE", "")
	os.Unsetenv("PIPEWIRE_REMOTE")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "disabled:")

	l := &lab{t: t}
	l.daemon("pipewire")
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, "pipewire-0")); err == nil {
			break
		}
		if i > 100 {
			t.Fatal("PipeWire did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	l.startManager()
	l.node("lab_mic_a", "Audio/Source/Virtual", 2000)
	l.node("lab_mic_b", "Audio/Source/Virtual", 1900)
	l.node("lab_sink_a", "Audio/Sink", 1000)
	l.node("lab_sink_b", "Audio/Sink", 900)

	// Refuse to go on if this is not the private server.
	out := l.run("pw-dump")
	var objects []dumpObject
	if err := json.Unmarshal([]byte(out), &objects); err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o.Type == "PipeWire:Interface:Device" {
			t.Fatal("the test server has hardware devices")
		}
	}
	return l
}

func (l *lab) daemon(argv ...string) *exec.Cmd {
	l.t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { end(cmd) })
	return cmd
}

func end(cmd *exec.Cmd) {
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
}

func (l *lab) startManager() {
	l.wireplumber = l.daemon("wireplumber", "-p", "policy")
	time.Sleep(time.Second)
}

func (l *lab) run(argv ...string) string {
	l.t.Helper()
	out, err := exec.Command(argv[0], argv[1:]...).Output()
	if err != nil {
		l.t.Fatalf("%v: %v", argv, err)
	}
	return string(out)
}

func (l *lab) node(name, class string, priority int) {
	l.t.Helper()
	p, _ := json.Marshal(map[string]any{
		"factory.name": "support.null-audio-sink", "node.name": name, "media.class": class,
		"node.description": "Lab " + name, "audio.position": "MONO", "priority.session": priority,
		"object.linger": true,
	})
	l.run("pw-cli", "create-node", "adapter", string(p))
	time.Sleep(200 * time.Millisecond)
}

// tone plays a sine into one input port of the lab until the test ends.
func (l *lab) tone(port string, hz float64) {
	l.t.Helper()
	name := "tone-" + strings.ReplaceAll(port, ":", "-")
	cmd := exec.Command("pw-play", "--target", "0", "-P", "{ node.name="+name+" }",
		"--rate", "48000", "--channels", "1", "--format", "s16", "--raw", "-")
	in, err := cmd.StdinPipe()
	if err != nil {
		l.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { end(cmd) })
	go func() {
		b := make([]byte, 9600) // 100 ms: a whole number of cycles
		for i := range len(b) / 2 {
			v := int16(16384 * math.Sin(2*math.Pi*hz*float64(i)/48000))
			b[2*i], b[2*i+1] = byte(v), byte(v>>8)
		}
		for {
			if _, err := io.WriteString(in, string(b)); err != nil {
				return
			}
		}
	}()
	time.Sleep(300 * time.Millisecond)
	l.run("pw-link", name+":output_MONO", port)
}

// hears reads until 200 ms of sound at hz has arrived, skipping what is in flight.
func (r *recorder) hears(hz float64) {
	r.t.Helper()
	var window []int16
	for deadline := time.Now().Add(5 * time.Second); ; {
		window = append(window, r.next().Samples...)
		if len(window) >= 3200+3200 {
			if amp, rest := fit(window, hz); amp > 0.4 && rest < 0.01 {
				return
			} else if time.Now().After(deadline) {
				r.t.Fatalf("no tone of %v Hz: amplitude %.3f, residue %.3f", hz, amp, rest)
			}
			window = nil
		}
	}
}

func TestRealPipeWire(t *testing.T) {
	l := newLab(t)
	l.tone("lab_mic_a:input_MONO", 400)
	l.tone("lab_mic_b:input_MONO", 600)
	l.tone("lab_sink_a:playback_MONO", 800)
	l.tone("lab_sink_b:playback_MONO", 1000)

	ds, err := ListDevices(context.Background())
	if err != nil || len(ds) != 4 || !ds[0].Default || ds[0].Name != "lab_mic_a" || ds[0].Label != "Lab lab_mic_a" {
		t.Fatalf("devices %+v, error %v", ds, err)
	}

	named := start(t, NewPipeWire(Options{Input: Microphone, Device: "lab_mic_a"}))
	named.until(Capturing, "lab_mic_a")
	named.hears(400)

	follow := start(t, NewPipeWire(Options{Input: System}))
	follow.until(Capturing, "lab_sink_a")
	follow.hears(800)
	l.run("pw-metadata", "0", "default.configured.audio.sink", `{"name":"lab_sink_b"}`, "Spa:String:JSON")
	follow.until(Capturing, "lab_sink_b")
	follow.hears(1000)
	follow.stop()

	// The named microphone disappears: silence, not the other one.
	l.run("pw-cli", "destroy", "lab_mic_a")
	named.until(DeviceLost, "lab_mic_a")
	time.Sleep(500 * time.Millisecond)
	l.node("lab_mic_a", "Audio/Source/Virtual", 2000)
	named.until(Capturing, "lab_mic_a")
	l.run("pw-link", "tone-lab_mic_a-input_MONO:output_MONO", "lab_mic_a:input_MONO")
	named.hears(400)

	end(l.wireplumber)
	for {
		if e := named.next(); e.Status != nil && e.Status.State == Stalled {
			break
		}
	}
	l.startManager()
	named.until(Capturing, "lab_mic_a")
	named.stop()

	if state := l.run("sh", "-c", `cat "$XDG_STATE_HOME"/wireplumber/stream-properties || true`); strings.Contains(state, "Input/Audio") {
		t.Errorf("WirePlumber saved the state of our stream:\n%s", state)
	}
	if left := children(); len(left) != 6 { // pipewire, wireplumber and four tones
		t.Errorf("%d child processes, want 6", len(left))
	}
}
