package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary also plays the PipeWire tools: a symbolic link named pw-record, pw-dump
// or stdbuf in a world directory runs the matching fake.
func TestMain(m *testing.M) {
	dir := filepath.Dir(os.Args[0])
	switch filepath.Base(os.Args[0]) {
	case "stdbuf":
		fmt.Fprintln(os.Stderr, syscall.Exec(os.Args[2], os.Args[2:], os.Environ()))
		os.Exit(127)
	case "pw-record":
		fakeRecord(dir)
	case "pw-dump":
		fakeDump(dir)
	case "app": // a parent for the tools, to be killed
		for range sourceIn(dir, Microphone, "mic-a").Start(context.Background()) {
		}
	}
	os.Exit(m.Run())
}

// worldState is the simulated PipeWire server, stored in world.json.
type worldState struct {
	Sources, Sinks             []string
	DefaultSource, DefaultSink string
	NoManager, Down            bool
	// Mode changes how pw-record behaves: stall, stubborn, crash, no-link or link:NAME.
	Mode string
}

func (s worldState) has(name string) bool {
	return !s.Down && (slices.Contains(s.Sources, name) || slices.Contains(s.Sinks, name))
}

// level is the constant sample value that a device produces.
func level(device string) int16 { return int16(100 + len(device)) }

func readWorld(dir string) (s worldState) {
	b, err := os.ReadFile(filepath.Join(dir, "world.json"))
	if err != nil {
		os.Exit(0) // the test is over
	}
	json.Unmarshal(b, &s)
	return s
}

func writeFile(path string, b []byte) {
	os.WriteFile(path+".tmp", b, 0o600)
	os.Rename(path+".tmp", path)
}

func fakeRecord(dir string) {
	arg := func(name string) string { return os.Args[slices.Index(os.Args, name)+1] }
	target := arg("--target")
	_, stream, _ := strings.Cut(arg("-P"), "node.name=")
	stream, _, _ = strings.Cut(stream, " ")
	writeFile(filepath.Join(dir, "args"), []byte(os.Getenv("LC_ALL")+" "+strings.Join(os.Args[1:], " ")))

	fail := func(msg string) {
		fmt.Fprintf(os.Stderr, "stream node 68 error: %s\nstream node 4294967295 unconnected\n", msg)
		os.Exit(1)
	}
	w := readWorld(dir)
	if !w.has(target) {
		fail("defined target not found")
	}
	from := target
	switch mode, name, _ := strings.Cut(w.Mode, ":"); mode {
	case "crash":
		fail("something else")
	case "stubborn":
		signal.Ignore(syscall.SIGTERM, syscall.SIGPIPE)
	case "no-link":
		from = ""
	case "link":
		from = name
	}
	b, _ := json.Marshal([]string{stream, from})
	writeFile(filepath.Join(dir, fmt.Sprintf("stream-%d", os.Getpid())), b)

	chunk := make([]byte, 320)
	for i := range chunk {
		chunk[i] = byte(level(from) >> (8 * (i % 2)))
	}
	for range time.Tick(10 * time.Millisecond) {
		w := readWorld(dir)
		if !w.has(target) {
			fail("defined target not found")
		}
		if w.Mode == "crash" {
			fail("something else")
		}
		if w.Mode != "stall" && !w.NoManager {
			// Odd sizes: reads need not be aligned to samples.
			os.Stdout.Write(chunk[:101])
			os.Stdout.Write(chunk[101:])
		}
	}
}

func fakeDump(dir string) {
	if readWorld(dir).Down {
		fmt.Fprintln(os.Stderr, "can't connect: Host is down")
		os.Exit(255)
	}
	seen := map[int]string{}
	for {
		w := readWorld(dir)
		if w.Down {
			os.Exit(1)
		}
		now := worldObjects(dir, w)
		var changes []json.RawMessage
		for id := range seen {
			if _, ok := now[id]; !ok {
				changes = append(changes, json.RawMessage(fmt.Sprintf(`{"id":%d,"info":null}`, id)))
			}
		}
		for id, o := range now {
			if seen[id] != o {
				changes = append(changes, json.RawMessage(o))
			}
		}
		if len(changes) > 0 {
			json.NewEncoder(os.Stdout).Encode(changes)
		}
		if !slices.Contains(os.Args, "-m") {
			os.Exit(0)
		}
		seen = now
		time.Sleep(5 * time.Millisecond)
	}
}

// worldObjects returns the pw-dump objects by id.
func worldObjects(dir string, w worldState) map[int]string {
	objects, ids := map[int]string{}, map[string]int{}
	add := func(name, class string) {
		id := 100
		for _, c := range name {
			id = id*31%100000 + int(c)
		}
		ids[name] = id
		objects[id] = fmt.Sprintf(`{"id":%d,"type":"PipeWire:Interface:Node","info":{"props":{"node.name":%q,"node.description":"Label of %s","media.class":%q}}}`, id, name, name, class)
	}
	for _, n := range w.Sources {
		add(n, "Audio/Source")
	}
	for _, n := range w.Sinks {
		add(n, "Audio/Sink")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "stream-*"))
	for _, f := range files {
		var pid int
		fmt.Sscanf(filepath.Base(f), "stream-%d", &pid)
		b, err := os.ReadFile(f)
		if err != nil || syscall.Kill(pid, 0) != nil {
			continue
		}
		var s [2]string
		json.Unmarshal(b, &s)
		add(s[0], "Stream/Input/Audio")
		if from, ok := ids[s[1]]; ok {
			objects[pid+200000] = fmt.Sprintf(`{"id":%d,"type":"PipeWire:Interface:Link","info":{"output-node-id":%d,"input-node-id":%d}}`, pid+200000, from, ids[s[0]])
		}
	}
	if !w.NoManager {
		objects[1] = fmt.Sprintf(`{"id":1,"type":"PipeWire:Interface:Metadata","props":{"metadata.name":"default"},"metadata":[{"key":"default.audio.source","value":{"name":%q}},{"key":"default.audio.sink","value":{"name":%q}}]}`, w.DefaultSource, w.DefaultSink)
	}
	return objects
}

type world struct {
	t   *testing.T
	dir string
	worldState
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, dir: t.TempDir(), worldState: worldState{
		Sources: []string{"mic-a", "mic-bb"}, Sinks: []string{"sink-aaa", "sink-bbbb"},
		DefaultSource: "mic-a", DefaultSink: "sink-aaa",
	}}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"pw-record", "pw-dump", "stdbuf", "app"} {
		if err := os.Symlink(exe, filepath.Join(w.dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	w.save()
	return w
}

func (w *world) save() {
	b, _ := json.Marshal(w.worldState)
	writeFile(filepath.Join(w.dir, "world.json"), b)
}

func (w *world) change(f func(*worldState)) {
	f(&w.worldState)
	w.save()
}

func (w *world) source(in Input, device string) *pipeWire { return sourceIn(w.dir, in, device) }

func sourceIn(dir string, in Input, device string) *pipeWire {
	p := NewPipeWire(Options{Input: in, Device: device,
		PWRecord: filepath.Join(dir, "pw-record"),
		PWDump:   filepath.Join(dir, "pw-dump"),
		Stdbuf:   filepath.Join(dir, "stdbuf"),
	}).(*pipeWire)
	p.timing = timing{
		start: 3 * time.Second, stall: 400 * time.Millisecond, stop: 200 * time.Millisecond,
		healthy: 10 * time.Second, watch: 50 * time.Millisecond, queue: 2 * time.Second,
		backoff: []time.Duration{50 * time.Millisecond, 100 * time.Millisecond},
	}
	return p
}

// checkLeaks fails the test if goroutines or child processes are left at its end.
func checkLeaks(t *testing.T) {
	t.Helper()
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if runtime.NumGoroutine() <= before && len(children()) == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		buf := make([]byte, 1<<16)
		t.Errorf("leak: %d goroutines (had %d), children %v\n%s", runtime.NumGoroutine(), before, children(), buf[:runtime.Stack(buf, true)])
	})
}

func children() []string { return childrenOf(os.Getpid()) }

func childrenOf(pid int) (pids []string) {
	files, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		pids = append(pids, strings.Fields(string(b))...)
	}
	return pids
}
