#!/usr/bin/env bash
# Cross-compile slackarr into dist/ for macOS and Linux
set -euo pipefail

root="$(cd "$(dirname "$0")" && pwd)"
cd "$root"

mkdir -p dist

targets=(
  darwin/arm64
  darwin/amd64
  linux/amd64
  linux/arm64
)

for pair in "${targets[@]}"; do
  os="${pair%/*}"
  arch="${pair#*/}"
  out="dist/slackarr-${os}-${arch}"
  echo "building $out"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags="-s -w -X github.com/wickford/slackarr/internal/cli.version=${VERSION:-1.0.0}" -o "$out" ./cmd/slackarr
done

echo
ls -lh dist/slackarr-*
