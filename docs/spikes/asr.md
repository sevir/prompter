# Spike: speech recognition (M0)

2026-12-22. Code: `spikes/asr`. Library: `github.com/k2-fsa/sherpa-onnx-go` v1.13.8 (ONNX Runtime 1.28.2), CPU only,
Intel Core Ultra 9 285, 24 cores. **[M]** measured here, **[D]** from documentation or source, **[N]** not verified.

## Decision

| | Continue mode | Translate mode |
|---|---|---|
| Model | **Nemotron Speech Streaming EN, 160 ms, int8** | **Nemotron 3.5, 560 ms, int8** |
| Threads | 1 (see below; the spike proposed 2) | 1 |
| Language option | none (English only) | `en`, `es`, ... or `auto` |
| Cost while running, whole program | 0.8 cores, 0.95 GB RSS | 0.2 cores, 1.0 GB RSS |

**One thread, decided on 2026-12-23 [M].** The measurements below ran without the pauses of a live
source. In the application, the pool threads of ONNX Runtime spin between blocks: with two threads
`prompter listen --offline` used 2.98 cores in continue mode and 2.55 in translate mode, against 0.82
and 0.23 with one. Cost in delay, 16 sentences at real pace, with silence injected, load average 11:

| EN 160 | Any word, median / p95 | Text settled, median / p95 | Decoder busy |
|---|---|---|---|
| 1 thread | 393 / 810 ms | 186 / 497 ms | 60 % |
| 2 threads | 364 / 786 ms | 151 / 387 ms | 41 % |


- The English model beats 3.5 on every English set, and clearly on Spanish-accented English: 10.3 % against 14.4 %
  errors over 3,140 words at 160 ms. This contradicts the analysis, which proposed 3.5 for both modes.
- 560 ms for translation: it has the lowest error rate of the 3.5 builds and costs about 40 % of the CPU of 160 ms.
  Words appear about 0.14 s later in the median, which the 2.5 s target can absorb.
- If the translation source is fixed to English, reuse the English model.
- Both models loaded need about 2 GB. Load the second one on demand.

## Models

All from `https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/`. SHA-256 computed after download; it
matches the digest that GitHub publishes. **[M]**

| Archive | Download, bytes | SHA-256 |
|---|---|---|
| `sherpa-onnx-nemotron-speech-streaming-en-0.6b-160ms-int8-2026-04-25.tar.bz2` | 463,945,198 | `0ae73a41cd51599dc7cac9ac083d9d35de53d762ca45923505fde47a3751814b` |
| `sherpa-onnx-nemotron-speech-streaming-en-0.6b-560ms-int8-2026-04-25.tar.bz2` | 463,945,051 | `78e2b79fcf7271553a74402a76b771b09ea40117a39566a79f52235b23db6358` |
| `sherpa-onnx-nemotron-3.5-asr-streaming-0.6b-160ms-int8-2026-06-11.tar.bz2` | 475,273,363 | `a81909a1780d84cff16d73c15e13e67d9d81d8839faf14870d507d8499f7a61a` |
| `sherpa-onnx-nemotron-3.5-asr-streaming-0.6b-320ms-int8-2026-06-11.tar.bz2` | 475,272,949 | `5f311142337a5c161e92d49f7a3009d8607d3836f39d610bff5307c74d1d2c53` |
| `sherpa-onnx-nemotron-3.5-asr-streaming-0.6b-560ms-int8-2026-06-11.tar.bz2` | 475,271,763 | `c6bf5e0df765f9d5b43bc9e0536d4b4b3e7d40bdf5ecf13e45f134c51c05ae3a` |
| `silero_vad.onnx` (single file) | 643,854 | `9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6` |
| `silero_vad.int8.onnx` (single file) | 212,860 | `c36d490aff5ab924ca6c7aeec4d8f6bd3d22db6fa17611b9c5b17eae58ac3a20` |

The 320 ms build of 3.5 is published but missing from the documentation page. The English model has no 320 ms build.

Each archive unpacks to one directory with the archive's name:

| File | English, bytes | 3.5, bytes |
|---|---|---|
| `encoder.int8.onnx` | 652,916,849 | 657,601,518 (560 ms: 657,601,403) |
| `decoder.int8.onnx` | 7,257,753 | 14,978,075 |
| `joiner.int8.onnx` | 1,735,862 | 9,504,438 |
| `tokens.txt` | 8,952 | 131,440 |
| `README.md`, `test_wavs/` | not needed | not needed |
| Total unpacked | 662.7 MB | 684.6 MB |

On this machine they are in `/www/prompter/models/<archive name>/`, and the VAD in `models/silero-vad/`. The archives
themselves were removed after unpacking.

## Results

### Word error rate [M]

One stream per item, 0.5 s of silence before and 1.5 s after. Language given. Lower case, no punctuation, fillers
(uh, um) ignored. Errors in percent.

| Set | Words | EN 160 | EN 560 | 3.5 160 | 3.5 320 | 3.5 560 |
|---|---|---|---|---|---|---|
| Spanish-accented English, read (L2-ARCTIC, 4 speakers) | 1,251 | **9.4** | 8.2 | 12.9 | 11.8 | 10.2 |
| Spanish-accented English, conversation (EdAcc, 2 speakers) | 1,379 | **12.3** | 12.0 | 17.3 | 16.0 | 15.7 |
| Spanish-accented English, story told freely (L2-ARCTIC suitcase, 4 speakers) | 510 | **7.1** | 6.7 | 10.2 | – | 10.4 |
| Native English, read (LibriSpeech dev-clean-2) | 1,272 | **2.4** | 2.0 | 3.5 | – | 2.8 |
| English, FLEURS test (many very quiet files) | 1,226 | **11.0** | 10.0 | 14.0 | 13.3 | 13.0 |
| Spanish, FLEURS dev | 1,431 | – | – | 6.4 | 6.2 | **5.7** |

Precision: for 1,300 words the 95 % interval is roughly ±1 to ±2 points, and wider in practice because there are few
speakers. English against 3.5 is consistent over all sets; 160 against 560 ms on one set is not conclusive.
José's voice is not in the sample.

### Speed and memory [M]

Ten LibriSpeech items (about 2 minutes), one process, load average 3 to 6 (up to 17 for the last two rows of 4 threads).
RTF is processing time divided by audio time. "Cores" is CPU time divided by audio time.

| Model | RTF 1 / 2 / 4 threads | Cores 1 / 2 / 4 threads | Load | RSS |
|---|---|---|---|---|
| EN 160 | 0.49 / 0.34 / 0.29 | 0.49 / 1.33 / 2.82 | 1.4 s | 950 MB |
| EN 560 | 0.17 / 0.13 / 0.10 | 0.17 / 0.51 / 1.02 | 1.5 s | 950 MB |
| 3.5 160 | 0.44 / 0.33 / 0.24 | 0.44 / 1.29 / 2.40 | 1.1 s | 990 MB |
| 3.5 320 | 0.24 / 0.18 / 0.15 | 0.24 / 0.73 / 1.47 | 1.1 s | 980 MB |
| 3.5 560 | 0.18 / 0.12 / 0.10 | 0.18 / 0.50 / 0.99 | 1.1 s | 985 MB |

- Load times are with the files in the page cache. The first load from disk is **[N]**.
- The documented 0.16 (EN 560 ms, one thread) is confirmed. 160 ms costs almost three times as much.
- More threads mostly burn CPU: ONNX Runtime threads spin while they wait. Two threads is the compromise.
- **A busy machine breaks real time at 160 ms.** With a load average of 42 (parallel compilation), two threads reached
  RTF 1.3 and text arrived seconds late (median 1.1 s, worst 8 s). The engine must measure its backlog (audio received
  minus audio decoded) and show it.

### Delay [M]

40 sentences with human phone annotations (L2-ARCTIC), 40 ms blocks. A word counts when it appears whole and does not
change again. Negative values mean the word was recognised before it ended.

EN 160 ms at real-time pace, 2 threads, load average 4 to 7, computing time included:

| | Median | p90 | p95 | Max |
|---|---|---|---|---|
| Any word, after its end | 351 ms | 672 ms | 764 ms | 941 ms |
| **Final text settled, after the last word** | **161 ms** | **392 ms** | **519 ms** | **541 ms** |
| The same, 0.32 s of silence injected 0.2 s after the last word | 156 ms | 381 ms | 385 ms | 394 ms |

Words in the middle of a sentence are slower than the last one: the model waits for context, silence resolves it.

All models without computing time (audio position only), 1 thread:

| | Any word, median / p90 | Text settled, median / p90 / max |
|---|---|---|
| EN 160 | 290 / 610 ms | 100 / 330 / 480 ms |
| EN 560 | 460 / 800 ms | 210 / 420 / 640 ms |
| 3.5 160 | 360 / 600 ms | 180 / 340 / 640 ms |
| 3.5 320 | 400 / 690 ms | 240 / 490 / 800 ms |
| 3.5 560 | 500 / 790 ms | 250 / 530 / 730 ms |

Real-pace runs of the other four models were cut for time **[N]**; add about one block of computing (55 ms for EN 160).

**Effect on the budget.** At `T_ask` = 350 ms the text is complete in most cases but not all: about one in ten sentences
still changes. With injection it settles by about 390 ms at worst. So: inject when the VAD reports silence, send the
request at `T_ask`, and compare the text once more at about 400 ms; resend only if it changed.

## Behaviour

**Partials only grow [M].** No rewrite in any run (`new` always had `old` as a prefix). Partials do end in half words
("twent", "sho"), so do not treat the last word as complete before silence.

**Pauses in the middle of a sentence [M].** EN 160, 40 sentences, pause inserted at a word boundary, -66 dBFS noise:

| Pause | WER without pause | WER with pause | Texts that changed |
|---|---|---|---|
| 1 s | 5.0 % | 5.0 % | 4 of 40 |
| 2 s | 5.0 % | 5.5 % | 6 of 40 |
| 2 s, digital silence | 5.0 % | 5.0 % | 8 of 40 |
| 3 s | 5.0 % | 5.7 % | 7 of 40 |
| 2 s, with 0.32 s injected at 0.2 s | 5.0 % | 5.3 % | 5 of 40 |

Text already shown stays, nothing is duplicated and the sentence continues in lower case. The changes seen are single words
("proposed" to "proposal"). No full stop is added at the pause (0 of 40). 3.5 at 160 ms is more sensitive:
7.9 % to 9.6 % with 2 s.

**Flushing [M].** The last word needs following audio, not the end of the stream. A live microphone supplies it. To speed it
up, call `AcceptWaveform` with 0.32 s of zeros and decode: the stream goes on normally. 0.16 s helps less (max 320 ms
instead of 230 ms, computing excluded); 0.48 s adds nothing over 0.32 s. Do not use `InputFinished`: it closes the stream **[D]**.

**Silence before speech [M].** A new stream that starts directly with speech loses its first word. With 3.5 160 on the
read accented set: 20.4 % errors without lead-in, 12.9 % with 0.5 s of silence. Feed 0.5 s of zeros into every new stream,
and never start a stream when speech starts. Upstream gives the same advice (issue 3782).

**Reset [M].** `Reset` clears the text and the encoder state **[D]**. Called inside a 2 s pause it raised errors from
5.0 % to between 6.0 and 7.2 %, against 5.5 % without it; the next text starts with a capital and there is no leading
space, so join segments with a space. Avoid it during a sentence. An unreleased upstream option, `keep_encoder_states`,
exists on `master` only **[D]**.

**Long sessions [M].** 13 minutes in one stream, faster than real time, no reset:

| | RSS after load | 1 min | 13 min | WER, first / last minute | `GetResult` at the end |
|---|---|---|---|---|---|
| EN 160 | 919 MB | 961 MB | 980 MB | 12.0 / 12.9 % | 1.7 ms for 9.6 kB |
| 3.5 560 (Spanish) | 981 MB | 1,024 MB | 1,049 MB | 14.4 / 6.9 % | 2.3 ms for 9.1 kB |

No slowdown or loss of quality. Memory grows by about 2 MB per minute. `GetResult` copies the whole text each time and
grows linearly; reset after a long silence (for example 10 s, or 30 minutes of text) followed by 0.5 s of zeros. Hours are **[N]**.

**Punctuation and case [M].** Both models write capitals and commas, and full stops only once the next sentence begins: the last
sentence normally has none. **A missing full stop does not mean that the sentence is unfinished**, so section 4.3 of the
analysis cannot rely on it. Decide from the last words.

**Language option [M].** `SetOption("language", "es")` per stream, on 3.5 only. `auto` is as good as the given language
(560 ms: Spanish 5.5 against 5.7 %, accented 10.0 against 10.2 %, conversation 16.8 against 15.7 %). An unknown code prints a warning and uses
`auto`. The detected language is removed from the result and is not available in Go in v1.13.8 **[D]**. Changing language during
a stream is **[N]**.

**Level [M].** Very quiet audio (peak below 0.01) loses words. Scaling the FLEURS files to a normal peak lowered 3.5 160 from 14.0 %
to between 9.1 and 10.0 %. Normal levels are not sensitive. Show an input meter and warn when the level is low.

**API traps [D].** `AcceptWaveform` with an empty slice panics. A missing model file or an unsupported decoding method ends
the process, so check files first. Only `greedy_search` works in v1.13.8 for these models; hotwords need `master`.
A stream is not safe for concurrent use: give it one goroutine.

## Silero VAD

`NewVoiceActivityDetector(&VadModelConfig, bufferSeconds)`, `AcceptWaveform`, `IsSpeech`, and `IsEmpty`/`Pop` to discard the
segments it stores. There is no access to the probability. **[D]**

Recommended: threshold 0.5, `MinSilenceDuration` 0.1, `MinSpeechDuration` 0.05, `WindowSize` 512, `MaxSpeechDuration` 3600. **[M]**

| Read accented set, 120 sentences | Median | p90 | p95 | Max |
|---|---|---|---|---|
| Speech start detected after it begins | 150 ms | 190 ms | 220 ms | 250 ms |
| Resumed speech detected | 170 ms | 210 ms | 230 ms | 440 ms |
| Final stop detected after the last word | 150 ms | 200 ms | 220 ms | 290 ms |
| Stop in the middle of a sentence | 180 ms | 310 ms | 360 ms | 480 ms |

- CPU: 0.2 % of one core. The int8 file is not faster (0.5 %).
- **Usable for 350 and 900 ms.** Run the timer in audio time and count from the stop event minus 0.15 s. The 350 ms timer found 43 of 44
  annotated gaps with 4 false alarms. In free speech (default `MinSpeechDuration` 0.1) it found 72 of 75 with 12 false alarms;
  900 ms found 26 of 33 with 7. Most 900 ms misses are gaps of 1.0 to 1.1 s, or gaps with breathing or noise.
- Breathing and noise delay the stop by up to 0.7 s. With added noise at -46 dBFS only 56 of 75 short gaps were found.
- Do not set `MinSilenceDuration` to 350 ms: it hides short gaps and gives one threshold only.
- During long noise the 30 s buffer grows and prints a warning. No data is lost.

## Go usage

```go
rec := sherpa.NewOnlineRecognizer(&cfg) // greedy_search, NumThreads 2, EnableEndpoint 0; check files first
st := sherpa.NewOnlineStream(rec)
// 3.5 only: st.SetOption("language", "en")
st.AcceptWaveform(16000, make([]float32, 8000)) // 0.5 s: a cold stream loses the first word

for block := range audio { // 20 to 40 ms, one goroutine owns st and vad
	vad.AcceptWaveform(block)
	for !vad.IsEmpty() { vad.Pop() }
	st.AcceptWaveform(16000, block)
	if wasSpeech && !vad.IsSpeech() {
		st.AcceptWaveform(16000, make([]float32, 5120)) // 0.32 s: flush the last word
	}
	wasSpeech = vad.IsSpeech()
	for rec.IsReady(st) { rec.Decode(st) }
	if t := rec.GetResult(st).Text; t != last { last = t; publish(t) }
}
```

Injected silence moves the model's timestamps: keep the audio clock outside the recogniser. Endpointing stays off.

## Licences

**The prebuilt Go library contains espeak-ng (GPL-3). [M]** `libsherpa-onnx-c-api.so` in `sherpa-onnx-go-linux` v1.13.8 has
the functions `espeak_Initialize`, `espeak_SetVoiceByName`, `espeak_ng_PrintStatusCodeMessage` and `piper::phonemize_eSpeak`. They are
local symbols, so `nm -D` does not show them; use `nm`. (Searching for "espeak" without the underscore also matches "OnnxSpeaker".)
Do not distribute binaries with this library unless GPL-3 is accepted for the whole.

**A build without TTS works with the unmodified Go module. [M]** Built from the v1.13.8 source in 73 s with 8 jobs:

```sh
cmake -S sherpa-onnx-1.13.8 -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=ON \
  -DSHERPA_ONNX_ENABLE_TTS=OFF -DSHERPA_ONNX_ENABLE_SPEAKER_DIARIZATION=OFF -DSHERPA_ONNX_ENABLE_BINARY=OFF \
  -DSHERPA_ONNX_ENABLE_PORTAUDIO=OFF -DSHERPA_ONNX_ENABLE_WEBSOCKET=OFF \
  -DSHERPA_ONNX_BUILD_C_API_EXAMPLES=OFF -DSHERPA_ONNX_USE_PRE_INSTALLED_ONNXRUNTIME_IF_AVAILABLE=OFF
cmake --build build -j8 --target sherpa-onnx-c-api
```

No espeak symbols or strings remain, the library shrinks from 5.1 to 3.4 MB, the C API keeps stubs for the TTS calls so Go links, and
the error rate on ten items is identical. Use it through a `replace` of `sherpa-onnx-go-linux` by a copy with these two files. CMake
downloads its dependencies, so a release build needs network access or a cache.

**Files to ship:** `libsherpa-onnx-c-api.so` (own build) and `libonnxruntime.so` (27 MB), beside the binary, with rpath `$ORIGIN`.
`libsherpa-onnx-cxx-api.so` is not needed. The module's default rpath points to the Go module cache.

| Item | Licence |
|---|---|
| sherpa-onnx / ONNX Runtime / Silero VAD | Apache-2.0 / MIT / MIT (last two **[N]**: not re-read here) |
| Nemotron Speech Streaming EN | NVIDIA Open Model License Agreement (read it before redistributing the model) |
| Nemotron 3.5 ASR Streaming | OpenMDW-1.1 |
| FLEURS / LibriSpeech | CC BY 4.0 (LibriSpeech **[N]**: not re-read) |
| EdAcc | CC BY-SA |
| L2-ARCTIC (`chikingsley/l2-arctic-manual-v5.0-16k`) | CC BY-NC 4.0: local tests only, never redistribute |

The English model has a different licence from the one recorded in the analysis for 3.5. The app downloads models from upstream, so it
does not redistribute them.

## Repeat with your own voice

Record a few minutes, one sentence or short paragraph per file, with a real pause in some. Then, from `/www/prompter/spikes/asr`:

```sh
mkdir -p ../../models/jose                        # ignored by git
ffmpeg -i take1.m4a -ar 16000 -ac 1 -c:a pcm_s16le ../../models/jose/take1.wav
printf 'take1\ttake1.wav\ten\tThe exact words that I said\n' >> ../../models/jose/manifest.tsv

export GOTOOLCHAIN=go1.27.3; go build -o asr .
M=../../models/sherpa-onnx-nemotron
for m in $M-speech-streaming-en-0.6b-160ms-int8-2026-04-25 $M-speech-streaming-en-0.6b-560ms-int8-2026-04-25 \
         $M-3.5-asr-streaming-0.6b-160ms-int8-2026-06-11 $M-3.5-asr-streaming-0.6b-560ms-int8-2026-06-11; do
  ./asr wer -model $m -manifest ../../models/jose/manifest.tsv -v
done
```

Other commands: `asr live` (real pace; `-v` prints every partial with its time), `pause`, `long`, `vad`. `live` statistics, `pause` and `vad`
need word times in a fifth column. `../../models/testdata/manifest.tsv` has ready examples: English, Spanish, accented speech with natural
pauses (`edacc-*`, `spont-*`), and one LibriSpeech sentence with 1, 2 and 3 s inserted at 6.41 s (`*-pause1s`, `2s`, `3s`).

## Open

- José's voice and microphone; both models on it.
- Real-pace delay for models other than EN 160; sessions of hours; first load from disk.
- GPU: the Go libraries are CPU builds. Not needed at these speeds.
