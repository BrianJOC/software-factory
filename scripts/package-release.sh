#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${1:-${VERSION:-}}"
if [[ -z "$VERSION" ]]; then
  VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo "dev")"
fi

TARGETS="${TARGETS:-linux/amd64 linux/arm64 darwin/arm64 darwin/amd64}"
BINARIES=(validate-factory verify-gate garden-init trellis-run trellis-retro)
OUT_DIR="$ROOT_DIR/dist/release"
STAGE_ROOT="$OUT_DIR/.stage"

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR" "$STAGE_ROOT"

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1"
  else
    shasum -a 256 "$1"
  fi
}

for target in $TARGETS; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  BUNDLE_NAME="software-factory-${VERSION}-${GOOS}-${GOARCH}"
  STAGE_DIR="${STAGE_ROOT}/${BUNDLE_NAME}"

  mkdir -p "${STAGE_DIR}/bin" "${STAGE_DIR}/.trellis"

  for bin in "${BINARIES[@]}"; do
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 \
      ./bin/go build -trimpath -ldflags="-s -w" \
      -o "${STAGE_DIR}/bin/${bin}" "./cmd/${bin}"
    chmod 0755 "${STAGE_DIR}/bin/${bin}"
  done

  cp -R skills schemas plugin.json gemini-extension.json \
    .claude-plugin .antigravity-plugin .codex-plugin .agents \
    LICENSE README.md "${STAGE_DIR}/"
  cp -R .trellis/recipes .trellis/model-routing.yaml "${STAGE_DIR}/.trellis/"
  printf '%s\n' "$VERSION" > "${STAGE_DIR}/VERSION"

  TAR_PATH="${OUT_DIR}/${BUNDLE_NAME}.tar.gz"
  COPYFILE_DISABLE=1 tar -C "$STAGE_ROOT" -czf "$TAR_PATH" "$BUNDLE_NAME"
  rm -rf "$STAGE_DIR"
done

rm -rf "$STAGE_ROOT"

(
  cd "$OUT_DIR"
  : > SHA256SUMS.txt
  for archive in software-factory-*.tar.gz; do
    sha256_file "$archive" >> SHA256SUMS.txt
  done
)

echo "Built release bundles in ${OUT_DIR}:"
cat "${OUT_DIR}/SHA256SUMS.txt"
