package model

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTruncatedFileIsNotInstalled(t *testing.T) {
	s := &Store{Dir: t.TempDir(), Assets: []Asset{{Dir: "asr", Files: []string{"a.bin"}, Sizes: map[string]int64{"a.bin": 10}}}}
	os.Mkdir(filepath.Join(s.Dir, "asr"), 0o755)
	for size, want := range map[int]bool{4: false, 10: true} {
		if err := os.WriteFile(s.Path("asr", "a.bin"), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		if s.Installed() != want {
			t.Errorf("%d bytes: installed is not %v", size, want)
		}
	}
}
