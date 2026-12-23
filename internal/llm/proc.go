package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	initTimeout  = 15 * time.Second
	localTimeout = 5 * time.Second // for /clear and seeds, which take about 10 ms
	writeTimeout = 2 * time.Second
	exitGrace    = 500 * time.Millisecond
)

// An allowlist, because a parent Claude session exports many variables that change the
// child, and an ANTHROPIC_API_KEY would replace the subscription login.
var inheritedEnv = []string{
	"HOME", "PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR",
	"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "DBUS_SESSION_BUS_ADDRESS",
	"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "all_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
}

func childEnv(configDir string) []string {
	env := []string{
		"CLAUDE_CODE_DISABLE_ATTACHMENTS=1", // without it, "@/path" in a message reads the file
		"CLAUDE_CODE_DISABLE_CLAUDE_MDS=1",
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
		// Text that the CLI adds to each conversation. The email of the account stays: there
		// is no variable for it.
		"CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO=1",
		"CLAUDE_CODE_DISABLE_CURRENT_DATE=1",
		"CLAUDE_CODE_DISABLE_ULTRATHINK=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_MAX_RETRIES=1",
		"DISABLE_AUTOUPDATER=1",
	}
	for _, k := range inheritedEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	if configDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+configDir)
	}
	return env
}

// findClaude resolves the executable to an absolute path. Desktop launchers often lack
// ~/.local/bin in PATH, which is where the CLI installs itself.
func findClaude(path string) (string, error) {
	name := path
	if name == "" {
		name = "claude"
	}
	found, err := exec.LookPath(name)
	if err != nil && path == "" {
		if home, herr := os.UserHomeDir(); herr == nil {
			if p, lerr := exec.LookPath(filepath.Join(home, ".local/bin/claude")); lerr == nil {
				found, err = p, nil
			}
		}
	}
	if err != nil {
		return "", &Error{Kind: Missing, Detail: err.Error()}
	}
	return filepath.Abs(found)
}

// Version returns what "claude --version" prints, for diagnostics.
func Version(ctx context.Context, path string) (string, error) {
	bin, err := findClaude(path)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = childEnv("")
	cmd.WaitDelay = exitGrace
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", &Error{Kind: Incompatible, Detail: "--version: " + err.Error()}
	}
	return strings.TrimSpace(string(out)), nil
}

// SignedIn reports whether the CLI has a login. The answer of the CLI contains account
// data, which is discarded.
func SignedIn(ctx context.Context, path, configDir string) (bool, error) {
	bin, err := findClaude(path)
	if err != nil {
		return false, err
	}
	cmd := exec.CommandContext(ctx, bin, "auth", "status", "--json")
	cmd.Env = childEnv(configDir)
	cmd.WaitDelay = exitGrace
	out, err := cmd.Output() // it fails when there is no login, with the same JSON
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var status struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(out, &status) != nil || status.LoggedIn == nil {
		return false, &Error{Kind: Incompatible, Detail: "auth status gave no answer"}
	}
	return *status.LoggedIn, nil
}

func arguments(o Options, system string) []string {
	return []string{
		"-p", "--model", o.Model, "--effort", o.Effort,
		"--input-format", "stream-json", "--output-format", "stream-json",
		"--include-partial-messages", "--verbose",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "",
		"--settings", `{"crossSessionInbound":"refuse"}`,
		"--no-session-persistence", "--system-prompt", system,
	}
}

// proc is one claude child. Its methods are for one goroutine at a time.
type proc struct {
	cmd    *exec.Cmd
	stdin  *os.File
	events chan event    // closed after the process has ended
	quit   chan struct{} // closed when nobody reads events any more
	stderr headBuffer
	seq    int

	// Valid once events is closed.
	exitErr  error
	sawEvent bool
}

func startProc(o Options, system string) (*proc, error) {
	bin, err := findClaude(o.Path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, &Error{Kind: Misconfigured, Detail: err.Error()}
	}
	p := &proc{cmd: exec.Command(bin, arguments(o, system)...), events: make(chan event), quit: make(chan struct{})}
	p.cmd.Dir, p.cmd.Env, p.cmd.Stderr = o.Dir, childEnv(o.ConfigDir), &p.stderr
	p.cmd.WaitDelay = exitGrace
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	started := make(chan error)
	go p.run(started)
	if err := <-started; err != nil {
		return nil, &Error{Kind: Missing, Detail: err.Error()}
	}
	return p, nil
}

// run starts the process, reads its output and reaps it, all on one locked thread: the
// kernel sends Pdeathsig when the thread that started the child ends, not the program.
func (p *proc) run(started chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	in, err := p.cmd.StdinPipe()
	if err != nil {
		started <- err
		return
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		started <- err
		return
	}
	if err := p.cmd.Start(); err != nil {
		started <- err
		return
	}
	p.stdin = in.(*os.File)
	started <- nil

	r := bufio.NewReaderSize(out, 1<<16)
	for {
		line, err := r.ReadBytes('\n')
		var e event
		json.Unmarshal(line, &e) // a field of another type must not hide the event
		if e.Type != "" {
			p.sawEvent = true
			e.at = time.Now()
			select {
			case p.events <- e:
			case <-p.quit:
			}
		}
		if err != nil {
			break
		}
	}
	p.exitErr = p.cmd.Wait()
	close(p.events)
}

func (p *proc) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.stdin.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *proc) control(subtype string) (id string, err error) {
	p.seq++
	id = fmt.Sprintf("ctl-%d", p.seq)
	return id, p.send(map[string]any{"type": "control_request", "request_id": id,
		"request": map[string]any{"subtype": subtype}})
}

// initialize waits until the process is ready to answer. It makes no model call.
func (p *proc) initialize(ctx context.Context) error {
	id, err := p.control("initialize")
	timeout := time.After(initTimeout)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout:
			return &Error{Kind: Slow, Detail: "no answer to initialize"}
		case e, ok := <-p.events:
			// A failed write also ends here: the exit explains it better.
			if !ok {
				return p.exitError()
			}
			if e.Type == "control_response" && e.Response.RequestID == id {
				if e.Response.Subtype != "success" {
					return &Error{Kind: Incompatible, Detail: "initialize was refused"}
				}
				return err
			}
		}
	}
}

// errRefused means that the CLI did not handle /clear or a seed as expected. The state of
// the conversation is then unknown.
var errRefused = errors.New("not accepted by this CLI")

// errStalled means that the CLI said nothing in time.
var errStalled = errors.New("no answer to a local command")

const maxStalled = 3

// local sends a message that must be handled without the model and waits for its result.
func (p *proc) local(ctx context.Context, msg any, wantReset bool) error {
	if err := p.send(msg); err != nil {
		return p.crash(err)
	}
	timeout := time.After(localTimeout)
	reset := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout:
			return errStalled
		case e, ok := <-p.events:
			switch {
			case !ok:
				return p.exitError()
			case e.callsModel() && !wantReset:
				return errRefused
			case e.Type == "conversation_reset":
				reset = true
			case e.Type == "result":
				if e.IsError || wantReset && !reset {
					return errRefused
				}
				return nil
			}
		}
	}
}

func (p *proc) clear(ctx context.Context) error { return p.local(ctx, userMessage("/clear"), true) }

func (p *proc) seed(ctx context.Context, seeds []Exchange) error {
	for _, x := range seeds {
		user, assistant := seedMessages(x)
		// Sending both at once puts them in the wrong order in the history.
		if err := p.local(ctx, user, false); err != nil {
			return err
		}
		if err := p.send(assistant); err != nil {
			return p.crash(err)
		}
	}
	return nil
}

func (p *proc) crash(err error) *Error { return &Error{Kind: Crashed, Detail: err.Error()} }

// exitError explains the end of the process. Call it after events is closed.
func (p *proc) exitError() *Error {
	msg := strings.TrimSpace(string(p.stderr))
	var exit *exec.ExitError
	if !p.sawEvent && msg != "" && errors.As(p.exitErr, &exit) && exit.Exited() {
		first, _, _ := strings.Cut(msg, "\n")
		return &Error{Kind: Incompatible, Detail: first}
	}
	if p.exitErr == nil {
		return &Error{Kind: Crashed, Detail: "exit status 0"}
	}
	return p.crash(p.exitErr)
}

func (p *proc) signal(sig syscall.Signal) { syscall.Kill(-p.cmd.Process.Pid, sig) }

// stop ends the process and its group and waits for it. With force it does not ask first.
func (p *proc) stop(force bool) {
	close(p.quit)
	if force {
		p.signal(syscall.SIGKILL)
	}
	p.stdin.Close()
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if p.ended(exitGrace) {
			return
		}
		p.signal(sig)
	}
	for range p.events {
	}
}

func (p *proc) ended(wait time.Duration) bool {
	timeout := time.After(wait)
	for {
		select {
		case _, ok := <-p.events:
			if !ok {
				return true
			}
		case <-timeout:
			return false
		}
	}
}

// headBuffer keeps the start of what is written to it.
type headBuffer []byte

func (b *headBuffer) Write(p []byte) (int, error) {
	*b = append(*b, p[:min(len(p), 2048-len(*b))]...)
	return len(p), nil
}
