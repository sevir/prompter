# 02 · Development plan

Status on 2026-12-23, on branch `feat/v1`. The project agent owns this file. Each milestone ends
with passing tests, updated docs and local commits.

## M0 · Prove the risky parts: done

Results in `docs/spikes/`, corrections in the analysis, one ADR.

- [x] Overlay on COSMIC: position, click-through, never takes the keyboard (nested compositor).
- [x] MyGo v0.11.1 pinned; it works with sherpa-onnx in one binary.
- [x] `pw-record` from microphone and from system audio: flags, delay, device change.
- [x] Speech models: delay, CPU, memory, errors. One model per mode (ADR 0001).
- [x] Claude process: median and 95th percentile, cancelling, long sessions.

## M1 · Core without UI: done

- [x] `audio`, `asr`, `turn`, `llm`, `suggest`, `translate`, `session` with fakes and tests.
- [x] Model download with checksum, resume and progress; done once with the real files.
- [x] `prompter listen --file sample.wav` prints transcript, pauses, suggestions and timings.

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
