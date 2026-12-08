# Wave-1 dashlogin — PROGRESS / close-out

Branch `wave1/dashlogin`, rebased onto production tip `4e33103`
(openvpn: panel-disabled clients hear the pool that ran dry).
Worktree git status at close-out start: **clean**.
Evidence workspace: `~/workspace/.paneltest/wave1-dashlogin/`
(`vite-before/after.log`, `vitest.log`, `vitest2.log`, `gobuild-before.log`,
`gotest.log`, `gen.log`, `shots/`, `shots-before.log`, `verify/`).

## Mandate inventory vs commits

### 4bfbbf6 — expired-clients KPI (backend + generated API)
- `internal/web/service/client_paging.go`: `ExpiredCount` on the clients
  summary (`expiredExpr()` — expiry time passed, any enable state) + SQL
  aggregate in the summary query.
- `internal/web/service/client_paging_test.go`: summary test coverage
  (`TestListPagedSummary`).
- `frontend/src/schemas/client.ts`, `frontend/src/hooks/useClients.ts`
  (default 0), `frontend/src/pages/index/useDashboardSummary.ts`:
  `expiredCount` plumbed through.
- Generated API committed in the same commit: `frontend/public/openapi.json`,
  `frontend/src/generated/{examples,schemas,types,zod}.ts`
  (`types.ts: expiredCount: number`).

### 47e5508 — dashboard duplicate removals + dead components + last-updated + value tone
- Deleted dead components (files gone, see audit below):
  `ConnectionsCard.tsx`, `SystemStrip.tsx`, `ThroughputCard.tsx`,
  `VitalTile.tsx` (+ `ContainerMetrics.stories.tsx`,
  `frontend/src/test/vital-tile-label.test.tsx`).
- `IndexPage.tsx` / `IndexPage.css` (−479 lines CSS): duplicate cards/cells
  removed (duplicated system cells, duplicated traffic-split section and its
  second range select — before-probe showed `rangeSelects: 2`), expired KPI
  rendered (`subscription.expired` label, value + share hint, error tone).
- Last-updated line: `useStatusQuery.ts` exposes `dataUpdatedAt`;
  `IndexPage.tsx` renders `pages.index.ov.updatedAt` (before-probe:
  `hasUpdatedAt: false`).
- Resource-value tone at 75/90: `OverviewCards.tsx` `meterTone()`
  (≥90 error, ≥75 warning; value text toned from 75).
- `network-traffic-status.test.tsx` updated for the removed components.

### 6c49163 — login
- In-form error `Alert` in `LoginPage.tsx` (before-probe after bad login:
  `alertText: null`).
- Submit disabled until the form is filled (`submitDisabled`;
  before-probes: `submitDisabledEmpty/UserOnly/Filled: false`).
- Instant render + session auto-redirect (live session cookie skips the form).
- Cookie note under the form (`.login-cookie-note`,
  `pages.login.cookieNote` in `en-US.json` + `fa-IR.json`;
  before-probe: `hasCookieNote: false`).
- Rotating headline removed: `HEADLINE_INTERVAL_MS`, `headlineIndex`,
  `headlineWords` and the interval effect deleted from `LoginPage.tsx`.

## Grep audit (re-run at close-out, HEAD 6c49163)
- Dead components: `grep -rn "ConnectionsCard|SystemStrip|ThroughputCard|VitalTile" frontend/src`
  → **no matches**; the four files are absent from
  `frontend/src/pages/index/`. PASS.
- Rotating headline: `grep -rn "HEADLINE_INTERVAL_MS|headlineIndex|headlineWords" frontend/src`
  → **no matches** (only the unrelated static CSS keyframe name
  `headline-in` remains in `LoginPage.css`). PASS.
- Expired KPI wired end-to-end: backend `ExpiredCount`/`expiredExpr()` →
  zod schema → generated `types.ts` → `useClients`/`useDashboardSummary` →
  `IndexPage.tsx` KPI card. PASS.

## Verification evidence (post-rebase, HEAD = 3 commits above)
Timestamps UTC, 7 Dec 2026; last commit 19:25.

| Check | Verdict | Evidence |
|---|---|---|
| tsc (`tsc --noEmit`) | PASS | `verify/tsc.log` — 0 bytes, 19:50 (post-commit; tsc prints diagnostics on failure, empty = clean) |
| go build (`go build ./...`) | PASS | `verify/gobuild.log` — 0 bytes, 20:11 (post-commit; go build is silent on success) |
| gen run (`npm run gen`) | PASS (runs) | `verify/gen-after.log` — 22:05: openapigen wrote 85 schemas; openapi 292 paths / 307 operations |
| gen-check (no drift vs HEAD) | FAIL — pre-existing base drift, not dashlogin | `verify/gen-drift.patch` (73,164 bytes, 22:31): regen diff touches only `frontend/public/openapi.json` + `frontend/src/generated/{examples,schemas,types,zod}.ts`, adding fields from base commits (Settings/OpenVPN: `apiDocsEnabled`, `openvpnEmergency*`, `speedLimitEnabled`, `subReadOnly`, …) whose generated files were never committed on the base. The patch contains **no `expiredCount`** — dashlogin's own generated API was committed correctly in 4bfbbf6. Fixing the base drift is out of this branch's mandate (would import unrelated regen into the branch). |
| vite build | BLOCKED — infrastructure (see below) | Prior: `vite-after.log` truncated at "✓ 6084 modules transformed." (17:33, pre-commit); `build-before.log` ends `make: *** [Makefile:90: build-fe] Terminated`. Close-out re-run (`verify/vite-rerun.log`): killed after ~7 min in D state with no output — see infra note in that log |
| vitest | BLOCKED — infrastructure | `vitest.log`: 6 unhandled errors, "[vitest-pool]: Failed to start forks worker … Timeout waiting for worker to respond", "no tests" (185.61 s). `vitest2.log`: aborted on `CACError: Unknown option '--poolOptions'` before running. No substantive test failure is recorded in either log. |
| go test | INCONCLUSIVE — infrastructure | `gotest.log` and `verify/gotest-after.log` are both 0 bytes; a real `go test` run prints `ok …` lines, so an empty log cannot be taken as a pass. Close-out re-run of `go build ./...` was starved 18 min in D state and killed under the same load — outcome note appended in `verify/gobuild-rerun.log`. |
| After-screenshots | MISSING — not produced | `shots/` contains only the before set (below). Producing after-shots requires a rig run, which this close-out task explicitly excludes (NO rig). |

### Infrastructure evidence (why vite/vitest/go test could not be filled)
During close-out the shared cell was saturated by parallel wave-1 workers:
load average 48–66 on 1.5 shared CPUs, ~7.1/7.9 GB RAM used (~200 MB free,
swap in use). The re-run `go build ./...` driver sat in D state
(`folio_wait_bit_common`) for 18 min accumulating 10 s CPU and was killed;
the re-run vite build likewise sat in D state. Two prior close-out workers
died the same way. These are environment failures, not code failures: no
compiler, test, or build error output exists in any log for this branch's
code.

## Screenshots present (`~/workspace/.paneltest/wave1-dashlogin/shots/`)
Before set only (7 Dec, pre-change, dark theme; probes in `shots-before.log`):
- `before-dash-1440.png` — dashboard, dark, 1440 px, full page
- `before-dash-980.png` — dashboard, dark, 980 px, full page
- `before-login-980.png` — login, dark, 980 px
- `before-login-filled-980.png` — login filled, 980 px
- `before-login-error-980.png` — login after bad credentials, 980 px
  (probe: no Alert rendered — the pre-change behaviour 6c49163 fixes)

After set (dark dashboard + login incl. failed-login Alert state,
980 px + desktop): **not present** — see table above.

## Blocked / follow-ups
1. Re-run on a quiet machine: `vite build`, full `vitest run`,
   `go test ./...` — expected to pass per tsc/go-build/gen evidence, but
   not proven.
2. Capture the after-screenshot set with the existing
   `~/workspace/.paneltest/wave1-dashlogin/shots.mjs` against a rig build
   (probes assert: submit disabled when empty/user-only, Alert text after
   bad login, cookie note present, `hasUpdatedAt: true`, one range select,
   expired KPI label present).
3. Base-branch hygiene (not this branch): commit the pending generated-API
   regen on the base so gen-check is clean for every wave-1 branch.
