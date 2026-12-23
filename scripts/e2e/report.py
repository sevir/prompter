#!/usr/bin/env python3
"""Prints the numbers of one session. report.py PREFIX, for PREFIX.tap, .trace, .screen, .log
and .words, the word times that speech.py wrote, which add the pauses inside a phrase."""
import json, os, re, sys

p = sys.argv[1]
lines = lambda ext: [l.rstrip("\n") for l in open(p + ext)] if os.path.exists(p + ext) else []
trace = [json.loads(l) for l in lines(".trace")]


def dist(name, v, unit="s"):
    v = sorted(v)
    if v:
        q = lambda f: v[min(len(v) - 1, int(f * len(v)))]
        print(f"{name}: n={len(v)} median={q(.5):.2f} p95={q(.95):.2f} max={v[-1]:.2f} {unit}")


log = lines(".log")
got = [l for l in log if "msg=answer" in l]
print("requests finished:", len(got), {k: sum(f"outcome={k}" in l for l in got) for k in set(re.findall(r"outcome=(\S+)", "\n".join(got)))})
print("requests asked:", sum(t["kind"] == "ask" for t in trace))
print("log warnings and errors:", [l for l in log if "level=WARN" in l or "level=ERROR" in l or "CRITICAL" in l][:8])
print("capture:", [l.split("msg=")[1] for l in log if "capture " in l])
for k in ("first_line", "total"):
    dist("claude " + k, [float(m[1]) / (1000 if m[2] == "ms" else 1) for l in got for m in [re.search(k + r"=([\d.]+)(ms|s)\b", l)] if m and float(m[1])])

edges = [(float(l.split()[0]), l.split()[1]) for l in lines(".tap")]
ends = [t for t, k in edges if k == "end"]
starts = [t for t, k in edges if k == "start"]
words = [tuple(map(float, l.split())) for l in lines(".words")]
if words and starts:
    # The first sound is the first word. Pauses shorter than 0.4 s are normal speech.
    shift = starts[0] - words[0][0]
    gaps = [(a[1], b[0]) for a, b in zip(words, words[1:]) if b[0] - a[1] > 0.4]
    ends = [a + shift for a, _ in gaps] + [words[-1][1] + shift]
    starts = [starts[0]] + [b + shift for _, b in gaps]
following = lambda t: next((s for s in starts if s > t), float("inf"))
screen = [(float(a), int(b)) for a, b in (l.split() for l in lines(".screen"))]
if screen and ends and any(t["kind"] == "ask" for t in trace):
    shows, hides, on = [], [], False
    for t, n in screen:
        if n > 700 and not on:
            shows.append(t); on = True
        elif n < 60 and on:
            hides.append(t); on = False
    first, none, long = [], [], 0
    for e in ends:
        s = next((s for s in shows if s > e), None)
        pause = following(e) - e
        long += pause >= 1.5
        if s and s < following(e) + 0.3:
            first.append(s - e)
        else:
            none.append(round(pause, 1))
    dist("end of sound to suggestions on screen", first)
    print("pauses:", len(ends), "of them 1.5 s or longer:", long)
    print("pauses without suggestions (their length):", sorted(none))
    dist("speech again to an empty panel", [h - max((s for s in starts if s < h), default=h) for h in hides])
    asked = {t["id"]: t for t in trace if t["kind"] == "ask"}
    dist("end of sound to request", [a["wall"] - max((e for e in ends if e < a["wall"]), default=a["wall"]) for a in asked.values()])
    # A block appears when an answer is visible and has its first line.
    visible, lines_of, showing, blocks = 0, set(), False, []
    for t in trace:
        if t["kind"] == "show":
            visible = t["id"]
        elif t["kind"] in ("withdraw", "hide", "cancel") and t["id"] == visible:
            visible = 0
        elif t["kind"] == "line":
            lines_of.add(t["id"])
        if (visible in lines_of) and not showing:
            blocks.append(t["wall"])
        showing = visible in lines_of
    late = [w for w in blocks if not any(e < w < following(e) for e in ends)]
    print("blocks that appeared after speech resumed:", len(late), "of", len(blocks))
    print("pauses of 1.5 s or longer with suggestions:", sum(any(e < w < following(e) for w in blocks) for e in ends if following(e) - e >= 1.5), "of", long)

seg = {t["id"]: t for t in trace if t["kind"] == "segment"}
if seg:
    out = [t for t in trace if t["kind"] == "spanish"]
    covered, delay = set(), []
    last = 0
    order = True
    for t in out:
        order &= t["id"] > last
        for i in range(last + 1, t["id"] + 1):
            covered.add(i)
            delay.append(t["wall"] - seg[i]["wall"])
        last = t["id"]
    print(f"segments {len(seg)}, translations {len(out)}, failed {sum(bool(t['err']) for t in out)}, not translated {sorted(set(seg) - covered)}, in order {order}")
    dist("segment closed to Spanish", delay)
    dist("end of sound to Spanish, segments closed by a pause",
         [t["wall"] - e for t in out for s in [seg[t["id"]]] for e in [max((e for e in ends if e < s["wall"]), default=0)] if s["wall"] - e < 1.5])
    dist("words per segment", [len(s["text"].split()) for s in seg.values()], "words")
