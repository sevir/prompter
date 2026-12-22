package main

import (
	"fmt"
	"strings"
	"time"
)

// cancel interrupts four requests at different points and checks the request after each.
func init() {
	cmds["cancel"] = func(a []string) {
		o := baseOpts(continueSystem)
		o.Args = safeArgs[:2] // /clear is needed
		if len(a) > 0 {
			o.Tee = a[0] // raw copy, outside the repository
		}
		p, err := Start(o)
		must(err)
		defer p.Close()
		seed := func() {
			for _, x := range continueSeeds {
				must(p.Seed(x.In.msg(), x.Out))
			}
		}
		seed() // cold: no initialize
		fmt.Printf("process start to seeded: %d ms\n", time.Since(p.Started).Milliseconds())
		points := []string{"200ms", "first", "line1", "first"}
		for i, at := range points {
			c := contCases[i]
			var sent time.Time
			var ack time.Duration
			id := ""
			stop := func() { sent = time.Now(); id, _ = p.control("interrupt") }
			if at == "200ms" {
				time.AfterFunc(200*time.Millisecond, stop)
			}
			r := p.Ask(c.msg(), func(e Event, r *Reply) {
				if sent.IsZero() && (at == "first" && r.First > 0 || at == "line1" && r.Line1 > 0) {
					stop()
				}
				if e.Type == "control_response" {
					ack = e.At.Sub(sent)
					fmt.Printf("  control_response: %s", e.Raw)
				}
				if e.Type == "user" || e.Type == "result" {
					fmt.Printf("  %.1200s\n", strings.TrimSpace(string(e.Raw)))
				}
			})
			fmt.Printf("INTERRUPT %d at %s (id %s): text=%q ack=%dms result=%dms after interrupt; prompt=%d out=%d\n%s\n", i, at, id, r.Text,
				ack.Milliseconds(), r.Res.At.Sub(sent).Milliseconds(),
				r.Res.Usage.Prompt(), r.Res.Usage.Output, strings.Join(r.Log, "\n"))
			if i == 3 { // clear and seed at once, then ask
				t := time.Now()
				p.Ask("/clear", nil)
				seed()
				fmt.Printf("clear + seed: %d ms\n", time.Since(t).Milliseconds())
			}
			f := p.Ask(contCases[i+8].msg(), nil)
			fmt.Printf("FOLLOW-UP « %s » %q\n", contCases[i+8].Unfinished, f.Text)
			row(i, f)
		}
		id, _ := p.control("interrupt") // while idle
		t := time.Now()
		for e := range p.Events {
			if e.Type == "control_response" && e.Response.RequestID == id {
				fmt.Printf("idle interrupt: %d ms %s", e.At.Sub(t).Milliseconds(), e.Raw)
				break
			}
		}
	}
}
