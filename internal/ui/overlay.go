package ui

import (
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
	"github.com/sevir/prompter/internal/session"
)

const (
	suggestionLines = 3
	// suggestionLength is a long suggestion in characters. It decides whether each one
	// has room for one or two lines, always the same for the same settings.
	suggestionLength = 56
	liveLength       = 240
	fadeTime         = 160 * time.Millisecond
)

// overlayContent is all that the overlay shows. It is a value so that the window is drawn
// again only when it changes.
type overlayContent struct {
	Mode   config.Mode
	Look   config.OverlayConfig
	Lang   i18n.Lang
	Bottom bool
	// Moving shows the handle to drag it.
	Moving bool

	Speaking bool
	Live     string
	Notice   string

	Suggesting bool
	Waiting    bool
	Lines      []string

	Rows []row
}

func (o overlayContent) equal(p overlayContent) bool { return reflect.DeepEqual(o, p) }

// overlayOf derives the content from the state. With preview it is never empty.
func overlayOf(s snapshot, cfg config.Config, l i18n.Lang, preview, moving bool, now time.Time) overlayContent {
	o := overlayContent{Mode: cfg.Mode, Look: cfg.Overlay, Lang: l, Moving: moving}
	if s.Phase == session.Listening {
		o.Speaking = s.Speaking
		if n := notices(l, s.State, now); len(n) > 0 {
			o.Notice = n[0].Text
		}
		if cfg.Mode == config.Continue {
			o.Live = tail(s.Transcript, liveLength)
			o.Suggesting, o.Waiting, o.Lines = s.Suggestions.Visible, s.Suggestions.Waiting, s.Suggestions.Lines
		} else {
			o.Rows = s.Recent[max(0, len(s.Recent)-3):]
		}
	}
	if !preview {
		return o
	}
	if o.Live == "" {
		o.Live = l.T("overlay.sample_live")
	}
	if !o.Suggesting && cfg.Mode == config.Continue {
		o.Suggesting, o.Waiting = true, false
		o.Lines = []string{l.T("overlay.sample_1"), l.T("overlay.sample_2"), l.T("overlay.sample_3")}
	}
	if len(o.Rows) == 0 && cfg.Mode == config.Translate {
		r := row{Original: l.T("overlay.sample_original"), Spanish: l.T("overlay.sample_spanish")}
		a, b := r, r
		a.Key, b.Key = "a", "b"
		o.Rows = []row{a, b}
	}
	return o
}

// tail returns the end of a text, from the start of a word.
func tail(text string, n int) string {
	if len(text) <= n {
		return text
	}
	i := len(text) - n
	for !utf8.RuneStart(text[i]) {
		i++
	}
	_, rest, ok := strings.Cut(text[i:], " ")
	if !ok {
		return text[i:]
	}
	return rest
}

// slotLines is the number of text lines kept for each suggestion.
func slotLines(look config.OverlayConfig, width float32) int {
	m := metricsOf(look.TextSize)
	if suggestionLength*m.Big*0.52 <= width-2*m.PadX {
		return 1
	}
	return 2
}

// overlayHeight is the height of the window, which never changes with the content: what is
// not used is transparent and lets clicks through.
func overlayHeight(look config.OverlayConfig, mode config.Mode) int {
	m := metricsOf(look.TextSize)
	head := 2*m.PadY + 2*m.SmallLine + m.Gap
	if mode == config.Continue {
		return int(head + suggestionsHeight(m, slotLines(look, float32(look.Width))))
	}
	return int(captionsHeight(m) + 2*m.PadY + m.SmallLine + m.Gap)
}

func suggestionsHeight(m metrics, lines int) float32 {
	return 2*m.PadY + suggestionLines*float32(lines)*m.BigLine + (suggestionLines-1)*m.Gap
}

// captionsHeight has room for a caption of four lines, or three short ones.
func captionsHeight(m metrics) float32 { return 3*(m.BigLine+m.SmallLine+m.Gap) + m.BigLine }

// overlayView draws the overlay. Its fields belong to the UI thread.
type overlayView struct {
	content overlayContent
	// lines are the last suggestions, which stay while they fade out.
	lines []string
	// grown is the tallest that the captions have been, so that they do not jump.
	grown float32
	// shows counts the times that the window appeared.
	shows int
	done  func()
}

// reset forgets what was on screen when the window hid, so that it does not fade out when
// the window appears again.
func (v *overlayView) reset() { v.lines, v.grown, v.shows = nil, 0, v.shows+1 }

func (v *overlayView) build(c *ui.Context) {
	c.SetTheme(accented(c))
	root := c.Root()
	root.Background(ui.Transparent)
	o := v.content
	m := metricsOf(o.Look.TextSize)
	justify := ui.Start
	if o.Bottom {
		justify = ui.End
	}
	ui.Column(c).Fill().Gap(m.Gap).Justify(justify).Children(func() {
		parts := []func(){
			func() { v.head(c, m) },
			func() { v.body(c, m) },
		}
		if o.Bottom {
			parts[0], parts[1] = parts[1], parts[0]
		}
		for _, part := range parts {
			part()
		}
	})
}

// panel is a rounded background with the opacity that the user chose.
func (v *overlayView) panel(c *ui.Context, m metrics) ui.Element {
	k := colorsOf(c)
	return ui.Column(c).Padding(m.PadY, m.PadX).Radius(m.Radius).Shrink(0).
		Background(k.Panel.Alpha(float32(v.content.Look.Opacity)/100)).
		// Text stays readable on any video when the background is nearly transparent.
		TextShadow(0, 0, 4, k.Panel.Alpha(0.9))
}

// head is the fixed line: the state, what is being said and problems.
func (v *overlayView) head(c *ui.Context, m metrics) {
	o, k := v.content, colorsOf(c)
	if o.Moving {
		v.handle(c, m)
		return
	}
	live := o.Live
	if o.Mode == config.Translate {
		if len(o.Rows) > 0 && o.Notice == "" {
			return // the captions have the dot
		}
		live = ""
	}
	if live == "" && o.Notice == "" {
		live = o.Lang.T("overlay.waiting")
	}
	v.panel(c, m).Key("head").Children(func() {
		if live != "" {
			ui.Row(c).Gap(10).Height(m.SmallLine).Children(func() {
				v.dot(c, m)
				ui.Text(c, live).Grow(1).Basis(0).FontSize(m.Small).TextColor(k.PanelDim).MaxLines(1).TruncateStart()
			})
		}
		if o.Notice != "" {
			ui.Row(c).Gap(10).Height(m.SmallLine).Children(func() {
				ui.Text(c, "!").Width(8).TextAlign(ui.Center).FontSize(m.Small).Bold().TextColor(k.PanelProblem)
				ui.Text(c, o.Notice).Grow(1).Basis(0).FontSize(m.Small).FontWeight(600).TextColor(k.PanelProblem).MaxLines(1)
			})
		}
	})
}

// dot shows that it listens: hollow in silence and full while someone speaks.
func (v *overlayView) dot(c *ui.Context, m metrics) {
	k := colorsOf(c)
	d := ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Label(v.content.Lang.T("status.listening")).Border(1.5, k.Listening)
	if v.content.Speaking {
		d.Background(k.Listening)
	}
}

func (v *overlayView) handle(c *ui.Context, m metrics) {
	k := colorsOf(c)
	v.panel(c, m).Key("handle").Background(k.Panel).Border(2, k.Listening).TextShadow(0, 0, 0, ui.Transparent).DragWindow().Cursor(ui.CursorMove).Children(func() {
		ui.Row(c).Gap(10).Children(func() {
			ui.Icon(c, iconMove).FontSize(18).TextColor(k.Listening)
			ui.Text(c, v.content.Lang.T("overlay.move")).Grow(1).Basis(0).FontSize(15).FontWeight(600).TextColor(k.PanelText).MaxLines(1)
			if ui.PrimaryButton(c, v.content.Lang.T("action.done")).Clicked() && v.done != nil {
				v.done()
			}
		})
	})
}

func (v *overlayView) body(c *ui.Context, m metrics) {
	if v.content.Mode == config.Continue {
		v.suggestions(c, m)
	} else {
		v.captions(c, m)
	}
}

func (v *overlayView) suggestions(c *ui.Context, m metrics) {
	o, k := v.content, colorsOf(c)
	if o.Suggesting {
		v.lines = o.Lines
	}
	target := float32(0)
	if o.Suggesting {
		target = 1
	}
	width, _ := c.Size()
	lines := slotLines(o.Look, width)
	box := v.panel(c, m).Key(v.shows).Gap(m.Gap).Height(suggestionsHeight(m, lines))
	shown := box.Animate("shown", target, fadeTime)
	box.Opacity(shown)
	if shown == 0 && !o.Suggesting {
		v.lines = nil
		box.Invisible().AccessHidden(true)
		return
	}
	box.Children(func() {
		for i := range suggestionLines {
			slot := ui.Row(c).Key(i).Height(float32(lines) * m.BigLine).Shrink(0)
			switch {
			case i < len(v.lines):
				slot.Children(func() {
					ui.Text(c, v.lines[i]).Grow(1).Basis(0).FontSize(m.Big).FontWeight(500).FixedLineHeight(m.BigLine).
						TextColor(k.PanelText).MaxLines(lines)
				})
			case o.Waiting:
				// A still bar keeps the place of a line that has not arrived.
				slot.Children(func() {
					ui.Box(c).Size(m.Big*[]float32{11, 8, 9.5}[i], round(m.Big*0.28)).Radius(4).Background(k.PanelDim.Alpha(0.28))
				})
			}
		}
	})
}

// caption is a row with the room that it takes.
type caption struct {
	row
	big    string
	lines  int
	small  string
	height float32
}

func (v *overlayView) captions(c *ui.Context, m metrics) {
	o, k := v.content, colorsOf(c)
	if len(o.Rows) == 0 {
		v.grown = 0
		return
	}
	full, _ := c.Size()
	width := full - 2*m.PadX - 18
	room := captionsHeight(m) - 2*m.PadY
	var shown []caption
	total := float32(0)
	for i := len(o.Rows) - 1; i >= 0; i-- {
		x := v.measure(c, m, o.Rows[i], width)
		if len(shown) == 0 {
			// The newest caption is always there, with as many lines as there is room for.
			for x.lines > 1 && x.height > room {
				x.lines--
				x.height -= m.BigLine
			}
		}
		need := x.height
		if len(shown) > 0 {
			need += m.Gap
		}
		if len(shown) > 0 && total+need > room {
			break
		}
		total += need
		shown = append([]caption{x}, shown...)
	}
	v.grown = max(v.grown, total)
	v.panel(c, m).Key("captions").Height(v.grown + 2*m.PadY).Children(func() {
		ui.Row(c).Grow(1).AlignItems(ui.Stretch).Gap(10).Children(func() {
			ui.Column(c).Width(8).PaddingTop((m.BigLine - 8) / 2).Children(func() { v.dot(c, m) })
			ui.Column(c).Grow(1).Basis(0).Gap(m.Gap).Justify(ui.End).Children(func() {
				for i, x := range shown {
					ui.Column(c).Key(x.Key).Shrink(0).Children(func() { v.caption(c, m, k, x, i == len(shown)-1) })
				}
			})
		})
	})
}

// measure decides what is large and what is small in a caption.
func (v *overlayView) measure(c *ui.Context, m metrics, r row, width float32) caption {
	x := caption{row: r, big: r.Spanish, small: r.Original}
	switch {
	case r.Pending:
		x.big = "…"
	case r.Failed:
		x.big, x.small = r.Original, v.content.Lang.T("overlay.untranslated")
	case r.Spanish == "":
		x.big, x.small = r.Original, "" // Spanish speech is not translated
	}
	_, one := c.MeasureText(0, ui.Span{Text: "Ág", Size: m.Big, Weight: 500})
	_, all := c.MeasureText(width, ui.Span{Text: x.big, Size: m.Big, Weight: 500})
	x.lines = max(1, int(all/max(one, 1)+0.5))
	x.height = float32(x.lines) * m.BigLine
	if x.small != "" {
		x.height += m.SmallLine
	}
	return x
}

func (v *overlayView) caption(c *ui.Context, m metrics, k colors, x caption, newest bool) {
	big, small := k.PanelText, k.PanelDim
	if x.Draft {
		big = k.PanelDim
	}
	text := ui.Text(c, x.big).FontSize(m.Big).FontWeight(500).FixedLineHeight(m.BigLine).TextColor(big).MaxLines(x.lines)
	if !newest && !x.Draft {
		text.Opacity(0.78)
	}
	if x.small == "" {
		return
	}
	ui.Row(c).Gap(6).Height(m.SmallLine).Children(func() {
		if x.Failed {
			small = k.PanelProblem
			ui.Text(c, "!").FontSize(m.Small).Bold().TextColor(small)
		}
		t := ui.Text(c, x.small).Grow(1).Basis(0).FontSize(m.Small).TextColor(small).MaxLines(1)
		if x.Draft {
			t.TruncateStart() // the newest words are at the end
		}
	})
}
