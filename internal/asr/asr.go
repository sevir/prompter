// Package asr turns 16 kHz mono speech into text while the person speaks.
// See docs/spikes/asr.md for the measurements behind the design.
package asr

import "time"

// Recognizer is a loaded model. It is safe for concurrent use; its streams are not.
type Recognizer interface {
	// NewStream starts a transcription. Language is a code such as "en", or "auto".
	NewStream(language string) (Stream, error)
	Close()
}

// Stream transcribes one audio source.
type Stream interface {
	// Write accepts samples in pieces of any size and returns when all that can be
	// decoded has been decoded.
	Write(samples []int16)
	// Text returns the transcript since the start or the last Reset.
	Text() string
	// Activity reports whether someone speaks, as of the last sample written.
	Activity() Activity
	// Reset forgets text and context, for example after audio was lost. Text that was not
	// decoded yet is dropped: call Flush first to keep it.
	Reset()
	// Flush decodes what is still inside the model, as if silence followed.
	Flush()
	Close()
}

// Activity is the state of the voice detector.
type Activity struct {
	Speaking bool
	// Quiet is the time since the last voiced sound, when Speaking is false.
	Quiet time.Duration
}
