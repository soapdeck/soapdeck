#!/usr/bin/env bash
# Builds release archives for every supported platform into dist/,
# plus .deb and .rpm packages for Linux when the version looks like v1.2.3.
# Usage: scripts/release.sh [version]     (default: git describe, or "dev")
# Needs only Go. CGO is off, so every target cross-compiles from any host.
# The Linux packages use nfpm, which `go run` fetches on first use (pinned below).
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
TARGETS=(linux/amd64 linux/arm64 linux/riscv64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)
# nfpm needs a newer Go than go.mod pins; GOTOOLCHAIN=auto lets this one command fetch it
NFPM=(env GOTOOLCHAIN=auto go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2)
# Package managers need a numeric version: v1.2.3 -> 1.2.3, v1.2.3-rc.1 -> 1.2.3-rc.1. Branch builds skip packages.
PKG_VERSION=""
if [[ "$VERSION" =~ ^v?([0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?)$ ]]; then PKG_VERSION="${BASH_REMATCH[1]}"; fi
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
  if [ "$os" = linux ] && [ -n "$PKG_VERSION" ]; then
    # nfpm expands ${VERSION} and ${ARCH} itself, but not file paths, so fill in ${STAGE} here
    sed "s|\${STAGE}|${stage}|g" packaging/nfpm.yaml > "dist/stage/nfpm-${arch}.yaml"
    # named like the archives; nfpm's default names put "~" in prereleases, which GitHub renames on upload
    for packager in deb rpm; do
      VERSION="$PKG_VERSION" ARCH="$arch" \
        "${NFPM[@]}" package --config "dist/stage/nfpm-${arch}.yaml" --packager "$packager" --target "dist/${name}.${packager}"
    done
  fi
done
rm -rf dist/stage
[ -n "$PKG_VERSION" ] || echo "skipped .deb/.rpm: version ${VERSION} is not like v1.2.3"

# checksums
cd dist
if command -v sha256sum >/dev/null; then sha256sum soapdeck-* > SHA256SUMS; else shasum -a 256 soapdeck-* > SHA256SUMS; fi
echo; cat SHA256SUMS
