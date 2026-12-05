package service

// §7a auto-cutoff (fork web/service/reseller_cutoff.go): an expired or
// exhausted reseller loses their login and every LIVE owned client, with the
// exact disabled set recorded on the profile; a recharge/extension restores
// exactly that set — never clients that were already off.

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// EvaluateCutoffFor evaluates one reseller. inboundSvc may be nil, in which
// case only the login/bookkeeping move (client enable flips are skipped and
// reported) — production callers (job, recharge) pass a real one.
// Returns (changed, error).
func (s *ResellerService) EvaluateCutoffFor(userId int, inboundSvc *InboundService) (bool, error) {
	profile, err := s.ProfileFor(userId)
	if err != nil {
		return false, nil // not a reseller
	}
	user := &model.User{}
	if err := database.GetDB().Where("id = ?", userId).First(user).Error; err != nil {
		return false, err
	}
	expired := IsExpired(*profile, time.Now())
	// Exhausted: nothing left to sell and something actually sold. Keyed on
	// SpentBytes, not the allowance: an admin who lowers the allowance below
	// what is already spent (or drains it negative) must still cut.
	exhausted := !profile.Unlimited && profile.SpentBytes > 0 && AvailableBytes(*profile) <= 0
	shouldCut := expired || exhausted

	if shouldCut && !profile.AutoDisabled {
		owned, err := s.OwnedEmails(userId)
		if err != nil {
			return false, err
		}
		emails := make([]string, 0, len(owned))
		for e := range owned {
			emails = append(emails, e)
		}
		// Exact live set: only clients currently enabled.
		var live []string
		if len(emails) > 0 {
			var recs []model.ClientRecord
			if err := database.GetDB().Where("email IN (?) AND enable = ?", emails, true).Find(&recs).Error; err != nil {
				return false, err
			}
			for _, r := range recs {
				live = append(live, r.Email)
			}
		}
		if len(live) == 0 && !user.Enable {
			return false, nil // nothing live to cut
		}
		reason := "exhausted"
		if expired {
			reason = "expired"
		}
		hadLogin := user.Enable
		if len(live) > 0 && inboundSvc != nil {
			cs := &ClientService{}
			if _, _, err := cs.BulkSetEnable(inboundSvc, live, false); err != nil {
				return false, err
			}
		} else if len(live) > 0 {
			// No inbound service: flip the records directly (tests / rig-less
			// callers). The panel funnel equivalent is BulkSetEnable.
			if err := database.GetDB().Model(&model.ClientRecord{}).
				Where("email IN (?)", live).Update("enable", false).Error; err != nil {
				return false, err
			}
		}
		blob, _ := json.Marshal(live)
		err = database.GetDB().Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", userId).Updates(map[string]any{
				"auto_disabled": true, "auto_disabled_reason": reason,
				"cutoff_clients": string(blob), "cutoff_had_login": hadLogin,
			}).Error; err != nil {
				return err
			}
			if hadLogin {
				return tx.Model(&model.User{}).Where("id = ?", userId).Update("enable", false).Error
			}
			return nil
		})
		if err == nil {
			logger.Warningf("reseller %d auto-cutoff (%s): %d clients disabled", userId, reason, len(live))
		}
		return err == nil, err
	}

	if !shouldCut && profile.AutoDisabled {
		var live []string
		_ = json.Unmarshal([]byte(profile.CutoffClients), &live)
		if len(live) > 0 {
			if inboundSvc != nil {
				cs := &ClientService{}
				if _, _, err := cs.BulkSetEnable(inboundSvc, live, true); err != nil {
					return false, err
				}
			} else {
				if err := database.GetDB().Model(&model.ClientRecord{}).
					Where("email IN (?)", live).Update("enable", true).Error; err != nil {
					return false, err
				}
			}
		}
		err := database.GetDB().Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", userId).Updates(map[string]any{
				"auto_disabled": false, "auto_disabled_reason": "", "cutoff_clients": "", "cutoff_had_login": false,
			}).Error; err != nil {
				return err
			}
			if profile.CutoffHadLogin {
				return tx.Model(&model.User{}).Where("id = ?", userId).Update("enable", true).Error
			}
			return nil
		})
		if err == nil {
			logger.Warningf("reseller %d auto-restored: %d clients re-enabled", userId, len(live))
		}
		return err == nil, err
	}
	return false, nil
}

// EvaluateCutoffs evaluates every reseller (the job's entry point).
func (s *ResellerService) EvaluateCutoffs(inboundSvc *InboundService) error {
	var profiles []model.ResellerProfile
	if err := database.GetDB().Find(&profiles).Error; err != nil {
		return err
	}
	for i := range profiles {
		if _, err := s.EvaluateCutoffFor(profiles[i].UserId, inboundSvc); err != nil {
			logger.Warning("reseller cutoff evaluation failed: ", err)
		}
	}
	return nil
}
