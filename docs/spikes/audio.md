# Spike: `pw-record` as the capture backend

Date: 2026-12-22. PipeWire 1.6.8, WirePlumber 0.5.12, server at 48 kHz, quantum 1024.
Code: `spikes/audio/`.

**Answer: yes, `pw-record` is good enough for microphone and system audio, but not with the
command in the analysis.** That command has two faults:

1. It delivers audio in 128 ms blocks whatever `--latency` says. Fix: `stdbuf -o0`.
2. If the chosen device is missing or disappears, it silently records another microphone.
   Fix: three `node.dont-*` properties.

With both fixes, a sample reaches Go 17 ms (median) and 23 ms (p95) after it enters the
graph, for 0.3 % of one core and 10 MB.

Labels: **[M]** measured, **[S]** read in the pw-cat 1.6.8 source or the installed
WirePlumber scripts, **[N]** not verified.

## Command lines

Microphone:

```
stdbuf -o0 pw-record --target <node.name> \
  -P '{ node.dont-fallback=true node.dont-reconnect=true node.dont-move=true
        state.restore-props=false state.restore-target=false }' \
  --rate 16000 --channels 1 --format s16 --raw --latency 20ms -
```

System audio: the same with `stream.capture.sink=true` added to `-P` and a **sink** name as
the target.

| Part | Why |
|---|---|
| `stdbuf -o0` | `pw-record` writes with `fwrite` to a fully buffered stdout: 4096 bytes = 128 ms [M, S]. `stdbuf` (coreutils) execs the command, so the PID and signals are unchanged [M]. |
| `--raw` | Headerless samples from the first byte [M]. Without it, stdout gets a little-endian AU file (`dns.` magic, 24-byte header) [M]. |
| `--target` | Accepts `node.name` or `object.serial` [M name, S serial]. Store the name: serials change. The `id` that `wpctl` prints is **not** the serial. |
| `node.dont-fallback` | Missing target is an error instead of "use the default" [M]. |
| `node.dont-reconnect` | A linked stream is never moved to another node [S]; see "follows the default" below [M]. |
| `node.dont-move` | Ignores moves requested through metadata, e.g. by a mixer application [S]. |
| `state.restore-*` | WirePlumber saves and restores volume and mute per `media.role`, and `pw-record` uses `Music`, so a mute applied to another such stream could be applied to ours [S]. With the property set, no state is saved [M]. |
| `--latency 20ms` | Sets the quantum; see the table below [M]. |

## Delay and chunk size [M]

A test source (`emitter.c`) writes a click into the graph and logs the cycle time on
`CLOCK_MONOTONIC`; the Go probe timestamps each pipe read on the same clock. 50 clicks per
row, at random positions. "Delay" is from the moment a sample would be captured to the
return of `Read` in Go.

| Command | Node | Quantum | Chunk (samples) | Interval, median / p95 | Delay, median | Delay, p95 |
|---|---|---|---|---|---|---|
| analysis (100 ms default, buffered) | mic | 1024 | 2048 | 128.0 / 128.7 ms | 111.3 ms | 163.9 ms |
| `--latency 20ms`, buffered | mic | 512 | 2048 | 128.0 / 128.3 ms | 93.5 ms | 145.9 ms |
| `stdbuf`, 100 ms | mic | 2048 | 683 | 42.7 / 42.9 ms | 66.9 ms | 86.0 ms |
| `stdbuf`, 40 ms | mic | 1024 | 341 | 21.3 / 21.8 ms | 36.1 ms | 44.0 ms |
| **`stdbuf`, 20 ms** | mic | 512 | 171 | 10.7 / 10.9 ms | **17.4 ms** | **22.7 ms** |
| **`stdbuf`, 20 ms** | sink monitor | 512 | 171 | 10.7 / 10.9 ms | **17.1 ms** | **22.7 ms** |
| `stdbuf`, 10 ms | mic | 256 | 85 | 5.3 / 5.5 ms | 9.9 ms | 12.4 ms |
| `stdbuf`, 20 ms, real server | mic | 512 | 171 | 10.7 / 11.9 ms | 17.3 ms | 22.7 ms |
| `stdbuf`, 20 ms, real server | sink monitor | 512 | 171 | 10.7 / 12.1 ms | 17.7 ms | 22.9 ms |

- Other sink-monitor rows match the microphone within 3 ms.
- The nodes were virtual. Real hardware adds its own ADC, USB or Bluetooth delay [N].
- 20 ms is the recommendation: 10 ms gains 8 ms and doubles the wake-ups. A lower quantum
  applies to every stream on the same device, not only ours.
- First bytes arrive 15 to 20 ms after start in most runs; the slowest was 234 ms.
- Chunks are neither constant nor aligned to the recogniser's frames. Accumulate them.

## Resampling and mixing [M]

- 16000.0 Hz measured over 25 s. A 1 kHz tone at 0.5 comes out at 0.5000 with 93 dB SNR.
- A 10 kHz tone, above the 8 kHz limit, is removed completely: no aliasing. 7 kHz is
  attenuated by 6.8 dB with the default quality 4, which should not matter for speech.
- Stereo sinks are averaged to mono: a signal on one channel only arrives at half amplitude.

## Failures

| Event | Without the properties | With the properties |
|---|---|---|
| Target name does not exist | **Records the default microphone, no message** [M] | Exits in about 10 ms, status 1, stderr `defined target not found` [M] |
| Sink name without `stream.capture.sink` | **Records the default microphone** [M] | Exits, same error [M] |
| Device removed | **Moves to another microphone in about 10 ms, no message**; moves back when it returns [M] | Exits within 40 ms, same error [M] |
| Default changes, explicit target | Normally stays. But if the target was the default when any graph rescan happened (for example another stream opening), it starts to **follow the default** [M] | Stays [M] |
| Default changes, `--target auto` | Moves, after about 10 ms of zeros (source and sink) [M] | Not applicable |
| Nothing playing on the sink | Continuous zeros, no stall [M] | Same [M] |
| WirePlumber stops | - | Process stays alive, **no bytes**; recovered when WirePlumber came back [M] |
| Started without WirePlumber | - | Alive, no bytes, no error [M] |
| PipeWire stops | - | Exits at once, `connection error` [M] |
| PipeWire not reachable at start | - | Exits, status 1, `pw_context_connect() failed` [M] |

`node.linger=true` keeps the process alive after a device is removed, but it then delivers
endless zeros, which look exactly like silence [M]. Do not use it.

The default-change rows were measured by changing the default of the private test server.
Not run on the real desktop [N].

## Process behaviour [M]

- CPU 0.2 to 0.3 % of one core at 20 ms; RSS 9.6 to 10.1 MB.
- SIGTERM: exits within about 10 ms. **The status is 1 even on a clean stop**, so it carries
  no information. Decide from "did we ask it to stop" and stderr.
- If Go stops reading, the pipe holds about 2 s. After that audio is dropped without notice
  (a 5 s pause lost about 2.9 s), and the child **ignores SIGTERM** while blocked in the
  write. Closing the read end or SIGKILL ends it.
- If the reader dies, the next write kills the child (SIGPIPE). A stalled child does not
  write, so also set `Pdeathsig`: with it, killing the parent with SIGKILL removed the child.
  Linux ties this signal to the parent *thread*: start the child from a goroutine that holds
  `runtime.LockOSThread` until `Wait` returns [N].

## Listing devices

`pw-dump` prints a JSON array; one call takes about 20 ms [M]. Use objects with `type`
`PipeWire:Interface:Node`:

| Field in `info.props` | Use |
|---|---|
| `media.class` | `Audio/Source` or `Audio/Source/Virtual`: microphone. `Audio/Sink`: system audio. `Audio/Duplex` also exists [N]. `Stream/*` are applications: ignore. |
| `node.name` | Stable key for the configuration and `--target` |
| `node.description` | Label, already localised |
| `node.nick` | Short label, often better ("LG ULTRAWIDE"); may be missing |
| `device.api` | `alsa`, `bluez5`; missing on virtual nodes |

`info.state` is `running`, `idle` or `suspended`; suspended devices are usable.

Current defaults: the object of type `PipeWire:Interface:Metadata` whose
`props["metadata.name"]` is `default` has a `metadata` array:

- `default.audio.source` and `default.audio.sink`, `value.name`: in use now. **Use these.**
- `default.configured.audio.*`: the user's preference, which may be absent. On this machine
  both name a disconnected Bluetooth headset.
- The default source can be a *sink*: seen in the lab when a sink had the same priority as
  the microphones [M]. Check the class before calling it a microphone.

`pw-dump -m` keeps running and prints one more JSON array per change: a removed object has
`"info": null` and no type, and a default change repeats the metadata object [M]
with only the changed keys; deleted keys are not identified [M]. A
`json.Decoder` reads this stream directly. Decode with `UseNumber`: PIDs become `4.0e+06`
as `float64`, which breaks string comparison.

Opening a Bluetooth headset's microphone will probably switch it to the lower-quality
headset profile, because WirePlumber's autoswitch setting is on here [N].

## Recommended design for `internal/audio`

1. **`Source` interface** delivering 16 kHz mono `[]int16` with timestamps; the `pw-record`
   and WAV sources implement it. libpipewire or `malgo` are not needed.
2. **Always pass an explicit target and the properties. Never `auto`.** "System default" is
   an application setting: resolve the name from metadata, pass it, and restart the child
   when a `pw-dump -m` watcher reports a new default. This keeps the UI able to say which
   device is open.
3. **Verify the link after starting**: find the client by `application.process.id`, its node,
   and the links into it. All must come from the target. Otherwise kill the child and discard
   the bytes unread. The probe does this (`linkedTo` in `main.go`).
4. **Reader goroutine** that only reads and hands over to a bounded queue. If the queue is
   full, drop and count: never stop reading.
5. **Watchdog**: healthy capture always delivers bytes, even in silence. No bytes for 500 ms
   (1 s after start) means a stall: report "audio service not responding", kill and retry.
   Zeros alone are not an error. Several seconds of *exact* zeros from a microphone can show
   a "muted?" hint.
6. **Exit handling**: `defined target not found` means device lost: show it, wait for the
   node name to reappear in the watcher, restart. Do not switch to another microphone without
   the user. Anything else: retry after 0.25, 0.5, 1, 2, then every 5 s; reset after 10 s of
   healthy capture. Keep stderr for diagnostics (it contains no audio) and run the child with
   `LC_ALL=C`, because part of the text is localised.
7. **Stop**: SIGTERM while still reading until EOF, 500 ms limit, then SIGKILL.
8. **Gaps**: tell the recogniser when a restart happened, so that it closes the segment
   instead of joining two unrelated pieces.
9. **`prompter doctor`** checks `pw-record`, `pw-dump` and `stdbuf`, and that WirePlumber
   runs. The .deb depends on the package with the PipeWire tools and on coreutils.

The thresholds in 5 to 7 are proposals, not measurements.

## How it was tested

- `lab.sh` starts a private PipeWire and WirePlumber with their own socket and state and the
  `policy` profile, which loads no hardware monitors. No real device exists there, so a
  fallback can only reach a test node. All failure tests ran in it.
- `real.sh` repeated three latency runs on the desktop's server with two temporary virtual
  nodes at the lowest priority. The probe checked its links before reading. Afterwards the
  nodes were gone, and the defaults and WirePlumber's state files were unchanged.
- No real microphone or real playback was captured, and nothing was played on real speakers.
- The first runs of the delay table and the failure tests did not yet have the
  `state.restore-*` properties; the real-server runs did, with the same delay.

```
cd spikes/audio; T=$(mktemp -d); export PROMPTER_AUDIO_LAB=$T/lab
gcc -O2 -o $T/emitter emitter/emitter.c $(pkg-config --cflags --libs libpipewire-0.3) -lm
GOTOOLCHAIN=go1.27.3 go build -o $T/probe .
./lab.sh start
./lab.sh run $T/probe latency -target lab_mic_a -links lab_mic_a:input_MONO -emitter $T/emitter -latency 20ms
./lab.sh run ./lifecycle.sh $T/probe $T/emitter
./lab.sh run ./process.sh $T/probe $T/emitter   # last: it stops the lab's PipeWire
./lab.sh stop
```

## Manual checks for José

Both print only link and state information; the audio goes to `/dev/null`.

1. Real default change. Start this, change the output device in COSMIC's sound settings, and
   check that the link still names the original sink:
   ```
   S=$(pw-metadata 0 default.audio.sink | sed -n 's/.*"name":"\([^"]*\)".*/\1/p')
   pw-record --target "$S" -P '{ stream.capture.sink=true node.dont-fallback=true node.dont-reconnect=true node.dont-move=true }' --raw - >/dev/null &
   pw-link -l | grep -A2 'pw-record:input'   # before and after the change
   kill %1
   ```
2. Unplug the USB microphone during this command. Expected: it exits with
   `defined target not found`.
   ```
   M=$(pw-metadata 0 default.audio.source | sed -n 's/.*"name":"\([^"]*\)".*/\1/p')
   pw-record --target "$M" -P '{ node.dont-fallback=true node.dont-reconnect=true node.dont-move=true }' --raw - >/dev/null
   ```
