# 02 · Development plan

Status on 2026-12-23, on `main`, public at <https://github.com/sevir/prompter>. The project agent owns this file. Each milestone ends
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

## M2 · Continue mode on the desktop: done, except on a real desktop

- [x] Overlay with live line, three suggestions, fade and error states.
- [x] Main window, tray, start, pause, session notes, listening indicator.
- [x] Unix socket and client commands; instructions for COSMIC shortcuts.
- [x] 30 minutes without growing memory or lost audio (`docs/spikes/e2e.md`).
- [x] Latency on screen: median 1.33 and 1.42 s in two runs, p95 1.75 and 1.66 s. The target is
      1.3 s and 2 s, so the median is slightly above it.

## M3 · Translate mode: done, except with a real call

- [x] System audio source, segmentation, ordered translations, optional drafts.
- [x] Captions view: original and Spanish, source language fixed or automatic, glossary.
- [x] Ten minutes of English: 148 of 148 segments in order, median delay 0.68 s, p95 0.91 s.

## M4 · Usable every day: done, except the installation

- [x] First run: checks for `claude`, sign-in, model, layer shell, audio; privacy notice.
- [x] Settings for thresholds, text size, position, devices, Claude profile.
- [x] `prompter doctor`, .deb package, third-party licenses, README.
- [x] Quality gates (`.sluice.toml`): gofmt, vet, tests with `-race`.
- [ ] Install the .deb (it needs sudo). Its content was tested without installing it.

## Known limits

- Closing the application while the speech model loads waits for the end of the load.
- The Claude Code CLI adds the email of the account to each conversation, and there is no setting
  to avoid it. It goes to Anthropic only, and lines that mention an email address are filtered.
- Quality of recognition in translate mode was not measured from end to end.

## Later

- Spanish rescue: say the missing word in Spanish and get the English phrase.
- Direct API backend. Echo cancellation. Local translation model. GNOME, macOS, Windows.

## Needs José

Nothing here can be tested without his screen, voice or permission.

1. Install the package and use the overlay over a full-screen video or call: it must stay above, let
   clicks through and never take the keyboard.
2. Real microphone and a real call, with headphones. Unplug the device in the middle.
3. A few minutes of his own voice to compare the speech models (`docs/spikes/asr.md`).
4. The tray icon in his panel, and the shortcuts in COSMIC settings.
5. Any further push, tag or release.

## Licenses of the speech models

Read on 2026-12-23; this is not legal advice. Prompter links to the files and the user downloads
them, so the package distributes no model.

- English: [NVIDIA Open Model License](https://www.nvidia.com/en-us/agreements/enterprise-software/nvidia-open-model-license/),
  version of 2025-10-24. Commercial use is allowed. Whoever uses the model accepts the agreement,
  which includes the Trustworthy AI terms and an indemnity to NVIDIA. NVIDIA can update it.
- Other languages: [OpenMDW-1.1](https://openmdw.ai/license/1-1/). Use without restrictions.
- To put the models in a package or on our own server, add a copy of each license and keep its
  notices. The English model also needs a `Notice` file with "Licensed by NVIDIA Corporation under
  the NVIDIA Open Model License".
