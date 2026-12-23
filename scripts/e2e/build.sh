#!/usr/bin/env bash
# build.sh OUT [--trace]: builds the application. With --trace the result also writes the steps
# of a session, with text, to $PROMPTER_E2E_TRACE. The repository is not changed: the patch
# exists only for the compiler.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd); OUT=$1
cd "$ROOT"; export GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.3}
[ "${2:-}" = --trace ] || exec go build -o "$OUT" ./cmd/prompter
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
sed 's/session.New(cfg, deps(store, log))/session.New(cfg, traced(deps(store, log)))/' cmd/prompter/gui.go >"$T/gui.go"
grep -q traced "$T/gui.go"
cat >"$T/trace.go" <<'X'
package main

import (
	"encoding/json"
	"os"
	"sync"

	"github.com/sevir/prompter/internal/session"
)

func traced(d session.Deps) session.Deps {
	f, err := os.Create(os.Getenv("PROMPTER_E2E_TRACE"))
	if err != nil {
		panic(err)
	}
	var mu sync.Mutex
	d.Trace = func(t session.Trace) {
		mu.Lock()
		defer mu.Unlock()
		fail := ""
		if t.Err != nil {
			fail = t.Err.Error()
		}
		json.NewEncoder(f).Encode(map[string]any{"kind": t.Kind, "id": t.ID, "at": t.At.Seconds(), "silence": t.Silence.Seconds(),
			"wall": float64(t.Wall.UnixMicro()) / 1e6, "text": t.Text, "err": fail})
	}
	return d
}
X
echo "{\"Replace\":{\"$ROOT/cmd/prompter/gui.go\":\"$T/gui.go\",\"$ROOT/cmd/prompter/e2e_trace.go\":\"$T/trace.go\"}}" >"$T/overlay.json"
go build -overlay "$T/overlay.json" -o "$OUT" ./cmd/prompter
