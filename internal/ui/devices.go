package ui

import (
	"slices"
	"strconv"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/i18n"
)

// choices are the options of a list: what the user reads and what the settings store.
type choices struct{ Labels, Values []string }

func (c *choices) add(value, label string) {
	unique := label
	for n := 2; slices.Contains(c.Labels, unique); n++ {
		unique = label + " (" + strconv.Itoa(n) + ")"
	}
	c.Labels, c.Values = append(c.Labels, unique), append(c.Values, value)
}

// label returns what is shown for a value.
func (c choices) label(value string) string {
	if i := slices.Index(c.Values, value); i >= 0 {
		return c.Labels[i]
	}
	return ""
}

// value returns the setting for a label.
func (c choices) value(label string) (string, bool) {
	i := slices.Index(c.Labels, label)
	if i < 0 {
		return "", false
	}
	return c.Values[i], true
}

// deviceChoices lists the devices of a kind, starting with the system default. A selected
// device that is not connected stays in the list.
func deviceChoices(l i18n.Lang, devices []audio.Device, input audio.Input, selected string) choices {
	var c choices
	first := l.T("settings.default")
	for _, d := range devices {
		if d.Input == input && d.Default {
			first = l.T("settings.default_named", d.Label)
		}
	}
	c.add("", first)
	for _, d := range devices {
		if d.Input == input {
			c.add(d.Name, d.Label)
		}
	}
	if !slices.Contains(c.Values, selected) {
		c.add(selected, l.T("settings.disconnected", selected))
	}
	return c
}

// languageChoices lists the spoken languages. A code set by hand in the file stays.
func languageChoices(l i18n.Lang, selected string) choices {
	var c choices
	for _, x := range languages {
		c.add(x.code, l.T(x.key))
	}
	if !slices.Contains(c.Values, selected) {
		c.add(selected, l.T("language.other", selected))
	}
	return c
}

var languages = []struct {
	code string
	key  i18n.Key
}{
	{"auto", "language.auto"}, {"en", "language.en"}, {"fr", "language.fr"}, {"de", "language.de"},
	{"it", "language.it"}, {"pt", "language.pt"}, {"es", "language.es"},
}
