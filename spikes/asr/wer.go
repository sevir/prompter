package main

import (
	"strings"
	"unicode"
)

var numWords = map[string]string{"0": "zero", "1": "one", "2": "two", "3": "three", "4": "four", "5": "five", "6": "six",
	"7": "seven", "8": "eight", "9": "nine", "10": "ten", "11": "eleven", "12": "twelve", "20": "twenty", "30": "thirty"}
var spelling = map[string]string{"mister": "mr", "missus": "mrs", "doctor": "dr", "ok": "okay"}

// norm lower-cases and keeps letters and digits. Hyphens split words, apostrophes vanish.
// tokens[i] keeps the position of the source word so that word times can be used.
func norm(s, lang string) (words []string, src []int) {
	for i, f := range strings.Fields(s) {
		var b strings.Builder
		for _, r := range strings.ToLower(f) {
			switch {
			case unicode.IsLetter(r) || unicode.IsDigit(r):
				b.WriteRune(r)
			case r == '-' || r == '–' || r == '—' || r == '/':
				b.WriteByte(' ')
			}
		}
		for _, w := range strings.Fields(b.String()) {
			if lang == "en" {
				if v, ok := numWords[w]; ok {
					w = v
				}
				if fillers[w] {
					continue
				}
				if v, ok := spelling[w]; ok {
					w = v
				}
			}
			words, src = append(words, w), append(src, i)
		}
	}
	return
}

// The references of spontaneous speech contain fillers and the models drop most of them.
var fillers = map[string]bool{"uh": true, "um": true, "uhm": true, "hmm": true, "hmmm": true, "mm": true, "mhm": true, "erm": true, "er": true, "eh": true}

type edits struct{ sub, del, ins, n int }

func (e *edits) add(o edits)  { e.sub += o.sub; e.del += o.del; e.ins += o.ins; e.n += o.n }
func (e edits) errs() int     { return e.sub + e.del + e.ins }
func (e edits) rate() float64 { return 100 * float64(e.errs()) / float64(max(1, e.n)) }

// align returns the edit counts and, for each reference word, the index of the equal
// hypothesis word or -1.
func align(ref, hyp []string) (edits, []int) {
	n, m := len(ref), len(hyp)
	d := make([][]int, n+1)
	for i := range d {
		d[i] = make([]int, m+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			c := 1
			if ref[i-1] == hyp[j-1] {
				c = 0
			}
			d[i][j] = min(d[i-1][j-1]+c, d[i-1][j]+1, d[i][j-1]+1)
		}
	}
	e, match := edits{n: n}, make([]int, n)
	for i := range match {
		match[i] = -1
	}
	for i, j := n, m; i > 0 || j > 0; {
		switch {
		case i > 0 && j > 0 && ref[i-1] == hyp[j-1] && d[i][j] == d[i-1][j-1]:
			match[i-1] = j - 1
			i, j = i-1, j-1
		case i > 0 && j > 0 && d[i][j] == d[i-1][j-1]+1:
			e.sub++
			i, j = i-1, j-1
		case i > 0 && d[i][j] == d[i-1][j]+1:
			e.del++
			i--
		default:
			e.ins++
			j--
		}
	}
	return e, match
}
