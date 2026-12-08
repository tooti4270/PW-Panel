# Wave-1 Settings — Progress

Branch `wave1/settings`, rebased onto production tip `4e33103` (feature/openvpn).
No rig, no deploy — rebase + verify + document only.

## Rebase

`git rebase 4e33103` completed with **zero conflicts**. The production delta
since the old base `023ab7f` was only two commits (`dd156f1` services
dark-theme ConfigProvider, `4e33103` OpenVPN depleted-reason), touching
`InboundGroupsPage.tsx` and `internal/web/service/openvpn*.go` — no overlap
with this branch's files. Both sides verified intact after the rebase:

- `dd156f1`'s ConfigProvider change is in the tree (ancestor commit).
- This branch's `AppSidebar.tsx` change stayed minimal: −6 lines (WeChat
  sidebar entry + `WechatOutlined` import) only; the other programs'
  sidebar entries untouched.
- All 14 locale files parse as valid JSON and carry both sides' keys.

## Mandate inventory (as implemented in the 3 rebased commits)

1. **WeChat removal (end-to-end)** — backend service/controller/job and the
   `service/wechat` package deleted; CPU/memory alarm scheduling extracted
   to `alarm_jobs.go` so alarms survive without WeChat; WeChat settings
   keys, UI tab/components and sidebar entry removed.
2. **LDAP removal (settings surface)** — `AllSetting` LDAP fields,
   update-form clear flags and the settings UI removed. **By design, not
   dangling:** the LDAP login path and sync job code remain, reading legacy
   keys through their getters with defaults kept in the settings store
   (`setting.go`: "Legacy LDAP defaults…"); the sync job is **no longer
   scheduled**. Verified: `internal/web/job` tests (incl. LDAP sync tests)
   pass; zero LDAP references in the frontend outside the generated
   snapshot, which was regenerated (below).
3. **Runtime-generated OpenAPI** — spec generated from the gin route table
   (`controller/openapi_gen.go`, `SetAPIRoutes` wired in `web.go`);
   `ApiDocsPage` renders it via Swagger UI from `/panel/api/openapi.json`;
   the hand-written `endpoints.ts`/`websocket-events.ts` catalog, the
   `gen:api`/`build-openapi` script and `public/openapi.json` are deleted.
   `TestRouteRegistryContract` now diffs the real router against the
   generated spec both ways.
4. **Dead `restartXrayOnClientDepleted` toggle** — UI toggle and
   `AllSetting` field removed. Backend getter kept deliberately: a stored
   row is still honoured, a missing row inherits the
   `restartXrayOnClientDisable` switch (`client_depletion_settings.go`;
   covered by `TestDepletionSettingInheritsDisableUnlessExplicitlyStored`,
   passing).

## Fixes made during this verification pass (each its own commit)

- `0eac5c3` — **Regenerated the frontend API snapshot**
  (`go run ./tools/openapigen`). The committed `frontend/src/generated/*`
  still carried `wechat*`, LDAP-settings and `restartXrayOnClientDepleted`
  fields from the pre-removal backend; regeneration drops all of them
  (0 remaining references) and picks up production-tip drift.
- `5d2f742` — **Dropped the orphaned `restartXrayOnClientDepleted` label**
  from all 14 locales (the i18n commit's stated intent; no frontend code
  referenced the key). All files re-validated as JSON.
- `37a9e58` — **mcp test**: `TestToolsHitDocumentedRoutes` parsed the
  deleted `endpoints.ts` and failed. The catalog cross-check is removed
  (route existence is now pinned by `TestRouteRegistryContract` against
  the generated spec; package mcp cannot import the router/spec generator
  — controller imports mcp). Test renamed `TestToolsHitExpectedRoutes`;
  all method/path/body/auth assertions kept.
- `9a51423` — **factory-defaults test**: dropped the stale
  `restartXrayOnClientDepleted` expectation from
  `TestGetFactoryDefaultsExposesBrowserSafeKeys` — the key is no longer an
  `AllSetting` field, and `GetFactoryDefaults` only exposes `AllSetting`
  keys, so its absence is the designed behaviour.

## Survivors counter-check (Rebecca-parity + PW-only settings)

All five Rebecca-parity capabilities and both PW-only settings still exist
in the settings model and UI after the removals:

| Capability | Backend | UI |
|---|---|---|
| API-docs on/off (`apiDocsEnabled`) | `setting.go` default + `GetApiDocsEnabled()` | `GeneralTab.tsx` toggle |
| Master speed-cap switch (`speedLimitEnabled`) | default + `GetSpeedLimitEnabled()` | `GeneralTab.tsx` toggle |
| Sub read-only mode (`subReadOnly`) | default + `GetSubReadOnly()` | `SubscriptionGeneralTab.tsx` toggle |
| Subscription-inactive template (`subDisabledTemplate`) | default (`DefaultSubDisabledTemplate`) | `SubscriptionGeneralTab.tsx` editor |
| SSL tab | `certStatus` / `uploadSubCert` endpoints | `SslTab.tsx`, wired in `SettingsPage.tsx` |
| Sponsor master (PW-only) | `config.SponsorMaster()` (`PWPANEL_SPONSOR_MASTER`), `service/panel/sponsor.go` | unchanged |
| Emergency force switch (PW-only, `openvpnEmergencyForceEnabled`) | default + getter in `openvpn_window.go` | `GeneralTab.tsx` toggle |

Dangling-reference sweep: no WeChat-notification or LDAP-settings symbols
remain in Go or frontend code. The only remaining "wechat" strings are the
unrelated mKCP `wechat-video` header-type camouflage (sub service / xray
forms) — a different feature, correctly untouched.

## Build & test results

- `go build ./...` — **PASS** (exit 0).
- `go vet ./internal/web/...` — **PASS** (no findings).
- `go test -count=1 ./internal/web/...` — **PASS** for: `web`,
  `web/controller`, `web/entity`, `web/locale`, `web/mcp` (after fix),
  `web/job`, `web/middleware`, `web/runtime`, `web/service/email`,
  `web/service/integration`, `web/service/outbound`, `web/service/panel`,
  `web/service/discord`, `web/service/tgbot`, `web/session`,
  `web/websocket`. Targeted re-run of the fixed factory-defaults tests:
  **PASS**.
- Frontend: `vite build` — **PASS**. `vitest run
  src/test/generated-examples.test.ts` — **PASS** (87/87, validates the
  regenerated snapshot). `tsc --noEmit` — **FAIL, pre-existing** (below).

### Failures NOT caused by this branch

- `web/service` — `TestComponentInstallRemoveLifecycle`: tries to download
  a component manifest (`SHA256SUMS`) from the network; HTTP 404 in this
  sandbox. `TestTuicUserRoutingDoesNotDoubleCountTraffic`: UDP `sendmsg:
  operation not permitted` — sandbox blocks UDP. Both in files untouched
  by this branch. (An earlier full-suite run also hit the default 10 m
  test-timeout purely from shared-CPU starvation; the 45 m-timeout re-run
  completed.)
- `web/network` — `TestProductionHTTPServersUseServeHTTPWrapper` flags a
  direct `Serve` call at `internal/web/service/ingress_decoy.go:80`. That
  file and the network package are byte-identical to production tip
  `4e33103` — the failure pre-exists on the production tip and is out of
  scope here.
- `tsc --noEmit` — 7 errors, all in files byte-identical to `4e33103`
  (`pages/inbound-groups/InboundGroupsPage.tsx`: unused `Divider` import +
  3 envelope nullability errors; `test/sub-links-tab.test.tsx`: missing
  `subSingboxUrl` prop ×3). The regenerated types do not touch the
  involved symbols; **zero tsc errors in any settings-touched file**.
  Pre-existing on the production tip; left for the owning programs.

### Known gap (pre-existing, not a rebase regression)

The i18n commit message claims the new `recordNodeUsage` /
`recordNodeUserUsage` keys were added "in all 14 locales"; in fact they
exist only in `en-US` and `fa-IR`. The other 12 locales fall back to
English (`fallbackLng` is configured in `frontend/src/i18n/react.ts`), so
the UI works, but the translations are incomplete. Left as-is rather than
machine-translating 12 locales in a verification pass.

## Final commit list (on top of `4e33103`)

- `7381365` wave1 settings (backend): remove WeChat notifications
  end-to-end, remove LDAP settings surface, runtime-generated OpenAPI
- `08b07ba` wave1 settings (frontend): drop WeChat/LDAP UI, ApiDocsPage
  renders generated OpenAPI
- `55e28a1` wave1 settings (i18n): drop wechat/ldap/depleted-toggle keys,
  add recordNodeUsage + generated-docs keys
- `0eac5c3` fix: regenerate frontend API snapshot
- `5d2f742` fix: drop orphaned restartXrayOnClientDepleted label from all
  14 locales
- `37a9e58` fix: mcp test — drop deleted endpoints.ts catalog check
- `9a51423` fix: factory-defaults test — depleted key absent by design
- (this file) docs: PROGRESS.md
