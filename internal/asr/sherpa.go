package asr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"

	"github.com/sevir/prompter/internal/audio"
)

// Files of a transducer model, in Options.Model.
var ModelFiles = []string{"encoder.int8.onnx", "decoder.int8.onnx", "joiner.int8.onnx", "tokens.txt"}

// Options configures the sherpa-onnx engine.
type Options struct {
	Model string // directory with ModelFiles
	VAD   string // silero_vad.onnx
	// Threads is for the speech model; default 1. The threads of the library spin while they
	// wait, so a second one costs two whole cores all the time.
	Threads int
	// Multilingual models take the language of each stream; others would ignore it.
	Multilingual bool
}

const (
	// leadIn is silence before the first word of a stream. Without it the model loses the
	// first words.
	leadIn = 500 * time.Millisecond
	// leadOut is silence added when the speaker stops: the model gives the last word only
	// after more audio, and this saves waiting for it.
	leadOut = 320 * time.Millisecond
	// flushOut is the same for the end of a stream, where nothing else will follow.
	flushOut = 800 * time.Millisecond

	vadThreshold  = 0.5
	vadMinSpeech  = 50 * time.Millisecond
	vadMinSilence = 100 * time.Millisecond
	// vadDelay is the median time from the last sound to the moment the detector says so.
	vadDelay = 150 * time.Millisecond
)

type recognizer struct {
	o   Options
	rec *sherpa.OnlineRecognizer
}

// Open loads a model. It takes a second or two and about 1 GB of memory.
func Open(o Options) (Recognizer, error) {
	if o.Threads == 0 {
		o.Threads = 1
	}
	// The library ends the whole process when a file is missing.
	paths := []string{o.VAD}
	for _, f := range ModelFiles {
		paths = append(paths, filepath.Join(o.Model, f))
	}
	for _, p := range paths {
		if fi, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("speech model: %w", err)
		} else if fi.Size() == 0 {
			return nil, fmt.Errorf("speech model: %s is empty", p)
		}
	}
	c := sherpa.OnlineRecognizerConfig{DecodingMethod: "greedy_search"}
	c.FeatConfig = sherpa.FeatureConfig{SampleRate: audio.SampleRate, FeatureDim: 80}
	c.ModelConfig.Transducer.Encoder = paths[1]
	c.ModelConfig.Transducer.Decoder = paths[2]
	c.ModelConfig.Transducer.Joiner = paths[3]
	c.ModelConfig.Tokens = paths[4]
	c.ModelConfig.NumThreads = o.Threads
	c.ModelConfig.Provider = "cpu"
	rec := sherpa.NewOnlineRecognizer(&c)
	if rec == nil {
		return nil, errors.New("speech model: it cannot be loaded")
	}
	return &recognizer{o, rec}, nil
}

func (r *recognizer) Close() { sherpa.DeleteOnlineRecognizer(r.rec) }

func (r *recognizer) NewStream(language string) (Stream, error) {
	c := sherpa.VadModelConfig{SampleRate: audio.SampleRate, NumThreads: 1, Provider: "cpu"}
	c.SileroVad = sherpa.SileroVadModelConfig{
		Model: r.o.VAD, Threshold: vadThreshold, WindowSize: 512, MaxSpeechDuration: 3600,
		MinSpeechDuration: float32(vadMinSpeech.Seconds()), MinSilenceDuration: float32(vadMinSilence.Seconds()),
	}
	vad := sherpa.NewVoiceActivityDetector(&c, 10)
	if vad == nil {
		return nil, errors.New("voice detector: it cannot be loaded")
	}
	s := &stream{r: r, language: language, vad: vad}
	s.start()
	return s, nil
}

type stream struct {
	r        *recognizer
	language string
	s        *sherpa.OnlineStream
	vad      *sherpa.VoiceActivityDetector
	text     string
	activity Activity
}

func (s *stream) start() {
	s.s = sherpa.NewOnlineStream(s.r.rec)
	if s.r.o.Multilingual {
		s.s.SetOption("language", s.language)
	}
	s.decode(silence(leadIn))
	s.text = ""
}

func silence(d time.Duration) []float32 {
	return make([]float32, int(d*audio.SampleRate/time.Second))
}

func (s *stream) Write(samples []int16) {
	if len(samples) == 0 {
		return // the library panics
	}
	x := make([]float32, len(samples))
	for i, v := range samples {
		x[i] = float32(v) / 32768
	}
	speaking := s.activity.Speaking
	s.detect(x)
	if speaking && !s.activity.Speaking {
		x = append(x, silence(leadOut)...)
	}
	s.decode(x)
}

func (s *stream) detect(x []float32) {
	s.vad.AcceptWaveform(x)
	for !s.vad.IsEmpty() {
		s.vad.Pop() // the segments themselves are not used
	}
	switch speaking := s.vad.IsSpeech(); {
	case speaking:
		s.activity = Activity{Speaking: true}
	case s.activity.Speaking:
		s.activity = Activity{Quiet: vadDelay}
	default:
		s.activity.Quiet += time.Duration(len(x)) * time.Second / audio.SampleRate
	}
}

func (s *stream) decode(x []float32) {
	s.s.AcceptWaveform(audio.SampleRate, x)
	changed := false
	for s.r.rec.IsReady(s.s) {
		s.r.rec.Decode(s.s)
		changed = true
	}
	// Reading the result copies the whole text, so do it only when it can be different.
	if changed {
		s.text = s.r.rec.GetResult(s.s).Text
	}
}

func (s *stream) Text() string       { return s.text }
func (s *stream) Activity() Activity { return s.activity }
func (s *stream) Flush()             { s.decode(silence(flushOut)) }

func (s *stream) Reset() {
	// A new stream, because Reset of the library keeps part of the context.
	sherpa.DeleteOnlineStream(s.s)
	s.start()
	s.vad.Reset()
	s.vad.Clear()
	s.activity = Activity{}
}

func (s *stream) Close() {
	sherpa.DeleteOnlineStream(s.s)
	sherpa.DeleteVoiceActivityDetector(s.vad)
}
