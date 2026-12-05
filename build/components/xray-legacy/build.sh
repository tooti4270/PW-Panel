#!/usr/bin/env bash
# Stage the pinned legacy Xray core (26.4.17, the fork's patched build)
# into the §4 component bundle. Adapted from the fork's
# build/core/build.sh legacy section: the artifact is a locally built
# patched core, not an upstream download — it is taken from
# $XRAY_LEGACY_BIN or the build cache
# ~/.cache/pw-panel-build/legacy-core/xray-26.4.17-<arch> and accepted
# ONLY when its sha256 matches the pin below (the fork's exact pin).
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
OUT_ROOT="$REPO_ROOT/internal/componentsbundle/bundle"
LEGACY_XRAY_VERSION="26.4.17"
LEGACY_XRAY_SHA256_amd64="9d91c5870f69002b3be1ae50e601006d625a7bc115a30bf8eb8f34bcd1cee5ab"
for goarch in "${@:-amd64}"; do
    case "$goarch" in
        amd64) pin="$LEGACY_XRAY_SHA256_amd64" ;;
        *) echo "no pinned legacy core for arch $goarch" >&2; exit 1 ;;
    esac
    outdir="$OUT_ROOT/$goarch"; mkdir -p "$outdir"
    marker="$outdir/.xray-legacy.sha256"
    if [[ "${CORE_FORCE:-0}" != "1" && -x "$outdir/xray-legacy" && "$(sha256sum "$outdir/xray-legacy" | awk '{print $1}')" == "$pin" ]]; then
        echo "xray-legacy ($goarch) already staged and sha256-verified — skipping"; continue
    fi
    src="${XRAY_LEGACY_BIN:-}"
    if [[ -z "$src" || ! -f "$src" ]]; then
        src="${XDG_CACHE_HOME:-$HOME/.cache}/pw-panel-build/legacy-core/xray-${LEGACY_XRAY_VERSION}-${goarch}"
    fi
    [[ -f "$src" ]] || { echo "legacy core artifact not found (set XRAY_LEGACY_BIN) — cannot stage an unpinned core" >&2; exit 1; }
    got="$(sha256sum "$src" | awk '{print $1}')"
    [[ "$got" == "$pin" ]] || { echo "legacy core sha256 mismatch: got $got want $pin — refusing to stage" >&2; exit 1; }
    install -m 0755 "$src" "$outdir/xray-legacy"
    echo "$pin" > "$marker"
    echo "xray-legacy ($goarch) staged, sha256 verified: $got"
done
