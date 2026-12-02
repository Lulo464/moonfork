#!/usr/bin/env bash
# package.sh <version> <zip>: Diagnose.cmd (with its version) and
# LIESMICH.txt, flat, with CRLF line endings.
set -euo pipefail
version=$1
zip=$(realpath -m "$2")
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
sed "s/^\\\$DiagnoseVersion = 'dev'/\$DiagnoseVersion = '${version}'/" Diagnose.cmd | sed 's/\r$//; s/$/\r/' > "$work/Diagnose.cmd"
sed 's/\r$//; s/$/\r/' LIESMICH.txt > "$work/LIESMICH.txt"
grep -q "^\\\$DiagnoseVersion = '${version}'" "$work/Diagnose.cmd"
rm -f "$zip"
(cd "$work" && zip -q -X "$zip" Diagnose.cmd LIESMICH.txt)
