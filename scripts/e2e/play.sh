#!/usr/bin/env bash
# play.sh NODE FILE.wav: plays into a virtual sink or a virtual microphone. The policy does
# not link a player to a microphone, so the link is made here.
set -euo pipefail
name=e2e-player-$$
pw-play --target 0 -P "{ node.name=$name node.autoconnect=false }" "$2" &
trap 'kill $! 2>/dev/null' EXIT
for _ in $(seq 50); do
  out=$(pw-link -o | grep "^$name:" || true)
  in=$(pw-link -i | grep "^$1:" || true)
  [ -n "$out" ] && [ -n "$in" ] && break
  sleep 0.1
done
for i in $in; do pw-link "$(echo "$out" | head -1)" "$i"; done
wait $!
