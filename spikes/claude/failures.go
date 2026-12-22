package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// safeEnv and safeArgs are the recommended additions to the documented command.
var safeEnv = []string{
	"CLAUDE_CODE_DISABLE_ATTACHMENTS=1", // @path in a transcript would otherwise be read from disk
	"CLAUDE_CODE_DISABLE_CLAUDE_MDS=1",
	"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	"CLAUDE_CODE_DISABLE_ULTRATHINK=1", // the word in a transcript would raise the effort
	"DISABLE_AUTOUPDATER=1",
	"CLAUDE_CODE_MAX_RETRIES=1",
}
var safeArgs = []string{
	"--settings", `{"crossSessionInbound":"refuse"}`, // other local Claude sessions could start a turn here
	"--disable-slash-commands", // dropped when /clear is used
}

func baseOpts(system string) Options {
	return Options{Bin: "claude", Model: "claude-haiku-5-5", Effort: "low", System: system,
		Env: append([]string{}, safeEnv...), Args: append([]string{}, safeArgs...)}
}

func exitInfo(p *Proc) string {
	select {
	case <-p.exited:
		var ee *exec.ExitError
		if errors.As(p.ExitErr, &ee) {
			ws := ee.Sys().(syscall.WaitStatus)
			return fmt.Sprintf("exit=%d signal=%v at=%dms", ee.ExitCode(), ws.Signal(), p.ExitAt.Sub(p.Started).Milliseconds())
		}
		return fmt.Sprintf("exit=0 at=%dms", p.ExitAt.Sub(p.Started).Milliseconds())
	case <-time.After(1500 * time.Millisecond):
		return "still alive 1.5s after the answer"
	}
}

func failCase(name string, o Options, onEvent func(*Proc, Event, *Reply)) {
	fmt.Printf("\n### %s\n", name)
	t0 := time.Now()
	if os.Getenv("TEE_DIR") != "" {
		o.Tee = filepath.Join(os.Getenv("TEE_DIR"), strings.NewReplacer(" ", "_", "(", "", ")", "", ",", "").Replace(name)+".jsonl")
	}
	p, err := Start(o)
	if err != nil {
		fmt.Printf("start error after %s: %v (ErrNotFound=%v)\n", time.Since(t0), err, errors.Is(err, exec.ErrNotFound))
		return
	}
	guard := time.AfterFunc(45*time.Second, func() { fmt.Println("(guard: killed after 45 s)"); syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) })
	defer guard.Stop()
	r := p.Ask("<unfinished>I think we should wait because</unfinished>", func(e Event, r *Reply) {
		if e.Type == "assistant" || e.Type == "result" || e.Subtype == "api_retry" {
			fmt.Printf("  %.900s\n", e.Raw)
		}
		if onEvent != nil {
			onEvent(p, e, r)
		}
	})
	fmt.Printf("done=%dms text=%q err=%v\n%s\n", r.Done.Milliseconds(), r.Text, r.Err, strings.Join(r.Log, "\n"))
	fmt.Println("process:", exitInfo(p), "| stderr:", strings.TrimSpace(p.Stderr.String()))
	p.Close()
	fmt.Println("after close:", exitInfo(p))
}

func init() {
	cmds["failures"] = func(a []string) {
		want := func(n string) bool { return len(a) == 0 || strings.Contains(" "+strings.Join(a, " ")+" ", " "+n+" ") }
		sys := "Continue the sentence with three short lines."
		if want("missing") {
			o := baseOpts(sys)
			o.Bin = "claude-does-not-exist"
			failCase("missing binary", o, nil)
		}
		if want("noauth") {
			d, _ := os.MkdirTemp("", "empty-config-")
			o := baseOpts(sys)
			o.Env = append(o.Env, "CLAUDE_CONFIG_DIR="+d)
			failCase("unauthenticated (empty CLAUDE_CONFIG_DIR)", o, nil)
		}
		if want("model") {
			o := baseOpts(sys)
			o.Model = "claude-haiku-does-not-exist"
			failCase("invalid model", o, nil)
		}
		if want("flag") {
			o := baseOpts(sys)
			o.Args = append(o.Args, "--no-such-flag")
			failCase("unknown flag (old CLI)", o, nil)
		}
		if want("proxy") {
			for _, n := range []string{"0", "1", "2"} {
				o := baseOpts(sys)
				o.Env = append(o.Env, "HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9", "CLAUDE_CODE_MAX_RETRIES="+n)
				failCase("no network, retries="+n, o, nil)
			}
		}
		if want("killed") {
			killed := false
			failCase("SIGKILL mid-answer", baseOpts(sys), func(p *Proc, e Event, r *Reply) {
				if r.First > 0 && !killed {
					killed = true
					syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
				}
			})
		}
		for _, m := range []string{"401", "429", "529", "500", "midstream", "thinking"} {
			if want(m) {
				f := startFake(m)
				o := baseOpts(sys)
				o.Env = append(o.Env, f.env()...)
				failCase("fake API "+m, o, nil)
			}
		}
	}
	// canary checks that hooks and instruction files are not loaded: a temporary
	// configuration and working directory hold files that would leave a trace.
	cmds["canary"] = func(a []string) {
		for _, isolated := range []bool{false, true} {
			root, _ := os.MkdirTemp("", "canary-")
			cfg, cwd := filepath.Join(root, "cfg"), filepath.Join(root, "cwd")
			os.MkdirAll(cfg, 0o700)
			os.MkdirAll(filepath.Join(cwd, ".claude"), 0o700)
			hook := func(n string) []byte {
				h := fmt.Sprintf(`[{"hooks":[{"type":"command","command":"touch %s/HOOK_%s"}]}]`, root, n)
				return []byte(`{"hooks":{"UserPromptSubmit":` + h + `,"SessionStart":` + h + `}}`)
			}
			os.WriteFile(filepath.Join(cfg, "settings.json"), hook("user"), 0o600)
			os.WriteFile(filepath.Join(cfg, "CLAUDE.md"), []byte("CANARY_USER_CLAUDE_MD"), 0o600)
			os.WriteFile(filepath.Join(cwd, ".claude", "settings.json"), hook("project"), 0o600)
			os.WriteFile(filepath.Join(cwd, "CLAUDE.md"), []byte("CANARY_PROJECT_CLAUDE_MD"), 0o600)
			os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("CANARY_AGENTS_MD"), 0o600)
			f := startFake("ok")
			o := baseOpts("SYSTEM")
			o.Dir = cwd
			o.Env = append(append([]string{}, f.env()...), "CLAUDE_CONFIG_DIR="+cfg)
			o.Args = nil
			o.Bin = "claude"
			if !isolated {
				o.Args = []string{"--setting-sources", "user,project,local"} // last one wins
			}
			p, err := Start(o)
			must(err)
			p.Ask("hello", nil)
			p.Close()
			body := fmt.Sprint(<-f.Bodies)
			fmt.Printf("setting sources empty=%v:", isolated)
			for _, c := range []string{"CANARY_USER_CLAUDE_MD", "CANARY_PROJECT_CLAUDE_MD", "CANARY_AGENTS_MD"} {
				fmt.Printf(" %s=%v", c, strings.Contains(body, c))
			}
			for _, n := range []string{"user", "project"} {
				_, err := os.Stat(filepath.Join(root, "HOOK_"+n))
				fmt.Printf(" hook_%s_ran=%v", n, err == nil)
			}
			fmt.Println()
			os.RemoveAll(root)
		}
	}
}
