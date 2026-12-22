package translate

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sevir/prompter/internal/turn"
)

const ms = time.Millisecond

func texts(segs []Segment) []string {
	var out []string
	for _, s := range segs {
		out = append(out, s.Text)
	}
	return out
}

func wantTexts(t *testing.T, got []Segment, want ...string) {
	t.Helper()
	if !slices.Equal(texts(got), want) {
		t.Fatalf("got %q, want %q", texts(got), want)
	}
}

func TestSentenceEnds(t *testing.T) {
	for _, c := range []struct {
		in, open string
		want     []string
	}{
		{"We are done.", "We are done.", nil}, // not confirmed yet
		{"We are done. Now", "Now", []string{"We are done."}},
		{"Really? Yes! Go", "Go", []string{"Really?", "Yes!"}},
		{"It is 3.5 percent more", "It is 3.5 percent more", nil},
		{"I met Dr. Lee in the U.S. Senate", "I met Dr. Lee in the U.S. Senate", nil},
		{"Wir treffen uns am 12. Mai in Bonn", "Wir treffen uns am 12. Mai in Bonn", nil},
		{"It was in 2024. We", "We", []string{"It was in 2024."}},
		{"The cost will. be around ten", "The cost will. be around ten", nil},
		{"all small. letters here", "letters here", []string{"all small."}},
		{"He said \"stop.\" Then", "Then", []string{"He said \"stop.\""}},
		{"¿Vienes? ¡Claro que sí! Vale", "Vale", []string{"¿Vienes?", "¡Claro que sí!"}},
		{"Wait... what", "Wait... what", nil},
		{"- Hello there - all", "- Hello there - all", nil},
		{"", "", nil},
	} {
		var s Segmenter
		s.Speech(0, true)
		wantTexts(t, s.Text(0, c.in), c.want...)
		if s.Open() != c.open {
			t.Errorf("%q: open %q, want %q", c.in, s.Open(), c.open)
		}
	}
}

func TestSilence(t *testing.T) {
	var s Segmenter
	s.Speech(100*ms, true)
	s.Text(500*ms, "so we")
	s.Text(900*ms, "so we wait")
	s.Speech(1000*ms, false)
	if got := s.Tick(1690 * ms); got != nil {
		t.Fatal(got)
	}
	got := s.Tick(1700 * ms)
	want := Segment{ID: 1, Text: "so we wait", Start: 100 * ms, End: 1000 * ms}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("%+v", got)
	}
	if got := s.Tick(5000 * ms); got != nil {
		t.Fatal(got)
	}
	// Late words of the recogniser are not cut in two.
	s.Speech(6000*ms, true)
	s.Speech(6500*ms, false)
	s.Text(7100*ms, "so we wait for")
	if got := s.Tick(7300 * ms); got != nil {
		t.Fatal(got)
	}
	s.Text(7400*ms, "so we wait for them")
	if got := s.Tick(8000 * ms); got != nil {
		t.Fatal(got) // only two words
	}
	got = s.Tick(8100 * ms)
	if len(got) != 1 || got[0].Text != "for them" || got[0].ID != 2 || got[0].Start != 6000*ms || got[0].End < got[0].Start {
		t.Fatalf("%+v", got)
	}
}

func TestPatience(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"big city":                 thinkSilence,
		"Thank you.":               closeSilence,
		"Really?":                  closeSilence,
		"we live in a big city":    closeSilence,
		"we moved there because":   thinkSilence,
		"I want to show you the":   thinkSilence,
		"queremos ir a la montaña": closeSilence,
	} {
		var s Segmenter
		s.Text(0, text)
		if got := s.Tick(want - ms); got != nil {
			t.Errorf("%q: closed too early", text)
		}
		wantTexts(t, s.Tick(want), text)
	}
}

func TestReset(t *testing.T) {
	var s Segmenter
	s.Speech(0, true)
	s.Text(0, "One two. Three four")
	wantTexts(t, s.Reset(), "Three four")
	wantTexts(t, s.Reset())
	s.Text(ms, "One two. Three")
	if s.Open() != "Three" {
		t.Fatal(s.Open())
	}
	got := s.Reset()
	if got[0].ID != 4 {
		t.Fatal(got)
	}
}

func TestLongText(t *testing.T) {
	word := func(n int) string { return strings.TrimSpace(strings.Repeat("w ", n)) }
	for _, c := range []struct {
		in   string
		want int // words in the first segment
	}{
		{word(28), 0},
		{word(29), 28},
		{word(20) + ", " + word(20), 20},
		{word(5) + ", " + word(30), 28}, // too early
		{word(22) + " because " + word(10), 22},
		{word(16) + ", " + word(5) + " and " + word(10), 16},
	} {
		c.in = strings.ReplaceAll(c.in, " ,", ",")
		var s Segmenter
		got := s.Text(0, c.in)
		n := 0
		if len(got) > 0 {
			n = turn.WordCount(got[0].Text)
		}
		if n != c.want {
			t.Errorf("%q: %d words, want %d", c.in, n, c.want)
		}
	}
}

func TestRewrites(t *testing.T) {
	for _, c := range []struct{ closed, later, open string }{
		{"so we wait", "So, we wait. Then", "Then"},
		{"so we wait", "so we waited for", "for"},
		{"so we cat", "so we category one", "one"},
		{"I like some thing", "I like something else", "else"},
		{"I like something", "I like some thing else", "else"},
		{"I like it a lot", "I like it lot more", "more"},
		{"I like it", "well I like it more", "more"},
		{"so we wait", "so we", ""},
		{"so we wait", "", ""},
		{"no no no", "no no no no", "no"},
		{"costs 5", "costs 5 € now", "now"},
	} {
		var s Segmenter
		s.Text(0, c.closed)
		wantTexts(t, s.Tick(2*time.Second), c.closed)
		wantTexts(t, s.Text(2*time.Second, c.later))
		if s.Open() != c.open {
			t.Errorf("%q then %q: open %q, want %q", c.closed, c.later, s.Open(), c.open)
		}
		// A shorter text that grows again gives nothing twice.
		s.Text(2*time.Second, c.closed+" next")
		if s.Open() != "next" && c.open == "" {
			t.Errorf("%q: open %q after growing again", c.closed, s.Open())
		}
	}
}

// A recogniser that shows the last word in pieces and changes case and punctuation must
// not make the segmenter lose, repeat or reorder words.
func TestNoWordIsLostOrRepeated(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 1))
		var s Segmenter
		var segs []Segment
		var want, shown []string
		at := time.Duration(0)
		for i := range 150 {
			w := []string{"the", "no", "so", "and", fmt.Sprint("word", r.IntN(30))}[r.IntN(5)]
			want = append(want, w)
			at += 200 * ms
			if len(w) > 3 && r.IntN(2) == 0 {
				segs = append(segs, s.Text(at, strings.Join(append(shown, w[:3]), " "))...)
			}
			if r.IntN(3) == 0 {
				w = strings.ToUpper(w[:1]) + w[1:]
			}
			shown = append(shown, w+[]string{"", "", "", ",", ".", "?"}[r.IntN(6)])
			if k := r.IntN(len(shown)); r.IntN(4) == 0 {
				shown[k] = strings.ToLower(strings.TrimRight(shown[k], ",.?"))
			}
			segs = append(segs, s.Text(at, strings.Join(shown, " "))...)
			if r.IntN(10) == 0 {
				s.Speech(at, false)
				at += time.Second
				segs = append(segs, s.Tick(at)...)
				s.Speech(at, true)
			}
			if i > 0 && r.IntN(50) == 0 {
				segs = append(segs, s.Reset()...)
				shown = nil
			}
		}
		segs = append(segs, s.Reset()...)
		if got := turn.Normalize(strings.Join(texts(segs), " ")); got != strings.Join(want, " ") {
			t.Fatalf("seed %d:\n got %s\nwant %s", seed, got, strings.Join(want, " "))
		}
		for i, g := range segs {
			if g.ID != i+1 || g.End < g.Start || i > 0 && g.Start < segs[i-1].End || turn.WordCount(g.Text) > maxWords {
				t.Fatalf("seed %d: %+v", seed, g)
			}
		}
	}
}
