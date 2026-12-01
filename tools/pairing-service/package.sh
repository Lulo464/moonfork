#!/usr/bin/env bash
# Builds the Windows installation package of the pairing service:
# pairing-service.exe plus every file in windows/, flat in one ZIP.
#
#   ./package.sh <version> <output.zip>
set -euo pipefail

if [ $# -ne 2 ]; then
    echo "usage: $0 <version> <output.zip>" >&2
    exit 2
fi
version="$1"
out="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
cd "$(dirname "$0")"

test -f windows/Installieren.cmd || { echo "windows/ is missing its files" >&2; exit 1; }

dist="$(mktemp -d)"
trap 'rm -r -- "$dist"' EXIT

GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.version=${version}" -o "$dist/pairing-service.exe" .
# The glob leaves out windows/.gitattributes.
cp windows/* "$dist/"

rm -f -- "$out"
(cd "$dist" && zip -q -X "$out" *)
echo "Packaged $out:"
unzip -l "$out"
