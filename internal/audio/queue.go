package audio

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// maxStatuses bounds the status events kept for a reader that has stopped.
const maxStatuses = 16

// queue decouples a live capture from its reader. When it is full it drops the oldest
// audio, down to a quarter of the limit: after a gap the reader has extra work, and with a
// queue that stays full each piece of audio would follow another gap.
type queue struct {
	mu       sync.Mutex
	events   []Event
	samples  int
	statuses int
	dropped  int // samples dropped since the last pop
	closed   bool
	wake     chan struct{}
	limit    int // in samples
}

func newQueue(limit int) *queue {
	return &queue{wake: make(chan struct{}, 1), limit: limit}
}

func (q *queue) push(e Event) {
	if len(e.Samples) > 0 {
		e.Captured = time.Now()
	}
	q.mu.Lock()
	q.events = append(q.events, e)
	q.samples += len(e.Samples)
	if e.Status != nil {
		q.statuses++
	}
	keep := q.limit
	if q.samples > q.limit {
		keep /= 4
	}
	for q.samples > keep && q.samples > len(e.Samples) {
		i := q.remove(func(e Event) bool { return len(e.Samples) > 0 })
		for ; len(q.events[i].Samples) == 0; i++ {
		}
		q.events[i].Gap = true
	}
	for q.statuses > maxStatuses {
		q.remove(func(e Event) bool { return e.Status != nil })
	}
	q.mu.Unlock()
	q.signal()
}

// remove deletes the first event that matches and returns its index.
func (q *queue) remove(match func(Event) bool) int {
	i := 0
	for !match(q.events[i]) {
		i++
	}
	e := q.events[i]
	q.events = append(q.events[:i], q.events[i+1:]...)
	q.samples -= len(e.Samples)
	q.dropped += len(e.Samples)
	if e.Status != nil {
		q.statuses--
	}
	return i
}

func (q *queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.signal()
}

// pump sends the events to out until the queue is closed and empty, or ctx is cancelled.
func (q *queue) pump(ctx context.Context, out chan<- Event, log *slog.Logger) {
	for {
		q.mu.Lock()
		closed, dropped := q.closed, q.dropped
		var e Event
		ok := len(q.events) > 0
		if ok {
			e = q.events[0]
			q.events[0] = Event{}
			q.events = q.events[1:]
			q.samples -= len(e.Samples)
			if e.Status != nil {
				q.statuses--
			}
			q.dropped = 0
		}
		q.mu.Unlock()
		if !ok {
			if closed {
				return
			}
			select {
			case <-q.wake:
			case <-ctx.Done():
				return
			}
			continue
		}
		if dropped > 0 {
			log.Warn("slow reader, audio dropped", "duration", duration(dropped))
		}
		select {
		case out <- e:
		case <-ctx.Done():
			return
		}
	}
}

// duration converts a number of samples to time.
func duration(samples int) time.Duration {
	return time.Duration(samples) * time.Second / SampleRate
}
