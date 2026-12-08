# Wave-1 Resellers/Admins + Services — PROGRESS

Continuation note: the first worker's implementation was found complete but
UNCOMMITTED in this worktree (context failure before any commit). This pass
inventoried it item-by-item against the mandate, verified, proved on a rig,
and committed in logical groups. A second pass (this file's final state)
re-verified the banked commits by code reading, rebased the branch onto the
production tip 4e33103, and re-ran the checks (see Verification).

## Mandate items

Commit column: original banked hash → hash after rebase onto 4e33103.

| # | Item | Status | Commit |
|---|------|--------|--------|
| 1 | ADMINS remove dead clientScope from admin edit dialog (scope only from profile; profile dialog keeps its own legit clientScope) | DONE | 4990f9c → 07ee17c |
| 2 | ADMINS permissions tab disabled + «profile overrides» note when profileId>0; editable for profile-less admins | DONE | 4990f9c → 07ee17c |
| 3 | ADMINS plain-admin expiry + global user cap + global traffic cap (used/created modes) as real User fields (ExpireAt/UsersLimit/DataLimitBytes/TrafficLimitMode) + dialog «lifecycle» tab | DONE | 19561da → 7941fec (backend) + 4990f9c → 07ee17c (dialog) |
| 4 | ADMINS table: usage + user-count + expiry columns; bulk enable/disable/delete (self/super skipped server-side) | DONE | 37fc2b2 → 283e0ae (backend) + 4990f9c → 07ee17c (table) |
| 5 | ADMINS disabled_reason (codes expired/users_limit/data_limit) set by lifecycle, shown on the admins table | DONE | 19561da → 7941fec + 4990f9c → 07ee17c |
| 6 | ADMINS periodic reconcile job (admin_lifecycle_job.go, PW job style): auto-disable + client cascade on cap/expiry, restore exactly the disabled set when cleared | DONE — depth below | 19561da → 7941fec |
| 7 | Soft-delete for admins/resellers | DONE with constraints — verdict below | 19561da → 7941fec (flag) + 37fc2b2 → 283e0ae (endpoints) |
| 8 | RESELLERS per-row «قالب‌ها» removed; ONE Templates button in page header | DONE | 4990f9c → 07ee17c |
| 9 | RESELLERS display-only «زیرنماینده‌ها» modal + row action removed (sub-reseller creation flow untouched) | DONE | 4990f9c → 07ee17c |
| 10 | RESELLERS global pricePerGB removed from pricing card (MoneyFor never read it); currency label stays; per-reseller pricePerGb in the edit dialog untouched | DONE | 4990f9c → 07ee17c |
| 11 | RESELLERS edit dialog section headings «ساخت مشتری / قیمت‌گذاری / برندینگ» (sectionCreate/sectionPricing/sectionBranding); all fields kept | DONE | 4990f9c → 07ee17c + 842f536 → 19058ea (keys) |
| 12 | SERVICES group delete dialog: optional «transfer members to target group» (DeleteGroupWithTransfer) before deletion; sole-membership guard satisfied via transfer | DONE | b40e9b5 → 938604c (backend) + 4990f9c → 07ee17c (dialog) |
| 13 | SERVICES row-menu «مشاهده» removed (was edit-dialog-on-admins-tab; real view = row expansion) | DONE | 4990f9c → 07ee17c |
| 14 | ASSESS per-group limits inside admin/reseller edit dialog | BUILT — feasibility below | 4990f9c → 07ee17c |

## Item 6 — lifecycle enforcement depth (honest)

- Enforcement is at reconcile ticks (job) + immediate effects: on trigger the
  admin's `enable` flips off and `login_epoch` bumps (live sessions revoked,
  login blocked ⇒ client creation blocked, since a disabled operator has no
  session), DisabledReason is recorded, and the admin's live attributed
  clients are disabled through ClientService.BulkSetEnable (real inbound
  push, same path as the reseller cutoff). On clear, exactly the recorded
  client set is re-enabled and login restored (LifecycleClients /
  LifecycleHadLogin bookkeeping mirrors ResellerProfile's cutoff fields).
- Attribution limit: PW has no creator column on clients. Attributed =
  ResellerClient ledger rows ∪ GroupClient rows. A plain admin's direct
  non-group creations are house-owned in PW's model, are NOT attributed and
  NOT capped. Resellers are skipped (wallet cutoff governs them); the super
  admin is exempt.
- Gap: no creation-time gate inside the window between a cap being crossed
  and the next reconcile tick. Flagged for wave-2 if Ali wants hard gating.
- Verify-pass confirmation: the job is registered in web.go startTask with
  the same cadence constant as the reseller cutoff job
  (`s.cron.AddJob(cadenceResellerCutoff, job.NewAdminLifecycleJob())`),
  matching the PW job pattern of ResellerCutoffJob.

## Item 7 — soft-delete verdict

FITS, implemented narrowly: `User.Deleted` flag only. Delete now sets
Deleted + Enable=false + LoginEpoch++ (sessions revoked); the user row, its
ResellerProfile and the full wallet ledger/history rows are KEPT (ledger is
append-only and untouched), and the account is filtered out of the
admin/reseller lists and cannot log in (CheckUser rejects Deleted). No
hard-delete path remains for admins/resellers through these endpoints, so
the wallet ledger can never be orphaned by a delete. There is no un-delete
UI (restore = direct DB flag flip); surfacing a trash/restore UI is wave-2.

Verify-pass confirmation (code-read, this pass):
- DeleteAdmin, DeleteReseller and CloseSub all route through
  softDeleteUserTx (flag flip only). CloseSub previously hard-deleted the
  profile + InboundAccess + User row after settling; it now settles, records
  the settle on the parent's ledger, and soft-deletes.
- DeleteReseller previously hard-deleted ResellerSilo + ResellerProfile +
  InboundAccess + User; now soft-delete only — silos/grants/ledger survive.
- ListAdmins filters `deleted = false`; ListResellers filters
  `deleted = false`; ListSubs skips Deleted users.
- CheckUser (panel/user.go) refuses `!user.Enable || user.Deleted`.
- The lifecycle reconcile query excludes super admins, resellers and
  Deleted users.
- The only remaining `Delete(&User)` in the touched services is
  CreateAdmin's rollback of a just-created row when ResellerProfile
  creation fails — pre-existing create-failure cleanup, not a delete
  endpoint. Permission-profile deletion (profiles/del) is a different
  entity and untouched.
- No new code path deletes wallet ledger rows (diff-wide grep: ledger
  appears in delete contexts only in comments and in the preservation
  test TestSoftDeleteResellerPreservesLedger).

## Item 14 — feasibility

FEASIBLE and BUILT (small + clean): group assignments already carry
per-assignee usersLimit/dataLimit/trafficLimitMode and an existing
assignment-update endpoint, so the admins page gained a «group limits» tab
in the admin edit dialog (edit-only, existing admins) rendering one
GroupLimitRow per assignment of that admin, saving through the same
endpoint the Services page uses. No new backend. (Reseller-side equivalent
already existed via the resellers page silos/assignments UI.)

## Fresh defect hunt (admins / resellers / services pages)

Verify-pass sweep of the 5 banked commits (full diff read + targeted
greps). No in-scope defects found; nothing was patched in this pass.

- Bulk ops: BulkSetAdminEnable / BulkDeleteAdmins skip the actor's own row,
  the super admin and Deleted rows server-side; bulk-disable bumps
  login_epoch (sessions revoked). Covered by
  TestAdminBulkOpsSkipSuperAndSelf.
- DeleteAdmin refuses Deleted targets (ErrAdminNotFound), refuses the super
  admin, and refuses a reseller with live clients (ErrResellerHasClients).
- DeleteGroupWithTransfer validates target (must exist, must differ),
  adds target memberships FIRST (sole-membership guard satisfied by
  construction), re-points GroupClient pool rows dropping email duplicates,
  then delegates to DeleteGroup. Assignments are deliberately NOT moved.
  Covered by TestGroupDeleteWithTransferMovesMembers.
- Lifecycle: TestAdminLifecycleUsersCapDisablesAndRecovers and
  TestAdminLifecycleExpiryAndDataLimit cover disable + exact restore.
- i18n: both locale files parse as valid JSON post-rebase; all wave-1 keys
  present (lifecycle, sectionPricing, deleteTransferLabel spot-checked).

## Rebase onto production tip 4e33103

DONE (this pass). Base moved 023ab7f → 4e33103 (adds dd156f1 services
theme fix + 4e33103 OpenVPN denial-reason change). Result stack:

- 7941fec admins: plain-admin lifecycle fields, reconcile job, soft-delete flag
- 283e0ae admins/resellers: narrow soft-delete + bulk enable/disable/delete
- 938604c services: group delete with optional transfer to target group
- 07ee17c frontend: admins lifecycle/bulk/group-limits, resellers tidy, services transfer-delete
- 19058ea i18n: wave-1 resellers/admins/services keys (en-US + fa-IR)

Conflicts: exactly one, in InboundGroupsPage.tsx — both sides had replaced
the broken-count hard-coded '#ff4d4f' with the theme variable. Resolved by
keeping the production side's `var(--ant-color-error)` WITH our side's
`#ff4d4f` fallback (`var(--ant-color-error, #ff4d4f)`), i.e. both changes
preserved. The ConfigProvider/useTheme hunks from dd156f1 and our
delete-transfer dialog hunks both verified present in the merged file.

Translations hotspot did not materialize: the production tip added ZERO
keys to either locale file; our 29 added keys per locale are uncontested
and all present post-rebase.

Tree-equivalence proof: `git diff 842f536 HEAD --stat` (pre- vs
post-rebase) shows ONLY the two production commits' own changes
(openvpn.go, openvpn_test.go, InboundGroupsPage.tsx theme lines) — every
wave-1 file is identical to the banked version apart from the one
resolved style line.

One transient: the first rebase attempt aborted a pick with a spurious
"local changes would be overwritten" on admin.go (racy-stat under heavy
disk thrash; the tree was verified clean) and completed cleanly on
--continue.

## Verification

Environment note (applies to every build check in this pass): the shared
VM was severely saturated by ~10 concurrent agent builds (load ≈ 50–65 on
1.5 shared CPUs, memory PSI "full" ≈ 40–50%, disk queue saturated — a
`go build` driver thread was observed in D state on blk_mq_get_tag, and
EVERY agent's Go linker on the box stalled at ~2.5 major faults/sec).
Previous verification workers died from the same infrastructure failures.

Per-check results:

- Code-reading verification (job registration, CheckUser Deleted
  rejection, soft-delete-only paths, ledger preservation, list filtering):
  PASS — evidence in Items 6/7 and the defect hunt above.
- `go build ./...` PRE-rebase: all packages COMPILED — two independent
  runs reached the main-package link stage with zero compile errors in
  the build log; the final CGO link never completed (box-wide linker
  stall, see environment note) and the runs were eventually killed.
  Compile-level PASS; link-level BLOCKED by environment.
- `go vet` on touched packages, `go test ./internal/web/service/`
  (+ controller/job), frontend `tsc --noEmit` + `vite build`: launched
  repeatedly; none completed within this pass's window due to the same
  saturation. Status: BLOCKED by environment, not by a code failure —
  no check produced a failure diagnostic; they starved, they did not
  fail. The 5 lifecycle/soft-delete/transfer tests exist and are listed
  in the defect hunt; they still need one green run on a quiet box.
- POST-rebase: the full chain (go build ./... → vet → tests → tsc →
  vite build) was re-launched detached against the rebased tree, logging
  to /tmp/w1-final.log on the VM; its outcome should be read from that
  log and this section amended. The rebased tree differs from the
  pre-rebase tree only by the production commits (proof above), so the
  pre-rebase compile evidence carries over; the changed packages
  (openvpn.go/openvpn_test.go) are production's own, already live.

## Locale edits (explicit)

- fa-IR.json + en-US.json: pages.admins.{lifecycle,expiry,usersLimit,
  dataLimitGB,trafficMode,modeUsed,modeCreated,disabledReason,
  reasonExpired,reasonUsersLimit,reasonDataLimit,bulkEnable,bulkDisable,
  bulkDelete,groupLimits,groupLimitsNote,noGroups,profileOverrides,…};
  pages.resellers.{sectionCreate,sectionPricing,sectionBranding};
  pages.inboundGroups.{deleteTransferNote,deleteTransferLabel}.
  (Exact key list: `git diff 023ab7f -- internal/web/translation/` —
  29 added leaf keys per locale, none removed, none conflicting with the
  production tip.)
