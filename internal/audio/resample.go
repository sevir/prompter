package audio

import "math"

// resampler converts mono samples from one rate to SampleRate with a windowed-sinc filter.
type resampler struct {
	up, down int // output and input rate without common factors
	half     int // taps on each side of the centre
	scale    float64
	phases   map[int][]float32 // filters by phase, built on demand

	buf   []float32 // input from position start on
	start int
	next  int // index of the next output sample
}

const (
	zeroCrossings = 32
	kaiserBeta    = 8 // about 80 dB of attenuation
	// passband leaves room for the filter slope below half of the lower rate.
	passband = 0.92
)

func newResampler(rate int) *resampler {
	g := gcd(rate, SampleRate)
	r := &resampler{up: SampleRate / g, down: rate / g, phases: map[int][]float32{}}
	r.scale = passband * min(1, float64(SampleRate)/float64(rate))
	r.half = int(math.Ceil(zeroCrossings / min(1, float64(SampleRate)/float64(rate))))
	r.start = -r.half
	r.buf = make([]float32, r.half) // silence before the first sample
	return r
}

// write adds input and returns the output that is complete.
func (r *resampler) write(in []float32) []float32 {
	r.buf = append(r.buf, in...)
	var out []float32
	for {
		centre := r.next * r.down / r.up
		if centre+r.half >= r.start+len(r.buf) {
			break
		}
		taps := r.taps(r.next * r.down % r.up)
		window := r.buf[centre-r.half+1-r.start:]
		var sum float32
		for i, t := range taps {
			sum += t * window[i]
		}
		out = append(out, sum)
		r.next++
	}
	if used := r.next*r.down/r.up - r.half + 1 - r.start; used > 0 {
		used = min(used, len(r.buf))
		r.buf = append(r.buf[:0], r.buf[used:]...)
		r.start += used
	}
	return out
}

// flush returns the output for the end of the input.
func (r *resampler) flush() []float32 {
	total := r.start + len(r.buf) // input length
	want := (total*r.up + r.down - 1) / r.down
	have := r.next
	out := r.write(make([]float32, r.half+1))
	return out[:min(len(out), max(0, want-have))]
}

// taps returns the filter for an output that lies phase/up after an input sample.
func (r *resampler) taps(phase int) []float32 {
	if t, ok := r.phases[phase]; ok {
		return t
	}
	t := make([]float32, 2*r.half)
	frac := float64(phase) / float64(r.up)
	sum := 0.0
	for pass := range 2 {
		for i := range t {
			x := float64(i-r.half+1) - frac
			w := x / float64(r.half)
			v := sinc(x*r.scale) * bessel0(kaiserBeta*math.Sqrt(max(0, 1-w*w)))
			if pass == 0 {
				sum += v
			} else {
				t[i] = float32(v / sum) // unity gain at 0 Hz
			}
		}
	}
	r.phases[phase] = t
	return t
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// bessel0 is the modified Bessel function of the first kind and order zero.
func bessel0(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1.0; term > sum*1e-12; k++ {
		term *= (x / 2 / k) * (x / 2 / k)
		sum += term
	}
	return sum
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
