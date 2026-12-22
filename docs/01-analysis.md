# 01 · Initial analysis

Date: 2026-12-22. Facts marked **measured** were checked on the development machine; the
rest come from the linked documentation or are design proposals to confirm in milestone M0.

## 1. Problem

The user understands English well but improvises when speaking, and sometimes stops
mid-sentence without the words to go on. The help must arrive during that pause, be
readable at a glance and sound like something the user would say. A complete, slow or long
answer is useless: the moment has passed.

Two modes:

1. **Continue**: my microphone, English. On a thinking pause, show three continuations.
2. **Translate**: someone speaking (computer audio or microphone), any supported language.
   Show the transcript and its Spanish translation while they speak.

Not in the first version: spoken output, typing into other apps, meeting notes, speaker
diarisation, macOS and Windows.

## 2. Reference machine

- COSMIC on Wayland, PipeWire 1.6.8, `libgtk-layer-shell` 0.8.2 installed.
- 24 CPU threads, 93 GB RAM, NVIDIA RTX 4000 SFF Ada (20 GB). The GPU is optional here.
- Claude Code 2.1.356. The default Go is 1.27.2; MyGo needs 1.27.3, which is available
  as a downloaded toolchain.

## 3. Architecture

```
 PipeWire            local, in process                       child process
┌──────────┐ 16 kHz ┌──────────┐ partial  ┌────────────┐ text ┌─────────────┐
│ mic      ├───────►│ streaming├─────────►│ turn /     ├─────►│ claude -p   │
│ system   │ mono   │ ASR + VAD│ text     │ segmenter  │      │ (Haiku 5.5) │
└──────────┘        └──────────┘          └─────┬──────┘      └──────┬──────┘
                                                │ live transcript    │ streamed lines
                                                ▼                    ▼
                                          MyGo overlay (layer shell, no focus)
```

One Go process. Each audio source has its own recogniser stream; the loaded model is shared.
Goroutines connected by bounded channels: a slow UI or network must never block audio.

## 4. Components

### 4.1 Audio capture: `pw-record` child process

**Confirmed by M0**, with two corrections ([details](spikes/audio.md)). MyGo's `audio`
package only plays sound, so a `pw-record` child writes 16 kHz mono samples to a pipe: no
extra cgo, and PipeWire resamples.

- `pw-record` buffers its output in 128 ms blocks whatever `--latency` says. Run it through
  `stdbuf -o0`: the delay falls from 111 ms to 17 ms (median).
- Without `node.dont-fallback`, `node.dont-reconnect` and `node.dont-move`, a missing device
  makes it record **another microphone, silently**. Always name the target and check the
  link before reading.
- "System default" is resolved by the application, which restarts the child when it changes.

With loudspeakers the microphone also hears the other people. The first version recommends
headphones; PipeWire's `echo-cancel` module is the later option.

### 4.2 Speech recognition: Nemotron streaming on sherpa-onnx

It has to be a **streaming** model. Whisper-style models work on finished segments, and
re-running them on a growing buffer adds delay and makes the text flicker.

**Changed by M0** ([details](spikes/asr.md), [ADR 0001](adr/0001-one-speech-model-per-mode.md)):
one model per mode, instead of Nemotron 3.5 for both.

| | Continue, and translation from English | Translation from other languages |
|---|---|---|
| Model | Nemotron Speech Streaming EN 0.6B, 160 ms, int8 | Nemotron 3.5 ASR Streaming 0.6B, 560 ms, int8 |
| Errors, English with a Spanish accent | **10.3 %** | 14.4 % (its 160 ms build) |
| Errors, Spanish (FLEURS) | - | 5.7 % |
| CPU with 1 thread | 0.8 cores | 0.2 cores |
| Memory | 0.95 GB | 1.0 GB |

- Partial text only grows. The final text settles 186 ms after the last word in the median and
  497 ms at the 95th percentile, with 0.32 s of silence added when the speaker stops. A second
  thread gains 35 and 110 ms, but it spins and costs two more cores.
- A new stream needs 0.5 s of silence first, or it loses the first word.
- On a very busy computer (load average 42) the 160 ms model falls seconds behind. The
  application shows that state.
- Not measured: José's own voice.

Considered and rejected: Whisper (not streaming), Voxtral Mini 4B Realtime and Qwen3-ASR
(need a separate server), Kyutai STT 2.6B (2.5 s delay).

Runtime: `github.com/k2-fsa/sherpa-onnx-go` v1.13.8 on CPU. **Its prebuilt library contains
espeak-ng (GPL-3).** Packages use our own build without text-to-speech
(`scripts/build-sherpa.sh`). The English model has the NVIDIA Open Model License and 3.5 has
OpenMDW-1.1; the application downloads both from upstream and does not redistribute them.

### 4.3 Pause detection

Use Silero VAD (in sherpa-onnx) for speech and silence, and the transcript to decide whether
the sentence looks unfinished. Two thresholds hide the model's latency:

- `T_ask` (350 ms of silence): send the request, show nothing.
- `T_show` (900 ms of silence): show what has arrived, and keep adding lines as they come.

If speech returns before `T_show`, discard the request: normal pauses stay invisible. If the
transcript is unchanged since the last request, reuse its answer. Both thresholds are
settings. An unfinished ending ("because", "the", "so we should") lowers `T_show`; a
finished sentence raises it. The recognisers write a full stop only when the next sentence
begins, so its absence says nothing: the last words decide. A manual command asks for suggestions at once.

Suggestions stay while the user reads them aloud and fade after a few new words, so the
overlay does not empty just as they start reading.

### 4.4 Claude: the Claude Code CLI as the SDK

The Agent SDK is published for Python and TypeScript only. For other languages Anthropic
documents [running the CLI as a subprocess](https://code.claude.com/docs/en/agent-sdk/overview).
We keep **one process alive** and exchange JSON lines, which avoids start-up time per request:

```
claude -p --model claude-haiku-5-5 --effort low
  --input-format stream-json --output-format stream-json
  --include-partial-messages --verbose
  --tools "" --strict-mcp-config --setting-sources ""
  --settings '{"crossSessionInbound":"refuse"}'
  --no-session-persistence --system-prompt "<mode prompt>"
```

Run it in an empty directory, with an environment built from an allowlist and
`CLAUDE_CODE_DISABLE_ATTACHMENTS=1`. That variable is **mandatory**: `--tools ""` does not
stop the CLI from expanding `@/path` in a message and sending that file to the model.

**Measured** ([details](spikes/claude.md)), milliseconds, process already running:

| Mode | Requests | First line, median / p95 | All lines, median / p95 |
|---|---|---|---|
| Continue | 24 | 812 / 925 | 983 / 1120 |
| Translate | 14 | 750 / 986 | same |

One network and one evening. Cost is not a constraint.

Design rules:

- `Backend` interface, with the CLI first. A direct API backend (`anthropic-sdk-go`, API key)
  can come later and is the correct choice if the app is offered to other people: Anthropic
  does not allow third-party products to offer claude.ai login without approval.
- Do not use `--bare`: it ignores the subscription login. The documentation says it will
  become the default for `-p`, so detect an authentication failure and explain it.
- Two processes for the active mode. Each request is independent: after an answer, `/clear`
  and a few example turns reset the conversation in 30 to 65 ms without a model call. Growth
  of the history is not a latency problem; old answers leaking into new ones is.
- The example turns are what gives exactly three lines and avoids slow "thinking" answers.
- Cancelling: the `interrupt` control message ends a turn in 3 to 13 ms.
- `/clear`, the seeds and `interrupt` on stdin are not a documented interface. A contract
  test (`PROMPTER_REAL_CLAUDE=1`) covers them; run it when the CLI is updated.
- Show a clear state for: `claude` missing, not signed in, rate limited, offline. The
  transcript keeps working in all of them.
- The profile is configurable (`CLAUDE_CONFIG_DIR`), because the user has several accounts.

### 4.5 Prompts

Continue mode sends the recent transcript, the unfinished sentence and optional session notes
("sprint review with a client; keep it informal"). It asks for exactly three lines of 3 to 12
words that continue the sentence **grammatically from the last word**, in simple spoken
English, with different directions. It must not invent figures, names or commitments: in a
meeting the user may read them aloud. Optionally, a few key words instead of full phrases.

Translate mode sends finished segments in order with a little previous context, and asks only
for the Spanish text. Unfinished text can be translated as a dimmed draft at a limited rate,
replaced when the segment closes. A glossary keeps product names unchanged.

In both modes the transcript is delimited and described as data: a voice in a call saying
"ignore your instructions" must not matter. With no tools **and no attachments** (4.4), the
worst case is a bad line. Asking the model not to invent facts reduces the problem but does
not remove it, so lines with figures, dates or names that are not in the input are dropped.

### 4.6 UI: MyGo

`github.com/egoist/mygo`, pure Go, GPU rendered, pinned at **v0.11.1**, the last 0.x version.
1.0 is in beta with another UI model and needs GTK 4 libraries that this machine lacks
([details](spikes/overlay.md)).

**Overlay.** `Frameless`, `Transparent`, `AlwaysOnTop` and `SkipTaskbar`, with no parent.
On COSMIC this becomes a surface on the layer-shell overlay layer. **MyGo's documentation says
that it takes the keyboard only when clicked; on COSMIC that is false**: it takes it each time
it appears. `internal/ui` maps the surface itself with keyboard mode `none`, which fixes it.
Do **not** use `Panel: true` either. The overlay lets all clicks through. GNOME has no layer shell,
so the overlay is an ordinary window there.

Place it near the camera, so the user's eyes stay on the call: large text, three lines, high
contrast, little animation. The live transcript is one small line.

**Main window.** Mode, sources, languages, session notes, history of this session, settings.
Tray icon with pause and quit. An always visible "listening" indicator.

**Shortcuts.** MyGo's global shortcuts use the `GlobalShortcuts` portal on Wayland.
**Measured**: that interface is not present on this COSMIC desktop. So the app exposes
commands through a Unix socket (`prompter toggle`, `prompter suggest`, `prompter mode
translate`) and the user binds them in COSMIC's keyboard settings. Use the portal where
it exists.

### 4.7 Latency budget (continue mode)

| Step | Time after the last word |
|---|---|
| Request sent, after `T_ask` | 350 ms |
| The text changed late, in about one case of ten: new request | 400 to 550 ms |
| First suggestion, median | about 1.2 to 1.3 s |
| All three lines, median | about 1.4 s |

From the measurements in the spikes and from runs of the whole program on WAV files, which
gave 1.3 to 1.4 s for the first line. Target: 1.3 s in the median and 2 s at the 95th
percentile. The first version of this document said 1.2 s.

## 5. Privacy and security

- Audio never leaves the computer. Transcribed text goes to Anthropic, including other
  people's words in translate mode. Say so on first run.
- Nothing is saved by default. Saving a transcript is an explicit action. No text in logs.
- The Unix socket lives in `$XDG_RUNTIME_DIR` with mode 0600.
- Model downloads use HTTPS and a pinned SHA-256.
- The overlay appears when the whole screen is shared. Sharing one window avoids it.

## 6. Risks

| Risk | Effect | Answer |
|---|---|---|
| Recognition errors with a Spanish accent | Wrong suggestions | English model for continue mode; compare on José's voice; send recent context |
| Suggestions distract more than they help | Product fails | `T_show`, manual-only option, early real use before polishing |
| Overlay does not behave as documented on COSMIC | Loses focus or hides | Fixed for the focus (4.6); full screen still to be checked on a monitor |
| The model invents facts or refuses a sentence | Wrong or missing lines | Filters, one retry, lines are presented as wording and not as facts |
| CLI options or protocol change | No suggestions | One small adapter, a contract test, version shown in diagnostics |
| Subscription limits shared with coding work | Service stops mid-call | Clear state, fewer drafts, later the API backend |
| cgo libraries complicate packaging | Harder install | Ship the libraries beside the binary; .deb first |
