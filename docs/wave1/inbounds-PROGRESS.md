# Wave-1 Inbounds+Hosts — PROGRESS
Base 023ab7f, branch wave1/inbounds. Inventory: no prior commits, clean tree (predecessors died before committing).
- Item 1 (OpenVPN form): STARTED then DISCARDED per coordinator scope change (dedicated task owns it). Reverted: protocol enum/Protocols, inbound settings union, defaults factory, node-protocols, canEnableSniffing; deleted new openvpn.ts schema + openvpn.tsx fields. Nothing committed.
- Item 2 (broken badge): DONE — list derives diagnostics client-side from existing form Zod schema (helpers.inboundDiagnostic, WeakMap-cached): invalid JSON / unknown protocol / schema failure => red «broken» badge + error text under remark (desktop column + mobile card); Rebecca's plain-vless/trojan compatibility_warning ported. Choice flagged: PW has no server validation_error field; deriving from the form's own schema was least invasive. Also fixed RTL marginRight->marginInlineEnd in client-count tags.
- Item 3 (toolbar dupe export): DONE — removed export + export-subs from toolbar More menu (InboundList generalActionsMenu); row export stays. Removed now-dead exportAllLinks/exportAllSubs handlers + narrowed GeneralAction in InboundsPage/list types. NOTE: toolbar export was export-ALL-links (not per-row) — capability removed per mandate wording.
- Item 4 (hosts arrows): DONE — up/down buttons + onMove removed (drag stays); actions column 176->112.
- Item 5 (hosts search toggles): DONE — Aa/W toggles in Hosts toolbar, services-page semantics (case fold + unicode whole-word regex) across remark/desc/address/sni/hostHeader/tags/inbound remark+tag.
- Defect (fixed): hard-coded English "same" for host security in HostList tag, HostFormModal select and Hosts overview band -> new locale key pages.hosts.fields.securitySame (en/fa).
- Defect (flagged, cross-cutting): OverviewBand segment palettes (PROTOCOL_SEGMENT_COLORS in InboundsPage, SECURITY_SEGMENT_COLORS in HostsPage) are hard-coded antd categorical hexes — consistent across sections and readable in dark; left as-is, recommend a shared token palette decision.
- Defect (flagged, minor): Hosts "Add Host" button silently disabled when no inbounds exist (no tooltip explaining why).
- Defect above FIXED (trivial, commit 82b2e5e): button wrapped in a Tooltip shown only in the disabled state («Create an inbound first — a host must belong to an inbound» / fa equivalent), new key pages.hosts.addHostNoInbounds in en-US + fa-IR (same en+fa pattern as this section's other new keys; the 14-locale parity test is already red at base — 566 en keys absent from 12 locales, 32 from fa — pre-existing, not introduced here).

## Rebase onto production tip 4e33103 (2026-12-08)
- `git rebase 4e33103`: CLEAN, zero conflicts (the two production commits dd156f1 + 4e33103 touch InboundGroupsPage.tsx + openvpn service only; the feared translations hotspot did not collide — both sides' keys preserved, verified in the merged tree).
- Rebased commits: f3d1a01 (broken badge), 7f10a18 (toolbar dupe export), 4468d4d (hosts arrows/search toggles/securitySame), plus fix 82b2e5e (Add Host tooltip) on top.

## Post-rebase verification (2026-12-08; VM heavily saturated throughout — load 50–95 from sibling agents, two runtime restarts wiped /tmp and killed early runs; results below are from completed runs)
- go build ./... — PASS. Evidence: BUILD_EXIT=0 (go1.27.4, 3m49s wall / 15s user — starved, not slow code). First attempt failed only at the final link step because a runtime restart wiped /tmp mid-link («cannot create /tmp/go-link-…/000036.o: no such file or directory»); retry with TMPDIR/GOTMPDIR under ~/workspace/.gotmp-inbounds passed. Environment failure, not code.
- go test ./internal/web/... (touched tree: branch changes zero .go files; Go-side delta is translation JSON only) — MIXED, no failure attributable to this branch:
  - ok: service/discord, service/email, service/integration, service/outbound, service/panel, service/tgbot (full run); session + websocket ok on rerun (their full-run "[build failed]" was peak-load fallout).
  - internal/web/service: FAIL in full run at the 600s package timeout inside TestGlobalTrafficHeartbeatLongIdleAndRecovery (goroutine stuck in submitTrafficWriteLane under load ~80). Isolated rerun of that single test: PASS (ok, 295.7s, EXIT=0) — it is intrinsically slow (long-idle simulation) and starved past the timeout in the full run. Environment-blocked in the full run, proven passing in isolation.
  - internal/web/service/wechat: FAIL TestDNSResolutionToLoopbackIsBlockedAtDial — «lookup receiver-dns.example: i/o timeout» (10.4s): the sandbox resolver times out instead of returning the resolution the rebinding guard test expects. Environment-dependent, package untouched by this branch.
  - internal/web: FAIL TestRouteRegistryContract — corepage routes (POST /panel/api/server/corepage/restart/:core, stop/:core, uninstall, …) registered in Go but absent from endpoints.ts. PRE-EXISTING at production tip: neither dd156f1/4e33103 nor this branch touch routes or endpoints.ts. Out of scope; flagging for the owning program.
- frontend tsc --noEmit — FAIL with 7 errors, ALL pre-existing: verified byte-identical error set on a pristine 4e33103 scratch worktree (InboundGroupsPage.tsx unused 'Divider' + 3× Usage*Envelope null-vs-undefined; src/test/sub-links-tab.test.tsx 3× missing subSingboxUrl prop). Zero errors in this branch's files (hosts/, inbounds/list/). TSC_EXIT=1 both at 4e33103 and at HEAD.
- frontend vite build — PASS. Evidence: «✓ built in 11.42s», VITE_EXIT=0, dist emitted to internal/web/dist (gitignored; tree clean after).

## Final commit list (branch wave1/inbounds, base 4e33103)
- f3d1a01 inbounds list: Rebecca broken badge + validation_error/compatibility_warning surfacing under remark
- 7f10a18 inbounds list: remove duplicated export/export-subs from toolbar More menu (export lives on the row)
- 4468d4d hosts: drop up/down reorder arrows (drag stays), add match-case/whole-word search toggles, localize security 'same' label
- 82b2e5e hosts: explain disabled Add Host button (tooltip when no inbounds exist)
- (this PROGRESS.md update)
