# Wave-1 Core Settings + Xray — PROGRESS

Branch `wave1/core`, rebased onto production tip `4e33103` (feature/openvpn).
NOT deployed — coordinator deploys serially.

## Commits (post-rebase hashes)

| Hash | Subject |
|---|---|
| 7652ff3 | core settings: drop dead daemon-core backend (wave-1 sweep) |
| 7337347 | core: remove dead protocol cards/flows from Core Settings page (wave-1) |
| d248f92 | xray: relocate geodata to Xray basics + drop stock version selector |
| 066588e | core/xray: balancer destination notes + core-settings translations |
| 1688650 | index: drop unused status prop from VersionModal (wave-1 tidy) |
| 936e8ad | core: drop unused strings import left by corepage endpoint removal |

The inherited uncommitted diff was banked first, before any build
(664b914 backend was already committed by the previous worker; the
remaining frontend + translations went in as f312f8b/dc49d87/fe46879,
rebased to the hashes above).

## Mandate inventory

REMOVED (dead cards/flows, hard-coded `not_installed`, no install path):
- Backend catalog/status in `corepage.go` now carries only xray + mtproto;
  L2TP/IPsec, PPTP, OpenVPN card, OpenConnect, SSTP, IKEv2, WireGuard-C,
  AmneziaWG, GRE and the SSH/RADIUS cards are gone, together with their
  catalog/provision/uninstall/config/reboot endpoints in
  `controller/server.go` (remaining corepage endpoints: status, logs,
  restart, restart-all, stop — all real).
- Core Settings page renders only the two real cores + host System
  section (retitled "System" with a host-prerequisites description,
  en/fa).
- Stock-Xray version selector removed from the dashboard VersionModal:
  its backend (`UpdateXray`) is deliberately gated and every switch
  attempt errored. The read-only `getXrayVersion` endpoint stays (used
  by MCP + core status). VersionModal's now-unused `status` prop was
  dropped (1688650).
- Geodata editor relocated from the dashboard modal to the Xray page's
  Basics tab ("Geodata Auto-Update"), with an `onSaved` refetch hook so
  the Xray page cannot overwrite a geodata save with stale template
  state; its test import path updated.

KEPT (counter-check — real install/run paths, untouched):
- Real OpenVPN engine (inbounds/nodes) — never was this card.
- Real WireGuard lanes (inbounds) — untouched; inbound form internals
  not touched anywhere in this branch.
- On-demand components (sing-box, mieru, TrustTunnel, xray-legacy) in
  `components.go` + the page's Optional components section.
- Pinned two-core switch (26.11.9 ↔ legacy 26.4.17) on Core Settings.
- Restart/stop/logs for xray + mtproto.
- Both balancer surfaces gained a plain destination note (core template
  vs subscription JSON), en/fa — no behaviour change.

FIXES made during verification:
- 936e8ad: `go build` failed on an unused `strings` import left in
  `controller/server.go` by the endpoint removal — removed.

## Verification (final rebased state)

- `go build ./...` — PASS (BUILD_ALL=0, post-rebase).
- `go build ./internal/web/...` — PASS (pre-rebase, all touched packages).
- `go vet ./internal/web/service/ ./internal/web/controller/` — PASS.
- `go test ./internal/web/service/ -run CorePage` — PASS
  (TestCorePageControlScope). First attempt failed at link with
  "No space left on device" (/tmp tmpfs full of stale go-build dirs);
  cleaned and re-ran with GOTMPDIR on disk — pass is genuine.
- `tsc --noEmit` — 7 errors, ALL pre-existing at base in untouched
  files (InboundGroupsPage.tsx ×4 from 023ab7f, sub-links-tab.test.tsx
  ×3). Zero errors in any wave-1 touched file.
- `vite build` — PASS (VITE=0).
- `vitest run src/test/geodata-section.test.tsx` — 2/2 PASS with a
  realistic timeout (120 s); with the default 5 s test timeout both
  "fail" as TestTimeoutError only — the shared CPU runs each test in
  8–15 s. Environment artefact, not a regression.
- Rebase onto 4e33103 — clean, zero conflicts (the two new base commits
  touch no translation keys; both sides' keys verified present and both
  JSON files parse).

## Rig proof

Rig built from this worktree (binary `~/workspace/.paneltest/wave1-core/pw-panel`),
fresh DB, `PWPANEL_NODE_SYNC=off`, port 31499, base path /fix/,
admin/admin set via CLI (fresh DBs randomize initial credentials).
Screenshots in `~/workspace/.paneltest/wave1-core/shots/`:

- `core-settings-desktop-dark.png` / `core-settings-980-dark.png` —
  Core Settings in dark mode: only Xray + MTProto Proxy cards,
  Optional components, pinned core switch, System prerequisites.
  DOM text audit: no L2TP/PPTP/OpenConnect/SSTP/IKEv2/RADIUS/
  not_installed strings anywhere on the page.
- `xray-desktop-dark.png` / `xray-980-dark.png` — Xray page, dark.
- `xray-basics-geodata-desktop-dark.png` — Geodata Auto-Update tab
  active inside Xray Basics with the relocated editor
  ("Use standard sources" / "Save & Restart Xray").

Rig caveats: the copied xray binary exits in this sandbox (cards show
"Error / exit status 255") — the page reports the real state honestly;
the copy's bin/config came from another rig. Screenshots show a slight
left clip from the sidebar overlay during capture; page content was
additionally verified via DOM text audits.

## Blockers / notes for coordinator

- None for merge. Deploy is the coordinator's step (not done here).
- Infra note: this VM's shared CPU is heavily throttled and long
  background jobs were SIGTERM'd repeatedly; all gates above were
  re-run to confirmed completion on the final tree.
