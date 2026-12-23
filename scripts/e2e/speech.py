#!/usr/bin/env python3
"""Builds a long recording from phrases of real speech with exact silence between them.

speech.py OUT.wav SECONDS --mode continue|translate [--seed N]

continue:  two spontaneous speakers, cut between words, so that many pauses are in the middle
           of a sentence.
translate: English recordings, whole, in a different order each round.
OUT.wav.words gets the start and end of each word whose time is known, in seconds of the file.
The pauses are 0.5 to 4 s. The manifest with the word times is in models/testdata.
"""
import argparse, os, random, sys, wave
import numpy as np

RATE = 16000
DATA = os.path.join(os.path.dirname(__file__), "../../models/testdata")


def load(name):
    with wave.open(os.path.join(DATA, name)) as w:
        assert (w.getframerate(), w.getnchannels(), w.getsampwidth()) == (RATE, 1, 2), name
        return np.frombuffer(w.readframes(w.getnframes()), np.int16)


def trim(x):
    loud = np.flatnonzero(np.abs(x.astype(int)) > 500)
    return x[max(0, loud[0] - 1600) : loud[-1] + 800]


def phrases(rng, mode):
    rows = [l.rstrip("\n").split("\t") for l in open(os.path.join(DATA, "manifest.tsv")) if not l.startswith("#")]
    out = []
    for r in rows:
        name, language = r[1], r[2]
        if language != "en" or "-pause" in name:
            continue
        x = load(name)
        if len(r) < 5:
            if mode == "translate":
                out.append((trim(x), []))
            continue
        times = [tuple(map(float, t.split("-"))) for t in r[4].split(",")]
        times = [t for t in times if t[1] > 0]
        i = 0
        while i < len(times):
            n = rng.randint(5, 13) if mode == "continue" else rng.randint(12, 40)
            part = times[i : i + n]
            i += n
            if len(part) >= 4:
                t0 = part[0][0]
                out.append((x[int(t0 * RATE) : int(part[-1][1] * RATE)], [(a - t0, b - t0) for a, b in part]))
    rng.shuffle(out)
    return out


def main():
    p = argparse.ArgumentParser()
    p.add_argument("out"), p.add_argument("seconds", type=float)
    p.add_argument("--mode", default="continue"), p.add_argument("--seed", type=int, default=1)
    a = p.parse_args()
    rng = random.Random(a.seed)
    parts, total, count, words = [np.zeros(RATE * 2, np.int16)], 2.0, 0, []
    while total < a.seconds:
        for x, times in phrases(rng, a.mode):
            gap = rng.choice([0.5, 1, 1.5, 2, 2.5, 3, 4])
            parts += [np.where(x == 0, 1, x).astype(np.int16), np.zeros(int(gap * RATE), np.int16)]
            words += [(total + s, total + e) for s, e in times]
            total += len(x) / RATE + gap
            count += 1
            if total >= a.seconds:
                break
    with wave.open(a.out, "wb") as w:
        w.setnchannels(1), w.setsampwidth(2), w.setframerate(RATE)
        w.writeframes(np.concatenate(parts).tobytes())
    with open(a.out + ".words", "w") as f:
        f.writelines(f"{s:.3f} {e:.3f}\n" for s, e in words)
    print(f"{count} phrases, {total:.0f} s", file=sys.stderr)


main()
