package job

import (
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"

	"github.com/google/uuid"
)

// SingboxJob reconciles the sing-box sidecar (§4) with the database:
// SyncSingbox renders/checks/reloads the one sidecar process, the
// per-user counters are query-and-reset and folded into the usual
// traffic accounting, and the clash-API IP-limit pass cuts
// over-limit connections. Mirrors MtprotoJob's shape.
type SingboxJob struct {
	singboxService service.SingboxService
	inboundService service.InboundService
}

// NewSingboxJob creates a new sing-box reconcile/traffic job instance.
func NewSingboxJob() *SingboxJob {
	return new(SingboxJob)
}

// Run performs one reconcile + accounting + IP-limit pass.
func (j *SingboxJob) Run() {
	traffics, clientTraffics := j.singboxService.CollectSingboxTraffic()
	if len(traffics) > 0 || len(clientTraffics) > 0 {
		if _, _, err := j.inboundService.AddXrayTrafficBatch(uuid.NewString(), traffics, clientTraffics); err != nil {
			logger.Warning("sing-box job: add traffic failed:", err)
		}
	}
	if _, err := j.singboxService.EnforceSingboxIPLimits(); err != nil {
		logger.Debug("sing-box job: IP-limit pass failed:", err)
	}
}
