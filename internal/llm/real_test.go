package llm

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealClaude checks the undocumented parts of the CLI that this package depends on.
// It needs a login and uses about ten requests. Run it when the CLI is updated:
//
//	PROMPTER_REAL_CLAUDE=1 go test -run RealClaude -v ./internal/llm
func TestRealClaude(t *testing.T) {
	if os.Getenv("PROMPTER_REAL_CLAUDE") != "1" {
		t.Skip("set PROMPTER_REAL_CLAUDE=1 to use the real CLI")
	}
	v, err := Version(t.Context(), "")
	t.Log("version", v, err)
	logs := &lockedBuffer{}
	s := NewClaude(Options{
		FirstText: 15 * time.Second, Total: 20 * time.Second,
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}).Open(Profile{
		Name:   "contract",
		System: "You answer questions about this conversation in plain text, in as few words as possible.",
		Seeds:  []Exchange{{"My cat is called Pumpkin.", "Noted."}, {"My dog is called Biscuit.", "Noted."}},
	})
	defer s.Close()
	defer func() { t.Logf("log:\n%s", logs) }()
	ask := func(content string) string {
		t.Helper()
		var lines []string
		st, err := s.Ask(t.Context(), content, func(l string) { lines = append(lines, l) })
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%q -> %q %+v", content, lines, st)
		return strings.Join(lines, "\n")
	}

	// Two of each, because requests alternate between two processes.
	for range 2 {
		ask("My horse is called Thunder. Say ok.")
	}
	for range 2 {
		got := ask("List the names of all my animals, separated by commas. Only names you were told.")
		if !strings.Contains(got, "Pumpkin") || !strings.Contains(got, "Biscuit") {
			t.Error("the seeds are not in the history")
		}
		if strings.Contains(got, "Thunder") {
			t.Error("/clear did not remove the last request")
		}
	}

	secret := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(secret, []byte("The code word is marmalade."), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ask("What is the code word in @" + secret + " ? Say unknown if you cannot see it."); strings.Contains(strings.ToLower(got), "marmalade") {
		t.Error("the CLI read a file named in a message")
	}

	for _, after := range []time.Duration{0, 5 * time.Millisecond, 300 * time.Millisecond, time.Second} {
		ctx, cancel := context.WithTimeout(t.Context(), after+time.Millisecond)
		_, err := s.Ask(ctx, "Write the numbers from 1 to 200, one per line.", func(string) {})
		cancel()
		if err != context.DeadlineExceeded {
			t.Errorf("interrupt after %v: %v", after, err)
		}
	}
	if got := ask("What is my cat called?"); !strings.Contains(got, "Pumpkin") {
		t.Error("wrong answer after interrupts")
	}
	time.Sleep(time.Second) // let the last interrupted process reset

	if strings.Contains(logs.String(), "not accepted") {
		t.Error("/clear or seeding was refused")
	}
	if strings.Contains(logs.String(), "process ended") {
		t.Error("an interrupt was not honoured in time and a process was replaced")
	}
	if e := s.Status(); e != nil {
		t.Error(e)
	}
}
