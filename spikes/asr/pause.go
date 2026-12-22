package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

// quiet returns background noise. rms 0 means digital silence.
func quiet(sec, rms float64) []float32 {
	x, r := silence(sec), rand.New(rand.NewPCG(1, 2))
	if rms > 0 {
		for i := range x {
			x[i] = float32(r.NormFloat64() * rms)
		}
	}
	return x
}

// split finds the word boundary closest to the middle of the item, away from both ends.
func (it item) split() (word, sample int, ok bool) {
	best := 1e9
	for i := 3; i < len(it.times)-3; i++ {
		a, b := it.times[i-1][1], it.times[i][0]
		if a == 0 || b == 0 {
			continue
		}
		mid := (a + b) / 2
		// Prefer a boundary where the sounds are not joined.
		if d := max(mid-it.dur()/2, it.dur()/2-mid) - 5*(b-a); d < best {
			best, word, sample, ok = d, i, int(mid*sampleRate), true
		}
	}
	return
}

func cmdPause(args []string) error {
	var c common
	fs := flag.NewFlagSet("pause", flag.ExitOnError)
	c.flags(fs)
	secs := fs.Float64("pause", 2, "length of the inserted pause in seconds (0: none)")
	noise := fs.Float64("noise", 0.0005, "RMS of the noise in the pause (0: digital silence)")
	inject := fs.Float64("inject", 0, "seconds of extra silence fed at once, to flush the last word")
	at := fs.Float64("at", 0.2, "seconds into the pause at which inject or reset happens")
	reset := fs.Bool("reset", false, "call Reset at that moment")
	save := fs.String("save", "", "directory where the first five WAVs are written")
	fs.Parse(args)
	e, items, err := c.open()
	if err != nil {
		return err
	}
	defer e.close()
	var all, base edits
	var changed, rewrites, late, boundary, period, n int
	for _, it := range items {
		w, cut, ok := it.split()
		if !ok {
			continue
		}
		n++
		ref, _ := norm(it.ref, "en")
		run := func(p float64) (final, atInject, atEnd string) {
			s := e.stream(it.lang)
			defer sherpa.DeleteOnlineStream(s)
			prev, keep := "", ""
			track := func(int) {
				x := e.text(s)
				if !strings.HasPrefix(x, prev) {
					rewrites++
				}
				prev = x
			}
			e.feed(s, quiet(0.5, *noise), 640, track)
			e.feed(s, it.pcm[:cut], 640, track)
			if p > 0 {
				k := min(*at, p)
				e.feed(s, quiet(k, *noise), 640, track)
				if *inject > 0 {
					e.feed(s, silence(*inject), 640, track)
				}
				atInject = keep + prev
				if *reset {
					// GetResult has no leading space: join segments with one.
					keep, prev = keep+prev+" ", ""
					e.rec.Reset(s)
				}
				e.feed(s, quiet(p-k, *noise), 640, track)
				atEnd = keep + prev
			}
			e.feed(s, it.pcm[cut:], 640, track)
			e.feed(s, quiet(2, *noise), 640, track)
			return keep + prev, atInject, atEnd
		}
		plain, _, _ := run(0)
		text, inj, end := run(*secs)
		a, _ := norm(plain, "en")
		b, _ := norm(text, "en")
		ea, _ := align(ref, a)
		eb, match := align(ref, b)
		base.add(ea)
		all.add(eb)
		if !slices.Equal(a, b) {
			changed++
		}
		if inj != end {
			late++
		}
		if match[min(w-1, len(match)-1)] < 0 || match[min(w, len(match)-1)] < 0 {
			boundary++
		}
		if t := strings.TrimSpace(end); strings.HasSuffix(t, ".") || strings.HasSuffix(t, "?") {
			period++
		}
		if c.verbose {
			fmt.Printf("%s cut after word %d\n  ref   %s\n  plain %s\n  pause %s\n  inj|  %s\n  end|  %s\n", it.id, w, it.ref, plain, text, inj, end)
		}
		if *save != "" && n <= 5 {
			x := append(slices.Clone(it.pcm[:cut]), quiet(*secs, *noise)...)
			if err := writeWav(filepath.Join(*save, it.id+"-pause.wav"), append(x, it.pcm[cut:]...)); err != nil {
				return err
			}
			fmt.Printf("%s-pause\t%s-pause.wav\ten\t%s\t# pause %.2f-%.2f s after word %d\n", it.id, it.id, it.ref, float64(cut)/sampleRate, float64(cut)/sampleRate+*secs, w)
		}
	}
	fmt.Printf("%s pause=%.1fs noise=%g inject=%.2f@%.2f reset=%v items=%d words=%d WER plain=%.2f%% paused=%.2f%% (S%d D%d I%d) changed=%d boundary-word-errors=%d text-grew-after-inject=%d sentence-end-at-pause=%d rewrites=%d\n",
		e.name, *secs, *noise, *inject, *at, *reset, n, all.n, base.rate(), all.rate(), all.sub, all.del, all.ins, changed, boundary, late, period, rewrites)
	return nil
}

func cmdLong(args []string) error {
	var c common
	fs := flag.NewFlagSet("long", flag.ExitOnError)
	c.flags(fs)
	minutes := fs.Float64("minutes", 15, "audio length; items repeat")
	reset := fs.Int("reset", 0, "call Reset after every N items (0: never)")
	fs.Parse(args)
	e, items, err := c.open()
	if err != nil {
		return err
	}
	defer e.close()
	s := e.stream(items[0].lang)
	defer sherpa.DeleteOnlineStream(s)
	var audio, busy, get float64
	var ed edits
	next, done, count := 60.0, 0, 0
	r, _ := rssMB()
	fmt.Printf("%s threads=%d rss after load %d MB\nminute  RTF    WER%%   words  GetResult-ms  text-bytes  rss-MB\n", e.name, c.threads, r)
	for i := 0; audio < *minutes*60; i++ {
		it := items[i%len(items)]
		t := time.Now()
		e.feed(s, append(slices.Clone(it.pcm), quiet(1.2, 0.0005)...), 1600, nil)
		busy += time.Since(t).Seconds()
		audio += it.dur() + 1.2
		t = time.Now()
		text := e.text(s)
		get = time.Since(t).Seconds()
		count++
		ref, _ := norm(it.ref, it.lang)
		if done > len(text) {
			return fmt.Errorf("text became shorter: %d to %d bytes", done, len(text))
		}
		hyp, _ := norm(text[done:], it.lang)
		x, _ := align(ref, hyp)
		ed.add(x)
		done = len(text)
		if *reset > 0 && count%*reset == 0 {
			e.rec.Reset(s)
			done = 0
		}
		if audio >= next {
			r, _ := rssMB()
			fmt.Printf("%5.1f  %.3f  %5.2f  %5d  %8.3f  %9d  %6d\n", audio/60, busy/(audio-next+60), ed.rate(), ed.n, get*1000, len(text), r)
			busy, ed = 0, edits{}
			next = audio + 60
		}
	}
	fmt.Println("option language after run:", s.GetOption("language"), "loadavg", loadavg())
	return nil
}
