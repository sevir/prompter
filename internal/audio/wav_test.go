package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeWAV writes the same signal on every channel, with an extra chunk before the data.
func writeWAV(t *testing.T, rate, channels, bits int, extensible bool, signal []float64) string {
	t.Helper()
	le := binary.LittleEndian
	var data bytes.Buffer
	for _, v := range signal {
		for range channels {
			switch bits {
			case 16:
				binary.Write(&data, le, int16(math.Round(v*32767)))
			case 32:
				binary.Write(&data, le, float32(v))
			case 64:
				binary.Write(&data, le, v)
			}
		}
	}
	format := uint16(wavPCM)
	if bits != 16 {
		format = wavFloat
	}
	head := []uint16{format, uint16(channels), uint16(rate), uint16(rate >> 16), 0, 0, uint16(channels * bits / 8), uint16(bits)}
	if extensible {
		head[0] = wavExtensible
		head = append(head, 22, uint16(bits), 0, 0, format, 0, 0, 0x10, 0x80, 0xAA, 0x38, 0x9B71)
	}
	var b bytes.Buffer
	chunk := func(id string, body []byte) {
		b.WriteString(id)
		binary.Write(&b, le, uint32(len(body)))
		b.Write(body)
		if len(body)%2 == 1 {
			b.WriteByte(0)
		}
	}
	b.WriteString("RIFF\x00\x00\x00\x00WAVE")
	var h bytes.Buffer
	binary.Write(&h, le, head)
	chunk("fmt ", h.Bytes())
	chunk("LIST", []byte("odd"))
	chunk("data", data.Bytes())
	path := filepath.Join(t.TempDir(), "test.wav")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func sine(rate int, hz, seconds float64) []float64 {
	s := make([]float64, int(float64(rate)*seconds))
	for i := range s {
		s[i] = 0.5 * math.Sin(2*math.Pi*hz*float64(i)/float64(rate))
	}
	return s
}

// play collects a file and checks the positions.
func play(t *testing.T, path string) []int16 {
	t.Helper()
	var all []int16
	for e := range NewWAV(path, false).Start(context.Background()) {
		if e.Status != nil && e.Status.State != Capturing {
			t.Fatalf("status %+v", *e.Status)
		}
		if e.Gap || e.Pos != duration(len(all)) {
			t.Fatalf("event at %v with gap %v, want %v", e.Pos, e.Gap, duration(len(all)))
		}
		all = append(all, e.Samples...)
	}
	return all
}

// fit returns the amplitude of a tone at hz and the RMS of everything else.
func fit(s []int16, hz float64) (amp, rest float64) {
	s = s[1600 : len(s)-1600]
	s = s[:len(s)/1600*1600]
	var a, b float64
	for i, v := range s {
		sin, cos := math.Sincos(2 * math.Pi * hz * float64(i) / SampleRate)
		a += float64(v) / 32768 * sin * 2 / float64(len(s))
		b += float64(v) / 32768 * cos * 2 / float64(len(s))
	}
	for i, v := range s {
		sin, cos := math.Sincos(2 * math.Pi * hz * float64(i) / SampleRate)
		r := float64(v)/32768 - a*sin - b*cos
		rest += r * r / float64(len(s))
	}
	return math.Hypot(a, b), math.Sqrt(rest)
}

func TestWAVFormats(t *testing.T) {
	checkLeaks(t)
	for _, c := range []struct {
		rate, channels, bits int
		ext                  bool
	}{
		{16000, 1, 16, false}, {16000, 2, 32, false}, {48000, 2, 16, true}, {44100, 1, 32, true},
		{8000, 1, 16, false}, {22050, 6, 64, false}, {96000, 2, 32, false}, {11025, 1, 16, false}, {44101, 1, 16, false},
	} {
		t.Run(fmt.Sprintf("%d Hz %d ch %d bits", c.rate, c.channels, c.bits), func(t *testing.T) {
			got := play(t, writeWAV(t, c.rate, c.channels, c.bits, c.ext, sine(c.rate, 1000, 1)))
			if len(got) != SampleRate {
				t.Errorf("%d samples, want %d", len(got), SampleRate)
			}
			amp, rest := fit(got, 1000)
			if math.Abs(amp-0.5) > 0.002 || rest > 0.0002 {
				t.Errorf("amplitude %.5f, residue %.6f", amp, rest)
			}
		})
	}
}

func TestResamplerFrequencyResponse(t *testing.T) {
	for _, c := range []struct{ rate, hz, min, max float64 }{
		{48000, 6500, 0.49, 0.51},
		{48000, 8200, 0, 0.0005},
		{48000, 15000, 0, 0.0001}, // would alias to 1 kHz
		{44100, 6500, 0.49, 0.51},
		{44100, 9000, 0, 0.0001},
	} {
		got := play(t, writeWAV(t, int(c.rate), 1, 32, false, sine(int(c.rate), c.hz, 1)))
		peak := 0.0
		for _, v := range got[1600 : len(got)-1600] {
			peak = max(peak, math.Abs(float64(v))/32768)
		}
		if peak < c.min || peak > c.max {
			t.Errorf("%v Hz at rate %v: peak %.5f, want %v to %v", c.hz, c.rate, peak, c.min, c.max)
		}
	}
}

// Sound must not move in time: the recogniser's timestamps depend on it.
func TestResamplerKeepsTime(t *testing.T) {
	s := make([]float64, 48000)
	s[24000] = 0.9
	got := play(t, writeWAV(t, 48000, 1, 32, false, s))
	best := 0
	for i, v := range got {
		if v > got[best] {
			best = i
		}
	}
	if best != 8000 {
		t.Errorf("click at sample %d, want 8000", best)
	}
}

func TestWAVClipsAndKeepsPCM(t *testing.T) {
	got := play(t, writeWAV(t, SampleRate, 1, 32, false, []float64{2, -2, 0, math.NaN(), 0.5}))
	if want := []int16{32767, -32768, 0, 0, 16384}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestWAVErrors(t *testing.T) {
	checkLeaks(t)
	good := writeWAV(t, SampleRate, 1, 16, false, sine(SampleRate, 1000, 0.1))
	b, _ := os.ReadFile(good)
	bad := func(name string, b []byte) string {
		p := filepath.Join(t.TempDir(), name)
		os.WriteFile(p, b, 0o600)
		return p
	}
	eight := bytes.Clone(b)
	eight[34] = 8
	for _, p := range []string{"/nonexistent.wav", bad("text", []byte("hello world, not a wav")), bad("8 bits", eight), bad("no data", b[:36])} {
		var last *Status
		for e := range NewWAV(p, false).Start(context.Background()) {
			last = e.Status
		}
		if last == nil || last.State != Failed || last.Err == nil {
			t.Errorf("%s: last status %+v", p, last)
		}
	}
	// A recording that was cut short still plays.
	if got := play(t, bad("cut", b[:len(b)-801])); len(got) != 1600-401 {
		t.Errorf("%d samples from a truncated file", len(got))
	}
}

func TestWAVRealTime(t *testing.T) {
	checkLeaks(t)
	path := writeWAV(t, SampleRate, 1, 16, false, sine(SampleRate, 1000, 0.5))
	began, samples := time.Now(), 0
	for e := range NewWAV(path, true).Start(context.Background()) {
		if early := e.Pos + duration(len(e.Samples)) - time.Since(began); early > 0 {
			t.Fatalf("audio at %v arrived %v early", e.Pos, early)
		}
		samples += len(e.Samples)
	}
	if samples != 8000 {
		t.Errorf("%d samples", samples)
	}
}

func TestWAVCancel(t *testing.T) {
	checkLeaks(t)
	path := writeWAV(t, SampleRate, 1, 16, false, sine(SampleRate, 1000, 5))
	for _, realTime := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		ch := NewWAV(path, realTime).Start(ctx)
		<-ch
		cancel()
		for range ch {
		}
	}
}

func TestQueue(t *testing.T) {
	q := newQueue(100)
	status := func(s State) Event { return Event{Status: &Status{State: s}} }
	q.push(status(Capturing))
	for i := range 5 { // the third and the fifth go over the limit
		q.push(Event{Pos: time.Duration(i), Samples: make([]int16, 40)})
	}
	q.push(status(DeviceLost))
	if len(q.events) != 3 || q.samples != 40 || q.dropped != 160 {
		t.Fatalf("%d events, %d samples, %d dropped", len(q.events), q.samples, q.dropped)
	}
	if q.events[0].Status == nil || q.events[1].Pos != 4 || !q.events[1].Gap || q.events[2].Status == nil {
		t.Errorf("events %+v", q.events)
	}
	for range 100 {
		q.push(status(Stalled))
	}
	if q.statuses != maxStatuses || len(q.events) != maxStatuses+1 {
		t.Errorf("%d statuses, %d events", q.statuses, len(q.events))
	}
}
