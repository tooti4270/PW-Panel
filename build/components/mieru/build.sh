#!/usr/bin/env bash
# Fetch the pinned mieru server binary (`mita`) into the §4 component
# bundle. Adapted from the fork's build/mieru/build.sh (same pin, same
# sha256): mieru v3.40.0, tarball sha256 is upstream's own .sha256.txt
# value, re-verified by download on 2026-11-28.
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
OUT_ROOT="$REPO_ROOT/internal/componentsbundle/bundle"
MIERU_VERSION="v3.40.0"
MIERU_REPO="https://github.com/enfein/mieru"
sha_for_arch() {
    case "$1" in
        amd64) echo "635dc431d5847cbd9567ed525ea55cc924949785617c6a5396bdd694917342a7" ;;
        arm64) echo "98d349cc21ea4d4a79a31c25eabdd39af4a7f6f3cf9f7d7a0a3eebda9ab70d76" ;;
        *) return 1 ;;
    esac
}
for goarch in "${@:-amd64}"; do
    want_sha="$(sha_for_arch "$goarch")"
    outdir="$OUT_ROOT/$goarch"; mkdir -p "$outdir"
    marker="$outdir/.mita.sha256"
    if [[ "${CORE_FORCE:-0}" != "1" && -x "$outdir/mita" && "$(cat "$marker" 2>/dev/null)" == "$want_sha" ]]; then
        echo "mita ($goarch) already staged — skipping"; continue
    fi
    tarball="mita_${MIERU_VERSION#v}_linux_${goarch}.tar.gz"
    tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    curl -fsSL -o "$tmp/$tarball" "$MIERU_REPO/releases/download/$MIERU_VERSION/$tarball"
    got_sha="$(sha256sum "$tmp/$tarball" | awk '{print $1}')"
    [[ "$got_sha" == "$want_sha" ]] || { echo "mita tarball sha256 mismatch: got $got_sha want $want_sha" >&2; exit 1; }
    tar -xzf "$tmp/$tarball" -C "$tmp"
    install -m 0755 "$tmp/mita" "$outdir/mita"
    echo "$want_sha" > "$marker"
    rm -rf "$tmp"; trap - EXIT
    echo "mita ($goarch) staged, tarball sha256 verified: $got_sha"
done
