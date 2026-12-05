# PW-Panel rebrand — migration guide

PW-Panel v3 is built on the Sanaei 3x-ui **v3.12.0** codebase (see the single
attribution line in the main README). Everything an operator or an installed
system can touch carries the PW-Panel identity:

| Old (v3.12.0 upstream) | New (PW-Panel) |
|---|---|
| Go module `github.com/mhsanaei/3x-ui/v3` | `github.com/tooti4270/pw-panel/v3` |
| Binary `x-ui` | `pw-panel` |
| Install dir `/usr/local/x-ui` | `/opt/pw-panel` |
| Database folder `/etc/x-ui`, file `x-ui.db` | `/etc/pw-panel`, file `pw-panel.db` |
| Log dir `/var/log/x-ui` (`3xui.log`) | `/var/log/pw-panel` (`pw-panel.log`) |
| systemd units `x-ui.service` (debian/rhel/arch), `x-ui.rc` | `pw-panel.service.*`, `pw-panel.rc` |
| Menu script `x-ui.sh`, command `/usr/bin/x-ui` | `pw-panel.sh`, command `/usr/bin/pw-panel` |
| Release assets `x-ui-linux-<arch>.tar.gz` | `pw-panel-linux-<arch>.tar.gz` |
| Env vars `XUI_*` | `PWPANEL_*` (canonical; `XUI_*` still honoured as fallback) |
| Session cookie `3x-ui` | `pw-panel` |
| Fail2ban jail `3x-ipl` | `pw-ipl` |
| GitHub repo `MHSanaei/3x-ui` | `tooti4270/pw-panel` |
| Panel version | `3.12.0-pw.1` (3.12.0 lineage, PW build suffix) |

## Database adoption

The new binary adopts an existing database in place: on first init, if
`pw-panel.db` does not exist in the DB folder but a legacy `x-ui.db` does
(`config.LegacyDBPaths`), it is renamed to `pw-panel.db` (with its `-wal` /
`-shm` sidecars) instead of starting empty.

## How an installed panel crosses the rename (self-update trap)

An installed pre-rename panel carries an updater that queries the **old**
repo for the **old** asset name. It must not be stranded:

1. The GitHub repo rename redirects the old repo's web, release-download
   and API URLs to `tooti4270/pw-panel`.
2. The **first** PW-Panel-v3 release must ship the panel archive under
   **both** asset names — `pw-panel-linux-<arch>.tar.gz` (canonical) and
   `x-ui-linux-<arch>.tar.gz` (byte-identical compatibility alias) — so the
   old updater, following the redirect, can download and verify the new
   build under the name it asks for.
3. That binary adopts the existing database in place (see above) and its
   restart logic probes for whichever systemd unit is actually active, so
   the cross-over update cannot leave the panel down.
4. From then on the panel's updater points at `tooti4270/pw-panel` /
   `pw-panel-linux-<arch>.tar.gz` natively. The compatibility alias is
   dropped from the **second** PW-Panel-v3 release onwards.

## Notes

- Env vars: `PWPANEL_*` is the canonical spelling everywhere (panel,
  install.sh, update.sh, pw-panel.sh); `XUI_*` is honoured as a fallback so
  existing operator environments and systemd env files keep working.
- The upstream sponsors feed is **removed**: the panel's sponsor fetcher is
  disabled by default and never calls the upstream source. PW-Panel's own
  sponsor feed (master panel, `PWPANEL_SPONSOR_FEED_URL`) is wired in a
  later section; the `/sponsors` endpoint and slot contract are unchanged.
- Nothing in this migration touches inbounds, clients, node records or
  tokens: the database travels byte-for-byte apart from the file rename.
