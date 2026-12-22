package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// store serves testdata/model.tar.bz2 (m/a.bin, m/b.txt, m/sub/deep/a.bin, ../evil) and a plain file.
func store(t *testing.T, h http.HandlerFunc) (*Store, []byte) {
	t.Helper()
	archive, err := os.ReadFile("testdata/model.tar.bz2")
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte(strings.Repeat("vad", 1000))
	files := map[string][]byte{"/model.tar.bz2": archive, "/vad.onnx": plain}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h != nil {
			h(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(files[r.URL.Path])))
	}))
	t.Cleanup(srv.Close)
	return &Store{Dir: filepath.Join(t.TempDir(), "models"), Pause: time.Millisecond, Assets: []Asset{
		{Dir: "asr", URL: srv.URL + "/model.tar.bz2", SHA256: sum(archive), Size: int64(len(archive)), Files: []string{"a.bin", "b.txt"}},
		{Dir: "vad", URL: srv.URL + "/vad.onnx", SHA256: sum(plain), Size: int64(len(plain)), Files: []string{"vad.onnx"}},
	}}, archive
}

func leftovers(t *testing.T, s *Store) []string {
	m, err := filepath.Glob(filepath.Join(s.Dir, ".[^l]*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDownload(t *testing.T) {
	s, _ := store(t, nil)
	if s.Installed() {
		t.Fatal("installed before the download")
	}
	var last, total int64
	if err := s.Download(t.Context(), func(d, n int64) {
		if d < last {
			t.Errorf("progress went back from %d to %d", last, d)
		}
		last, total = d, n
	}); err != nil {
		t.Fatal(err)
	}
	if last != s.Size() || total != s.Size() {
		t.Errorf("progress ended at %d of %d", last, total)
	}
	if b, _ := os.ReadFile(s.Path("asr", "a.bin")); string(b) != "top\n" || !s.Installed() {
		t.Errorf("a.bin = %q, installed %v", b, s.Installed())
	}
	if l := leftovers(t, s); len(l) > 0 {
		t.Errorf("left: %v", l)
	}
	os.Remove(s.Path("asr", "b.txt"))
	if s.Installed() {
		t.Error("installed without a file")
	}
	if err := s.Download(t.Context(), nil); err != nil || !s.Installed() {
		t.Errorf("repair: %v", err)
	}
}

func TestResume(t *testing.T) {
	var ranges []string
	var s *Store
	var archive []byte
	s, archive = store(t, func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if len(ranges) == 1 { // the connection breaks in the middle
			w.Header().Set("Content-Length", "999999")
			w.Write(archive[:50])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(archive)))
	})
	s.Assets = s.Assets[:1]
	if err := s.Download(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 2 || ranges[1] != "bytes=50-" {
		t.Errorf("ranges %q", ranges)
	}
}

func TestFailures(t *testing.T) {
	t.Run("checksum", func(t *testing.T) {
		s, _ := store(t, nil)
		s.Assets[0].SHA256 = sum(nil)
		if err := s.Download(t.Context(), nil); !errors.Is(err, ErrChecksum) {
			t.Errorf("got %v", err)
		}
		if l := leftovers(t, s); len(l) > 0 {
			t.Errorf("left: %v", l)
		}
	})
	t.Run("not found is not retried", func(t *testing.T) {
		var n atomic.Int32
		s, _ := store(t, func(w http.ResponseWriter, r *http.Request) { n.Add(1); http.NotFound(w, r) })
		if err := s.Download(t.Context(), nil); err == nil || n.Load() != 1 {
			t.Errorf("got %v after %d requests", err, n.Load())
		}
	})
	t.Run("stall", func(t *testing.T) {
		s, _ := store(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		s.Stall = 20 * time.Millisecond
		if err := s.Download(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "stopped") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		s, _ := store(t, func(w http.ResponseWriter, r *http.Request) { cancel(); <-r.Context().Done() })
		if err := s.Download(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("space", func(t *testing.T) {
		s, _ := store(t, nil)
		s.Assets[0].Unpacked = 1 << 60
		if err := s.Download(t.Context(), nil); !errors.Is(err, ErrNoSpace) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		s, _ := store(t, nil)
		s.Assets[0].Files = append(s.Assets[0].Files, "c.bin")
		if err := s.Download(t.Context(), nil); err == nil || s.Installed() {
			t.Errorf("got %v", err)
		}
	})
}
