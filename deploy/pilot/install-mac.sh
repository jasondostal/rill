#!/bin/bash
# The macOS bundle contains sidecar source and the matching Apple silicon CLI.
# Perform compilation and verification before touching the installed copies.
set -euo pipefail
umask 077
cd "$(dirname "$0")"
if [[ $(uname -s) != Darwin || $(uname -m) != arm64 ]]; then
    echo "Run this installer on an Apple silicon Mac in a native Terminal window." >&2
    exit 1
fi
xcrun --find swiftc >/dev/null
/bin/bash sidecar/build.sh release
app=sidecar/RillSidecar.app
codesign --verify --deep --strict "$app"
codesign --force --sign - rill
codesign --verify --strict rill
./rill remember --help >/dev/null

dest="$HOME/Applications/RillSidecar.app"
cli="$HOME/.local/bin/rill"
mkdir -p "$HOME/Applications" "$HOME/.local/bin"
if [[ -e "$dest" && $(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$dest/Contents/Info.plist") != com.jasondostal.rill-sidecar ]]; then
    echo "A different application already uses $dest." >&2
    exit 1
fi
if [[ -L "$dest" || -L "$cli" || -d "$cli" ]]; then
    echo "An install path is managed by another tool. Leaving it unchanged." >&2
    exit 1
fi
backup=$(mktemp -d "$HOME/Library/Application Support/Rill-backup.XXXXXXXX")
if [[ -f "$cli" ]]; then cp -p "$cli" "$backup/rill"; fi
if [[ -d "$dest" ]]; then ditto "$dest" "$backup/RillSidecar.app"; fi
if pgrep -x -u "$(id -u)" RillSidecar >/dev/null; then
    # The previous menu-bar app has no quit button. Give macOS its usual
    # chance to finish a graceful quit without targeting unrelated processes.
    osascript -l JavaScript <<'JS'
ObjC.import("AppKit")
const apps = $.NSRunningApplication.runningApplicationsWithBundleIdentifier("com.jasondostal.rill-sidecar")
for (let i = 0; i < apps.count; i++) apps.objectAtIndex(i).terminate
JS
    for i in {1..8}; do
        if ! pgrep -x -u "$(id -u)" RillSidecar >/dev/null; then break; fi
        sleep 1
    done
    if pgrep -x -u "$(id -u)" RillSidecar >/dev/null; then
        echo "The existing sidecar is still running. Quit it before installing." >&2
        exit 1
    fi
fi
stage=$(mktemp -d "$HOME/Applications/.RillInstall.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
ditto "$app" "$stage/RillSidecar.app"
install -m 755 rill "$stage/rill"
if [[ -d "$dest" ]]; then mv "$dest" "$stage/previous.app"; fi
if ! mv "$stage/RillSidecar.app" "$dest"; then
    if [[ -d "$stage/previous.app" ]]; then mv "$stage/previous.app" "$dest"; fi
    exit 1
fi
mv -f "$stage/rill" "$cli"
open "$dest"
printf 'Installed %s and %s\nBackup in %s\n' "$dest" "$cli" "$backup"
if [[ $(command -v rill || true) != "$cli" ]]; then
    echo 'Use ~/.local/bin/rill or put ~/.local/bin first on PATH.'
fi
