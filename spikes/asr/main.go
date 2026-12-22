// Command asr is the M0 speech recognition spike. See docs/spikes/asr.md.
package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmds := map[string]func([]string) error{"wer": cmdWer, "live": cmdLive, "pause": cmdPause, "long": cmdLong, "vad": cmdVad}
	f := cmds[os.Args[1]]
	if f == nil {
		usage()
	}
	if err := f(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: asr COMMAND [flags]
  wer    word error rate, real-time factor, load time, memory (as fast as possible)
  live   real-time pace: delay of each word and of the final text
  pause  insert pauses in the middle of sentences and compare the text
  long   one long stream: speed and memory over time
  vad    Silero VAD: start and stop delay, CPU cost`)
	os.Exit(2)
}

type common struct {
	model, manifest, lang string
	threads, limit        int
	verbose               bool
}

func (c *common) flags(fs *flag.FlagSet) {
	fs.StringVar(&c.model, "model", "", "model directory")
	fs.StringVar(&c.manifest, "manifest", "", "TSV: id, wav, language, reference[, word times]")
	fs.StringVar(&c.lang, "lang", "", "language option for every stream (default: the manifest's)")
	fs.IntVar(&c.threads, "threads", 2, "ONNX threads")
	fs.IntVar(&c.limit, "limit", 0, "use only the first N items")
	fs.BoolVar(&c.verbose, "v", false, "print texts")
}

func (c *common) open() (*engine, []item, error) {
	items, err := readManifest(c.manifest, c.limit)
	if err != nil {
		return nil, nil, err
	}
	if c.lang != "" {
		for i := range items {
			items[i].lang = c.lang
		}
	}
	e, err := newEngine(c.model, c.threads)
	return e, items, err
}

// feed sends pcm in blocks of n samples and decodes after each one.
func (e *engine) feed(s *sherpa.OnlineStream, pcm []float32, n int, after func(fed int)) {
	for i := 0; i < len(pcm); i += n {
		j := min(i+n, len(pcm))
		s.AcceptWaveform(sampleRate, pcm[i:j])
		e.drain(s)
		if after != nil {
			after(j)
		}
	}
}

func silence(sec float64) []float32 { return make([]float32, int(sec*sampleRate)) }

func cmdWer(args []string) error {
	var c common
	fs := flag.NewFlagSet("wer", flag.ExitOnError)
	c.flags(fs)
	lead := fs.Float64("lead", 0.5, "seconds of silence before each item: a cold stream loses the first word")
	tail := fs.Float64("tail", 1.5, "seconds of silence after each item; the stream is never finished")
	peakTo := fs.Float64("peak", 0, "scale each item to this peak level, 0..1 (0: leave as is)")
	fs.Parse(args)
	e, items, err := c.open()
	if err != nil {
		return err
	}
	defer e.close()
	for _, it := range items {
		if *peakTo > 0 {
			scaleTo(it.pcm, float32(*peakTo))
		}
	}
	r0, _ := rssMB()
	c0 := cpuSeconds()
	var tot edits
	var audio, wall float64
	var upper, punct, rewrites int
	for _, it := range items {
		s := e.stream(it.lang)
		t, prev := time.Now(), ""
		e.feed(s, slices.Concat(silence(*lead), it.pcm, silence(*tail)), 1600, func(int) {
			if x := e.text(s); x != prev {
				if !strings.HasPrefix(x, prev) {
					rewrites++
				}
				prev = x
			}
		})
		wall += time.Since(t).Seconds()
		audio += *lead + it.dur() + *tail
		sherpa.DeleteOnlineStream(s)
		lang := it.lang
		if lang == "auto" {
			lang = "en"
		}
		r, _ := norm(it.ref, lang)
		h, _ := norm(prev, lang)
		ed, _ := align(r, h)
		tot.add(ed)
		x := strings.TrimSpace(prev)
		if x != "" && strings.ToUpper(x[:1]) == x[:1] {
			upper++
		}
		if strings.HasSuffix(x, ".") || strings.HasSuffix(x, "?") || strings.HasSuffix(x, "!") {
			punct++
		}
		if c.verbose {
			fmt.Printf("%s %.1f%%\n  ref %s\n  hyp %s\n", it.id, ed.rate(), it.ref, prev)
		}
	}
	r1, peak := rssMB()
	c1 := cpuSeconds() - c0
	fmt.Printf("%s threads=%d lead=%.1f peak=%g lang=%q items=%d words=%d WER=%.2f%% (S%d D%d I%d) RTF=%.3f cores=%.2f load=%.2fs rss=%d->%d peak=%dMB rewrites=%d capital=%d/%d endpunct=%d/%d loadavg=%s\n",
		e.name, c.threads, *lead, *peakTo, c.lang, len(items), tot.n, tot.rate(), tot.sub, tot.del, tot.ins, wall/audio, c1/audio, e.load.Seconds(), r0, r1, peak, rewrites, upper, len(items), punct, len(items), loadavg())
	return nil
}

type stats []float64

func (s stats) String() string {
	if len(s) == 0 {
		return "n=0"
	}
	x := slices.Clone(s)
	slices.Sort(x)
	q := func(p float64) float64 { return x[min(len(x)-1, int(p*float64(len(x))))] }
	return fmt.Sprintf("n=%d min=%.0f p50=%.0f p90=%.0f p95=%.0f max=%.0f ms", len(x), 1000*x[0], 1000*q(.5), 1000*q(.9), 1000*q(.95), 1000*x[len(x)-1])
}

type update struct {
	audio, wall float64 // seconds of audio fed, seconds since the first sample was "spoken"
	text        string
}

// play feeds pcm at real-time pace. A block is delivered when its last sample would
// have been captured, as a microphone does.
// At injectAt seconds, extra samples of silence are added at once to flush the last word.
func (e *engine) play(s *sherpa.OnlineStream, pcm []float32, n int, fast bool, injectAt float64, extra int) (ups []update, busy float64) {
	t0, prev := time.Now(), ""
	for i := 0; i < len(pcm); i += n {
		j := min(i+n, len(pcm))
		at := float64(j) / sampleRate
		if !fast {
			time.Sleep(time.Until(t0.Add(time.Duration(at * 1e9))))
		}
		t := time.Now()
		s.AcceptWaveform(sampleRate, pcm[i:j])
		if extra > 0 && at >= injectAt {
			s.AcceptWaveform(sampleRate, make([]float32, extra))
			extra = 0
		}
		if e.drain(s) > 0 {
			if x := e.text(s); x != prev {
				w := time.Since(t0).Seconds()
				if fast {
					w = at
				}
				ups = append(ups, update{at, w, x})
				prev = x
			}
		}
		busy += time.Since(t).Seconds()
	}
	return
}

func cmdLive(args []string) error {
	var c common
	fs := flag.NewFlagSet("live", flag.ExitOnError)
	c.flags(fs)
	chunk := fs.Int("chunk", 40, "capture block in ms")
	lead := fs.Float64("lead", 0.5, "seconds of silence before each item")
	tail := fs.Float64("tail", 2, "seconds of silence after each item")
	inject := fs.Float64("inject", 0, "seconds of silence added at once after the last word")
	at := fs.Float64("at", 0.2, "delay of that injection after the end of the last word")
	fast := fs.Bool("fast", false, "no pacing: count audio time only, without compute time")
	fs.Parse(args)
	e, items, err := c.open()
	if err != nil {
		return err
	}
	defer e.close()
	var word, last, settle stats
	var busy, audio float64
	rewrites := 0
	for _, it := range items {
		s := e.stream(it.lang)
		extra, when := 0, 0.0
		if n := len(it.times); n > 0 && it.times[n-1][1] > 0 {
			extra, when = int(*inject*sampleRate), *lead+it.times[n-1][1]+*at
		}
		ups, b := e.play(s, slices.Concat(silence(*lead), it.pcm, silence(*tail)), *chunk*sampleRate/1000, *fast, when, extra)
		sherpa.DeleteOnlineStream(s)
		busy += b
		audio += *lead + it.dur() + *tail
		for i := range ups {
			ups[i].audio, ups[i].wall = ups[i].audio-*lead, ups[i].wall-*lead
		}
		for i := 1; i < len(ups); i++ {
			if !strings.HasPrefix(ups[i].text, ups[i-1].text) {
				rewrites++
			}
		}
		if len(it.times) == 0 || len(ups) == 0 {
			continue
		}
		ref, src := norm(it.ref, "en")
		hyp, _ := norm(ups[len(ups)-1].text, "en")
		_, match := align(ref, hyp)
		partial := make([][]string, len(ups))
		for i, u := range ups {
			partial[i], _ = norm(u.text, "en")
		}
		for i, m := range match {
			end := it.times[src[i]][1]
			if m < 0 || end == 0 || (i+1 < len(src) && src[i+1] == src[i]) {
				continue
			}
			for k, p := range partial {
				if len(p) > m && p[m] == hyp[m] {
					word = append(word, ups[k].wall-end)
					if i == len(match)-1 {
						last = append(last, ups[k].wall-end)
					}
					break
				}
			}
		}
		if end := it.times[len(it.times)-1][1]; end > 0 {
			settle = append(settle, ups[len(ups)-1].wall-end)
		}
		if c.verbose {
			fmt.Printf("%s end=%.2f\n", it.id, it.times[len(it.times)-1][1])
			for _, u := range ups {
				fmt.Printf("  %6.2f %6.2f %s\n", u.audio, u.wall, u.text)
			}
		}
	}
	fmt.Printf("%s threads=%d block=%dms fast=%v inject=%.2f@%.2f\n  word delay  %s\n  last word   %s\n  text stable %s\n  rewrites=%d busy=%.1f%% loadavg=%s\n",
		e.name, c.threads, *chunk, *fast, *inject, *at, word, last, settle, rewrites, 100*busy/audio, loadavg())
	return nil
}

func scaleTo(x []float32, peak float32) {
	top := float32(1e-9)
	for _, v := range x {
		top = max(top, v, -v)
	}
	for i := range x {
		x[i] *= peak / top
	}
}
