#!/usr/bin/env bash
# Build folder-wrapped cross-platform release archives for chantty.
#
# Usage: VERSION=0.1.0 scripts/package.sh [outdir]
#
# Environment overrides:
#   VERSION  semantic version stamped into internal/version.Version (default 0.1.0)
#   COMMIT   short commit stamped into internal/version.Commit (default: git HEAD, if any)
#   DATE     RFC 3339 timestamp stamped into internal/version.Date (default: now UTC)
#   OUT_DIR  output directory when no positional argument is given (default: dist)
#
# Each archive extracts to a top-level folder named after the archive:
#   chantty-linux-amd64/chantty, README.md, LICENSE, NOTICE
#   chantty-windows-amd64/chantty.exe, README.md, LICENSE, NOTICE
# A checksums.txt with SHA-256 sums for every archive is written alongside them.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION="${VERSION:-0.1.0}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || true)}"
DATE="${DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
OUT_DIR="${1:-${OUT_DIR:-dist}}"

if ! command -v go >/dev/null 2>&1; then
  echo "error: go toolchain not found in PATH" >&2
  exit 1
fi
for required in README.md LICENSE NOTICE; do
  if [ ! -f "$required" ]; then
    echo "error: $required is missing" >&2
    exit 1
  fi
done

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/chantty-package.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT

LDFLAGS="-s -w -X chantty/internal/version.Version=${VERSION} -X chantty/internal/version.Date=${DATE}"
if [ -n "$COMMIT" ]; then
  LDFLAGS="${LDFLAGS} -X chantty/internal/version.Commit=${COMMIT}"
fi

build_and_pack() {
  goos="$1"
  goarch="$2"
  format="$3"
  binary="$4"
  name="chantty-${goos}-${goarch}"
  folder="${STAGE}/${name}"
  mkdir -p "$folder"
  echo "building ${name} (binary: ${binary})..."
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags "$LDFLAGS" -o "${folder}/${binary}" ./cmd/chantty
  cp README.md LICENSE NOTICE "$folder/"
  case "$format" in
    tar.gz)
      (cd "$STAGE" && tar -czf "${ROOT}/${OUT_DIR}/${name}.tar.gz" "${name}")
      ;;
    zip)
      (cd "$STAGE" && zip -qr "${ROOT}/${OUT_DIR}/${name}.zip" "${name}")
      ;;
    *)
      echo "error: unknown archive format ${format}" >&2
      exit 1
      ;;
  esac
}

build_and_pack linux   amd64 tar.gz chantty
build_and_pack linux   arm64 tar.gz chantty
build_and_pack darwin  arm64 tar.gz chantty
build_and_pack darwin  amd64 tar.gz chantty
build_and_pack windows amd64 zip    chantty.exe

(
  cd "$OUT_DIR"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum ./*.tar.gz ./*.zip > checksums.txt
  else
    shasum -a 256 ./*.tar.gz ./*.zip > checksums.txt
  fi
)

echo
echo "release artifacts in ${OUT_DIR}/ (VERSION=${VERSION}${COMMIT:+, COMMIT=${COMMIT}}):"
ls -lh "${OUT_DIR}"
