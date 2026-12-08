#!/usr/bin/env bash
# Builds LaSync.app: SwiftUI (menu bar) + the Go core lansync in Contents/Resources.
# Output: bin/LaSync.app (ad-hoc signed, for personal use).
set -euo pipefail
cd "$(dirname "$0")"
ROOT="$(cd ../.. && pwd)"
APP="$ROOT/bin/LaSync.app"
VER="$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' Info.plist)"
LDFLAGS="-s -w -X lansync/internal/core.Version=$VER"

echo "• Go core (universal)"
(cd "$ROOT" &&
  GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o bin/.lansync-arm64 ./cmd/lansync &&
  GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o bin/.lansync-amd64 ./cmd/lansync &&
  lipo -create -output bin/.lansync-universal bin/.lansync-arm64 bin/.lansync-amd64)

echo "• SwiftUI"
swift build -c release --arch arm64 --arch x86_64
BIN="$(swift build -c release --arch arm64 --arch x86_64 --show-bin-path)/LaSync"

echo "• bundle"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN" "$APP/Contents/MacOS/LaSync"
cp "$ROOT/bin/.lansync-universal" "$APP/Contents/Resources/lansync"
cp Info.plist "$APP/Contents/Info.plist"
cp "$ROOT/assets/LaSync.icns" "$APP/Contents/Resources/AppIcon.icns"
rm -f "$ROOT"/bin/.lansync-*

echo "• codesign (ad-hoc)"
codesign --force --sign - --options runtime "$APP/Contents/Resources/lansync"
codesign --force --sign - --options runtime "$APP"
codesign --verify --strict "$APP"
echo "✅ $APP"
