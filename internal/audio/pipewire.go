package audio

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

var (
	// ErrNotResponding means that PipeWire or its session manager does not work.
	ErrNotResponding = errors.New("the audio service is not responding")
	// ErrMissingTool means that a program needed for the capture is not installed.
	ErrMissingTool = errors.New("a required program is missing")
)

// Options configures a PipeWire capture.
type Options struct {
	Input Input
	// Device is a Device.Name, or empty to follow the system default.
	Device string
	// Log receives timings and device names, never audio. Nil disables it.
	Log *slog.Logger
	// Program paths; empty means to search PATH.
	PWRecord, PWDump, Stdbuf string
}

// timing has the limits of the capture. Tests shorten them.
type timing struct {
	start   time.Duration // from process start to the first bytes
	stall   time.Duration // between bytes: healthy capture sends them even in silence
	stop    time.Duration // from SIGTERM to SIGKILL
	healthy time.Duration // capture time that resets the backoff
	backoff []time.Duration
	watch   time.Duration // before restarting pw-dump
	queue   time.Duration // audio kept for a slow reader
}

var defaultTiming = timing{
	start:   3 * time.Second, // a Bluetooth microphone may need to change profile
	stall:   500 * time.Millisecond,
	stop:    500 * time.Millisecond,
	healthy: 10 * time.Second,
	backoff: []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 5 * time.Second},
	watch:   time.Second,
	queue:   2 * time.Second,
}

// NewPipeWire returns a live capture from a microphone or from the monitor of an output.
func NewPipeWire(o Options) Source {
	o.PWRecord = cmp.Or(o.PWRecord, "pw-record")
	o.PWDump = cmp.Or(o.PWDump, "pw-dump")
	o.Stdbuf = cmp.Or(o.Stdbuf, "stdbuf")
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &pipeWire{Options: o, timing: defaultTiming}
}

type pipeWire struct {
	Options
	timing timing
}

func (p *pipeWire) Start(ctx context.Context) <-chan Event {
	out := make(chan Event)
	s := &session{
		pipeWire: p,
		began:    time.Now(),
		graph:    newGraph(),
		queue:    newQueue(int(p.timing.queue * SampleRate / time.Second)),
	}
	go func() {
		defer close(out)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer s.queue.close()
			s.run(ctx)
		}()
		s.queue.pump(ctx, out, p.Log)
		<-done
	}()
	return out
}

// session is one Start of a pipeWire. All fields but queue and graph belong to run.
type session struct {
	*pipeWire
	began    time.Time
	graph    *graph
	queue    *queue
	status   Status
	reported bool          // status was sent
	end      time.Duration // position after the last sample
	heard    bool          // some audio was delivered
}

// Reasons to end one pw-record process.
var (
	errMoved = errors.New("the default device changed")
	errLost  = errors.New("device not found")
)

func (s *session) run(ctx context.Context) {
	s.set(Status{State: Starting, Device: Device{Input: s.Input, Name: s.Device}})
	for _, tool := range []string{s.Stdbuf, s.PWRecord, s.PWDump} {
		if _, err := exec.LookPath(tool); err != nil {
			s.set(Status{State: Failed, Device: s.status.Device, Err: fmt.Errorf("%w: %v", ErrMissingTool, err)})
			return
		}
	}
	watchCtx, cancel := context.WithCancel(ctx)
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		s.graph.watch(watchCtx, s.PWDump, s.timing.watch, s.Log)
	}()
	defer func() { cancel(); <-watching }()

	failures := 0
	for {
		device, ok := s.waitDevice(ctx)
		if !ok {
			return
		}
		started := time.Now()
		err := s.capture(ctx, device)
		if ctx.Err() != nil {
			return
		}
		s.Log.Info("capture ended", "input", s.Input, "device", device.Name, "after", time.Since(started), "reason", err)
		if errors.Is(err, errMoved) {
			failures = 0
			continue
		}
		if time.Since(started) >= s.timing.healthy {
			failures = 0
		}
		if errors.Is(err, errLost) {
			s.set(Status{State: DeviceLost, Device: device})
		} else {
			s.set(Status{State: Stalled, Device: device, Err: err})
		}
		sleep(ctx, s.timing.backoff[min(failures, len(s.timing.backoff)-1)])
		failures++
	}
}

// waitDevice blocks until the wanted device exists. It returns false if ctx is cancelled.
func (s *session) waitDevice(ctx context.Context) (Device, bool) {
	limit := time.NewTimer(s.timing.start)
	defer limit.Stop()
	late := false
	for {
		serving := s.graph.serving()
		if serving {
			if d, ok := s.graph.find(s.Input, s.Device); ok {
				return d, true
			}
		}
		missing := Device{Input: s.Input, Name: s.Device}
		if s.status.Device.Name == s.Device {
			missing = s.status.Device // keeps the label
		}
		switch {
		case serving:
			s.set(Status{State: DeviceLost, Device: missing})
		case late:
			s.set(Status{State: Stalled, Device: missing, Err: ErrNotResponding})
		}
		select {
		case <-ctx.Done():
			return Device{}, false
		case <-s.graph.changed:
		case <-limit.C:
			late = true
		}
	}
}

// set reports a status unless it repeats the last one.
func (s *session) set(st Status) {
	if s.reported && st.State == s.status.State && st.Device == s.status.Device && fmt.Sprint(st.Err) == fmt.Sprint(s.status.Err) {
		return
	}
	s.status, s.reported = st, true
	s.Log.Info("capture status", "input", s.Input, "state", int(st.State), "device", st.Device.Name, "err", st.Err)
	s.queue.push(Event{Pos: s.end, Status: &st})
}

var streamCount atomic.Int64

// command returns the arguments for pw-record. Without the node.dont-* properties PipeWire
// would silently record another microphone when the target is missing.
func (s *session) command(target, stream string) []string {
	props := []string{
		"node.dont-fallback=true", "node.dont-reconnect=true", "node.dont-move=true",
		"state.restore-props=false", "state.restore-target=false",
		"node.name=" + stream, "application.name=prompter", "media.name=prompter",
	}
	if s.Input == System {
		props = append(props, "stream.capture.sink=true")
	}
	// pw-record buffers 128 ms of output without stdbuf, whatever the latency.
	return []string{s.Stdbuf, "-o0", s.PWRecord, "--target", target,
		"-P", "{ " + strings.Join(props, " ") + " }", "--rate", fmt.Sprint(SampleRate),
		"--channels", "1", "--format", "s16", "--raw", "--latency", "20ms", "-"}
}

// capture runs one pw-record process and returns why it ended.
func (s *session) capture(ctx context.Context, device Device) error {
	stream := fmt.Sprintf("prompter-%s-%d-%d", s.Input, os.Getpid(), streamCount.Add(1))
	c, err := startChild(s.command(device.Name, stream))
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	chunks := make(chan []int16)
	reading := false
	defer func() {
		close(stop)
		c.stop(s.timing.stop)
		if reading {
			for range chunks {
			}
		}
	}()

	exited := c.done
	first := true
	watchdog := time.NewTimer(s.timing.start)
	defer watchdog.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-watchdog.C:
			return fmt.Errorf("%w: no data", ErrNotResponding)
		case <-exited:
			if reading {
				exited = nil // first deliver what is left in the pipe
				continue
			}
			return exitReason(c)
		case <-s.graph.changed:
			if s.Device == "" {
				if d, ok := s.graph.find(s.Input, ""); ok && d.Name != device.Name {
					return errMoved
				}
			}
			names := s.graph.feeding(stream)
			for _, n := range names {
				if n != device.Name {
					return fmt.Errorf("linked to the wrong device %q", n)
				}
			}
			// Nothing is read from the pipe before the link is known to be right.
			if len(names) > 0 && !reading {
				reading = true
				go readSamples(c, chunks, stop)
			}
		case samples, ok := <-chunks:
			if !ok {
				c.stop(s.timing.stop)
				return exitReason(c)
			}
			watchdog.Reset(s.timing.stall)
			if first {
				s.set(Status{State: Capturing, Device: device})
			}
			s.deliver(samples, first)
			first = false
		}
	}
}

// deliver queues samples. The first ones of a process are placed by the clock, because
// audio was lost before them; the rest follow each other.
func (s *session) deliver(samples []int16, first bool) {
	e := Event{Pos: s.end, Samples: samples}
	if first {
		e.Pos = max(s.end, time.Since(s.began)-duration(len(samples)))
		e.Gap = s.heard
	}
	s.heard = true
	s.end = e.Pos + duration(len(samples))
	s.queue.push(e)
}

func exitReason(c *child) error {
	if strings.Contains(c.stderr.String(), "target not found") {
		return errLost
	}
	return fmt.Errorf("pw-record ended: %s", cmp.Or(c.lastError(), c.cmd.ProcessState.String()))
}

// readSamples sends the output of c until it ends or stop is closed, then closes out.
func readSamples(c *child, out chan<- []int16, stop <-chan struct{}) {
	defer close(out)
	buf := make([]byte, 64<<10)
	kept := 0 // half a sample from the previous read
	for {
		n, err := c.stdout.Read(buf[kept:])
		n += kept
		if n >= 2 {
			samples := make([]int16, n/2)
			for i := range samples {
				samples[i] = int16(uint16(buf[2*i]) | uint16(buf[2*i+1])<<8)
			}
			select {
			case out <- samples:
			case <-stop:
				return
			}
		}
		kept = n % 2
		if kept == 1 {
			buf[0] = buf[n-1]
		}
		if err != nil {
			return
		}
	}
}
