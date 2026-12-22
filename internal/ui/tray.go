package ui

import (
	"github.com/egoist/mygo"

	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/i18n"
	"github.com/sevir/prompter/internal/session"
)

type trayState int

const (
	trayIsPaused trayState = iota
	trayIsListening
	trayHasProblem
)

// trayLook is all that the tray shows, to change it only when needed.
type trayLook struct {
	state     trayState
	listening bool
	mode      config.Mode
	lang      i18n.Lang
}

func (a *app) trayLook() trayLook {
	l := trayLook{listening: a.listening(), mode: a.cfg.Mode, lang: a.lang}
	switch {
	case len(notices(a.lang, a.snap.State, a.now())) > 0:
		l.state = trayHasProblem
	case a.snap.Phase != session.Stopped:
		l.state = trayIsListening
	}
	return l
}

func (l trayLook) tip() string {
	switch l.state {
	case trayIsListening:
		return l.lang.T("tray.listening")
	case trayHasProblem:
		return l.lang.T("tray.problem")
	}
	return l.lang.T("tray.paused")
}

func (a *app) trayMenu(l trayLook) *mygo.Menu {
	do := func(f func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { f() }
	}
	toggle := a.t("action.start")
	if l.listening {
		toggle = a.t("action.pause")
	}
	mode := func(k i18n.Key, m config.Mode) *mygo.MenuItem {
		return &mygo.MenuItem{Label: a.t(k), Type: mygo.MenuItemRadio, Checked: l.mode == m, Click: do(func() { a.setMode(m) })}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: l.tip(), Disabled: true}, // Linux shows no tooltip
		{Label: toggle, Click: do(a.toggle)},
		mygo.Separator(),
		mode("mode.continue", config.Continue),
		mode("mode.translate", config.Translate),
		mygo.Separator(),
		{Label: a.t("tray.show"), Click: do(a.host.show)},
		{Label: a.t("action.quit"), Click: do(a.host.quit)},
	})
}
