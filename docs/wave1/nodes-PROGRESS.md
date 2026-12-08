# Wave-1 Nodes + Subscription — PROGRESS

Continuation #2 (2026-12-07): two prior workers died of infrastructure
context failures. State found: ZERO commits on wave1/nodes, no PROGRESS.md,
no shots/ — but a complete uncommitted working-tree implementation of
items 1–7 (16 files, +327/−232) plus 3 new test files. This worker
inventoried, verified, and committed that work; items are NOT restarted.

## Items

| # | Item | Status | Commit |
|---|------|--------|--------|
| 1 | Remove NodeBundleDialog; creation ends with success toast | DONE | d153507 (UI) |
| 2 | Merge node remark/note into ONE field | DONE | d2fb8af backend + d153507 UI |
| 3 | «limited» status derived from DataLimit (list + filter) | DONE | d2fb8af backend + d153507 UI |
| 4 | Fetch-fingerprint button for agent-kind nodes | DONE | d2fb8af backend + d153507 UI |
| 5 | Byte memory column (memUsed/memTotal) | DONE panel-side; agent nodes report no memory → graceful absence (0 → UI hides bytes). Agent half NOT needed: bytes come from panel-kind status doc (mem.current/mem.total) which already existed in the probe payload; only persistence/UI were missing. | d2fb8af/d153507 |
| 6 | Split ↑/↓ node traffic counters | DONE — agent already reports up/down separately (xray.Traffic InboundTraffics Up/Down + aux deltas incl. emergency split); sync now charges used_up/used_down alongside used_traffic; list + stats modal show the split when non-zero. Pre-split rows keep split 0 (total only). | d2fb8af/d153507 |
| 7 | Importable placeholder CONFIGS for expired/depleted/disabled | DONE — links/Clash/JSON already replaced the whole body with a status-node config pre-wave (resolveInfoNodeRemark); the one gap was sing-box, which fell through to an empty body → serveSingboxBody error. Fixed: sing-box now returns a minimal importable config (marshalSingboxStatusConfig) whose selector default + SOCKS outbound tag carry the state message. Browser page/info view untouched. Gated by the existing subInfoNodeEnable setting (default on). | d2fb8af/d153507 |
| 8 | `?type=usage` sub endpoint | FLAGGED wave-2 (see verdict below) | — |

## Item 2 mechanics (remark/note merge)

- Survivor = **remark**. Evidence: the agent protocol (/node/v1/*) carries
  NEITHER field (both are panel-side operator bookkeeping); remark is the
  field every node kind has and the only one the list displays; Rebecca has
  a single note. Note existed only on the agent section of the form.
- Write path: `mergeNodeRemark(remark, note)` in node_contract.go folds a
  legacy client's note into remark (`remark + "; " + note`, note wins when
  remark empty, dedup when equal); `NodeMutationRequest.toNode()` stores
  the merged value in remark and writes note = "".
- Stored rows: idempotent backfill `mergeNodeNoteIntoRemark` in
  database/db.go (runs in initModels after backfillAgentNodeKind): rows
  with note≠'' get it moved/appended into remark, note cleared. Column
  kept (API compat); NodeView.note now echoes the merged remark value.
- Frontend: note field removed from the agent form section + NodeFormSchema;
  tags field takes the full row.

## Item 8 verdict — FLAG wave-2

Rebecca's `?type=usage` (internal/app/user/subscription.go SubscriptionUsage)
needs a per-user daily (+hourly for same-day) usage TIMESERIES from a
dedicated usage service (UserUsageTimeseries / UserUsageByNodes). PW has
no per-client timeseries store: ClientTrafficWindow holds only reset/renew
boundary snapshots (≤100/client), GroupUsageBucket is per-group/per-admin,
ResellerDailyUsage is per-reseller. Building this needs a new recording
pipeline inside the traffic-sync path + retention — not a cheap reuse of
existing storage. Flagged, not built.

## Item 5/6 evidence

- 5: probe() already parsed o.Mem.Current/Total for MemPct; bytes were
  simply dropped. Now persisted (nodes.mem_used/mem_total), exposed in
  NodeView + ProbeResultUI, rendered under the mem bar and in the stats
  modal only when memTotal > 0. Agent-kind nodes never report memory
  (their status path is the panel doc of panel-kind nodes) → bytes stay 0
  → hidden. No agent change, no local-node files touched.
- 6: node_agent.go SyncAgentNode already received per-inbound Up/Down;
  it summed them into one total. Split now accumulated (incl. aux/emergency
  deltas) and charged to used_up/used_down columns.

## Item 4 mechanics

Panel-kind fetch already existed. Agent form's certFingerprint is hex
(NormalizeCertFP) while the fingerprint endpoint returns the panel pin in
base64 — controller certFingerprint now converts base64→lowercase hex for
agent payloads, so the fetched value saves as-is. The agent's TLS
handshake precedes HTTP, so the fetch succeeds even though the agent 404s
the panel status path.

## Defect hunt (nodes page + sub delivery)

- NodeList.css / NodeFormModal.css / NodeHistoryPanel.css: zero hard-coded
  surface colors — all var(--ant-*) tokens (verified by grep). Remaining
  hex literals are data-series strokes in NodeHistoryPanel charts
  (#008771/#7c4dff/#1677ff/#fa8c16) and XRAY_ERROR_COLOR #722ED1 in
  NodeList.tsx — accent/series colors, legible on both themes; left as-is.
- Status filter previously missing entirely; added (item 3) incl. limited.
- useNodesQuery header totals + NodesPage bandwidth sum treated
  status==='limited' nodes as offline; fixed to count them as online
  (they are up, just quota-exhausted).
- No stale rig processes from the dead wave-1 workers were found holding
  ports (other waves' rigs belong to live parallel tasks — untouched).
- NOT touched (parallel local-node task): local_node.go, node_sidecar.go,
  install.sh, main.go. No conflicts encountered.

## Proof

- go build ./... — see Continuation #3 below
- Unit tests: node_wave1_test.go (merge/limited/fold/mem+split view),
  node_note_merge_test.go (backfill), singbox_info_node_test.go
  (expired/depleted/disabled placeholder + active unchanged).
- Rig + screenshots: NOT done in the retry pass — coordinator order for
  the finish-the-last-mile retry was NO rig, NO deploy. Verification is
  build/vet/test/tsc/vite only (below).

## Continuation #3 — rebase onto production tip + final verification (2026-12-08)

Branch was already rebased onto production tip 4e33103 when this pass
started. Rebased stack (the d153507/d2fb8af hashes in the item table
above are the pre-rebase equivalents):

| Commit | Content |
|--------|---------|
| 954101a | nodes backend: remark/note merge, limited status, mem bytes, up/down split, agent fingerprint |
| cea13d3 | nodes UI |
| a6943df | sub sing-box placeholder |
| 59c427a | PROGRESS.md (continuation #2) |
| f5b5568 | test compile fix (seedSingboxStateClient arg count) |
| 3f4ee4b | nodes: dedup remark==note in boot backfill |
| ac19ab5 | test(sub): pass required subSingboxUrl in SubLinksTab tests |
| 4abc0a8 | test(sub): force disabled state in singbox seed |

### Disposition of the 2 uncommitted files

State found differed from the handoff: the working tree was CLEAN —
a prior retry attempt had already committed both files as 3f4ee4b.
Inspected and KEPT (sane, no revert):

- `internal/database/db.go` — `mergeNodeNoteIntoRemark` backfill:
  the append UPDATE now skips `remark = note` rows (previously a node
  whose legacy note equalled its remark got `remark; remark`), and a
  third UPDATE clears the legacy note column for exactly those rows.
  Idempotent (every statement filters `note != ''`; a second boot run
  matches zero rows) and boot-safe (plain UPDATEs on the nodes table,
  errors propagated like the surrounding statements). Consistent with
  the write-path `mergeNodeRemark`, which dedups the same case.
- `internal/database/node_note_merge_test.go` — gains the matching
  `same` case (`dup`/`dup` → remark `dup`, note cleared).

Also already committed by the prior attempt: ac19ab5 (SubLinksTab
tests pass the now-required `subSingboxUrl` prop — a tsc failure that
pre-existed at base 4e33103).

### Verification (post-rebase, this pass)

Environment: VM heavily saturated (load 10–15, shared with parallel
waves); all Go runs used GOTMPDIR=~/workspace/.gotmp, GOFLAGS=-p=2,
backgrounded with generous yields. First combined test run hit the
default 10 m per-package timeout in internal/database and
internal/web/service purely from starvation (panic: test timed out,
goroutines idle) — both packages PASS on rerun with -timeout 30m.

| Check | Result | Evidence |
|-------|--------|----------|
| go build ./... | PASS | exit 0, empty log |
| go vet ./internal/database/... ./internal/sub/... ./internal/web/service/... ./internal/web/controller/... | PASS | exit 0, empty log |
| go test ./internal/database/... | PASS (rerun) | ok internal/database 334.8s; dbtest ok; model ok. First run: 10m starvation timeout, no test failures before the panic |
| go test ./internal/sub/ | PASS (after fix) | ok 112.8s. First run had ONE real failure: TestSubSingbox_InfoNode_Disabled — see defect below |
| go test ./internal/web/service/ | PASS for all branch-touched code | All 137 node-pattern tests PASS incl. the 5 wave-1 tests (TestMergeNodeRemark, TestNodeViewMergesNoteIntoRemark, TestNodeViewLimitedStatus, TestNodeMutationFoldsNoteIntoRemark, TestNodeViewMemBytesAndTrafficSplit), 56.8s targeted run. Full-package run: only the 2 pre-existing environmental failures below |
| frontend tsc --noEmit | NO branch-caused errors | 4 errors, all in src/pages/inbound-groups/InboundGroupsPage.tsx (untouched by this branch). Proven pre-existing: base 4e33103 shows the same 4 PLUS 3 SubLinksTab errors that ac19ab5 fixed — the branch strictly improves tsc |
| frontend vite build | PASS | built in 14.26s, exit 0 |

### Defect found and fixed (4abc0a8)

TestSubSingbox_InfoNode_Disabled failed: the seeded "disabled" client
came back enabled, so GetSingbox served the real config instead of the
disabled placeholder. Root cause is in the TEST seed, not production
code: `ClientRecord.Enable` carries `gorm:"default:true"`, so
`db.Create` with Enable=false drops the zero value and the DB default
(enabled) wins — probe-verified (stored record read back Enable=true).
Fix: seed forces enable=false with an explicit Update after Create,
mirroring the panel's own disable path. The wave-1 production code
(placeholder verdict via hasEnabledClient) was correct.

### Pre-existing failures — NOT this branch (proven at base 4e33103)

Each fails identically on the untouched production tip in a scratch
worktree, in areas this branch does not touch:

- TestComponentInstallRemoveLifecycle (web/service): downloads
  SHA256SUMS over the network → HTTP 404 in this sandbox.
- TestTuicUserRoutingDoesNotDoubleCountTraffic (web/service): UDP
  sendmsg "operation not permitted" (sandbox network policy).
- TestDNSResolutionToLoopbackIsBlockedAtDial (web/service/wechat):
  DNS lookup i/o timeout in this sandbox.

### Item 8

`?type=usage` remains FLAGGED wave-2 (verdict above unchanged).
Not built in this pass, per instructions.
