package main

import (
	"flag"
	"fmt"
	"slices"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

func newVad(model string, threshold, minSilence, minSpeech float64) (*sherpa.VoiceActivityDetector, error) {
	c := sherpa.VadModelConfig{SampleRate: sampleRate, NumThreads: 1, Provider: "cpu"}
	c.SileroVad = sherpa.SileroVadModelConfig{Model: model, Threshold: float32(threshold), MinSilenceDuration: float32(minSilence),
		MinSpeechDuration: float32(minSpeech), WindowSize: 512, MaxSpeechDuration: 3600}
	v := sherpa.NewVoiceActivityDetector(&c, 30)
	if v == nil {
		return nil, fmt.Errorf("cannot load %s", model)
	}
	return v, nil
}

func cmdVad(args []string) error {
	fs := flag.NewFlagSet("vad", flag.ExitOnError)
	model := fs.String("model", "", "silero_vad.onnx")
	manifest := fs.String("manifest", "", "manifest with word times")
	th := fs.Float64("threshold", 0.5, "speech probability")
	sil := fs.Float64("min-silence", 0.1, "seconds of silence before IsSpeech becomes false")
	sp := fs.Float64("min-speech", 0.1, "seconds of speech before IsSpeech becomes true")
	noise := fs.Float64("noise", 0, "RMS of noise added to the audio")
	v := fs.Bool("v", false, "print every transition")
	fs.Parse(args)
	items, err := readManifest(*manifest, 0)
	if err != nil {
		return err
	}
	vad, err := newVad(*model, *th, *sil, *sp)
	if err != nil {
		return err
	}
	defer sherpa.DeleteVoiceActivityDetector(vad)
	var start, stop, resume, midStop stats
	var busy, audio float64
	limits := []float64{0.35, 0.9}
	hit, miss, false_ := make([]int, 2), make([]int, 2), make([]int, 2)
	for _, it := range items {
		if len(it.times) == 0 {
			continue // no annotation to compare with
		}
		vad.Reset()
		vad.Clear()
		lead := 0.5
		pcm := append(silence(lead), it.pcm...)
		pcm = append(pcm, silence(2)...)
		for i, x := range quiet(float64(len(pcm))/sampleRate, *noise) {
			pcm[i] += x
		}
		// The truth: speech runs of the annotation, merged below 80 ms.
		var runs [][2]float64
		for _, t := range it.times {
			if t[1] == 0 {
				continue
			}
			if n := len(runs); n > 0 && t[0]-runs[n-1][1] < 0.08 {
				runs[n-1][1] = t[1]
			} else {
				runs = append(runs, t)
			}
		}
		for i := range runs {
			runs[i][0] += lead
			runs[i][1] += lead
		}
		// The detector's silences: from the moment IsSpeech becomes false, and back.
		var quiets [][2]float64
		on := false
		t := time.Now()
		for i := 0; i+320 <= len(pcm); i += 320 {
			vad.AcceptWaveform(pcm[i : i+320])
			for !vad.IsEmpty() {
				vad.Pop()
			}
			if now := vad.IsSpeech(); now != on {
				at := float64(i+320) / sampleRate
				on = now
				if *v {
					fmt.Printf("%s %.2f %v\n", it.id, at, on)
				}
				if on && len(quiets) > 0 {
					quiets[len(quiets)-1][1] = at
				} else if on {
					start = append(start, at-runs[0][0])
				} else {
					quiets = append(quiets, [2]float64{at, 1e9})
				}
			}
		}
		busy += time.Since(t).Seconds()
		audio += float64(len(pcm)) / sampleRate
		if n := len(quiets); n > 0 {
			stop = append(stop, quiets[n-1][0]-runs[len(runs)-1][1])
		}
		used := make([]bool, len(quiets))
		for i := 0; i+1 < len(runs); i++ {
			a, b := runs[i][1], runs[i+1][0]
			for k, l := range limits {
				if b-a < l+0.1 {
					continue
				}
				j := slices.IndexFunc(quiets, func(q [2]float64) bool { return q[0] > a-0.1 && q[0] < b && q[1]-q[0]+*sil >= l })
				if j < 0 {
					if *v {
						fmt.Printf("%s missed %.0f ms: annotated gap %.2f-%.2f\n", it.id, l*1000, a, b)
					}
					miss[k]++
					continue
				}
				hit[k]++
				used[j] = true
				if k == 0 {
					midStop = append(midStop, quiets[j][0]-a)
					resume = append(resume, quiets[j][1]-b)
				}
			}
		}
		// A false alarm: the timer fires although no annotated gap of nearly that length is there.
		for _, q := range quiets {
			for k, l := range limits {
				if q[1] > 1e8 || q[1]-q[0]+*sil < l {
					continue
				}
				real := false
				for i := 0; i+1 < len(runs); i++ {
					real = real || (q[0] > runs[i][1]-0.1 && q[0] < runs[i+1][0] && runs[i+1][0]-runs[i][1] > l-0.15)
				}
				if !real {
					if *v {
						fmt.Printf("%s false %.0f ms: detector %.2f-%.2f\n", it.id, l*1000, q[0]-*sil, q[1])
					}
					false_[k]++
				}
			}
		}
	}
	fmt.Printf("threshold=%.2f min-silence=%.2f min-speech=%.2f noise=%g items=%d audio=%.0fs\n  start      %s\n  final stop %s\n  mid stop   %s\n  resume     %s\n",
		*th, *sil, *sp, *noise, len(items), audio, start, stop, midStop, resume)
	for k, l := range limits {
		fmt.Printf("  timer %.0f ms: %d of %d annotated gaps found, %d false alarms\n", l*1000, hit[k], hit[k]+miss[k], false_[k])
	}
	fmt.Printf("  cpu %.3f%% of one core, loadavg %s\n", 100*busy/audio, loadavg())
	return nil
}
