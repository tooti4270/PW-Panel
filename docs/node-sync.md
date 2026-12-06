# Node sync kill-switch: `PWPANEL_NODE_SYNC=off`

Setting the environment variable `PWPANEL_NODE_SYNC` to `off` (any
case; the legacy `XUI_NODE_SYNC` spelling works too, per the tree's
envCompat pattern) disables **all** node sync/push activity for the
whole process:

- the periodic node traffic-sync job skips every tick (agent nodes and
  panel nodes alike — no status-driven drift heal, no reconcile, no
  traffic fold, no global-traffic push);
- the agent driver refuses every mutating call (`/node/v1/apply`,
  `/node/v1/users/*`, `/node/v1/traffic/reset`, `/node/v1/engines`,
  `/node/v1/auxlimits`, `/node/v1/speedlimits`) before anything leaves
  the process;
- the panel-node (Remote) driver likewise refuses every non-GET call;
- the service layer refuses agent sync ticks, engines pushes and
  speed-limit pushes outright.

Read-only probes (agent `/node/v1/status`, panel-node GETs, heartbeat
checks) still work, so an operator can inspect state while sync is off.

## When to use it

**Every rig/migration boot over a database that contains a real node
row must set `PWPANEL_NODE_SYNC=off`.** A panel boot normally treats an
enabled node row as a live node to converge: it renders that node's
config and pushes it. Booting a *copy* of a production database (for
seeding, migration rehearsal, or backup inspection) without the
kill-switch would push the copy's possibly-stale or empty config to the
real node and take its service down — this exact failure caused the
§11 cutover rollback. With the switch on, the boot is inert toward
nodes no matter what the database contains.

The switch is read from the environment at call time (never cached),
defaults to sync-on when unset or set to any other value, and is meant
as an operator safety control — not a per-node setting. The per-node
alternative for a single node is disabling its row (`enabled=false`),
which the assembled cutover database does for the real node as well;
the kill-switch is the belt to that suspenders.
