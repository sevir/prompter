package ui

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/asr/asrtest"
	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
	"github.com/sevir/prompter/internal/session"
)

func TestMain(m *testing.M) {
	if role := os.Getenv("PROMPTER_UI_CHILD"); role != "" {
		child(role) // see TestNested
		return
	}
	os.Setenv("LANG", "en_US.UTF-8")
	os.Unsetenv("LC_ALL")
	os.Unsetenv("LANGUAGE")
	// The toolkit draws on several cores with helpers shared by the whole process, which
	// cannot work for a test in a bubble with its own clock. With one core it has none.
	runtime.GOMAXPROCS(1)
	os.Exit(m.Run())
}

// fakeHost has two views in memory in place of windows. Its lock is the UI thread.
type fakeHost struct {
	a        *app
	ui       sync.Mutex
	mu       sync.Mutex
	queue    []func()
	view     overlayView
	visible  bool
	displays []rect
	noLayer  bool
	renders  int
	shown    int
	hidden   int
	quitted  int
	file     string
	fileErr  error
	at       rect
}

// run runs f on the UI thread, with what was posted.
func (h *fakeHost) run(f func()) {
	h.ui.Lock()
	defer h.ui.Unlock()
	f()
	for {
		h.mu.Lock()
		if len(h.queue) == 0 {
			h.mu.Unlock()
			return
		}
		next := h.queue[0]
		h.queue = h.queue[1:]
		h.mu.Unlock()
		next()
	}
}

func (h *fakeHost) post(f func()) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.mu.Unlock()
	go h.run(func() {})
}

func (h *fakeHost) sync(f func())                     { h.run(f) }
func (h *fakeHost) layerShell() (bool, bool)          { return !h.noLayer, true }
func (h *fakeHost) show()                             { h.shown++ }
func (h *fakeHost) hide()                             { h.hidden++ }
func (h *fakeHost) quit()                             { h.quitted++ }
func (h *fakeHost) saveDialog(string) (string, error) { return h.file, h.fileErr }
func (h *fakeHost) overlayPlace() (int, int, bool) {
	return h.at.X, h.at.Y, len(h.displays) > 0
}

func (h *fakeHost) render() {
	if h.a == nil {
		return
	}
	h.renders++
	h.view.content, h.visible = h.a.overlay(h.displays)
	if at, ok := place(h.a.cfg.Overlay, h.displays, overlayHeight(h.a.cfg.Overlay, h.a.cfg.Mode)); ok && !h.a.moving {
		h.at = at
	}
}

type fakeModel struct {
	mu        sync.Mutex
	installed bool
	errs      []error // of the next downloads
	step      time.Duration
}

func (m *fakeModel) Installed() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.installed }
func (m *fakeModel) Size() int64     { return 640e6 }
func (m *fakeModel) Download(ctx context.Context, progress func(done, total int64)) error {
	for i := range int64(10) {
		progress(i*64e6, 640e6)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.step):
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.errs) > 0 {
		err := m.errs[0]
		m.errs = m.errs[1:]
		return err
	}
	m.installed = true
	return nil
}

type rig struct {
	t       *testing.T
	a       *app
	host    *fakeHost
	ctrl    *session.Controller
	backend *llmtest.Backend
	source  *asrtest.Source
	model   *fakeModel
	checks  []Check
	devices []audio.Device
	command chan string

	mu      sync.Mutex
	saved   []config.Config
	saveErr error

	main, over *ui.Tester
}

type setup struct {
	cfg           config.Config
	words         []asrtest.Word
	replies       []llmtest.Reply
	width, height int
	dark          bool
	noModel       bool
	sourceErr     error
}

func ready() config.Config {
	c := config.Default()
	c.PrivacyAccepted, c.UILanguage = true, "en"
	return c
}

// with runs a test with a real controller over fakes, in a bubble with its own clock.
func with(t *testing.T, s setup, f func(*rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		if s.width == 0 {
			s.width, s.height = 980, 680
		}
		r := &rig{
			t: t, backend: llmtest.New(s.replies...), source: &asrtest.Source{Length: time.Hour, Err: s.sourceErr},
			model: &fakeModel{installed: !s.noModel, step: 100 * time.Millisecond}, command: make(chan string),
			checks: []Check{{ID: CheckClaude, OK: true}, {ID: CheckLogin, OK: true}, {ID: CheckAudio, OK: true}, {ID: CheckTray, OK: true, Optional: true}},
			devices: []audio.Device{
				{Input: audio.Microphone, Name: "alsa_input.usb", Label: "Blue Yeti", Default: true},
				{Input: audio.Microphone, Name: "alsa_input.pci", Label: "Built-in Microphone"},
				{Input: audio.System, Name: "alsa_output.pci", Label: "Speakers", Default: true},
			},
		}
		r.ctrl = session.New(s.cfg, session.Deps{
			Recognizer: func(context.Context, config.Mode) (asr.Recognizer, error) {
				return &asrtest.Recognizer{Words: s.words}, nil
			},
			Source:  func(audio.Input, string) audio.Source { return r.source },
			Backend: func(config.ClaudeConfig) llm.Backend { return r.backend },
		})
		h := &fakeHost{displays: []rect{{0, 0, 1920, 1080}}}
		r.host = h
		r.a = newApp(Options{
			Controller: r.ctrl, Config: s.cfg, Model: r.model, Commands: r.command, Version: "1.0",
			SaveConfig: func(c config.Config) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				if r.saveErr != nil {
					return r.saveErr
				}
				r.saved = append(r.saved, c)
				return nil
			},
			Devices: func(context.Context) ([]audio.Device, error) { return r.devices, nil },
			Checks:  func(context.Context) []Check { return slices.Clone(r.checks) },
		}, h)
		h.a = r.a
		h.view.done = func() { r.a.stopMoving(true) }
		h.run(func() {
			h.render()
			o := ui.TesterOptions{Dark: s.dark}
			r.main = ui.NewTesterWith(r.a.build, s.width, s.height, o)
			r.over = ui.NewTesterWith(h.view.build, h.at.W, h.at.H, o)
		})
		r.a.start()
		r.pass(time.Millisecond)
		f(r)
		r.a.close()
		r.ctrl.Close()
		if n := r.backend.OpenSessions(); n != 0 {
			t.Errorf("%d Claude sessions left", n)
		}
	})
}

// pass lets time go by and draws both windows.
func (r *rig) pass(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
	r.host.run(func() {
		r.over.SetSize(r.host.at.W, r.host.at.H)
		r.main.Frame()
		r.over.Frame()
		r.main.Advance(300 * time.Millisecond)
		r.over.Advance(300 * time.Millisecond)
	})
}

func (r *rig) click(label string) {
	r.t.Helper()
	var err error
	r.host.run(func() { err = r.main.Click(label) })
	if err != nil {
		r.t.Fatalf("click %q: %v\n%q", label, err, r.main.Texts())
	}
	r.pass(50 * time.Millisecond)
}

// until waits for a text, and gone for its end.
func (r *rig) until(tt *ui.Tester, text string) { r.t.Helper(); r.wait(tt, text, true) }
func (r *rig) gone(tt *ui.Tester, text string)  { r.t.Helper(); r.wait(tt, text, false) }

func (r *rig) wait(tt *ui.Tester, text string, there bool) {
	r.t.Helper()
	for range 300 {
		if contains(tt, text) == there {
			return
		}
		r.pass(100 * time.Millisecond)
	}
	r.t.Fatalf("waited for %q to be there: %v; texts %q", text, there, tt.Texts())
}

func (r *rig) want(tt *ui.Tester, texts ...string) {
	r.t.Helper()
	for _, s := range texts {
		if !contains(tt, s) {
			r.t.Errorf("no text %q in %q", s, tt.Texts())
		}
	}
}

func (r *rig) wantNot(tt *ui.Tester, texts ...string) {
	r.t.Helper()
	for _, s := range texts {
		if contains(tt, s) {
			r.t.Errorf("unexpected text %q", s)
		}
	}
}

func contains(tt *ui.Tester, s string) bool {
	return slices.ContainsFunc(tt.Texts(), func(x string) bool { return strings.Contains(x, s) })
}

func (r *rig) last() config.Config {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.saved) == 0 {
		r.t.Fatal("nothing was saved")
	}
	return r.saved[len(r.saved)-1]
}

// shot writes an image when PROMPTER_UI_SHOTS names a directory. Overlays are drawn on a
// background like that of a call.
func shot(t *testing.T, name string, tt *ui.Tester) {
	dir := os.Getenv("PROMPTER_UI_SHOTS")
	if dir == "" {
		return
	}
	tt.SetScale(1.5)
	img := image.Image(tt.Image())
	if strings.HasPrefix(name, "overlay") {
		img = onScene(tt.Image())
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	tt.SetScale(1)
}

func onScene(top *image.RGBA) image.Image {
	const m = 40
	b := top.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()+2*m, b.Dy()+2*m))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			i := out.PixOffset(x, y)
			v := 90 + 70*x/out.Rect.Dx() + 60*((x/90+y/70)%2)
			p := [3]int{v, v * 9 / 10, v * 8 / 10}
			for ch := range 3 {
				out.Pix[i+ch] = uint8(p[ch])
			}
			out.Pix[i+3] = 255
			if q := image.Pt(x-m, y-m); q.In(b) {
				j := top.PixOffset(q.X, q.Y)
				for ch := range 3 {
					out.Pix[i+ch] = uint8(int(top.Pix[j+ch]) + int(out.Pix[i+ch])*(255-int(top.Pix[j+3]))/255)
				}
			}
		}
	}
	return out
}

var errTest = errors.New("something went wrong")

// see reads something on the UI thread.
func see[T any](r *rig, f func() T) (v T) {
	r.host.run(func() { v = f() })
	return v
}

func (r *rig) visible() bool   { return see(r, func() bool { return r.host.visible }) }
func (r *rig) listening() bool { return see(r, r.a.listening) }
