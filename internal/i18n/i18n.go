// Package i18n holds the texts of the user interface in Spanish and English.
package i18n

import (
	"fmt"
	"os"
	"strings"
)

// Key names a text of the catalogue.
type Key string

// Lang is a language of the catalogue.
type Lang string

// The languages of the user interface.
const (
	Spanish Lang = "es"
	English Lang = "en"
)

var catalogue = map[Lang]map[Key]string{Spanish: es, English: en}

// Resolve returns the language for a setting: "es", "en", or empty to follow the system.
func Resolve(setting string) Lang {
	if l := Lang(setting); catalogue[l] != nil {
		return l
	}
	// The order of gettext: LANGUAGE is a list that applies unless the locale is C.
	var locale string
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if locale = os.Getenv(name); locale != "" {
			break
		}
	}
	base := language(locale)
	if base == "" || base == "c" || base == "posix" {
		return English
	}
	for _, tag := range append(strings.Split(os.Getenv("LANGUAGE"), ":"), locale) {
		if l := Lang(language(tag)); catalogue[l] != nil {
			return l
		}
	}
	return English
}

func language(tag string) string {
	base, _, _ := strings.Cut(strings.ToLower(tag), ".")
	base, _, _ = strings.Cut(base, "_")
	base, _, _ = strings.Cut(base, "-")
	return base
}

// T returns the text of a key, formatted with args as fmt.Sprintf does when there are any.
// A key that does not exist gives its own name, so that it can be seen and fixed.
func (l Lang) T(k Key, args ...any) string {
	text, ok := catalogue[l][k]
	if !ok {
		return string(k)
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}
