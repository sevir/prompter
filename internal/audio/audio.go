// Package audio captures 16 kHz mono sound from PipeWire or from a WAV file.
// See docs/spikes/audio.md for the measurements behind the design.
package audio

import (
	"context"
	"time"
)

// SampleRate is the rate of all audio in the application, in samples per second.
const SampleRate = 16000

// Input says what kind of device is captured.
type Input int

const (
	// Microphone captures an audio source.
	Microphone Input = iota
	// System captures what an audio sink plays.
	System
)

func (i Input) String() string {
	if i == System {
		return "system"
	}
	return "microphone"
}

// Event is one step of a capture: samples, a status change, or both.
type Event struct {
	// Pos is the position of the first sample since the capture started. It includes lost
	// audio, so it never goes back and follows real time.
	Pos     time.Duration
	Samples []int16
	// Gap means that audio was lost just before Samples: the recogniser must not join both sides.
	Gap bool
	// Captured is the time when the last sample arrived. It is zero when the source does not
	// follow real time.
	Captured time.Time
	// Status is set when the state of the capture changes.
	Status *Status
}

// State is the health of a capture.
type State int

const (
	// Starting means that no audio has arrived yet.
	Starting State = iota
	// Capturing means that audio is arriving from Status.Device.
	Capturing
	// DeviceLost means that the device is missing. The capture waits for it.
	DeviceLost
	// Stalled means that the audio service does not deliver data. The capture retries.
	Stalled
	// Failed means that the capture cannot work, for example because pw-record is missing.
	Failed
)

// Status describes a capture for the user interface.
type Status struct {
	State  State
	Device Device
	// Err is set for Stalled and Failed.
	Err error
}

// Source produces audio.
type Source interface {
	// Start begins to capture. The channel is closed when the source ends or ctx is
	// cancelled, after all resources are released. A slow reader never blocks a live
	// capture: audio is dropped and the next event has Gap set.
	Start(ctx context.Context) <-chan Event
}

// Device is a microphone or an output that can be captured.
type Device struct {
	Input Input
	// Name is the stable PipeWire node name, used in the configuration.
	Name string
	// Label is the description for people.
	Label string
	// Default means that it is the current system default for its input kind.
	Default bool
}
