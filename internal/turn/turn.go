// Package turn decides when a speaker has stopped to think and what to do about it.
//
// It is pure logic. Time is the position in the audio stream, given by the caller, so
// the same input always produces the same actions and tests need no clock.
package turn

import "time"

// Config holds the pause thresholds. Use DefaultConfig as the starting point.
type Config struct {
	// Ask is the silence after which suggestions are requested, without showing anything.
	Ask time.Duration
	// Show is the silence after which suggestions become visible.
	Show time.Duration
	// ShowUnfinished replaces Show when the text clearly stops mid-sentence.
	ShowUnfinished time.Duration
	// ShowFinished replaces Show when the text looks like a complete sentence.
	ShowFinished time.Duration
	// MinWords is the number of words needed before an automatic request.
	MinWords int
	// FadeWords is the number of new words after which visible suggestions go away.
	FadeWords int
	// ManualOnly disables automatic requests. Suggest still works.
	ManualOnly bool
}

// DefaultConfig returns the thresholds proposed in docs/01-analysis.md.
func DefaultConfig() Config {
	return Config{
		Ask:            350 * time.Millisecond,
		Show:           900 * time.Millisecond,
		ShowUnfinished: 700 * time.Millisecond,
		ShowFinished:   1600 * time.Millisecond,
		MinWords:       3,
		FadeWords:      4,
	}
}

// Kind identifies an Action.
type Kind int

const (
	// Ask requests suggestions for Action.Text.
	Ask Kind = iota + 1
	// Show makes the answer to request ID visible, including lines still arriving.
	Show
	// Cancel drops request ID: its answer is no longer useful and was never shown.
	Cancel
	// Hide removes the visible answer to request ID.
	Hide
	// Withdraw stops showing request ID, but its answer can still be shown later.
	Withdraw
)

func (k Kind) String() string {
	switch k {
	case Ask:
		return "ask"
	case Show:
		return "show"
	case Cancel:
		return "cancel"
	case Hide:
		return "hide"
	case Withdraw:
		return "withdraw"
	}
	return "unknown"
}

// Action is something the caller must do. Actions are returned in order.
type Action struct {
	Kind Kind
	ID   int
	// At is the audio time at which the action was decided.
	At time.Duration
	// Silence is the time since the last speech.
	Silence time.Duration
	// Text is the transcript to continue. Set for Ask only.
	Text string
}

type request struct {
	id   int
	key  string // normalised text the request was made for
	live bool
	// failed means that the answer came without suggestions.
	failed bool
	// manual means that the user asked to see it.
	manual bool
}

// Detector turns speech activity and transcript updates into actions.
// It is not safe for concurrent use.
type Detector struct {
	cfg Config

	speaking   bool
	silentFrom time.Duration
	text       string
	key        string
	words      int

	nextID  int
	pending request // asked, not visible yet
	visible request
	// shownWords is the word count when the visible answer was requested.
	shownWords int
	// dismissed is the text for which the user closed the suggestions.
	dismissed string
}

// New returns a Detector.
func New(cfg Config) *Detector { return &Detector{cfg: cfg} }

// SetConfig changes the thresholds. It applies from the next event.
func (d *Detector) SetConfig(cfg Config) { d.cfg = cfg }

// Speech reports that voice activity changed. When speech ends, at must be the end of the
// voiced audio, not the later moment at which the detector noticed.
func (d *Detector) Speech(at time.Duration, active bool) {
	if d.speaking && !active {
		d.silentFrom = at
	}
	d.speaking = active
}

// Text reports the whole transcript so far.
func (d *Detector) Text(at time.Duration, text string) []Action {
	d.text = text
	key := Normalize(text)
	if key == d.key {
		return nil
	}
	d.key = key
	d.words = WordCount(key)

	var out []Action
	if d.pending.live && d.pending.key != key {
		out = append(out, d.action(Cancel, d.pending.id, at))
		d.pending = request{}
	}
	if d.visible.live && d.words-d.shownWords >= d.cfg.FadeWords {
		out = append(out, d.action(Hide, d.visible.id, at))
		d.visible = request{}
	}
	return out
}

// Tick advances time. Call it often (every audio chunk).
func (d *Detector) Tick(at time.Duration) []Action {
	if d.speaking || d.cfg.ManualOnly || d.key == "" || d.words < d.cfg.MinWords {
		return nil
	}
	if d.key == d.dismissed || (d.visible.live && d.visible.key == d.key) {
		return nil
	}
	var out []Action
	silence := at - d.silentFrom
	if !d.pending.live && silence >= d.cfg.Ask {
		out = append(out, d.ask(at))
	}
	if d.pending.live && silence >= d.showAfter() {
		out = append(out, d.show(at)...)
	}
	return out
}

// Suggest asks for suggestions at once and shows them as they arrive.
func (d *Detector) Suggest(at time.Duration) []Action {
	if d.key == "" {
		return nil
	}
	d.dismissed = ""
	if d.visible.live && d.visible.key == d.key {
		// The user wants different ones.
		d.shownWords = d.words
	}
	var out []Action
	if d.pending.live && d.pending.failed {
		out = append(out, d.action(Cancel, d.pending.id, at))
		d.pending = request{}
	}
	if !d.pending.live {
		out = append(out, d.ask(at))
	}
	d.pending.manual = true
	return append(out, d.show(at)...)
}

// Withdraw takes back a visible answer that has no suggestions yet, because the speaker went
// on: they would appear in the middle of the next words. It is pending again, so it can be
// shown if there was no speech after all. It does nothing when the user asked for the answer.
func (d *Detector) Withdraw(at time.Duration) []Action {
	if !d.visible.live || d.visible.manual {
		return nil
	}
	if d.pending.live || d.visible.key != d.key {
		a := d.action(Hide, d.visible.id, at)
		d.visible = request{}
		return []Action{a}
	}
	d.pending, d.visible = d.visible, request{}
	return []Action{d.action(Withdraw, d.pending.id, at)}
}

// Failed reports that the answer to request id has no suggestions. The next Suggest then
// asks again. There is no automatic request for the same text.
func (d *Detector) Failed(id int) {
	if d.pending.id == id {
		d.pending.failed = true
	}
}

// Dismiss hides the suggestions and does not show new ones until there is new text.
func (d *Detector) Dismiss(at time.Duration) []Action {
	var out []Action
	if d.pending.live {
		out = append(out, d.action(Cancel, d.pending.id, at))
		d.pending = request{}
	}
	if d.visible.live {
		out = append(out, d.action(Hide, d.visible.id, at))
		d.visible = request{}
	}
	d.dismissed = d.key
	return out
}

func (d *Detector) showAfter() time.Duration {
	show := d.cfg.Show
	switch Ending(d.text) {
	case Unfinished:
		show = d.cfg.ShowUnfinished
	case Finished:
		show = d.cfg.ShowFinished
	}
	return max(show, d.cfg.Ask)
}

func (d *Detector) ask(at time.Duration) Action {
	d.nextID++
	d.pending = request{id: d.nextID, key: d.key, live: true}
	a := d.action(Ask, d.nextID, at)
	a.Text = d.text
	return a
}

func (d *Detector) show(at time.Duration) []Action {
	var out []Action
	if d.visible.live {
		out = append(out, d.action(Hide, d.visible.id, at))
	}
	d.visible = d.pending
	d.shownWords = d.words
	d.pending = request{}
	return append(out, d.action(Show, d.visible.id, at))
}

func (d *Detector) action(k Kind, id int, at time.Duration) Action {
	a := Action{Kind: k, ID: id, At: at}
	if !d.speaking {
		a.Silence = at - d.silentFrom
	}
	return a
}
