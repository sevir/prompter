#!/usr/bin/env bash
# Fault injection inside the private lab. Usage: lab.sh run lifecycle.sh PROBE EMITTER
PROBE=$1 EMIT=$2 HERE=$(cd "$(dirname "$0")" && pwd)
case ${XDG_RUNTIME_DIR:-} in */lab/run|*/prompter-audio-lab/run) ;; *) echo "refusing: not inside the lab" >&2; exit 1;; esac
links() { echo "    links: $(pw-link -l | grep -A3 'pw-record:input' | tr -s ' \n' ' ')"; }
id() { pw-dump | python3 -c "import json,sys
for o in json.load(sys.stdin):
  if ((o.get('info') or {}).get('props') or {}).get('node.name')=='$1' and o['type'].endswith('Node'): print(o['id'])"; }
defaults() { pw-metadata 0 "default.configured.audio.$1" "{\"name\":\"$2\"}" Spa:String:JSON >/dev/null; }
feed() { local p; for p in lab_mic_a:input_MONO lab_mic_b:input_MONO lab_sink_a:playback_FL lab_sink_b:playback_FL; do pw-link life_emit:out "$p" 2>/dev/null; done; }
mk() { "$HERE/lab.sh" mksink "$1" "$2" "$3" "$4" "$5"; sleep .4; feed; }
t() { # title | probe args | action | second action
  echo "## $1"; $PROBE watch $2 -for "${DUR:-7s}" -latency 20ms & local p=$!
  sleep 2; links
  [ -n "$3" ] && { echo "    action: $3"; eval "$3"; sleep 1.8; links; }
  [ -n "$4" ] && { echo "    action: $4"; eval "$4"; sleep 1.5; links; }
  wait $p; }
$EMIT tone 1000 life_emit & E=$!; sleep .5; feed
remic='mk lab_mic_a Audio/Source/Virtual 1 MONO 2000'; resink='mk lab_sink_a Audio/Sink 2 FL,FR 1000'
t "missing target, no guard" "-guard=false -target nope"
t "missing target, guard" "-target nope"
t "missing target, guard + linger" "-target nope -props node.linger=true"
t "missing numeric serial, guard" "-target 999999"
t "sink name without capture.sink, no guard" "-guard=false -target lab_sink_a"
t "sink name without capture.sink, guard" "-target lab_sink_a"
t "mic removed, no guard" "-guard=false -target lab_mic_b" 'pw-cli destroy $(id lab_mic_b)' 'mk lab_mic_b Audio/Source/Virtual 1 MONO 1900'
t "mic removed, guard" "-target lab_mic_a" 'pw-cli destroy $(id lab_mic_a)' "$remic"
t "mic removed, dont-fallback only" "-guard=false -props node.dont-fallback=true -target lab_mic_a" 'pw-cli destroy $(id lab_mic_a)' "$remic"
[ -z "$(id lab_mic_a)" ] && eval "$remic"
t "mic removed, dont-fallback + linger" "-guard=false -props node.dont-fallback=true,node.linger=true -target lab_mic_a" 'pw-cli destroy $(id lab_mic_a)' "$remic"
t "sink removed, guard" "-sink -target lab_sink_a" 'pw-cli destroy $(id lab_sink_a)' "$resink"
t "default source changes; target = default, no guard" "-guard=false -target lab_mic_a" 'defaults source lab_mic_b' 'defaults source lab_mic_a'
t "default source changes; target = default, guard" "-target lab_mic_a" 'defaults source lab_mic_b' 'defaults source lab_mic_a'
t "default source changes; auto target" "-guard=false -target auto" 'defaults source lab_mic_b' 'defaults source lab_mic_a'
t "default sink changes; auto target" "-guard=false -sink -target auto" 'defaults sink lab_sink_b' 'defaults sink lab_sink_a'
t "default sink changes; target = default, guard" "-sink -target lab_sink_a" 'defaults sink lab_sink_b' 'defaults sink lab_sink_a'
t "chosen mic is the default, no guard, another stream appears, default changes" "-guard=false -target lab_mic_a" \
  'pw-record --target lab_mic_b -P "{node.dont-fallback=true}" -n 8000 --rate 16000 /dev/null 2>/dev/null; defaults source lab_mic_b' 'defaults source lab_mic_a'
t "same, guard" "-target lab_mic_a" \
  'pw-record --target lab_mic_b -P "{node.dont-fallback=true}" -n 8000 --rate 16000 /dev/null 2>/dev/null; defaults source lab_mic_b' 'defaults source lab_mic_a'
kill $E
