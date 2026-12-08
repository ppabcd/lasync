#!/usr/bin/env bash
# Packs bin/LaSync.app into a drag-to-Applications disk image: bin/release/LaSync-<version>-mac.dmg.
# Run app/mac/build.sh first. The app is ad-hoc signed, not notarized: on first open macOS asks
# the user to confirm it (System Settings → Privacy & Security → Open Anyway).
set -euo pipefail
cd "$(dirname "$0")"
ROOT="$(cd ../.. && pwd)"
APP="$ROOT/bin/LaSync.app"
VER="$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' Info.plist)"
OUT="$ROOT/bin/release/LaSync-$VER-mac.dmg"
[ -d "$APP" ] || { echo "missing $APP: run app/mac/build.sh first" >&2; exit 1; }

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"

mkdir -p "$(dirname "$OUT")"
rm -f "$OUT"
hdiutil create -volname "LaSync $VER" -srcfolder "$STAGE" -fs HFS+ -format UDZO -ov "$OUT" >/dev/null
echo "✅ $OUT"
