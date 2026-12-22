// Command audio is the M0 capture spike. It runs pw-record as a child process,
// always with an explicit target and the no-fallback properties, and measures it.
// Run it against test nodes only; see lab.sh.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const rate = 16000

// monoNow returns CLOCK_MONOTONIC, the clock PipeWire uses for graph cycles.
func monoNow() int64 {
	var ts syscall.Timespec
	syscall.RawSyscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&ts)), 0)
	return ts.Nano()
}

type chunk struct {
	at      int64
	samples []int16
}

type capture struct {
	target, props string
	latency       string
	sink, guard   bool
	unbuffered    bool
}

func (c capture) command() *exec.Cmd {
	p := c.props
	if c.guard {
		p += " node.dont-fallback=true node.dont-reconnect=true node.dont-move=true state.restore-props=false state.restore-target=false"
	}
	if c.sink {
		p += " stream.capture.sink=true"
	}
	args := []string{"--target", c.target, "-P", "{" + p + " }", "--rate", "16000",
		"--channels", "1", "--format", "s16", "--raw"}
	if c.latency != "" {
		args = append(args, "--latency", c.latency)
	}
	argv := append([]string{"pw-record"}, append(args, "-")...)
	if c.unbuffered {
		argv = append([]string{"stdbuf", "-o0"}, argv...)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	return cmd
}

// read delivers every pipe read with its arrival time until EOF.
func read(r io.Reader, f func(chunk)) {
	buf := make([]byte, 65536)
	var odd []byte
	for {
		n, err := r.Read(buf)
		at := monoNow()
		b := append(odd, buf[:n]...)
		s := make([]int16, len(b)/2)
		for i := range s {
			s[i] = int16(b[2*i]) | int16(b[2*i+1])<<8
		}
		odd = slices.Clone(b[len(s)*2:])
		if n > 0 {
			f(chunk{at, s})
		}
		if err != nil {
			return
		}
	}
}

// linkedTo returns the node names feeding the capture stream of process pid.
func linkedTo(pid int) (names []string) {
	raw, _ := exec.Command("pw-dump").Output()
	var objs []struct {
		ID   int
		Type string
		Info struct {
			Out   int `json:"output-node-id"`
			In    int `json:"input-node-id"`
			Props map[string]any
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.Decode(&objs)
	clients, nodes, ours := map[string]bool{}, map[int]string{}, map[int]bool{}
	for _, o := range objs {
		if strings.HasSuffix(o.Type, ":Client") && fmt.Sprint(o.Info.Props["application.process.id"]) == fmt.Sprint(pid) {
			clients[fmt.Sprint(o.ID)] = true
		}
	}
	for _, o := range objs {
		if strings.HasSuffix(o.Type, ":Node") {
			nodes[o.ID] = fmt.Sprint(o.Info.Props["node.name"])
			ours[o.ID] = clients[fmt.Sprint(o.Info.Props["client.id"])]
		}
	}
	for _, o := range objs {
		if strings.HasSuffix(o.Type, ":Link") && ours[o.Info.In] {
			names = append(names, nodes[o.Info.Out])
		}
	}
	return
}

func pct(v []float64, p float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := slices.Sorted(slices.Values(v))
	return s[min(len(s)-1, int(math.Ceil(p*float64(len(s))))-1)]
}

func stats(name string, v []float64) {
	if len(v) == 0 {
		fmt.Printf("  %-22s no data\n", name)
		return
	}
	fmt.Printf("  %-22s n=%-4d min=%.1f median=%.1f p95=%.1f max=%.1f\n", name, len(v),
		slices.Min(v), pct(v, .5), pct(v, .95), slices.Max(v))
}

func usage(pid int) (cpu time.Duration, rssKB string) {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if i := bytes.LastIndexByte(b, ')'); i > 0 {
		f := strings.Fields(string(b[i+1:]))
		var u, s int64
		fmt.Sscan(f[11], &u)
		fmt.Sscan(f[12], &s)
		cpu = time.Duration(u+s) * 10 * time.Millisecond
	}
	st, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for l := range strings.Lines(string(st)) {
		if strings.HasPrefix(l, "VmRSS") {
			rssKB = strings.TrimSpace(strings.TrimPrefix(l, "VmRSS:"))
		}
	}
	return
}

func startEmitter(bin string, links []string, args ...string) (*exec.Cmd, *bytes.Buffer) {
	e := exec.Command(bin, append(args, "lab_emit")...)
	out := &bytes.Buffer{}
	e.Stdout, e.Stderr = out, os.Stderr
	e.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := e.Start(); err != nil {
		panic(err)
	}
	time.Sleep(400 * time.Millisecond)
	for _, l := range links {
		if o, err := exec.Command("pw-link", "lab_emit:out", l).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "link %s: %v %s\n", l, err, o)
		}
	}
	return e, out
}

func main() {
	mode := os.Args[1]
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	var c capture
	fs.StringVar(&c.target, "target", "", "node name or serial")
	fs.BoolVar(&c.sink, "sink", false, "capture a sink monitor")
	fs.BoolVar(&c.guard, "guard", true, "no-fallback properties")
	fs.BoolVar(&c.unbuffered, "unbuffered", true, "run through stdbuf -o0")
	fs.StringVar(&c.latency, "latency", "", "")
	fs.StringVar(&c.props, "props", "", "extra properties")
	emitter := fs.String("emitter", "", "emitter binary")
	links := fs.String("links", "", "comma separated input ports for the emitter")
	dur := fs.Duration("for", 20*time.Second, "")
	verify := fs.Bool("verify", false, "check the links before reading any byte")
	hz := fs.Float64("hz", 1000, "tone frequency")
	fs.Parse(os.Args[2:])
	if c.target == "" {
		fmt.Fprintln(os.Stderr, "-target is required: never capture the default device here")
		os.Exit(2)
	}
	var em *exec.Cmd
	var emOut *bytes.Buffer
	if *emitter != "" {
		a := []string{"tone", fmt.Sprint(*hz)}
		if mode == "latency" {
			a = []string{"click", "0.5"}
		}
		em, emOut = startEmitter(*emitter, strings.Split(*links, ","), a...)
	}
	cmd := c.command()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, _ := cmd.StdoutPipe()
	t0 := monoNow()
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	fmt.Printf("%s: %s\n", mode, strings.Join(cmd.Args, " "))
	var cpu time.Duration
	var rss string
	timer := time.AfterFunc(*dur, func() {
		cpu, rss = usage(cmd.Process.Pid)
		cmd.Process.Signal(syscall.SIGTERM)
	})
	if *verify {
		time.Sleep(250 * time.Millisecond)
		v0 := time.Now()
		names := linkedTo(cmd.Process.Pid)
		fmt.Printf("  linked to %v (check took %v)\n", names, time.Since(v0).Round(time.Millisecond))
		if len(names) == 0 || slices.ContainsFunc(names, func(n string) bool { return n != c.target }) {
			cmd.Process.Kill()
			fmt.Println("  unexpected link: killed, nothing read")
			os.Exit(1)
		}
	}
	var chunks []chunk
	if mode == "watch" {
		watch(out, t0)
	} else {
		read(out, func(k chunk) { chunks = append(chunks, k) })
	}
	eof := monoNow()
	err := cmd.Wait()
	timer.Stop()
	var ee *exec.ExitError
	errors.As(err, &ee)
	fmt.Printf("  eof after %.3f s; exit: %v; stderr: %q\n", float64(eof-t0)/1e9, cmd.ProcessState, strings.TrimSpace(stderr.String()))
	if em != nil {
		em.Process.Signal(syscall.SIGTERM)
		em.Wait()
	}
	if mode == "watch" || len(chunks) == 0 {
		return
	}
	fmt.Printf("  cpu %.2f %% of one core, rss %s\n", 100*cpu.Seconds()/dur.Seconds(), rss)
	var size, gap []float64
	total := 0
	for i, k := range chunks {
		size = append(size, float64(len(k.samples)))
		if i > 0 {
			gap = append(gap, float64(k.at-chunks[i-1].at)/1e6)
		}
		total += len(k.samples)
	}
	fmt.Printf("  first chunk after %.0f ms\n", float64(chunks[0].at-t0)/1e6)
	stats("chunk size (samples)", size)
	stats("chunk interval (ms)", gap)
	fmt.Printf("  measured rate %.1f Hz\n", float64(total-len(chunks[0].samples))/(float64(chunks[len(chunks)-1].at-chunks[0].at)/1e9))
	if mode == "latency" {
		latency(chunks, emOut)
	} else {
		tone(chunks, *hz)
	}
}

func latency(chunks []chunk, log io.Reader) {
	type ev struct{ nsec, off, quantum, rate int64 }
	var evs []ev
	for sc := bufio.NewScanner(log); sc.Scan(); {
		var e ev
		fmt.Sscan(sc.Text(), &e.nsec, &e.off, &e.quantum, &e.rate)
		evs = append(evs, e)
	}
	var transport, acoustic []float64
	quanta := map[int64]int{}
	quiet := 0
	for _, k := range chunks {
		for _, s := range k.samples {
			if s < 8192 {
				quiet++
				continue
			}
			if quiet > 1600 {
				for i := len(evs) - 1; i >= 0; i-- {
					if e := evs[i]; e.nsec <= k.at {
						d := float64(k.at-e.nsec) / 1e6
						transport = append(transport, d)
						acoustic = append(acoustic, d+float64(e.quantum-e.off)/float64(e.rate)*1000)
						quanta[e.quantum]++
						break
					}
				}
			}
			quiet = 0
		}
	}
	fmt.Printf("  graph quantum (frames: clicks) %v\n", quanta)
	stats("cycle to read (ms)", transport)
	stats("sample to read (ms)", acoustic)
}

// tone fits a sine by least squares and reports level, SNR and discontinuities.
func tone(chunks []chunk, hz float64) {
	var all []float64
	for _, k := range chunks {
		for _, s := range k.samples {
			all = append(all, float64(s)/32768)
		}
	}
	if len(all) < 2*rate {
		return
	}
	all = all[rate:]
	peak := 0.0
	for _, v := range all {
		peak = max(peak, math.Abs(v))
	}
	worst, sum, n, amp := math.Inf(1), 0.0, 0, 0.0
	for w := range slices.Chunk(all[:len(all)/1600*1600], 1600) {
		var a, b, e float64
		for i, v := range w {
			s, c := math.Sincos(2 * math.Pi * hz * float64(i) / rate)
			a += v * s / 800
			b += v * c / 800
		}
		for i, v := range w {
			s, c := math.Sincos(2 * math.Pi * hz * float64(i) / rate)
			r := v - a*s - b*c
			e += r * r / 1600
		}
		p := (a*a + b*b) / 2
		amp += math.Hypot(a, b)
		snr := 10 * math.Log10(p/(e+1e-20))
		worst, sum, n = min(worst, snr), sum+snr, n+1
	}
	fmt.Printf("  tone %.0f Hz: peak %.4f, fitted amplitude %.4f, SNR mean %.1f dB, worst 100 ms window %.1f dB\n", hz, peak, amp/float64(n), sum/float64(n), worst)
}

// watch prints a line whenever the stream changes between flowing with signal,
// flowing with zeros, and stalled.
func watch(r io.Reader, t0 int64) {
	ch := make(chan chunk, 64)
	go func() { read(r, func(k chunk) { ch <- k }); close(ch) }()
	state := ""
	total := 0
	defer func() { fmt.Printf("  %d samples received\n", total) }()
	set := func(s string) {
		if s != state {
			fmt.Printf("  %7.3f s  %s\n", float64(monoNow()-t0)/1e9, s)
			state = s
		}
	}
	for {
		select {
		case k, ok := <-ch:
			if !ok {
				return
			}
			total += len(k.samples)
			s := "zeros"
			if slices.ContainsFunc(k.samples, func(v int16) bool { return v > 300 || v < -300 }) {
				s = "signal"
			}
			set(s)
		case <-time.After(300 * time.Millisecond):
			set("stalled (no bytes for 300 ms)")
		}
	}
}
