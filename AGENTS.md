# AGENTS.md

Guide for coding agents working on prompter. Humans: see `README.md`.

## What this is

Go desktop app (MyGo native UI, Linux Wayland first) that transcribes live speech locally
and uses Claude Haiku 5.5, through the Claude Code CLI, to suggest continuations when the
speaker pauses, and to translate captions into Spanish.

Read `docs/01-analysis.md` (design), `docs/02-plan.md` (status) and the document in
`docs/spikes/` for the part you change: they hold measurements that the code depends on.

## Layout

```
cmd/prompter/          entry point: GUI, socket commands, doctor, download, listen; model pins
internal/session/      connects everything without a UI; publishes State for the views
internal/audio/        PipeWire capture (pw-record child), WAV source, device list
internal/asr/          recogniser interface and the sherpa-onnx engine; asrtest has fakes
internal/turn/         pause detection (pure logic, audio time, no clock)
internal/llm/          Claude Code process pool; llmtest has a fake backend
internal/suggest/      continue mode: prompt, seeds, output checks
internal/translate/    translate mode: segmenter (pure logic) and ordered requests
internal/model/        model download with checksum and resume
internal/ui/           MyGo views: overlay, main window, tray
internal/i18n/         text of the interface (es, en)
internal/ipc/          Unix socket for the client commands, single instance
internal/config/       configuration file
internal/doctor/       system checks
packaging/, scripts/   .deb, sherpa-onnx build without text-to-speech, licenses
spikes/                M0 experiments, separate Go modules; not part of the build
docs/                  analysis, plan, measurements (spikes/), decisions (adr/)
```

## Commands

```sh
export GOTOOLCHAIN=go1.27.3
go build -o bin/prompter ./cmd/prompter
sluice run fmt; sluice run vet; sluice run test     # the gates, before each commit
bin/prompter listen --file x.wav [--offline] [--partial]
```

Opt-in tests with real services:

| Variable | Test |
|---|---|
| `PROMPTER_REAL_CLAUDE=1` | contract with the installed CLI and quality of the answers; uses quota. Run it when the CLI changes |
| `PROMPTER_MODELS=<dir>` | the real speech model |
| `PROMPTER_REAL_PIPEWIRE=1` | capture, in a private PipeWire without hardware |
| `PROMPTER_NESTED=1` | overlay and keyboard focus, in a nested `cosmic-comp` |

## Conventions

- Everything in the repository is in English. UI text goes through `internal/i18n`.
- Go >= 1.27.3. MyGo and sherpa-onnx are pinned exactly; `scripts/build-sherpa.sh` must build
  the same version as `go.mod`.
- Only `internal/ui` imports MyGo. Only `internal/asr` imports sherpa-onnx.
- MyGo view state is touched on the UI thread only; other goroutines go through `host.post`.
- Show the overlay only through the function in `internal/ui/layer_linux.go`: MyGo's own
  `Show` takes the keyboard from the meeting.
- Time inside `turn`, `translate.Segmenter` and `session` is the position in the audio.
- Tests run without a microphone, a display, a network or a Claude login. Use the fakes and
  `testing/synctest`.
- Wait on channels, not on a `sync.Mutex`, for anything slow: the clock of `synctest` stops while
  a goroutine waits for a mutex, so the test hangs.
- Record decisions that change the analysis as ADRs in `docs/adr/`.
- Conventional commits. Keep `README.md`, this file and `docs/02-plan.md` up to date.

## What not to do

- Never log or save audio or transcripts unless the user turned that on. Log sizes and timings.
- Never commit models, recordings or `.pando.toml`.
- Never give the `claude` child process tools, MCP servers or project settings: transcripts
  are untrusted text. `CLAUDE_CODE_DISABLE_ATTACHMENTS=1` is mandatory: without it, `@/path` in
  a transcript makes the CLI read that file.
- Never run `pw-record` without the `node.dont-*` properties: it would record another
  microphone when the chosen one is missing.
- Never capture real devices in tests or experiments without asking José first.
- Never distribute the sherpa-onnx library of the Go module: it contains GPL-3 code.
- No push, remote creation, tag or release without José's confirmation.
