package suggest

import "strings"

const shortSentence = 3 // words

// openWords can hardly end a sentence, so a full stop after one of them was put there by
// the recogniser at a pause.
var openWords = wordSet(`a an the my your our their and or but because so if when while although unless
	which whose to of from with into is are was were i we they he she i'm we're they're you're
	would should could will can very`)

var abbreviations = wordSet(`mr mrs ms dr prof st vs etc e.g i.e approx no`)

// Split divides a transcript into what was said and the sentence to continue. The last
// sentence is offered even when it looks complete, without its full stop: either the
// recogniser closed it at a pause, or "so ..." or "but ..." can follow it.
func Split(transcript string) (said, unfinished string) {
	words := strings.Fields(transcript)
	var starts []int // index of the first word of each sentence
	for i := range words {
		if i == 0 || endsSentence(words[i-1]) {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return "", ""
	}
	start := starts[len(starts)-1]
	// "About." or "So" alone says too little.
	if len(starts) > 1 && len(words)-start <= shortSentence {
		start = starts[len(starts)-2]
	}
	start = max(start, len(words)-maxUnfinished) // speech without punctuation
	return strings.Join(words[:start], " "), strings.TrimRight(strings.Join(words[start:], " "), ".… ")
}

func endsSentence(word string) bool {
	w := strings.TrimRight(word, `"'”’)`)
	if strings.HasSuffix(w, "?") || strings.HasSuffix(w, "!") {
		return true
	}
	if !strings.HasSuffix(w, ".") || strings.HasSuffix(w, "..") {
		return false
	}
	w = normal(w)
	initial := len(w) == 1 || len(w) == 3 && w[1] == '.' // J. or U.S.
	return !openWords[w] && !abbreviations[w] && !initial
}

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}
