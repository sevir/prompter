package audio

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// child is a running PipeWire tool that cannot outlive this process.
type child struct {
	stdout *os.File
	done   chan struct{} // closed when the process has been reaped
	cmd    *exec.Cmd
	stderr tail
}

func childEnv() []string { return append(os.Environ(), "LC_ALL=C") }

func startChild(argv []string) (*child, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	c := &child{stdout: r, done: make(chan struct{}), cmd: exec.Command(argv[0], argv[1:]...)}
	c.cmd.Env = childEnv()
	c.cmd.Stdout, c.cmd.Stderr = w, &c.stderr
	c.cmd.WaitDelay = time.Second
	c.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	started := make(chan error)
	go func() {
		// Linux sends Pdeathsig when the parent thread ends, so keep this thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := c.cmd.Start()
		w.Close()
		started <- err
		if err == nil {
			c.cmd.Wait()
			close(c.done)
		}
	}()
	if err := <-started; err != nil {
		r.Close()
		return nil, err
	}
	return c, nil
}

// kill ends the process without waiting and unblocks readers of stdout.
func (c *child) kill() {
	c.cmd.Process.Kill()
	c.stdout.Close()
}

// stop ends the process politely and waits for it. Closing the pipe first releases a
// pw-record that is blocked writing, which would ignore SIGTERM.
func (c *child) stop(limit time.Duration) {
	c.stdout.Close()
	c.cmd.Process.Signal(syscall.SIGTERM)
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-c.done:
	case <-t.C:
		c.cmd.Process.Kill()
		<-c.done
	}
}

// lastError returns the last line of stderr. Use it after done is closed.
func (c *child) lastError() string {
	s := strings.TrimSpace(c.stderr.String())
	return s[strings.LastIndexByte(s, '\n')+1:]
}

// tail is a writer that keeps the last bytes.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - 4096; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
