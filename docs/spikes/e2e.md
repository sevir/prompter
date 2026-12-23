# The real application from end to end

2026-12-22 and 23. Scripts: `scripts/e2e/`. Intel Core Ultra 9 285, 24 threads, shared with other
work: the load average was 7 to 38. **[M]** measured, **[I]** inferred, **[N]** not verified.

The real binary ran in a private desktop: Xvfb, `cosmic-comp`, its own D-Bus and a PipeWire with
virtual devices only. Claude and the speech models were the real ones. Nothing touched the
user's session, microphone or speakers.

## Result

| Check | Result | Build |
|---|---|---|
| First run, commands, second instance | Works | a84a493 |
| Clean end: `quit`, SIGTERM, SIGINT, SIGKILL, SIGTERM while loading | No process left | a84a493 |
| Continue mode, 3.6 min | Works; suggestions appeared too late 21 times of 60 | a84a493 |
| Continue mode, 2 min, after the fix | Too late 4 times of 23 | d94a7b9 |
| Translate mode, 10 min | 148 segments, all translated, in order | a84a493 |
| The focused window keeps the keyboard | Yes, in the three runs | both |
| Soak, 30 min listening and 5 min paused | Stable: no growth in memory, no audio dropped, no restart; one late episode of 5 s | 264f692 |
| `show` and a second `prompter` bring back a hidden window | Yes | 1916a40 |
| Tray with COSMIC's applet | Works | d94a7b9, 1916a40 |

Requests to Claude in all runs: 284 asked, 42 of them cancelled before the end. None failed.

## First run and life cycle [M]

- `toggle` before the notice is accepted: refused, "finish the first steps in the window".
  `suggest` and `dismiss` while paused: "prompter is not listening". `suggest` in translate mode:
  "only available in continue mode". `mode bogus`: usage. `status` is right in each state.
- A second `prompter` exits with status 0 and the first one keeps running.
- `quit` while listening took 0.37 s, SIGTERM and SIGINT 0.16 s, SIGTERM while the model loads
  1.4 s. No `claude`, `pw-record` or `pw-dump` was left, and no socket. After SIGKILL the children
  also ended; the socket stays and the next start replaces it. The empty `prompter.sock.lock` and
  the folder `prompter-cwd` always stay in the runtime directory.
- A broken `config.json`: notice in both views, copy kept, defaults in use.

## Continue mode [M]

Two spontaneous speakers, cut between words, with pauses of 0.5 to 4 s. The end of a word comes
from the word times of the recording and the capture of the virtual microphone; "on screen" is from
a 25 fps capture of the display.

| | a84a493, 3.6 min | d94a7b9, 2 min |
|---|---|---|
| End of the last word to the first suggestion on screen, median / p95 | 1.33 / 1.75 s (n=42) | 1.42 / 1.66 s (n=21) |
| Pauses of 1.5 s or longer with suggestions | 31 of 31 | 15 of 15 |
| Blocks that appeared after speech had resumed | 21 of 60 | 4 of 23 |
| Claude, request to first line, median / p95 | 0.82 / 1.03 s | 0.87 / 1.09 s |
| Requests asked / finished | 83 / 64 | 53 / 30 |

- The two runs had different speech, so compare them with care.
- The late blocks came from pauses of 0.6 to 1.6 s: the answer was made visible just before the
  speaker went on, and its first line arrived after that. `turn.Withdraw` now takes it back.
- After speech resumes the block stays until four new words: median 1.6 s in both runs.
- Continuous use makes 20 to 25 requests a minute with such a hesitant speaker.

## Translate mode [M]

English from a virtual output for 10 min 26 s, language "auto", without drafts.

| | Median | p95 | Max |
|---|---|---|---|
| Segment closed to Spanish text (n=148) | 0.68 s | 0.91 s | 1.28 s |
| End of the sound to Spanish text, segments closed by a pause (n=33) | 1.45 s | 1.74 s | 1.80 s |

- 148 segments, 148 translations, in order. The text was not compared with the reference, so
  words that the recogniser missed are not counted [N].
- 41 of the 148 segments have one or two words ("big city", "they take"): with hesitant speakers the
  captions are choppy and use 14 requests a minute. Changed afterwards in 1916a40: after fewer than
  three words or an unfinished phrase the segmenter waits 1.6 s instead of 0.7 s. Offline, on
  60-145 s of the same audio, 22 captions became 12 and the short ones went from 9 to about 1.
  The cost is that those fragments get their translation up to 0.9 s later. The table is from before
  the change; the 10 minutes with Claude were not repeated [N].
- The renewal of the recogniser stream after 5 minutes was not visible.

## CPU of the recogniser [M]

The application used 2.5 to 2.9 cores with two recogniser threads. Two threads were always at 99.9 %
with no voluntary context switches in 80 s, also in `prompter listen -offline`, without a window. They
are probably threads of ONNX Runtime that spin while they wait [I]. The window thread used 2.7 %.

| `listen -offline`, 30 s, same audio (d94a7b9) | 2 threads | 1 thread |
|---|---|---|
| Continue, EN 160 ms | 2.98 cores | 0.82 cores |
| Translate, 3.5 560 ms | 2.55 cores | 0.23 cores |

The default is one thread since 264f692; [asr.md](asr.md) has the cost in delay.

## Soak [M]

Continue mode, "manual only" (no requests), one recogniser thread, code of 264f692, load 6 to 25. The main
window was visible until minute 22 and hidden after that.

| | Minutes 5 to 30 | Paused, 5 min |
|---|---|---|
| RSS | 935 to 941 MB, 870 MB at the end | 867 to 861 MB |
| CPU, whole process | 0.72 cores in the mean, 0.82 in the worst minute | 0.00 |
| CPU, window thread, main window visible / hidden | 0.011 / 0.004 cores | 0.00 |

- The text grew by 364 to 386 words in each 5 minutes and went on until the end of the audio. The same
  `pw-record` ran all the time, and there was no "slow reader" warning.
- One "transcription delay changed" warning: 1.5 s late at minute 12, back to normal after 4.7 s. The
  cause was not found; other work on the machine is likely [I].
- During the first 3 to 4 minutes a second player from an earlier attempt was mixed into the
  microphone. RSS was 1,120 MB in the first two minutes. That is why the table starts at minute 5.
- With the window hidden the window thread still uses 0.004 cores: it draws the overlay when the
  text changes, and reads the state for the level meter without drawing. Not worth a change.

## Tray and GTK message [M]

- With COSMIC's watcher and applet the icon registers, its image changes with the state, and
  "Start listening", "Pause" and "Quit" work when they are activated through D-Bus. "Translation" and
  "Suggestions" change the mode (1916a40). The icon unregisters at the end. The applet was not drawn in a panel [N].
- `gtk_widget_get_scale_factor: assertion 'GTK_IS_WIDGET (widget)' failed` appears only when there
  is no tray watcher on the bus. With the watcher there is none, even with `G_DEBUG=fatal-criticals`.
  The stack shows that it comes from C code and not from a call of ours; the library that draws a
  replacement icon (libayatana-appindicator) is the likely source [I]. It has no visible effect.

## Not verified

- Start without any display and add one later: the nested compositor refuses to disable its
  only output.
- Real microphone, speakers, Bluetooth, GPU drawing and COSMIC's own session.
- Clicks through the overlay, dragging it, and the save dialog.
- Delay to the screen with one recogniser thread and Claude: the runs above used two.
- Speech with noise: the pauses between the phrases were exact silence.

## How to repeat

```
export E2E=$(mktemp -d)
scripts/e2e/desk.sh start
scripts/e2e/build.sh $E2E/prompter --trace        # the trace has the text: only for test speech
scripts/e2e/speech.py $E2E/s.wav 1800 --mode continue
scripts/e2e/desk.sh run $E2E/prompter             # and, in another terminal:
scripts/e2e/desk.sh run scripts/e2e/tap.py lab_mic_a >$E2E/s.tap
scripts/e2e/desk.sh run scripts/e2e/play.sh lab_mic_a $E2E/s.wav
scripts/e2e/report.py $E2E/s                      # reads s.tap, s.trace, s.screen, s.log, s.words
scripts/e2e/soak.sh $E2E/prompter $E2E/s 30 5     # without Claude requests
scripts/e2e/desk.sh stop
```
