#!/bin/bash
# Builds dist/prompter_<version>_amd64.deb.
#
#   SHERPA_LIB=<dir> VERSION=0.1.0 scripts/build-deb.sh
#
# SHERPA_LIB has libsherpa-onnx-c-api.so and libonnxruntime.so built without
# text-to-speech (scripts/build-sherpa.sh). The libraries of the Go module contain
# espeak-ng, which is GPL-3: ALLOW_GPL=1 uses them, for a package that stays on this machine.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.3}
version=${VERSION:-0.0.0~dev$(git log -1 --format=%cd --date=format:%Y%m%d%H%M)}
lib=${SHERPA_LIB:-}
if [ -z "$lib" ]; then
  if [ "${ALLOW_GPL:-}" != 1 ]; then
    echo "set SHERPA_LIB, or ALLOW_GPL=1 for a private build; see the comment in $0" >&2
    exit 1
  fi
  lib=$(go list -m -f '{{.Dir}}' github.com/k2-fsa/sherpa-onnx-go-linux)/lib/x86_64-unknown-linux-gnu
elif grep -qE 'espeak_|phonemize_eSpeak' "$lib/libsherpa-onnx-c-api.so"; then
  echo "$lib contains espeak-ng: it was built with text-to-speech" >&2
  exit 1
fi

root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
chmod 755 "$root"
app=$root/usr/lib/prompter
install -d "$app/lib" "$root/usr/bin" "$root/DEBIAN" dist
# -r: the loader looks beside the program. -trimpath: no paths of this machine.
go build -trimpath -ldflags "-s -w -X main.version=$version -r \$ORIGIN/lib" -o "$app/prompter" ./cmd/prompter
chmod 755 "$app/prompter"
# The Go module adds its own folder to the search path of the loader: blank it.
perl -0777 -pi -e 's{(\$ORIGIN/lib)(:[^\0]*)}{$1 . "\0" x length $2}e' "$app/prompter"
if grep -qF "$HOME" "$app/prompter"; then
  echo "the program contains a path of this computer" >&2
  exit 1
fi
install -m 644 "$lib/libsherpa-onnx-c-api.so" "$lib/libonnxruntime.so" "$app/lib/"
ln -s ../lib/prompter/prompter "$root/usr/bin/prompter"
install -Dm 644 packaging/prompter.desktop -t "$root/usr/share/applications"
install -Dm 644 packaging/prompter.svg -t "$root/usr/share/icons/hicolor/scalable/apps"
install -Dm 644 LICENSE "$root/usr/share/doc/prompter/copyright"
install -Dm 644 THIRD_PARTY_LICENSES.md README.md -t "$root/usr/share/doc/prompter"

cat > "$root/DEBIAN/control" <<CONTROL
Package: prompter
Version: $version
Architecture: amd64
Maintainer: Prompter maintainers <noreply@github.com>
Installed-Size: $(du -ks "$root/usr" | cut -f1)
Depends: libc6, libstdc++6, libgtk-3-0t64 | libgtk-3-0, pipewire-bin, coreutils
Recommends: libgtk-layer-shell0, libayatana-appindicator3-1, wireplumber
Section: sound
Priority: optional
Homepage: https://github.com/sevir/prompter
Description: Live help to keep talking in English, and captions in Spanish
 Transcribes speech on this computer and asks Claude, through Claude Code, how
 to continue when you stop to think. It can also translate what you hear.
 Claude Code must be installed and signed in. The speech models are downloaded
 on the first run.
CONTROL
dpkg-deb --root-owner-group --build "$root" "dist/prompter_${version}_amd64.deb"
