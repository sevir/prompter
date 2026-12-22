package ui

import (
	"sync"
	"time"

	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/session"
)

// settleTime is how long the worker waits for more changes of the settings, so that moving
// a slider or typing does not write the file for each step.
const settleTime = 250 * time.Millisecond

// worker talks to the controller, whose methods can block for seconds, in the order of the
// user's actions. Settings are changed by functions and not replaced, because commands from
// the socket change them too.
type worker struct {
	ctrl   *session.Controller
	save   func(config.Config) error
	failed func(error) // a save that failed, or nil after one that worked

	mu     sync.Mutex
	edits  []func(*config.Config)
	jobs   []func()
	urgent bool
	closed bool
	wake   chan struct{}
	done   chan struct{}
}

func newWorker(ctrl *session.Controller, save func(config.Config) error, failed func(error)) *worker {
	w := &worker{ctrl: ctrl, save: save, failed: failed, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go w.loop()
	return w
}

func (w *worker) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// edit changes the settings. The change is applied soon, or at once when now is set.
func (w *worker) edit(now bool, f func(*config.Config)) {
	w.mu.Lock()
	w.edits = append(w.edits, f)
	w.urgent = w.urgent || now
	w.mu.Unlock()
	w.signal()
}

// do runs f after the changes made before it.
func (w *worker) do(f func()) {
	w.mu.Lock()
	w.jobs = append(w.jobs, f)
	w.urgent = true
	w.mu.Unlock()
	w.signal()
}

// config returns the settings including the changes that wait.
func (w *worker) config() config.Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := w.ctrl.Config()
	for _, f := range w.edits {
		f(&c)
	}
	return c
}

// close applies what waits and ends the goroutine.
func (w *worker) close() {
	w.mu.Lock()
	w.closed, w.urgent = true, true
	w.mu.Unlock()
	w.signal()
	<-w.done
}

func (w *worker) loop() {
	defer close(w.done)
	for range w.wake {
		w.settle()
		w.mu.Lock()
		edits, jobs, closed := w.edits, w.jobs, w.closed
		w.jobs, w.urgent = nil, false
		w.mu.Unlock()
		if len(edits) > 0 {
			c := w.ctrl.EditConfig(func(c *config.Config) {
				for _, f := range edits {
					f(c)
				}
				c.Fix()
			})
			w.mu.Lock()
			w.edits = w.edits[len(edits):]
			w.mu.Unlock()
			w.failed(w.save(c))
		}
		if closed {
			return
		}
		for _, f := range jobs {
			f()
		}
	}
}

// settle returns when no change has come for a while, or something urgent has.
func (w *worker) settle() {
	t := time.NewTimer(settleTime)
	defer t.Stop()
	for {
		w.mu.Lock()
		urgent := w.urgent
		w.mu.Unlock()
		if urgent {
			return
		}
		select {
		case <-w.wake:
			t.Reset(settleTime)
		case <-t.C:
			return
		}
	}
}
