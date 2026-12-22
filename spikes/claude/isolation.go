package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// isolation [text] shows, against the fake API, what the CLI adds to a request.
// usage: isolation <envs comma> <args comma> <text>
func init() {
	// rss prints the resident memory of one idle, initialised process.
	cmds["rss"] = func(a []string) {
		p, err := Start(baseOpts("SYSTEM PROMPT"))
		must(err)
		p.Warm()
		time.Sleep(3 * time.Second)
		b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.cmd.Process.Pid))
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "VmRSS") || strings.HasPrefix(l, "VmHWM") || strings.HasPrefix(l, "Threads") {
				fmt.Println(l)
			}
		}
		t := time.Now()
		p.Close()
		fmt.Println("closing stdin: exited after", time.Since(t).Milliseconds(), "ms", exitInfo(p))
	}
	// seed tries to place invented example turns in the history through stdin.
	cmds["seed"] = func(a []string) {
		f := startFake("ok")
		o := baseOpts("SYSTEM PROMPT")
		o.Env = append(o.Env, f.env()...)
		p, err := Start(o)
		must(err)
		p.Warm()
		for i := range 2 {
			must(p.Seed(fmt.Sprintf("SEED QUESTION %d", i), fmt.Sprintf("SEED ANSWER %d", i)))
		}
		time.Sleep(500 * time.Millisecond)
		r := p.Ask("REAL QUESTION", nil)
		fmt.Println(strings.Join(r.Log, "\n"), r.Err)
		p.Close()
		close(f.Bodies)
		for b := range f.Bodies {
			j, _ := json.MarshalIndent(b["messages"], "", " ")
			fmt.Printf("MESSAGES %.3000s\n", j)
		}
	}
	cmds["isolation"] = func(a []string) {
		f := startFake("ok")
		o := Options{Model: "claude-haiku-5-5", Effort: "low", System: "SYSTEM PROMPT", Env: f.env()}
		if a[0] != "" {
			o.Env = append(o.Env, strings.Split(a[0], ",")...)
		}
		if a[1] != "" {
			o.Args = strings.Split(a[1], ",")
		}
		p, err := Start(o)
		must(err)
		for _, text := range a[2:] {
			r := p.Ask(text, func(e Event, _ *Reply) {
				if e.Subtype == "init" {
					var m map[string]any
					json.Unmarshal(e.Raw, &m)
					for _, k := range []string{"tools", "mcp_servers", "messaging_socket_path", "slash_commands", "skills", "plugins", "agents", "memory_paths", "apiKeySource"} {
						b, _ := json.Marshal(m[k])
						fmt.Printf("init.%s = %.200s\n", k, b)
					}
				}
			})
			fmt.Printf("ASK %q -> %q err=%v\n%s\n", text, r.Text, r.Err, strings.Join(r.Log, "\n"))
			if r.Res != nil {
				fmt.Printf("result=%q is_error=%v\n", r.Res.Result, r.Res.IsError)
			}
		}
		time.Sleep(500 * time.Millisecond)
		p.Close()
		close(f.Bodies)
		for b := range f.Bodies {
			delete(b, "metadata")
			j, _ := json.MarshalIndent(b, "", " ")
			fmt.Printf("REQUEST BODY\n%s\n", j)
		}
		close(f.Paths)
		for x := range f.Paths {
			fmt.Println("PATH", x)
		}
	}
}
