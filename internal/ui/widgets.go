package ui

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/config"
)

// bound is the value of a control. It follows the settings, but what the user has just
// typed is not replaced until the settings really change.
type bound[T comparable] struct{ V, seen T }

func (b *bound[T]) follow(v T) {
	if v != b.seen {
		b.V, b.seen = v, v
	}
}

// form holds the values of the controls, which need a place between frames.
type form struct {
	mode, position, language               bound[int]
	notes, glossary                        bound[string]
	microphone, source, spoken, captions   bound[string]
	drafts, manual                         bound[bool]
	ask, show, unfinished, finished        bound[float64]
	textSize, width, opacity               bound[float64]
	claudePath, claudeProfile, claudeModel bound[string]
}

func card(c *ui.Context) ui.Element {
	return ui.Column(c).Padding(16).Gap(12).Radius(12).Background(colorsOf(c).Card).Border(1, c.Theme().Border.Alpha(0.6))
}

func heading(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(sizeHead).FontWeight(600)
}

func hint(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(sizeSmall).LineHeight(1.4).TextColor(c.Theme().TextMuted)
}

// noticeBox shows a problem and what to do about it.
func noticeBox(c *ui.Context, n notice, actions ...func()) {
	k := colorsOf(c)
	ui.Row(c).Gap(10).Padding(10, 14).Radius(10).Background(k.Notice).AlignItems(ui.Start).Shrink(0).Role(ui.RoleStatus).Children(func() {
		ui.Icon(c, iconAlert).FontSize(18).TextColor(k.Problem).Margin(1, 0, 0, 0).Shrink(0)
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, n.Text).FontWeight(600)
			if n.Fix != "" {
				ui.Text(c, n.Fix).FontSize(sizeSmall).LineHeight(1.4)
			}
		})
		for _, f := range actions {
			f()
		}
	})
}

// setting is a row with a name, an explanation and a control. In a narrow window the
// control goes below.
func setting(c *ui.Context, narrow bool, label, explain string, control func() ui.Element) {
	names := func() {
		ui.Text(c, label)
		if explain != "" {
			hint(c, explain)
		}
	}
	if narrow {
		ui.Column(c).Gap(6).Children(func() {
			names()
			control().Label(label)
		})
		return
	}
	align := ui.Start
	if explain == "" {
		align = ui.Center
	}
	ui.Row(c).Gap(20).AlignItems(align).Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(names)
		ui.Column(c).Width(280).Shrink(0).Children(func() { control().Label(label) })
	})
}

// switchRow is a setting that is on or off. It has room for its switch at any width.
func switchRow(c *ui.Context, value *bound[bool], label, explain string, changed func(bool)) {
	ui.Column(c).Gap(3).Children(func() {
		ui.Row(c).Gap(10).Children(func() {
			ui.Text(c, label).Grow(1).Basis(0)
			if ui.Switch(c, &value.V).Label(label).Changed() {
				changed(value.V)
			}
		})
		hint(c, explain)
	})
}

// slide is a slider with its value beside it.
func slide(c *ui.Context, value *bound[float64], lo, hi, step float64, text func(float64) string, changed func(int)) ui.Element {
	var s ui.Element
	ui.Row(c).Gap(10).Children(func() {
		s = ui.Slider(c, &value.V, lo, hi).Grow(1)
		if s.Changed() {
			value.V = float64(int(value.V/step+0.5)) * step
			changed(int(value.V))
		}
		ui.Text(c, text(value.V)).Width(52).TextAlign(ui.End).FontFeatures("tnum").TextColor(c.Theme().TextMuted)
	})
	return s
}

// selectOf is a list whose options have a text and a value.
func selectOf(c *ui.Context, value *bound[string], options choices, current string, changed func(string)) ui.Element {
	value.follow(options.label(current))
	s := ui.Select(c, &value.V, options.Labels)
	if s.Changed() {
		if v, ok := options.value(value.V); ok {
			changed(v)
		}
	}
	return s
}

// size writes a number of bytes.
func size(n int64) string {
	if n >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(n)/1e6)
}

func modeIndex(m config.Mode) int {
	if m == config.Translate {
		return 1
	}
	return 0
}

func modeAt(i int) config.Mode {
	if i == 1 {
		return config.Translate
	}
	return config.Continue
}

// meterSteps converts a peak from 0 to 1 into 0 to 10 bars, 5 dB each.
func meterSteps(level float64) int {
	if level <= 0 {
		return 0
	}
	return max(0, min(10, int(math.Round((20*math.Log10(level)+50)/5))))
}
