package llm

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The fake claude is this test binary, started through a symbolic link named fakeName.
// It reads its behaviour from a file beside the link, because the child environment is an
// allowlist and has no room for a test variable.
const fakeName = "fake-claude"

type behaviour struct {
	Fixture  string // replay the events of this file as the answer to every request
	CountAll bool   // answer with the history, to see what the model would see

	Delay         time.Duration // before each line of an answer
	Stall         bool          // never answer a request
	StallAfter    bool          // never finish an answer that has started
	CrashStart    int           // the first n processes exit after initialize
	CrashOnText   int           // the first n processes die after the first line of an answer
	CrashOnAsk    int           // the first n processes die when they get a request
	BadFlag       bool          // exit like a CLI that does not know an option
	NoInit        bool          // do not answer initialize
	RefuseInit    bool
	ClearIsText   bool // /clear goes to the model
	SeedIsText    bool // shouldQuery is ignored
	DeafInterrupt bool
	IgnoreEOF     bool
	OwnTurn       int // the first n processes start a turn by themselves once
	Unknown       bool
	NoStream      bool // text only in the result
}

func TestMain(m *testing.M) {
	if path := os.Getenv("PROMPTER_TEST_PARENT"); path != "" { // see TestDiesWithTheParent
		NewClaude(Options{Path: path, Dir: filepath.Dir(path)}).Open(testProfile)
		time.Sleep(time.Minute)
		return
	}
	if filepath.Base(os.Args[0]) == fakeName {
		runFake(filepath.Dir(os.Args[0]))
		return
	}
	os.Exit(m.Run())
}

// fakeLog is one line of the record that the fake leaves for the test.
type fakeLog struct {
	PID  int
	Args []string        `json:",omitempty"`
	Env  []string        `json:",omitempty"`
	Dir  string          `json:",omitempty"`
	In   json.RawMessage `json:",omitempty"`
}

type fake struct {
	behaviour
	n    int // order of this process, from 1
	in   chan []byte
	log  *os.File
	hist []string
	once bool
}

func runFake(dir string) {
	f := &fake{in: make(chan []byte)}
	b, err := os.ReadFile(filepath.Join(dir, "behaviour.json"))
	if err != nil || json.Unmarshal(b, &f.behaviour) != nil {
		os.Exit(99)
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("9.9.9 (Fake)")
		return
	}
	for f.n = 1; ; f.n++ { // creating a file is atomic across processes
		c, err := os.OpenFile(filepath.Join(dir, fmt.Sprint("proc-", f.n)), os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			c.Close()
			break
		}
	}
	f.log, _ = os.OpenFile(filepath.Join(dir, "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	wd, _ := os.Getwd()
	f.record(fakeLog{Args: os.Args[1:], Env: os.Environ(), Dir: wd})
	if f.BadFlag {
		fmt.Fprintln(os.Stderr, "error: unknown option '--include-partial-messages'")
		os.Exit(1)
	}
	go func() {
		r := bufio.NewReader(os.Stdin)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				if f.IgnoreEOF {
					return
				}
				syscall.Exit(0) // os.Exit takes a second under the race detector
			}
			f.in <- line
		}
	}()
	for {
		line := <-f.in
		f.handle(line)
	}
}

func (f *fake) record(l fakeLog) {
	l.PID = os.Getpid()
	b, _ := json.Marshal(l)
	f.log.Write(append(b, '\n'))
}

func say(s string) { os.Stdout.WriteString(s + "\n") }

func sayText(t string) {
	b, _ := json.Marshal(t)
	say(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(b) + `}}}`)
}

const (
	sayRequesting = `{"type":"system","subtype":"status","status":"requesting"}`
	sayStop       = `{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`
	sayDone       = `{"type":"result","subtype":"success","is_error":false,"api_error_status":null,"result":"","duration_ms":7,"usage":{"input_tokens":2,"cache_creation_input_tokens":10,"cache_read_input_tokens":100,"output_tokens":32}}`
	sayAborted    = `{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_streaming","stop_reason":null}`
)

type fakeInput struct {
	Type        string
	RequestID   string `json:"request_id"`
	Request     struct{ Subtype string }
	ShouldQuery *bool
	Message     struct{ Content json.RawMessage }
}

func (f *fake) handle(line []byte) {
	f.record(fakeLog{In: line})
	var m fakeInput
	json.Unmarshal(line, &m)
	var text string
	json.Unmarshal(m.Message.Content, &text)
	switch {
	case m.Request.Subtype == "initialize":
		if f.NoInit {
			return
		}
		if f.n <= f.CrashStart {
			say(`{"type":"system","subtype":"hello"}`)
			os.Exit(3)
		}
		sub := "success"
		if f.RefuseInit {
			sub = "error"
		}
		say(`{"type":"control_response","response":{"subtype":"` + sub + `","request_id":"` + m.RequestID + `","response":{"account":{"email":"SECRET"}}}}`)
	case m.Request.Subtype == "interrupt": // idle: there is no result
		say(`{"type":"control_response","response":{"subtype":"success","request_id":"` + m.RequestID + `"}}`)
	case m.Type == "assistant":
		f.hist = append(f.hist, "seed")
	case text == "/clear" && !f.ClearIsText:
		f.hist = nil
		say(`{"type":"conversation_reset"}`)
		say(`{"type":"system","subtype":"init"}`)
		say(sayDone)
		if f.n <= f.OwnTurn && !f.once {
			f.once = true
			time.Sleep(50 * time.Millisecond)
			say(sayRequesting)
			sayText("not yours\n")
			say(sayDone)
		}
	case m.ShouldQuery != nil && !*m.ShouldQuery && !f.SeedIsText:
		f.hist = append(f.hist, text)
		say(sayDone)
	default:
		f.answer(text)
	}
}

func (f *fake) answer(text string) {
	if f.n <= f.CrashOnAsk {
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
	say(`{"type":"system","subtype":"init"}`)
	say(sayRequesting)
	if f.Unknown {
		say(`not json`)
		say(`{"type":"brand_new","error":{"an":"object"},"event":[1]}`)
		say(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hidden\n","text":"hidden\n"}}}`)
	}
	if f.Fixture != "" {
		b, err := os.ReadFile(f.Fixture)
		if err != nil {
			os.Exit(98)
		}
		os.Stdout.Write(b)
		return
	}
	lines := []string{"echo " + text, "history " + fmt.Sprint(len(f.hist)), "third"}
	if f.CountAll {
		lines = append(slices.Clone(f.hist), text)
	}
	f.hist = append(f.hist, text, "answer")
	if f.NoStream {
		b, _ := json.Marshal(strings.Join(lines, "\n"))
		say(strings.Replace(sayDone, `"result":""`, `"result":`+string(b), 1))
		return
	}
	if f.Stall {
		f.wait(time.Hour)
		return
	}
	for i, l := range lines {
		if f.wait(f.Delay) {
			return
		}
		// Split words and lines at awkward places.
		cut := min(2, len(l))
		sayText(l[:cut])
		if i+1 < len(lines) {
			sayText(l[cut:] + "\n")
		} else {
			sayText(l[cut:])
		}
		if f.n <= f.CrashOnText {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		if f.StallAfter && f.wait(time.Hour) {
			return
		}
	}
	say(sayStop)
	say(sayDone)
}

// wait reports whether the turn was interrupted.
func (f *fake) wait(d time.Duration) bool {
	timeout := time.After(d)
	for {
		select {
		case <-timeout:
			return false
		case line := <-f.in:
			f.record(fakeLog{In: line})
			if !f.DeafInterrupt && strings.Contains(string(line), `"interrupt"`) {
				say(`{"type":"control_response","response":{"subtype":"success"}}`)
				sayText("too late\n")
				say(sayAborted)
				return true
			}
		}
	}
}
