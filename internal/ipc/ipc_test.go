package ipc

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func echo(r Request) Reply {
	if r.Command == "fail" {
		return Reply{Error: "no"}
	}
	return Reply{Text: r.Command + ":" + r.Arg}
}

func TestCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sock")
	if _, err := Call(t.Context(), path, Request{Command: "x"}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("without a server: %v", err)
	}
	s, err := Listen(path, echo)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if r, err := Call(t.Context(), path, Request{"mode", "translate"}); err != nil || r.Text != "mode:translate" {
		t.Errorf("got %+v, %v", r, err)
	}
	if _, err := Call(t.Context(), path, Request{Command: "fail"}); err == nil || err.Error() != "no" {
		t.Errorf("got %v", err)
	}
	if _, err := Listen(path, echo); !errors.Is(err, ErrRunning) {
		t.Errorf("second server: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	if _, err := Call(t.Context(), path, Request{Command: "x"}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("after close: %v", err)
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	ln.Close()
	if _, err := Call(t.Context(), path, Request{Command: "x"}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("stale socket: %v", err)
	}
	s, err := Listen(path, echo)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}
