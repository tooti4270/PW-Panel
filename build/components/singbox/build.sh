#!/usr/bin/env bash
# Build the pinned sing-box sidecar binary into the §4 component bundle.
# Adapted from the fork's build/singbox/build.sh (same pin, same commit,
# same tag set, same clashapi-user patch discipline — see that file's
# header in the fork for the full rationale: the stock release lacks
# with_v2ray_api, so the panel could not account per-user traffic, and
# libcronet.so ships beside the binary for the naive outbound).
#
# Pin: sing-box v1.14.6, tag commit a713aee3058f97f3facc98e85244a3e73c82dca1.
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
OUT_ROOT="$REPO_ROOT/internal/componentsbundle/bundle"
SINGBOX_VERSION="v1.14.6"
SINGBOX_COMMIT="a713aee3058f97f3facc98e85244a3e73c82dca1"
SINGBOX_REPO="https://github.com/SagerNet/sing-box"
SINGBOX_TAGS="with_quic,with_utls,with_clash_api,with_gvisor,with_wireguard,with_dhcp,with_acme,with_tailscale,with_v2ray_api,with_naive_outbound,with_purego"
PATCH_FILE="$REPO_ROOT/build/components/singbox/clashapi-user.patch"

prepare_src() {
    if [[ -n "${SINGBOX_SRC:-}" ]]; then echo "$SINGBOX_SRC"; return; fi
    local cache="${SINGBOX_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/pw-panel-build/sing-box}"
    if [[ -d "$cache/.git" ]]; then
        git -C "$cache" fetch --depth 1 origin "refs/tags/$SINGBOX_VERSION" >&2 2>&1 || true
        git -C "$cache" checkout -q FETCH_HEAD >&2 2>&1 || true
    else
        mkdir -p "$(dirname "$cache")"
        git clone --depth 1 --branch "$SINGBOX_VERSION" "$SINGBOX_REPO" "$cache" >&2
    fi
    echo "$cache"
}

for goarch in "${@:-amd64}"; do
    src="$(prepare_src)"
    srccommit="$(git -C "$src" rev-parse HEAD)"
    [[ "$srccommit" == "$SINGBOX_COMMIT" ]] || { echo "sing-box source at $srccommit, pinned $SINGBOX_COMMIT — refusing" >&2; exit 1; }
    patch_sha="$(sha256sum "$PATCH_FILE" | awk '{print $1}')"
    if git -C "$src" apply --check "$PATCH_FILE" 2>/dev/null; then
        git -C "$src" apply "$PATCH_FILE"
    elif git -C "$src" apply -R --check "$PATCH_FILE" 2>/dev/null; then
        echo "clashapi-user.patch already applied"
    else
        echo "clashapi-user.patch neither applies nor is present — refusing to build an unpatched sidecar" >&2; exit 1
    fi
    outdir="$OUT_ROOT/$goarch"; mkdir -p "$outdir"
    libmod="github.com/sagernet/cronet-go/lib/linux_${goarch}"
    libdir="$(cd "$src" && go list -m -f '{{.Dir}}' "$libmod" 2>/dev/null || true)"
    if [[ -z "$libdir" || ! -f "$libdir/libcronet.so" ]]; then
        ( cd "$src" && go mod download "$libmod" ) || true
        libdir="$(cd "$src" && go list -m -f '{{.Dir}}' "$libmod" 2>/dev/null || true)"
    fi
    [[ -n "$libdir" && -f "$libdir/libcronet.so" ]] || { echo "cannot resolve $libmod — refusing" >&2; exit 1; }
    lib_sha="$(sha256sum "$libdir/libcronet.so" | awk '{print $1}')"
    tags_sha="$(printf %s "$SINGBOX_TAGS" | sha256sum | awk '{print $1}')"
    build_id="${srccommit}+${patch_sha}+${tags_sha}+${lib_sha}"
    marker="$outdir/.sing-box.commit"
    if [[ "${CORE_FORCE:-0}" != "1" && -x "$outdir/sing-box" && -f "$outdir/libcronet.so" && "$(cat "$marker" 2>/dev/null)" == "$build_id" ]]; then
        echo "sing-box ($goarch) already built from pinned source — skipping"; continue
    fi
    ( cd "$src" && CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" go build -trimpath -buildvcs=false -ldflags "-X 'github.com/sagernet/sing-box/constant.Version=${SINGBOX_VERSION#v}' -s -w -buildid=" -tags "$SINGBOX_TAGS" -o "$outdir/sing-box" ./cmd/sing-box )
    install -m 0755 "$libdir/libcronet.so" "$outdir/libcronet.so"
    echo "$build_id" > "$marker"
    echo "sing-box ($goarch) built from $srccommit + patch ${patch_sha:0:12}, libcronet ${lib_sha:0:12}"
done
