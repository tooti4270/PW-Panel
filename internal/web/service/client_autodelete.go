package service

import (
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

const dayMs = int64(24 * 60 * 60 * 1000)

// AutoDeleteExpiredClients enforces the per-client autoDeleteDays field
// (Rebecca parity, wave-1 clients): a client whose expiry time passed
// more than autoDeleteDays days ago is deleted through the standard
// BulkDelete funnel, so inbound settings, records, traffic rows and node
// snapshots are cleaned up exactly as for a manual delete.
//
// Only clients with a real expiry participate: expiryTime 0 (never
// expires) and negative values (delayed start, not yet activated) are
// never auto-deleted. The candidate scan is bounded to already-expired
// rows; the exact deadline check runs in Go so the day arithmetic
// cannot overflow in SQL.
func (s *ClientService) AutoDeleteExpiredClients(inboundSvc *InboundService) (int, bool, error) {
	db := database.GetDB()
	now := time.Now().UnixMilli()

	var records []model.ClientRecord
	if err := db.
		Where("auto_delete_days > 0 AND expiry_time > 0 AND expiry_time < ?", now).
		Find(&records).Error; err != nil {
		return 0, false, err
	}
	emails := make([]string, 0, len(records))
	for _, rec := range records {
		deadline := rec.ExpiryTime + int64(rec.AutoDeleteDays)*dayMs
		if deadline <= now {
			emails = append(emails, rec.Email)
		}
	}
	if len(emails) == 0 {
		return 0, false, nil
	}
	res, needRestart, err := s.BulkDelete(inboundSvc, emails, false)
	if err != nil {
		return res.Deleted, needRestart, err
	}
	return res.Deleted, needRestart, nil
}
