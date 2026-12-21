#!/bin/sh
# Build the release artifacts into dist/:
#   cardo-flash_<version>_<os>_<arch>.tar.gz + .tar.gz.sha256 for the four supported targets
#   install.sh  (BASE_URL stamped in)
#   VERSION     (the pointer install.sh reads first)
#   SHA256SUMS  (every checksum in one file)
#
# Usage: sh scripts/release.sh <version> [base-url]
# The binary is static: CGO_ENABLED=0 and pure-Go SQLite (modernc.org/sqlite).
set -eu

VERSION="${1:?usage: sh scripts/release.sh <version> <base-url>}"
BASE_URL="${2:?usage: sh scripts/release.sh <version> <base-url>}"

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
DIST="$ROOT/dist"
STAGE="$DIST/.stage"
rm -rf "$DIST"
mkdir -p "$STAGE"

# The server embeds its copy of install.sh; keep it byte-for-byte in sync before building.
cp "$ROOT/install.sh" "$ROOT/internal/adapter/http/install.sh"

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  name="cardo-flash_${VERSION}_${os}_${arch}"
  echo "building $name"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION -X main.releaseURL=$BASE_URL" \
    -o "$STAGE/cardo-flash" ./cmd/cardo-flash
  tar -czf "$DIST/$name.tar.gz" -C "$STAGE" cardo-flash
  printf '%s  %s\n' "$(sha256_of "$DIST/$name.tar.gz")" "$name.tar.gz" >"$DIST/$name.tar.gz.sha256"
done

# Stamp the download location into the served copy. The placeholder appears exactly once in
# install.sh; a release without a host is refused above, so a dist never carries a dead default.
PLACEHOLDER="__CARDO_FLASH_RELEASE_URL__"
sed "s|$PLACEHOLDER|$BASE_URL|g" install.sh >"$DIST/install.sh"
chmod 755 "$DIST/install.sh"
printf '%s\n' "$VERSION" >"$DIST/VERSION"
cat "$DIST"/*.tar.gz.sha256 >"$DIST/SHA256SUMS"

echo "dist/ ready for $VERSION:"
ls -1 "$DIST" | grep -v '^\.stage$'
