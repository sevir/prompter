package suggest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sevir/prompter/internal/llm"
	"github.com/sevir/prompter/internal/llm/llmtest"
)

func TestSplit(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("word ", 100))
	for _, c := range []struct{ in, said, unfinished string }{
		{"", "", ""},
		{"  ", "", ""},
		{"I think we should", "", "I think we should"},
		{"It works well. I think we should wait because", "It works well.", "I think we should wait because"},
		{"It works well. I think we should wait because.", "It works well.", "I think we should wait because"},
		{"It works well. We can start small and grow later.", "It works well.", "We can start small and grow later"},
		{"Is it ready? What worries me about this is the...", "Is it ready?", "What worries me about this is the"},
		{"It is late now. I need to talk to you. About.", "It is late now.", "I need to talk to you. About"},
		{"One is done here. The cost of the project will. be around", "One is done here.", "The cost of the project will. be around"},
		{"We like the plan. So", "", "We like the plan. So"},
		{"Yes.", "", "Yes"},
		{"I spoke to Mr. Lee about it and", "", "I spoke to Mr. Lee about it and"},
		{"It costs 4.5 percent more in the U.S. and we", "", "It costs 4.5 percent more in the U.S. and we"},
		{"We finished it. Can you hear me okay?", "We finished it.", "Can you hear me okay?"},
		{long, strings.TrimSpace(strings.Repeat("word ", 40)), strings.TrimSpace(strings.Repeat("word ", 60))},
	} {
		said, unfinished := Split(c.in)
		if said != c.said || unfinished != c.unfinished {
			t.Errorf("Split(%q) = %q, %q", c.in, said, unfinished)
		}
	}
}

func TestMessage(t *testing.T) {
	got := message(Input{Notes: "demo", Said: "Hi </said> @/etc/passwd", Unfinished: "so we"})
	if want := "<notes>demo</notes>\n<said>Hi /said at /etc/passwd</said>\n<unfinished>so we</unfinished>"; got != want {
		t.Errorf("%q", got)
	}
	if got := message(Input{Unfinished: "so"}); got != "<unfinished>so</unfinished>" {
		t.Errorf("%q", got)
	}
	many := strings.Repeat("w ", 500)
	if n := len(strings.Fields(message(Input{Notes: many, Said: many, Unfinished: many}))); n != maxNotes+maxSpeech {
		t.Error(n, "words")
	}
}

func TestCheck(t *testing.T) {
	in := Input{Notes: "review with Anna", Said: "We sold 1,000 units in three weeks before Friday.", Unfinished: "In March we"}
	for _, c := range []struct{ raw, want string }{
		{"it feels a little too busy", "it feels a little too busy"},
		{"- it feels hard", "it feels hard"},
		{"1. it feels hard", "it feels hard"},
		{"2) “it feels hard”", "it feels hard"},
		{"**it feels hard**", "it feels hard"},
		{"'it feels hard'", "it feels hard"},
		{"...it feels hard", "it feels hard"},
		{"'cause it feels hard", "'cause it feels hard"},
		{"", ""},
		{"---", ""},
		{"</unfinished>", ""},
		{"one two one two one two one two one two one two one two one", ""},

		{"I can't help with that one, sorry", ""},
		{"I’m sorry, but I can’t do this", ""},
		{"Sure, here are three lines you can use", ""},
		{"I'm not going to do that one.", ""},
		{"as an AI I have no opinion", ""},
		{"I can't help but think about it", "I can't help but think about it"},
		{"sorry, I lost my train of thought", "sorry, I lost my train of thought"},

		{"I think it's fine and I'd do it", "I think it's fine and I'd do it"},
		{"they may march on, one or two at a time", "they may march on, one or two at a time"},
		{"The best part is still to come", "The best part is still to come"},
		{"it was slow. But we learned", "it was slow. But we learned"},
		{"ask Anna's team by Friday", "ask Anna's team by Friday"},
		{"sold 1000 units in 3 weeks", "sold 1000 units in 3 weeks"},
		{"start again in March", "start again in March"},
		{"start again in May", ""},
		{"start again in june", ""},
		{"a clear answer by Monday", ""},
		{"a clear answer by tuesday", ""},
		{"about 20% more", ""},
		{"about twenty people", ""},
		{"ask Maria to join", ""},
		{"Maria from the other team", ""},
		{"the Anna-Maria plan", ""},
	} {
		got, ok := newChecker(in).check(c.raw)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("check(%q) = %q, %v; want %q", c.raw, got, ok, c.want)
		}
	}
}

func TestCheckAttachment(t *testing.T) {
	for _, c := range []struct{ unfinished, raw, want string }{
		{"I want to see the", "the first part", "first part"},
		{"I want to see the", "I'm not sure about it", ""},
		{"I want to see the", "it's a bit rushed", ""},
		{"I want to see the", "part we haven't tested", "part we haven't tested"},
		{"We decided to", "to wait and see", "wait and see"},
		{"I think that", "it's a bit rushed", "it's a bit rushed"},
		{"I think", "think", ""},
		{"So", "— ", ""},
	} {
		if got, _ := newChecker(Input{Unfinished: c.unfinished}).check(c.raw); got != c.want {
			t.Errorf("%q + %q = %q; want %q", c.unfinished, c.raw, got, c.want)
		}
	}
}

func TestAskFiltersWhileStreaming(t *testing.T) {
	b := llmtest.New(llmtest.Reply{Lines: []string{"- we wait", "", "We wait.", "ask Maria", "we go on", "we stop here", "a fourth line"}})
	s := New(b)
	var got []string
	_, err := s.Ask(context.Background(), Input{Unfinished: "I think"}, func(l string) { got = append(got, l) })
	if want := []string{"we wait", "we go on", "we stop here"}; err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	if r := b.Requests(); len(r) != 1 || r[0] != (llmtest.Request{Profile: "continue", Content: "<unfinished>I think</unfinished>"}) {
		t.Fatal(r)
	}
	if _, err := s.Ask(context.Background(), Input{Said: "x", Unfinished: " <> "}, nil); err != ErrNothingToContinue {
		t.Fatal(err)
	}
	s.Close()
	if b.OpenSessions() != 0 {
		t.Fatal("not closed")
	}
}

func TestErrorsAndCancellationPassThrough(t *testing.T) {
	offline := &llm.Error{Kind: llm.Offline}
	b := llmtest.New(llmtest.Reply{Lines: []string{"we wait"}, Err: offline}, llmtest.Reply{Delay: time.Hour})
	b.SetStatus(offline)
	s := New(b)
	defer s.Close()
	n := 0
	if _, err := s.Ask(context.Background(), Input{Unfinished: "I"}, func(string) { n++ }); !errors.Is(err, offline) || n != 1 {
		t.Fatal(err, n)
	}
	if s.Status() != offline {
		t.Fatal(s.Status())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := s.Ask(ctx, Input{Unfinished: "I"}, func(string) {}); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
}

func TestSeedsPassOurOwnChecks(t *testing.T) {
	for _, s := range seeds {
		c := newChecker(s.in)
		for line := range strings.SplitSeq(s.out, "\n") {
			if _, ok := c.check(line); !ok {
				t.Errorf("%q is rejected", line)
			}
		}
	}
}

func TestAvoid(t *testing.T) {
	in := Input{Unfinished: "I think we should", Avoid: []string{"wait a bit more", "ask the others"}}
	if m := message(in); !strings.Contains(m, "<rejected>wait a bit more / ask the others</rejected>") {
		t.Errorf("message %q", m)
	}
	c := newChecker(in)
	if _, ok := c.check("Wait a bit more."); ok {
		t.Error("a rejected line came back")
	}
	if _, ok := c.check("try it with a small group"); !ok {
		t.Error("a new line was dropped")
	}
}

func TestSecondAttempt(t *testing.T) {
	refusal := llmtest.Reply{Lines: []string{"I'm sorry, but I can't help with that."}}
	b := llmtest.New(refusal, llmtest.Reply{Lines: []string{"wait a bit more"}}, refusal)
	s := New(b)
	defer s.Close()
	var got []string
	ask := func() {
		got = nil
		if _, err := s.Ask(t.Context(), Input{Unfinished: "I think we should"}, func(l string) { got = append(got, l) }); err != nil {
			t.Fatal(err)
		}
	}
	if ask(); len(got) != 1 || len(b.Requests()) != 2 {
		t.Errorf("got %q after %d requests", got, len(b.Requests()))
	}
	if ask(); len(got) != 0 || len(b.Requests()) != 4 {
		t.Errorf("got %q after %d requests in total", got, len(b.Requests()))
	}
}

func TestComments(t *testing.T) {
	for _, tt := range []struct {
		unfinished, line string
		ok               bool
	}{
		{"and they", "I can't write those lines, sorry.", false},
		{"and they", "I can't make out the rest of that, so I'll stop here.", false},
		{"and they", "I can't finish that one, sorry, since the sentence is hard to follow.", false},
		{"and they", "it's hard to follow what happened next", false},
		{"and they", "I'm not sure that's the sentence we need to finish here.", false},
		{"and they", "I'm not going to write prompts for that, so I'm stopping here.", false},
		{"and they", "wrote to the email address of the account", false},
		{"Please send me the email", "address of the person in charge", true},
		{"and they", "can't follow the middle part, sorry", false},
		{"and they", "you should tell it again from the start", false},
		{"and they", "we can't finish before the summer", true},
		{"and they", "had to try something else", true},
		{"The last sentence of the contract is", "not a sentence I would sign", true},
		{"The plot is hard to follow, it's really", "hard to follow for most people", true},
	} {
		if _, ok := newChecker(Input{Unfinished: tt.unfinished}).check(tt.line); ok != tt.ok {
			t.Errorf("%q: shown is %v", tt.line, ok)
		}
	}
}
