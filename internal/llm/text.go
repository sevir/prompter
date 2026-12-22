package llm

import "strings"

var unsafeText = strings.NewReplacer("<", " ", ">", " ", "@", " at ")

// CleanText makes transcript text safe to put inside a tag: it cannot close the tag or
// mention a file, which the CLI would read. White space collapses to single spaces.
func CleanText(s string) string {
	return strings.Join(strings.Fields(unsafeText.Replace(s)), " ")
}
