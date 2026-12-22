package audio

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"
)

// A reader that stops once and needs time after each gap must catch up.
func TestQueueRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		q := newQueue(2 * SampleRate)
		out := make(chan Event)
		go q.pump(ctx, out, slog.New(slog.DiscardHandler))
		go func() {
			for pos := time.Duration(0); ctx.Err() == nil; pos += 20 * time.Millisecond {
				q.push(Event{Pos: pos, Samples: make([]int16, SampleRate/50)})
				time.Sleep(20 * time.Millisecond)
			}
		}()
		gaps, stalled := 0, false
		for began := time.Now(); time.Since(began) < 30*time.Second; {
			e := <-out
			if e.Gap {
				gaps++
				time.Sleep(400 * time.Millisecond)
			}
			if !stalled && e.Pos > 5*time.Second {
				stalled = true
				time.Sleep(3 * time.Second)
			}
		}
		cancel()
		time.Sleep(time.Second) // for the goroutines to end
		if gaps == 0 || gaps > 2 {
			t.Errorf("%d gaps after one stall", gaps)
		}
	})
}
