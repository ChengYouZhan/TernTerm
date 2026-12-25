#!/usr/bin/env bash
# Builds the Go backend of the Android app into android/app/libs/ternterm-core.aar.
#
# Usage: ./scripts/android-core.sh [version]
#   TARGETS=android/arm64 ./scripts/android-core.sh   # phones only, no emulator
#
# Needs Go, a JDK (JAVA_HOME or javac on PATH) and ANDROID_HOME with an NDK r28 or later,
# whose linker aligns libraries for devices with 16 KB memory pages.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

NDK_VERSION="$(sed -n 's/^ndkVersion=//p' android/gradle.properties | tr -d '\r')"
: "${ANDROID_HOME:?set ANDROID_HOME to the Android SDK folder}"
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/$NDK_VERSION"
[ -d "$ANDROID_NDK_HOME" ] || { echo "NDK $NDK_VERSION is not installed in $ANDROID_HOME/ndk" >&2; exit 1; }
if [ -n "${JAVA_HOME:-}" ]; then
  # In Git Bash, the colon of C:/... would split it into two PATH entries.
  JAVA_BIN="$(cygpath -u "$JAVA_HOME/bin" 2> /dev/null || echo "$JAVA_HOME/bin")"
  export PATH="$JAVA_BIN:$PATH"
fi

# gomobile runs gobind from PATH; both come from the versions pinned in go.mod.
BIN="$PWD/build/android-tools"
mkdir -p "$BIN" android/app/libs
GOBIN="$BIN" go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
export PATH="$BIN:$PATH"

V=ternterm/internal/version
LDFLAGS="-s -w -X $V.Commit=$(git rev-parse --short HEAD) -X $V.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
[ -z "${1:-}" ] || LDFLAGS="$LDFLAGS -X $V.Version=${1#v}"
gomobile bind -target "${TARGETS:-android/arm64,android/amd64}" -androidapi 26 \
  -javapkg io.github.chengyouzhan.ternterm.core -trimpath -ldflags "$LDFLAGS" \
  -o "$BIN/ternterm-core.aar" ./mobile
# Moved only when complete: a failed build must not leave an empty file there.
mv "$BIN/ternterm-core.aar" "$BIN/ternterm-core-sources.jar" android/app/libs/
ls -l android/app/libs/ternterm-core.aar
