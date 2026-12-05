package job

// §7a reseller cutoff + daily-usage job: evaluates every reseller's
// expiry/balance cutoff (disable login + live clients, exact restore on
// recharge/extension) and snapshots daily usage for the reseller report.

import (
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type ResellerCutoffJob struct {
	resellerService service.ResellerService
	groupService    service.GroupService
	inboundService  service.InboundService
}

func NewResellerCutoffJob() *ResellerCutoffJob { return &ResellerCutoffJob{} }

func (j *ResellerCutoffJob) Run() {
	if err := j.resellerService.EvaluateCutoffs(&j.inboundService); err != nil {
		logger.Warning("reseller cutoff job: ", err)
	}
	// §8: the group pool cutoff ticks on the same job (fork parity).
	if err := j.groupService.EvaluateGroupCutoffs(&j.inboundService); err != nil {
		logger.Warning("group pool cutoff job: ", err)
	}
	if err := j.resellerService.SnapshotDailyUsage(); err != nil {
		logger.Warning("reseller daily usage snapshot: ", err)
	}
}
