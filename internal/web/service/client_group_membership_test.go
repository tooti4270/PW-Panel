package service

import (
	"errors"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// Group-assignment model tests (Ali's product rule, 2026-12-06): clients
// are assigned inbound GROUPS, never inbounds directly; client_inbounds is
// the materialized expansion and must always equal the union of the
// client's groups.

func groupTestSuper() *model.User { return &model.User{Id: 1, IsSuperAdmin: true} }

func mkGroupWithInbounds(t *testing.T, gs *GroupService, name string, inboundIds ...int) *model.Group {
	t.Helper()
	g, err := gs.CreateGroup(groupTestSuper(), name, "", 0, 0, 0)
	if err != nil {
		t.Fatalf("CreateGroup(%s): %v", name, err)
	}
	inputs := make([]GroupInboundInput, 0, len(inboundIds))
	for _, id := range inboundIds {
		inputs = append(inputs, GroupInboundInput{InboundId: id})
	}
	if err := gs.SetGroupInbounds(groupTestSuper(), g.Id, inputs); err != nil {
		t.Fatalf("SetGroupInbounds(%s): %v", name, err)
	}
	return g
}

func attachedSet(t *testing.T, s *ClientService, clientId int) []int {
	t.Helper()
	ids, err := s.GetInboundIdsForRecord(clientId)
	if err != nil {
		t.Fatalf("GetInboundIdsForRecord: %v", err)
	}
	return ids
}

func TestExpandGroupIdsUnion(t *testing.T) {
	setupBulkDB(t)
	s := &ClientService{}
	gs := &GroupService{}
	ib1 := mkInbound(t, 24001, model.VLESS, `{"clients":[]}`)
	ib2 := mkInbound(t, 24002, model.VLESS, `{"clients":[]}`)
	ib3 := mkInbound(t, 24003, model.VLESS, `{"clients":[]}`)
	g1 := mkGroupWithInbounds(t, gs, "g1", ib1.Id, ib2.Id)
	g2 := mkGroupWithInbounds(t, gs, "g2", ib2.Id, ib3.Id)

	got, err := s.ExpandGroupIds([]int{g1.Id, g2.Id, g1.Id})
	if err != nil {
		t.Fatalf("ExpandGroupIds: %v", err)
	}
	want := []int{ib1.Id, ib2.Id, ib3.Id}
	if len(got) != len(want) {
		t.Fatalf("union = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("union = %v, want %v", got, want)
		}
	}
	if empty, err := s.ExpandGroupIds(nil); err != nil || len(empty) != 0 {
		t.Fatalf("ExpandGroupIds(nil) = %v, %v; want empty, nil", empty, err)
	}
}

func TestCreateWithGroupIdsRecordsMemberships(t *testing.T) {
	setupBulkDB(t)
	s := &ClientService{}
	gs := &GroupService{}
	inboundSvc := &InboundService{}
	ib1 := mkInbound(t, 24011, model.VLESS, `{"clients":[]}`)
	ib2 := mkInbound(t, 24012, model.VLESS, `{"clients":[]}`)
	ib3 := mkInbound(t, 24013, model.VLESS, `{"clients":[]}`)
	g := mkGroupWithInbounds(t, gs, "pair", ib1.Id, ib2.Id)

	if _, err := s.Create(inboundSvc, &ClientCreatePayload{
		Client:   model.Client{Email: "grp@x", ID: "dddddddd-1111-2222-3333-777777777777", SubID: "sub-grp", Enable: true},
		GroupIds: []int{g.Id},
	}); err != nil {
		t.Fatalf("Create with groupIds: %v", err)
	}
	rec := lookupClientRecord(t, "grp@x")
	if got := attachedSet(t, s, rec.Id); len(got) != 2 || got[0] != ib1.Id || got[1] != ib2.Id {
		t.Fatalf("attachments = %v, want [%d %d] (ib3 must not be attached)", got, ib1.Id, ib2.Id)
	}
	gids, err := s.GetGroupIdsForRecord(rec.Id)
	if err != nil {
		t.Fatalf("GetGroupIdsForRecord: %v", err)
	}
	if len(gids) != 1 || gids[0] != g.Id {
		t.Fatalf("memberships = %v, want [%d]", gids, g.Id)
	}
	_ = ib3
}

func TestSetClientGroupsReconcilesAttachments(t *testing.T) {
	setupBulkDB(t)
	s := &ClientService{}
	gs := &GroupService{}
	inboundSvc := &InboundService{}
	ib1 := mkInbound(t, 24021, model.VLESS, `{"clients":[]}`)
	ib2 := mkInbound(t, 24022, model.VLESS, `{"clients":[]}`)
	ib3 := mkInbound(t, 24023, model.VLESS, `{"clients":[]}`)
	ga := mkGroupWithInbounds(t, gs, "ga", ib1.Id, ib2.Id)
	gb := mkGroupWithInbounds(t, gs, "gb", ib2.Id, ib3.Id)

	if _, err := s.Create(inboundSvc, &ClientCreatePayload{
		Client:   model.Client{Email: "move@x", ID: "eeeeeeee-1111-2222-3333-888888888888", SubID: "sub-move", Enable: true},
		GroupIds: []int{ga.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rec := lookupClientRecord(t, "move@x")

	if _, err := s.SetClientGroups(inboundSvc, rec.Id, []int{gb.Id}); err != nil {
		t.Fatalf("SetClientGroups to gb: %v", err)
	}
	if got := attachedSet(t, s, rec.Id); len(got) != 2 || got[0] != ib2.Id || got[1] != ib3.Id {
		t.Fatalf("after move attachments = %v, want [%d %d]", got, ib2.Id, ib3.Id)
	}
	if gids, _ := s.GetGroupIdsForRecord(rec.Id); len(gids) != 1 || gids[0] != gb.Id {
		t.Fatalf("memberships = %v, want [%d]", gids, gb.Id)
	}

	if _, err := s.SetClientGroups(inboundSvc, rec.Id, nil); err != nil {
		t.Fatalf("SetClientGroups to none: %v", err)
	}
	if got := attachedSet(t, s, rec.Id); len(got) != 0 {
		t.Fatalf("after clearing attachments = %v, want none", got)
	}
	if gids, _ := s.GetGroupIdsForRecord(rec.Id); len(gids) != 0 {
		t.Fatalf("memberships = %v, want none", gids)
	}

	if _, err := s.SetClientGroups(inboundSvc, rec.Id, []int{99999}); err == nil {
		t.Fatal("SetClientGroups with a missing group must error")
	}
}

func TestLegacyCreateDerivesExactSetMembership(t *testing.T) {
	setupBulkDB(t)
	s := &ClientService{}
	inboundSvc := &InboundService{}
	ib1 := mkInbound(t, 24031, model.VLESS, `{"clients":[]}`)
	ib2 := mkInbound(t, 24032, model.VLESS, `{"clients":[]}`)

	for _, email := range []string{"leg1@x", "leg2@x"} {
		if _, err := s.Create(inboundSvc, &ClientCreatePayload{
			Client:     model.Client{Email: email, ID: "ffffffff-1111-2222-3333-999999999999", SubID: "sub-" + email, Enable: true},
			InboundIds: []int{ib1.Id, ib2.Id},
		}); err != nil {
			t.Fatalf("legacy Create(%s): %v", email, err)
		}
	}
	// Both clients share one derived group holding exactly their set.
	var groupCount int64
	if err := database.GetDB().Model(&model.Group{}).Count(&groupCount).Error; err != nil {
		t.Fatalf("count groups: %v", err)
	}
	if groupCount != 1 {
		t.Fatalf("groups = %d, want exactly 1 shared derived group", groupCount)
	}
	for _, email := range []string{"leg1@x", "leg2@x"} {
		rec := lookupClientRecord(t, email)
		gids, err := s.GetGroupIdsForRecord(rec.Id)
		if err != nil || len(gids) != 1 {
			t.Fatalf("%s memberships = %v, %v; want exactly one", email, gids, err)
		}
		expansion, err := s.ExpandGroupIds(gids)
		if err != nil {
			t.Fatalf("ExpandGroupIds: %v", err)
		}
		if len(expansion) != 2 || expansion[0] != ib1.Id || expansion[1] != ib2.Id {
			t.Fatalf("%s group expansion = %v, want [%d %d]", email, expansion, ib1.Id, ib2.Id)
		}
	}
}

func TestGroupContentChangeReexpandsMembers(t *testing.T) {
	setupBulkDB(t)
	s := &ClientService{}
	gs := &GroupService{}
	inboundSvc := &InboundService{}
	ib1 := mkInbound(t, 24041, model.VLESS, `{"clients":[]}`)
	ib2 := mkInbound(t, 24042, model.VLESS, `{"clients":[]}`)
	g := mkGroupWithInbounds(t, gs, "live", ib1.Id)

	if _, err := s.Create(inboundSvc, &ClientCreatePayload{
		Client:   model.Client{Email: "follow@x", ID: "aaaaaaaa-1111-2222-3333-444444444444", SubID: "sub-follow", Enable: true},
		GroupIds: []int{g.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rec := lookupClientRecord(t, "follow@x")
	if got := attachedSet(t, s, rec.Id); len(got) != 1 || got[0] != ib1.Id {
		t.Fatalf("attachments = %v, want [%d]", got, ib1.Id)
	}

	// Move the inbound between groups' contents: swap ib1 for ib2.
	if err := gs.SetGroupInbounds(groupTestSuper(), g.Id, []GroupInboundInput{{InboundId: ib2.Id}}, inboundSvc); err != nil {
		t.Fatalf("SetGroupInbounds swap: %v", err)
	}
	if got := attachedSet(t, s, rec.Id); len(got) != 1 || got[0] != ib2.Id {
		t.Fatalf("after content change attachments = %v, want [%d]", got, ib2.Id)
	}
}

// Regression for the 2026-12-07 incident: deleting the auto group that was
// alltest's ONLY group detached the client from all 19 inbounds at once
// (DeleteGroup re-expands members onto their remaining groups — none).
// DeleteGroup must refuse when a member would be left with no group, and
// must still work when every member keeps another group.
func TestDeleteGroupRefusesSoleMembership(t *testing.T) {
	setupBulkDB(t)
	s := &ClientService{}
	gs := &GroupService{}
	inboundSvc := &InboundService{}
	ib1 := mkInbound(t, 24031, model.VLESS, `{"clients":[]}`)
	ib2 := mkInbound(t, 24032, model.VLESS, `{"clients":[]}`)
	g1 := mkGroupWithInbounds(t, gs, "sole", ib1.Id)
	g2 := mkGroupWithInbounds(t, gs, "spare", ib2.Id)

	if _, err := s.Create(inboundSvc, &ClientCreatePayload{
		Client:   model.Client{Email: "sole@x", ID: "ffffffff-1111-2222-3333-999999999999", SubID: "sub-sole", Enable: true},
		GroupIds: []int{g1.Id},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rec := lookupClientRecord(t, "sole@x")

	if err := gs.DeleteGroup(groupTestSuper(), g1.Id, inboundSvc); !errors.Is(err, ErrGroupSoleMembership) {
		t.Fatalf("DeleteGroup(sole group) err = %v, want ErrGroupSoleMembership", err)
	}
	if _, err := gs.GetGroup(g1.Id); err != nil {
		t.Fatalf("group must survive a refused delete: %v", err)
	}
	if got := attachedSet(t, s, rec.Id); len(got) != 1 || got[0] != ib1.Id {
		t.Fatalf("attachments after refused delete = %v, want [%d]", got, ib1.Id)
	}
	if gids, _ := s.GetGroupIdsForRecord(rec.Id); len(gids) != 1 || gids[0] != g1.Id {
		t.Fatalf("memberships after refused delete = %v, want [%d]", gids, g1.Id)
	}

	if _, err := s.SetClientGroups(inboundSvc, rec.Id, []int{g1.Id, g2.Id}); err != nil {
		t.Fatalf("SetClientGroups both: %v", err)
	}
	if err := gs.DeleteGroup(groupTestSuper(), g1.Id, inboundSvc); err != nil {
		t.Fatalf("DeleteGroup with spare group: %v", err)
	}
	if got := attachedSet(t, s, rec.Id); len(got) != 1 || got[0] != ib2.Id {
		t.Fatalf("attachments after delete = %v, want [%d]", got, ib2.Id)
	}
	if gids, _ := s.GetGroupIdsForRecord(rec.Id); len(gids) != 1 || gids[0] != g2.Id {
		t.Fatalf("memberships after delete = %v, want [%d]", gids, g2.Id)
	}
}
