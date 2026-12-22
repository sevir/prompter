package ui

import (
	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/session"
)

const (
	// narrowWidth is where controls stop having their name beside them.
	narrowWidth = 640
	// wideWidth is where the notes fit beside the text.
	wideWidth = 900
)

// build draws the main window.
func (a *app) build(c *ui.Context) {
	applyTheme(c)
	for _, t := range a.toasts {
		if t.run != nil {
			c.ToastAction(t.text, t.action, t.run)
		} else {
			c.Toast(t.text)
		}
	}
	a.toasts = nil
	width, height := c.Size()
	narrow := width < narrowWidth
	if !a.cfg.PrivacyAccepted {
		a.welcome(c, narrow)
	} else {
		ui.Column(c).Fill().Children(func() {
			a.bar(c, narrow)
			if a.page == pageSettings {
				a.settings(c, narrow)
			} else {
				a.session(c, width, height)
			}
		})
	}
	a.closeQuestion(c)
}

// bar is always visible: what it is doing, and how to stop it.
func (a *app) bar(c *ui.Context, narrow bool) {
	line := c.Theme().Border.Alpha(0.6)
	main := func() {
		label, icon, press := a.t("action.start"), iconPlay, ui.PrimaryButton
		if a.listening() {
			label, icon, press = a.t("action.pause"), iconPause, ui.Button
		}
		b := press(c, "").Label(label).Shrink(0).Disabled(!a.listening() && !a.canStart()).Children(func() {
			ui.Icon(c, icon).FontSize(15)
			ui.Text(c, label).SingleLine()
		})
		if b.Clicked() {
			a.toggle()
		}
		a.indicator(c)
	}
	nav := func() {
		page := int(a.page)
		tabs := ui.Segmented(c, &page, a.t("nav.session"), a.t("nav.settings")).Label(a.t("app.name")).Shrink(0)
		if tabs.Changed() {
			a.page = pageOf(page)
			if a.page == pageSettings {
				a.loadDevices()
				a.runChecks()
			}
		}
	}
	if narrow {
		ui.Column(c).Padding(12, 14).Gap(10).Shrink(0).Children(func() {
			ui.Row(c).Gap(12).Children(main)
			ui.Row(c).Children(nav)
		})
	} else {
		ui.Row(c).Padding(12, 18).Gap(14).Shrink(0).Children(func() { main(); nav() })
	}
	ui.Box(c).Height(1).Shrink(0).Background(line)
}

func pageOf(i int) page {
	if i == 1 {
		return pageSettings
	}
	return pageSession
}

// indicator says whether it listens, to what, and how loud it is.
func (a *app) indicator(c *ui.Context) {
	k, t := colorsOf(c), c.Theme()
	s := a.snap
	text, detail, color := a.t("status.paused"), "", k.Idle
	switch s.Phase {
	case session.Loading:
		text = a.t("status.loading")
	case session.Listening:
		text, color = a.t("status.listening"), k.Listening
		detail = s.Audio.Device.Label
		if detail == "" {
			detail = s.Audio.Device.Name
		}
		if n, ok := audioNotice(a.lang, s.Audio); ok {
			detail, color = n.Text, k.Problem
		} else if s.Audio.State == audio.Starting {
			detail = a.t("status.connecting")
		}
	}
	ui.Row(c).Grow(1).Basis(0).Gap(10).MinWidth(0).MinHeight(38).Children(func() {
		if s.Phase == session.Loading {
			ui.Spinner(c).Label(text)
		} else {
			dot := ui.Box(c).Size(10, 10).Radius(5).Shrink(0).Border(2, color)
			if s.Phase == session.Listening {
				dot.Background(color)
			}
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, text).FontWeight(600).MaxLines(1)
			if detail != "" {
				d := ui.Text(c, detail).FontSize(sizeSmall).TextColor(t.TextMuted).MaxLines(1)
				if d.Truncated() {
					d.Tooltip(detail)
				}
			}
		})
		if s.Phase == session.Listening {
			a.meter(c, s.Level, color)
		}
	})
}

// meter draws the input level in ten steps on a curve that shows normal speech in the middle.
func (a *app) meter(c *ui.Context, level float64, color ui.Color) {
	lit := meterSteps(level)
	ui.Row(c).Gap(2).Shrink(0).Role(ui.RoleImage).Label(a.t("status.level")).Children(func() {
		for i := range 10 {
			bar := color
			if i >= lit {
				bar = c.Theme().Border
			}
			ui.Box(c).Size(4, 14).Radius(2).Background(bar)
		}
	})
}

// session is the page used during a meeting.
func (a *app) session(c *ui.Context, width, height float32) {
	narrow := width < narrowWidth
	if width >= wideWidth {
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Padding(16, 18).Gap(12).Children(func() {
			a.banners(c)
			ui.Row(c).Grow(1).Basis(0).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
				ui.Scroll(c).Width(320).Shrink(0).Children(func() { a.options(c) })
				a.textCard(c, narrow).Grow(1).Basis(0)
			})
		})
		return
	}
	pad := float32(16)
	if narrow {
		pad = 12
	}
	ui.Scroll(c).Grow(1).Basis(0).Padding(pad).Gap(12).Children(func() {
		a.banners(c)
		a.options(c)
		a.textCard(c, narrow).Height(max(260, height*0.55)).Shrink(0)
	})
}

func (a *app) configBanner(c *ui.Context) {
	if a.o.ConfigErr != nil {
		noticeBox(c, notice{Text: a.t("settings.broken"), Fix: oneLine(a.o.ConfigErr)})
	}
}

// banners show what does not work, above everything else.
func (a *app) banners(c *ui.Context) {
	a.configBanner(c)
	if !a.modelReady {
		a.modelCard(c)
	}
	if a.saveErr != nil {
		noticeBox(c, notice{Text: a.t("settings.save_failed", oneLine(a.saveErr))})
	}
	for _, n := range notices(a.lang, a.snap.State, a.now()) {
		if a.snap.Phase == session.Listening && !n.Serious {
			n.Fix += " " + a.t("problem.keeps")
		}
		noticeBox(c, n)
	}
	if a.snap.Phase == session.Stopped {
		for _, r := range a.results() {
			if !r.OK && !r.Optional && r.ID != CheckModel {
				noticeBox(c, notice{Text: a.checkTitle(r), Fix: a.checkFix(r)})
			}
		}
	}
}

func (a *app) options(c *ui.Context) {
	card(c).Shrink(0).Children(func() {
		a.form.mode.follow(modeIndex(a.cfg.Mode))
		if ui.Segmented(c, &a.form.mode.V, a.t("mode.continue"), a.t("mode.translate")).FillEqually().Label(a.t("mode.label")).Changed() {
			a.setMode(modeAt(a.form.mode.V))
		}
		if a.cfg.Mode == config.Translate {
			a.translateOptions(c)
			return
		}
		ui.Column(c).Gap(4).Children(func() {
			heading(c, a.t("notes.title"))
			hint(c, a.t("notes.hint"))
		})
		a.form.notes.follow(a.cfg.Continue.Notes)
		area := ui.TextArea(c, &a.form.notes.V).Label(a.t("notes.title")).Placeholder(a.t("notes.placeholder")).Lines(4, 12)
		if area.Changed() {
			text := a.form.notes.V
			a.edit(func(x *config.Config) { x.Continue.Notes = text })
		}
	})
}

func (a *app) translateOptions(c *ui.Context) {
	x := a.cfg.Translate
	heading(c, a.t("translate.title"))
	field := func(label string, control func() ui.Element) {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, label).FontSize(sizeSmall).TextColor(c.Theme().TextMuted)
			control().Label(label)
		})
	}
	field(a.t("translate.source"), func() ui.Element {
		sources := choices{Labels: []string{a.t("translate.system"), a.t("translate.microphone")}, Values: []string{"system", "microphone"}}
		return selectOf(c, &a.form.source, sources, x.Source, func(v string) {
			a.editNow(func(x *config.Config) {
				// A device belongs to one kind of source.
				x.Translate.Source, x.Translate.Device = v, ""
			})
		})
	})
	field(a.t("translate.language"), func() ui.Element {
		return selectOf(c, &a.form.spoken, languageChoices(a.lang, x.Language), x.Language, func(v string) {
			a.editNow(func(x *config.Config) { x.Translate.Language = v })
		})
	})
	if x.Language == "es" {
		return // nothing is translated
	}
	a.form.drafts.follow(x.Drafts)
	switchRow(c, &a.form.drafts, a.t("translate.drafts"), a.t("translate.drafts_hint"), func(on bool) {
		a.editNow(func(x *config.Config) { x.Translate.Drafts = on })
	})
	field(a.t("translate.glossary"), func() ui.Element {
		a.form.glossary.follow(x.Glossary)
		return ui.TextArea(c, &a.form.glossary.V).Lines(3, 8)
	})
	hint(c, a.t("translate.glossary_hint"))
	// Each change restarts a running session, so it waits for the button.
	if a.form.glossary.V != x.Glossary {
		if ui.Button(c, a.t("action.apply")).AlignSelf(ui.End).Clicked() {
			text := a.form.glossary.V
			a.editNow(func(x *config.Config) { x.Translate.Glossary = text })
		}
	}
}

// textCard has the text of the session and what can be done with it.
func (a *app) textCard(c *ui.Context, narrow bool) ui.Element {
	translate := a.cfg.Mode == config.Translate
	title, empty, n := a.t("text.transcript"), a.t("text.empty_continue"), len(a.snap.Paragraphs)
	if translate {
		title, empty, n = a.t("text.captions"), a.t("text.empty_translate"), len(a.snap.Rows)
	}
	box := card(c).MinHeight(0)
	box.Children(func() {
		actions := func() {
			ui.Row(c).Gap(6).Shrink(0).Children(func() {
				if ui.Button(c, a.t("action.copy")).Disabled(n == 0).Clicked() {
					c.WriteClipboard(a.snap.text(a.cfg.Mode))
					c.Toast(a.t("text.copied"))
				}
				if ui.Button(c, a.t("action.save")).Disabled(n == 0).Clicked() {
					a.saveText()
				}
				if ui.Button(c, a.t("action.clear")).Disabled(n == 0).Clicked() {
					// Not during this frame, which already counted the rows.
					a.host.post(a.clearText)
				}
			})
		}
		if narrow {
			heading(c, title)
			actions()
		} else {
			ui.Row(c).Children(func() { heading(c, title).Grow(1); actions() })
		}
		if n == 0 {
			ui.Column(c).Grow(1).Center().Children(func() {
				hint(c, empty).MaxWidth(360).TextAlign(ui.Center)
			})
			return
		}
		list := &a.lists[modeIndex(a.cfg.Mode)]
		list.FollowEnd = true
		if translate {
			rows := a.snap.Rows
			list.Key = func(i int) any { return rows[i].Key }
			ui.List(c, list, n, func(i int) { a.captionRow(c, rows[i]) }).Grow(1).Basis(0).MinHeight(0)
		} else {
			list.Key = func(i int) any { return a.snap.Paragraphs[i].Key }
			ui.List(c, list, n, func(i int) {
				ui.Text(c, a.snap.Paragraphs[i].Text).Selectable().LineHeight(1.55).FontSize(sizeHead).Padding(0, 4, 12, 0)
			}).Grow(1).Basis(0).MinHeight(0)
		}
		hint(c, a.t("text.memory")).Shrink(0)
	})
	return box
}

func (a *app) clearText() {
	undo := a.feed.clear()
	a.toasts = append(a.toasts, toast{a.t("text.cleared"), a.t("action.undo"), func() {
		a.host.post(func() { undo(); a.refresh(); a.host.render() })
	}})
	a.refresh()
	a.host.render()
}

func (a *app) captionRow(c *ui.Context, r row) {
	t := c.Theme()
	ui.Column(c).Selectable().Gap(2).Padding(0, 4, 14, 0).Children(func() {
		main, second := r.Spanish, r.Original
		if main == "" {
			main, second = r.Original, ""
		}
		text := ui.Text(c, main).FontSize(sizeHead).LineHeight(1.45)
		if r.Draft {
			text.TextColor(t.TextMuted)
		}
		if second != "" {
			ui.Text(c, second).FontSize(sizeSmall).LineHeight(1.4).TextColor(t.TextMuted)
		}
		if r.Failed {
			ui.Text(c, "! "+a.t("overlay.untranslated")).FontSize(sizeSmall).TextColor(colorsOf(c).Problem)
		}
	})
}

// closeQuestion explains, once, that closing the window does not end the application.
func (a *app) closeQuestion(c *ui.Context) {
	buttons := []string{a.t("action.quit"), a.t("action.hide")}
	switch ui.AlertDialog(c, &a.closing, a.t("close.title"), a.t("close.text"), buttons...) {
	case 0:
		a.host.quit()
	case 1:
		a.closingSeen = true
		a.host.hide()
	}
}
