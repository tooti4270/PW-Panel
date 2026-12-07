package service

// §8 black-box groups (PasarGuard model), ported from the fork's
// web/service/group.go (spec: vpn-ui-coresettings/docs/groups.md) onto v3's
// data model. The fork→v3 mapping that matters:
//
//   - Usage figure: the fork's ClientTraffic.AllTime is v3's cumulative
//     Up+Down — exactly what ResellerService.UsageSnapshot returns, so pool
//     usage is derived through the same seam the reseller accounting uses.
//   - Accounts layer: the fork's Account rows are v3's ClientRecord
//     (clients table); a pool row is "live" while its account record or its
//     traffic row still exists.
//   - Membership switch: the fork's AccountService.SetMembershipEnable is,
//     in v3, the per-inbound enable carried by (a) the client's entry in
//     the inbound's settings JSON, (b) its ClientTraffic row for that
//     inbound and (c) the global ClientRecord.Enable (recomputed as "any
//     membership on"). ClientService.BulkSetEnable flips that same switch
//     fanned out over every inbound a client serves on; group code flips it
//     PER INBOUND (setMembershipEnable below) so freeze/cutoff snapshots
//     restore exactly, and flags an xray restart so the running core drops
//     or re-admits the user (the fork did the same via SetToNeedRestart).
//
// COMPOSITION RULE — how a non-super user's inbound access is decided:
//
//	EffectiveInboundAccess(user) = direct grants ∪ group inbounds
//
// implemented inside ResellerService.EffectiveInboundIds (§7 seam). Direct
// wins: an inbound reachable both ways uses the direct path (scoped full
// view; creations don't draw on the pool; not recorded as group clients).
//
// ACCOUNTING RULE — the pool is a CAP, not a second wallet: a group
// client's bytes are charged exactly once, to its creator's own ledger, by
// the ordinary §7 path. Group code never moves a balance counter. Pool
// usage is DERIVED, never stored.

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

var (
	ErrGroupForbidden   = errors.New("only a super admin may manage groups | فقط مدیر اصلی می‌تواند گروه‌ها را مدیریت کند")
	ErrGroupNotFound    = errors.New("group not found")
	ErrGroupFrozen      = errors.New("this group is frozen; no new accounts can be created under it | این گروه فریز شده است؛ ساخت حساب جدید در آن ممکن نیست")
	ErrGroupPoolFull    = errors.New("the group pool is exhausted | ظرفیت گروه تکمیل شده است")
	ErrGroupNotAssigned = errors.New("this group is not assigned to that user")
	// ErrGroupSoleMembership refuses a group deletion that would strip a
	// client of EVERY inbound: under the group-assignment model a client's
	// attachments are the union of its groups, so deleting its only group
	// silently detaches it everywhere (2026-12-07 incident: the auto group
	// holding alltest's 19 inbounds was deleted from the UI and the client
	// lost everything at once).
	ErrGroupSoleMembership = errors.New("this group is the only group of one or more clients; deleting it would strip them of all inbounds — assign them another group first | این گروه تنها گروه یک یا چند مشتری است؛ حذف آن همه ایندباندهایشان را می‌گیرد — اول به آن‌ها گروه دیگری بدهید")
)

// GroupService owns the group tables and every rule above.
type GroupService struct{}

func requireGroupSuper(caller *model.User) error {
	if caller == nil || !caller.IsSuperAdmin {
		return ErrGroupForbidden
	}
	return nil
}

func emailKey(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

// --- views ----------------------------------------------------------------------

// GroupInboundView is one membership row. Remark is filled ONLY for a super
// admin caller (the management view); the service never sets it otherwise.
type GroupInboundView struct {
	InboundId int    `json:"inboundId"`
	Alias     string `json:"alias"`
	Remark    string `json:"remark,omitempty"`
	Sort      int    `json:"sort"`
}

// GroupAssignmentView is one assignment row enriched with the assignee's
// username, for the services page's Admins tab.
type GroupAssignmentView struct {
	model.GroupAssignment
	Username string `json:"username"`
}

// GroupView is a group with its membership, assignees and pool standing.
type GroupView struct {
	Group           model.Group           `json:"group"`
	Inbounds        []GroupInboundView    `json:"inbounds"`
	AssignedUserIds []int                 `json:"assignedUserIds"`
	Assignments     []GroupAssignmentView `json:"assignments"`
	PoolClients     int                   `json:"poolClients"`
	PoolUsageBytes  int64                 `json:"poolUsageBytes"`
	// UserCount is the Rebecca user_count: distinct clients attached to
	// the group, pool provenance and group-model membership combined.
	UserCount int `json:"userCount"`
	// Broken mirrors Rebecca's flag: a group with no member inbounds is
	// broken (it hands out nothing).
	Broken bool `json:"broken"`
}

// BlackBoxInbound is the ONLY inbound representation a non-super user may
// receive for an inbound they reach solely through a group. The field set
// is the guarantee: there is nowhere in this struct for a remark, protocol,
// port, address or settings blob to leak through.
type BlackBoxInbound struct {
	GroupId   int    `json:"groupId"`
	GroupName string `json:"groupName"`
	InboundId int    `json:"inboundId"`
	Alias     string `json:"alias"`
}

// DisplayAlias is what an assignee sees for one group inbound: the stored
// alias, or a neutral fallback naming only the id. NEVER the real remark.
func DisplayAlias(alias string, inboundId int) string {
	if strings.TrimSpace(alias) != "" {
		return alias
	}
	return fmt.Sprintf("Inbound #%d", inboundId)
}

// --- CRUD (super admin only) ----------------------------------------------------

func (s *GroupService) CreateGroup(caller *model.User, name, note string, volumeCapBytes int64, maxClients int, usageCoefficient float64) (*model.Group, error) {
	if err := requireGroupSuper(caller); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("group name is required")
	}
	if volumeCapBytes < 0 || maxClients < 0 {
		return nil, errors.New("group caps cannot be negative")
	}
	coef, err := validateUsageCoefficient(usageCoefficient)
	if err != nil {
		return nil, err
	}
	g := &model.Group{Name: name, Note: note, VolumeCapBytes: volumeCapBytes, MaxClients: maxClients, UsageCoefficient: coef}
	if err := database.GetDB().Create(g).Error; err != nil {
		return nil, err
	}
	return g, nil
}

// UpdateGroup edits a group's levers. Frozen is NOT edited here — it moves
// only through Freeze/Unfreeze, which also switch the clients.
func (s *GroupService) UpdateGroup(caller *model.User, id int, name, note string, volumeCapBytes int64, maxClients int, usageCoefficient float64) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("group name is required")
	}
	if volumeCapBytes < 0 || maxClients < 0 {
		return errors.New("group caps cannot be negative")
	}
	coef, err := validateUsageCoefficient(usageCoefficient)
	if err != nil {
		return err
	}
	res := database.GetDB().Model(&model.Group{}).Where("id = ?", id).
		Updates(map[string]any{
			"name": name, "note": note,
			"volume_cap_bytes": volumeCapBytes, "max_clients": maxClients,
			"usage_coefficient": coef,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrGroupNotFound
	}
	return nil
}

// DeleteGroup removes a group and its membership/assignment/pool rows. It
// deletes NO clients: accounts created under the group keep working under
// their creator's ordinary ownership; only the pool bookkeeping goes.
// Group-model clients lose the group from their memberships and their
// materialized inbounds are re-expanded from the groups they still have.
func (s *GroupService) DeleteGroup(caller *model.User, id int, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	db := database.GetDB()
	var memberIds []int
	if err := db.Model(&model.ClientGroupMembership{}).
		Where("group_id = ?", id).Pluck("client_id", &memberIds).Error; err != nil {
		return err
	}
	// Sole-membership guard: a member whose ONLY group this is would be
	// re-expanded onto zero inbounds by the deletion below — every
	// attachment gone in one click, with nothing in the UI saying so.
	// Refuse; the admin must give the client another group first (or
	// remove the client). Members with other groups are unaffected.
	for _, cid := range memberIds {
		var n int64
		if err := db.Model(&model.ClientGroupMembership{}).
			Where("client_id = ?", cid).Count(&n).Error; err != nil {
			return err
		}
		if n <= 1 {
			return ErrGroupSoleMembership
		}
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ?", id).Delete(&model.Group{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrGroupNotFound
		}
		for _, m := range []any{&model.GroupInbound{}, &model.GroupAssignment{}, &model.GroupClient{}, &model.GroupFreezeState{}, &model.ClientGroupMembership{}, &model.GroupLimitState{}, &model.GroupUsageBaseline{}, &model.GroupUsageBucket{}} {
			if err := tx.Where("group_id = ?", id).Delete(m).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if len(memberIds) > 0 {
		cs := &ClientService{}
		for _, cid := range memberIds {
			gids, gerr := cs.GetGroupIdsForRecord(cid)
			if gerr != nil {
				logger.Warning("group delete: loading remaining groups of client ", cid, " failed: ", gerr)
				continue
			}
			if _, err := cs.SetClientGroups(firstInboundSvc(inboundSvc), cid, gids); err != nil {
				logger.Warning("group delete: re-expanding client ", cid, " after losing group ", id, " failed: ", err)
			}
		}
	}
	return nil
}

// DeleteGroupWithTransfer deletes a group after moving its member
// clients to a target group (Rebecca's handleServiceDelete pattern).
// Memberships are added to the target FIRST, so the sole-membership
// guard in DeleteGroup is satisfied by construction; pool bookkeeping
// (GroupClient rows) follows the clients to the target. The target must
// exist and differ from the source. Assignments (admin grants) are NOT
// moved — they are the super admin's to re-grant.
func (s *GroupService) DeleteGroupWithTransfer(caller *model.User, id int, targetId int, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	if targetId <= 0 || targetId == id {
		return errors.New("a different target group is required for transfer-delete")
	}
	db := database.GetDB()
	target := &model.Group{}
	if err := db.Where("id = ?", targetId).First(target).Error; err != nil {
		return ErrGroupNotFound
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		// 1) Memberships: every member client of the source joins the
		// target (existing members keep their single row).
		var memberIds []int
		if err := tx.Model(&model.ClientGroupMembership{}).
			Where("group_id = ?", id).Pluck("client_id", &memberIds).Error; err != nil {
			return err
		}
		for _, cid := range memberIds {
			var n int64
			if err := tx.Model(&model.ClientGroupMembership{}).
				Where("client_id = ? AND group_id = ?", cid, targetId).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				if err := tx.Create(&model.ClientGroupMembership{ClientId: cid, GroupId: targetId}).Error; err != nil {
					return err
				}
			}
		}
		// 2) Pool bookkeeping follows the clients: re-point the source's
		// GroupClient rows at the target, dropping rows the target
		// already has for that email (email is unique across the table).
		var poolRows []model.GroupClient
		if err := tx.Where("group_id = ?", id).Find(&poolRows).Error; err != nil {
			return err
		}
		for _, row := range poolRows {
			var existing model.GroupClient
			err := tx.Where("email = ?", row.Email).First(&existing).Error
			if err == nil && existing.GroupId == targetId {
				if err := tx.Where("id = ?", row.Id).Delete(&model.GroupClient{}).Error; err != nil {
					return err
				}
				continue
			}
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err := tx.Model(&model.GroupClient{}).Where("id = ?", row.Id).
				Update("group_id", targetId).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	// The guard now passes for every former member (each holds the
	// target too); DeleteGroup re-expands them onto their remaining
	// groups, which materializes the target's inbounds.
	return s.DeleteGroup(caller, id, inboundSvc...)
}

// GetGroup loads one group row.
func (s *GroupService) GetGroup(id int) (*model.Group, error) {
	g := &model.Group{}
	err := database.GetDB().Model(&model.Group{}).Where("id = ?", id).First(g).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrGroupNotFound
	}
	if err != nil {
		return nil, err
	}
	return g, nil
}

func (s *GroupService) view(g *model.Group) (*GroupView, error) {
	db := database.GetDB()
	var memberships []model.GroupInbound
	if err := db.Model(&model.GroupInbound{}).Where("group_id = ?", g.Id).
		Order("sort asc").Order("inbound_id asc").Find(&memberships).Error; err != nil {
		return nil, err
	}
	remarks := map[int]string{}
	if len(memberships) > 0 {
		ids := make([]int, 0, len(memberships))
		for _, m := range memberships {
			ids = append(ids, m.InboundId)
		}
		var rows []model.Inbound
		if err := db.Model(&model.Inbound{}).Select("id", "remark").
			Where("id IN (?)", ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			remarks[r.Id] = r.Remark
		}
	}
	v := &GroupView{Group: *g, Inbounds: []GroupInboundView{}, AssignedUserIds: []int{}, Assignments: []GroupAssignmentView{}}
	for _, m := range memberships {
		v.Inbounds = append(v.Inbounds, GroupInboundView{
			InboundId: m.InboundId, Alias: m.Alias, Remark: remarks[m.InboundId], Sort: m.Sort,
		})
	}
	v.Broken = len(memberships) == 0
	var assignments []model.GroupAssignment
	if err := db.Model(&model.GroupAssignment{}).Where("group_id = ?", g.Id).
		Order("user_id asc").Find(&assignments).Error; err != nil {
		return nil, err
	}
	for _, a := range assignments {
		v.AssignedUserIds = append(v.AssignedUserIds, a.UserId)
		av := GroupAssignmentView{GroupAssignment: a}
		if u, err := loadGroupUser(a.UserId); err == nil {
			av.Username = u.Username
		}
		v.Assignments = append(v.Assignments, av)
	}
	usage, count, err := s.PoolUsage(g.Id)
	if err != nil {
		return nil, err
	}
	v.PoolUsageBytes, v.PoolClients = usage, count
	userCount, err := s.GroupUserCount(g.Id)
	if err != nil {
		return nil, err
	}
	v.UserCount = userCount
	return v, nil
}

// GroupUserCount counts the distinct clients attached to a group: pool
// provenance rows plus group-model members whose record still exists.
func (s *GroupService) GroupUserCount(groupId int) (int, error) {
	db := database.GetDB()
	set := map[string]bool{}
	var poolEmails []string
	if err := db.Model(&model.GroupClient{}).Where("group_id = ?", groupId).
		Pluck("email", &poolEmails).Error; err != nil {
		return 0, err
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
		return 0, err
	}
	for _, e := range memberEmails {
		set[emailKey(e)] = true
	}
	return len(set), nil
}

// ListGroups is the super admin's management list, real remarks and pool
// standing included. Super-only like every other group read of real data.
func (s *GroupService) ListGroups(caller *model.User) ([]GroupView, error) {
	if err := requireGroupSuper(caller); err != nil {
		return nil, err
	}
	var groups []model.Group
	if err := database.GetDB().Model(&model.Group{}).Order("id asc").Find(&groups).Error; err != nil {
		return nil, err
	}
	out := make([]GroupView, 0, len(groups))
	for i := range groups {
		v, err := s.view(&groups[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, nil
}

// GroupDetail is one group's super-admin view.
func (s *GroupService) GroupDetail(caller *model.User, id int) (*GroupView, error) {
	if err := requireGroupSuper(caller); err != nil {
		return nil, err
	}
	g, err := s.GetGroup(id)
	if err != nil {
		return nil, err
	}
	return s.view(g)
}

// --- membership & assignments (super admin only) --------------------------------

// GroupInboundInput is one membership entry as posted: an inbound, the
// alias its assignees will see, and its position in the group. A nil Sort
// means "use my position in the posted list" — the services page always
// posts the full ordered list, so position IS the order.
type GroupInboundInput struct {
	InboundId int    `json:"inboundId" form:"inboundId"`
	Alias     string `json:"alias" form:"alias"`
	Sort      *int   `json:"sort" form:"sort"`
}

// SetGroupInbounds replaces a group's membership set wholesale. Removing an
// inbound keeps its existing §8 pool clients working (their GroupClient
// rows stay, and the accounts are untouched); it only ends NEW creations
// through the group, because resolution below reads this table. Group-model
// clients (ClientGroupMembership rows) DO follow the new set: their
// materialized inbounds are reconciled to the union of their groups —
// unless the group is Frozen or its pool cutoff is active, whose restore
// paths own those clients' state and re-expand on the way back.
func (s *GroupService) SetGroupInbounds(caller *model.User, groupId int, inputs []GroupInboundInput, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	g, err := s.GetGroup(groupId)
	if err != nil {
		return err
	}
	seen := map[int]bool{}
	rows := make([]model.GroupInbound, 0, len(inputs))
	for i, in := range inputs {
		if in.InboundId <= 0 || seen[in.InboundId] {
			continue
		}
		seen[in.InboundId] = true
		var n int64
		if err := database.GetDB().Model(&model.Inbound{}).
			Where("id = ?", in.InboundId).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("inbound %d not found", in.InboundId)
		}
		sortPos := i
		if in.Sort != nil {
			sortPos = *in.Sort
		}
		rows = append(rows, model.GroupInbound{
			GroupId: groupId, InboundId: in.InboundId, Alias: strings.TrimSpace(in.Alias), Sort: sortPos,
		})
	}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("group_id = ?", groupId).Delete(&model.GroupInbound{}).Error; err != nil {
			return err
		}
		if len(rows) > 0 {
			return tx.Create(&rows).Error
		}
		return nil
	}); err != nil {
		return err
	}
	if !g.Frozen && !g.CutoffActive {
		if _, err := s.ReexpandGroupMembers(firstInboundSvc(inboundSvc), groupId); err != nil {
			logger.Warning("group set-inbounds: re-expanding members of group ", groupId, " failed: ", err)
		}
	}
	return nil
}

// Assign hands a group to a user. The user must exist and must not be a
// super admin (a super admin already sees everything).
func (s *GroupService) Assign(caller *model.User, groupId, userId int) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	if _, err := s.GetGroup(groupId); err != nil {
		return err
	}
	target, err := loadGroupUser(userId)
	if err != nil {
		return err
	}
	if target.IsSuperAdmin {
		return errors.New("a super admin needs no group assignment")
	}
	return database.GetDB().FirstOrCreate(&model.GroupAssignment{},
		model.GroupAssignment{GroupId: groupId, UserId: userId}).Error
}

// Unassign takes a group away from a user. Their existing group clients are
// untouched; only future creation rights go.
func (s *GroupService) Unassign(caller *model.User, groupId, userId int) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	res := database.GetDB().Where("group_id = ? AND user_id = ?", groupId, userId).
		Delete(&model.GroupAssignment{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrGroupNotAssigned
	}
	return nil
}

func loadGroupUser(userId int) (*model.User, error) {
	u := &model.User{}
	err := database.GetDB().Model(model.User{}).Where("id = ?", userId).First(u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("user not found")
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}

// Transfer reassigns a group from user A to user B atomically: one UPDATE
// of the assignment row inside a transaction (B must be an existing
// non-super admin/reseller). GroupClient rows, usage and subscription
// links are deliberately untouched — links derive from the clients' own
// credentials, which a transfer never changes; B gains only future
// creation rights. The transfer is written to the reseller history
// (group_transfer) with the group and both user ids.
func (s *GroupService) Transfer(caller *model.User, groupId, fromUserId, toUserId int) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	if fromUserId == toUserId {
		return errors.New("cannot transfer a group to its current assignee")
	}
	if _, err := s.GetGroup(groupId); err != nil {
		return err
	}
	target, err := loadGroupUser(toUserId)
	if err != nil {
		return err
	}
	if target.IsSuperAdmin {
		return errors.New("a super admin needs no group assignment")
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		var existing int64
		if err := tx.Model(&model.GroupAssignment{}).
			Where("group_id = ? AND user_id = ?", groupId, toUserId).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			res := tx.Where("group_id = ? AND user_id = ?", groupId, fromUserId).
				Delete(&model.GroupAssignment{})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrGroupNotAssigned
			}
			return nil
		}
		res := tx.Model(&model.GroupAssignment{}).
			Where("group_id = ? AND user_id = ?", groupId, fromUserId).
			Update("user_id", toUserId)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrGroupNotAssigned
		}
		return nil
	})
	if err != nil {
		return err
	}
	var rs ResellerService
	rs.RecordTx(toUserId, caller.Id, "group_transfer", 0, map[string]any{
		"groupId": groupId, "fromUserId": fromUserId, "toUserId": toUserId,
	})
	return nil
}

// --- access resolution ------------------------------------------------------------

// GroupInboundIdsForUser lists the inbounds a user reaches through groups.
func (s *GroupService) GroupInboundIdsForUser(userId int) ([]int, error) {
	var ids []int
	err := database.GetDB().Table("group_inbounds").
		Joins("JOIN group_assignments ON group_assignments.group_id = group_inbounds.group_id").
		Where("group_assignments.user_id = ?", userId).
		Pluck("group_inbounds.inbound_id", &ids).Error
	if err != nil {
		return nil, err
	}
	sort.Ints(ids)
	return ids, nil
}

// DirectInboundIds is the pre-group half of the composition rule.
func (s *GroupService) DirectInboundIds(user *model.User) ([]int, error) {
	if user == nil {
		return nil, nil
	}
	if user.IsSuperAdmin {
		var ids []int
		err := database.GetDB().Model(&model.Inbound{}).Pluck("id", &ids).Error
		return ids, err
	}
	var rs ResellerService
	grants, err := rs.GrantedInboundIds(user.Id)
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(grants))
	for id := range grants {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids, nil
}

// EffectiveInboundAccess is the composition rule: direct grants ∪ group
// inbounds. Super admins reach every inbound.
func (s *GroupService) EffectiveInboundAccess(user *model.User) ([]int, error) {
	direct, err := s.DirectInboundIds(user)
	if err != nil {
		return nil, err
	}
	if user == nil || user.IsSuperAdmin {
		return direct, nil
	}
	viaGroup, err := s.GroupInboundIdsForUser(user.Id)
	if err != nil {
		return nil, err
	}
	set := make(map[int]bool, len(direct)+len(viaGroup))
	out := make([]int, 0, len(direct)+len(viaGroup))
	for _, id := range append(direct, viaGroup...) {
		if !set[id] {
			set[id] = true
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out, nil
}

// GroupOnlyInboundIds is the black-box set: inbounds the user reaches via
// a group and NOT directly. These are the inbounds every read path must
// sanitize for this caller. This is the companion to
// ResellerService.EffectiveInboundIds the §8 spec calls for.
func (s *GroupService) GroupOnlyInboundIds(user *model.User) (map[int]bool, error) {
	out := map[int]bool{}
	if user == nil || user.IsSuperAdmin {
		return out, nil
	}
	direct, err := s.DirectInboundIds(user)
	if err != nil {
		return nil, err
	}
	directSet := make(map[int]bool, len(direct))
	for _, id := range direct {
		directSet[id] = true
	}
	viaGroup, err := s.GroupInboundIdsForUser(user.Id)
	if err != nil {
		return nil, err
	}
	for _, id := range viaGroup {
		if !directSet[id] {
			out[id] = true
		}
	}
	return out, nil
}

// CanAccessInboundEffective is direct-or-group access for one inbound.
func (s *GroupService) CanAccessInboundEffective(user *model.User, inboundId int) (bool, error) {
	if user == nil {
		return false, nil
	}
	if user.IsSuperAdmin {
		return true, nil
	}
	var rs ResellerService
	grants, err := rs.GrantedInboundIds(user.Id)
	if err != nil {
		return false, err
	}
	if grants[inboundId] {
		return true, nil
	}
	var n int64
	err = database.GetDB().Table("group_inbounds").
		Joins("JOIN group_assignments ON group_assignments.group_id = group_inbounds.group_id").
		Where("group_inbounds.inbound_id = ? AND group_assignments.user_id = ?", inboundId, user.Id).
		Count(&n).Error
	return n > 0, err
}

// PickerFor is the black-box picker list for the current user: every group
// inbound assigned to them, as aliases only. Directly granted inbounds are
// NOT listed here — they already have their full scoped representation in
// the ordinary inbound list (direct wins).
func (s *GroupService) PickerFor(user *model.User) ([]BlackBoxInbound, error) {
	out := []BlackBoxInbound{}
	if user == nil || user.IsSuperAdmin {
		return out, nil
	}
	type row struct {
		GroupId   int
		GroupName string
		InboundId int
		Alias     string
	}
	var rows []row
	err := database.GetDB().Table("group_inbounds").
		Select("group_inbounds.group_id AS group_id, groups.name AS group_name, group_inbounds.inbound_id AS inbound_id, group_inbounds.alias AS alias").
		Joins("JOIN groups ON groups.id = group_inbounds.group_id").
		Joins("JOIN group_assignments ON group_assignments.group_id = group_inbounds.group_id").
		Where("group_assignments.user_id = ?", user.Id).
		Order("group_inbounds.group_id asc, group_inbounds.inbound_id asc").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	direct, err := s.DirectInboundIds(user)
	if err != nil {
		return nil, err
	}
	directSet := make(map[int]bool, len(direct))
	for _, id := range direct {
		directSet[id] = true
	}
	for _, r := range rows {
		if directSet[r.InboundId] {
			continue // direct path wins; see the composition rule
		}
		out = append(out, BlackBoxInbound{
			GroupId: r.GroupId, GroupName: r.GroupName,
			InboundId: r.InboundId, Alias: DisplayAlias(r.Alias, r.InboundId),
		})
	}
	return out, nil
}

// SanitizeInboundForGroupOnly rewrites ONE inbound into the most a
// group-only caller may see of it, in place: no remark, protocol, port,
// tag, stream/sniffing settings or node, counters zeroed, and settings /
// client stats narrowed to the caller's OWN group clients on it (their
// credentials are theirs; the inbound's configuration is not). Used by the
// inbound list for group-only inbounds. The stored row is never touched —
// callers pass the per-request copy the list query produced.
func (s *GroupService) SanitizeInboundForGroupOnly(inbound *model.Inbound, user *model.User) {
	if inbound == nil || user == nil {
		return
	}
	own := map[string]bool{}
	var emails []string
	if err := database.GetDB().Model(&model.GroupClient{}).
		Where("user_id = ?", user.Id).Pluck("email", &emails).Error; err == nil {
		for _, e := range emails {
			own[emailKey(e)] = true
		}
	}
	if user.IsReseller {
		var rs ResellerService
		if owned, err := rs.OwnedEmails(user.Id); err == nil {
			for k := range owned {
				own[k] = true
			}
		}
	}
	keptStats := make([]xray.ClientTraffic, 0, len(inbound.ClientStats))
	for _, stat := range inbound.ClientStats {
		if own[emailKey(stat.Email)] {
			keptStats = append(keptStats, stat)
		}
	}
	inbound.ClientStats = keptStats
	// Settings: keep ONLY the clients array, narrowed to the caller's own
	// clients. Every other key is the protocol's own configuration — the
	// black box itself.
	newSettings := `{"clients":[]}`
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(inbound.Settings), &root); err == nil {
		if rawClients, ok := root["clients"]; ok {
			var clients []map[string]any
			if err := json.Unmarshal(rawClients, &clients); err == nil {
				kept := make([]map[string]any, 0, len(clients))
				for _, c := range clients {
					if e, _ := c["email"].(string); own[emailKey(e)] {
						kept = append(kept, c)
					}
				}
				if b, err := json.Marshal(map[string]any{"clients": kept}); err == nil {
					newSettings = string(b)
				}
			}
		}
	}
	inbound.Settings = newSettings
	inbound.Remark = ""
	inbound.Protocol = ""
	inbound.Port = 0
	inbound.Tag = ""
	inbound.StreamSettings = ""
	inbound.Sniffing = ""
	inbound.NodeID = nil
	inbound.ShareAddr = ""
	inbound.ShareAddrStrategy = ""
	inbound.OriginNodeGuid = ""
	inbound.FallbackParent = nil
	inbound.Up, inbound.Down, inbound.Total = 0, 0, 0
	inbound.Listen = ""
}

// --- pool accounting --------------------------------------------------------------

// liveGroupClients returns the group's GroupClient rows whose account still
// exists (ClientRecord or traffic row): the pool's live set. A row left
// behind by a delete that bypassed the settlement stops counting here
// instead of holding pool capacity forever.
func (s *GroupService) liveGroupClients(groupId int) ([]model.GroupClient, error) {
	var rows []model.GroupClient
	if err := database.GetDB().Model(&model.GroupClient{}).
		Where("group_id = ?", groupId).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return rows, nil
	}
	db := database.GetDB()
	live := make(map[string]bool, len(rows))
	var recordEmails []string
	if err := db.Model(&model.ClientRecord{}).Pluck("email", &recordEmails).Error; err != nil {
		return nil, err
	}
	for _, e := range recordEmails {
		live[emailKey(e)] = true
	}
	var rs ResellerService
	snap, err := rs.UsageSnapshot(emailsOfGroupRows(rows))
	if err != nil {
		return nil, err
	}
	for k := range snap {
		live[k] = true
	}
	out := make([]model.GroupClient, 0, len(rows))
	for _, r := range rows {
		if live[emailKey(r.Email)] {
			out = append(out, r)
		}
	}
	return out, nil
}

func emailsOfGroupRows(rows []model.GroupClient) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Email)
	}
	return out
}

// PoolUsage derives a group's pool standing: live client count and the sum
// of those clients' lifetime usage (UsageSnapshot = cumulative Up+Down,
// the figure the existing accounting attributes to each client's owner),
// scaled by the group's usage coefficient (Rebecca parity: with the
// default coefficient of 1 the figure is exactly the raw sum). Derived on
// every read, never stored, so it cannot drift from the ledger it caps.
func (s *GroupService) PoolUsage(groupId int) (usageBytes int64, count int, err error) {
	raw, count, err := s.PoolUsageRaw(groupId)
	if err != nil {
		return 0, 0, err
	}
	g, err := s.GetGroup(groupId)
	if err != nil {
		return 0, 0, err
	}
	return scaleByCoefficient(raw, groupCoefficientOf(g)), count, nil
}

// PoolUsageRaw is PoolUsage without the coefficient: the raw byte sum the
// usage recorder diffs against its per-client baselines.
func (s *GroupService) PoolUsageRaw(groupId int) (usageBytes int64, count int, err error) {
	rows, err := s.liveGroupClients(groupId)
	if err != nil {
		return 0, 0, err
	}
	if len(rows) == 0 {
		return 0, 0, nil
	}
	var rs ResellerService
	snap, err := rs.UsageSnapshot(emailsOfGroupRows(rows))
	if err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		usageBytes += snap[emailKey(r.Email)]
	}
	return usageBytes, len(rows), nil
}

// groupForCreate resolves the group a creation draws on, or nil when the
// creation is NOT a group creation: super admin, no assignment covering
// the inbound, or the inbound is ALSO directly granted (direct wins — no
// pool draw, no GroupClient row).
func (s *GroupService) groupForCreate(user *model.User, inboundId int) (*model.Group, *model.GroupInbound, error) {
	if user == nil || user.IsSuperAdmin || inboundId <= 0 {
		return nil, nil, nil
	}
	var rs ResellerService
	grants, err := rs.GrantedInboundIds(user.Id)
	if err != nil {
		return nil, nil, err
	}
	if grants[inboundId] {
		return nil, nil, nil
	}
	var membership model.GroupInbound
	err = database.GetDB().Table("group_inbounds").
		Joins("JOIN group_assignments ON group_assignments.group_id = group_inbounds.group_id").
		Where("group_inbounds.inbound_id = ? AND group_assignments.user_id = ?", inboundId, user.Id).
		Order("group_inbounds.group_id asc").First(&membership).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	g, err := s.GetGroup(membership.GroupId)
	if err != nil {
		return nil, nil, err
	}
	return g, &membership, nil
}

// CheckGroupCreate is the creation gate for the group path, called from
// ResellerService.PrepareClientCreateFor — the one funnel every client
// creation prices through, AFTER template forcing so the pool is charged
// the total the account will actually hold. It returns the group the
// creation draws on (nil = not a group creation). A refusal is bilingual
// (EN+FA), names the group, and moves/writes nothing.
func (s *GroupService) CheckGroupCreate(user *model.User, inboundId int, newTotal int64) (*model.Group, error) {
	g, _, err := s.groupForCreate(user, inboundId)
	if err != nil || g == nil {
		return g, err
	}
	if g.Frozen {
		return nil, fmt.Errorf("%w: %q", ErrGroupFrozen, g.Name)
	}
	usage, count, err := s.PoolUsage(g.Id)
	if err != nil {
		return nil, err
	}
	if g.MaxClients > 0 && count >= g.MaxClients {
		return nil, fmt.Errorf("%w: group %q already has the maximum of %d accounts | گروه «%s» به سقف %d حساب رسیده است",
			ErrGroupPoolFull, g.Name, g.MaxClients, g.Name, g.MaxClients)
	}
	if g.VolumeCapBytes > 0 && newTotal > 0 && usage+newTotal > g.VolumeCapBytes {
		return nil, fmt.Errorf("%w: group %q has %s of %s left, this account needs %s | گروه «%s» فقط %s از %s ظرفیت دارد و این حساب %s می‌خواهد",
			ErrGroupPoolFull, g.Name,
			common.FormatTraffic(groupMax64(g.VolumeCapBytes-usage, 0)), common.FormatTraffic(g.VolumeCapBytes),
			common.FormatTraffic(newTotal),
			g.Name,
			common.FormatTraffic(groupMax64(g.VolumeCapBytes-usage, 0)), common.FormatTraffic(g.VolumeCapBytes),
			common.FormatTraffic(newTotal))
	}
	// Per-assignee users limit (Rebecca parity): the creator's own live
	// clients under this group may not exceed their assignment's limit.
	if assignment, err := s.AssignmentFor(g.Id, user.Id); err == nil && assignment != nil && assignment.UsersLimit > 0 {
		mine, err := s.liveGroupClientsForUser(g.Id, user.Id)
		if err != nil {
			return nil, err
		}
		if len(mine) >= assignment.UsersLimit {
			return nil, fmt.Errorf("%w: you already hold the maximum of %d accounts in group %q | شما در گروه «%s» به سقف %d حساب خود رسیده‌اید",
				ErrGroupPoolFull, assignment.UsersLimit, g.Name, g.Name, assignment.UsersLimit)
		}
	}
	return g, nil
}

// AssignmentFor loads one (group, user) assignment row, or nil.
func (s *GroupService) AssignmentFor(groupId, userId int) (*model.GroupAssignment, error) {
	row := &model.GroupAssignment{}
	err := database.GetDB().Model(&model.GroupAssignment{}).
		Where("group_id = ? AND user_id = ?", groupId, userId).First(row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// liveGroupClientsForUser is liveGroupClients narrowed to one creator.
func (s *GroupService) liveGroupClientsForUser(groupId, userId int) ([]model.GroupClient, error) {
	rows, err := s.liveGroupClients(groupId)
	if err != nil {
		return nil, err
	}
	out := make([]model.GroupClient, 0, len(rows))
	for _, r := range rows {
		if r.UserId == userId {
			out = append(out, r)
		}
	}
	return out, nil
}

func groupMax64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// RecordGroupClient writes the pool bookkeeping row for a creation that
// CheckGroupCreate approved. Called at reservation time (with the reseller
// charge, where there is one), and removed again by RollbackGroupClient
// when the client write fails — the same reserve/rollback symmetry
// ResellerClient uses.
func (s *GroupService) RecordGroupClient(groupId int, userId int, email string) error {
	if groupId <= 0 || email == "" {
		return nil
	}
	return database.GetDB().FirstOrCreate(&model.GroupClient{},
		model.GroupClient{GroupId: groupId, Email: email, UserId: userId}).Error
}

// RollbackGroupClient undoes RecordGroupClient for a creation that failed.
func (s *GroupService) RollbackGroupClient(groupId int, email string) error {
	if groupId <= 0 || email == "" {
		return nil
	}
	return database.GetDB().Where("group_id = ? AND email = ?", groupId, email).
		Delete(&model.GroupClient{}).Error
}

// ForgetGroupClient drops an account's pool row once the account itself is
// gone (served nowhere). Called from the delete settlement
// (ResellerService.RefundDeleted), which every client delete path funnels
// through after the delete.
func (s *GroupService) ForgetGroupClient(email string) error {
	return database.GetDB().Where("email = ?", email).Delete(&model.GroupClient{}).Error
}

// GroupClientOf returns the pool row for an account, or nil.
func (s *GroupService) GroupClientOf(email string) (*model.GroupClient, error) {
	row := &model.GroupClient{}
	err := database.GetDB().Model(&model.GroupClient{}).Where("email = ?", email).First(row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// --- the v3 membership switch ------------------------------------------------------

// renderedEnable reads one client's current enable flag as rendered on one
// inbound: the settings entry for that inbound (the per-inbound half of the
// membership switch).
func renderedEnable(settings string, email string) (bool, bool) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(settings), &root); err != nil {
		return false, false
	}
	rawClients, ok := root["clients"]
	if !ok {
		return false, false
	}
	var clients []map[string]any
	if err := json.Unmarshal(rawClients, &clients); err != nil {
		return false, false
	}
	for _, entry := range clients {
		if e, _ := entry["email"].(string); emailKey(e) == emailKey(email) {
			on, _ := entry["enable"].(bool)
			return on, true
		}
	}
	return false, false
}

// servingInboundIds lists the inbounds a client is attached to
// (client_inbounds), falling back to its traffic rows for legacy clients
// never normalised into the mapping table.
func servingInboundIds(email string) ([]int, error) {
	cs := &ClientService{}
	ids, err := cs.GetInboundIdsForEmail(database.GetDB(), email)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		sort.Ints(ids)
		return ids, nil
	}
	var tids []int
	err = database.GetDB().Model(&xray.ClientTraffic{}).
		Where("LOWER(email) = LOWER(?)", email).Pluck("inbound_id", &tids).Error
	if err != nil {
		return nil, err
	}
	sort.Ints(tids)
	return tids, nil
}

// setMembershipEnable is the v3 mapping of the fork's
// AccountService.SetMembershipEnable: it flips ONE client's membership on
// ONE inbound — the settings entry, the per-inbound traffic row, and the
// global ClientRecord.Enable recomputed as "on somewhere". The running
// core follows on the next restart, which the freeze/cutoff callers flag
// via XrayService.SetToNeedRestart (fork parity).
func (s *GroupService) setMembershipEnable(email string, inboundId int, enable bool) (bool, error) {
	db := database.GetDB()
	inbound := &model.Inbound{}
	if err := db.Model(&model.Inbound{}).Select("id", "settings").
		Where("id = ?", inboundId).First(inbound).Error; err != nil {
		return false, err
	}
	changed := false
	var root map[string]any
	if err := json.Unmarshal([]byte(inbound.Settings), &root); err == nil {
		if clients, ok := root["clients"].([]any); ok {
			for i, raw := range clients {
				entry, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				if e, _ := entry["email"].(string); emailKey(e) == emailKey(email) {
					if on, _ := entry["enable"].(bool); on != enable {
						entry["enable"] = enable
						clients[i] = entry
						changed = true
					}
				}
			}
			if changed {
				root["clients"] = clients
				if b, err := json.Marshal(root); err == nil {
					if err := db.Model(&model.Inbound{}).Where("id = ?", inboundId).
						Update("settings", string(b)).Error; err != nil {
						return changed, err
					}
				}
			}
		}
	}
	// Per-inbound traffic row carries the same membership flag.
	var ct xray.ClientTraffic
	if err := db.Where("inbound_id = ? AND LOWER(email) = LOWER(?)", inboundId, email).First(&ct).Error; err == nil {
		if ct.Enable != enable {
			if err := db.Model(&xray.ClientTraffic{}).Where("id = ?", ct.Id).
				Update("enable", enable).Error; err != nil {
				return changed, err
			}
			changed = true
		}
	}
	// Global record: on if enabling; off only when no membership remains on.
	if enable {
		if err := db.Model(&model.ClientRecord{}).Where("LOWER(email) = LOWER(?)", email).
			Update("enable", true).Error; err != nil {
			return changed, err
		}
	} else {
		ids, err := servingInboundIds(email)
		if err != nil {
			return changed, err
		}
		anyOn := false
		for _, id := range ids {
			if id == inboundId {
				continue
			}
			other := &model.Inbound{}
			if err := db.Model(&model.Inbound{}).Select("id", "settings").
				Where("id = ?", id).First(other).Error; err != nil {
				continue
			}
			if on, found := renderedEnable(other.Settings, email); found && on {
				anyOn = true
				break
			}
		}
		if !anyOn {
			if err := db.Model(&model.ClientRecord{}).Where("LOWER(email) = LOWER(?)", email).
				Update("enable", false).Error; err != nil {
				return changed, err
			}
		}
	}
	return changed, nil
}

// --- freeze / unfreeze --------------------------------------------------------------

// Freeze snapshots every group client's per-inbound enable state and then
// disables them all through the membership switch, so the running core
// drops them. Already disabled clients are snapshotted as disabled, so
// Unfreeze restores them to disabled. Freezing an already frozen group is
// a no-op: re-snapshotting would record the frozen (all-off) state as the
// state to restore.
//
// Runtime path: when the caller supplies an InboundService (controller /
// job), disabling goes through ClientService.BulkSetEnable — the §7 cutoff
// pattern — which actively removes the users from the running core (the
// need-restart flag alone has no consumer in v3). Without one (unit
// tests), the DB membership switch above is flipped directly.
func (s *GroupService) Freeze(caller *model.User, groupId int, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	g, err := s.GetGroup(groupId)
	if err != nil {
		return err
	}
	if g.Frozen {
		return nil
	}
	db := database.GetDB()
	var rows []model.GroupClient
	if err := db.Model(&model.GroupClient{}).Where("group_id = ?", groupId).Find(&rows).Error; err != nil {
		return err
	}
	// Phase 1: snapshot ONLY (no flips yet — BulkSetEnable in phase 2
	// rewrites the very settings entries the snapshot reads).
	type pending struct {
		email     string
		inboundId int
	}
	var flips []pending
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
			state := &model.GroupFreezeState{
				GroupId: groupId, Email: row.Email, InboundId: inboundId, PrevEnable: prev,
			}
			if err := db.Where("group_id = ? AND email = ? AND inbound_id = ?", groupId, row.Email, inboundId).
				FirstOrCreate(state).Error; err != nil {
				return err
			}
			if prev {
				flips = append(flips, pending{email: row.Email, inboundId: inboundId})
				liveEmails[row.Email] = true
			}
		}
	}
	// Phase 2: disable.
	changed := false
	if svc := firstInboundSvc(inboundSvc); svc != nil {
		cs := &ClientService{}
		for email := range liveEmails {
			if _, _, err := cs.BulkSetEnable(svc, []string{email}, false); err != nil {
				logger.Warning("group freeze: disabling ", email, " failed: ", err)
				continue
			}
			changed = true
		}
	} else {
		for _, f := range flips {
			flipped, err := s.setMembershipEnable(f.email, f.inboundId, false)
			if err != nil {
				logger.Warning("group freeze: disabling ", f.email, " on inbound ", f.inboundId, " failed: ", err)
				continue
			}
			changed = changed || flipped
		}
	}
	if err := db.Model(&model.Group{}).Where("id = ?", groupId).
		Update("frozen", true).Error; err != nil {
		return err
	}
	if changed {
		var xrayService XrayService
		xrayService.SetToNeedRestart()
	}
	return nil
}

func firstInboundSvc(svcs []*InboundService) *InboundService {
	for _, s := range svcs {
		if s != nil {
			return s
		}
	}
	return nil
}

// Unfreeze restores EXACTLY the snapshot Freeze took — a client that was
// already disabled stays disabled — then clears the snapshot. The restore
// is per-inbound in the DB (BulkSetEnable's global flip could not express
// a mixed snapshot); when the caller supplies an InboundService, the core
// is then restarted so its rebuilt config matches the restored DB exactly
// (the fork's restart-flag pattern, applied directly because v3 has no
// consumer for the flag).
func (s *GroupService) Unfreeze(caller *model.User, groupId int, inboundSvc ...*InboundService) error {
	if err := requireGroupSuper(caller); err != nil {
		return err
	}
	g, err := s.GetGroup(groupId)
	if err != nil {
		return err
	}
	if !g.Frozen {
		return nil
	}
	db := database.GetDB()
	var states []model.GroupFreezeState
	if err := db.Model(&model.GroupFreezeState{}).Where("group_id = ?", groupId).
		Find(&states).Error; err != nil {
		return err
	}
	changed := false
	for _, st := range states {
		if !st.PrevEnable {
			continue // was off before the freeze; the freeze never switched it
		}
		flipped, err := s.setMembershipEnable(st.Email, st.InboundId, true)
		if err != nil {
			logger.Warning("group unfreeze: restoring ", st.Email, " on inbound ", st.InboundId, " failed: ", err)
			continue
		}
		changed = changed || flipped
	}
	if err := db.Where("group_id = ?", groupId).Delete(&model.GroupFreezeState{}).Error; err != nil {
		return err
	}
	if err := db.Model(&model.Group{}).Where("id = ?", groupId).
		Update("frozen", false).Error; err != nil {
		return err
	}
	if changed {
		var xrayService XrayService
		xrayService.SetToNeedRestart()
		if firstInboundSvc(inboundSvc) != nil {
			if err := xrayService.RestartXray(false); err != nil {
				logger.Warning("group unfreeze: core restart failed: ", err)
			}
		}
	}
	// Group-model members follow the group's CURRENT contents again: the
	// set may have been edited while frozen (SetGroupInbounds skips
	// reconciliation for frozen groups).
	if _, err := s.ReexpandGroupMembers(firstInboundSvc(inboundSvc), groupId); err != nil {
		logger.Warning("group unfreeze: re-expanding members of group ", groupId, " failed: ", err)
	}
	return nil
}

// --- pool cutoff ----------------------------------------------------------------------

// EvaluateGroupCutoffs is the pool half of the cutoff worker, driven from
// the reseller cutoff job's tick: a group whose accounted pool usage
// reached its VolumeCapBytes has its live clients disabled through the
// membership switch, and exactly those clients are restored when the pool
// drops back under the cap (cap raised, or clients deleted). Frozen groups
// are skipped — Freeze owns their clients' state and its snapshot must not
// be mixed with the cutoff's. inboundSvc is the same seam
// ResellerService.EvaluateCutoffs takes: with it, disables/restores go
// through BulkSetEnable (runtime-effective); without it, the DB
// membership switch alone (unit tests).
func (s *GroupService) EvaluateGroupCutoffs(inboundSvc *InboundService) error {
	db := database.GetDB()
	var groups []model.Group
	if err := db.Model(&model.Group{}).Order("id asc").Find(&groups).Error; err != nil {
		return err
	}
	changed := false
	for _, g := range groups {
		if g.Frozen {
			continue
		}
		var err error
		if g.CutoffActive {
			if g.VolumeCapBytes == 0 {
				err = s.restoreGroupCutoff(&g, inboundSvc)
				changed = changed || err == nil
			} else {
				var usage int64
				usage, _, err = s.PoolUsage(g.Id)
				if err == nil && usage < g.VolumeCapBytes {
					err = s.restoreGroupCutoff(&g, inboundSvc)
					changed = changed || err == nil
				}
			}
		} else if g.VolumeCapBytes > 0 {
			var usage int64
			usage, _, err = s.PoolUsage(g.Id)
			if err == nil && usage >= g.VolumeCapBytes {
				err = s.applyGroupCutoff(&g, inboundSvc)
				changed = changed || err == nil
			}
		}
		if err != nil {
			logger.Warning("group pool cutoff: evaluating group ", g.Id, " failed: ", err)
		}
	}
	if changed {
		var xrayService XrayService
		xrayService.SetToNeedRestart()
	}
	return nil
}

// applyGroupCutoff disables every LIVE group client (enabled on at least
// one serving inbound) and records exactly that set on the group row. With
// a real InboundService the disable goes through BulkSetEnable (runtime
// removal, the §7 cutoff pattern); without one, the DB membership switch.
func (s *GroupService) applyGroupCutoff(g *model.Group, inboundSvc *InboundService) error {
	db := database.GetDB()
	rows, err := s.liveGroupClients(g.Id)
	if err != nil {
		return err
	}
	disabled := []string{}
	for _, row := range rows {
		ids, err := servingInboundIds(row.Email)
		if err != nil {
			continue
		}
		live := false
		for _, id := range ids {
			inbound := &model.Inbound{}
			if err := db.Model(&model.Inbound{}).Select("id", "settings").
				Where("id = ?", id).First(inbound).Error; err != nil {
				continue
			}
			if on, found := renderedEnable(inbound.Settings, row.Email); found && on {
				live = true
				break
			}
		}
		if !live {
			continue
		}
		ok := true
		if inboundSvc != nil {
			cs := &ClientService{}
			if _, _, err := cs.BulkSetEnable(inboundSvc, []string{row.Email}, false); err != nil {
				ok = false
			}
		} else {
			for _, id := range ids {
				if _, err := s.setMembershipEnable(row.Email, id, false); err != nil {
					ok = false
					break
				}
			}
		}
		if ok {
			disabled = append(disabled, row.Email)
		}
	}
	recorded, err := json.Marshal(disabled)
	if err != nil {
		return err
	}
	return db.Model(&model.Group{}).Where("id = ?", g.Id).
		Updates(map[string]any{"cutoff_active": true, "cutoff_clients": string(recorded)}).Error
}

// restoreGroupCutoff re-enables exactly the set applyGroupCutoff recorded.
func (s *GroupService) restoreGroupCutoff(g *model.Group, inboundSvc *InboundService) error {
	db := database.GetDB()
	var recorded []string
	if g.CutoffClients != "" {
		if err := json.Unmarshal([]byte(g.CutoffClients), &recorded); err != nil {
			recorded = nil
		}
	}
	for _, email := range recorded {
		if inboundSvc != nil {
			cs := &ClientService{}
			if _, _, err := cs.BulkSetEnable(inboundSvc, []string{email}, true); err != nil {
				logger.Warning("group pool cutoff: restoring ", email, " failed: ", err)
			}
			continue
		}
		ids, err := servingInboundIds(email)
		if err != nil {
			continue
		}
		for _, id := range ids {
			if _, err := s.setMembershipEnable(email, id, true); err != nil {
				logger.Warning("group pool cutoff: restoring ", email, " on inbound ", id, " failed: ", err)
			}
		}
	}
	if err := db.Model(&model.Group{}).Where("id = ?", g.Id).
		Updates(map[string]any{"cutoff_active": false, "cutoff_clients": ""}).Error; err != nil {
		return err
	}
	// Group-model members follow the group's current contents again (the
	// set may have been edited while the cutoff was active).
	if _, err := s.ReexpandGroupMembers(inboundSvc, g.Id); err != nil {
		logger.Warning("group pool cutoff: re-expanding members of group ", g.Id, " failed: ", err)
	}
	return nil
}
