#!/bin/sh
# Publish only the binary, public instructions and unpacked extension builder.
set -eu
mkdir -p "$1"
out=$(cd "$1" && pwd)
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp ../LICENSE "$tmp/LICENSE"
cp ../docs/aidr-signals.md "$tmp/README.md"
cp ../docs/managed-browser-ai-dlp.md "$tmp/managed-browser-ai-dlp.md"
mkdir "$tmp/browser-ai-dlp"
for asset in pack.py content.js manifest.json inspection.js aidr.js; do
    cp "../extension/browser-ai-dlp/$asset" "$tmp/browser-ai-dlp/"
done
export CGO_ENABLED=0
for os in darwin linux windows; do
    bin=aidr-collector
    if [ "$os" = windows ]; then bin=aidr-collector.exe; fi
    for arch in arm64 amd64; do
        GOOS="$os" GOARCH="$arch" go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$tmp/$bin" ./cmd/aidr-collector
        COPYFILE_DISABLE=1 tar -C "$tmp" -czf "$out/aidr-collector-$os-$arch.tar.gz" \
            "$bin" README.md LICENSE managed-browser-ai-dlp.md browser-ai-dlp
    done
done
cp ../docs/aidr-signals.md "$out/aidr-signals.md"
cd "$out"
if command -v sha256sum >/dev/null 2>&1; then
    sha256sum aidr-collector-*.tar.gz > aidr-collector-sha256.txt
else
    shasum -a 256 aidr-collector-*.tar.gz > aidr-collector-sha256.txt
fi
