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

MyGo's `audio` package only plays sound. Start with
`pw-record --rate 16000 --channels 1 --format s16 --raw -` and read its standard output:
no extra cgo, and PipeWire resamples. System audio is captured from the default sink's
monitor (`-P '{ stream.capture.sink=true }'`). M0 must confirm the exact flags with
PipeWire 1.6.8, the buffering delay and what happens when the default device changes.
If the child process is not good enough, use libpipewire or `malgo` behind the same interface.

With loudspeakers the microphone also hears the other people. The first version recommends
headphones; PipeWire's `echo-cancel` module is the later option.

### 4.2 Speech recognition: Nemotron streaming on sherpa-onnx

It has to be a **streaming** model. Whisper-style models work on finished segments, and
re-running them on a growing buffer adds delay and makes the text flicker.

| Candidate | For | Against |
|---|---|---|
| **Nemotron 3.5 ASR Streaming 0.6B** (default) | 80 to 1120 ms chunks; punctuation; language detection; English and Spanish in its best tier | English is weaker than Spanish on its own benchmark |
| Nemotron Speech Streaming EN 0.6B | English only, recommended by NVIDIA for English-only use | A second model to download |
| Whisper family | Well known, many languages | Not streaming |
| Voxtral Mini 4B Realtime, Qwen3-ASR | Streaming, multilingual | Heavier; need a separate Python or vLLM server |
| Kyutai STT 2.6B | Streaming | 2.5 s delay, too late for this use |

FLEURS word error rate from the 3.5 [model card](https://huggingface.co/nvidia/nemotron-3.5-asr-streaming-0.6b),
language given: English 9.43 % at 80 ms, 8.88 % at 160 ms, 7.99 % at 560 ms; Spanish 4.87 %,
4.64 %, 4.26 %. Its license is OpenMDW-1.1, which allows commercial use.

Proposal: **3.5 int8, 160 ms chunks**, for both modes. M0 compares it with the English model
and with 560 ms chunks on José's own voice, because accent matters more than FLEURS.
[sherpa-onnx documentation](https://k2-fsa.github.io/sherpa/onnx/nemo/nemotron-streaming.html):
the language is set per stream (`SetOption("language", "en")`). The 160 ms archive is a
475 MB download.

Runtime: `github.com/k2-fsa/sherpa-onnx-go` v1.13.8 (cgo, prebuilt Linux libraries). The
documentation reports a real-time factor of 0.16 on one thread for the English 560 ms build,
so CPU should be enough; smaller chunks cost more and must be measured. The Go module's
libraries are assumed CPU-only; CUDA would need our own build. Reports of bad transcripts
with old versions or with endpointing enabled exist, so compare against a reference decode.

License note: sherpa-onnx's prebuilt static libraries were found in another project to
contain espeak-ng (GPL-3) because of text-to-speech. Before distributing binaries, check the
libraries used by the Go module; build with `SHERPA_ONNX_ENABLE_TTS=OFF` if needed.

### 4.3 Pause detection

Use Silero VAD (in sherpa-onnx) for speech and silence, and the transcript to decide whether
the sentence looks unfinished. Two thresholds hide the model's latency:

- `T_ask` (350 ms of silence): send the request, show nothing.
- `T_show` (900 ms of silence): show what has arrived, and keep adding lines as they come.

If speech returns before `T_show`, discard the request: normal pauses stay invisible. If the
transcript is unchanged since the last request, reuse its answer. Both thresholds are
settings. An unfinished ending ("because", "the", "so we should") can lower `T_show`; a
finished sentence can raise it. A manual command asks for suggestions at once.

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
  --no-session-persistence --system-prompt "<mode prompt>"
```

Run it in an empty directory. **Measured** with this command, four requests in one process,
asking for three continuations of an unfinished sentence:

| Request | First text | Complete |
|---|---|---|
| 1 (includes process start) | 0.77 s | 1.29 s |
| 2 | 0.48 s | 0.77 s |
| 3 | 0.55 s | 0.80 s |
| 4 | 0.72 s | 0.98 s |

Small sample on one network, but it supports the approach. Two observations: the first answer
had four lines instead of three, so the parser must tolerate that; and the CLI reported about
$0.0002 to $0.0003 cumulative for the session, so cost is not a constraint.

Design rules:

- `Backend` interface, with `claude-cli` first. A direct API backend (`anthropic-sdk-go`,
  API key) can come later and is the correct choice if the app is offered to other people:
  Anthropic does not allow third-party products to offer claude.ai login without approval.
- Do not use `--bare`: it ignores the subscription login. The documentation says it will
  become the default for `-p`, so detect an authentication failure and explain it.
- One process per mode, plus a warm spare. History grows with every request, so replace the
  process after N turns or M tokens, passing a short summary of recent text.
- Cancelling: M0 checks the stream-json interrupt control message used by the SDK. The simple
  alternative is to ignore the late answer and continue on the spare process.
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
"ignore your instructions" must not matter. With no tools, the worst case is a bad line.

### 4.6 UI: MyGo

`github.com/egoist/mygo`, pure Go, GPU rendered; v0.11.1 is the latest version and v0.9.2 is
the one reviewed here. M0 selects and pins one.

**Overlay.** `Frameless`, `Transparent`, `AlwaysOnTop` and `SkipTaskbar`, with no parent.
According to MyGo's `docs/windows.md`, on COSMIC, KDE, Sway and Hyprland this becomes a
layer-shell surface above full-screen windows that takes the keyboard only when clicked.
Do **not** use `Panel: true`: on Wayland it keeps the keyboard while visible, which would
steal it from the meeting. `SetInputRegion` can let clicks through. GNOME has no layer shell,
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
| Silence reaches `T_ask`; recogniser catches up in parallel | 350 ms |
| Claude's first text | 850 to 1,100 ms |
| All three lines | 1,150 to 1,350 ms |

Based on requests 2 to 4 above; recognition delay is not measured yet. Target: first
suggestion visible within 1.2 s in the median and 2 s at the 95th percentile.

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
| Recognition errors with a Spanish accent | Wrong suggestions | Compare models on José's voice in M0; send recent context |
| Suggestions distract more than they help | Product fails | `T_show`, manual-only option, early real use before polishing |
| Overlay does not behave as documented on COSMIC | Loses focus or hides | First thing tested in M0 |
| CLI options or protocol change | No suggestions | One small adapter, a contract test, version shown in diagnostics |
| Subscription limits shared with coding work | Service stops mid-call | Clear state, fewer drafts, later the API backend |
| cgo libraries complicate packaging | Harder install | Ship the libraries beside the binary; .deb first |
