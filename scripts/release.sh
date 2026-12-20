#!/usr/bin/env bash
# Builds release archives for every supported platform into dist/.
# Usage: scripts/release.sh [version]     (default: git describe, or "dev")
# Needs only Go. CGO is off, so every target cross-compiles from any host.
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
TARGETS=(linux/amd64 linux/arm64 linux/riscv64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)
rm -rf dist && mkdir -p dist
export CGO_ENABLED=0

for t in "${TARGETS[@]}"; do
  os="${t%/*}"; arch="${t#*/}"
  name="soapdeck-${VERSION}-${os}-${arch}"
  ext=""; [ "$os" = windows ] && ext=".exe"
  stage="dist/stage/${name}"
  mkdir -p "$stage"
  GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "${stage}/soapdeck${ext}" ./cmd/soapdeck
  cp README.md LICENSE NOTICE "$stage/"
  mkdir -p "$stage/docs" && cp -R docs/user-guide.md docs/scripting.md docs/screenshots "$stage/docs/"
  mkdir -p "$stage/examples" && cp testdata/*.wsdl testdata/*.xsd "$stage/examples/"
  # pack.go sets the executable bit itself, so a release built on Windows still runs on Linux and macOS
  if [ "$os" = windows ]; then archive="${name}.zip"; else archive="${name}.tar.gz"; fi
  (cd dist/stage && go run ../../scripts/pack.go "${name}" "../${archive}")
  echo "built ${name}"
done
rm -rf dist/stage

# checksums
cd dist
if command -v sha256sum >/dev/null; then sha256sum soapdeck-* > SHA256SUMS; else shasum -a 256 soapdeck-* > SHA256SUMS; fi
echo; cat SHA256SUMS
