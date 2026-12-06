package job

import (
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"

	"github.com/google/uuid"
)

// DaemonsJob reconciles the §5 managed daemons (mieru's mita and the
// TrustTunnel endpoint) with the database and folds their per-user
// cumulative counters into the usual traffic accounting. Mirrors
// SingboxJob's shape; a no-op while the components are absent.
type DaemonsJob struct {
	mieruService       service.MieruService
	trusttunnelService service.TrustTunnelService
	openvpnService     service.OpenVPNService
	inboundService     service.InboundService
}

// NewDaemonsJob creates a new daemon reconcile/traffic job instance.
func NewDaemonsJob() *DaemonsJob {
	return new(DaemonsJob)
}

// Run performs one reconcile + accounting pass for both families.
func (j *DaemonsJob) Run() {
	var clientTraffics []*xray.ClientTraffic
	clientTraffics = append(clientTraffics, j.mieruService.CollectMieruTraffic()...)
	clientTraffics = append(clientTraffics, j.trusttunnelService.CollectTrustTunnelTraffic()...)
	// OpenVPN: sync also polls each daemon's management interface,
	// which reconciles the live-session registry the connection cap
	// is enforced against (and expires stale sessions).
	clientTraffics = append(clientTraffics, j.openvpnService.CollectOpenVPNTraffic()...)
	if len(clientTraffics) > 0 {
		if _, _, err := j.inboundService.AddXrayTrafficBatch(uuid.NewString(), nil, clientTraffics); err != nil {
			logger.Warning("daemons job: add traffic failed:", err)
		}
	}
}
