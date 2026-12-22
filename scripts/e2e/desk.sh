#!/usr/bin/env bash
# A private desktop for tests of the real application: Xvfb, cosmic-comp, D-Bus and PipeWire
# with virtual devices only. Nothing in it can reach the user's session or hardware.
#
#   E2E=/some/dir desk.sh start | stop | run CMD... | shot FILE.png | click X Y
#
# HOME is the real one, because the Claude CLI needs its login. All other directories are
# private. E2E_MODELS is a folder with the unpacked speech models.
set -euo pipefail
: "${E2E:?set E2E to an empty private directory}"
HERE=$(cd "$(dirname "$0")" && pwd)
MODELS=${E2E_MODELS:-$HERE/../../models}
export PROMPTER_AUDIO_LAB=$E2E/lab
RUN=$E2E/lab/run

inside() { # runs a command with only the variables of the private desktop
  env -i HOME="$HOME" PATH="$PATH" USER="$USER" LANG="${E2E_LANG:-en_US.UTF-8}" \
    XDG_RUNTIME_DIR="$RUN" PIPEWIRE_RUNTIME_DIR="$RUN" \
    XDG_CONFIG_HOME="$E2E/config" XDG_DATA_HOME="$E2E/data" XDG_STATE_HOME="$E2E/state" XDG_CACHE_HOME="$E2E/cache" \
    DBUS_SESSION_BUS_ADDRESS="unix:path=$RUN/bus" NO_AT_BRIDGE=1 GTK_A11Y=none \
    XDG_CURRENT_DESKTOP=COSMIC XDG_SESSION_TYPE=wayland "$@"
}

background() { # name command...
  local name=$1; shift
  setsid "$@" >"$E2E/log/$name.log" 2>&1 & echo "$!" >"$E2E/$name.pid"
}

case ${1:-} in
start)
  mkdir -p "$E2E"/{config,data/prompter,state,cache,log}
  ln -sfn "$(realpath "$MODELS")" "$E2E/data/prompter/models"
  "$HERE/../../spikes/audio/lab.sh" start
  # Without service directories nothing starts by itself on this bus.
  cat >"$E2E/bus.conf" <<X
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:path=$RUN/bus</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>
X
  background bus dbus-daemon --config-file="$E2E/bus.conf" --nofork
  setsid Xvfb -displayfd 3 -screen 0 1280x800x24 -nolisten tcp 3>"$E2E/display" >"$E2E/log/xvfb.log" 2>&1 & echo $! >"$E2E/xvfb.pid"
  for _ in $(seq 50); do [ -s "$E2E/display" ] && break; sleep 0.1; done
  export -f inside; export E2E RUN
  background comp bash -c 'exec env -i HOME="$E2E/state" PATH="$PATH" LANG=C.UTF-8 XDG_RUNTIME_DIR="$RUN" XDG_CONFIG_HOME="$E2E/config" \
    XDG_DATA_HOME="$E2E/data" XDG_STATE_HOME="$E2E/state" XDG_CACHE_HOME="$E2E/cache" DBUS_SESSION_BUS_ADDRESS="unix:path=$RUN/bus" \
    DISPLAY=":$(cat "$E2E/display")" COSMIC_BACKEND=winit cosmic-comp --no-xwayland'
  for _ in $(seq 100); do ls "$RUN" | grep -qE '^wayland-[0-9]+$' && break; sleep 0.1; done
  sleep 1.5
  ls "$RUN" | grep -E '^wayland-[0-9]+$' | head -1 >"$E2E/wayland"
  echo "display :$(cat "$E2E/display"), $(cat "$E2E/wayland")" ;;
stop)
  for p in comp xvfb bus; do
    [ -f "$E2E/$p.pid" ] && kill "$(cat "$E2E/$p.pid")" 2>/dev/null || true
    rm -f "$E2E/$p.pid"
  done
  "$HERE/../../spikes/audio/lab.sh" stop ;;
run)
  shift
  inside WAYLAND_DISPLAY="$(cat "$E2E/wayland")" GDK_BACKEND=wayland "$@" ;;
shot) import -display ":$(cat "$E2E/display")" -window root "$2" ;;
click) DISPLAY=":$(cat "$E2E/display")" xdotool mousemove "$2" "$3" sleep 0.2 click 1 ;;
*) echo "usage: $0 start|stop|run CMD...|shot FILE|click X Y" >&2; exit 2 ;;
esac
