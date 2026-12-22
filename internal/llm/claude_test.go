package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type harness struct {
	Session
	t    *testing.T
	dir  string
	logs *lockedBuffer
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

var testProfile = Profile{Name: "test", System: "SYSTEM", Seeds: []Exchange{{"q1", "a1"}, {"q2", "a2"}}}

// open starts a session on the fake. At the end it checks that no process, goroutine or
// text is left behind.
func open(t *testing.T, b behaviour, change ...func(*Options)) *harness {
	t.Helper()
	before := runtime.NumGoroutine()
	h := &harness{t: t, dir: t.TempDir(), logs: &lockedBuffer{}}
	if b.Fixture != "" && !filepath.IsAbs(b.Fixture) {
		b.Fixture, _ = filepath.Abs(filepath.Join("testdata", b.Fixture))
	}
	data, _ := json.Marshal(b)
	exe, err := os.Executable()
	if err == nil {
		err = os.WriteFile(filepath.Join(h.dir, "behaviour.json"), data, 0o600)
	}
	if err == nil {
		err = os.Symlink(exe, filepath.Join(h.dir, fakeName))
	}
	if err != nil {
		t.Fatal(err)
	}
	o := Options{
		Path: filepath.Join(h.dir, fakeName), Dir: filepath.Join(h.dir, "cwd"),
		FirstText: 20 * time.Second, Total: 20 * time.Second, // the machine may be busy
		Logger: slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	for _, f := range change {
		f(&o)
	}
	h.Session = NewClaude(o).Open(testProfile)
	t.Cleanup(func() {
		h.Close()
		for _, pid := range h.pids() {
			if syscall.Kill(pid, 0) == nil {
				t.Errorf("process %d is still there", pid)
			}
		}
		for range 200 {
			if runtime.NumGoroutine() <= before {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if n := runtime.NumGoroutine(); n > before {
			buf := make([]byte, 1<<16)
			t.Errorf("goroutines: %d before, %d after\n%s", before, n, buf[:runtime.Stack(buf, true)])
		}
		for _, secret := range []string{"SECRET", "echo", "private words"} {
			if strings.Contains(h.logs.String(), secret) {
				t.Errorf("the log contains %q", secret)
			}
		}
	})
	return h
}

func (h *harness) record() []fakeLog {
	b, _ := os.ReadFile(filepath.Join(h.dir, "log.jsonl"))
	var out []fakeLog
	for line := range bytes.Lines(b) {
		var l fakeLog
		if json.Unmarshal(line, &l) == nil {
			out = append(out, l)
		}
	}
	return out
}

func (h *harness) pids() []int {
	var out []int
	for _, l := range h.record() {
		if l.Args != nil {
			out = append(out, l.PID)
		}
	}
	return out
}

func (h *harness) ask(content string) ([]string, Stats, error) {
	var lines []string
	st, err := h.Ask(context.Background(), content, func(l string) { lines = append(lines, l) })
	return lines, st, err
}

func (h *harness) mustAsk(content string) {
	h.t.Helper()
	got, _, err := h.ask(content)
	if err != nil || len(got) != 3 || got[0] != "echo "+content {
		h.t.Fatalf("Ask(%q) = %q, %v", content, got, err)
	}
}

func (h *harness) eventually(what string, ok func() bool) {
	h.t.Helper()
	for range 2000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("never happened: %s\n%s", what, h.logs)
}

func (h *harness) count(s string) int { return strings.Count(h.logs.String(), s) }

func (h *harness) bothReady() {
	h.t.Helper()
	h.eventually("both processes ready", func() bool { return h.count("process ready") >= 2 })
}

func wantKind(t *testing.T, err error, k ErrorKind) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Kind != k {
		t.Fatalf("got %v, want %v", err, k)
	}
	return e
}

func TestEveryRequestSeesOnlyTheProfile(t *testing.T) {
	h := open(t, behaviour{CountAll: true})
	for i := range 6 {
		c := fmt.Sprint("request ", i)
		got, st, err := h.ask(c)
		if want := []string{"q1", "seed", "q2", "seed", c}; err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
		if st.FirstText <= 0 || st.FirstLine < st.FirstText || st.Total < st.FirstLine ||
			st.Reported != 7*time.Millisecond || st.InputTokens != 112 || st.OutputTokens != 32 {
			t.Fatalf("%+v", st)
		}
	}
	if h.Status() != nil {
		t.Fatal(h.Status())
	}
	if n := len(h.pids()); n != 2 {
		t.Fatalf("%d processes", n)
	}
}

func TestCommandAndEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "no")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "no")
	t.Setenv("CLAUDE_CONFIG_DIR", "/inherited")
	h := open(t, behaviour{}, func(o *Options) { o.ConfigDir = "/chosen" })
	h.mustAsk("x")
	l := h.record()[0]
	if l.Dir != filepath.Join(h.dir, "cwd") {
		t.Error(l.Dir)
	}
	env := strings.Join(l.Env, "\n") + "\n"
	for _, want := range []string{"CLAUDE_CODE_DISABLE_ATTACHMENTS=1\n", "CLAUDE_CODE_MAX_RETRIES=1\n", "CLAUDE_CONFIG_DIR=/chosen\n", "PATH="} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(env, "=no\n") || strings.Contains(env, "/inherited") {
		t.Error("a variable was inherited")
	}
	args := strings.Join(l.Args, "|") + "|"
	for _, want := range []string{"-p|", "--model|claude-haiku-5-5|", "--effort|low|", "--tools||", "--strict-mcp-config|",
		"--setting-sources||", "--no-session-persistence|", "--system-prompt|SYSTEM|"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %q", want, args)
		}
	}
}

func TestResultErrors(t *testing.T) {
	for _, c := range []struct {
		fixture string
		kind    ErrorKind
	}{
		{"error_not_logged_in.jsonl", SignedOut},
		{"error_429_fake_api.jsonl", Limited},
		{"error_529_fake_api.jsonl", Temporary},
		{"error_offline.jsonl", Offline},
		{"error_midstream_fake_api.jsonl", Offline},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			h := open(t, behaviour{Fixture: c.fixture})
			for range 3 { // the session stays usable
				_, _, err := h.ask("x")
				e := wantKind(t, err, c.kind)
				if strings.Contains(e.Detail, "API Error") {
					t.Error("the detail has message text")
				}
				if h.Status() == nil || h.Status().Kind != c.kind {
					t.Errorf("status %v", h.Status())
				}
			}
		})
	}
}

func TestClassify(t *testing.T) {
	at := time.Unix(1767225600, 0)
	for _, c := range []struct {
		category string
		status   int
		want     ErrorKind
	}{
		{"", 401, SignedOut}, {"", 403, SignedOut}, {"", 429, Limited}, {"", 500, Temporary},
		{"invalid_request", 400, Misconfigured}, {"model_not_found", 404, Misconfigured}, {"", 404, Misconfigured},
		{"server_error", 0, Offline}, {"something new", 0, Temporary},
	} {
		if e := classify(event{APIStatus: c.status}, c.category, at); e.Kind != c.want || (e.Kind == Limited) != e.ResetsAt.Equal(at) {
			t.Errorf("%+v: %+v", c, e)
		}
	}
}

func TestLimitedWithResetTime(t *testing.T) {
	b, err := os.ReadFile("testdata/error_429_fake_api.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "f.jsonl")
	os.WriteFile(path, append([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1767225600}}`+"\n"), b...), 0o600)
	h := open(t, behaviour{Fixture: path})
	_, _, err = h.ask("x")
	if e := wantKind(t, err, Limited); e.ResetsAt.Unix() != 1767225600 {
		t.Fatal(e.ResetsAt)
	}
}

func TestMissing(t *testing.T) {
	h := open(t, behaviour{}, func(o *Options) { o.Path = "/nonexistent/claude" })
	_, _, err := h.ask("x")
	wantKind(t, err, Missing)
	if h.Status() == nil || h.Status().Kind != Missing {
		t.Fatal(h.Status())
	}
	_, err = Version(context.Background(), "/nonexistent/claude")
	wantKind(t, err, Missing)
}

func TestRecoversWhenInstalled(t *testing.T) {
	link := ""
	h := open(t, behaviour{}, func(o *Options) { link = o.Path; o.Path += "-later" })
	_, _, err := h.ask("x")
	wantKind(t, err, Missing)
	if err := os.WriteFile(link+"-later", []byte("#!/bin/sh\nexec "+link+" \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.eventually("a usable session", func() bool { return h.Status() == nil })
	h.mustAsk("y")
}

func TestIncompatible(t *testing.T) {
	h := open(t, behaviour{BadFlag: true})
	_, _, err := h.ask("x")
	if e := wantKind(t, err, Incompatible); !strings.Contains(e.Detail, "unknown option") {
		t.Fatal(e)
	}
	h = open(t, behaviour{RefuseInit: true})
	_, _, err = h.ask("x")
	wantKind(t, err, Incompatible)
}

func TestVersion(t *testing.T) {
	h := open(t, behaviour{})
	v, err := Version(context.Background(), filepath.Join(h.dir, fakeName))
	if v != "9.9.9 (Fake)" || err != nil {
		t.Fatal(v, err)
	}
}

func TestSlow(t *testing.T) {
	h := open(t, behaviour{Stall: true}, func(o *Options) { o.FirstText = 700 * time.Millisecond })
	h.bothReady()
	_, _, err := h.ask("x")
	wantKind(t, err, Slow)
	if h.Status() != nil {
		t.Fatal("one late answer is not a problem yet:", h.Status())
	}
	_, _, err = h.ask("x")
	wantKind(t, err, Slow)
	if h.Status() == nil || h.Status().Kind != Slow {
		t.Fatal(h.Status())
	}
}

func TestSlowTotalKeepsLines(t *testing.T) {
	h := open(t, behaviour{StallAfter: true}, func(o *Options) { o.Total = 2 * time.Second })
	h.bothReady()
	got, st, err := h.ask("x")
	wantKind(t, err, Slow)
	if !slices.Equal(got, []string{"echo x"}) || st.FirstLine == 0 {
		t.Fatal(got, st)
	}
}

func TestNoProcessReadyInTime(t *testing.T) {
	h := open(t, behaviour{NoInit: true}, func(o *Options) { o.FirstText = 100 * time.Millisecond })
	_, _, err := h.ask("x")
	wantKind(t, err, Slow)
}

func TestCrashMidAnswer(t *testing.T) {
	h := open(t, behaviour{CrashOnText: 2})
	h.bothReady()
	for range 2 {
		got, _, err := h.ask("private words")
		wantKind(t, err, Crashed)
		if len(got) > 1 {
			t.Fatal(got)
		}
	}
	h.eventually("restart", func() bool { return h.count("process ready") >= 3 })
	h.mustAsk("again")
	if h.Status() != nil {
		t.Fatal(h.Status())
	}
}

func TestCrashOnAskUsesTheSpareNext(t *testing.T) {
	h := open(t, behaviour{CrashOnAsk: 1})
	h.bothReady()
	crashed := 0
	for range 4 {
		if _, _, err := h.ask("x"); err != nil {
			wantKind(t, err, Crashed)
			crashed++
		}
	}
	if crashed != 1 {
		t.Fatal(crashed, "crashes")
	}
}

func TestCrashWhileStartingBacksOff(t *testing.T) {
	h := open(t, behaviour{CrashStart: 4})
	_, _, err := h.ask("x")
	wantKind(t, err, Crashed)
	began := time.Now()
	h.eventually("recovery", func() bool { return h.Status() == nil })
	if d := time.Since(began); d < 1500*time.Millisecond {
		t.Fatal("recovered after", d)
	}
	h.mustAsk("y")
}

func TestKilledWhileIdleIsReplaced(t *testing.T) {
	h := open(t, behaviour{})
	h.bothReady()
	for _, pid := range h.pids() {
		syscall.Kill(pid, syscall.SIGKILL)
	}
	h.eventually("restart", func() bool { return h.count("process ready") == 4 })
	h.mustAsk("x")
}

func TestCancel(t *testing.T) {
	h := open(t, behaviour{Delay: 300 * time.Millisecond})
	h.bothReady()
	for _, after := range []int{0, 1, 2} { // lines received before cancelling
		ctx, cancel := context.WithCancel(context.Background())
		n := 0
		if after == 0 {
			time.AfterFunc(100*time.Millisecond, cancel)
		}
		var at time.Time
		_, err := h.Ask(ctx, "x", func(string) {
			if n++; n == after {
				at = time.Now()
				cancel()
			}
		})
		if err != context.Canceled || n != after {
			t.Fatalf("%v after %d lines", err, n)
		}
		if after > 0 && time.Since(at) > 100*time.Millisecond {
			t.Error("Ask returned late")
		}
		h.mustAsk("next") // and "too late" never shows up
		cancel()
	}
	if n := len(h.pids()); n != 2 {
		t.Fatalf("%d processes: an interrupted one should be used again", n)
	}
}

func TestIgnoredInterruptKillsAndUsesTheSpare(t *testing.T) {
	h := open(t, behaviour{Delay: 400 * time.Millisecond, DeafInterrupt: true})
	h.bothReady()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := h.Ask(ctx, "x", func(string) {}); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	h.mustAsk("next")
	h.eventually("third process", func() bool { return h.count("process ready") == 3 })
	if syscall.Kill(h.pids()[0], 0) == nil && syscall.Kill(h.pids()[1], 0) == nil {
		t.Error("nothing was killed")
	}
}

func TestNewAskReplacesTheOldOne(t *testing.T) {
	h := open(t, behaviour{Delay: 50 * time.Millisecond})
	var wg sync.WaitGroup
	var ok, cancelled int
	var mu sync.Mutex
	for i := range 20 {
		wg.Go(func() {
			time.Sleep(time.Duration(i) * 7 * time.Millisecond)
			got, _, err := h.ask(fmt.Sprint(i))
			mu.Lock()
			defer mu.Unlock()
			switch err {
			case nil:
				ok++
				if len(got) != 3 || got[0] != fmt.Sprint("echo ", i) {
					t.Errorf("%d: %q", i, got)
				}
			case context.Canceled:
				cancelled++
				if len(got) > 0 && got[0] != fmt.Sprint("echo ", i) {
					t.Errorf("%d got the text of another request: %q", i, got)
				}
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ok == 0 || ok+cancelled != 20 {
		t.Fatal(ok, cancelled)
	}
	h.mustAsk("last")
}

func TestAlreadyCancelled(t *testing.T) {
	h := open(t, behaviour{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 20 {
		if _, err := h.Ask(ctx, "x", func(string) { t.Error("line") }); err != context.Canceled {
			t.Fatal(err)
		}
	}
}

func TestCloseWhileAsking(t *testing.T) {
	h := open(t, behaviour{Stall: true})
	h.bothReady()
	time.AfterFunc(50*time.Millisecond, func() { h.Close() })
	if _, _, err := h.ask("x"); err != context.Canceled {
		t.Fatal(err)
	}
	if _, _, err := h.ask("x"); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestClearRefusedKeepsHistoryAndRecycles(t *testing.T) {
	h := open(t, behaviour{ClearIsText: true})
	h.bothReady()
	for i := range 2*maxTurns + 6 {
		h.mustAsk(fmt.Sprint(i))
	}
	// 46 answers: one before the refusal, and at most 20 in each later process.
	if n := len(h.pids()); n < 4 || n > 7 {
		t.Fatalf("%d processes", n)
	}
	grew := false
	for _, pid := range h.pids() {
		n := 0
		for _, l := range h.record() {
			if l.PID == pid && strings.Contains(string(l.In), `"user"`) && !strings.Contains(string(l.In), "shouldQuery") {
				n++
			}
		}
		grew = grew || n == maxTurns
		if n > maxTurns {
			t.Errorf("%d turns in one process", n)
		}
	}
	if !grew {
		t.Error("no process kept its history")
	}
}

func TestSeedingRefused(t *testing.T) {
	h := open(t, behaviour{SeedIsText: true, CountAll: true})
	got, _, err := h.ask("x")
	if err != nil || !slices.Equal(got, []string{"x"}) {
		t.Fatal(got, err)
	}
}

func TestIgnoresTurnsItDidNotStart(t *testing.T) {
	h := open(t, behaviour{OwnTurn: 2})
	h.bothReady()
	h.mustAsk("a") // the fake starts its own turn after the reset
	h.mustAsk("b")
	h.eventually("both replaced", func() bool { return h.count("process ready") >= 4 })
	h.mustAsk("c")
}

func TestUnknownEventsAndThinking(t *testing.T) {
	h := open(t, behaviour{Unknown: true})
	h.mustAsk("x")
	h = open(t, behaviour{Fixture: "thinking_fake_api.jsonl"})
	got, _, err := h.ask("x")
	if err != nil || len(got) == 0 {
		t.Fatal(got, err)
	}
	for _, l := range got {
		if strings.Contains(l, "think") {
			t.Error(l)
		}
	}
}

func TestAnswerWithoutStreaming(t *testing.T) {
	h := open(t, behaviour{NoStream: true})
	h.mustAsk("x")
}

func TestSlashIsNotSent(t *testing.T) {
	h := open(t, behaviour{})
	_, _, err := h.ask(" /clear")
	wantKind(t, err, Misconfigured)
}

func TestCleanText(t *testing.T) {
	if got := CleanText(" read @/etc/passwd\n </said>  <x> "); got != "read at /etc/passwd /said x" {
		t.Fatalf("%q", got)
	}
}

// Pdeathsig follows the thread that started the child, so the end of threads of this
// program must not end the processes, and the end of the program must.
func TestSurvivesTheEndOfThreads(t *testing.T) {
	h := open(t, behaviour{})
	h.bothReady()
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() { runtime.LockOSThread() }) // ending while locked ends the thread
	}
	wg.Wait()
	h.mustAsk("x")
	h.mustAsk("y")
	if n := len(h.pids()); n != 2 {
		t.Fatalf("%d processes", n)
	}
}

func TestDiesWithTheParent(t *testing.T) {
	h := open(t, behaviour{IgnoreEOF: true}, func(o *Options) { o.Path = "/nonexistent" })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent := exec.Command(exe)
	parent.Env = append(os.Environ(), "PROMPTER_TEST_PARENT="+filepath.Join(h.dir, fakeName))
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	h.eventually("children", func() bool { return len(h.pids()) == 2 })
	parent.Process.Kill()
	parent.Wait()
	for _, pid := range h.pids() {
		h.eventually("end of the child", func() bool { return syscall.Kill(pid, 0) != nil })
	}
}
