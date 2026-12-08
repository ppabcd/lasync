#!/bin/bash
# Regenerates the app icons from make-icon.swift: icon-1024.png, LaSync.icns (Mac), lasync.ico (Windows).
set -euo pipefail
cd "$(dirname "$0")"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

swift make-icon.swift icon-1024.png
swift make-icon.swift "$TMP/small-1024.png" small

# src SIZE: the bold, arrowless frame below 32 px, the full mark from 32 px up.
src() { if [ "$1" -lt 32 ]; then echo "$TMP/small-1024.png"; else echo icon-1024.png; fi; }

SET="$TMP/LaSync.iconset"
mkdir -p "$SET"
for s in 16 32 128 256 512; do
    sips -z $s $s "$(src $s)" --out "$SET/icon_${s}x${s}.png" >/dev/null
    sips -z $((s * 2)) $((s * 2)) "$(src $((s * 2)))" --out "$SET/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$SET" -o LaSync.icns

for s in 16 24 32 48 64 128 256; do
    sips -z $s $s "$(src $s)" --out "$TMP/ico-$s.png" >/dev/null
done
python3 - "$TMP" lasync.ico <<'PY'
# An .ico holding PNG images (supported since Windows Vista).
import struct, sys
tmp, out = sys.argv[1], sys.argv[2]
sizes = [16, 24, 32, 48, 64, 128, 256]
pngs = [open(f"{tmp}/ico-{s}.png", "rb").read() for s in sizes]
head = struct.pack("<HHH", 0, 1, len(sizes))
offset = 6 + 16 * len(sizes)
entries = b""
for s, data in zip(sizes, pngs):
    entries += struct.pack("<BBBBHHII", s % 256, s % 256, 0, 0, 1, 32, len(data), offset)
    offset += len(data)
open(out, "wb").write(head + entries + b"".join(pngs))
PY
echo "✅ icon-1024.png, LaSync.icns, lasync.ico"
