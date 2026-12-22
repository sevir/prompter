#!/usr/bin/env bash
# Same latency test on the user's real PipeWire server, against two temporary virtual
# nodes (lowest priority, never a default). Removes them on exit. No real device is
# linked: the probe checks its links and reads nothing if they are not the test node.
set -u
PROBE=$1 EMIT=$2
snap() { pw-metadata | grep 'default\..*audio' | sort; }
before=$(snap)
cleanup() {
  for n in prompter_spike_mic prompter_spike_sink; do pw-cli destroy $n >/dev/null 2>&1; done; sleep .5
  pw-dump | grep -c 'prompter_spike\|lab_emit' | sed 's/^/leftover references: /'
  [ "$before" = "$(snap)" ] && echo "defaults unchanged" || echo "DEFAULTS CHANGED"
}
trap cleanup EXIT
mk() { pw-cli create-node adapter "{ factory.name=support.null-audio-sink node.name=$1 media.class=$2 audio.channels=$3 audio.position=[$4] priority.session=1 state.restore-props=false object.linger=true }" >/dev/null; }
mk prompter_spike_mic Audio/Source/Virtual 1 MONO; mk prompter_spike_sink Audio/Sink 2 FL,FR; sleep .7
[ "$before" = "$(snap)" ] || { echo "defaults moved, aborting"; exit 1; }
M="-verify -emitter $EMIT -links prompter_spike_mic:input_MONO -target prompter_spike_mic -for 25s"
K="-verify -emitter $EMIT -links prompter_spike_sink:playback_FL,prompter_spike_sink:playback_FR -target prompter_spike_sink -sink -for 25s"
$PROBE latency $M -latency 20ms; $PROBE latency $K -latency 20ms
$PROBE latency $M -latency 20ms -unbuffered=false
