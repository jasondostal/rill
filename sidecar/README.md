# Rill Sidecar

The SwiftUI menu-bar app uses Rill’s REST API. Press ⌥Space or click the droplet. Write a note, optionally set a default project in Settings and press ⌘↵. Search with automatic ranking, keywords or an exact string. Open a record to read its full text, pin it or forget it. New notes can be corrected. Older records retain their original fields and wording.

In automatic search, expand an interpretation to read the full claim and open a supporting, contrary or earlier note. Check warnings about weak matches and unresolved conflicts before relying on a result. Keyword and exact searches retrieve originals directly.

## Build on macOS

Use macOS 13 or later and a Swift 5.9 or newer toolchain with the macOS SDK.

```sh
cd sidecar
./build.sh release
open RillSidecar.app
```

The script assembles and ad hoc signs the bundle. Configure the host and a personal token in Settings. The app stores both in the user preferences domain `com.jasondostal.rill-sidecar`. A trusted local `.env` file in this directory can seed `RILL_HOST` and `RILL_TOKEN` on a first build. The build script sources that file. Keep it private.

## Install with the matching CLI

On a Linux build machine with Go, run `deploy/pilot/package-mac.sh` from the repository root. Transfer `dist/Rill-Mac.command` to an Apple silicon Mac over a trusted connection. Save any in-progress drafts before running `bash Rill-Mac.command`. The package contains only the CLI binary, sidecar sources, build files and installer. It uses the Mac’s installed SDK.

The installer checks its payload, builds the app, verifies signatures and copies existing installations to a private backup under `~/Library/Application Support`. It then quits the previous sidecar, installs `~/Applications/RillSidecar.app` and `~/.local/bin/rill`, and launches the app. Existing preferences survive the update. Put `~/.local/bin` first on the CLI search path if another copy takes precedence.
