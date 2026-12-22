package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"regexp"
)

var idRe = regexp.MustCompile(`(msg|req)_[A-Za-z0-9]{10,}`)
var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
var pathRe = regexp.MustCompile(`/(home|tmp|www|run)/[^"\s,]*`)
var portRe = regexp.MustCompile(`127\.0\.0\.1:\d+`)

// sanitize copies a raw stream to stdout without ids, account data, paths and dates.
// usage: sanitize <raw.jsonl> [turns to skip] [turns to keep]
func init() {
	cmds["sanitize"] = func(a []string) {
		skip, keep := 0, 1
		if len(a) > 2 {
			json.Unmarshal([]byte(a[1]), &skip)
			json.Unmarshal([]byte(a[2]), &keep)
		}
		f, err := os.Open(a[0])
		must(err)
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<24)
		turn := 0
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			if turn >= skip && turn < skip+keep {
				scrub(m)
				var b bytes.Buffer
				e := json.NewEncoder(&b)
				e.SetEscapeHTML(false)
				e.Encode(m)
				s := idRe.ReplaceAllString(b.String(), "${1}_EXAMPLE")
				s = uuidRe.ReplaceAllString(s, "00000000-0000-4000-8000-000000000000")
				s = pathRe.ReplaceAllString(s, "/example/path")
				os.Stdout.WriteString(portRe.ReplaceAllString(s, "127.0.0.1:0"))
			}
			if m["type"] == "result" {
				turn++
			}
		}
	}
}

func scrub(m map[string]any) {
	if m["type"] == "control_response" {
		if r, ok := m["response"].(map[string]any); ok {
			if body, ok := r["response"].(map[string]any); ok && body["account"] != nil {
				r["response"] = map[string]any{"REMOVED": "initialize answer: commands, models, account"}
			}
		}
	}
	for k, v := range m {
		switch {
		case k == "timestamp" || k == "written_at":
			m[k] = "2026-01-01T00:00:00.000Z"
		case k == "resetsAt" || k == "resets_at":
			m[k] = 1767225600
		case k == "utilization":
			m[k] = 0.5
		case k == "usageScopes" || k == "signature" || k == "overageDisabledReason":
			m[k] = "REMOVED"
		case k == "plugins" || k == "agents":
			m[k] = []any{}
		default:
			walk(v)
		}
	}
}

func walk(v any) {
	switch x := v.(type) {
	case map[string]any:
		scrub(x)
	case []any:
		for _, y := range x {
			walk(y)
		}
	}
}
