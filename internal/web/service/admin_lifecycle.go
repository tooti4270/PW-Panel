package service

// Wave-1 plain-admin lifecycle (Rebecca's admin_lifecycle.go shape, built
// in PW's cutoff style — ResellerService.EvaluateCutoffFor is the model):
// a periodic reconcile auto-disables a plain admin whose expiry / global
// user cap / global traffic cap is hit, records the reason on the user
// row, and disables the admin's live attributed clients; when the cause
// clears (cap raised, expiry extended, usage reset) it restores exactly
// the set it disabled and the login it took.
//
// Enforcement depth (honest): the admin loses login immediately (Enable
// is what CheckUser/session enforce, so client creation is blocked too —
// a disabled operator has no session) and their live clients are cut.
// There is no creation-time gate inside the 1-minute window between a
// cap being crossed and the next reconcile tick.
//
// Attribution: PW has no creator column on clients. An admin's clients
// are the union of their reseller-ledger rows (ResellerClient) and their
// group-created clients (GroupClient) — complete for resellers and for
// group flows; a plain admin's direct (non-group) creations are
// house-owned in PW's model and are NOT attributed (and not capped).
// Resellers are skipped here: their wallet cutoff already governs them.

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// AdminClientEmails returns the admin's attributed client emails
// (ledger-owned ∪ group-created), lower-cased.
func (s *AdminService) AdminClientEmails(userId int) ([]string, error) {
	db := database.GetDB()
	set := map[string]bool{}
	var fromLedger []string
	if err := db.Model(&model.ResellerClient{}).Where("user_id = ?", userId).Pluck("email", &fromLedger).Error; err != nil {
		return nil, err
	}
	var fromGroups []string
	if err := db.Model(&model.GroupClient{}).Where("user_id = ?", userId).Pluck("email", &fromGroups).Error; err != nil {
		return nil, err
	}
	for _, e := range append(fromLedger, fromGroups...) {
		set[strings.ToLower(e)] = true
	}
	out := make([]string, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	return out, nil
}

// AdminUsage aggregates an admin's standing: attributed client count,
// live used bytes (traffic rows) and created bytes (sum of client
// quotas) — the two counters TrafficLimitMode chooses between.
func (s *AdminService) AdminUsage(userId int) (count int, usedBytes int64, createdBytes int64, err error) {
	emails, err := s.AdminClientEmails(userId)
	if err != nil {
		return 0, 0, 0, err
	}
	count = len(emails)
	if count == 0 {
		return 0, 0, 0, nil
	}
	rs := &ResellerService{}
	snap, err := rs.UsageSnapshot(emails)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, v := range snap {
		usedBytes += v
	}
	var recs []model.ClientRecord
	if err := database.GetDB().Where("LOWER(email) IN (?)", emails).Find(&recs).Error; err != nil {
		return 0, 0, 0, err
	}
	for _, r := range recs {
		createdBytes += r.TotalGB
	}
	return count, usedBytes, createdBytes, nil
}

// adminLimitReason is the pure decision: "" while the admin is fine.
func adminLimitReason(u *model.User, count int, usedBytes, createdBytes int64, now time.Time) string {
	if u.IsSuperAdmin || u.IsReseller || u.Deleted {
		return ""
	}
	if u.ExpireAt > 0 && u.ExpireAt <= now.Unix() {
		return model.AdminReasonExpired
	}
	if u.UsersLimit > 0 && count >= u.UsersLimit {
		return model.AdminReasonUsersLimit
	}
	if u.DataLimitBytes > 0 {
		counter := usedBytes
		if model.NormalizeTrafficLimitMode(u.TrafficLimitMode) == model.TrafficLimitCreated {
			counter = createdBytes
		}
		if counter >= u.DataLimitBytes {
			return model.AdminReasonDataLimit
		}
	}
	return ""
}

// EvaluateAdminLifecycleFor reconciles one plain admin. inboundSvc may
// be nil (tests / rig-less callers flip client records directly, like the
// reseller cutoff). Returns (changed, error).
func (s *AdminService) EvaluateAdminLifecycleFor(userId int, inboundSvc *InboundService) (bool, error) {
	user := &model.User{}
	if err := database.GetDB().Where("id = ?", userId).First(user).Error; err != nil {
		return false, err
	}
	if user.IsSuperAdmin || user.IsReseller || user.Deleted {
		return false, nil
	}
	count, used, created, err := s.AdminUsage(userId)
	if err != nil {
		return false, err
	}
	reason := adminLimitReason(user, count, used, created, time.Now())

	if reason != "" && user.Enable {
		emails, err := s.AdminClientEmails(userId)
		if err != nil {
			return false, err
		}
		var live []string
		if len(emails) > 0 {
			var recs []model.ClientRecord
			if err := database.GetDB().Where("LOWER(email) IN (?) AND enable = ?", emails, true).Find(&recs).Error; err != nil {
				return false, err
			}
			for _, r := range recs {
				live = append(live, r.Email)
			}
		}
		if len(live) > 0 {
			if inboundSvc != nil {
				cs := &ClientService{}
				if _, _, err := cs.BulkSetEnable(inboundSvc, live, false); err != nil {
					return false, err
				}
			} else if err := database.GetDB().Model(&model.ClientRecord{}).
				Where("email IN (?)", live).Update("enable", false).Error; err != nil {
				return false, err
			}
		}
		blob, _ := json.Marshal(live)
		err = database.GetDB().Transaction(func(tx *gorm.DB) error {
			return tx.Model(&model.User{}).Where("id = ?", userId).Updates(map[string]any{
				"enable": false, "auto_disabled": true, "disabled_reason": reason,
				"lifecycle_clients": string(blob), "lifecycle_had_login": true,
				"login_epoch": gorm.Expr("login_epoch + 1"),
			}).Error
		})
		if err == nil {
			logger.Warningf("admin %d auto-disabled by lifecycle (%s): %d clients disabled", userId, reason, len(live))
		}
		return err == nil, err
	}

	if reason == "" && user.AutoDisabled {
		var live []string
		_ = json.Unmarshal([]byte(user.LifecycleClients), &live)
		if len(live) > 0 {
			if inboundSvc != nil {
				cs := &ClientService{}
				if _, _, err := cs.BulkSetEnable(inboundSvc, live, true); err != nil {
					return false, err
				}
			} else if err := database.GetDB().Model(&model.ClientRecord{}).
				Where("email IN (?)", live).Update("enable", true).Error; err != nil {
				return false, err
			}
		}
		err := database.GetDB().Transaction(func(tx *gorm.DB) error {
			updates := map[string]any{
				"auto_disabled": false, "disabled_reason": "",
				"lifecycle_clients": "", "lifecycle_had_login": false,
			}
			if user.LifecycleHadLogin {
				updates["enable"] = true
			}
			return tx.Model(&model.User{}).Where("id = ?", userId).Updates(updates).Error
		})
		if err == nil {
			logger.Warningf("admin %d auto-restored by lifecycle: %d clients re-enabled", userId, len(live))
		}
		return err == nil, err
	}
	return false, nil
}

// EvaluateAdminLifecycles reconciles every plain admin (the job entry).
func (s *AdminService) EvaluateAdminLifecycles(inboundSvc *InboundService) error {
	var users []model.User
	if err := database.GetDB().
		Where("is_super_admin = ? AND is_reseller = ? AND deleted = ?", false, false, false).
		Find(&users).Error; err != nil {
		return err
	}
	for i := range users {
		if _, err := s.EvaluateAdminLifecycleFor(users[i].Id, inboundSvc); err != nil {
			logger.Warning("admin lifecycle evaluation failed: ", err)
		}
	}
	return nil
}
