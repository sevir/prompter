// Package suggest offers ways to continue a sentence that the speaker left unfinished.
package suggest

import (
	"context"
	"errors"
	"strings"

	"github.com/sevir/prompter/internal/llm"
)

// Input is what the model sees. See Split to get Said and Unfinished from a transcript.
type Input struct {
	Notes      string // facts about the situation, written by the user
	Said       string // earlier speech
	Unfinished string
	Avoid      []string // lines already offered for this sentence
}

// ErrNothingToContinue means that Input.Unfinished has no words.
var ErrNothingToContinue = errors.New("suggest: nothing to continue")

// Service answers one request at a time; a new one cancels the one in progress.
type Service struct{ session llm.Session }

// New opens a session on the backend. Close ends it.
func New(b llm.Backend) *Service { return &Service{b.Open(profile())} }

// Ask calls onLine with each good suggestion as it arrives, three at most. It can also end
// without error and without suggestions, when no line passed the checks.
func (s *Service) Ask(ctx context.Context, in Input, onLine func(string)) (llm.Stats, error) {
	if strings.TrimSpace(llm.CleanText(in.Unfinished)) == "" {
		return llm.Stats{}, ErrNothingToContinue
	}
	shown := 0
	ask := func() (llm.Stats, error) {
		c := newChecker(in)
		return s.session.Ask(ctx, message(in), func(raw string) {
			if line, ok := c.check(raw); ok {
				shown++
				onLine(line)
			}
		})
	}
	st, err := ask()
	if err != nil || shown > 0 {
		return st, err
	}
	// The model sometimes refuses an ordinary sentence. A second attempt usually works, and
	// late suggestions are better than none.
	first := st.Total
	st, err = ask()
	if st.FirstText > 0 {
		st.FirstText += first
	}
	if st.FirstLine > 0 {
		st.FirstLine += first
	}
	st.Total += first
	return st, err
}

// Status returns the last known problem, or nil.
func (s *Service) Status() *llm.Error { return s.session.Status() }

// Close ends the session.
func (s *Service) Close() error { return s.session.Close() }
