# Sponsors — developer-controlled ads system (§9)

A **sponsor** is one entry of the sponsor strip shown on the login page
and the dashboard: a name, a logo and a link. Sponsors are managed in
exactly ONE place — the developer-run **master panel** — and every other
panel displays what the master publishes. This is Ali's model (ported
from the fork, `vpn-ui-coresettings/docs/sponsors.md`) on v3's display
contract. Code: `internal/database/model/sponsor.go`,
`internal/web/service/panel/sponsor.go` (display + feed),
`internal/web/service/panel/sponsor_admin.go` (management),
`internal/web/controller/sponsor.go` (management API),
`internal/web/controller/index.go` (public display routes).

## The display half (v3 contract, kept)

- Public `GET /sponsors` → `{success, obj: {contact?, sponsors: [Sponsor]}}`
  with v3's `Sponsor` payload shape (`id, name, enable, slots[], from,
  until, logo, title{}, text{}, link`) plus the §9 extension below.
- Slots in **dashboard / page / login**; a single sponsor renders per
  slot; the frontend keeps v3's **24 h dismiss** behaviour.
- Logos are **proxied through the panel** at `GET /sponsors/logo/:name`;
  no third-party host sees panel visitors.
- The payload handler rewrites relative logo paths to **absolute URLs**
  for the request's scheme/host/base-path (fork behaviour): the payload
  doubles as the feed, and a relative path would resolve against the
  consuming panel, which does not hold the file.

## Master vs distributed

The mode is an environment switch, read at call time (never cached),
following the `envCompat` pattern (`PWPANEL_*` canonical, `XUI_*`
fallback) — see `config.SponsorMaster()` / `config.SponsorFeedURL()`:

| | Master | Distributed (default) |
|---|---|---|
| Enabled by | `PWPANEL_SPONSOR_MASTER=1` (or `true`) | env unset / any other value |
| Sponsor management | super admin, via `/panel/api/sponsors` + the React page at `/panel/sponsors/manage` | **refused for everyone (404)** |
| Display payload source | local sponsors table | master feed cache only |
| Feed fetcher | no-op | fetches on start + every 3 h |

**The master gate comes first.** Every management method checks
`config.SponsorMaster()` BEFORE the super-admin check and refuses with
`ErrSponsorNotMaster` ("sponsors are managed on the master panel only |
اسپانسرها فقط از پنل اصلی مدیریت می‌شوند") when this panel is not the
master — even for a super-admin caller. The controller maps that refusal
to **HTTP 404**: in distributed mode the management surface does not
exist. The React management page renders a 404 there for the same
reason. Display is never gated — including for reseller-role sessions,
which see the dashboard slot exactly like the admin (the public
`/sponsors` route sits outside the `/panel/api` RBAC allowlist entirely).

## Scheduling: two gates, both must pass

A sponsor is visible only when **enabled** AND **inside its campaign
dates** AND **inside its daily window**:

1. **Campaign dates** — v3's `from`/`until` (stored as unix seconds
   `from_at`/`until_at`, 0 = unset). This is v3's own gate, kept.
2. **Daily window** — `startTime`/`endTime` in strict `HH:MM`
   (00:00–23:59), evaluated in **Asia/Tehran** wall-clock time
   (`SponsorVisibleAt`; the timezone database is embedded via
   `time/tzdata` so Tehran evaluation never silently falls back):
   - both empty = no window; setting only one is **refused** on
     create/update (both-or-neither);
   - `start < end` — visible while `start <= m < end`;
   - `start > end` — the window **crosses midnight**: visible while
     `m >= start OR m < end`;
   - `start == end` — the whole day;
   - unparseable stored values (a hand-edited DB) are treated as no
     window.

The management list computes `visibleNow` per row. In master mode the
display payload and the feed are filtered by the same evaluation.

### Payload extension

`Sponsor` gains `startTime`/`endTime` (omitted when empty). The master
already filters by window before serving, so distributed panels need no
clock logic of their own; the fields ride along so the payload stays
self-describing, and `activeSponsors` re-checks the window in
Asia/Tehran (a zone-fixed evaluation, identical on every host) as a
second gate next to the campaign check. The payload stays
v3-compatible: additive optional fields only.

## The feed (distributed mode)

A distributed panel fetches the master's public payload from

```
PWPANEL_SPONSOR_FEED_URL   (env override)
or, by default:  DefaultSponsorFeedURL — a NEUTRAL PLACEHOLDER constant
                 set to the real master address at release time. The
                 tree never contains a real panel URL.
```

The fetcher (`FetchSponsorFeed` / `StartSponsorFeedFetcher`, started
from `web.go`'s `startTask`) runs shortly after startup and then every
**3 hours**, with a 10-second HTTP timeout. It parses the standard
`{success, obj}` envelope (a bare `SponsorList` body is also accepted)
and stores the list in the single-row `SponsorFeedCache` DB table:

- A successful answer **replaces** the cache — including an empty
  sponsor list, which clears strips the master has switched off.
- Any failure (unreachable, non-200, malformed envelope) **keeps the
  old cache**: a master outage never blanks every panel's login page.

Display in distributed mode reads only the cache: no cache row yet →
empty strip; otherwise the cached items render as-is (their logos are
already the master's absolute URLs, and the local logo route proxies
them from the master on demand).

## Logos: uploaded files, absolute URLs out

Logos are uploaded (`POST /panel/api/sponsors/logo`, multipart field
`file`) and served by the panel itself:

- Files live in `<db folder>/sponsor-logos/`. The stored name is
  server-generated (128 random bits + extension); `Sponsor.Logo` stores
  `sponsor-logo/<generated name>`, the only shape the CRUD validator
  accepts and the only name the serving route resolves.
- Type is checked by content, not by the claimed name: PNG/JPEG/WebP
  must match their magic bytes, SVG must carry an `<svg>` root and no
  `<script>` anywhere. Size is capped at **256 KB**. SVG is additionally
  served with a sandboxing `Content-Security-Policy` and `nosniff`.
- Deleting a sponsor deletes its logo file once no other sponsor uses
  it.

## Cutover note

The live master panel (the current fork build) holds its sponsor rows
in the fork's `sponsors` table with the same stored logo shape
(`sponsor-logo/<name>`) and its logo files in `<db folder>/sponsor-logos/`.
Cutover (§11) must carry over: the sponsor row(s) — mapping the fork's
columns onto `from_at`/`until_at` only if campaign dates are ever set
(the fork rows carry just the daily window) — and the logo file(s) into
the new install's `sponsor-logos/` directory, keeping the generated
file names so stored values stay valid.
