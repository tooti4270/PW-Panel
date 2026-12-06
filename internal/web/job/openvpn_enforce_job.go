package job

import (
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

// OpenVPNEnforceJob is the Phase 3 window-edge enforcer tick for the
// panel-local OpenVPN lane: it drops live sessions the emergency
// window has overtaken without emergency volume and keeps the tun
// interfaces' tc shaping at each session's applicable per-window
// speed. It runs on the DaemonsJob cadence (the registry it reads is
// refreshed by that job's management polls). Node-lane sessions are
// governed through the hook endpoint's directive replies instead —
// see service.EnforceOpenVPNWindowEdges.
type OpenVPNEnforceJob struct {
	openvpnService service.OpenVPNService
}

// NewOpenVPNEnforceJob creates a new enforcer job instance.
func NewOpenVPNEnforceJob() *OpenVPNEnforceJob {
	return new(OpenVPNEnforceJob)
}

// Run performs one enforcement pass over the local lane.
func (j *OpenVPNEnforceJob) Run() {
	j.openvpnService.EnforceOpenVPNWindowEdges()
}
