#!/usr/bin/env bash
# Produce a self-contained, private installer without tokens or local settings.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/package/sidecar" dist
cp deploy/pilot/install-mac.sh "$work/package/"
cp sidecar/Package.swift sidecar/build.sh "$work/package/sidecar/"
cp -R sidecar/Sources "$work/package/sidecar/"
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "$work/package/rill" ./cmd/rill
tar -czf "$work/mac.tar.gz" -C "$work/package" .
hash=$(sha256sum "$work/mac.tar.gz" | cut -d' ' -f1)
{
    cat <<'HEADER'
#!/bin/bash
set -euo pipefail
umask 077
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
sed '1,/^__RILL_ARCHIVE__$/d' "$0" | /usr/bin/base64 -D > "$work/package.tar.gz"
HEADER
    printf 'echo "%s  $work/package.tar.gz" | shasum -a 256 -c -\n' "$hash"
    cat <<'HEADER'
tar -xzf "$work/package.tar.gz" -C "$work"
/bin/bash "$work/install-mac.sh"
exit 0
__RILL_ARCHIVE__
HEADER
    base64 "$work/mac.tar.gz"
} >dist/Rill-Mac.command
chmod 700 dist/Rill-Mac.command
sha256sum dist/Rill-Mac.command
