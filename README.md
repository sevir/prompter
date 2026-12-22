# prompter

Desktop assistant for people who understand a language better than they can improvise in it.
It listens while you speak English and, when you stop to think, shows a few phrases that
could continue your sentence. A second mode shows live captions translated into Spanish.

> **Status: design.** There is no working build yet. See [`docs/`](docs/README.md).

## What it will do

- **Continue mode**: transcribes your microphone, detects a thinking pause and shows three
  short continuations in an overlay that does not take the keyboard focus.
- **Translate mode**: transcribes the microphone or the computer's audio (a call, a video)
  and shows the original text with its Spanish translation.

Speech recognition runs on your computer. Only the transcribed **text** is sent to Claude
(Haiku 5.5) to write suggestions and translations.

## Requirements (first version)

- Linux with a Wayland desktop. Reference desktop: COSMIC. PipeWire for audio.
- `libgtk-layer-shell0`, so that the overlay stays above other windows.
- [Claude Code](https://code.claude.com) installed and signed in.
- About 700 MB of disk for the speech model.
- To build: Go 1.27.3 or later and a C compiler.

## Install and usage

To be written with the first working version.

## Privacy

Conversations can include other people. Tell them when you transcribe a call, and follow
the rules of your country and company. Audio and transcripts are not saved by default.

## License

[MIT](LICENSE). Speech models are downloaded separately and have their own licenses.
