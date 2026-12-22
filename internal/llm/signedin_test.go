package llm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignedIn(t *testing.T) {
	for _, tt := range []struct {
		name, script string
		in           bool
		kind         ErrorKind
	}{
		{"yes", `echo '{"loggedIn": true, "email": "someone@example.com"}'`, true, 0},
		{"no", `echo '{"loggedIn": false}'; exit 1`, false, 0},
		{"old CLI", `echo 'unknown command, someone@example.com' >&2; exit 1`, false, Incompatible},
		{"no field", `echo '{"email": "someone@example.com"}'`, false, Incompatible},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "claude")
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			in, err := SignedIn(t.Context(), path, "")
			var e *Error
			if in != tt.in || errors.As(err, &e) != (tt.kind != 0) || e != nil && e.Kind != tt.kind {
				t.Errorf("got %v, %v", in, err)
			}
			if err != nil && strings.Contains(err.Error(), "example.com") {
				t.Errorf("account data in %q", err)
			}
		})
	}
	var e *Error
	if _, err := SignedIn(t.Context(), "/nonexistent/claude", ""); !errors.As(err, &e) || e.Kind != Missing {
		t.Errorf("missing: %v", err)
	}
}
