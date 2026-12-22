package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sevir/prompter/internal/audio"
	"github.com/sevir/prompter/internal/config"
	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
	"github.com/sevir/prompter/internal/session"
)

const tail = 5 * time.Second // of silence after a file, so that the last answer arrives

// listen runs a session in the terminal. It prints the text, so it is an explicit choice of
// the user and has nothing to do with logging.
func listen(ctx context.Context, args []string, out io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("prompter listen", flag.ContinueOnError)
	file := fs.String("file", "", "transcribe a WAV `file` instead of a device, at normal speed")
	mode := fs.String("mode", string(cfg.Mode), "continue or translate")
	lang := fs.String("lang", cfg.Translate.Language, "spoken language in translate mode")
	source := fs.String("source", cfg.Translate.Source, "system or microphone, in translate mode")
	notes := fs.String("notes", cfg.Continue.Notes, "facts about the situation, in continue mode")
	drafts := fs.Bool("drafts", cfg.Translate.Drafts, "translate unfinished sentences too")
	offline := fs.Bool("offline", false, "transcribe only, without Claude")
	partial := fs.Bool("partial", false, "print each change of the text")
	verbose := fs.Bool("v", false, "print the log")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg.Mode = config.Mode(*mode)
	if !cfg.Mode.Valid() || fs.NArg() > 0 {
		fs.Usage()
		return flag.ErrHelp
	}
	cfg.Translate.Language, cfg.Translate.Source, cfg.Translate.Drafts = *lang, *source, *drafts
	cfg.Continue.Notes = *notes
	cfg.Fix()

	store, err := modelStore()
	if err != nil {
		return err
	}
	if !store.Installed() {
		return fmt.Errorf("the speech models are missing; run: prompter download")
	}
	if !*offline && !cfg.PrivacyAccepted {
		fmt.Fprintln(os.Stderr, "The transcribed text and the notes are sent to Claude. Use --offline to avoid it.")
	}
	log := slog.New(slog.DiscardHandler)
	if *verbose {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	d := deps(store, log)
	if *file != "" {
		d.Source = func(audio.Input, string) audio.Source { return padded{audio.NewWAV(*file, true), tail} }
	}
	if *offline {
		d.Backend = func(config.ClaudeConfig) llm.Backend { return llmtest.New() }
	}
	p := &printer{out: out, partial: *partial, offline: *offline, asked: map[int]time.Time{}}
	d.Trace = p.trace
	ctl := session.New(cfg, d)
	defer ctl.Close()
	defer context.AfterFunc(ctx, ctl.Stop)()
	ctl.Start()
	ctl.Wait()
	p.summary(ctl.State())
	return ctl.State().Err
}

// padded adds silence, in real time, after a source that ends.
type padded struct {
	audio.Source
	length time.Duration
}

func (p padded) Start(ctx context.Context) <-chan audio.Event {
	out := make(chan audio.Event)
	go func() {
		defer close(out)
		send := func(e audio.Event) bool {
			select {
			case out <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		var end time.Duration
		failed := false
		for e := range p.Source.Start(ctx) {
			end = max(end, e.Pos+time.Duration(len(e.Samples))*time.Second/audio.SampleRate)
			failed = failed || e.Status != nil && e.Status.State == audio.Failed
			send(e)
		}
		const step = 20 * time.Millisecond
		t := time.NewTicker(step)
		defer t.Stop()
		for n := time.Duration(0); n < p.length && !failed && ctx.Err() == nil; n += step {
			<-t.C
			send(audio.Event{Pos: end + n, Samples: make([]int16, audio.SampleRate/50)})
		}
	}()
	return out
}

// printer writes the steps of a session with their timing.
type printer struct {
	mu      sync.Mutex
	out     io.Writer
	partial bool
	offline bool // there are no answers to print
	asked   map[int]time.Time
	delays  []time.Duration
}

func (p *printer) trace(t session.Trace) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline && (t.Kind == session.TraceAnswer || t.Kind == session.TraceSpanish) {
		return
	}
	at := fmt.Sprintf("%7.2f", t.At.Seconds())
	ms := func(d time.Duration) time.Duration { return d.Round(time.Millisecond) }
	switch t.Kind {
	case session.TraceText:
		if p.partial {
			fmt.Fprintf(p.out, "%s  text     %s\n", at, t.Text)
		}
	case session.TraceAsk:
		p.asked[t.ID] = t.Wall.Add(-t.Silence) // the moment the speaker stopped
		fmt.Fprintf(p.out, "%s  ask #%d   after %v of silence\n", at, t.ID, ms(t.Silence))
	case session.TraceShow, session.TraceCancel, session.TraceHide, session.TraceWithdraw:
		fmt.Fprintf(p.out, "%s  %s #%d  silence %v\n", at, t.Kind, t.ID, ms(t.Silence))
	case session.TraceLine:
		delay := t.Wall.Sub(p.asked[t.ID])
		fmt.Fprintf(p.out, "         #%d + %v   %s\n", t.ID, ms(delay), t.Text)
	case session.TraceAnswer:
		if t.Err != nil {
			fmt.Fprintf(p.out, "         #%d failed: %v\n", t.ID, t.Err)
		} else if t.Stats.FirstLine > 0 {
			p.delays = append(p.delays, t.Stats.FirstLine)
		}
	case session.TraceSegment:
		p.asked[t.ID] = t.Wall
		fmt.Fprintf(p.out, "%s  [%d] %s\n", at, t.ID, t.Text)
	case session.TraceSpanish, session.TraceDraft:
		if t.Kind == session.TraceDraft {
			fmt.Fprintf(p.out, "         draft: %s\n", t.Text)
			return
		}
		delay := t.Wall.Sub(p.asked[t.ID])
		p.delays = append(p.delays, delay)
		if t.Err != nil {
			fmt.Fprintf(p.out, "         [%d] failed: %v\n", t.ID, t.Err)
			return
		}
		fmt.Fprintf(p.out, "         [%d] + %v   %s\n", t.ID, ms(delay), t.Text)
	}
}

func (p *printer) summary(s session.State) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.Mode == config.Continue {
		fmt.Fprintf(p.out, "\n%s\n", cmp.Or(strings.TrimSpace(s.Transcript), "(no speech)"))
	}
	if n := len(p.delays); n > 0 {
		slices.Sort(p.delays)
		fmt.Fprintf(p.out, "\nClaude, from the request to the first line: median %v, max %v, %d answers\n",
			p.delays[n/2].Round(time.Millisecond), p.delays[n-1].Round(time.Millisecond), n)
	}
}
