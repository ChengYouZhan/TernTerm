#!/usr/bin/env bash
# Build and package Ternterm for Linux (amd64), optionally uploading to an
# existing or draft GitHub Release without overwriting other OS assets.
#
# Usage:
#   ./scripts/release.sh                 # Build using version in wails.json
#   ./scripts/release.sh 1.0.0           # Build with explicit version
#   ./scripts/release.sh 1.0.0 --upload  # Also upload tar.gz to GitHub Release (requires gh CLI)
#
# Prerequisites on Debian/Ubuntu:
#   sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION=""
UPLOAD=0
SKIP_TESTS=0

for arg in "$@"; do
  case "$arg" in
    --upload) UPLOAD=1 ;;
    --skip-tests) SKIP_TESTS=1 ;;
    -h|--help)
      sed -n '2,12p' "$0"
      exit 0
      ;;
    *)
      if [[ -z "$VERSION" ]]; then
        VERSION="${arg#v}"
      fi
      ;;
  esac
done

if [[ -z "$VERSION" ]]; then
  VERSION="$(sed -n 's/.*"productVersion"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' wails.json | head -n1)"
fi
if [[ -z "$VERSION" ]]; then
  echo "Could not detect productVersion in wails.json; pass version as first argument." >&2
  exit 1
fi

TAG="v${VERSION}"
ARCH="$(go env GOARCH)"
echo "==> Releasing Ternterm ${TAG} (linux/${ARCH})"

if [[ "$SKIP_TESTS" -eq 0 ]]; then
  echo "==> Running Go tests & vet..."
  go test ./internal/...
  go vet ./internal/...
fi

COMMIT="$(git rev-parse --short HEAD)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-X ternterm/internal/version.Version=${VERSION} -X ternterm/internal/version.Commit=${COMMIT} -X ternterm/internal/version.BuildTime=${BUILD_TIME}"

echo "==> Building Linux binary with wails build (-tags webkit2_41)..."
wails build -clean -tags webkit2_41 -ldflags "$LDFLAGS"

BIN="$ROOT/build/bin/ternterm"
if [[ ! -f "$BIN" ]]; then
  echo "Expected binary not found: $BIN" >&2
  exit 1
fi

OUT_TAR="$ROOT/build/bin/Ternterm-${VERSION}-linux-${ARCH}.tar.gz"
echo "==> Packaging $OUT_TAR"
# The console CLI ships next to the GUI, where the MCP server looks for it.
echo "==> Building ternterm-cli..."
go build -trimpath -ldflags "-s -w $LDFLAGS" -o "$ROOT/build/bin/ternterm-cli" ./cmd/ternterm-cli
tar -czf "$OUT_TAR" -C "$ROOT/build/bin" ternterm ternterm-cli -C "$ROOT" LICENSE NOTICE

SUM_FILE="${OUT_TAR}.sha256"
(cd "$(dirname "$OUT_TAR")" && sha256sum "$(basename "$OUT_TAR")") > "$SUM_FILE"
cat "$SUM_FILE"

# Versionless copy for the permanent .../releases/latest/download/<name> link.
# Its name must not end in -linux-<arch>.tar.gz, which older updaters match.
ARCH_LABEL="$ARCH"
[[ "$ARCH" == "amd64" ]] && ARCH_LABEL="x64"
LATEST_TAR="$ROOT/build/bin/Ternterm-linux-${ARCH_LABEL}.tar.gz"
cp "$OUT_TAR" "$LATEST_TAR"
(cd "$(dirname "$LATEST_TAR")" && sha256sum "$(basename "$LATEST_TAR")") > "${LATEST_TAR}.sha256"

if [[ "$UPLOAD" -eq 1 ]]; then
  if ! command -v gh >/dev/null 2>&1; then
    echo "GitHub CLI (gh) is required for --upload." >&2
    exit 1
  fi
  echo "==> Uploading assets to GitHub Release ${TAG}..."
  if gh release view "$TAG" >/dev/null 2>&1; then
    gh release upload "$TAG" "$OUT_TAR" "$SUM_FILE" "$LATEST_TAR" "${LATEST_TAR}.sha256" --clobber
  else
    NOTES_ARGS=()
    if [[ -f "$ROOT/build/bin/RELEASE_NOTES.md" ]]; then
      NOTES_ARGS=(--notes-file "$ROOT/build/bin/RELEASE_NOTES.md")
    fi
    gh release create "$TAG" "$OUT_TAR" "$SUM_FILE" "$LATEST_TAR" "${LATEST_TAR}.sha256" --title "Ternterm ${TAG}" --draft "${NOTES_ARGS[@]}"
  fi
  echo "Uploaded to ${TAG}!"
fi

echo "==> Done: $OUT_TAR"
