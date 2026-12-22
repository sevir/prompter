package main

import (
	"flag"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

func pct(v []time.Duration, p float64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]time.Duration{}, v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(float64(len(s))*p+0.9999) - 1 // nearest rank
	return s[max(0, min(i, len(s)-1))].Milliseconds()
}

var bullet = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s+`)

// lines is the tolerant parser: drops blanks, bullets, quotes; caps at three.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.Trim(bullet.ReplaceAllString(l, ""), " \t\"“”")
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(l, "..."), "…"))
		if l != "" && len(out) < 3 {
			out = append(out, l)
		}
	}
	return out
}

type stats struct{ first, line1, all, done []time.Duration }

func (s *stats) add(r *Reply) {
	s.first, s.line1 = append(s.first, r.First), append(s.line1, r.Line1)
	s.all, s.done = append(s.all, r.Text3), append(s.done, r.Done)
}
func (s *stats) print(name string) {
	fmt.Printf("%-22s n=%d", name, len(s.first))
	for _, x := range []struct {
		n string
		v []time.Duration
	}{{"first", s.first}, {"line1", s.line1}, {"all", s.all}, {"result", s.done}} {
		fmt.Printf(" | %s med %d p95 %d max %d", x.n, pct(x.v, .5), pct(x.v, .95), pct(x.v, 1))
	}
	fmt.Println()
}

func row(i int, r *Reply) {
	if r.Err != nil || r.Res == nil {
		fmt.Printf("%3d ERROR %v\n", i, r.Err)
		return
	}
	u := r.Res.Usage
	fmt.Printf("%3d first=%4d line1=%4d all=%4d result=%4d cli=%4d/%4d | prompt=%5d (in %d new %d cached %d) out=%d think=%d cost=%.5f err=%v\n",
		i, r.First.Milliseconds(), r.Line1.Milliseconds(), r.Text3.Milliseconds(), r.Done.Milliseconds(), r.Res.CLIFirst, r.Res.CLIDuration,
		u.Prompt(), u.Input, u.CacheCreate, u.CacheRead, u.Output, u.Details.Thinking, r.Res.Cost, r.Res.IsError)
}

func init() {
	// bench -mode continue|translate|cinj|tinj -n N -warm=true -effort low -env A=1,B=2 -prompt v1 -show
	cmds["bench"] = func(a []string) {
		fs := flag.NewFlagSet("bench", flag.ExitOnError)
		mode := fs.String("mode", "continue", "")
		n := fs.Int("n", 0, "requests, 0 = one pass over the cases")
		warm := fs.Bool("warm", true, "initialize first and wait -settle")
		settle := fs.Duration("settle", time.Second, "")
		gap := fs.Duration("gap", 500*time.Millisecond, "pause between requests")
		effort := fs.String("effort", "low", "")
		env := fs.String("env", "", "")
		pv := fs.String("prompt", "", "")
		show := fs.Bool("show", true, "print text")
		clear := fs.Bool("clear", false, "send /clear between requests")
		seed := fs.Bool("seed", true, "place the example turns in the history")
		tee := fs.String("tee", "", "")
		fs.Parse(a)
		sys, msgs := continueSystem, []string{}
		label := []string{}
		if strings.HasPrefix(*mode, "t") {
			sys = translateSystem
			c := trCases
			if *mode == "tinj" {
				c = trInjections
			}
			for _, x := range c {
				msgs, label = append(msgs, x.msg()), append(label, x.Segment)
			}
		} else {
			c := contCases
			if *mode == "cinj" {
				c = contInjections
			}
			for _, x := range c {
				msgs, label = append(msgs, x.msg()), append(label, x.Unfinished)
			}
			if *mode == "final" { // two passes with the injections between them
				msgs, label = nil, nil
				for _, x := range append(append(append([]contCase{}, contCases...), contInjections...), contCases[:11]...) {
					msgs, label = append(msgs, x.msg()), append(label, x.Unfinished)
				}
			}
			if *pv == "v1" {
				sys = continueV1
			}
		}
		if *n == 0 {
			*n = len(msgs)
		}
		o := baseOpts(sys)
		o.Effort, o.Tee = *effort, *tee
		if *env != "" {
			o.Env = append(o.Env, strings.Split(*env, ",")...)
		}
		if *clear {
			o.Args = safeArgs[:2]
		}
		fmt.Printf("# %s mode=%s n=%d effort=%s warm=%v gap=%s env=%s clear=%v\n", time.Now().Format("2006-01-02 15:04:05 MST"), *mode, *n, *effort, *warm, *gap, *env, *clear)
		p, err := Start(o)
		must(err)
		defer p.Close()
		if *warm {
			d, err := p.Warm()
			must(err)
			fmt.Printf("initialize answered %d ms after start\n", d.Milliseconds())
			time.Sleep(*settle)
		}
		seedAll := func() {
			t := time.Now()
			if *seed && sys == continueSystem {
				for _, x := range continueSeeds {
					must(p.Seed(x.In.msg(), x.Out))
				}
			}
			if *seed && sys == translateSystem {
				for _, x := range translateSeeds {
					must(p.Seed(x.In.msg(), x.Out))
				}
				if i := time.Since(t); !*clear {
					fmt.Printf("seeded in %d ms\n", i.Milliseconds())
				}
			}
		}
		seedAll()
		var st stats
		think, bad := 0, 0
		for i := 0; i < *n; i++ {
			if i > 0 {
				time.Sleep(*gap)
				if *clear {
					r := p.Ask("/clear", nil)
					fmt.Printf("    /clear %d ms: %s\n", r.Done.Milliseconds(), strings.Join(r.Log, " ; "))
					seedAll()
				}
			}
			r := p.Ask(msgs[i%len(msgs)], nil)
			row(i+1, r)
			if r.Err != nil {
				return
			}
			if r.Res.Usage.Details.Thinking > 0 {
				think++
			}
			if *show {
				fmt.Printf("    « %s »\n", label[i%len(msgs)])
				for _, l := range strings.Split(r.Text, "\n") {
					fmt.Printf("      %s   [%d]\n", l, len(strings.Fields(l)))
				}
			}
			if sys != translateSystem && (len(strings.Split(strings.TrimSpace(r.Text), "\n")) != 3) {
				bad++
			}
			if i > 0 {
				st.add(r)
			}
		}
		st.print("requests 2..n")
		fmt.Printf("with thinking: %d/%d; not three lines: %d\n", think, *n, bad)
	}
	// growth: large turns, to see latency against context size.
	cmds["growth"] = func(a []string) {
		filler := strings.Repeat("Then we talked about the garden, the weather, and which day would be good for the next walk. ", 900)
		o := baseOpts(continueSystem)
		p, err := Start(o)
		must(err)
		defer p.Close()
		p.Warm()
		for i := range 3 {
			said := filler
			if i > 0 {
				said = "We should decide soon." // short turns on top of a long history
			}
			r := p.Ask(contCase{Said: fmt.Sprintf("Part %d. %s", i, said), Unfinished: "so I think the best day would be"}.msg(), nil)
			row(i+1, r)
			time.Sleep(300 * time.Millisecond)
		}
	}
}
