# build/components — staging the §4 on-demand component bundle

These scripts stage the pinned component binaries into
`internal/componentsbundle/bundle/<goarch>/`, where the
`componentsbundle` package embeds them (`//go:embed all:bundle`). A
build without staged files still compiles: the panel then installs
components by sha256-verified download from the panel's own release
(`tooti4270/pw-panel`, `SHA256SUMS` asset) — see
`internal/web/service/components.go`.

Pins (identical to the fork's Core Settings):

| Component | Pin | Source |
|---|---|---|
| sing-box + libcronet | 1.14.6 | self-built from the pinned tag/commit with the fork's tag set (`with_v2ray_api` + official set) and `singbox/clashapi-user.patch` — `singbox/build.sh` |
| mita (mieru) | 3.40.0 | upstream release tarball, sha256 pinned in `mieru/build.sh` |
| trusttunnel_endpoint | 1.3.1 | upstream release tarball, sha256 pinned in `trusttunnel/build.sh` |
| xray-legacy | 26.4.17 | the fork's pinned patched build, sha256 pinned in `xray-legacy/build.sh` |

Run `stage.sh` to stage everything for the host arch, or the individual
scripts. `CORE_FORCE=1` re-fetches/rebuilds.
