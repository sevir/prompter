// Package translate turns a growing transcript into segments and translates them into
// Spanish, in order.
package translate

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sevir/prompter/internal/turn"
)

const (
	closeSilence = 700 * time.Millisecond
	// thinkSilence is for text that is too short to be a caption or stops in the middle of a
	// phrase: the speaker is probably looking for a word.
	thinkSilence = 1600 * time.Millisecond
	fewWords     = 3
	// settle is how long the text must be unchanged before silence closes it: the
	// recogniser gives the last words some time after the speaker stops.
	settle   = 400 * time.Millisecond
	maxWords = 28 // in one segment
	minCut   = 14 // a long text is not cut before this word
)

// Segment is a closed piece of speech. Its text does not change any more.
type Segment struct {
	ID         int // from 1, without gaps
	Text       string
	Start, End time.Duration // approximate: when the recogniser gave the words
}

// Segmenter cuts a transcript into segments. It is pure logic: time is the position in the
// audio stream, as in package turn. It is not safe for concurrent use.
//
// The recogniser may change words that are already in a closed segment. The segment stays
// as it was, and the end of the closed text is found again in the new text.
type Segmenter struct {
	speaking    bool
	silentFrom  time.Duration
	speechStart time.Duration
	changed     time.Duration // last change of the text

	closed []string // keys of the closed words of this stream
	open   []word
	lastID int
	end    time.Duration // of the last segment
}

type word struct {
	text string
	key  string // letters and digits, to compare
	at   time.Duration
}

// Speech reports that voice activity changed, as turn.Detector.Speech does.
func (s *Segmenter) Speech(at time.Duration, active bool) {
	if s.speaking && !active {
		s.silentFrom = at
	}
	if !s.speaking && active {
		s.speechStart = at
	}
	s.speaking = active
}

// Text reports the whole transcript of the current recogniser stream.
func (s *Segmenter) Text(at time.Duration, text string) []Segment {
	words := split(text)
	n := align(s.closed, words)
	open := words[n:]
	if len(open) > 0 {
		s.closed = s.closed[:0]
		for _, w := range words[:n] {
			s.closed = append(s.closed, w.key)
		}
	}
	if !slices.EqualFunc(open, s.open, func(a, b word) bool { return a.key == b.key }) {
		s.changed = at
	}
	for i := range open {
		open[i].at = at
		if i < len(s.open) {
			open[i].at = s.open[i].at
		}
	}
	s.open = open

	var out []Segment
	for {
		n := cut(s.open)
		if n == 0 {
			return out
		}
		out = append(out, s.take(n, s.open[n-1].at))
	}
}

// Tick advances time. Call it often.
func (s *Segmenter) Tick(at time.Duration) []Segment {
	if s.speaking || len(s.open) == 0 || at-s.silentFrom < s.patience() || at-s.changed < settle {
		return nil
	}
	return s.closeAll()
}

func (s *Segmenter) patience() time.Duration {
	if endsSentence(s.open[len(s.open)-1]) {
		return closeSilence
	}
	if len(s.open) < fewWords || turn.Ending(s.Open()) == turn.Unfinished {
		return thinkSilence
	}
	return closeSilence
}

// Reset reports that the recogniser starts a new stream, whose text begins from empty.
func (s *Segmenter) Reset() []Segment {
	var out []Segment
	if len(s.open) > 0 {
		out = s.closeAll()
	}
	s.closed = nil
	return out
}

// Open returns the text that is not in a segment yet.
func (s *Segmenter) Open() string { return join(s.open) }

func (s *Segmenter) closeAll() []Segment {
	end := s.open[len(s.open)-1].at
	if !s.speaking && s.silentFrom > s.open[0].at {
		end = s.silentFrom
	}
	return []Segment{s.take(len(s.open), end)}
}

func (s *Segmenter) take(n int, end time.Duration) Segment {
	start := s.open[0].at
	if s.speechStart >= s.end && s.speechStart < start {
		start = s.speechStart
	}
	start = max(start, s.end)
	s.lastID++
	s.end = max(start, end)
	seg := Segment{ID: s.lastID, Text: join(s.open[:n]), Start: start, End: s.end}
	for _, w := range s.open[:n] {
		s.closed = append(s.closed, w.key)
	}
	s.open = s.open[n:]
	return seg
}

// split returns the words of a text. Loose punctuation joins the word before it, so that
// it does not count when texts are compared.
func split(text string) []word {
	var out []word
	prefix := ""
	for _, f := range strings.Fields(text) {
		key := strings.ReplaceAll(turn.Normalize(f), " ", "")
		switch {
		case key != "":
			out = append(out, word{text: prefix + f, key: key})
			prefix = ""
		case len(out) > 0:
			out[len(out)-1].text += " " + f
		default:
			prefix += f + " "
		}
	}
	return out
}

func join(words []word) string {
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(w.text)
	}
	return b.String()
}

// align returns how many of the words belong to the closed text. It compares the end of the
// closed text with the words near the same place and takes the cheapest match. When two are
// equal it keeps the count, which means that a word was replaced and not removed.
func align(closed []string, words []word) int {
	const tail, shift, edit = 12, 4, 2
	n := len(closed)
	d := closed[max(0, n-tail):]
	m := len(d)
	if n <= len(words) && slices.EqualFunc(d, words[n-m:n], func(k string, w word) bool { return k == w.key }) {
		return n
	}
	lo, hi := max(0, n-m-shift), min(len(words), n+shift)
	if lo >= hi {
		return len(words) // much shorter than before: wait for it to grow again
	}
	w := words[lo:hi]
	cost := make([][]int, m+1)
	for i := range cost {
		cost[i] = make([]int, len(w)+1)
		for k := range cost[i] {
			if i == 0 {
				cost[i][k] = abs(lo + k - (n - m))
				continue
			}
			c := cost[i-1][k] + edit
			if k > 0 {
				c = min(c, cost[i][k-1]+edit)
				change := edit
				if d[i-1] == w[k-1].key {
					change = 0
				}
				c = min(c, cost[i-1][k-1]+change)
			}
			// One word became two, or two became one.
			if k > 0 && i > 1 && d[i-2]+d[i-1] == w[k-1].key {
				c = min(c, cost[i-2][k-1])
			}
			if k > 1 && d[i-1] == w[k-2].key+w[k-1].key {
				c = min(c, cost[i-1][k-2])
			}
			cost[i][k] = c
		}
	}
	best := 0
	for k, c := range cost[m] {
		b := cost[m][best]
		if c < b || c == b && abs(lo+k-n) < abs(lo+best-n) {
			best = k
		}
	}
	return lo + best
}

func abs(n int) int { return max(n, -n) }

// cut returns the number of words that can be closed now, or 0.
func cut(w []word) int {
	cased := slices.ContainsFunc(w, func(w word) bool { return strings.ContainsFunc(w.text, unicode.IsUpper) })
	for i := 0; i+1 < len(w) && i < maxWords; i++ {
		// A full stop before a small letter was put at a pause, not at the end.
		first := []rune(strings.TrimLeft(w[i+1].text, `"'“‘«(¿¡`))
		if endsSentence(w[i]) && !(cased && len(first) > 0 && unicode.IsLower(first[0])) {
			return i + 1
		}
	}
	if len(w) <= maxWords {
		return 0
	}
	for i := maxWords; i >= minCut; i-- {
		if strings.ContainsAny(w[i-1].text[len(w[i-1].text)-1:], ",;:") {
			return i
		}
	}
	for i := maxWords; i >= minCut; i-- {
		if conjunctions[w[i].key] {
			return i
		}
	}
	return maxWords
}

func endsSentence(w word) bool {
	t := strings.TrimRight(w.text, `"'”’»)`)
	if strings.HasSuffix(t, "?") || strings.HasSuffix(t, "!") {
		return true
	}
	if !strings.HasSuffix(t, ".") || strings.HasSuffix(t, "..") {
		return false
	}
	letters := []rune(w.key)
	switch {
	case abbreviations[w.key], strings.Contains(strings.Trim(t, "."), ".") && len(letters) <= 5: // U.S. z.B.
		return false
	case len(letters) == 1: // an initial or an ordinal
		return false
	case len(letters) == 2 && unicode.IsDigit(letters[0]): // "am 12. Mai"
		return false
	}
	return true
}

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// The common ones of the languages that the recogniser knows best. Others are cut at
// commas, silences or the limit.
var (
	abbreviations = wordSet(`mr mrs ms dr prof st vs etc approx sr sra dra srta mme mlle bzw ca nr usw dott sig`)
	conjunctions  = wordSet(`and but or so because which while when although
		y pero o porque que aunque cuando et mais ou car donc quand und aber oder weil dass wenn
		e ma perché che quando mas porque`)
)
