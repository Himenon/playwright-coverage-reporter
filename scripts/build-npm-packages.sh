#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.1.0}"
VERSION="${VERSION#v}"
OUT_BASE="${2:-dist/npm}"
SCOPE="@himenon"
BASE_NAME="playwright-coverage-reporter"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

echo "Building @himenon/report-ui static assets for Go embed..."
pnpm --filter @himenon/report-ui run build

rm -rf "$OUT_BASE"
mkdir -p "$OUT_BASE"

# Format: GOOS GOARCH NODE_OS NODE_CPU BIN_EXT
TARGETS=(
  "darwin arm64 darwin arm64 "
  "darwin amd64 darwin x64 "
  "linux arm64 linux arm64 "
  "linux amd64 linux x64 "
  "windows arm64 win32 arm64 .exe"
  "windows amd64 win32 x64 .exe"
)

for entry in "${TARGETS[@]}"; do
  read -r GOOS GOARCH NODE_OS NODE_CPU EXT <<< "$entry"
  PKG_SLUG="${NODE_OS}-${NODE_CPU}"
  PKG_NAME="${SCOPE}/${BASE_NAME}-${PKG_SLUG}"
  PKG_DIR="${OUT_BASE}/${PKG_SLUG}"
  BIN_NAME="pwcov${EXT}"

  echo "Building ${PKG_NAME}@${VERSION} (${GOOS}/${GOARCH})..."
  mkdir -p "${PKG_DIR}/bin"

  OUT_ABS="$(cd "${PKG_DIR}/bin" && pwd)/${BIN_NAME}"
  (
    cd "${ROOT_DIR}/packages/pwcov"
    CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
      go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
      -o "${OUT_ABS}" ./cmd/pwcov
  )

  if [ -z "$EXT" ]; then
    chmod +x "${PKG_DIR}/bin/${BIN_NAME}"
  fi

  cat > "${PKG_DIR}/package.json" <<EOF
{
  "name": "${PKG_NAME}",
  "version": "${VERSION}",
  "description": "Prebuilt Go core binary (${NODE_OS}/${NODE_CPU}) for ${SCOPE}/${BASE_NAME}",
  "license": "MIT",
  "author": "Himenon",
  "repository": {
    "type": "git",
    "url": "https://github.com/Himenon/playwright-coverage-reporter.git"
  },
  "homepage": "https://github.com/Himenon/playwright-coverage-reporter#readme",
  "os": ["${NODE_OS}"],
  "cpu": ["${NODE_CPU}"],
  "preferUnplugged": true,
  "publishConfig": {
    "access": "public"
  },
  "files": [
    "bin/${BIN_NAME}"
  ]
}
EOF
done

echo "Generated all platform npm packages under ${OUT_BASE} for version ${VERSION}."
