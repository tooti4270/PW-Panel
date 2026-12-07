package job

// Wave-1 plain-admin lifecycle job: reconciles admin expiry / global
// user cap / global traffic cap (auto-disable + exact restore), on the
// same cadence as the reseller cutoff job. See
// service.AdminService.EvaluateAdminLifecycles for the rules and the
// honest enforcement-depth note.

import (
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type AdminLifecycleJob struct {
	adminService   service.AdminService
	inboundService service.InboundService
}

func NewAdminLifecycleJob() *AdminLifecycleJob { return &AdminLifecycleJob{} }

func (j *AdminLifecycleJob) Run() {
	if err := j.adminService.EvaluateAdminLifecycles(&j.inboundService); err != nil {
		logger.Warning("admin lifecycle job: ", err)
	}
}
