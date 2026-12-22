package ui

import (
	"strconv"
	"strings"
	"sync"

	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/session"
)

// feed follows the state of the controller and keeps the text of earlier runs. The
// controller starts with an empty text each time, and it restarts when the mode or a device
// changes: without this, a change of settings would delete the text of a meeting.
type feed struct {
	mu   sync.Mutex
	last session.State
	run  int
	// earlier has the text of the finished runs, in order.
	earlier []run
	// cleared hides what the current run had when the user pressed Clear.
	cleared mark
	// drafts are translations of open sentences, kept until the final one arrives.
	drafts map[int]string
}

type run struct {
	id         int
	transcript string
	captions   []session.Caption
	drafts     map[int]string
}

type mark struct{ transcript, captions int }

// observe records a state. Calls must not run at the same time, so read is called with the
// lock held: a state read later is then never replaced by an older one.
func (f *feed) observe(read func() session.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := read()
	if s.Phase == session.Loading && f.last.Phase != session.Loading {
		f.archive()
	}
	if n := len(f.last.Captions); len(s.Captions) > n && f.last.OpenSpanish != "" {
		if f.drafts == nil {
			f.drafts = map[int]string{}
		}
		f.drafts[s.Captions[n].ID] = f.last.OpenSpanish
	}
	f.last = s
}

// archive keeps the text of the run that ended.
func (f *feed) archive() {
	r := f.current()
	if r.transcript != "" || len(r.captions) > 0 {
		f.earlier = append(f.earlier, r)
	}
	f.run++
	f.cleared, f.drafts = mark{}, nil
}

func (f *feed) current() run {
	r := run{id: f.run, drafts: f.drafts}
	if n := f.cleared.transcript; n < len(f.last.Transcript) {
		r.transcript = strings.TrimSpace(strings.ToValidUTF8(f.last.Transcript[n:], ""))
	}
	if n := f.cleared.captions; n < len(f.last.Captions) {
		r.captions = f.last.Captions[n:]
	}
	return r
}

// clear forgets all the text so far. The result brings it back.
func (f *feed) clear() (undo func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	earlier, cleared, run := f.earlier, f.cleared, f.run
	old := f.current()
	f.earlier = nil
	f.cleared = mark{len(f.last.Transcript), len(f.last.Captions)}
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.run == run {
			f.cleared = cleared
		} else { // that run has ended
			earlier = append(earlier[:len(earlier):len(earlier)], old)
		}
		f.earlier = append(earlier[:len(earlier):len(earlier)], f.earlier...)
	}
}

// snapshot is what the views show, computed once for each change.
type snapshot struct {
	session.State
	// Paragraphs are the transcript, divided so that a long one can be shown as a list.
	Paragraphs []paragraph
	// Rows are the captions and, at the end, the open one. Recent has those of this run only.
	Rows, Recent []row
}

type paragraph struct{ Key, Text string }

// row is one caption, or several that were translated together.
type row struct {
	Key      string
	Original string
	Spanish  string
	// Draft means that Spanish can still change.
	Draft bool
	// Pending means that a translation will come.
	Pending bool
	Failed  bool
}

func (f *feed) snapshot() snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := snapshot{State: f.last}
	for _, r := range f.earlier {
		s.Paragraphs = append(s.Paragraphs, paragraphs(r)...)
		s.Rows = append(s.Rows, captionRows(r)...)
	}
	now := f.current()
	s.Paragraphs = append(s.Paragraphs, paragraphs(now)...)
	s.Recent = captionRows(now)
	if s.Open != "" {
		s.Recent = append(s.Recent, openRow(f.last, f.run))
	}
	s.Rows = append(s.Rows, s.Recent...)
	return s
}

func openRow(s session.State, run int) row {
	next := 1
	if n := len(s.Captions); n > 0 {
		next = s.Captions[n-1].ID + 1
	}
	return row{
		Key: rowKey(run, next), Original: s.Open, Spanish: s.OpenSpanish, Draft: true,
		Pending: s.OpenSpanish == "",
	}
}

func rowKey(run, id int) string { return strconv.Itoa(run) + "." + strconv.Itoa(id) }

// captionRows joins the segments that were translated together.
func captionRows(r run) []row {
	var out []row
	var originals []string
	for _, c := range r.captions {
		originals = append(originals, c.Original)
		if c.Joined {
			continue
		}
		x := row{Key: rowKey(r.id, c.ID), Original: strings.Join(originals, " "), Spanish: c.Spanish}
		originals = nil
		switch {
		case !c.Done:
			x.Spanish, x.Draft = r.drafts[c.ID], true
			x.Pending = x.Spanish == ""
		case c.Err != nil:
			x.Failed = true
		}
		out = append(out, x)
	}
	return out
}

// paragraphLength is the length after which a paragraph ends with the next sentence.
const paragraphLength = 280

// paragraphs divides a transcript. A paragraph does not change when text is added after it.
func paragraphs(r run) []paragraph {
	var out []paragraph
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			out = append(out, paragraph{rowKey(r.id, len(out)), text})
		}
	}
	text, from := r.transcript, 0
	for i := 0; i+1 < len(text); i++ {
		n := i - from
		if text[i+1] != ' ' || n < paragraphLength {
			continue
		}
		// Speech recognition can go on for long without a full stop.
		if strings.IndexByte(".?!", text[i]) >= 0 || n > 3*paragraphLength {
			add(text[from : i+1])
			from = i + 1
		}
	}
	add(text[from:])
	return out
}

// text returns the session text for the clipboard or a file.
func (s snapshot) text(mode config.Mode) string {
	var b strings.Builder
	if mode == config.Continue {
		for _, p := range s.Paragraphs {
			b.WriteString(p.Text + "\n\n")
		}
	} else {
		for _, r := range s.Rows {
			if r.Spanish != "" {
				b.WriteString(r.Spanish + "\n")
			}
			b.WriteString(r.Original + "\n\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return strings.TrimSpace(b.String()) + "\n"
}
