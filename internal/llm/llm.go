// Package llm defines the text model used by prompter and the backend that runs it
// through the Claude Code CLI. See docs/spikes/claude.md for the measurements.
package llm

import (
	"context"
	"fmt"
	"time"
)

// Exchange is one example question and answer placed in the history before a request.
type Exchange struct{ User, Assistant string }

// Profile is the fixed part of a conversation. Every request sees only the profile and its
// own content: earlier requests never leak into it.
type Profile struct {
	// Name identifies the profile in logs, for example "continue".
	Name   string
	System string
	Seeds  []Exchange
}

// Backend opens sessions.
type Backend interface {
	// Open prepares a session. It returns quickly: problems found while starting are
	// reported by Session.Ask and Session.Status.
	Open(p Profile) Session
}

// Session answers requests, one at a time. A call to Ask cancels the one in progress.
type Session interface {
	// Ask sends content and calls onLine for each complete line of the answer, in order,
	// from a single goroutine. It returns when the answer ends. When ctx is cancelled it
	// returns ctx.Err() at once and onLine is not called again.
	// Other failures are of type *Error.
	Ask(ctx context.Context, content string, onLine func(string)) (Stats, error)
	// Status returns the last known problem, or nil when the session is usable.
	Status() *Error
	Close() error
}

// Stats describes one answer. It holds no text, so it can be logged.
type Stats struct {
	FirstText time.Duration
	FirstLine time.Duration
	Total     time.Duration
	// Reported is the duration measured by the CLI. A large difference from Total points
	// to delays on this computer and not in the service.
	Reported     time.Duration
	InputTokens  int
	OutputTokens int
}

// ErrorKind classifies a failure so that the interface can explain it.
type ErrorKind int

const (
	// Missing means that the claude executable was not found.
	Missing ErrorKind = iota + 1
	// Incompatible means that the installed CLI does not accept our options.
	Incompatible
	// SignedOut means that the user has to sign in to Claude Code.
	SignedOut
	// Limited means that a usage limit was reached.
	Limited
	// Temporary means a failure of the service that can go away by itself.
	Temporary
	// Offline means that the service cannot be reached.
	Offline
	// Slow means that the answer missed its deadline.
	Slow
	// Misconfigured means a wrong setting, such as an unknown model.
	Misconfigured
	// Crashed means that the process ended unexpectedly.
	Crashed
)

var kindNames = map[ErrorKind]string{
	Missing: "missing", Incompatible: "incompatible", SignedOut: "signed-out", Limited: "limited",
	Temporary: "temporary", Offline: "offline", Slow: "slow", Misconfigured: "misconfigured",
	Crashed: "crashed",
}

func (k ErrorKind) String() string { return kindNames[k] }

// Error is a classified failure. Detail is for diagnostics and never contains a transcript.
type Error struct {
	Kind     ErrorKind
	Detail   string
	ResetsAt time.Time // for Limited, when known
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return "claude: " + e.Kind.String()
	}
	return fmt.Sprintf("claude: %s: %s", e.Kind, e.Detail)
}
