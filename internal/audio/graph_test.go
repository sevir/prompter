package audio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func readDump(t *testing.T, name string) (batches [][]dumpObject) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for dec := json.NewDecoder(f); ; {
		var b []dumpObject
		if err := dec.Decode(&b); err == io.EOF {
			return batches
		} else if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, b)
	}
}

func TestDevicesFromRecordedDump(t *testing.T) {
	g := newGraph()
	for _, b := range readDump(t, "pw-dump.json") {
		g.apply(b)
	}
	want := []Device{
		{Microphone, "alsa_input.pci-0000_00_1f.3.analog-stereo", "Built-in Audio Analog Stereo", false},
		{Microphone, "alsa_input.usb-Example_Mic-00.mono-fallback", "Example USB Mic Mono", true},
		{System, "alsa_output.pci-0000_00_1f.3.analog-stereo", "Built-in Audio Analog Stereo", true},
		{System, "alsa_output.pci-0000_00_1f.3.hdmi-stereo", "Built-in Audio Digital Stereo (HDMI)", false},
	}
	if got := g.devices(); !reflect.DeepEqual(got, want) {
		t.Errorf("devices\n%+v\nwant\n%+v", got, want)
	}
	if got := g.feeding("example-app"); len(got) == 0 || got[0] != want[2].Name {
		t.Errorf("links of the stream: %v", got)
	}
}

// The recording has a capture from lab_mic_a, a change of default to lab_mic_b, the removal
// of lab_mic_b and the end of WirePlumber.
func TestRecordedChanges(t *testing.T) {
	g := newGraph()
	var history []string
	note := func(s string) {
		if len(history) == 0 || history[len(history)-1] != s {
			history = append(history, s)
		}
	}
	for _, b := range readDump(t, "pw-dump-monitor.json") {
		g.apply(b)
		d, _ := g.find(Microphone, "")
		s := "default " + d.Name
		for _, n := range g.feeding("prompter-test-1") {
			s += ", linked " + n
		}
		if !g.serving() {
			s = "no manager"
		}
		note(s)
	}
	want := []string{"default lab_mic_a", "default lab_mic_a, linked lab_mic_a", "default lab_mic_a",
		"default lab_mic_b", "default ", "default lab_mic_a", "no manager"}
	if !reflect.DeepEqual(history, want) {
		t.Errorf("history %q\nwant %q", history, want)
	}
}

func TestListDevices(t *testing.T) {
	checkLeaks(t)
	w := newWorld(t)
	dump := filepath.Join(w.dir, "pw-dump")
	ds, err := listDevices(context.Background(), dump)
	if err != nil || len(ds) != 4 || !ds[0].Default || ds[0].Name != "mic-a" {
		t.Errorf("devices %+v, error %v", ds, err)
	}
	w.change(func(s *worldState) { s.Down = true })
	if _, err := listDevices(context.Background(), dump); !errors.Is(err, ErrNotResponding) {
		t.Errorf("error %v", err)
	}
	if _, err := listDevices(context.Background(), "no-such-pw-dump"); !errors.Is(err, ErrMissingTool) {
		t.Errorf("error %v", err)
	}
}
