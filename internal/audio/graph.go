package audio

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// dumpObject is the part of a pw-dump object that we use.
type dumpObject struct {
	ID   int             `json:"id"`
	Type string          `json:"type"`
	Info json.RawMessage `json:"info"`
	// Props and Metadata are set on metadata objects.
	Props    map[string]any `json:"props"`
	Metadata []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	} `json:"metadata"`
}

type dumpInfo struct {
	Out   int            `json:"output-node-id"`
	In    int            `json:"input-node-id"`
	Props map[string]any `json:"props"`
}

type node struct{ name, label, class string }

type link struct{ out, in int }

// graph is the current state of PipeWire, built from pw-dump output.
type graph struct {
	mu    sync.Mutex
	ready bool // a full dump has arrived
	nodes map[int]node
	links map[int]link
	// metaID is the object with the defaults. WirePlumber owns it: 0 means that no session
	// manager is running, so nothing would be linked.
	metaID   int
	defaults map[Input]string
	// changed receives a value after every change. It has one reader.
	changed chan struct{}
}

func newGraph() *graph {
	g := &graph{changed: make(chan struct{}, 1)}
	g.reset()
	return g
}

func (g *graph) notify() {
	select {
	case g.changed <- struct{}{}:
	default:
	}
}

func (g *graph) reset() {
	g.mu.Lock()
	g.ready, g.metaID = false, 0
	g.nodes, g.links, g.defaults = map[int]node{}, map[int]link{}, map[Input]string{}
	g.mu.Unlock()
	g.notify()
}

// apply merges one array printed by pw-dump: everything at first, then only changes.
func (g *graph) apply(objects []dumpObject) {
	g.mu.Lock()
	for _, o := range objects {
		g.applyOne(o)
	}
	g.ready = true
	g.mu.Unlock()
	g.notify()
}

func (g *graph) applyOne(o dumpObject) {
	if o.Type == "" || string(o.Info) == "null" { // removed
		delete(g.nodes, o.ID)
		delete(g.links, o.ID)
		if o.ID == g.metaID {
			g.metaID, g.defaults = 0, map[Input]string{}
		}
		return
	}
	var info dumpInfo
	if len(o.Info) > 0 && json.Unmarshal(o.Info, &info) != nil {
		return
	}
	switch o.Type {
	case "PipeWire:Interface:Node":
		str := func(key string) string { s, _ := info.Props[key].(string); return s }
		n := node{name: str("node.name"), class: str("media.class")}
		n.label = cmp.Or(str("node.description"), str("node.nick"), n.name)
		g.nodes[o.ID] = n
	case "PipeWire:Interface:Link":
		g.links[o.ID] = link{info.Out, info.In}
	case "PipeWire:Interface:Metadata":
		if o.Props["metadata.name"] != "default" {
			return
		}
		g.metaID = o.ID
		// An update has only the changed keys, and a deleted key is not reported.
		for _, m := range o.Metadata {
			var v struct{ Name string }
			if json.Unmarshal(m.Value, &v) != nil {
				continue
			}
			switch m.Key {
			case "default.audio.source":
				g.defaults[Microphone] = v.Name
			case "default.audio.sink":
				g.defaults[System] = v.Name
			}
		}
	}
}

func (n node) input() (Input, bool) {
	switch n.class {
	case "Audio/Source", "Audio/Source/Virtual":
		return Microphone, true
	case "Audio/Sink":
		return System, true
	}
	return 0, false
}

func (g *graph) devices() []Device {
	g.mu.Lock()
	defer g.mu.Unlock()
	var ds []Device
	for _, n := range g.nodes {
		if in, ok := n.input(); ok && n.name != "" {
			ds = append(ds, Device{in, n.name, n.label, n.name == g.defaults[in]})
		}
	}
	slices.SortFunc(ds, func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.Input, b.Input), cmp.Compare(a.Label, b.Label), cmp.Compare(a.Name, b.Name))
	})
	return ds
}

// find returns the named device, or the default one if name is empty. The default source
// can be the monitor of a sink; that is not a microphone, so it is not found.
func (g *graph) find(in Input, name string) (Device, bool) {
	for _, d := range g.devices() {
		if d.Input == in && (d.Name == name || name == "" && d.Default) {
			return d, true
		}
	}
	return Device{}, false
}

// serving reports whether both PipeWire and its session manager are known to run.
func (g *graph) serving() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.ready && g.metaID != 0
}

// feeding returns the names of the nodes linked to the input of the named stream.
func (g *graph) feeding(stream string) (names []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, l := range g.links {
		if g.nodes[l.in].name == stream {
			names = append(names, g.nodes[l.out].name)
		}
	}
	return names
}

// watch keeps g current until ctx is cancelled. It restarts pw-dump if PipeWire goes away.
func (g *graph) watch(ctx context.Context, pwDump string, retry time.Duration, log *slog.Logger) {
	for ctx.Err() == nil {
		c, err := startChild([]string{pwDump, "-m"})
		if err == nil {
			stop := context.AfterFunc(ctx, c.kill)
			dec := json.NewDecoder(c.stdout)
			for {
				var objects []dumpObject
				if err = dec.Decode(&objects); err != nil {
					break
				}
				g.apply(objects)
			}
			c.kill()
			<-c.done
			stop()
			if errors.Is(err, io.EOF) {
				err = errors.New(cmp.Or(c.lastError(), "pw-dump ended"))
			}
		}
		g.reset()
		if ctx.Err() == nil {
			log.Debug("audio graph watcher stopped", "err", err)
			sleep(ctx, retry)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// ListDevices returns the microphones and outputs that exist now.
func ListDevices(ctx context.Context) ([]Device, error) {
	return listDevices(ctx, "pw-dump")
}

func listDevices(ctx context.Context, pwDump string) ([]Device, error) {
	cmd := exec.CommandContext(ctx, pwDump)
	cmd.Env = childEnv()
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", ErrMissingTool, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: pw-dump: %v: %s", ErrNotResponding, err, strings.TrimSpace(stderr.String()))
	}
	var objects []dumpObject
	if err := json.Unmarshal(out, &objects); err != nil {
		return nil, fmt.Errorf("pw-dump output: %w", err)
	}
	g := newGraph()
	g.apply(objects)
	return g.devices(), nil
}
