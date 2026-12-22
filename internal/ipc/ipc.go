// Package ipc lets the client commands (prompter toggle, prompter suggest, ...) control the
// running application through a Unix socket. One JSON request and one JSON reply per
// connection. Replies never contain transcript text.
package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	// Changing the mode waits for the last translation, the devices and perhaps the load of
	// a model from a slow disk.
	timeout    = 20 * time.Second
	sendTime   = time.Second // for a client to write its request
	maxMessage = 4096
)

// ErrNotRunning means that no application is listening.
var ErrNotRunning = errors.New("prompter is not running")

// ErrRunning means that another application already owns the socket.
var ErrRunning = errors.New("prompter is already running")

// Request is a command with an optional argument.
type Request struct {
	Command string `json:"command"`
	Arg     string `json:"arg,omitempty"`
}

// Reply is the answer. Error is empty on success.
type Reply struct {
	Error string `json:"error,omitempty"`
	Text  string `json:"text,omitempty"`
}

// Path returns the socket location, in the user's private runtime directory.
func Path() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	return filepath.Join(dir, "prompter.sock"), nil
}

// Server accepts commands until it is closed.
type Server struct {
	ln   *net.UnixListener
	lock *os.File
	wg   sync.WaitGroup
}

// Listen creates the socket and calls handle for each request, possibly concurrently.
// A lock file decides who owns the socket, so a socket left by a crash is replaced safely.
func Listen(path string, handle func(Request) Reply) (*Server, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		lock.Close()
		return nil, err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		lock.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		lock.Close()
		return nil, err
	}
	s := &Server{ln: ln, lock: lock}
	s.wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Go(func() { serve(c, handle) })
		}
	})
	return s, nil
}

func serve(c net.Conn, handle func(Request) Reply) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(sendTime))
	var req Request
	if err := json.NewDecoder(io.LimitReader(c, maxMessage)).Decode(&req); err != nil {
		json.NewEncoder(c).Encode(Reply{Error: "bad request"})
		return
	}
	r := handle(req)
	c.SetWriteDeadline(time.Now().Add(sendTime))
	json.NewEncoder(c).Encode(r)
}

// Close removes the socket and waits for the requests in progress.
func (s *Server) Close() error {
	err := s.ln.Close() // also unlinks the socket
	s.wg.Wait()
	s.lock.Close()
	return err
}

// Call sends one request to the running application.
func Call(ctx context.Context, path string, req Request) (Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return Reply{}, ErrNotRunning
	}
	if err != nil {
		return Reply{}, err
	}
	defer c.Close()
	dl, _ := ctx.Deadline()
	c.SetDeadline(dl)
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return Reply{}, err
	}
	var r Reply
	if err := json.NewDecoder(io.LimitReader(c, 16*maxMessage)).Decode(&r); err != nil {
		return Reply{}, fmt.Errorf("no answer: %w", err)
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}
