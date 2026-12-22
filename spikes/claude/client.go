package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Options describes one claude child process.
type Options struct {
	Bin    string
	Model  string
	Effort string
	System string
	Dir    string
	Env    []string // extra variables, appended after the allowlist
	Args   []string // extra flags
	Tee    string   // raw stdout copy, for fixtures
	NoHome bool
}

// childEnv builds the environment from an allowlist: a denylist would miss the
// next CLAUDE_CODE_* variable somebody invents.
func childEnv(extra []string) []string {
	var out []string
	for _, k := range []string{"HOME", "PATH", "USER", "LOGNAME", "LANG", "TMPDIR", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME",
		"DBUS_SESSION_BUS_ADDRESS", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return append(out, extra...)
}

func (o Options) argv() []string {
	a := []string{"-p", "--model", o.Model}
	if o.Effort != "" {
		a = append(a, "--effort", o.Effort)
	}
	a = append(a,
		"--input-format", "stream-json", "--output-format", "stream-json",
		"--include-partial-messages", "--verbose",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "",
		"--no-session-persistence", "--system-prompt", o.System)
	return append(a, o.Args...)
}

type Usage struct {
	Input       int `json:"input_tokens"`
	CacheCreate int `json:"cache_creation_input_tokens"`
	CacheRead   int `json:"cache_read_input_tokens"`
	Output      int `json:"output_tokens"`
	Details     struct {
		Thinking int `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

func (u Usage) Prompt() int { return u.Input + u.CacheCreate + u.CacheRead }

// Event is the subset of the stream needed by a parser. Everything else is ignored.
type Event struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	RequestID string `json:"request_id"`
	Response  *struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Error     string          `json:"error"`
		Response  json.RawMessage `json:"response"`
	} `json:"response"`
	Event *struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Error          string          `json:"error"`
	ErrorStatus    *int            `json:"error_status"`
	Attempt        int             `json:"attempt"`
	IsError        bool            `json:"is_error"`
	APIErrorStatus *int            `json:"api_error_status"`
	Result         string          `json:"result"`
	TerminalReason string          `json:"terminal_reason"`
	StopReason     string          `json:"stop_reason"`
	Usage          Usage           `json:"usage"`
	Cost           float64         `json:"total_cost_usd"`
	DurationAPI    int             `json:"duration_api_ms"`
	CLIFirst       int             `json:"ttft_stream_ms"` // measured inside the CLI
	CLIDuration    int             `json:"duration_ms"`
	RateLimit      json.RawMessage `json:"rate_limit_info"`

	Raw []byte    `json:"-"`
	At  time.Time `json:"-"`
}

type Proc struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	mu      sync.Mutex
	Events  chan Event
	Started time.Time
	Stderr  bytes.Buffer
	exited  chan struct{}
	ExitErr error
	ExitAt  time.Time
	seq     int
}

func Start(o Options) (*Proc, error) {
	if o.Bin == "" {
		o.Bin = "claude"
	}
	tmp := ""
	if o.Dir == "" {
		d, err := os.MkdirTemp("", "prompter-llm-")
		if err != nil {
			return nil, err
		}
		o.Dir, tmp = d, d
	}
	c := exec.Command(o.Bin, o.argv()...)
	c.Dir, c.Env = o.Dir, childEnv(o.Env)
	// Own process group, and die with the parent.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	p := &Proc{cmd: c, Events: make(chan Event, 4096), exited: make(chan struct{})}
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.Stderr = &p.Stderr
	p.in, p.Started = in, time.Now()
	if err := c.Start(); err != nil {
		return nil, err
	}
	var tee io.Writer = io.Discard
	if o.Tee != "" {
		f, err := os.Create(o.Tee)
		if err != nil {
			return nil, err
		}
		tee = f
	}
	go func() {
		r := bufio.NewReaderSize(out, 1<<16)
		for {
			line, err := r.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				now := time.Now()
				tee.Write(line)
				var e Event
				if json.Unmarshal(line, &e) != nil {
					e = Event{Type: "unparseable"}
				}
				e.Raw, e.At = line, now
				p.Events <- e
			}
			if err != nil {
				break
			}
		}
		p.ExitErr = c.Wait()
		if tmp != "" {
			os.RemoveAll(tmp)
		}
		p.ExitAt = time.Now()
		close(p.exited)
		close(p.Events)
	}()
	return p, nil
}

func (p *Proc) send(v any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = p.in.Write(append(b, '\n'))
	return err
}

func (p *Proc) control(sub string) (string, error) {
	p.seq++
	id := fmt.Sprintf("ctl-%d", p.seq)
	return id, p.send(map[string]any{"type": "control_request", "request_id": id, "request": map[string]any{"subtype": sub}})
}

// Warm sends initialize and waits for its answer: no model call, no tokens.
func (p *Proc) Warm() (time.Duration, error) {
	id, err := p.control("initialize")
	if err != nil {
		return 0, err
	}
	for e := range p.Events {
		if e.Type == "control_response" && e.Response != nil && e.Response.RequestID == id {
			return e.At.Sub(p.Started), nil
		}
	}
	return 0, errors.New("process ended before initialize was answered")
}

type Reply struct {
	First, Line1, Text3, Done time.Duration // since the request was written
	Text                      string
	Res                       *Event
	Retries                   []Event
	Log                       []string // compact event log with timings
	Err                       error
}

// Ask sends one user message and reads until its result. onEvent may be nil.
func (p *Proc) Ask(text string, onEvent func(Event, *Reply)) *Reply {
	r := &Reply{}
	t0 := time.Now()
	r.Err = p.send(map[string]any{"type": "user", "session_id": "", "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": text}})
	if r.Err != nil {
		return r
	}
	last := ""
	for e := range p.Events {
		d := e.At.Sub(t0)
		name := e.Type
		if e.Subtype != "" {
			name += "/" + e.Subtype
		}
		if e.Event != nil {
			name += "/" + e.Event.Type
		}
		if name != last || e.Type == "result" {
			r.Log = append(r.Log, fmt.Sprintf("%5dms %s", d.Milliseconds(), name))
		}
		last = name
		switch {
		case e.Event != nil && e.Event.Delta.Type == "text_delta":
			if r.First == 0 {
				r.First = d
			}
			r.Text += e.Event.Delta.Text
			if r.Line1 == 0 && strings.Contains(strings.TrimLeft(r.Text, "\n"), "\n") {
				r.Line1 = d
			}
		case e.Event != nil && e.Event.Type == "content_block_stop":
			r.Text3 = d
			if r.Line1 == 0 {
				r.Line1 = d
			}
		case e.Type == "system" && e.Subtype == "api_retry":
			r.Retries = append(r.Retries, e)
		}
		if onEvent != nil {
			onEvent(e, r)
		}
		if e.Type == "result" {
			r.Done = d
			ev := e
			r.Res = &ev
			return r
		}
	}
	r.Err = fmt.Errorf("process ended: %v; stderr: %s", p.ExitErr, strings.TrimSpace(p.Stderr.String()))
	r.Done = time.Since(t0)
	return r
}

// Seed places one example exchange in the history without calling the model.
// Undocumented: `shouldQuery:false` stores the user message and is answered by
// an empty result; an assistant message on stdin is appended as it is.
func (p *Proc) Seed(user, assistant string) error {
	err := p.send(map[string]any{"type": "user", "session_id": "", "parent_tool_use_id": nil, "shouldQuery": false,
		"message": map[string]any{"role": "user", "content": user}})
	if err != nil {
		return err
	}
	for e := range p.Events {
		if e.Type == "result" {
			return p.send(map[string]any{"type": "assistant", "session_id": "", "parent_tool_use_id": nil,
				"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": assistant}}}})
		}
	}
	return errors.New("process ended while seeding")
}

// Close closes stdin (clean exit), then escalates.
func (p *Proc) Close() {
	p.in.Close()
	go func() {
		for range p.Events {
		}
	}()
	select {
	case <-p.exited:
		return
	case <-time.After(3 * time.Second):
	}
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(2 * time.Second):
		syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
}
