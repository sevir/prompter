package audio

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// recorder reads a capture and checks the rules that always hold.
type recorder struct {
	t      *testing.T
	ch     <-chan Event
	cancel context.CancelFunc
	end    time.Duration
	first  bool
	gap    bool // a gap since the last call to a wait function
}

func start(t *testing.T, s Source) *recorder {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &recorder{t: t, ch: s.Start(ctx), cancel: cancel, first: true}
	t.Cleanup(r.stop)
	return r
}

func (r *recorder) stop() {
	r.cancel()
	for range r.ch {
	}
}

func (r *recorder) next() Event {
	r.t.Helper()
	select {
	case e, ok := <-r.ch:
		if !ok {
			r.t.Fatal("the capture ended")
		}
		if e.Pos < r.end {
			r.t.Fatalf("position went back from %v to %v", r.end, e.Pos)
		}
		if len(e.Samples) > 0 {
			if !r.first && !e.Gap && e.Pos != r.end {
				r.t.Fatalf("jump from %v to %v without Gap", r.end, e.Pos)
			}
			if r.first && e.Gap {
				r.t.Fatal("Gap before any audio")
			}
			r.first = false
			r.end = e.Pos + duration(len(e.Samples))
			r.gap = r.gap || e.Gap
		}
		return e
	case <-time.After(10 * time.Second):
		r.t.Fatal("no event")
	}
	panic("unreachable")
}

// status waits for the next status and requires its state.
func (r *recorder) status(want State) Status {
	r.t.Helper()
	for {
		if e := r.next(); e.Status != nil {
			if e.Status.State != want {
				r.t.Fatalf("status %+v, want state %d", *e.Status, want)
			}
			return *e.Status
		}
	}
}

// until skips statuses up to one with the state and device.
func (r *recorder) until(want State, device string) Status {
	r.t.Helper()
	for {
		if e := r.next(); e.Status != nil && e.Status.State == want && e.Status.Device.Name == device {
			return *e.Status
		}
	}
}

// audio reads d of sound and requires that all of it comes from device.
func (r *recorder) audio(device string, d time.Duration) {
	r.t.Helper()
	r.gap = false
	for got := 0; duration(got) < d; {
		e := r.next()
		if e.Status != nil {
			r.t.Fatalf("status %+v during audio", *e.Status)
		}
		for _, v := range e.Samples {
			if v != level(device) {
				r.t.Fatalf("sample %d is not from %s", v, device)
			}
		}
		got += len(e.Samples)
	}
}

func TestCaptureNamedMicrophone(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	r := start(t, w.source(Microphone, "mic-bb"))
	r.status(Starting)
	st := r.status(Capturing)
	if want := (Device{Microphone, "mic-bb", "Label of mic-bb", false}); st.Device != want {
		t.Errorf("device %+v, want %+v", st.Device, want)
	}
	r.audio("mic-bb", 200*time.Millisecond)

	args, _ := os.ReadFile(filepath.Join(w.dir, "args"))
	for _, want := range []string{"C --target mic-bb ", "node.dont-fallback=true", "node.dont-reconnect=true",
		"node.dont-move=true", "state.restore-props=false", "--rate 16000 --channels 1 --format s16 --raw --latency 20ms -"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("pw-record arguments %q lack %q", args, want)
		}
	}
	if strings.Contains(string(args), "capture.sink") {
		t.Error("microphone capture asks for a sink")
	}

	// A new default does not affect a device chosen by name.
	w.change(func(s *worldState) { s.DefaultSource = "mic-bb" })
	w.change(func(s *worldState) { s.DefaultSource = "mic-a" })
	r.audio("mic-bb", 200*time.Millisecond)
	if r.gap {
		t.Error("unexpected gap")
	}
}

func TestSystemFollowsDefault(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	r := start(t, w.source(System, ""))
	r.status(Starting)
	if st := r.status(Capturing); st.Device.Name != "sink-aaa" || !st.Device.Default {
		t.Errorf("device %+v", st.Device)
	}
	r.audio("sink-aaa", 100*time.Millisecond)
	args, _ := os.ReadFile(filepath.Join(w.dir, "args"))
	if !strings.Contains(string(args), "stream.capture.sink=true") {
		t.Errorf("arguments %q", args)
	}
	w.change(func(s *worldState) { s.DefaultSink = "sink-bbbb" })
	r.until(Capturing, "sink-bbbb")
	r.audio("sink-bbbb", 100*time.Millisecond)
	if !r.gap {
		t.Error("no gap after changing device")
	}
}

func TestDeviceLostAndBack(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	w.change(func(s *worldState) { s.Sources = []string{"mic-bb"} })
	r := start(t, w.source(Microphone, "mic-a"))
	r.status(Starting)
	r.status(DeviceLost)
	for range 2 {
		w.change(func(s *worldState) { s.Sources = []string{"mic-a", "mic-bb"} })
		r.until(Capturing, "mic-a")
		r.audio("mic-a", 100*time.Millisecond)
		w.change(func(s *worldState) { s.Sources = []string{"mic-bb"} })
		if st := r.status(DeviceLost); st.Device.Name != "mic-a" || st.Device.Label == "" {
			t.Errorf("lost %+v", st.Device)
		}
	}
	// It waits: no other microphone is used and no status is repeated.
	select {
	case e := <-r.ch:
		t.Errorf("unexpected event %+v", e)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestDefaultSourceIsNotAMicrophone(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	w.change(func(s *worldState) { s.DefaultSource = "sink-aaa" })
	r := start(t, w.source(Microphone, ""))
	r.status(Starting)
	r.status(DeviceLost)
	w.change(func(s *worldState) { s.DefaultSource = "mic-a" })
	r.status(Capturing)
}

func TestWrongLinkDeliversNothing(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	w.change(func(s *worldState) { s.Mode = "link:mic-bb" })
	r := start(t, w.source(Microphone, "mic-a"))
	r.status(Starting)
	for {
		e := r.next()
		if len(e.Samples) > 0 {
			t.Fatal("audio from an unverified link")
		}
		if e.Status != nil && e.Status.State == Stalled {
			if !strings.Contains(e.Status.Err.Error(), "mic-bb") {
				t.Errorf("error %v", e.Status.Err)
			}
			break
		}
	}
	w.change(func(s *worldState) { s.Mode = "" })
	r.until(Capturing, "mic-a")
	r.audio("mic-a", 100*time.Millisecond)
}

func TestNeverLinkedDeliversNothing(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	w.change(func(s *worldState) { s.Mode = "no-link" })
	p := w.source(Microphone, "mic-a")
	p.timing.start = 500 * time.Millisecond
	r := start(t, p)
	for {
		e := r.next()
		if len(e.Samples) > 0 {
			t.Fatal("audio from an unverified link")
		}
		if e.Status != nil && e.Status.State == Stalled {
			return
		}
	}
}

func TestStallAndCrashRecover(t *testing.T) {
	for _, mode := range []string{"stall", "no manager", "crash", "down"} {
		t.Run(mode, func(t *testing.T) {
			checkLeaks(t)
			w := newWorld(t)
			r := start(t, w.source(Microphone, ""))
			r.status(Starting)
			r.status(Capturing)
			r.audio("mic-a", 100*time.Millisecond)
			w.change(func(s *worldState) {
				switch mode {
				case "no manager":
					s.NoManager = true
				case "down":
					s.Down = true
				default:
					s.Mode = mode
				}
			})
			for {
				if e := r.next(); e.Status != nil && e.Status.State == Stalled {
					if e.Status.Err == nil {
						t.Error("Stalled without an error")
					}
					if mode == "stall" && !errors.Is(e.Status.Err, ErrNotResponding) {
						t.Errorf("error %v", e.Status.Err)
					}
					break
				}
			}
			w.change(func(s *worldState) { s.Mode, s.NoManager, s.Down = "", false, false })
			r.until(Capturing, "mic-a")
			r.audio("mic-a", 100*time.Millisecond)
		})
	}
}

func TestStubbornProcessIsKilled(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	w.change(func(s *worldState) { s.Mode = "stubborn" })
	r := start(t, w.source(Microphone, "mic-a"))
	r.status(Starting)
	r.status(Capturing)
	r.audio("mic-a", 50*time.Millisecond)
	began := time.Now()
	r.stop()
	if d := time.Since(began); d > 2*time.Second {
		t.Errorf("stop took %v", d)
	}
	if c := children(); len(c) > 0 {
		t.Errorf("the channel closed with children %v alive", c)
	}
}

func TestSlowReaderGetsGap(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	p := w.source(Microphone, "mic-a")
	p.timing.queue = 200 * time.Millisecond
	r := start(t, p)
	r.status(Starting)
	r.status(Capturing)
	r.audio("mic-a", 50*time.Millisecond)
	time.Sleep(700 * time.Millisecond)
	r.audio("mic-a", 300*time.Millisecond)
	if !r.gap {
		t.Error("no gap after a pause of the reader")
	}
}

func TestCancelWithoutReader(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch := w.source(Microphone, "mic-a").Start(ctx)
	time.Sleep(300 * time.Millisecond)
	cancel()
	for range ch {
	}
}

func TestMissingTool(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	p := w.source(Microphone, "")
	p.PWRecord = filepath.Join(w.dir, "absent")
	r := start(t, p)
	r.status(Starting)
	if st := r.status(Failed); !errors.Is(st.Err, ErrMissingTool) {
		t.Errorf("error %v", st.Err)
	}
	if _, ok := <-r.ch; ok {
		t.Error("the channel is open after Failed")
	}
}

func TestToolsDieWithTheApplication(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	app := exec.Command(filepath.Join(w.dir, "app"))
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	var pids []string
	for deadline := time.Now().Add(5 * time.Second); len(pids) < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the capture did not start")
		}
		pids = childrenOf(app.Process.Pid)
	}
	app.Process.Kill()
	app.Wait()
	for _, pid := range pids {
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			stat, err := os.ReadFile("/proc/" + pid + "/stat")
			if err != nil || strings.Contains(string(stat), ") Z ") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("process %s survived", pid)
			}
		}
	}
}
