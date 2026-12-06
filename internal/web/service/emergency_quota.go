package service

// OpenVPN Phase 4 — emergency-pool quota grants.
//
// The emergency quota lives ONLY on the client traffic row
// (xray.ClientTraffic.EmergencyQuotaBytes, Phase 2). Every grant
// path — panel create/edit, the sales-bot API, the emergency add-on,
// the admin grant — writes it through the helpers below so the pool
// has exactly one store and one set of writers.
//
// Money discipline: a reseller grant is priced by the SAME Quote /
// ChargeTicket machinery as normal volume (QuoteInput.EmergencyBytes
// in reseller.go) — there is no parallel money path. Admin grants are
// house money (no ticket), exactly like admin edits of TotalGB.

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

var (
	// ErrEmergencyNoTraffic: a grant was attempted for a client with
	// no traffic row (the row is created by the inbound apply path,
	// so this means the client does not really exist).
	ErrEmergencyNoTraffic = errors.New("client has no traffic row")
	// ErrDuplicateEmergencyAddon: the add-on's idempotency key was
	// already granted; the caller answers with the current status
	// instead of granting (or charging) twice.
	ErrDuplicateEmergencyAddon = errors.New("emergency add-on already granted for this idempotency key")
)

// EmergencyQuotaOf reads the client's emergency pool figures from its
// traffic row. found=false when the client has no traffic row.
func EmergencyQuotaOf(email string) (quota int64, used int64, found bool) {
	var t xray.ClientTraffic
	err := database.GetDB().Model(xray.ClientTraffic{}).
		Select("emergency_quota_bytes", "emergency_used_bytes").
		Where("email = ?", email).First(&t).Error
	if err != nil {
		return 0, 0, false
	}
	return t.EmergencyQuotaBytes, t.EmergencyUsedBytes, true
}

// SetEmergencyQuota sets the absolute emergency quota on the client's
// traffic row (admin edit / create grant). The used counter is never
// touched here.
func SetEmergencyQuota(email string, quotaBytes int64) error {
	if quotaBytes < 0 {
		return ErrInvalidQuota
	}
	res := database.GetDB().Model(xray.ClientTraffic{}).
		Where("email = ?", email).
		Update("emergency_quota_bytes", quotaBytes)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrEmergencyNoTraffic
	}
	return nil
}

// AddEmergencyQuota atomically increases the emergency quota by
// addBytes and returns the resulting quota.
func AddEmergencyQuota(email string, addBytes int64) (int64, error) {
	if addBytes <= 0 {
		return 0, ErrInvalidQuota
	}
	db := database.GetDB()
	res := db.Model(xray.ClientTraffic{}).
		Where("email = ?", email).
		Update("emergency_quota_bytes", gorm.Expr("emergency_quota_bytes + ?", addBytes))
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected == 0 {
		return 0, ErrEmergencyNoTraffic
	}
	quota, _, found := EmergencyQuotaOf(email)
	if !found {
		return 0, ErrEmergencyNoTraffic
	}
	return quota, nil
}

// --- emergency add-on purchase (sales-bot API) ---------------------------

// emergencyAddonDetail is the ResellerTransaction detail payload of a
// granted emergency add-on; the idempotency key rides in it so a
// duplicate callback can be recognised from the ledger itself.
type emergencyAddonDetail struct {
	Email          string `json:"email"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	Kind           string `json:"kind"`
}

// EmergencyAddonGranted reports whether an add-on with this
// idempotency key was already granted to the client by this reseller.
// An empty key never counts as granted (idempotency is opt-in per
// request, mirroring the create flow's EMAIL_TAKEN natural key: a
// caller that wants duplicate safety supplies a key).
func (s *ResellerService) EmergencyAddonGranted(resellerId int, email, key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	var rows []model.ResellerTransaction
	err := database.GetDB().
		Where("reseller_user_id = ? AND type = ?", resellerId, "emergency_addon").
		Find(&rows).Error
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		var d emergencyAddonDetail
		if json.Unmarshal([]byte(r.Detail), &d) == nil &&
			d.IdempotencyKey == key && d.Email == email {
			return true, nil
		}
	}
	return false, nil
}

// PrepareEmergencyAddon prices an emergency-volume add-on for a
// reseller-owned client through the standard Quote/reserve seam: the
// wallet is charged exactly the add-on bytes (silo coefficient
// included) and a refusal charges nothing. The caller applies the
// grant (AddEmergencyQuota + RecordEmergencyAddon) and calls Rollback
// if the grant fails.
func (s *ResellerService) PrepareEmergencyAddon(user *model.User, email string, addBytes int64) (ChargeTicket, error) {
	if user == nil || !user.IsReseller {
		return ChargeTicket{}, nil
	}
	if addBytes <= 0 {
		return ChargeTicket{}, ErrInvalidQuota
	}
	row, err := s.LedgerRow(email)
	if err != nil || row.UserId != user.Id {
		return ChargeTicket{}, ErrClientNotOwned
	}
	rec := &model.ClientRecord{}
	if err := database.GetDB().Where("email = ?", email).First(rec).Error; err != nil {
		return ChargeTicket{}, ErrClientNotOwned
	}
	consumed, err := s.consumed(row)
	if err != nil {
		return ChargeTicket{}, err
	}
	in := QuoteInput{
		Create: false, OldTotal: rec.TotalGB, NewTotal: rec.TotalGB,
		OldCharged: row.ChargedBytes, Consumed: consumed,
		CurrentExpiry: rec.ExpiryTime, NowMillis: time.Now().UnixMilli(),
		EmergencyBytes: addBytes,
	}
	return s.prepare(user, email, row.InboundId, in, false, row)
}

// RecordEmergencyAddon writes the audit/idempotency row of a granted
// add-on. It runs AFTER the quota increment landed; the charge itself
// is the ticket's sale row, written by reserve().
func (s *ResellerService) RecordEmergencyAddon(resellerId int, email string, addBytes int64, key string) error {
	detail, _ := json.Marshal(emergencyAddonDetail{Email: email, IdempotencyKey: key, Kind: "emergency_addon"})
	row := &model.ResellerTransaction{
		ResellerUserId: resellerId, ActorUserId: resellerId, Type: "emergency_addon",
		DeltaBytes: addBytes, Detail: string(detail), CreatedAt: time.Now().Unix(),
	}
	if err := database.GetDB().Create(row).Error; err != nil {
		return fmt.Errorf("record emergency add-on: %w", err)
	}
	return nil
}
