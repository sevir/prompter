package turn

import (
	"strings"
	"unicode"
)

// End classifies how a transcript ends.
type End int

const (
	// Unclear means the text gives no strong sign either way.
	Unclear End = iota
	// Unfinished means the sentence needs more words.
	Unfinished
	// Finished means the text ends like a complete sentence.
	Finished
)

// danglers are words that rarely end an English sentence. Recognisers often put a full
// stop at any pause, so these win over punctuation.
var danglers = wordSet(`a an the my your his its our their
	and or but because so if when while although though unless until since that which who
	whose of to from with without into onto about between by for at as than
	i'm we're they're you're he's she's it's i we they he she
	i've we've they've very um uh er erm hmm`)

// weakDanglers can end a short sentence ("yes, we do."), so punctuation wins over them.
var weakDanglers = wordSet(`is are was were be been am have has had do does did
	don't doesn't didn't will would should could can can't may might must gonna wanna
	her these those this really just also like some any every each another other`)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// Ending classifies the end of an English text.
func Ending(text string) End {
	text = strings.TrimSpace(text)
	if text == "" {
		return Unclear
	}
	if strings.HasSuffix(text, "...") || strings.HasSuffix(text, "…") {
		return Unfinished
	}
	question := strings.HasSuffix(text, "?")
	words := strings.Fields(Normalize(text))
	if len(words) == 0 {
		return Unclear
	}
	// "What is it for?" is complete even though it ends in a preposition.
	last := words[len(words)-1]
	if !question && danglers[last] {
		return Unfinished
	}
	switch text[len(text)-1] {
	case ',', ';', ':', '-':
		return Unfinished
	case '.', '!', '?':
		return Finished
	}
	if weakDanglers[last] {
		return Unfinished
	}
	return Unclear
}

// Normalize lowers case and removes punctuation, so that late changes of punctuation by
// the recogniser do not count as new speech.
func Normalize(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	space := false
	rs := []rune(text)
	for i, r := range rs {
		inner := (r == '\'' || r == '’' || r == '.' || r == ',') && i > 0 && i+1 < len(rs) &&
			isWord(rs[i-1]) && isWord(rs[i+1])
		switch {
		case isWord(r) || inner:
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			if r == '’' {
				r = '\''
			}
			b.WriteRune(unicode.ToLower(r))
		default:
			space = true
		}
	}
	return b.String()
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }

// WordCount returns the number of words separated by white space.
func WordCount(text string) int { return len(strings.Fields(text)) }

// LastWords returns at most the last n words of text, with their original spacing collapsed.
func LastWords(text string, n int) string {
	w := strings.Fields(text)
	if len(w) > n {
		w = w[len(w)-n:]
	}
	return strings.Join(w, " ")
}
