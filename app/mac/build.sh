#!/usr/bin/env bash
# Build Oper.app: SwiftUI (menu bar) + core Go lansync di Contents/Resources.
# Hasil: bin/Oper.app (ditandatangani ad-hoc untuk dipakai sendiri).
set -euo pipefail
cd "$(dirname "$0")"
ROOT="$(cd ../.. && pwd)"
APP="$ROOT/bin/Oper.app"

echo "• core Go (universal)"
(cd "$ROOT" &&
  GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o bin/.lansync-arm64 ./cmd/lansync &&
  GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o bin/.lansync-amd64 ./cmd/lansync &&
  lipo -create -output bin/.lansync-universal bin/.lansync-arm64 bin/.lansync-amd64)

echo "• SwiftUI"
swift build -c release --arch arm64 --arch x86_64
BIN="$(swift build -c release --arch arm64 --arch x86_64 --show-bin-path)/Oper"

echo "• bundle"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN" "$APP/Contents/MacOS/Oper"
cp "$ROOT/bin/.lansync-universal" "$APP/Contents/Resources/lansync"
cp Info.plist "$APP/Contents/Info.plist"
[ -f AppIcon.icns ] && cp AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
rm -f "$ROOT"/bin/.lansync-*

echo "• codesign (ad-hoc)"
codesign --force --sign - --options runtime "$APP/Contents/Resources/lansync"
codesign --force --sign - --options runtime "$APP"
codesign --verify --strict "$APP"
echo "✅ $APP"
