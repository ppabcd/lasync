#!/bin/sh
# Builds the lansync CLI for every OS → bin/cli/<os-arch>/
set -eu
cd "$(dirname "$0")/.."
ver="${VERSION:-dev}"
for t in linux/amd64 linux/arm64 linux/arm darwin/arm64 darwin/amd64 windows/amd64 windows/arm64; do
  os="${t%/*}"; arch="${t#*/}"
  out="bin/cli/$os-$arch"
  ext=""; [ "$os" = windows ] && ext=".exe"
  mkdir -p "$out"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X lansync/internal/core.Version=$ver" -o "$out/lansync$ext" ./cmd/lansync
  if [ "$os" = linux ]; then
    cp deploy/linux/lansync@.service deploy/linux/install.sh "$out/"
    tar -C bin/cli -czf "bin/cli/lansync-$ver-$os-$arch.tar.gz" "$os-$arch"
  fi
  echo "• $out/lansync$ext"
done
