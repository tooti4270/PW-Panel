package service

// Rebecca-hybrid group extensions (Ali's decision, 2026-12-07): PW's §8
// groups keep every native rule (freeze, pool caps + cutoff, black-box,
// transfer, multi-group clients) and gain Rebecca Services' extras:
//
//   - per-assignee limits on an assignment (data limit, users limit,
//     traffic-limit mode, show-user-traffic, deleted-users accounting
//     with an optional cap) enforced by disabling ONLY that assignee's
//     clients in that group, restored exactly (GroupLimitState);
//   - a usage coefficient per group with a per-assignment override,
//     applied to pool usage, the stored counters and the analytics;
//   - stored per-group and per-assignee usage counters incl. lifetime
//     totals, accumulated by a recorder that diffs UsageSnapshot against
//     per-client baselines so every byte is counted exactly once;
//   - reset-usage (Rebecca semantics: current counters zero, lifetime
//     and deleted-users figures kept, limits re-evaluated);
//   - usage analytics over hour buckets: group timeseries, per-assignee
//     distribution, per-assignee trend;
//   - a per-group client list with bulk actions.
//
// The recorder and the limit evaluator run on the reseller cutoff job's
// one-minute tick (see RecordGroupUsage / EvaluateAssignmentLimits).

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

var (
	ErrGroupTrafficHidden = errors.New("this group's user traffic is hidden for your assignment | ترافیک کاربران این گروه برای شما قابل مشاهده نیست")
	ErrGroupActionUnknown = errors.New("unknown group client action")
)

// --- coefficients ---------------------------------------------------------------

// validateUsageCoefficient applies Rebecca's bounds: an unset value (0)
// means the default 1; anything else must be 0.01–100, rounded to cents.
func validateUsageCoefficient(v float64) (float64, error) {
	if v == 0 {
		return 1, nil
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0.01 || v > 100 {
		return 0, errors.New("usage coefficient must be between 0.01 and 100 | ضریب مصرف باید بین ۰٫۰۱ و ۱۰۰ باشد")
	}
	return math.Round(v*100) / 100, nil
}

func groupCoefficientOf(g *model.Group) float64 {
	if g == nil || g.UsageCoefficient <= 0 {
		return 1
	}
	return g.UsageCoefficient
}

// assignmentCoefficient resolves an assignment's effective coefficient:
// its own override when set, else the group's.
func assignmentCoefficient(a *model.GroupAssignment, g *model.Group) float64 {
	if a != nil && a.UsageCoefficient != nil && *a.UsageCoefficient > 0 {
		return *a.UsageCoefficient
	}
	return groupCoefficientOf(g)
}

func scaleByCoefficient(raw int64, coef float64) int64 {
	if raw <= 0 || coef == 1 {
		return raw
	}
	return int64(float64(raw) * coef)
}

// --- the usage recorder -----------------------------------------------------------

func hourBucketStart(now time.Time) int64 {
	return now.Unix() / 3600 * 3600
}

func (s *GroupService) addUsageBucket(groupId, userId int, bucketStart, bytes int64) error {
	if bytes <= 0 {
		return nil
	}
	db := database.GetDB()
	var b model.GroupUsageBucket
	err := db.Where("group_id = ? AND user_id = ? AND bucket_start = ?", groupId, userId, bucketStart).
		First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.Create(&model.GroupUsageBucket{
			GroupId: groupId, UserId: userId, BucketStart: bucketStart, Bytes: bytes,
		}).Error
	}
	if err != nil {
		return err
	}
	return db.Model(&model.GroupUsageBucket{}).Where("id = ?", b.Id).
		Update("bytes", gorm.Expr("bytes + ?", bytes)).Error
}

// RecordGroupUsage advances every group's stored counters by the usage
// its pool clients burned since the last tick. Each client's cumulative
// UsageSnapshot figure is diffed against its GroupUsageBaseline
// watermark; the positive delta lands — coefficient-scaled — in the
// group counters, the creator-assignment's counters, and the current
// hour's analytics buckets. A client seen for the first time is
// baselined at its current figure and counts nothing (counters start
// at zero for a group, as in Rebecca; history is not back-charged).
func (s *GroupService) RecordGroupUsage() error {
	db := database.GetDB()
	var groups []model.Group
	if err := db.Order("id asc").Find(&groups).Error; err != nil {
		return err
	}
	bucketStart := hourBucketStart(time.Now())
	for i := range groups {
		if err := s.recordGroupUsage(&groups[i], bucketStart); err != nil {
			logger.Warning("group usage recorder: group ", groups[i].Id, " failed: ", err)
		}
	}
	return nil
}

func (s *GroupService) recordGroupUsage(g *model.Group, bucketStart int64) error {
	db := database.GetDB()
	rows, err := s.liveGroupClients(g.Id)
	if err != nil {
		return err
	}
	var rs ResellerService
	snap, err := rs.UsageSnapshot(emailsOfGroupRows(rows))
	if err != nil {
		return err
	}
	groupCoef := groupCoefficientOf(g)
	assignments := map[int]*model.GroupAssignment{}
	loadAssignment := func(userId int) *model.GroupAssignment {
		if a, ok := assignments[userId]; ok {
			return a
		}
		a, _ := s.AssignmentFor(g.Id, userId)
		assignments[userId] = a
		return a
	}
	for _, row := range rows {
		rawNow := snap[emailKey(row.Email)]
		var base model.GroupUsageBaseline
		err := db.Where("group_id = ? AND email = ?", g.Id, row.Email).First(&base).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := db.Create(&model.GroupUsageBaseline{
				GroupId: g.Id, Email: row.Email, UserId: row.UserId, LastUsage: rawNow,
			}).Error; err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		delta := rawNow - base.LastUsage
		if delta < 0 {
			// The client's traffic was reset: the cumulative figure
			// restarted, so everything it shows now is new usage.
			delta = rawNow
		}
		if delta > 0 {
			gAdd := scaleByCoefficient(delta, groupCoef)
			if err := db.Model(&model.Group{}).Where("id = ?", g.Id).Updates(map[string]any{
				"used_traffic":          gorm.Expr("used_traffic + ?", gAdd),
				"lifetime_used_traffic": gorm.Expr("lifetime_used_traffic + ?", gAdd),
			}).Error; err != nil {
				return err
			}
			if err := s.addUsageBucket(g.Id, 0, bucketStart, gAdd); err != nil {
				return err
			}
			if a := loadAssignment(row.UserId); a != nil {
				aAdd := scaleByCoefficient(delta, assignmentCoefficient(a, g))
				if err := db.Model(&model.GroupAssignment{}).Where("id = ?", a.Id).Updates(map[string]any{
					"used_traffic":          gorm.Expr("used_traffic + ?", aAdd),
					"lifetime_used_traffic": gorm.Expr("lifetime_used_traffic + ?", aAdd),
					"created_traffic":       gorm.Expr("created_traffic + ?", aAdd),
				}).Error; err != nil {
					return err
				}
				if err := s.addUsageBucket(g.Id, row.UserId, bucketStart, aAdd); err != nil {
					return err
				}
			}
		}
		if base.LastUsage != rawNow || base.UserId != row.UserId {
			if err := db.Model(&model.GroupUsageBaseline{}).Where("id = ?", base.Id).
				Updates(map[string]any{"last_usage": rawNow, "user_id": row.UserId}).Error; err != nil {
				return err
			}
		}
	}
	// Prune watermarks whose pool row is gone (the delete settlement
	// removes its own; this catches paths that bypassed it). A pool row
	// whose account is merely gone keeps its watermark — it is not live,
	// so it accrues nothing.
	var poolRows []model.GroupClient
	if err := db.Model(&model.GroupClient{}).Where("group_id = ?", g.Id).Find(&poolRows).Error; err != nil {
		return err
	}
	poolKeys := make(map[string]bool, len(poolRows))
	for _, r := range poolRows {
		poolKeys[emailKey(r.Email)] = true
	}
	var bases []model.GroupUsageBaseline
	if err := db.Model(&model.GroupUsageBaseline{}).Where("group_id = ?", g.Id).Find(&bases).Error; err != nil {
		return err
	}
	for _, b := range bases {
		if !poolKeys[emailKey(b.Email)] {
			if err := db.Delete(&model.GroupUsageBaseline{}, b.Id).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// AttributeDeletedUsage settles a pool client's deletion into the
// deleted-users accounting: the usage the client burned since the
// recorder's last watermark (its un-recorded tail) is attributed —
// coefficient-scaled — to its creator assignment's DeletedUsersUsage
// (and to its created/lifetime figures and the group's counters), so
// deleting a heavy client cannot erase its consumption from the limits.
// MUST be called with the pre-delete usage snapshot BEFORE the
// GroupClient row is removed; ResellerService.RefundDeleted does so.
func (s *GroupService) AttributeDeletedUsage(email string, usageAllTime int64) error {
	row, err := s.GroupClientOf(email)
	if err != nil || row == nil {
		return err
	}
	db := database.GetDB()
	g, gerr := s.GetGroup(row.GroupId)
	if gerr != nil {
		return nil // group already gone: nothing left to attribute to
	}
	var base model.GroupUsageBaseline
	lastUsage := int64(0)
	berr := db.Where("group_id = ? AND email = ?", row.GroupId, row.Email).First(&base).Error
	if berr == nil {
		lastUsage = base.LastUsage
	}
	accrual := usageAllTime - lastUsage
	if accrual < 0 {
		accrual = 0
	}
	if accrual > 0 {
		bucketStart := hourBucketStart(time.Now())
		gAdd := scaleByCoefficient(accrual, groupCoefficientOf(g))
		if err := db.Model(&model.Group{}).Where("id = ?", g.Id).Updates(map[string]any{
			"used_traffic":          gorm.Expr("used_traffic + ?", gAdd),
			"lifetime_used_traffic": gorm.Expr("lifetime_used_traffic + ?", gAdd),
		}).Error; err != nil {
			return err
		}
		if err := s.addUsageBucket(g.Id, 0, bucketStart, gAdd); err != nil {
			return err
		}
		if a, _ := s.AssignmentFor(row.GroupId, row.UserId); a != nil {
			aAdd := scaleByCoefficient(accrual, assignmentCoefficient(a, g))
			if err := db.Model(&model.GroupAssignment{}).Where("id = ?", a.Id).Updates(map[string]any{
				"deleted_users_usage":   gorm.Expr("deleted_users_usage + ?", aAdd),
				"created_traffic":       gorm.Expr("created_traffic + ?", aAdd),
				"lifetime_used_traffic": gorm.Expr("lifetime_used_traffic + ?", aAdd),
			}).Error; err != nil {
				return err
			}
			if err := s.addUsageBucket(g.Id, row.UserId, bucketStart, aAdd); err != nil {
				return err
			}
		}
	}
	if berr == nil {
		if err := db.Delete(&model.GroupUsageBaseline{}, base.Id).Error; err != nil {
			return err
		}
	}
	return nil
}

// --- per-assignee limits ------------------------------------------------------------

// assignmentLimitFigure is the counter an assignment's data limit reads:
// the traffic-limit mode decides (Rebecca: used vs created).
func assignmentLimitFigure(a *model.GroupAssignment) int64 {
	if a.TrafficLimitMode == "created" {
		return a.CreatedTraffic
	}
	return a.UsedTraffic + a.DeletedUsersUsage
}

func assignmentOverLimit(a *model.GroupAssignment) bool {
	if a.DataLimit > 0 && assignmentLimitFigure(a) >= a.DataLimit {
		return true
	}
	if a.DeleteUserUsageLimitEnabled && a.DeleteUserUsageLimit > 0 &&
		a.DeletedUsersUsage >= a.DeleteUserUsageLimit {
		return true
	}
	return false
}

// AssignmentLimitsInput is one assignment's full limit set, as posted by
// the services page's per-admin limits dialog. A nil UsageCoefficient
// means "inherit the group's".
type AssignmentLimitsInput struct {
	DataLimit                   int64    `json:"dataLimit" form:"dataLimit"`
	UsersLimit                  int      `json:"usersLimit" form:"usersLimit"`
	TrafficLimitMode            string   `json:"trafficLimitMode" form:"trafficLimitMode"`
	ShowUserTraffic             bool     `json:"showUserTraffic" form:"showUserTraffic"`
	UsageCoefficient            *float64 `json:"usageCoefficient"`
	DeleteUserUsageLimitEnabled bool     `json:"deleteUserUsageLimitEnabled" form:"deleteUserUsageLimitEnabled"`
	DeleteUserUsageLimit        int64    `json:"deleteUserUsageLimit" form:"deleteUserUsageLimit"`
}

// SetAssignmentLimits replaces one assignment's limits (super only) and
// immediately re-evaluates that assignment: a raised limit restores the
// assignee's clients, a lowered one disables them.
func (s *GroupService) SetAssignmentLimits(caller *model.User, groupId, userId int, in AssignmentLimitsInput, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	if _, err := s.GetGroup(groupId); err != nil {
		return err
	}
	a, err := s.AssignmentFor(groupId, userId)
	if err != nil {
		return err
	}
	if a == nil {
		return ErrGroupNotAssigned
	}
	if in.DataLimit < 0 || in.UsersLimit < 0 || in.DeleteUserUsageLimit < 0 {
		return errors.New("assignment limits cannot be negative")
	}
	mode := strings.TrimSpace(in.TrafficLimitMode)
	if mode == "" {
		mode = "used"
	}
	if mode != "used" && mode != "created" {
		return errors.New("traffic limit mode must be 'used' or 'created'")
	}
	var coef *float64
	if in.UsageCoefficient != nil {
		v, err := validateUsageCoefficient(*in.UsageCoefficient)
		if err != nil {
			return err
		}
		coef = &v
	}
	if err := database.GetDB().Model(&model.GroupAssignment{}).Where("id = ?", a.Id).
		Updates(map[string]any{
			"data_limit":                      in.DataLimit,
			"users_limit":                     in.UsersLimit,
			"traffic_limit_mode":              mode,
			"show_user_traffic":               in.ShowUserTraffic,
			"usage_coefficient":               coef,
			"delete_user_usage_limit_enabled": in.DeleteUserUsageLimitEnabled,
			"delete_user_usage_limit":         in.DeleteUserUsageLimit,
		}).Error; err != nil {
		return err
	}
	fresh, err := s.AssignmentFor(groupId, userId)
	if err != nil || fresh == nil {
		return err
	}
	_, err = s.evaluateAssignment(fresh, firstInboundSvc(inboundSvc))
	return err
}

// ResetDeletedUsersUsage zeroes one assignment's deleted-users accrual
// (Rebecca's per-admin reset) and re-evaluates its limit state.
func (s *GroupService) ResetDeletedUsersUsage(caller *model.User, groupId, userId int, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	a, err := s.AssignmentFor(groupId, userId)
	if err != nil {
		return err
	}
	if a == nil {
		return ErrGroupNotAssigned
	}
	if err := database.GetDB().Model(&model.GroupAssignment{}).Where("id = ?", a.Id).
		Update("deleted_users_usage", 0).Error; err != nil {
		return err
	}
	fresh, err := s.AssignmentFor(groupId, userId)
	if err != nil || fresh == nil {
		return err
	}
	_, err = s.evaluateAssignment(fresh, firstInboundSvc(inboundSvc))
	return err
}

// EvaluateAssignmentLimits is the limit half of the cutoff tick: every
// assignment past its data limit (or its deleted-users cap) has ONLY its
// own clients in that group disabled; every assignment back under its
// limit is restored exactly. Frozen and pool-cutoff groups are skipped —
// those mechanisms own their clients' state and their restores re-enable
// wholesale; the next tick after they finish re-applies limits.
func (s *GroupService) EvaluateAssignmentLimits(inboundSvc *InboundService) error {
	var assignments []model.GroupAssignment
	if err := database.GetDB().Order("id asc").Find(&assignments).Error; err != nil {
		return err
	}
	changed := false
	for i := range assignments {
		c, err := s.evaluateAssignment(&assignments[i], inboundSvc)
		if err != nil {
			logger.Warning("group assignment limits: assignment ", assignments[i].Id, " failed: ", err)
			continue
		}
		changed = changed || c
	}
	if changed {
		var xrayService XrayService
		xrayService.SetToNeedRestart()
	}
	return nil
}

func (s *GroupService) evaluateAssignment(a *model.GroupAssignment, inboundSvc *InboundService) (bool, error) {
	if !a.LimitDisabled && a.DataLimit <= 0 && !a.DeleteUserUsageLimitEnabled {
		return false, nil // nothing can engage or be released
	}
	g, err := s.GetGroup(a.GroupId)
	if err != nil {
		return false, err
	}
	if g.Frozen || g.CutoffActive {
		return false, nil
	}
	if assignmentOverLimit(a) {
		if a.LimitDisabled {
			return false, nil
		}
		return true, s.applyAssignmentLimit(a, inboundSvc)
	}
	if a.LimitDisabled {
		return true, s.restoreAssignmentLimit(a, inboundSvc)
	}
	return false, nil
}

// applyAssignmentLimit snapshots the assignee's live group clients'
// per-inbound enable state into GroupLimitState, then disables them —
// the Freeze two-phase pattern, scoped to one assignee.
func (s *GroupService) applyAssignmentLimit(a *model.GroupAssignment, inboundSvc *InboundService) error {
	db := database.GetDB()
	rows, err := s.liveGroupClientsForUser(a.GroupId, a.UserId)
	if err != nil {
		return err
	}
	liveEmails := map[string]bool{}
	for _, row := range rows {
		ids, err := servingInboundIds(row.Email)
		if err != nil {
			return err
		}
		for _, inboundId := range ids {
			inbound := &model.Inbound{}
			if err := db.Model(&model.Inbound{}).Select("id", "settings").
				Where("id = ?", inboundId).First(inbound).Error; err != nil {
				return err
			}
			prev, found := renderedEnable(inbound.Settings, row.Email)
			if !found {
				continue
			}
			state := &model.GroupLimitState{
				GroupId: a.GroupId, UserId: a.UserId, Email: row.Email,
				InboundId: inboundId, PrevEnable: prev,
			}
			if err := db.Where("group_id = ? AND user_id = ? AND email = ? AND inbound_id = ?",
				a.GroupId, a.UserId, row.Email, inboundId).FirstOrCreate(state).Error; err != nil {
				return err
			}
			if prev {
				liveEmails[row.Email] = true
			}
		}
	}
	if inboundSvc != nil {
		cs := &ClientService{}
		for email := range liveEmails {
			if _, _, err := cs.BulkSetEnable(inboundSvc, []string{email}, false); err != nil {
				logger.Warning("group assignment limit: disabling ", email, " failed: ", err)
			}
		}
	} else {
		var states []model.GroupLimitState
		if err := db.Where("group_id = ? AND user_id = ?", a.GroupId, a.UserId).Find(&states).Error; err != nil {
			return err
		}
		for _, st := range states {
			if !st.PrevEnable {
				continue
			}
			if _, err := s.setMembershipEnable(st.Email, st.InboundId, false); err != nil {
				logger.Warning("group assignment limit: disabling ", st.Email, " on inbound ", st.InboundId, " failed: ", err)
			}
		}
	}
	emails := make([]string, 0, len(liveEmails))
	for e := range liveEmails {
		emails = append(emails, e)
	}
	sort.Strings(emails)
	recorded, err := json.Marshal(emails)
	if err != nil {
		return err
	}
	return db.Model(&model.GroupAssignment{}).Where("id = ?", a.Id).Updates(map[string]any{
		"limit_disabled": true, "limit_disabled_emails": string(recorded),
	}).Error
}

// restoreAssignmentLimit re-enables exactly the snapshot
// applyAssignmentLimit took, then clears it — the Unfreeze pattern.
func (s *GroupService) restoreAssignmentLimit(a *model.GroupAssignment, inboundSvc *InboundService) error {
	db := database.GetDB()
	var states []model.GroupLimitState
	if err := db.Where("group_id = ? AND user_id = ?", a.GroupId, a.UserId).Find(&states).Error; err != nil {
		return err
	}
	changed := false
	for _, st := range states {
		if !st.PrevEnable {
			continue
		}
		flipped, err := s.setMembershipEnable(st.Email, st.InboundId, true)
		if err != nil {
			logger.Warning("group assignment limit: restoring ", st.Email, " on inbound ", st.InboundId, " failed: ", err)
			continue
		}
		changed = changed || flipped
	}
	if err := db.Where("group_id = ? AND user_id = ?", a.GroupId, a.UserId).
		Delete(&model.GroupLimitState{}).Error; err != nil {
		return err
	}
	if err := db.Model(&model.GroupAssignment{}).Where("id = ?", a.Id).Updates(map[string]any{
		"limit_disabled": false, "limit_disabled_emails": "",
	}).Error; err != nil {
		return err
	}
	if changed {
		var xrayService XrayService
		xrayService.SetToNeedRestart()
		if inboundSvc != nil {
			if err := xrayService.RestartXray(false); err != nil {
				logger.Warning("group assignment limit: core restart failed: ", err)
			}
		}
	}
	return nil
}

// ResetGroupUsage zeroes the group's and its assignments' current
// counters (Rebecca's reset-usage: lifetime totals and deleted-users
// figures are kept), then re-evaluates the group's assignment limits —
// an assignee whose figure fell back under their limit is restored.
func (s *GroupService) ResetGroupUsage(caller *model.User, groupId int, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	if _, err := s.GetGroup(groupId); err != nil {
		return err
	}
	db := database.GetDB()
	if err := db.Model(&model.Group{}).Where("id = ?", groupId).
		Update("used_traffic", 0).Error; err != nil {
		return err
	}
	if err := db.Model(&model.GroupAssignment{}).Where("group_id = ?", groupId).
		Update("used_traffic", 0).Error; err != nil {
		return err
	}
	var assignments []model.GroupAssignment
	if err := db.Where("group_id = ?", groupId).Find(&assignments).Error; err != nil {
		return err
	}
	for i := range assignments {
		if _, err := s.evaluateAssignment(&assignments[i], firstInboundSvc(inboundSvc)); err != nil {
			logger.Warning("group reset-usage: re-evaluating assignment ", assignments[i].Id, " failed: ", err)
		}
	}
	return nil
}

// --- group clients (list + bulk actions) -------------------------------------------

// GroupClientView is one client attached to a group, for the services
// page's clients section.
type GroupClientView struct {
	Email       string `json:"email"`
	Enable      bool   `json:"enable"`
	UsageBytes  int64  `json:"usageBytes"`
	TotalBytes  int64  `json:"totalBytes"`
	ExpiryTime  int64  `json:"expiryTime"`
	OwnerUserId int    `json:"ownerUserId"`
	// OwnerUsername resolves the creator by name for the list UI
	// (Rebecca shows people by name, never bare ids).
	OwnerUsername string `json:"ownerUsername"`
	Pool          bool   `json:"pool"`
	Member      bool   `json:"member"`
	SubId       string `json:"subId"`
}

// groupClientEmails returns the group's client email set: pool
// provenance rows ∪ group-model members.
func (s *GroupService) groupClientEmails(groupId int) (map[string]bool, error) {
	db := database.GetDB()
	set := map[string]bool{}
	var poolEmails []string
	if err := db.Model(&model.GroupClient{}).Where("group_id = ?", groupId).
		Pluck("email", &poolEmails).Error; err != nil {
		return nil, err
	}
	for _, e := range poolEmails {
		set[emailKey(e)] = true
	}
	var memberEmails []string
	if err := db.Table("client_group_memberships").
		Select("clients.email").
		Joins("JOIN clients ON clients.id = client_group_memberships.client_id").
		Where("client_group_memberships.group_id = ?", groupId).
		Pluck("clients.email", &memberEmails).Error; err != nil {
		return nil, err
	}
	for _, e := range memberEmails {
		set[emailKey(e)] = true
	}
	return set, nil
}

// GroupClients lists the group's clients. A super admin sees them all; an
// assignee sees only their own pool clients, and only when their
// assignment shows user traffic — otherwise ErrGroupTrafficHidden
// (Rebecca's 403 for the service users list).
func (s *GroupService) GroupClients(caller *model.User, groupId int) ([]GroupClientView, error) {
	if caller == nil {
		return nil, ErrGroupForbidden
	}
	if _, err := s.GetGroup(groupId); err != nil {
		return nil, err
	}
	db := database.GetDB()
	poolByEmail := map[string]*model.GroupClient{}
	var poolRows []model.GroupClient
	q := db.Model(&model.GroupClient{}).Where("group_id = ?", groupId)
	if !caller.IsSuperAdmin {
		a, err := s.AssignmentFor(groupId, caller.Id)
		if err != nil {
			return nil, err
		}
		if a == nil {
			return nil, ErrGroupNotAssigned
		}
		if !a.ShowUserTraffic {
			return nil, ErrGroupTrafficHidden
		}
		q = q.Where("user_id = ?", caller.Id)
	}
	if err := q.Find(&poolRows).Error; err != nil {
		return nil, err
	}
	for i := range poolRows {
		poolByEmail[emailKey(poolRows[i].Email)] = &poolRows[i]
	}
	memberKeys := map[string]bool{}
	if caller.IsSuperAdmin {
		var memberEmails []string
		if err := db.Table("client_group_memberships").
			Select("clients.email").
			Joins("JOIN clients ON clients.id = client_group_memberships.client_id").
			Where("client_group_memberships.group_id = ?", groupId).
			Pluck("clients.email", &memberEmails).Error; err != nil {
			return nil, err
		}
		for _, e := range memberEmails {
			memberKeys[emailKey(e)] = true
		}
	}
	keys := map[string]bool{}
	for k := range poolByEmail {
		keys[k] = true
	}
	for k := range memberKeys {
		keys[k] = true
	}
	emails := make([]string, 0, len(keys))
	for k := range keys {
		emails = append(emails, k)
	}
	sort.Strings(emails)
	if len(emails) == 0 {
		return []GroupClientView{}, nil
	}
	var rs ResellerService
	snap, err := rs.UsageSnapshot(emails)
	if err != nil {
		return nil, err
	}
	out := make([]GroupClientView, 0, len(emails))
	for _, key := range emails {
		rec := &model.ClientRecord{}
		if err := db.Where("LOWER(email) = LOWER(?)", key).First(rec).Error; err != nil {
			continue // pool row left behind by a bypassed delete: not a client anymore
		}
		v := GroupClientView{
			Email: rec.Email, Enable: rec.Enable, UsageBytes: snap[emailKey(rec.Email)],
			TotalBytes: rec.TotalGB, ExpiryTime: rec.ExpiryTime, SubId: rec.SubID,
			Member: memberKeys[emailKey(rec.Email)],
		}
		if pr, ok := poolByEmail[emailKey(rec.Email)]; ok {
			v.Pool = true
			v.OwnerUserId = pr.UserId
		} else if owner, err := rs.ClientOwner(rec.Email); err == nil {
			v.OwnerUserId = owner
		}
		out = append(out, v)
	}
	// Resolve owner names in one pass for the list UI.
	ownerIds := map[int]bool{}
	for _, v := range out {
		if v.OwnerUserId > 0 {
			ownerIds[v.OwnerUserId] = true
		}
	}
	if len(ownerIds) > 0 {
		ids := make([]int, 0, len(ownerIds))
		for id := range ownerIds {
			ids = append(ids, id)
		}
		var us []model.User
		if err := db.Where("id IN ?", ids).Find(&us).Error; err == nil {
			names := make(map[int]string, len(us))
			for _, u := range us {
				names[u.Id] = u.Username
			}
			for i := range out {
				out[i].OwnerUsername = names[out[i].OwnerUserId]
			}
		}
	}
	return out, nil
}

// GroupClientsAction runs one bulk action (enable | disable | reset |
// delete) over the subset of emails that are actually this group's
// clients — foreign emails are dropped silently, the PrepareBulk
// pattern. Super only: the group's clients span creators, and the
// destructive actions must not ride an assignee's narrower rights.
// Deletes go through the ordinary settlement (usage snapshot →
// BulkDelete → RefundDeleted), so pool rows, deleted-users accounting
// and refunds all settle exactly as a clients-page delete.
func (s *GroupService) GroupClientsAction(caller *model.User, groupId int, emails []string, action string, inboundSvc *InboundService) (int, error) {
	if err := requireGroupSuper(caller); err != nil {
		return 0, err
	}
	if _, err := s.GetGroup(groupId); err != nil {
		return 0, err
	}
	switch action {
	case "enable", "disable", "reset", "delete":
	default:
		return 0, ErrGroupActionUnknown
	}
	set, err := s.groupClientEmails(groupId)
	if err != nil {
		return 0, err
	}
	scoped := make([]string, 0, len(emails))
	seen := map[string]bool{}
	for _, e := range emails {
		k := emailKey(e)
		if set[k] && !seen[k] {
			seen[k] = true
			scoped = append(scoped, e)
		}
	}
	if len(scoped) == 0 {
		return 0, nil
	}
	cs := &ClientService{}
	switch action {
	case "enable", "disable":
		if _, _, err := cs.BulkSetEnable(inboundSvc, scoped, action == "enable"); err != nil {
			return 0, err
		}
	case "reset":
		if _, err := cs.BulkResetTraffic(inboundSvc, scoped); err != nil {
			return 0, err
		}
	case "delete":
		var rs ResellerService
		snap, err := rs.UsageSnapshot(scoped)
		if err != nil {
			return 0, err
		}
		if _, _, err := cs.BulkDelete(inboundSvc, scoped, false); err != nil {
			return 0, err
		}
		for _, e := range scoped {
			_ = rs.RefundDeleted(0, e, snap[emailKey(e)])
		}
	default:
		return 0, fmt.Errorf("%w: %q", ErrGroupActionUnknown, action)
	}
	return len(scoped), nil
}

// --- analytics -----------------------------------------------------------------------

// GroupUsagePoint is one analytics data point (unix seconds, bytes).
type GroupUsagePoint struct {
	Timestamp   int64 `json:"timestamp"`
	UsedTraffic int64 `json:"usedTraffic"`
}

// GroupAdminUsage is one assignee's share over a range.
type GroupAdminUsage struct {
	UserId      int    `json:"userId"`
	Username    string `json:"username"`
	UsedTraffic int64  `json:"usedTraffic"`
}

func (s *GroupService) checkAnalyticsAccess(caller *model.User, groupId int) error {
	if caller == nil {
		return ErrGroupForbidden
	}
	if caller.IsSuperAdmin {
		return nil
	}
	a, err := s.AssignmentFor(groupId, caller.Id)
	if err != nil {
		return err
	}
	if a == nil {
		return ErrGroupNotAssigned
	}
	return nil
}

// usagePoints aggregates the hour buckets for (group, userId) into
// points at the requested granularity, zero-filled across [start, end].
// userId 0 is the group total.
func (s *GroupService) usagePoints(groupId, userId int, start, end int64, granularity string) ([]GroupUsagePoint, error) {
	step := int64(3600)
	dayMode := granularity == "day"
	if dayMode {
		step = 86400
	}
	var buckets []model.GroupUsageBucket
	if err := database.GetDB().Model(&model.GroupUsageBucket{}).
		Where("group_id = ? AND user_id = ? AND bucket_start >= ? AND bucket_start < ?", groupId, userId, start, end).
		Order("bucket_start asc").Find(&buckets).Error; err != nil {
		return nil, err
	}
	sums := map[int64]int64{}
	for _, b := range buckets {
		k := b.BucketStart
		if dayMode {
			k = b.BucketStart / 86400 * 86400
		}
		sums[k] += b.Bytes
	}
	first := start
	if dayMode {
		first = start / 86400 * 86400
	} else {
		first = start / 3600 * 3600
	}
	points := []GroupUsagePoint{}
	for t := first; t < end; t += step {
		points = append(points, GroupUsagePoint{Timestamp: t, UsedTraffic: sums[t]})
	}
	return points, nil
}

// GroupUsageTimeseries is the group's usage over a range (hour or day
// granularity). An assignee caller sees the group total, as in Rebecca.
func (s *GroupService) GroupUsageTimeseries(caller *model.User, groupId int, start, end int64, granularity string) ([]GroupUsagePoint, error) {
	if err := s.checkAnalyticsAccess(caller, groupId); err != nil {
		return nil, err
	}
	return s.usagePoints(groupId, 0, start, end, granularity)
}

// GroupUsageAdminTimeseries is one assignee's usage trend. Assignees may
// only read their own series.
func (s *GroupService) GroupUsageAdminTimeseries(caller *model.User, groupId, userId int, start, end int64, granularity string) ([]GroupUsagePoint, error) {
	if err := s.checkAnalyticsAccess(caller, groupId); err != nil {
		return nil, err
	}
	if !caller.IsSuperAdmin && caller.Id != userId {
		return nil, ErrGroupForbidden
	}
	return s.usagePoints(groupId, userId, start, end, granularity)
}

// GroupUsageAdmins is the per-assignee distribution over a range.
func (s *GroupService) GroupUsageAdmins(caller *model.User, groupId int, start, end int64) ([]GroupAdminUsage, error) {
	if err := s.checkAnalyticsAccess(caller, groupId); err != nil {
		return nil, err
	}
	type row struct {
		UserId int
		Total  int64
	}
	var rows []row
	if err := database.GetDB().Model(&model.GroupUsageBucket{}).
		Select("user_id, SUM(bytes) as total").
		Where("group_id = ? AND user_id > 0 AND bucket_start >= ? AND bucket_start < ?", groupId, start, end).
		Group("user_id").Order("total desc").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]GroupAdminUsage, 0, len(rows))
	for _, r := range rows {
		if !caller.IsSuperAdmin && caller.Id != r.UserId {
			continue
		}
		u := GroupAdminUsage{UserId: r.UserId, UsedTraffic: r.Total}
		if usr, err := loadGroupUser(r.UserId); err == nil {
			u.Username = usr.Username
		}
		out = append(out, u)
	}
	return out, nil
}

// --- summary ---------------------------------------------------------------------------

// GroupsSummary feeds the services page's summary band.
type GroupsSummary struct {
	TotalGroups   int   `json:"totalGroups"`
	BrokenCount   int   `json:"brokenCount"`
	TotalUsers    int   `json:"totalUsers"`
	TotalInbounds int   `json:"totalInbounds"`
	TotalUsage    int64 `json:"totalUsage"`
	LifetimeUsage int64 `json:"lifetimeUsage"`
}

func (s *GroupService) GroupsSummary(caller *model.User) (*GroupsSummary, error) {
	if err := requireGroupSuper(caller); err != nil {
		return nil, err
	}
	db := database.GetDB()
	var groups []model.Group
	if err := db.Find(&groups).Error; err != nil {
		return nil, err
	}
	out := &GroupsSummary{TotalGroups: len(groups)}
	userSet := map[string]bool{}
	for _, g := range groups {
		var n int64
		if err := db.Model(&model.GroupInbound{}).Where("group_id = ?", g.Id).Count(&n).Error; err != nil {
			return nil, err
		}
		out.TotalInbounds += int(n)
		if n == 0 {
			out.BrokenCount++
		}
		out.TotalUsage += g.UsedTraffic
		out.LifetimeUsage += g.LifetimeUsedTraffic
		set, err := s.groupClientEmails(g.Id)
		if err != nil {
			return nil, err
		}
		for k := range set {
			userSet[k] = true
		}
	}
	out.TotalUsers = len(userSet)
	return out, nil
}
