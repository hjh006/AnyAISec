#!/bin/sh
# Package customer-side binaries without including local state or credentials.
set -eu
mkdir -p "$1"
out=$(cd "$1" && pwd)
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp ../LICENSE "$tmp/LICENSE"
cp ../docs/ai-defense.md "$tmp/README.md"
cp cmd/ai-observer/otelcol.yaml "$tmp/otelcol.yaml"
export CGO_ENABLED=0
for platform in darwin linux windows; do
    bin=scarlet-ai-observer
    if [ "$platform" = windows ]; then bin=scarlet-ai-observer.exe; fi
    for arch in arm64 amd64; do
        GOOS="$platform" GOARCH="$arch" go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$tmp/$bin" ./cmd/ai-observer
        COPYFILE_DISABLE=1 tar -C "$tmp" -czf "$out/scarlet-ai-observer-$platform-$arch.tar.gz" "$bin" README.md LICENSE otelcol.yaml
    done
done
cp ../docs/ai-defense.md "$out/ai-defense.md"
cd "$out"
sha256sum scarlet-ai-observer-*.tar.gz > scarlet-ai-observer-sha256.txt
