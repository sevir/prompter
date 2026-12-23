# prompter

Desktop assistant for people who understand a language better than they can improvise in it.
It listens while you speak English and, when you stop to think, shows a few phrases that
could continue your sentence. A second mode shows live captions translated into Spanish.

> **Status: first version, under test.** It works from end to end with recorded speech. The
> list of what is still to be checked on a real desktop is in [`docs/02-plan.md`](docs/02-plan.md).

## What it does

- **Suggestions**: transcribes your microphone, detects a thinking pause and shows three short
  continuations in an overlay that does not take the keyboard or the mouse. They go away when
  you go on speaking.
- **Translation**: transcribes the computer's audio (a call, a video) or the microphone and
  shows the original text with its Spanish translation.

Speech recognition runs on your computer. Only the transcribed **text** and your notes are
sent to Claude (Haiku 5.5), through Claude Code.

## Requirements

- Linux with a Wayland desktop and PipeWire. Developed for COSMIC. On GNOME, which has no
  layer shell, the overlay is an ordinary window.
- [Claude Code](https://code.claude.com), signed in (`claude auth login`).
- About 1.4 GB of disk for the speech models, 1 GB of memory and up to one CPU core while
  it listens.
- Headphones, if you use the microphone in a call: with loudspeakers it also hears the others.

## Install

Build the package and install it:

```sh
scripts/build-sherpa.sh                                # once; needs cmake and g++
SHERPA_LIB=build/sherpa VERSION=0.1.0 scripts/build-deb.sh
sudo apt install ./dist/prompter_0.1.0_amd64.deb
```

Or run it from the source, with Go 1.27.3 or later and a C compiler:

```sh
go run ./cmd/prompter
```

## Use

Open **Prompter** from the applications menu, or run `prompter`. The first time it explains
what it does with your data, checks the computer and downloads the speech models (940 MB).
`prompter doctor` does the same checks in a terminal.

Write a few **session notes** before a meeting ("demo for a client, I want to propose a pilot
of two months"): suggestions are much better with them. Suggestions are ideas for wording.
Claude does not know your facts, so read before you say it.

### Keyboard shortcuts

COSMIC has no global shortcuts for applications, so bind these commands in
Settings > Keyboard > Custom shortcuts:

| Command | Action |
|---|---|
| `prompter toggle` | start or pause |
| `prompter suggest` | suggest now; again gives different ideas |
| `prompter dismiss` | hide the suggestions |
| `prompter mode continue`, `prompter mode translate` | change the mode |
| `prompter show` | open the window |

### In the terminal

```sh
prompter listen                                  # your microphone
prompter listen --file talk.wav --mode translate # a recording
prompter listen -h
```

## If something does not work

| Problem | What to do |
|---|---|
| No suggestions | `prompter doctor`; check that the level moves in the window |
| They come too early or too late | Settings > When to suggest |
| "The text is late" | The computer is too busy for real-time recognition |
| Your account has a usage limit | Suggestions share it with your other use of Claude Code |

Settings are in `~/.config/prompter/config.json` and the models in `~/.local/share/prompter`.

## Privacy

- Audio never leaves your computer, and neither audio nor text is saved unless you save it.
- The transcribed text, including what other people say, goes to Anthropic. Claude Code also
  sends the email of your account with it.
- Tell the others when you transcribe a call, and follow the rules of your country and company.
- When you share the whole screen, the others see the overlay. Share one window instead.

## Development

See [`AGENTS.md`](AGENTS.md) for the layout and the commands, and [`docs/`](docs/README.md) for
the design and the measurements.

## License

[MIT](LICENSE). [Third-party licenses](THIRD_PARTY_LICENSES.md). The speech models are
downloaded separately, and by using them you accept their licenses: the
[NVIDIA Open Model License](https://www.nvidia.com/en-us/agreements/enterprise-software/nvidia-open-model-license/)
for English, [OpenMDW-1.1](https://openmdw.ai/license/1-1/) for the other languages, and MIT for
Silero VAD.
