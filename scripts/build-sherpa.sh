#!/bin/bash
# Builds sherpa-onnx without text-to-speech, because the prebuilt library of the Go module
# contains espeak-ng (GPL-3). See docs/spikes/asr.md. It needs cmake, g++ and a network
# connection, and takes one or two minutes.
#
#   scripts/build-sherpa.sh [output directory, default build/sherpa]
set -euo pipefail
cd "$(dirname "$0")/.."
version=1.13.8 # the same as in go.mod
sha256=b0374cc56dbc186d442ae73d5de743bb092470b640c4c50ce7b029044c0c4fa8
grep -q "sherpa-onnx-go v$version\$" go.mod || { echo "go.mod has another version of sherpa-onnx" >&2; exit 1; }
out=$(realpath -m "${1:-build/sherpa}")
work=$(realpath -m "${WORK:-build/sherpa-src}")
mkdir -p "$out" "$work"

archive=$work/sherpa-onnx-$version.tar.gz
[ -f "$archive" ] || curl -fL --retry 3 -o "$archive" "https://github.com/k2-fsa/sherpa-onnx/archive/refs/tags/v$version.tar.gz"
echo "$sha256  $archive" | sha256sum -c -
tar -xzf "$archive" -C "$work"
cmake -S "$work/sherpa-onnx-$version" -B "$work/build" -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=ON \
  -DSHERPA_ONNX_ENABLE_TTS=OFF -DSHERPA_ONNX_ENABLE_SPEAKER_DIARIZATION=OFF -DSHERPA_ONNX_ENABLE_BINARY=OFF \
  -DSHERPA_ONNX_ENABLE_PORTAUDIO=OFF -DSHERPA_ONNX_ENABLE_WEBSOCKET=OFF -DSHERPA_ONNX_BUILD_C_API_EXAMPLES=OFF \
  -DSHERPA_ONNX_USE_PRE_INSTALLED_ONNXRUNTIME_IF_AVAILABLE=OFF >"$work/cmake.log"
cmake --build "$work/build" -j"${JOBS:-8}" --target sherpa-onnx-c-api >"$work/build.log"

install -m 755 "$work/build/lib/libsherpa-onnx-c-api.so" "$work/build/_deps/onnxruntime-src/lib/libonnxruntime.so" "$out/"
strip --strip-unneeded "$out/libsherpa-onnx-c-api.so"
if grep -qE 'espeak_|phonemize_eSpeak' "$out/libsherpa-onnx-c-api.so"; then
  echo "the library still contains espeak-ng" >&2
  exit 1
fi
echo "libraries in $out"
