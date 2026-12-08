# Wave-1 Clients — PROGRESS

Branch: wave1/clients · Rebased onto: 4e33103 (production tip) · DO NOT DEPLOY
Close-out worker, 8 Dec 2026. No rig, no deploy (per mandate).

## State found (inventory)
- The earlier "died mid-rebase" worker had in fact FINISHED the rebase: no
  `.git/rebase-merge` / `rebase-apply` present, working tree clean except
  untracked `PROGRESS.md` (stale, pre-rebase text) and `shots/` (5 PNGs from a
  previous worker's screenshot pass — left untracked, not part of this mandate).
- Branch tip was ac490ca: **7 commits** on top of 4e33103 (the original 3
  implementation commits on old base 023ab7f, replayed + 1 test commit + 3 small
  fix commits made during that rebase). `git merge-base wave1/clients 4e33103`
  = 4e33103 exactly. No rebase work remained; nothing was aborted or redone.

## Rebase result — verified structurally sound
- Translations: programmatic key diff vs 4e33103 for both `en-US.json` and
  `fa-IR.json`: **0 keys missing, 0 keys changed, 23 keys added per locale**
  (all wave-1 clients keys: addTraffic, addDays, revokeSub, getIps,
  autoDeleteDays, matchCase/matchWholeWord, createdAt, toasts.*, …). Both
  sides' keys kept.
- `internal/web/web.go`: route/job registration diff vs 4e33103 shows exactly
  ONE addition — `AddJob(cadenceClientAutoDel, job.NewClientAutoDeleteJob())` —
  and zero removals. All base routes/jobs intact.
- Revoke route live: `POST /clients/revokeSub/:email` in
  `internal/web/controller/client.go`.

## Items (all committed pre-stop, carried through the rebase)
| # | Item | Status |
|---|------|--------|
| 1 | Row ⋯ quick-add submenus +10/20/50 GB, +7/30/90 days, guards (unlimited traffic / never-expires disabled) | done |
| 2 | Revoke subscription, row menu + confirm dialog (token regen, backend `POST /clients/revokeSub/:email`) | done (unit test) |
| 3 | Get IPs dialog (online IPs + copy-all, reuses `/clients/ips/:email`) | done |
| 4 | Per-client SpeedLimitDown/Up in edit-dialog Limits tab (+ merge fix so record rebuild no longer drops them) | done |
| 5 | Auto-delete N days after expiry + contact number — model + form + storage + hourly job (`ClientAutoDeleteJob`, `@every 1h`) | done (unit test) |
| 6 | createdAt column in table (+ sort options) | done |
| 7 | Match-case / whole-word toggles on Clients search (backend GLOB modes) | done (unit test) |
| 8 | REMOVE bulk-bar «Add to group» from Clients page (modal still used by inbounds AddClientsToGroupModal — different surface, kept) | done |

Defect hunt (from implementation workers, retained): partial updates silently
wiped speedLimit/contact/autoDeleteDays — fixed (preserved when keys absent);
record rebuild from inbound settings dropped SpeedLimitDown/Up — fixed. No
hard-coded hex colors / dead handlers in `frontend/src/pages/clients/*.tsx`.
Report verdicts honoured: owner column SKIP, dedicated empty-state SKIP.

## Post-rebase verification (this worker, 8 Dec, on tip ac490ca)
Environment: VM heavily saturated; Go toolchain at `~/tools/go/bin/go` (not on
default PATH); `GOTMPDIR=~/workspace/.gotmp`. Go suite ran 383 s wall (mostly
starved, not failed).

| Check | Result | Evidence |
|-------|--------|----------|
| `go build ./...` | ✅ PASS | `BUILD_OK` |
| `go vet ./internal/web/... ./internal/database/...` | ✅ PASS | `VET_OK` |
| `go test ./internal/web/service/ -run 'TestRevokeSubscriptionRotatesToken\|TestAutoDeleteExpiredClients\|TestClientSearchCondModes' -count=1 -v` | ✅ PASS | all 3 PASS (2.49 s / 1.38 s / 0.90 s), package ok 5.847 s |
| `vite build` | ✅ PASS | `VITE_OK` |
| `tsc --noEmit` | ⚠️ 7 errors — ALL pre-existing at base 4e33103, none from this branch | Error set at HEAD is **byte-identical** to error set at clean 4e33103 (scratch worktree + sorted diff: `TSC_ERROR_SET_IDENTICAL_TO_BASE`). Errors: 4× `src/pages/inbound-groups/InboundGroupsPage.tsx` (unused `Divider`; `Usage*Envelope \| null` vs `undefined` ×3 — services section, touched by dd156f1) and 3× `src/test/sub-links-tab.test.tsx` (missing required `subSingboxUrl` prop — the same pre-existing failure wave1/nodes already fixes in its own branch). NOT fixed here: out-of-section files; fixing would collide with the nodes branch's own fix and the services owner's work. Zero errors in any clients file. |

No defects attributable to this branch were found post-rebase; no fix commits
were needed in this close-out.

## Final commit list (4e33103..HEAD)
- 11ee135 clients(wave1): contact + autoDeleteDays fields, search match modes, speed-limit merge fix, hourly auto-delete job
- c683598 clients(wave1): Revoke subscription backend — regenerate sub token (item 2)
- 3f86392 clients(wave1): row quick-add submenus, revoke + Get IPs UI, speed/contact/auto-delete form fields, createdAt column, search toggles, drop bulk Add-to-group (items 1,2,3,4,5,6,7,8)
- f708d24 clients(wave1): unit tests — revoke rotation, auto-delete enforcement, search cond modes
- f9e3206 clients(wave1): fix tsc strict error in quick-add traffic guard (row.totalGB may be undefined)
- 6e33d18 clients(wave1): update row-actions memo test fixture for new required props
- ac490ca clients(wave1): fix revoke test — reload inbound before reading settings JSON
- (this PROGRESS.md commit)

## Open / handed back
- Pre-existing tsc debt at production tip (see table) — owner's call which
  branch fixes the InboundGroupsPage errors; sub-links test fix already exists
  on wave1/nodes (ac19ab5).
- Rig proof: NOT run (explicitly out of scope for this close-out).
- `shots/` (5 PNGs, previous worker) left untracked in the worktree.
