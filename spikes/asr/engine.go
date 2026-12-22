package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

const sampleRate = 16000

// engine owns one loaded model. Streams are created from it.
type engine struct {
	rec  *sherpa.OnlineRecognizer
	name string
	load time.Duration
}

func newEngine(dir string, threads int) (*engine, error) {
	c := sherpa.OnlineRecognizerConfig{}
	c.FeatConfig.SampleRate = sampleRate
	c.FeatConfig.FeatureDim = 80
	c.ModelConfig.Transducer.Encoder = filepath.Join(dir, "encoder.int8.onnx")
	c.ModelConfig.Transducer.Decoder = filepath.Join(dir, "decoder.int8.onnx")
	c.ModelConfig.Transducer.Joiner = filepath.Join(dir, "joiner.int8.onnx")
	c.ModelConfig.Tokens = filepath.Join(dir, "tokens.txt")
	c.ModelConfig.NumThreads = threads
	c.ModelConfig.Provider = "cpu"
	c.DecodingMethod = "greedy_search"
	c.EnableEndpoint = 0
	// A missing file makes the C++ side exit the process: check first.
	for _, f := range []string{c.ModelConfig.Transducer.Encoder, c.ModelConfig.Transducer.Decoder, c.ModelConfig.Transducer.Joiner, c.ModelConfig.Tokens} {
		if _, err := os.Stat(f); err != nil {
			return nil, err
		}
	}
	t := time.Now()
	r := sherpa.NewOnlineRecognizer(&c)
	if r == nil {
		return nil, fmt.Errorf("cannot create recogniser from %s", dir)
	}
	return &engine{rec: r, name: shortName(dir), load: time.Since(t)}, nil
}

func (e *engine) close() { sherpa.DeleteOnlineRecognizer(e.rec) }

func (e *engine) stream(lang string) *sherpa.OnlineStream {
	s := sherpa.NewOnlineStream(e.rec)
	if lang != "" && !strings.HasPrefix(e.name, "en-") {
		s.SetOption("language", lang)
	}
	return s
}

func (e *engine) drain(s *sherpa.OnlineStream) (n int) {
	for e.rec.IsReady(s) {
		e.rec.Decode(s)
		n++
	}
	return n
}

func (e *engine) text(s *sherpa.OnlineStream) string { return e.rec.GetResult(s).Text }

func shortName(dir string) string {
	b := filepath.Base(filepath.Clean(dir))
	b = strings.TrimPrefix(b, "sherpa-onnx-nemotron-")
	b = strings.Replace(b, "3.5-asr-streaming-0.6b-", "3.5-", 1)
	b = strings.Replace(b, "speech-streaming-en-0.6b-", "en-", 1)
	if i := strings.Index(b, "-int8"); i > 0 {
		b = b[:i]
	}
	return b
}

// readWav reads 16 kHz mono 16-bit PCM. Convert anything else with ffmpeg first.
func readWav(path string) ([]float32, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, fmt.Errorf("%s: not a WAV file", path)
	}
	ok := false
	for p := 12; p+8 <= len(b); {
		id, n := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:]))
		p += 8
		if n < 0 || p+n > len(b) {
			n = len(b) - p
		}
		switch id {
		case "fmt ":
			if n < 16 {
				return nil, fmt.Errorf("%s: short fmt chunk", path)
			}
			f := b[p:]
			ok = binary.LittleEndian.Uint16(f[2:]) == 1 && binary.LittleEndian.Uint32(f[4:]) == sampleRate && binary.LittleEndian.Uint16(f[14:]) == 16
		case "data":
			if !ok {
				return nil, fmt.Errorf("%s: need 16 kHz mono s16 (ffmpeg -i in -ar 16000 -ac 1 -c:a pcm_s16le out.wav)", path)
			}
			x := make([]float32, n/2)
			for i := range x {
				x[i] = float32(int16(binary.LittleEndian.Uint16(b[p+2*i:]))) / 32768
			}
			return x, nil
		}
		p += n + n%2
	}
	return nil, fmt.Errorf("%s: no data chunk", path)
}

func writeWav(path string, x []float32) error {
	var b bytes.Buffer
	n := uint32(2 * len(x))
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, 36+n)
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, []uint32{16, 1 | 1<<16, sampleRate, 2 * sampleRate, 2 | 16<<16})
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, n)
	for _, v := range x {
		binary.Write(&b, binary.LittleEndian, int16(max(-32768, min(32767, v*32768))))
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// item is one manifest line: id, wav, language, reference, and optionally the word
// times "start-end,start-end,..." in seconds, one pair per whitespace-separated word.
type item struct {
	id, wav, lang, ref string
	times              [][2]float64
	pcm                []float32
}

func (it item) dur() float64 { return float64(len(it.pcm)) / sampleRate }

func readManifest(path string, limit int) ([]item, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []item
	for n, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) < 4 {
			return nil, fmt.Errorf("%s:%d: want id<TAB>wav<TAB>lang<TAB>text", path, n+1)
		}
		it := item{id: f[0], wav: f[1], lang: f[2], ref: f[3]}
		if !filepath.IsAbs(it.wav) {
			it.wav = filepath.Join(filepath.Dir(path), it.wav)
		}
		if len(f) > 4 && f[4] != "" {
			for _, p := range strings.Split(f[4], ",") {
				a, z, _ := strings.Cut(p, "-")
				s, _ := strconv.ParseFloat(a, 64)
				e, _ := strconv.ParseFloat(z, 64)
				it.times = append(it.times, [2]float64{s, e})
			}
			if len(it.times) != len(strings.Fields(it.ref)) {
				return nil, fmt.Errorf("%s:%d: %d word times for %d words", path, n+1, len(it.times), len(strings.Fields(it.ref)))
			}
		}
		if it.pcm, err = readWav(it.wav); err != nil {
			return nil, err
		}
		out = append(out, it)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out, nil
}

// rssMB returns the current and peak resident memory of this process.
func rssMB() (cur, peak int) {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "VmRSS:":
			cur = n / 1024
		case "VmHWM:":
			peak = n / 1024
		}
	}
	return
}

func loadavg() string {
	b, _ := os.ReadFile("/proc/loadavg")
	return strings.Join(strings.Fields(string(b))[:3], " ")
}

// cpuSeconds is the CPU time used by all threads of this process.
func cpuSeconds() float64 {
	var r syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &r)
	return float64(r.Utime.Nano()+r.Stime.Nano()) / 1e9
}
