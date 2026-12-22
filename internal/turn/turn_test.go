package turn

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const ms = time.Millisecond

// run plays a script. Each step is "<ms> <event> [text]"; ticks happen every 20 ms.
func run(t *testing.T, cfg Config, steps ...string) string {
	t.Helper()
	d := New(cfg)
	var out []string
	add := func(as []Action) {
		for _, a := range as {
			out = append(out, fmt.Sprintf("%d:%s%d", a.At/ms, a.Kind, a.ID))
		}
	}
	now := time.Duration(0)
	for _, s := range steps {
		var at int
		var ev string
		if _, err := fmt.Sscanf(s, "%d %s", &at, &ev); err != nil {
			t.Fatalf("bad step %q: %v", s, err)
		}
		for ; now < time.Duration(at)*ms; now += 20 * ms {
			add(d.Tick(now))
		}
		_, text, _ := strings.Cut(s, ev)
		text = strings.TrimSpace(text)
		switch ev {
		case "speech":
			d.Speech(now, true)
		case "silence":
			d.Speech(now, false)
		case "text":
			add(d.Text(now, text))
		case "suggest":
			add(d.Suggest(now))
		case "dismiss":
			add(d.Dismiss(now))
		case "end":
		default:
			t.Fatalf("unknown event %q", ev)
		}
	}
	return strings.Join(out, " ")
}

func TestDetector(t *testing.T) {
	cfg := DefaultConfig()
	manual := cfg
	manual.ManualOnly = true
	tests := []struct {
		name  string
		cfg   Config
		steps []string
		want  string
	}{
		{"thinking pause", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "3000 end",
		}, "1360:ask1 1900:show1"},
		{"unfinished ending shows sooner", cfg, []string{
			"0 speech", "900 text we moved it because the", "1000 silence", "3000 end",
		}, "1360:ask1 1700:show1"},
		{"finished sentence waits longer", cfg, []string{
			"0 speech", "900 text That is all I have.", "1000 silence", "3000 end",
		}, "1360:ask1 2600:show1"},
		{"short pause stays invisible", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "1500 speech",
			"1700 text I think we need more", "2000 end",
		}, "1360:ask1 1700:cancel1"},
		{"late word replaces the request", cfg, []string{
			"0 speech", "900 text I think we", "1000 silence", "1500 text I think we need", "3000 end",
		}, "1360:ask1 1500:cancel1 1500:ask2 1900:show2"},
		{"late punctuation does not", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "1500 text I think we need,", "3000 end",
		}, "1360:ask1 1700:show1"},
		{"noise without words reuses the answer", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "1500 speech", "1700 silence", "4000 end",
		}, "1360:ask1 2600:show1"},
		{"visible lines go away after some words", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "2000 speech",
			"2500 text I think we need more time to", "2800 text I think we need more time to test", "3000 end",
		}, "1360:ask1 1900:show1 2800:hide1"},
		{"second pause replaces visible lines", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "2000 speech",
			"2500 text I think we need more time", "2600 silence", "4000 end",
		}, "1360:ask1 1900:show1 2960:ask2 3500:hide1 3500:show2"},
		{"too few words", cfg, []string{
			"0 speech", "900 text Okay so", "1000 silence", "3000 end",
		}, ""},
		{"silence before any speech", cfg, []string{"3000 end"}, ""},
		{"manual only", manual, []string{
			"0 speech", "900 text I think we need", "1000 silence", "3000 suggest", "4000 end",
		}, "3000:ask1 3000:show1"},
		{"manual uses the pending request", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "1500 suggest", "3000 end",
		}, "1360:ask1 1500:show1"},
		{"manual while speaking", cfg, []string{
			"0 speech", "900 text I think we need", "920 suggest", "1000 end",
		}, "920:ask1 920:show1"},
		{"manual again asks for other lines", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "2500 suggest", "4000 end",
		}, "1360:ask1 1900:show1 2500:ask2 2500:hide1 2500:show2"},
		{"dismiss holds until new text", cfg, []string{
			"0 speech", "900 text I think we need", "1000 silence", "2000 dismiss", "4000 speech",
			"4500 text I think we need more", "4600 silence", "5600 end",
		}, "1360:ask1 1900:show1 2000:hide1 4960:ask2 5500:show2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(t, tt.cfg, tt.steps...); got != tt.want {
				t.Errorf("\n got %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestEnding(t *testing.T) {
	for text, want := range map[string]End{
		"":                              Unclear,
		"I think we need":               Unclear,
		"we moved it because":           Unfinished,
		"we moved it because the.":      Unfinished,
		"First of all,":                 Unfinished,
		"So I was thinking...":          Unfinished,
		"That's all I have.":            Finished,
		"What is it for?":               Finished,
		"Great!":                        Finished,
		"we could, um":                  Unfinished,
		"The deadline is on Friday":     Unclear,
		"I would like to talk about it": Unclear,
	} {
		if got := Ending(text); got != want {
			t.Errorf("Ending(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"  Hello,  World! ":       "hello world",
		"It’s version 3.5, right": "it's version 3.5 right",
		"¿Qué tal?":               "qué tal",
		"...":                     "",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLastWords(t *testing.T) {
	if got := LastWords("a b  c d", 2); got != "c d" {
		t.Errorf("got %q", got)
	}
	if got := LastWords("a b", 5); got != "a b" {
		t.Errorf("got %q", got)
	}
}
