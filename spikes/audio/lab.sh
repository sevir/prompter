#!/usr/bin/env bash
# Private PipeWire + WirePlumber instance with NO hardware monitors.
# It has its own socket and state directory, so nothing run inside it can see
# the real microphone, the real speakers or the user's default devices.
#
#   lab.sh start | stop | run CMD... | nodes
set -euo pipefail
LAB=${PROMPTER_AUDIO_LAB:-${TMPDIR:-/tmp}/prompter-audio-lab}
export XDG_RUNTIME_DIR=$LAB/run XDG_STATE_HOME=$LAB/state XDG_CONFIG_HOME=$LAB/config
export PIPEWIRE_RUNTIME_DIR=$LAB/run DBUS_SESSION_BUS_ADDRESS=disabled:
unset PIPEWIRE_REMOTE WAYLAND_DISPLAY DISPLAY || true

mksink() { # name media.class channels position priority
  pw-cli create-node adapter "{ factory.name=support.null-audio-sink node.name=$1 \
    node.description=\"Lab $1\" media.class=$2 audio.channels=$3 audio.position=[$4] \
    priority.session=$5 monitor.channel-volumes=false state.restore-props=false object.linger=true }" >/dev/null
}

case ${1:-} in
start)
  mkdir -p "$LAB"/{run,state,config,log}; chmod 700 "$LAB/run"
  setsid pipewire >"$LAB/log/pipewire.log" 2>&1 & echo $! >"$LAB/pipewire.pid"
  for _ in $(seq 50); do [ -S "$LAB/run/pipewire-0" ] && break; sleep 0.1; done
  WIREPLUMBER_DEBUG=${WP_DEBUG:-2,s-linking:4} setsid wireplumber -p policy >"$LAB/log/wireplumber.log" 2>&1 & echo $! >"$LAB/wireplumber.pid"
  sleep 1.5
  mksink lab_sink_a Audio/Sink 2 FL,FR 1000
  mksink lab_sink_b Audio/Sink 2 FL,FR 900
  mksink lab_mic_a Audio/Source/Virtual 1 MONO 2000
  mksink lab_mic_b Audio/Source/Virtual 1 MONO 1900
  sleep 0.7; "$0" nodes ;;
stop)
  for p in wireplumber pipewire; do
    [ -f "$LAB/$p.pid" ] && kill "$(cat "$LAB/$p.pid")" 2>/dev/null || true; rm -f "$LAB/$p.pid"
  done ;;
nodes) pw-cli ls Node | grep -E 'node.name|media.class' ; pw-metadata | grep default || true ;;
mksink) shift; mksink "$@" ;;
run) shift; exec "$@" ;;
*) echo "usage: $0 start|stop|nodes|mksink|run CMD..." >&2; exit 2 ;;
esac
