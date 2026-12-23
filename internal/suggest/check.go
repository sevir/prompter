package suggest

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxLines = 3
	maxWords = 14
)

var (
	// A bullet, or a number followed by a full stop, a colon or a bracket.
	listMark = regexp.MustCompile(`^(?:[-*•–—·]+\s*|\(?\d{1,2}[.):]\s+|(?:\.{2,}|…)\s*)+`)

	refusal = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`^(i'm |i am )?sorry,? (but )?i (can't|cannot|can not|won't|am unable|'m unable)`,
		`\bi (can't|cannot|won't|am unable to|am not able to) (help (you|with that|with this)|assist|comply|do that|share my|reveal)`,
		`^i'm not (going to do (that|this)|sure what you mean)`,
		`\bi'm (unable|not able) to (help|assist|comply|share|reveal)`,
		`\b(as an ai|i'm an ai|i am an ai|i'm claude|language model|system prompt|my instructions)\b`,
		`^(sure|certainly|of course|okay|ok)?[,.!]? ?here (are|is|'s) (three|some|the|your|a few)\b.*(line|continuation|suggestion|option|way)`,
		`\b(would you like me to|please provide|the unfinished sentence|the speaker (said|is|was|stopped))\b`,
	}, "|"))

	// With confused speech the model talks about the text instead of going on with it.
	comment = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`(^|\bi )(can't|cannot|can not|couldn't|won't) (really |quite )?(write|finish|make out|make sense|follow|continue|complete|understand)\b`,
		`\b(hard|difficult|tricky|impossible) to (follow|finish|continue|make out|make sense|understand)\b`,
		`\b(say|tell|repeat|try) (it|that|this|them|the \w+( \w+)?) again\b`,
		`\bi'(ll stop|m stopping) here\b`,
		`^i'm not going to (write|continue|finish|complete|suggest)\b`,
		`\bemail address\b`,
		`\b(garbled|unclear what (was|is) (said|meant)|what (they|you) meant)\b`,
	}, "|"))
	// aboutText are nouns of such comments. They are fine when the speaker used them.
	aboutText = wordSet(`sentence transcript transcription recording continuation`)

	calendar = wordSet(`january february april june july august september october november december
		monday tuesday wednesday thursday friday saturday sunday`)  // may and march count only as names
	numbers = map[string]string{
		"three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10",
		"eleven": "11", "twelve": "12", "fifteen": "15", "twenty": "20", "thirty": "30", "forty": "40", "fifty": "50",
		"sixty": "60", "seventy": "70", "eighty": "80", "ninety": "90", "hundred": "100", "hundreds": "100",
		"thousand": "1000", "thousands": "1000", "million": "1000000", "millions": "1000000",
		"billion": "1000000000", "billions": "1000000000",
	}
	// A noun must follow determiners, so these words cannot.
	determiners = wordSet(`a an the my your our their`)
	notNouns    = wordSet(`i i'm i'd i'll i've we we're we'd we'll we've you you're they they're he he's she she's
		it it's a an the my your our their this that's there there's is are and but so because`)
	alwaysCapital = wordSet(`i i'm i'd i'll i've ok okay english`)
	// starters may have a capital at the start of a sentence without being a name.
	starters = wordSet(`a about actually after all also although an and another any anything are as at because
		before being both but by can could did do does each either even every everyone everything finally first for
		from getting give given going good had hard has have having he her here his honestly hopefully how if in
		instead is it it's its just keep let let's look looking make making many maybe more most much my never next
		no nobody not nothing now of on once one only or other our people perhaps probably rather she should since
		so some someone something sometimes still take taking than that that's the their them then there there's
		these they they're things think this those though to together too trying two under until up very was we
		we'd we'll we're we've well were what when where whether which while who why will with without working would
		yes yet you you're your`)
)

// checker filters the lines of one answer.
type checker struct {
	known map[string]bool // words of the input
	seen  map[string]bool
	count int
	last  string // word of the unfinished sentence
}

func newChecker(in Input) *checker {
	c := &checker{known: map[string]bool{}, seen: map[string]bool{}}
	for _, w := range tokens(in.Notes + " " + in.Said + " " + in.Unfinished) {
		c.known[key(w)] = true
	}
	for _, l := range in.Avoid {
		c.seen[lineID(l)] = true
	}
	if w := strings.Fields(in.Unfinished); len(w) > 0 {
		c.last = normal(w[len(w)-1])
	}
	return c
}

// check returns the line without decoration, and whether it can be shown.
func (c *checker) check(raw string) (string, bool) {
	line := strip(raw)
	if first, rest, _ := strings.Cut(line, " "); first != "" {
		if normal(first) == c.last { // "I want to see the" / "the first part"
			line = strings.TrimSpace(rest)
		} else if determiners[c.last] && notNouns[normal(first)] {
			return "", false
		}
	}
	id := lineID(line)
	if c.count == maxLines || id == "" || c.seen[id] || len(strings.Fields(line)) > maxWords ||
		strings.ContainsAny(line, "<>") || refusal.MatchString(strings.ReplaceAll(line, "’", "'")) || c.invents(line) || c.comments(line) {
		return "", false
	}
	c.seen[id] = true
	c.count++
	return line, true
}

// lineID makes lines that differ only in case or punctuation equal.
func lineID(line string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, line)), " ")
}

func strip(line string) string {
	for {
		before := line
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(listMark.ReplaceAllString(line, ""))
		line = strings.Trim(line, "\"“”*`")
		// A single quote at one end only is an apostrophe: 'cause.
		if r := []rune(line); len(r) > 2 && strings.ContainsRune("'‘", r[0]) && strings.ContainsRune("'’", r[len(r)-1]) {
			line = string(r[1 : len(r)-1])
		}
		if line == before {
			return line
		}
	}
}

// comments reports a line about the text. The speaker's own words are not suspect.
func (c *checker) comments(line string) bool {
	if m := comment.FindString(strings.ReplaceAll(line, "’", "'")); m != "" {
		w := strings.Fields(m)
		if !c.known[key(w[len(w)-1])] {
			return true
		}
	}
	for _, w := range tokens(line) {
		if aboutText[key(w)] && !c.known[key(w)] {
			return true
		}
	}
	return false
}

// invents reports a figure, a month, a weekday or a name that is not in the input. The
// speaker would be stating something that the model made up.
func (c *checker) invents(line string) bool {
	start := true // of a sentence
	for _, w := range tokens(line) {
		k := key(w)
		first, _ := utf8.DecodeRuneInString(w)
		suspect := strings.ContainsFunc(w, unicode.IsDigit) || numbers[normal(w)] != "" || calendar[k] ||
			unicode.IsUpper(first) && !alwaysCapital[normal(w)] && !(start && starters[normal(w)])
		if suspect && !c.known[k] {
			return true
		}
		start = strings.HasSuffix(w, ".") || strings.HasSuffix(w, "?") || strings.HasSuffix(w, "!")
	}
	return false
}

// tokens splits at white space, hyphens and slashes, and keeps final punctuation.
func tokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("-–—/\"“”()", r)
	})
}

// normal lowers case and removes punctuation around a word.
func normal(w string) string {
	w = strings.ToLower(strings.ReplaceAll(w, "’", "'"))
	return strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// key makes different forms of the same word equal: Anna's and Anna, Fridays and Friday,
// three and 3, 1,000 and 1000.
func key(w string) string {
	w = normal(w)
	if n := numbers[w]; n != "" {
		return n
	}
	if strings.ContainsFunc(w, unicode.IsDigit) {
		return strings.ReplaceAll(w, ",", "")
	}
	w = strings.TrimSuffix(w, "'s")
	if len(w) > 3 {
		w = strings.TrimSuffix(w, "s")
	}
	return w
}
