package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/asr/asrtest"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
	"github.com/sevir/prompter/internal/session"
)

// TestNested runs the real windows in a cosmic-comp of its own, inside Xvfb, with private
// directories and a private D-Bus: nothing shows on the user's desktop. It checks that the
// window with the keyboard keeps it while the overlay works.
//
//	PROMPTER_NESTED=1 go test -run TestNested -v ./internal/ui
func TestNested(t *testing.T) {
	if os.Getenv("PROMPTER_NESTED") == "" {
		t.Skip("set PROMPTER_NESTED=1; needs cosmic-comp, Xvfb and dbus-run-session")
	}
	n := startNested(t)
	app := n.start(t, "app")
	app.wait(t, "ready layer=true")
	victim := n.start(t, "victim")
	victim.wait(t, "focus")
	time.Sleep(time.Second) // for a late change of focus by the compositor
	victim.clear()

	app.send("start")
	app.wait(t, "overlay shown=true suggestions=0")
	app.wait(t, "overlay shown=true suggestions=3")
	n.screenshot(t, "nested-suggestions")
	app.wait(t, "overlay shown=true suggestions=0")
	app.wait(t, "overlay shown=true suggestions=3") // the second pause
	app.send("stop")
	app.wait(t, "overlay shown=false")
	app.send("start")
	app.wait(t, "overlay shown=true")
	app.send("close") // as if the compositor had closed it
	app.wait(t, "overlay shown=false")
	app.wait(t, "overlay shown=true")
	app.send("preview")
	time.Sleep(time.Second)
	if got := victim.text(); strings.Contains(got, "blur") {
		t.Fatalf("the overlay took the keyboard: %s", got)
	}

	// The control: shown as MyGo does it, it takes the keyboard. Without this, the test
	// could pass because the victim does not notice.
	app.send("steal")
	victim.wait(t, "blur")

	app.send("quit")
	if err := app.end(); err != nil {
		t.Errorf("the application ended with %v", err)
	}
}

var socket = regexp.MustCompile(`^wayland-\d+$`)

// nested is the private desktop.
type nested struct {
	dir, x string
	env    []string
}

func startNested(t *testing.T) *nested {
	n := &nested{dir: t.TempDir()}
	keep := []string{"PATH", "LANG", "LD_LIBRARY_PATH", "XDG_DATA_DIRS"}
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok {
			n.env = append(n.env, k+"="+v)
		}
	}
	for k, d := range map[string]string{"HOME": "home", "XDG_RUNTIME_DIR": "run", "XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_DATA_HOME": "data"} {
		d = filepath.Join(n.dir, d)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		n.env = append(n.env, k+"="+d)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	x := exec.Command("Xvfb", "-displayfd", "3", "-screen", "0", "1600x900x24", "-nolisten", "tcp")
	x.ExtraFiles = []*os.File{w}
	n.group(t, x)
	w.Close()
	number, err := bufio.NewReader(r).ReadString('\n')
	r.Close()
	if err != nil {
		t.Fatal("Xvfb: ", err)
	}
	n.x = ":" + strings.TrimSpace(number)

	comp := exec.Command("dbus-run-session", "--", "cosmic-comp", "--no-xwayland")
	comp.Env = []string{"DISPLAY=" + n.x, "COSMIC_BACKEND=winit"}
	log, err := os.Create(filepath.Join(n.dir, "compositor.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	comp.Stdout, comp.Stderr = log, log
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("compositor: %s", b[max(0, len(b)-3000):])
		}
	})
	n.group(t, comp)
	for range 100 {
		found, _ := filepath.Glob(filepath.Join(n.dir, "run", "wayland-*"))
		for _, f := range found {
			if socket.MatchString(filepath.Base(f)) {
				time.Sleep(1500 * time.Millisecond) // its output comes a little later
				n.env = append(n.env, "WAYLAND_DISPLAY="+filepath.Base(f), "GDK_BACKEND=wayland", "XDG_CURRENT_DESKTOP=COSMIC", "XDG_SESSION_TYPE=wayland")
				return n
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("cosmic-comp did not start")
	return nil
}

// group starts a command in a process group of its own, and ends the whole group with the
// test: dbus-run-session leaves its daemon behind otherwise.
func (n *nested) group(t *testing.T, c *exec.Cmd) {
	t.Helper()
	c.Env = append(append([]string{}, n.env...), c.Env...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
		time.Sleep(200 * time.Millisecond)
		syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		c.Wait()
	})
}

func (n *nested) screenshot(t *testing.T, name string) {
	dir := os.Getenv("PROMPTER_UI_SHOTS")
	if dir == "" {
		return
	}
	time.Sleep(400 * time.Millisecond)
	c := exec.Command("import", "-display", n.x, "-window", "root", filepath.Join(dir, name+".png"))
	if out, err := c.CombinedOutput(); err != nil {
		t.Logf("no screenshot: %v %s", err, out)
	}
}

// process is a child of the test: this binary in another role.
type process struct {
	cmd *exec.Cmd
	in  io.Writer

	mu    sync.Mutex
	lines []string
	next  int
	done  chan struct{}
}

func (n *nested) start(t *testing.T, role string) *process {
	t.Helper()
	p := &process{cmd: exec.Command(os.Args[0]), done: make(chan struct{})}
	p.cmd.Env = []string{"PROMPTER_UI_CHILD=" + role}
	in, err := p.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.in = in
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p.cmd.Stdout, p.cmd.Stderr = w, w
	n.group(t, p.cmd)
	w.Close()
	go func() {
		defer close(p.done)
		defer r.Close()
		for s := bufio.NewScanner(r); s.Scan(); {
			t.Logf("%s: %s", role, s.Text())
			p.mu.Lock()
			p.lines = append(p.lines, s.Text())
			p.mu.Unlock()
		}
	}()
	t.Cleanup(func() { // before the group ends, as cleanups run backwards
		in.Close()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			<-p.done
		}
	})
	return p
}

func (p *process) send(s string) { fmt.Fprintln(p.in, s) }

// wait reads until a line that contains s.
func (p *process) wait(t *testing.T, s string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		p.mu.Lock()
		for p.next < len(p.lines) {
			p.next++
			if strings.Contains(p.lines[p.next-1], s) {
				p.mu.Unlock()
				return
			}
		}
		p.mu.Unlock()
	}
	t.Fatalf("no %q in %q", s, p.text())
}

func (p *process) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lines, p.next = nil, 0
}

func (p *process) text() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.lines, "\n")
}

func (p *process) end() error {
	select {
	case <-p.done:
		return p.cmd.Wait()
	case <-time.After(10 * time.Second):
		return errors.New("a timeout")
	}
}

// child is the main function of the children of TestNested.
func child(role string) {
	input := make(chan string)
	go func() {
		defer close(input)
		for s := bufio.NewScanner(os.Stdin); s.Scan(); {
			input <- s.Text()
		}
	}()
	var err error
	if role == "victim" {
		err = childVictim(input)
	} else {
		err = childApp(input)
	}
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

// childVictim is a window that says when it gets and loses the keyboard.
func childVictim(input <-chan string) error {
	mygo.App.SetName("victim")
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Victim", Width: 900, Height: 600, Content: ui.View(func(c *ui.Context) {
			ui.Column(c).Fill().Center().Children(func() { ui.Text(c, "The window of the meeting") })
		})})
		w.OnFocus(func() { fmt.Println("focus") })
		w.OnBlur(func() { fmt.Println("blur") })
		if w.IsFocused() {
			fmt.Println("focus")
		}
	})
	go func() {
		for range input {
		}
		mygo.App.Quit()
	}()
	return mygo.App.Run()
}

func childApp(input <-chan string) error {
	words := append(asrtest.Say(500*time.Millisecond, "I like the plan but I think we need"), asrtest.Say(6*time.Second, "or maybe we could also have")...)
	idea := llmtest.Reply{Lines: []string{"more time to test it", "a second opinion", "something smaller"}, Delay: 50 * time.Millisecond}
	ctrl := session.New(ready(), session.Deps{
		Recognizer: func(context.Context, config.Mode) (asr.Recognizer, error) { return &asrtest.Recognizer{Words: words}, nil },
		Source:     func(audio.Input, string) audio.Source { return &asrtest.Source{Length: time.Hour} },
		Backend:    func(config.ClaudeConfig) llm.Backend { return llmtest.New(idea, idea, idea, idea) },
	})
	defer ctrl.Close()
	commands := make(chan string)
	o := Options{
		Controller: ctrl, Config: ready(), Commands: commands, Model: &fakeModel{installed: true},
		SaveConfig: func(config.Config) error { return nil },
		Devices:    func(context.Context) ([]audio.Device, error) { return nil, nil },
		Checks:     func(context.Context) []Check { return nil },
		Log:        slog.New(slog.NewTextHandler(os.Stdout, nil)),
	}
	return runWith(o, func(w *windows) {
		fmt.Printf("ready layer=%v displays=%d\n", w.overLayer, len(w.displays))
		stop := make(chan struct{})
		go childReport(w, stop)
		go func() {
			defer close(stop)
			for s := range input {
				switch s {
				case "start":
					ctrl.Start()
				case "stop":
					ctrl.Stop()
				case "quit":
					commands <- CommandQuit
				case "close":
					w.sync(func() { w.over.Destroy() })
				case "preview":
					w.sync(func() {
						w.a.editOverlay(func(o *config.OverlayConfig) { o.Position, o.TextSize, o.Width = "bottom", 30, 900 })
					})
				case "steal":
					w.sync(func() { w.over.Hide(); w.over.ShowInactive() })
				}
			}
			mygo.App.Quit()
		}()
	})
}

// childReport prints the state of the overlay when it changes.
func childReport(w *windows, stop <-chan struct{}) {
	last := ""
	for {
		select {
		case <-stop:
			return
		case <-time.After(10 * time.Millisecond):
		}
		now := last
		w.sync(func() {
			shown := w.over != nil && w.overShown && w.over.IsVisible()
			n := 0
			if w.view.content.Suggesting {
				n = len(w.view.content.Lines)
			}
			now = fmt.Sprintf("overlay shown=%v suggestions=%d", shown, n)
		})
		if now != last {
			fmt.Println(now)
			last = now
		}
	}
}
