package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"

	"gorm.io/gorm"
)

// Group-assignment model (Ali's product rule, 2026-12-06): a client is
// never assigned inbounds directly — inbounds live in inbound Groups and
// the client is assigned GROUPS. client_inbounds is the materialized
// expansion of the client's ClientGroupMembership rows; every read path
// (subscription generation, auth gates, traffic attribution, online
// state) keeps reading that table, and this file is the only writer that
// keeps it in sync with the memberships. Whenever memberships or a
// group's contents change, SetClientGroups reconciles the expansion via
// the ordinary Attach/Detach machinery, so node sync, traffic rows and
// per-inbound settings behave exactly as a manual attach/detach would.

// ExpandGroupIds returns the union of the given groups' inbounds,
// restricted to inbounds that still exist (a group can outlive an
// inbound that was deleted out from under it). The union is ordered by
// group membership order (Rebecca hybrid): an inbound's key is the
// smallest Sort it holds in any of the given groups, ties broken by
// inbound id — so a single-group client's expansion follows the group's
// own order exactly.
func (s *ClientService) ExpandGroupIds(groupIds []int) ([]int, error) {
	groupIds = uniqueInts(groupIds)
	if len(groupIds) == 0 {
		return []int{}, nil
	}
	type row struct {
		InboundId int
		MinSort   int
	}
	var rows []row
	err := database.GetDB().Table("group_inbounds").
		Select("group_inbounds.inbound_id AS inbound_id, MIN(group_inbounds.sort) AS min_sort").
		Joins("JOIN inbounds ON inbounds.id = group_inbounds.inbound_id").
		Where("group_inbounds.group_id IN ?", groupIds).
		Group("group_inbounds.inbound_id").
		Order("min_sort ASC").
		Order("group_inbounds.inbound_id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.InboundId)
	}
	return ids, nil
}

// GetGroupIdsForRecord returns the client's assigned group ids, ascending.
func (s *ClientService) GetGroupIdsForRecord(clientId int) ([]int, error) {
	var ids []int
	err := database.GetDB().Table("client_group_memberships").
		Where("client_id = ?", clientId).
		Order("group_id ASC").
		Pluck("group_id", &ids).Error
	if err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []int{}
	}
	return ids, nil
}

// GetGroupIdsForEmail is GetGroupIdsForRecord keyed by the client's email.
func (s *ClientService) GetGroupIdsForEmail(email string) ([]int, error) {
	rec, err := s.GetRecordByEmail(nil, email)
	if err != nil {
		return nil, err
	}
	return s.GetGroupIdsForRecord(rec.Id)
}

// GroupIdsForRecords batch-loads memberships for the clients list:
// client id → assigned group ids (absent key = no groups).
func (s *ClientService) GroupIdsForRecords(clientIds []int) (map[int][]int, error) {
	out := make(map[int][]int, len(clientIds))
	if len(clientIds) == 0 {
		return out, nil
	}
	for _, batch := range chunkInts(clientIds, sqlInChunk) {
		var rows []model.ClientGroupMembership
		if err := database.GetDB().Where("client_id IN ?", batch).
			Order("group_id ASC").Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.ClientId] = append(out[r.ClientId], r.GroupId)
		}
	}
	return out, nil
}

// writeMemberships replaces a client's membership rows wholesale.
func writeMemberships(tx *gorm.DB, clientId int, groupIds []int) error {
	if tx == nil {
		tx = database.GetDB()
	}
	if err := tx.Where("client_id = ?", clientId).Delete(&model.ClientGroupMembership{}).Error; err != nil {
		return err
	}
	groupIds = uniqueInts(groupIds)
	if len(groupIds) == 0 {
		return nil
	}
	rows := make([]model.ClientGroupMembership, 0, len(groupIds))
	for _, gid := range groupIds {
		rows = append(rows, model.ClientGroupMembership{ClientId: clientId, GroupId: gid})
	}
	return tx.Create(&rows).Error
}

// SetClientGroups makes groupIds the client's assigned groups and
// reconciles its inbound attachments to the groups' union: new inbounds
// are attached and dropped inbounds detached through the ordinary
// machinery, so the materialized client_inbounds set always equals the
// expansion afterwards. Returns needRestart like Attach/Detach.
func (s *ClientService) SetClientGroups(inboundSvc *InboundService, clientId int, groupIds []int) (bool, error) {
	groupIds = uniqueInts(groupIds)
	if len(groupIds) > 0 {
		var count int64
		if err := database.GetDB().Model(&model.Group{}).
			Where("id IN ?", groupIds).Count(&count).Error; err != nil {
			return false, err
		}
		if int(count) != len(groupIds) {
			return false, ErrGroupNotFound
		}
	}
	target, err := s.ExpandGroupIds(groupIds)
	if err != nil {
		return false, err
	}
	if err := writeMemberships(nil, clientId, groupIds); err != nil {
		return false, err
	}
	current, err := s.GetInboundIdsForRecord(clientId)
	if err != nil {
		return false, err
	}
	targetSet := make(map[int]bool, len(target))
	for _, id := range target {
		targetSet[id] = true
	}
	currentSet := make(map[int]bool, len(current))
	for _, id := range current {
		currentSet[id] = true
	}
	var adds, dels []int
	for _, id := range target {
		if !currentSet[id] {
			adds = append(adds, id)
		}
	}
	for _, id := range current {
		if !targetSet[id] {
			dels = append(dels, id)
		}
	}
	needRestart := false
	if len(dels) > 0 {
		nr, err := s.Detach(inboundSvc, clientId, dels)
		if err != nil {
			return needRestart, err
		}
		needRestart = needRestart || nr
	}
	if len(adds) > 0 {
		nr, err := s.Attach(inboundSvc, clientId, adds)
		if err != nil {
			return needRestart, err
		}
		needRestart = needRestart || nr
	}
	return needRestart, nil
}

// SetClientGroupsByEmail is SetClientGroups keyed by email.
func (s *ClientService) SetClientGroupsByEmail(inboundSvc *InboundService, email string, groupIds []int) (bool, error) {
	rec, err := s.GetRecordByEmail(nil, email)
	if err != nil {
		return false, err
	}
	return s.SetClientGroups(inboundSvc, rec.Id, groupIds)
}

// AddClientGroupsByEmail unions groupIds into the client's memberships
// and reconciles (the group form of Attach).
func (s *ClientService) AddClientGroupsByEmail(inboundSvc *InboundService, email string, groupIds []int) (bool, error) {
	rec, err := s.GetRecordByEmail(nil, email)
	if err != nil {
		return false, err
	}
	current, err := s.GetGroupIdsForRecord(rec.Id)
	if err != nil {
		return false, err
	}
	return s.SetClientGroups(inboundSvc, rec.Id, append(current, groupIds...))
}

// RemoveClientGroupsByEmail drops groupIds from the client's memberships
// and reconciles (the group form of Detach).
func (s *ClientService) RemoveClientGroupsByEmail(inboundSvc *InboundService, email string, groupIds []int) (bool, error) {
	rec, err := s.GetRecordByEmail(nil, email)
	if err != nil {
		return false, err
	}
	current, err := s.GetGroupIdsForRecord(rec.Id)
	if err != nil {
		return false, err
	}
	drop := make(map[int]bool, len(groupIds))
	for _, gid := range groupIds {
		drop[gid] = true
	}
	kept := make([]int, 0, len(current))
	for _, gid := range current {
		if !drop[gid] {
			kept = append(kept, gid)
		}
	}
	return s.SetClientGroups(inboundSvc, rec.Id, kept)
}

// BulkAddClientGroups adds groups to many clients at once (the group form
// of BulkAttach), reporting per-email outcomes in the same shape.
func (s *ClientService) BulkAddClientGroups(inboundSvc *InboundService, emails []string, groupIds []int) (*BulkAttachResult, bool, error) {
	result := &BulkAttachResult{}
	needRestart := false
	for _, email := range emails {
		if email == "" {
			continue
		}
		before, err := s.GetGroupIdsForEmail(email)
		if err != nil {
			logAttachError(result, "%s: %v", email, err)
			continue
		}
		nr, err := s.AddClientGroupsByEmail(inboundSvc, email, groupIds)
		if err != nil {
			logAttachError(result, "%s: %v", email, err)
			continue
		}
		needRestart = needRestart || nr
		after, _ := s.GetGroupIdsForEmail(email)
		if len(after) == len(before) {
			result.Skipped = append(result.Skipped, email)
		} else {
			result.Attached = append(result.Attached, email)
		}
	}
	return result, needRestart, nil
}

// BulkRemoveClientGroups removes groups from many clients at once (the
// group form of BulkDetach).
func (s *ClientService) BulkRemoveClientGroups(inboundSvc *InboundService, emails []string, groupIds []int) (*BulkDetachResult, bool, error) {
	result := &BulkDetachResult{}
	needRestart := false
	for _, email := range emails {
		if email == "" {
			continue
		}
		before, err := s.GetGroupIdsForEmail(email)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", email, err))
			continue
		}
		nr, err := s.RemoveClientGroupsByEmail(inboundSvc, email, groupIds)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", email, err))
			continue
		}
		needRestart = needRestart || nr
		after, _ := s.GetGroupIdsForEmail(email)
		if len(after) == len(before) {
			result.Skipped = append(result.Skipped, email)
		} else {
			result.Detached = append(result.Detached, email)
		}
	}
	return result, needRestart, nil
}

// inboundSetKeyOf is the service-local twin of the database package's
// set key: sorted ids joined by commas.
func inboundSetKeyOf(ids []int) string {
	sorted := append([]int(nil), ids...)
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, id := range sorted {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

func sameIdSet(a, b []int) bool {
	return inboundSetKeyOf(a) == inboundSetKeyOf(b)
}

// findOrCreateExactSetGroup returns the id of a group holding EXACTLY the
// given inbound set, creating an auto-named one when none exists. It is
// how pre-group-model clients (and legacy create paths that still name
// inbounds) are explained by the group model without moving an inch of
// their access.
func (s *ClientService) findOrCreateExactSetGroup(ids []int) (int, error) {
	db := database.GetDB()
	var groupInbounds []model.GroupInbound
	if err := db.Order("group_id ASC, inbound_id ASC").Find(&groupInbounds).Error; err != nil {
		return 0, err
	}
	setByGroup := make(map[int][]int)
	for _, gi := range groupInbounds {
		setByGroup[gi.GroupId] = append(setByGroup[gi.GroupId], gi.InboundId)
	}
	want := inboundSetKeyOf(ids)
	for gid, gids := range setByGroup {
		if inboundSetKeyOf(gids) == want {
			return gid, nil
		}
	}
	var gid int
	err := db.Transaction(func(tx *gorm.DB) error {
		sum := sha256.Sum256([]byte(want))
		g := &model.Group{Name: fmt.Sprintf("auto-%d-%s", len(ids), hex.EncodeToString(sum[:])[:8])}
		if err := tx.Create(g).Error; err != nil {
			return err
		}
		rows := make([]model.GroupInbound, 0, len(ids))
		for _, ibId := range ids {
			rows = append(rows, model.GroupInbound{GroupId: g.Id, InboundId: ibId})
		}
		if err := tx.Create(&rows).Error; err != nil {
			return err
		}
		gid = g.Id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return gid, nil
}

// DeriveMembershipsForRecord (re)writes the client's memberships so they
// explain its CURRENT inbound set exactly: the single exact-set group.
// Attachments are not touched — derivation only explains what is already
// true, which is why the startup migration and legacy create paths can
// use it without changing anyone's access.
func (s *ClientService) DeriveMembershipsForRecord(clientId int) error {
	ids, err := s.GetInboundIdsForRecord(clientId)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return writeMemberships(nil, clientId, nil)
	}
	gid, err := s.findOrCreateExactSetGroup(ids)
	if err != nil {
		return err
	}
	return writeMemberships(nil, clientId, []int{gid})
}

// finalizeCreateMemberships records the group assignment for a client
// Create just committed: the caller's explicit groups when given
// (reconciled, so a re-added identity also converges to them), else the
// §8 group the create was priced under when it covers the created set
// exactly, else an exact-set derivation over the client's full set.
func (s *ClientService) finalizeCreateMemberships(inboundSvc *InboundService, clientId int, payload *ClientCreatePayload) error {
	if len(payload.GroupIds) > 0 {
		_, err := s.SetClientGroups(inboundSvc, clientId, payload.GroupIds)
		return err
	}
	if payload.PreferredGroupId > 0 {
		expansion, err := s.ExpandGroupIds([]int{payload.PreferredGroupId})
		if err != nil {
			return err
		}
		current, err := s.GetInboundIdsForRecord(clientId)
		if err != nil {
			return err
		}
		if sameIdSet(expansion, current) {
			return writeMemberships(nil, clientId, []int{payload.PreferredGroupId})
		}
	}
	return s.DeriveMembershipsForRecord(clientId)
}

// ValidateGroupsForUser checks that every group exists and, for a
// non-super caller, is assigned to them. A nil user (internal callers)
// skips the assignment half, mirroring PrepareClientCreateFor.
func (s *GroupService) ValidateGroupsForUser(user *model.User, groupIds []int) error {
	groupIds = uniqueInts(groupIds)
	if len(groupIds) == 0 {
		return nil
	}
	var count int64
	if err := database.GetDB().Model(&model.Group{}).
		Where("id IN ?", groupIds).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(groupIds) {
		return ErrGroupNotFound
	}
	if user == nil || user.IsSuperAdmin {
		return nil
	}
	var assigned []int
	if err := database.GetDB().Model(&model.GroupAssignment{}).
		Where("user_id = ?", user.Id).Pluck("group_id", &assigned).Error; err != nil {
		return err
	}
	allowed := make(map[int]bool, len(assigned))
	for _, gid := range assigned {
		allowed[gid] = true
	}
	for _, gid := range groupIds {
		if !allowed[gid] {
			return ErrGroupNotAssigned
		}
	}
	return nil
}

// ExpandGroupsForUser validates the caller's groups and returns their
// inbound union — the create form's groupIds become a create's inbounds
// through here, so grant checks downstream see ordinary inbound ids.
func (s *GroupService) ExpandGroupsForUser(user *model.User, groupIds []int) ([]int, error) {
	if err := s.ValidateGroupsForUser(user, groupIds); err != nil {
		return nil, err
	}
	return (&ClientService{}).ExpandGroupIds(groupIds)
}

// ReexpandGroupMembers reconciles every member client's attachments with
// its groups' current union after a group's contents changed (an inbound
// moved in or out): members gain the new inbounds and lose the removed
// ones, so their subscriptions follow the group.
func (s *GroupService) ReexpandGroupMembers(inboundSvc *InboundService, groupId int) (bool, error) {
	var mems []model.ClientGroupMembership
	if err := database.GetDB().Where("group_id = ?", groupId).Find(&mems).Error; err != nil {
		return false, err
	}
	cs := &ClientService{}
	needRestart := false
	for _, m := range mems {
		gids, err := cs.GetGroupIdsForRecord(m.ClientId)
		if err != nil {
			return needRestart, err
		}
		nr, err := cs.SetClientGroups(inboundSvc, m.ClientId, gids)
		if err != nil {
			return needRestart, err
		}
		needRestart = needRestart || nr
	}
	return needRestart, nil
}
