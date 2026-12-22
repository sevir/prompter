package ui

import (
	"github.com/egoist/mygo/ui"

	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
)

// welcome is the first page. Nothing is captured until the user accepts it.
func (a *app) welcome(c *ui.Context, narrow bool) {
	pad := float32(28)
	if narrow {
		pad = 14
	}
	ui.Column(c).Fill().Children(func() {
		ui.Scroll(c).Grow(1).Basis(0).Padding(pad).Children(func() {
			ui.Column(c).MaxWidth(640).FillWidth().AlignSelf(ui.Center).Gap(16).Children(func() {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, a.t("welcome.title")).FontSize(sizeTitle).FontWeight(650)
					ui.Text(c, a.t("welcome.lead")).LineHeight(1.5).TextColor(c.Theme().TextMuted)
				})
				a.configBanner(c)
				card(c).Shrink(0).Gap(14).Children(func() { a.privacy(c) })
				if !a.modelReady {
					a.modelCard(c)
				}
				a.section(c, a.t("checks.title"), "", func() { a.checkList(c) })
			})
		})
		ui.Box(c).Height(1).Shrink(0).Background(c.Theme().Border.Alpha(0.6))
		ui.Row(c).Padding(12, pad).Justify(ui.Center).Shrink(0).Children(func() {
			if ui.PrimaryButton(c, a.t("welcome.accept")).Clicked() {
				a.editNow(func(x *config.Config) { x.PrivacyAccepted = true })
			}
		})
	})
}

func (a *app) privacy(c *ui.Context) {
	for _, x := range []struct{ title, text i18n.Key }{
		{"welcome.local", "welcome.local_text"},
		{"welcome.sent", "welcome.sent_text"},
		{"welcome.tell", "welcome.tell_text"},
		{"welcome.saved", "welcome.saved_text"},
	} {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, a.t(x.title)).FontWeight(600)
			hint(c, a.t(x.text))
		})
	}
}

// modelCard offers the speech model, and follows its download.
func (a *app) modelCard(c *ui.Context) {
	card(c).Key("model").Shrink(0).Children(func() {
		total := a.downloadSize.Load()
		if !a.downloading || total <= 0 {
			total = a.o.Model.Size()
		}
		ui.Column(c).Gap(3).Children(func() {
			heading(c, a.t("model.missing", size(total)))
			hint(c, a.t("model.why"))
		})
		if a.downloading {
			done := a.downloaded.Load()
			ui.Progress(c, float64(done)/float64(max(total, 1))).Label(a.t("checks.model"))
			ui.Row(c).Children(func() {
				hint(c, a.t("model.progress", size(done), size(total))).Grow(1).FontFeatures("tnum")
				if ui.Button(c, a.t("action.cancel")).Clicked() {
					a.cancelDown()
				}
			})
			return
		}
		label := a.t("model.download", size(total))
		if a.downloadErr != nil {
			noticeBox(c, notice{Text: a.t("model.failed", oneLine(a.downloadErr))})
			label = a.t("action.retry")
		}
		if ui.PrimaryButton(c, label).AlignSelf(ui.Start).Clicked() {
			a.download()
		}
	})
}

var checkTitles = map[string]i18n.Key{
	CheckClaude:     "checks.claude",
	CheckLogin:      "checks.login",
	CheckModel:      "checks.model",
	CheckLayerShell: "checks.layer",
	CheckAudio:      "checks.audio",
	CheckTray:       "checks.tray",
}

var checkFixes = map[string]i18n.Key{
	CheckClaude:     "checks.claude_fix",
	CheckLogin:      "checks.login_fix",
	CheckModel:      "checks.model_fix",
	CheckLayerShell: "checks.layer_fix",
	CheckAudio:      "checks.audio_fix",
	CheckTray:       "checks.tray_fix",
}

func (a *app) checkTitle(r Check) string {
	if k, ok := checkTitles[r.ID]; ok {
		return a.t(k)
	}
	return r.ID
}

func (a *app) checkFix(r Check) string {
	if k, ok := checkFixes[r.ID]; ok {
		return a.t(k)
	}
	return r.Detail
}

func (a *app) checkList(c *ui.Context) {
	k, t := colorsOf(c), c.Theme()
	results := a.results()
	ui.Column(c).Gap(10).Children(func() {
		for _, r := range results {
			ui.Row(c).Key(r.ID).Gap(10).AlignItems(ui.Start).Children(func() {
				icon, color := iconCheck, k.Listening
				if !r.OK {
					icon, color = iconAlert, k.Problem
				}
				ui.Icon(c, icon).FontSize(17).TextColor(color).Margin(1, 0, 0, 0).Shrink(0)
				ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
					ui.Row(c).Gap(6).Children(func() {
						ui.Text(c, a.checkTitle(r)).Shrink(1)
						if !r.OK && r.Optional {
							ui.Text(c, a.t("checks.optional")).FontSize(sizeSmall).TextColor(t.TextMuted)
						}
					})
					if !r.OK {
						hint(c, a.checkFix(r))
						if r.Detail != "" && r.Detail != a.checkFix(r) {
							hint(c, r.Detail).Selectable()
						}
					}
				})
			})
		}
	})
	ui.Row(c).Gap(10).Children(func() {
		if a.checking {
			ui.Spinner(c).Label(a.t("checks.running"))
			hint(c, a.t("checks.running"))
			return
		}
		if ui.Button(c, a.t("action.refresh")).Clicked() {
			a.runChecks()
		}
	})
}
