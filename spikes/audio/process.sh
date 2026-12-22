#!/usr/bin/env bash
# Child process behaviour inside the private lab: lab.sh run process.sh PROBE EMITTER
PROBE=$1 EMIT=$2
case ${XDG_RUNTIME_DIR:-} in */lab/run|*/prompter-audio-lab/run) ;; *) echo "refusing: not inside the lab" >&2; exit 1;; esac
LAB=$(dirname "$XDG_RUNTIME_DIR")
REC=(stdbuf -o0 pw-record --target lab_mic_a -P '{node.dont-fallback=true node.dont-reconnect=true node.dont-move=true}' --rate 16000 --channels 1 --format s16 --raw --latency 20ms -)
alive() { kill -0 "$1" 2>/dev/null && echo alive || echo gone; }
echo "## idle sink (nothing playing)"; $PROBE watch -sink -target lab_sink_b -for 3s -latency 20ms
echo "## downmix: signal only on the left channel"
$PROBE tone -emitter $EMIT -links lab_sink_a:playback_FL -target lab_sink_a -sink -for 3s -latency 20ms | grep tone\ 1000
echo "## reader stops reading, then SIGTERM"
( "${REC[@]}" & echo $! >"$LAB/p"; wait ) | sleep 12 & sleep 7; p=$(cat "$LAB/p"); echo "  before: $(alive $p) $(cat /proc/$p/wchan)"; kill $p; sleep 1; echo "  1 s after SIGTERM: $(alive $p)"
sleep 5; echo "  after the read end closed: $(alive $p)"
echo "## reader closes the pipe"
( "${REC[@]}" & echo $! >"$LAB/p"; wait $!; echo "  child status $?" >&2 ) | head -c 3200 >/dev/null; sleep .3; echo "  $(alive $(cat $LAB/p))"
echo "## parent SIGKILL, with Pdeathsig"
$PROBE watch -target lab_mic_a -for 60s >/dev/null & g=$!; sleep 1; p=$(pgrep -P $g); kill -9 $g; sleep .3; echo "  child: $(alive $p)"
echo "## server not reachable"
PIPEWIRE_RUNTIME_DIR=/nonexistent PIPEWIRE_REMOTE=none "${REC[@]}" | wc -c; echo "  status ${PIPESTATUS[0]}"
echo "## WirePlumber killed while capturing, then restarted"
$PROBE watch -target lab_mic_a -for 8s -latency 20ms & w=$!; sleep 2; kill "$(cat $LAB/wireplumber.pid)"; echo "    killed wireplumber"; sleep 2
echo "  new capture without a session manager:"; $PROBE watch -target lab_mic_a -for 2s | sed 's/^/    /'
setsid wireplumber -p policy >>"$LAB/log/wireplumber.log" 2>&1 & echo $! >"$LAB/wireplumber.pid"; wait $w
echo "## PipeWire killed while capturing"
$PROBE watch -target lab_mic_a -for 6s -latency 20ms & w=$!; sleep 2; kill "$(cat $LAB/pipewire.pid)"; echo "    killed pipewire"; wait $w
