# 02 · Development plan

Initial version, 2026-12-22. The project agent owns this file: refine it after M0 and keep the
status current. Each milestone ends with passing tests, updated docs and local commits.

## M0 · Prove the risky parts

Small programs in `spikes/`, results in `docs/spikes/`.

- [ ] Overlay on COSMIC: above a full-screen window, never takes the keyboard, position, click-through.
- [ ] MyGo version chosen and pinned; MyGo and sherpa-onnx work in the same binary.
- [ ] `pw-record` from microphone and from system audio: flags, delay, device change.
- [ ] Nemotron 3.5 against the English model, 160 and 560 ms: delay, CPU, memory, errors.
- [ ] Claude process: 30 or more requests, median and 95th percentile, cancelling, long sessions.

Done when each item has a number or a clear yes or no, and the analysis is corrected.
If an assumption fails, write an ADR with the alternative and continue.

## M1 · Core without UI

- [ ] `audio`, `asr`, `turn`, `llm`, `suggest` packages with interfaces, fakes and tests.
- [ ] Model download with checksum, resume and progress.
- [ ] `prompter listen --file sample.wav` prints transcript, pauses, suggestions and timings.

Done when a WAV with a mid-sentence pause gives usable continuations, and pause logic is
covered by deterministic tests with a fake clock.

## M2 · Continue mode on the desktop

- [ ] Overlay with live line, three suggestions, fade and error states.
- [ ] Main window, tray, start, pause, session notes, listening indicator.
- [ ] Unix socket and client commands; instructions for COSMIC shortcuts.

Done when it works for a 30 minute session without growing memory or losing audio, and meets
the latency target in the analysis.

## M3 · Translate mode

- [ ] System audio source, segmentation, ordered translations, optional drafts.
- [ ] Captions view: original and Spanish, source language fixed or automatic, glossary.

Done when ten minutes of an English video give ordered Spanish captions with a median delay
under 2.5 s after each segment ends.

## M4 · Usable every day

- [ ] First run: checks for `claude`, sign-in, model, layer shell, audio; privacy notice.
- [ ] Settings for thresholds, text size, position, devices, Claude profile.
- [ ] `prompter doctor`, .deb package, third-party licenses, complete README.
- [ ] Quality gates (`.sluice.toml`): gofmt, vet, tests with `-race`.

## Later

- Spanish rescue: say the missing word in Spanish and get the English phrase.
- Direct API backend. Echo cancellation. Local translation model. GNOME, macOS, Windows.

## Needs José

- Recordings of his own voice for the M0 comparison (a few minutes, kept out of git).
- Trying the overlay in a real call after M2.
- Any push, public repository, release or system package installation.
