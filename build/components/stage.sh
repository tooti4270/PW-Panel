#!/usr/bin/env bash
# Stage every §4 component binary for the given arch (default amd64)
# into internal/componentsbundle/bundle/<arch>/.
set -euo pipefail
cd "$(dirname "$0")"
ARCH="${1:-amd64}"
./singbox/build.sh "$ARCH"
./mieru/build.sh "$ARCH"
./trusttunnel/build.sh "$ARCH"
./xray-legacy/build.sh "$ARCH"
echo "staged:"
ls -lh "../../internal/componentsbundle/bundle/$ARCH/"
