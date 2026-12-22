package audio

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"time"
)

// wavChunk is the number of samples in one event of a WAV source: 20 ms.
const wavChunk = SampleRate / 50

// NewWAV returns a source that plays a WAV file: 16-bit PCM or float, any sample rate and
// channel count. With realTime it behaves as a live capture, dropping audio if the reader
// is slow. Otherwise it goes as fast as the reader and drops nothing.
func NewWAV(path string, realTime bool) Source {
	return &wavSource{path, realTime}
}

type wavSource struct {
	path     string
	realTime bool
}

func (w *wavSource) Start(ctx context.Context) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		if !w.realTime {
			w.play(ctx, func(e Event) {
				select {
				case out <- e:
				case <-ctx.Done():
				}
			})
			return
		}
		q := newQueue(int(defaultTiming.queue * SampleRate / time.Second))
		done := make(chan struct{})
		began := time.Now()
		go func() {
			defer close(done)
			defer q.close()
			w.play(ctx, func(e Event) {
				// Live audio arrives when its last sample has been captured.
				sleep(ctx, time.Until(began.Add(e.Pos+duration(len(e.Samples)))))
				q.push(e)
			})
		}()
		q.pump(ctx, out, slog.New(slog.DiscardHandler))
		<-done
	}()
	return out
}

func (w *wavSource) play(ctx context.Context, emit func(Event)) {
	device := Device{Name: w.path, Label: filepath.Base(w.path)}
	pos := 0
	fail := func(err error) {
		err = fmt.Errorf("%s: %w", device.Label, err)
		emit(Event{Pos: duration(pos), Status: &Status{State: Failed, Device: device, Err: err}})
	}
	f, err := os.Open(w.path)
	if err != nil {
		fail(err)
		return
	}
	defer f.Close()
	r, err := newWAVReader(bufio.NewReaderSize(f, 64<<10))
	if err != nil {
		fail(err)
		return
	}
	emit(Event{Status: &Status{State: Capturing, Device: device}})

	convert, flush := func(in []float32) []float32 { return in }, func() []float32 { return nil }
	if r.rate != SampleRate {
		rs := newResampler(r.rate)
		convert, flush = rs.write, rs.flush
	}
	var pending []int16
	send := func(in []float32, last bool) {
		for _, v := range in {
			pending = append(pending, toInt16(v))
		}
		for len(pending) >= wavChunk || last && len(pending) > 0 {
			n := min(wavChunk, len(pending))
			emit(Event{Pos: duration(pos), Samples: pending[:n:n]})
			pending = pending[n:]
			pos += n
		}
	}
	for ctx.Err() == nil {
		in, err := r.read()
		send(convert(in), false)
		if err == io.EOF {
			send(flush(), true)
			return
		}
		if err != nil {
			fail(err)
			return
		}
	}
}

func toInt16(v float32) int16 {
	if v != v { // NaN
		return 0
	}
	return int16(math.Round(float64(min(max(v*32768, -32768), 32767))))
}

const (
	wavPCM        = 1
	wavFloat      = 3
	wavExtensible = 0xFFFE
	maxWAVRate    = 384000
)

// wavReader decodes the samples of a WAV stream and mixes the channels to mono.
type wavReader struct {
	r        io.Reader // the data chunk
	rate     int
	channels int
	width    int // bytes per sample
	float    bool
	buf      []byte
}

func newWAVReader(r io.Reader) (*wavReader, error) {
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil || string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	var w *wavReader
	for {
		var head [8]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return nil, errors.New("WAV file without audio data")
		}
		size := int64(binary.LittleEndian.Uint32(head[4:]))
		switch string(head[:4]) {
		case "fmt ":
			if size < 16 || size > 1024 {
				return nil, errors.New("bad WAV format chunk")
			}
			b := make([]byte, size+size%2)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, errors.New("truncated WAV header")
			}
			var err error
			if w, err = parseWAVFormat(b); err != nil {
				return nil, err
			}
		case "data":
			if w == nil {
				return nil, errors.New("WAV data before its format")
			}
			w.r = r
			// Programs that write to a pipe do not know the size.
			if size != 0 && size < 0xFFFFFFFF-1024 {
				w.r = io.LimitReader(r, size)
			}
			w.buf = make([]byte, w.width*w.channels*1024)
			return w, nil
		default:
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, errors.New("WAV file without audio data")
			}
		}
	}
}

func parseWAVFormat(b []byte) (*wavReader, error) {
	le := binary.LittleEndian
	format, bits := le.Uint16(b), le.Uint16(b[14:])
	if format == wavExtensible && len(b) >= 26 {
		format = le.Uint16(b[24:])
	}
	w := &wavReader{
		channels: int(le.Uint16(b[2:])),
		rate:     int(le.Uint32(b[4:])),
		width:    int(bits) / 8,
		float:    format == wavFloat,
	}
	if !(format == wavPCM && bits == 16 || format == wavFloat && (bits == 32 || bits == 64)) {
		return nil, fmt.Errorf("unsupported WAV encoding (format %d, %d bits)", format, bits)
	}
	if w.channels == 0 || w.rate == 0 || w.rate > maxWAVRate || int(le.Uint16(b[12:])) != w.width*w.channels {
		return nil, fmt.Errorf("bad WAV format (%d Hz, %d channels)", w.rate, w.channels)
	}
	return w, nil
}

// read returns the next samples in mono. A file that was cut short ends normally.
func (w *wavReader) read() ([]float32, error) {
	n, err := io.ReadFull(w.r, w.buf)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	frame := w.width * w.channels
	mono := make([]float32, n/frame)
	le := binary.LittleEndian
	for i := range mono {
		var sum float64
		for c := range w.channels {
			b := w.buf[i*frame+c*w.width:]
			switch {
			case !w.float:
				sum += float64(int16(le.Uint16(b))) / 32768
			case w.width == 4:
				sum += float64(math.Float32frombits(le.Uint32(b)))
			default:
				sum += math.Float64frombits(le.Uint64(b))
			}
		}
		mono[i] = float32(sum / float64(w.channels))
	}
	return mono, err
}
