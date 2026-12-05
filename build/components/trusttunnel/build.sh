#!/usr/bin/env bash
# Fetch the pinned TrustTunnel endpoint binary into the §4 component
# bundle. Adapted from the fork's build/trusttunnel/build.sh (same pin,
# same sha256): TrustTunnel v1.3.1, tarball sha256 is the GitHub release
# asset digest, re-verified by download on 2026-11-28.
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
OUT_ROOT="$REPO_ROOT/internal/componentsbundle/bundle"
TT_VERSION="v1.3.1"
TT_REPO="https://github.com/TrustTunnel/TrustTunnel"
sha_for_arch() {
    case "$1" in
        amd64) echo "29fd330eafab37eb8ab668dcbd57aa8f99b46e26b268e5dc9b416a483fadca97" ;;
        arm64) echo "b82795893d50ea1ffe92fe5712d14282a024e87ee968cca25afdc4cb0aae6238" ;;
        *) return 1 ;;
    esac
}
triple_for_arch() {
    case "$1" in
        amd64) echo "x86_64" ;;
        arm64) echo "aarch64" ;;
        *) return 1 ;;
    esac
}
for goarch in "${@:-amd64}"; do
    want_sha="$(sha_for_arch "$goarch")"
    triple="$(triple_for_arch "$goarch")"
    outdir="$OUT_ROOT/$goarch"; mkdir -p "$outdir"
    marker="$outdir/.trusttunnel_endpoint.sha256"
    if [[ "${CORE_FORCE:-0}" != "1" && -x "$outdir/trusttunnel_endpoint" && "$(cat "$marker" 2>/dev/null)" == "$want_sha" ]]; then
        echo "trusttunnel_endpoint ($goarch) already staged — skipping"; continue
    fi
    tarball="trusttunnel-${TT_VERSION}-linux-${triple}.tar.gz"
    tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    curl -fsSL -o "$tmp/$tarball" "$TT_REPO/releases/download/$TT_VERSION/$tarball"
    got_sha="$(sha256sum "$tmp/$tarball" | awk '{print $1}')"
    [[ "$got_sha" == "$want_sha" ]] || { echo "trusttunnel tarball sha256 mismatch: got $got_sha want $want_sha" >&2; exit 1; }
    tar -xzf "$tmp/$tarball" -C "$tmp"
    bin="$(find "$tmp" -name 'trusttunnel_endpoint' -type f | head -1)"
    install -m 0755 "$bin" "$outdir/trusttunnel_endpoint"
    echo "$want_sha" > "$marker"
    rm -rf "$tmp"; trap - EXIT
    echo "trusttunnel_endpoint ($goarch) staged, tarball sha256 verified: $got_sha"
done
