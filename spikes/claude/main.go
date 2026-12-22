// Command claude-spike characterises a long-lived `claude -p` process as the
// LLM backend of prompter. See docs/spikes/claude.md.
package main

import (
	"fmt"
	"os"
)

var cmds = map[string]func([]string){}

func main() {
	if len(os.Args) < 2 || cmds[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "usage: claude-spike <command>; commands:")
		for k := range cmds {
			fmt.Fprintln(os.Stderr, "  ", k)
		}
		os.Exit(2)
	}
	cmds[os.Args[1]](os.Args[2:])
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
