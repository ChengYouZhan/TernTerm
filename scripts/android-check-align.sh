#!/usr/bin/env bash
# Fails unless every native library in the Android core can be loaded on
# devices with 16 KB memory pages (needed by newer phones and Google Play).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
NDK_VERSION="$(sed -n 's/^ndkVersion=//p' android/gradle.properties | tr -d '\r')"
READELF="$(ls "$ANDROID_HOME/ndk/$NDK_VERSION"/toolchains/llvm/prebuilt/*/bin/llvm-readelf* | head -1)"
DIR="$(mktemp -d)"
trap 'rm -rf "$DIR"' EXIT
unzip -q android/app/libs/ternterm-core.aar 'jni/*/*.so' -d "$DIR"
bad=0 n=0
while IFS= read -r so; do
  n=$((n + 1))
  while read -r align; do
    if (( align % 0x4000 != 0 )); then echo "$so: LOAD segment aligned to $align"; bad=1; fi
  done < <("$READELF" -lW "$so" | awk '$1 == "LOAD" {print $NF}')
done < <(find "$DIR" -name '*.so')
(( n > 0 )) || { echo "no libraries found"; exit 1; }
(( bad == 0 )) && echo "$n libraries are aligned for 16 KB pages"
exit "$bad"
