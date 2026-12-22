package ui

import (
	"strings"
	"time"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/i18n"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/session"
)

var problemTitles = map[llm.ErrorKind]i18n.Key{
	llm.Missing:       "problem.missing",
	llm.Incompatible:  "problem.incompatible",
	llm.SignedOut:     "problem.signed_out",
	llm.Limited:       "problem.limited",
	llm.Temporary:     "problem.temporary",
	llm.Offline:       "problem.offline",
	llm.Slow:          "problem.slow",
	llm.Misconfigured: "problem.misconfigured",
	llm.Crashed:       "problem.crashed",
}

var problemFixes = map[llm.ErrorKind]i18n.Key{
	llm.Missing:       "problem.missing_fix",
	llm.Incompatible:  "problem.incompatible_fix",
	llm.SignedOut:     "problem.signed_out_fix",
	llm.Limited:       "problem.limited_fix",
	llm.Temporary:     "problem.temporary_fix",
	llm.Offline:       "problem.offline_fix",
	llm.Slow:          "problem.slow_fix",
	llm.Misconfigured: "problem.misconfigured_fix",
	llm.Crashed:       "problem.crashed_fix",
}

// notice is a message about something that does not work. Text is short, for the overlay.
type notice struct {
	Text string
	// Fix says what the user can do.
	Fix string
	// Serious means that nothing works until it is solved.
	Serious bool
}

// claudeNotice explains a problem of Claude.
func claudeNotice(l i18n.Lang, p *llm.Error, now time.Time) notice {
	n := notice{Text: l.T(problemTitles[p.Kind]), Fix: l.T(problemFixes[p.Kind])}
	if p.Kind == llm.Limited && p.ResetsAt.After(now) {
		n.Text = l.T("problem.limited_until", when(l, p.ResetsAt, now))
	}
	return n
}

// when writes a time near now for people.
func when(l i18n.Lang, t, now time.Time) string {
	t = t.In(now.Location())
	if t.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return l.T("time.today", t.Format("15:04"))
	}
	layout := "2/1, 15:04"
	if l == i18n.English {
		layout = "Jan 2, 15:04"
	}
	return l.T("time.other", t.Format(layout))
}

// audioNotice explains a problem of the capture.
func audioNotice(l i18n.Lang, s audio.Status) (notice, bool) {
	switch s.State {
	case audio.DeviceLost:
		return notice{Text: l.T("audio.lost"), Serious: true}, true
	case audio.Stalled:
		return notice{Text: l.T("audio.stalled"), Serious: true}, true
	case audio.Failed:
		return notice{Text: l.T("audio.failed_short"), Fix: oneLine(s.Err), Serious: true}, true
	}
	return notice{}, false
}

// notices lists what does not work now, the most important first.
func notices(l i18n.Lang, s session.State, now time.Time) []notice {
	var out []notice
	if s.Phase == session.Stopped {
		if s.Err != nil {
			text := l.T("status.ended", oneLine(s.Err))
			if s.Audio.State == audio.Failed {
				text = l.T("audio.failed", oneLine(s.Err))
			}
			out = append(out, notice{Text: text, Serious: true})
		}
		return out
	}
	if n, ok := audioNotice(l, s.Audio); ok {
		out = append(out, n)
	} else if s.Late {
		out = append(out, notice{Text: l.T("audio.late"), Fix: l.T("audio.late_fix")})
	}
	if s.Problem != nil {
		out = append(out, claudeNotice(l, s.Problem, now))
	}
	return out
}

// oneLine makes an error fit in a message.
func oneLine(err error) string {
	if err == nil {
		return ""
	}
	r := []rune(strings.Join(strings.Fields(err.Error()), " "))
	if len(r) > 200 {
		r = append(r[:199], '…')
	}
	return string(r)
}
