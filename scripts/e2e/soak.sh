#!/usr/bin/env bash
# soak.sh BIN OUT [LISTEN_MINUTES] [IDLE_MINUTES]: the application in continue mode with "manual
# only", so without requests to Claude, for a long time, and then paused. Hide the window by hand if needed.
# Every minute it writes to OUT.csv: phase, minute, RSS in MB, CPU in cores since the last row
# (all threads, and the thread of the windows), pw-record process, load.
# Needs desk.sh started, and OUT.wav from speech.py.
set -euo pipefail
BIN=$(realpath "$1"); OUT=$2; LISTEN=${3:-30}; IDLE=${4:-5}
HERE=$(cd "$(dirname "$0")" && pwd); D=$HERE/desk.sh
CFG=$E2E/config/prompter/config.json
python3 - "$CFG" <<'X'
import json, os, sys
c = json.load(open(sys.argv[1])) if os.path.exists(sys.argv[1]) else {}
c["privacy_accepted"], c["mode"] = True, "continue"
c.setdefault("continue", {})["manual_only"] = True
os.makedirs(os.path.dirname(sys.argv[1]), exist_ok=True)
json.dump(c, open(sys.argv[1], "w"))
X
"$D" run PROMPTER_E2E_TRACE="$OUT.trace" "$BIN" >"$OUT.log" 2>&1 &
sleep 4
PID=$(pgrep -fx "$BIN" | tail -1)
HZ=$(getconf CLK_TCK)
ticks() { awk '{print $14 + $15}' "/proc/$PID/stat"; }
uiticks() { awk '{print $14 + $15}' "/proc/$PID/task/$PID/stat"; }
last=$(ticks); uilast=$(uiticks); then=$(date +%s.%N)
row() {
  local t u now rss; t=$(ticks); u=$(uiticks); now=$(date +%s.%N); rss=$(awk '/VmRSS/{print int($2 / 1024)}' "/proc/$PID/status")
  echo "$1,$2,$rss,$(echo "scale=3; ($t - $last) / $HZ / ($now - $then)" | bc),$(echo "scale=3; ($u - $uilast) / $HZ / ($now - $then)" | bc),$(pgrep -P "$PID" -x pw-record | paste -sd+ || true),$(cut -d' ' -f1 /proc/loadavg)" | tee -a "$OUT.csv"
  last=$t; uilast=$u; then=$now
}
echo "phase,minute,rss_mb,cores,ui_cores,pw_record,load" >"$OUT.csv"
"$D" run "$BIN" toggle; sleep 5
"$D" run "$HERE/play.sh" lab_mic_a "$OUT.wav" &
for m in $(seq "$LISTEN"); do sleep 60; row listening "$m"; done
kill %2 2>/dev/null || true
"$D" run "$BIN" status; "$D" run "$BIN" toggle; "$D" run "$BIN" status; row stopping 0
for m in $(seq "$IDLE"); do sleep 60; row paused "$m"; done
"$D" run "$BIN" quit
