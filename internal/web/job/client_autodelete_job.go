package job

import (
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

// ClientAutoDeleteJob enforces the per-client autoDeleteDays field:
// clients whose expiry passed more than their configured delay ago are
// deleted (see ClientService.AutoDeleteExpiredClients).
type ClientAutoDeleteJob struct {
	clientService  service.ClientService
	inboundService service.InboundService
	xrayService    service.XrayService
}

func NewClientAutoDeleteJob() *ClientAutoDeleteJob {
	return &ClientAutoDeleteJob{}
}

func (j *ClientAutoDeleteJob) Run() {
	deleted, needRestart, err := j.clientService.AutoDeleteExpiredClients(&j.inboundService)
	if err != nil {
		logger.Warning("client auto-delete job failed:", err)
		return
	}
	if needRestart {
		j.xrayService.SetToNeedRestart()
	}
	if deleted > 0 {
		logger.Infof("client auto-delete: removed %d expired client(s)", deleted)
	}
}
