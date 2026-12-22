// Package model downloads and verifies the speech models.
package model

import (
	"archive/tar"
	"cmp"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Asset is one download with a pinned checksum.
type Asset struct {
	// Dir is the folder created for it under Store.Dir.
	Dir    string
	URL    string
	SHA256 string
	Size   int64 // of the download
	// Files are the names to keep. A .tar.bz2 archive can have them under one folder; any
	// other download is stored as the only file.
	Files []string
	// Sizes has the size of each file, to notice one that was cut by a power failure: the
	// speech library ends the program when it reads such a file.
	Sizes map[string]int64
	// Unpacked is the total size of Files, to check the free space.
	Unpacked int64
}

func (a Asset) archive() bool { return strings.HasSuffix(a.URL, ".tar.bz2") }

// Store is a set of assets in a directory.
type Store struct {
	Dir    string
	Assets []Asset
	// Client is used for downloads; nil means one without a total time limit.
	Client *http.Client
	// Stall ends an attempt that receives nothing for this time; default 30 s.
	Stall time.Duration
	// Pause is the wait before each new attempt; default 2 s.
	Pause time.Duration
}

const attempts = 4

// Errors that need an explanation.
var (
	ErrChecksum = errors.New("the downloaded file is damaged or has changed")
	ErrNoSpace  = errors.New("not enough free disk space")
	ErrBusy     = errors.New("another download is in progress")
)

// DefaultDir returns the folder for models in the user's data directory.
func DefaultDir() (string, error) {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "prompter", "models"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "prompter", "models"), nil
}

// Path returns the location of a file of an asset.
func (s *Store) Path(dir, file string) string { return filepath.Join(s.Dir, dir, file) }

// Installed reports whether every file is present and complete. Folders appear only after they have
// been verified, so there is no need to read the files again.
func (s *Store) Installed() bool {
	for _, a := range s.Assets {
		if !s.has(a) {
			return false
		}
	}
	return true
}

func (s *Store) has(a Asset) bool {
	for _, f := range a.Files {
		if fi, err := os.Stat(s.Path(a.Dir, f)); err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return false
		} else if want, ok := a.Sizes[f]; ok && fi.Size() != want {
			return false
		}
	}
	return true
}

// Size returns the number of bytes that Download would transfer for a new installation.
func (s *Store) Size() int64 {
	var n int64
	for _, a := range s.Assets {
		n += a.Size
	}
	return n
}

// Download gets what is missing. An interrupted download continues where it stopped.
// progress can be nil; it is called from the calling goroutine.
func (s *Store) Download(ctx context.Context, progress func(done, total int64)) error {
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(s.Dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return ErrBusy
	}
	old, _ := filepath.Glob(filepath.Join(s.Dir, ".unpack-*")) // from a program that was killed
	for _, dir := range old {
		os.RemoveAll(dir)
	}
	if err := s.checkSpace(); err != nil {
		return err
	}
	var before int64
	for _, a := range s.Assets {
		if !s.has(a) {
			err := s.install(ctx, a, func(n int64) { progress(before+n, s.Size()) })
			if err != nil {
				return fmt.Errorf("%s: %w", a.Dir, err)
			}
		}
		before += a.Size
		progress(before, s.Size())
	}
	return nil
}

func (s *Store) checkSpace() error {
	var need int64
	for _, a := range s.Assets {
		if s.has(a) {
			continue
		}
		need += a.Size + a.Unpacked
		if fi, err := os.Stat(s.partial(a)); err == nil {
			need -= fi.Size()
		}
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(s.Dir, &fs); err != nil {
		return nil // cannot tell: let the download find out
	}
	if free := int64(fs.Bavail) * fs.Bsize; free < need {
		return fmt.Errorf("%w: %d MB needed, %d MB free", ErrNoSpace, need>>20, free>>20)
	}
	return nil
}

func (s *Store) partial(a Asset) string { return filepath.Join(s.Dir, "."+a.SHA256+".part") }

func (s *Store) install(ctx context.Context, a Asset, progress func(int64)) error {
	part := s.partial(a)
	for i := 0; ; i++ {
		err := s.fetch(ctx, a, part, progress)
		if err == nil {
			break
		}
		var status httpError
		permanent := errors.As(err, &status) && status < 500 && status != http.StatusTooManyRequests ||
			errors.Is(err, syscall.ENOSPC)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if permanent || i+1 == attempts {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(cmp.Or(s.Pause, 2*time.Second)):
		}
	}
	if err := verify(ctx, part, a.SHA256); err != nil {
		if errors.Is(err, ErrChecksum) {
			os.Remove(part) // continuing it would fail again
		}
		return err
	}
	tmp, err := os.MkdirTemp(s.Dir, ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if a.archive() {
		err = unpack(ctx, part, tmp, a.Files)
	} else {
		err = os.Rename(part, filepath.Join(tmp, a.Files[0]))
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	final := filepath.Join(s.Dir, a.Dir)
	if err := os.RemoveAll(final); err != nil { // incomplete, because has(a) is false
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	os.Remove(part)
	return nil
}

type httpError int

func (e httpError) Error() string { return "server answered " + strconv.Itoa(int(e)) }

// fetch downloads into part, after the bytes that it has already.
func (s *Store) fetch(ctx context.Context, a Asset, part string, progress func(int64)) error {
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	have, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if have == a.Size {
		return nil
	}
	if have > a.Size {
		have = 0
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	limit := cmp.Or(s.Stall, 30*time.Second)
	stall := time.AfterFunc(limit, func() { cancel(errors.New("the download stopped")) })
	defer stall.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "prompter")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return cmp.Or(context.Cause(ctx), err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPartialContent &&
		strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", have)):
	case resp.StatusCode == http.StatusOK:
		have = 0 // the server ignored the range
	default:
		return httpError(resp.StatusCode)
	}
	if err := f.Truncate(have); err != nil {
		return err
	}
	if _, err := f.Seek(have, io.SeekStart); err != nil {
		return err
	}
	// One byte more than expected is enough to know that the file is wrong.
	body := io.LimitReader(resp.Body, a.Size-have+1)
	buf := make([]byte, 256<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			stall.Reset(limit)
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			have += int64(n)
			progress(min(have, a.Size))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return cmp.Or(context.Cause(ctx), err)
		}
	}
	if have < a.Size {
		return io.ErrUnexpectedEOF
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

// ctxReader stops a long copy when the context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func verify(ctx context.Context, name, want string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, ctxReader{ctx, f}); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return ErrChecksum
	}
	return nil
}

// unpack extracts only the files asked for, by base name, so no path in the archive is used.
func unpack(ctx context.Context, archive, dir string, files []string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	missing := map[string]bool{}
	for _, n := range files {
		missing[n] = true
	}
	r := tar.NewReader(bzip2.NewReader(ctxReader{ctx, f}))
	for len(missing) > 0 {
		h, err := r.Next()
		if err == io.EOF {
			return fmt.Errorf("the archive lacks %d files", len(missing))
		}
		if err != nil {
			return err
		}
		name := path.Base(h.Name)
		if h.Typeflag != tar.TypeReg || !missing[name] || strings.Count(path.Clean(h.Name), "/") > 1 {
			continue
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, r); err != nil {
			out.Close()
			return err
		}
		if err := out.Sync(); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		delete(missing, name)
	}
	return nil
}
