package llmtest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sevir/prompter/internal/llm"
)

func TestScript(t *testing.T) {
	limited := &llm.Error{Kind: llm.Limited}
	b := New(Reply{Lines: []string{"a", "b"}}, Reply{Err: limited})
	s := b.Open(llm.Profile{Name: "p"})
	var got []string
	add := func(l string) { got = append(got, l) }
	if _, err := s.Ask(context.Background(), "one", add); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatal(got, err)
	}
	for range 2 {
		if _, err := s.Ask(context.Background(), "two", add); !errors.Is(err, limited) {
			t.Fatal(err)
		}
	}
	want := []Request{{"p", "one"}, {"p", "two"}, {"p", "two"}}
	if !slices.Equal(b.Requests(), want) {
		t.Fatal(b.Requests())
	}
	s.Close()
	s.Close()
	if n := b.OpenSessions(); n != 0 {
		t.Fatal(n)
	}
}

func TestNewAskCancelsPrevious(t *testing.T) {
	b := New(Reply{Lines: []string{"late"}, Delay: time.Hour}, Reply{Lines: []string{"now"}})
	s := b.Open(llm.Profile{})
	defer s.Close()
	first := make(chan error)
	go func() {
		_, err := s.Ask(context.Background(), "1", func(string) { t.Error("late line") })
		first <- err
	}()
	for len(b.Requests()) == 0 {
		time.Sleep(time.Millisecond)
	}
	if _, err := s.Ask(context.Background(), "2", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if err := <-first; err != context.Canceled {
		t.Fatal(err)
	}
}
