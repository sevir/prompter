# AGENTS.md

Guide for coding agents working on prompter. Humans: see `README.md`.

## What this is

Go desktop app (MyGo native UI, Linux Wayland first) that transcribes live speech locally
and uses Claude Haiku 5.5, through the Claude Code CLI, to suggest continuations when the
speaker pauses, and to translate captions into Spanish.

Read `docs/01-analysis.md` (design and measurements) and `docs/02-plan.md` (milestones,
acceptance criteria) before changing code. Status: design only, no code yet.

## Intended layout

```
cmd/prompter/          entry point: GUI, plus the client commands (toggle, mode, ...)
internal/audio/        PipeWire capture (microphone, system audio), WAV source for tests
internal/asr/          speech recogniser interface, sherpa-onnx engine, model download
internal/turn/         pause detection and transcript state (pure logic, no I/O)
internal/llm/          backend interface, Claude Code process pool
internal/suggest/      continue mode: prompts, parsing, cancellation
internal/translate/    translate mode: segmentation, ordering
internal/ui/           MyGo views: overlay, main window, settings
internal/ipc/          Unix socket used by the client commands
internal/config/       configuration file
docs/                  analysis, plan, decisions (docs/adr/)
```

Update this section when the real layout differs.

## Conventions

- Everything in the repository is in English. UI text goes through a catalogue (es, en).
- Go >= 1.27.3 (`GOTOOLCHAIN=go1.27.3` or later). Pin MyGo and sherpa-onnx exactly.
- Only `internal/ui` and `cmd/prompter` import MyGo. Only `internal/asr` imports sherpa-onnx.
- MyGo view state is touched on the UI thread only; goroutines go through `Window.Update`.
- Tests must run without a microphone, a display, a network or a Claude login: use WAV
  fixtures, a fake recogniser and a fake `claude` executable. Real-service tests are opt-in.
- Record decisions that change the analysis as ADRs in `docs/adr/`.
- Conventional commits. Keep `README.md`, this file and `docs/02-plan.md` up to date.

## What not to do

- Never log or save audio or transcripts unless the user turned that on. Log sizes and timings.
- Never commit models, recordings or `.pando.toml`.
- Never give the `claude` child process tools, MCP servers or project settings: transcripts
  are untrusted text.
- No push, remote creation, tag or release without José's confirmation.
