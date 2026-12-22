package ui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
)

// settings is the page with everything that is not changed during a meeting.
func (a *app) settings(c *ui.Context, narrow bool) {
	pad := float32(18)
	if narrow {
		pad = 12
	}
	ui.Scroll(c).Grow(1).Basis(0).Padding(pad).Children(func() {
		ui.Column(c).MaxWidth(760).FillWidth().AlignSelf(ui.Center).Gap(14).Children(func() {
			if a.saveErr != nil {
				noticeBox(c, notice{Text: a.t("settings.save_failed", oneLine(a.saveErr))})
			}
			a.section(c, a.t("settings.devices"), "", func() { a.deviceSettings(c, narrow) })
			a.section(c, a.t("settings.timing"), "", func() { a.timingSettings(c, narrow) })
			a.section(c, a.t("settings.overlay"), a.t("settings.overlay_hint"), func() { a.overlaySettings(c, narrow) })
			a.section(c, a.t("settings.claude"), "", func() { a.claudeSettings(c, narrow) })
			a.section(c, a.t("shortcuts.title"), a.t("shortcuts.how"), func() { a.shortcuts(c, narrow) })
			a.section(c, a.t("settings.language"), "", func() { a.languageSetting(c, narrow) })
			a.section(c, a.t("checks.title"), "", func() { a.checkList(c) })
			a.section(c, a.t("privacy.title"), "", func() { a.privacy(c) })
			if a.o.Version != "" {
				hint(c, a.t("about.version", a.o.Version)).AlignSelf(ui.Center)
			}
		})
	})
}

func (a *app) section(c *ui.Context, title, explain string, body func()) {
	card(c).Key(title).Shrink(0).Gap(16).Children(func() {
		ui.Column(c).Gap(3).Children(func() {
			heading(c, title)
			if explain != "" {
				hint(c, explain)
			}
		})
		body()
	})
}

func (a *app) deviceSettings(c *ui.Context, narrow bool) {
	if a.devicesErr != nil {
		noticeBox(c, notice{Text: a.t("settings.devices_failed", oneLine(a.devicesErr))}, func() {
			if ui.Button(c, a.t("action.retry")).Clicked() {
				a.loadDevices()
			}
		})
	}
	setting(c, narrow, a.t("settings.microphone"), "", func() ui.Element {
		now := a.cfg.Continue.Microphone
		return selectOf(c, &a.form.microphone, deviceChoices(a.lang, a.devices, audio.Microphone, now), now, func(v string) {
			a.editNow(func(x *config.Config) { x.Continue.Microphone = v })
		})
	})
	kind, name := audio.System, a.t("translate.system")
	if a.cfg.Translate.Source == "microphone" {
		kind, name = audio.Microphone, a.t("translate.microphone")
	}
	setting(c, narrow, a.t("settings.captions_device"), name, func() ui.Element {
		now := a.cfg.Translate.Device
		return selectOf(c, &a.form.captions, deviceChoices(a.lang, a.devices, kind, now), now, func(v string) {
			a.editNow(func(x *config.Config) { x.Translate.Device = v })
		})
	})
}

func (a *app) timingSettings(c *ui.Context, narrow bool) {
	x, f := a.cfg.Continue, &a.form
	f.manual.follow(x.ManualOnly)
	switchRow(c, &f.manual, a.t("settings.manual"), a.t("settings.manual_hint"), func(on bool) {
		a.editNow(func(x *config.Config) { x.Continue.ManualOnly = on })
	})
	if x.ManualOnly {
		return // the times are for automatic suggestions
	}
	seconds := func(ms float64) string { return a.t("settings.seconds", strconv.FormatFloat(ms/1000, 'f', 2, 64)) }
	for _, s := range []struct {
		label, hint i18n.Key
		value       *bound[float64]
		now         int
		hi          float64
		set         func(*config.ContinueConfig, int)
	}{
		{"settings.ask", "settings.ask_hint", &f.ask, x.AskMS, 1500, func(x *config.ContinueConfig, v int) { x.AskMS = v }},
		{"settings.unfinished", "settings.unfinished_hint", &f.unfinished, x.ShowUnfinishedMS, 4000, func(x *config.ContinueConfig, v int) { x.ShowUnfinishedMS = v }},
		{"settings.show", "settings.show_hint", &f.show, x.ShowMS, 4000, func(x *config.ContinueConfig, v int) { x.ShowMS = v }},
		{"settings.finished", "settings.finished_hint", &f.finished, x.ShowFinishedMS, 4000, func(x *config.ContinueConfig, v int) { x.ShowFinishedMS = v }},
	} {
		s.value.follow(float64(s.now))
		setting(c, narrow, a.t(s.label), a.t(s.hint), func() ui.Element {
			return slide(c, s.value, 150, max(s.hi, float64(s.now)), 50, seconds, func(v int) {
				a.edit(func(x *config.Config) { s.set(&x.Continue, v) })
			})
		})
	}
}

var positions = []string{"top", "bottom", "custom"}

func (a *app) overlaySettings(c *ui.Context, narrow bool) {
	x, f := a.cfg.Overlay, &a.form
	if ok, known := a.host.layerShell(); ok || !known {
		a.positionSettings(c, narrow)
	} else {
		hint(c, a.t("settings.position_fixed"))
	}
	for _, s := range []struct {
		label  i18n.Key
		value  *bound[float64]
		now    int
		lo, hi float64
		step   float64
		format string
		set    func(*config.OverlayConfig, int)
	}{
		{"settings.text_size", &f.textSize, x.TextSize, 14, 48, 1, "%.0f", func(o *config.OverlayConfig, v int) { o.TextSize = v }},
		{"settings.width", &f.width, x.Width, 320, 1600, 20, "%.0f", func(o *config.OverlayConfig, v int) { o.Width = v }},
		{"settings.opacity", &f.opacity, x.Opacity, 20, 100, 5, "%.0f %%", func(o *config.OverlayConfig, v int) { o.Opacity = v }},
	} {
		s.value.follow(float64(s.now))
		setting(c, narrow, a.t(s.label), "", func() ui.Element {
			return slide(c, s.value, min(s.lo, float64(s.now)), max(s.hi, float64(s.now)), s.step, func(v float64) string { return fmt.Sprintf(s.format, v) }, func(v int) {
				a.editOverlay(func(o *config.OverlayConfig) { s.set(o, v) })
			})
		})
	}
}

func (a *app) positionSettings(c *ui.Context, narrow bool) {
	x, f := a.cfg.Overlay, &a.form
	at := 0
	for i, p := range positions {
		if p == x.Position {
			at = i
		}
	}
	f.position.follow(at)
	setting(c, narrow, a.t("settings.position"), "", func() ui.Element {
		s := ui.Segmented(c, &f.position.V, a.t("settings.top"), a.t("settings.bottom"), a.t("settings.custom")).FillEqually()
		if s.Changed() {
			p := positions[f.position.V]
			here, there, ok := a.host.overlayPlace()
			a.editOverlay(func(o *config.OverlayConfig) {
				if p == "custom" && o.X == 0 && o.Y == 0 && ok {
					o.X, o.Y = here, there // never placed: start where it is
				}
				o.Position = p
			})
		}
		return s
	})
	_, _, display := a.host.overlayPlace()
	switch {
	case a.moving:
		ui.Row(c).Gap(10).Justify(ui.End).Children(func() {
			hint(c, a.t("settings.moving")).Grow(1).Basis(0)
			if ui.Button(c, a.t("action.cancel")).Clicked() {
				a.stopMoving(false)
			}
			if ui.PrimaryButton(c, a.t("action.done")).Clicked() {
				a.stopMoving(true)
			}
		})
	case display:
		if ui.Button(c, a.t("settings.move")).AlignSelf(ui.End).Clicked() {
			a.startMoving()
		}
	default:
		hint(c, a.t("settings.no_display"))
	}
}

func (a *app) claudeSettings(c *ui.Context, narrow bool) {
	x, f := a.cfg.Claude, &a.form
	f.claudePath.follow(x.Path)
	f.claudeProfile.follow(x.ConfigDir)
	f.claudeModel.follow(x.Model)
	for _, s := range []struct {
		label i18n.Key
		empty string
		value *bound[string]
	}{
		{"settings.path", a.t("settings.path_auto"), &f.claudePath},
		{"settings.profile", a.t("settings.profile_default"), &f.claudeProfile},
		{"settings.model", config.Default().Claude.Model, &f.claudeModel},
	} {
		setting(c, narrow, a.t(s.label), "", func() ui.Element {
			return ui.TextInput(c, &s.value.V).Placeholder(s.empty)
		})
	}
	next := config.ClaudeConfig{Path: f.claudePath.V, ConfigDir: f.claudeProfile.V, Model: f.claudeModel.V}
	ui.Row(c).Gap(12).Children(func() {
		hint(c, a.t("settings.claude_hint")).Grow(1).Basis(0)
		if ui.Button(c, a.t("action.apply")).Disabled(next == x).Clicked() {
			a.editNow(func(x *config.Config) { x.Claude = next })
			a.worker.do(func() { a.host.post(a.runChecks) })
		}
	})
}

var uiLanguages = []string{"", "es", "en"}

func (a *app) languageSetting(c *ui.Context, narrow bool) {
	at := 0
	for i, l := range uiLanguages {
		if l == a.cfg.UILanguage {
			at = i
		}
	}
	a.form.language.follow(at)
	// The names of the languages are in their own language.
	s := ui.Segmented(c, &a.form.language.V, a.t("settings.language_system"), "Español", "English").AlignSelf(ui.Start).Label(a.t("settings.language"))
	if s.Changed() {
		l := uiLanguages[a.form.language.V]
		a.editNow(func(x *config.Config) { x.UILanguage = l })
	}
}

var commands = []struct {
	command string
	does    i18n.Key
}{
	{"prompter toggle", "shortcuts.toggle"},
	{"prompter suggest", "shortcuts.suggest"},
	{"prompter dismiss", "shortcuts.dismiss"},
	{"prompter mode continue", "shortcuts.continue"},
	{"prompter mode translate", "shortcuts.translate"},
	{"prompter show", "shortcuts.show"},
}

func (a *app) shortcuts(c *ui.Context, narrow bool) {
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		for _, x := range commands {
			line := ui.Row(c).Gap(12)
			if narrow {
				line = ui.Column(c).Gap(3).AlignItems(ui.Start)
			}
			line.Children(func() {
				code := ui.Text(c, x.command).Selectable().Font("monospace").FontSize(13).Padding(3, 8).Radius(6).Background(t.Surface).Shrink(0)
				if !narrow {
					code.Width(210)
				}
				ui.Text(c, a.t(x.does)).Shrink(1)
			})
		}
	})
}
