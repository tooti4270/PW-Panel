package service

// Rebecca-hybrid group extensions: usage coefficients, the stored
// counters + recorder, reset-usage, per-assignee limits (used/created
// modes, deleted-users accounting, users-limit gate), ordered
// membership, the broken flag, and the per-group client list/actions.

import (
	"errors"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// bumpTraffic grows one client's cumulative traffic row by delta bytes.
func bumpTraffic(t *testing.T, email string, delta int64) {
	t.Helper()
	db := database.GetDB()
	var ct xray.ClientTraffic
	if err := db.Where("email = ?", email).First(&ct).Error; err != nil {
		t.Fatalf("load traffic for %s: %v", email, err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("id = ?", ct.Id).
		Update("up", ct.Up+delta).Error; err != nil {
		t.Fatalf("bump traffic: %v", err)
	}
}

func assignmentOf(t *testing.T, gs *GroupService, groupId, userId int) *model.GroupAssignment {
	t.Helper()
	a, err := gs.AssignmentFor(groupId, userId)
	if err != nil || a == nil {
		t.Fatalf("AssignmentFor(%d, %d) = %v, %v", groupId, userId, a, err)
	}
	return a
}

func groupRow(t *testing.T, gs *GroupService, groupId int) *model.Group {
	t.Helper()
	g, err := gs.GetGroup(groupId)
	if err != nil {
		t.Fatalf("GetGroup: %v", err)
	}
	return g
}

// --- coefficients -----------------------------------------------------------------

func TestGroupCoefficientScalesPoolUsage(t *testing.T) {
	f := seedGroupFixture(t)
	if _, err := f.createViaFunnel(t, f.reseller, "coef-one@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("create: %v", err)
	}
	seedLiveClient(t, f.inbound, "coef-one@x", true, 3*groupGB)

	raw, count, err := f.gs.PoolUsageRaw(f.group.Id)
	if err != nil || raw != 3*groupGB || count != 1 {
		t.Fatalf("raw pool = %d/%d, %v; want %d/1", raw, count, err, 3*groupGB)
	}
	// Default coefficient 1: scaled == raw.
	if usage, _, err := f.gs.PoolUsage(f.group.Id); err != nil || usage != 3*groupGB {
		t.Fatalf("pool at coef 1 = %d, %v; want %d", usage, err, 3*groupGB)
	}
	// Coefficient 2 doubles the counted usage; 0.5 halves it.
	if err := f.gs.UpdateGroup(f.super, f.group.Id, "grp-pool", "", 100*groupGB, 0, 2); err != nil {
		t.Fatalf("UpdateGroup coef 2: %v", err)
	}
	if usage, _, err := f.gs.PoolUsage(f.group.Id); err != nil || usage != 6*groupGB {
		t.Fatalf("pool at coef 2 = %d, %v; want %d", usage, err, 6*groupGB)
	}
	if err := f.gs.UpdateGroup(f.super, f.group.Id, "grp-pool", "", 100*groupGB, 0, 0.5); err != nil {
		t.Fatalf("UpdateGroup coef 0.5: %v", err)
	}
	if usage, _, err := f.gs.PoolUsage(f.group.Id); err != nil || usage != 3*groupGB/2 {
		t.Fatalf("pool at coef 0.5 = %d, %v; want %d", usage, err, 3*groupGB/2)
	}
	// Out-of-range coefficients are refused.
	if _, err := f.gs.CreateGroup(f.super, "bad-coef", "", 0, 0, 101); err == nil {
		t.Errorf("CreateGroup coef 101 err = nil; want refusal")
	}
	if err := f.gs.UpdateGroup(f.super, f.group.Id, "grp-pool", "", 100*groupGB, 0, 0.001); err == nil {
		t.Errorf("UpdateGroup coef 0.001 err = nil; want refusal")
	}
}

// --- recorder + stored counters + reset --------------------------------------------

func TestGroupRecorderAccumulatesAndResetZeroes(t *testing.T) {
	f := seedGroupFixture(t)
	if _, err := f.createViaFunnel(t, f.reseller, "rec-one@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("create: %v", err)
	}
	seedLiveClient(t, f.inbound, "rec-one@x", true, 1000)

	// First tick baselines the client: history is not back-charged.
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("RecordGroupUsage #1: %v", err)
	}
	if g := groupRow(t, f.gs, f.group.Id); g.UsedTraffic != 0 || g.LifetimeUsedTraffic != 0 {
		t.Fatalf("after baseline tick group counters = %d/%d; want 0/0", g.UsedTraffic, g.LifetimeUsedTraffic)
	}
	// Usage grows by 500: the delta lands in group + assignment counters,
	// lifetime, and the analytics buckets.
	bumpTraffic(t, "rec-one@x", 500)
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("RecordGroupUsage #2: %v", err)
	}
	if g := groupRow(t, f.gs, f.group.Id); g.UsedTraffic != 500 || g.LifetimeUsedTraffic != 500 {
		t.Errorf("group counters = %d/%d; want 500/500", g.UsedTraffic, g.LifetimeUsedTraffic)
	}
	a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id)
	if a.UsedTraffic != 500 || a.CreatedTraffic != 500 || a.LifetimeUsedTraffic != 500 {
		t.Errorf("assignment counters = %d/%d/%d; want 500/500/500", a.UsedTraffic, a.CreatedTraffic, a.LifetimeUsedTraffic)
	}
	nowBucket := hourBucketStart(time.Now())
	points, err := f.gs.GroupUsageTimeseries(f.super, f.group.Id,
		nowBucket-3600, nowBucket+3600, "hour")
	if err != nil {
		t.Fatalf("GroupUsageTimeseries: %v", err)
	}
	var total int64
	for _, p := range points {
		total += p.UsedTraffic
	}
	if total != 500 {
		t.Errorf("timeseries total = %d; want 500", total)
	}
	admins, err := f.gs.GroupUsageAdmins(f.super, f.group.Id, 0, nowBucket+3600)
	if err != nil {
		t.Fatalf("GroupUsageAdmins: %v", err)
	}
	if len(admins) != 1 || admins[0].UserId != f.reseller.Id || admins[0].UsedTraffic != 500 || admins[0].Username != f.reseller.Username {
		t.Errorf("admin distribution = %+v; want the reseller at 500", admins)
	}
	// A no-growth tick counts nothing twice.
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("RecordGroupUsage #3: %v", err)
	}
	if g := groupRow(t, f.gs, f.group.Id); g.UsedTraffic != 500 {
		t.Errorf("after idle tick group used = %d; want 500 (no double count)", g.UsedTraffic)
	}
	// Reset zeroes current counters only (Rebecca semantics).
	if err := f.gs.ResetGroupUsage(f.super, f.group.Id); err != nil {
		t.Fatalf("ResetGroupUsage: %v", err)
	}
	if g := groupRow(t, f.gs, f.group.Id); g.UsedTraffic != 0 || g.LifetimeUsedTraffic != 500 {
		t.Errorf("after reset group counters = %d/%d; want 0/500", g.UsedTraffic, g.LifetimeUsedTraffic)
	}
	a = assignmentOf(t, f.gs, f.group.Id, f.reseller.Id)
	if a.UsedTraffic != 0 || a.CreatedTraffic != 500 || a.LifetimeUsedTraffic != 500 {
		t.Errorf("after reset assignment = %d/%d/%d; want 0/500/500", a.UsedTraffic, a.CreatedTraffic, a.LifetimeUsedTraffic)
	}
	// The super-only rule holds for the new mutations too.
	if err := f.gs.ResetGroupUsage(f.reseller, f.group.Id); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("reseller ResetGroupUsage err = %v; want ErrGroupForbidden", err)
	}
}

// --- per-assignee limits ---------------------------------------------------------------

func TestAssignmentDataLimitDisablesOnlyOwnClientsAndRestores(t *testing.T) {
	f := seedGroupFixture(t)
	// Two assignees create one client each under the same group.
	if _, err := f.createViaFunnel(t, f.reseller, "lim-reseller@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("reseller create: %v", err)
	}
	seedLiveClient(t, f.inbound, "lim-reseller@x", true, 100)
	if _, err := f.createViaFunnel(t, f.admin, "lim-admin@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("admin create: %v", err)
	}
	// The admin's client lives on the second inbound so both settings
	// entries survive (seedLiveClient rewrites one inbound's settings).
	if err := f.gs.SetGroupInbounds(f.super, f.group.Id, []GroupInboundInput{
		{InboundId: f.inbound.Id, Alias: "Pool Alias"}, {InboundId: f.other.Id, Alias: "Other"},
	}); err != nil {
		t.Fatalf("SetGroupInbounds: %v", err)
	}
	seedLiveClient(t, f.other, "lim-admin@x", true, 100)

	// Baseline both, then grow only the reseller's client.
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}
	bumpTraffic(t, "lim-reseller@x", 2000)
	bumpTraffic(t, "lim-admin@x", 2000)
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("growth tick: %v", err)
	}
	// Limit only the reseller at 1500 (their counted usage is now 2000).
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		DataLimit: 1500, TrafficLimitMode: "used", ShowUserTraffic: true,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits: %v", err)
	}
	a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id)
	if !a.LimitDisabled {
		t.Fatalf("reseller assignment not limit-disabled at 2000/1500")
	}
	if entryEnabled(t, f.inbound.Id, "lim-reseller@x") {
		t.Errorf("reseller client still enabled on its inbound")
	}
	if !entryEnabled(t, f.other.Id, "lim-admin@x") {
		t.Errorf("admin client was disabled by the reseller's limit — must stay untouched")
	}
	// Raising the limit restores exactly.
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		DataLimit: 10 * groupGB, TrafficLimitMode: "used", ShowUserTraffic: true,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits raise: %v", err)
	}
	a = assignmentOf(t, f.gs, f.group.Id, f.reseller.Id)
	if a.LimitDisabled {
		t.Errorf("assignment still limit-disabled after the limit was raised")
	}
	if !entryEnabled(t, f.inbound.Id, "lim-reseller@x") {
		t.Errorf("reseller client not restored after the limit was raised")
	}
	var states int64
	database.GetDB().Model(&model.GroupLimitState{}).Where("group_id = ?", f.group.Id).Count(&states)
	if states != 0 {
		t.Errorf("limit states left behind after restore: %d", states)
	}
}

func TestAssignmentLimitCreatedModeReadsCreatedTraffic(t *testing.T) {
	f := seedGroupFixture(t)
	if _, err := f.createViaFunnel(t, f.reseller, "mode-one@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("create: %v", err)
	}
	seedLiveClient(t, f.inbound, "mode-one@x", true, 100)
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}
	bumpTraffic(t, "mode-one@x", 2000)
	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("growth tick: %v", err)
	}
	// Zero the used counter directly: in "created" mode the limit must
	// still engage on CreatedTraffic alone.
	db := database.GetDB()
	if err := db.Model(&model.GroupAssignment{}).
		Where("group_id = ? AND user_id = ?", f.group.Id, f.reseller.Id).
		Update("used_traffic", 0).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		DataLimit: 1500, TrafficLimitMode: "created", ShowUserTraffic: true,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits: %v", err)
	}
	if a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id); !a.LimitDisabled {
		t.Errorf("created-mode limit did not engage on CreatedTraffic=2000")
	}
	if entryEnabled(t, f.inbound.Id, "mode-one@x") {
		t.Errorf("client still enabled under a created-mode limit")
	}
	// The same figure in "used" mode (UsedTraffic=0, no deletions) is
	// under the limit: switching modes restores the client.
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		DataLimit: 1500, TrafficLimitMode: "used", ShowUserTraffic: true,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits mode switch: %v", err)
	}
	if a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id); a.LimitDisabled {
		t.Errorf("used-mode figure is 0 — assignment must be restored after the mode switch")
	}
	if !entryEnabled(t, f.inbound.Id, "mode-one@x") {
		t.Errorf("client not restored after the mode switch")
	}
}

func TestDeletedUsersUsageAccruesAndCaps(t *testing.T) {
	f := seedGroupFixture(t)
	if err := f.gs.SetGroupInbounds(f.super, f.group.Id, []GroupInboundInput{
		{InboundId: f.inbound.Id, Alias: "Pool Alias"}, {InboundId: f.other.Id, Alias: "Other"},
	}); err != nil {
		t.Fatalf("SetGroupInbounds: %v", err)
	}
	if _, err := f.createViaFunnel(t, f.reseller, "del-heavy@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("create heavy: %v", err)
	}
	seedLiveClient(t, f.inbound, "del-heavy@x", true, 1000)
	if _, err := f.createViaFunnel(t, f.reseller, "del-light@x", f.other.Id, 10*groupGB); err != nil {
		t.Fatalf("create light: %v", err)
	}
	seedLiveClient(t, f.other, "del-light@x", true, 10)

	if err := f.gs.RecordGroupUsage(); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}
	// The heavy client burns 4000 more, then is deleted: the settlement
	// attributes the un-recorded tail to DeletedUsersUsage.
	bumpTraffic(t, "del-heavy@x", 4000)
	snap, _ := f.rs.UsageSnapshot([]string{"del-heavy@x"})
	if err := f.rs.RefundDeleted(0, "del-heavy@x", snap["del-heavy@x"]); err != nil {
		t.Fatalf("RefundDeleted: %v", err)
	}
	a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id)
	if a.DeletedUsersUsage != 4000 {
		t.Fatalf("DeletedUsersUsage = %d; want 4000 (the post-baseline tail)", a.DeletedUsersUsage)
	}
	var bases int64
	database.GetDB().Model(&model.GroupUsageBaseline{}).
		Where("group_id = ? AND email = ?", f.group.Id, "del-heavy@x").Count(&bases)
	if bases != 0 {
		t.Errorf("deleted client's baseline survived: %d rows", bases)
	}
	// Cap deleted-users usage at 3000: already past it → the assignee's
	// remaining client in the group is disabled by the next evaluation.
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		TrafficLimitMode: "used", ShowUserTraffic: true,
		DeleteUserUsageLimitEnabled: true, DeleteUserUsageLimit: 3000,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits: %v", err)
	}
	if a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id); !a.LimitDisabled {
		t.Fatalf("deleted-users cap did not disable the assignment")
	}
	if entryEnabled(t, f.other.Id, "del-light@x") {
		t.Errorf("remaining client still enabled under the deleted-users cap")
	}
	// Resetting the deleted-users accrual restores the client.
	if err := f.gs.ResetDeletedUsersUsage(f.super, f.group.Id, f.reseller.Id); err != nil {
		t.Fatalf("ResetDeletedUsersUsage: %v", err)
	}
	if a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id); a.DeletedUsersUsage != 0 || a.LimitDisabled {
		t.Errorf("after reset: deleted=%d disabled=%v; want 0/false", a.DeletedUsersUsage, a.LimitDisabled)
	}
	if !entryEnabled(t, f.other.Id, "del-light@x") {
		t.Errorf("client not restored after the deleted-usage reset")
	}
}

func TestAssignmentUsersLimitGatesCreation(t *testing.T) {
	f := seedGroupFixture(t)
	a := assignmentOf(t, f.gs, f.group.Id, f.reseller.Id)
	if err := database.GetDB().Model(&model.GroupAssignment{}).Where("id = ?", a.Id).
		Update("users_limit", 1).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.createViaFunnel(t, f.reseller, "ul-one@x", f.inbound.Id, 1*groupGB); err != nil {
		t.Fatalf("first create: %v", err)
	}
	seedLiveClient(t, f.inbound, "ul-one@x", true, 0)
	if _, err := f.createViaFunnel(t, f.reseller, "ul-two@x", f.inbound.Id, 1*groupGB); !errors.Is(err, ErrGroupPoolFull) {
		t.Errorf("second create err = %v; want ErrGroupPoolFull (per-assignee users limit)", err)
	}
	// The other assignee is unaffected by the reseller's limit.
	if _, err := f.createViaFunnel(t, f.admin, "ul-admin@x", f.inbound.Id, 1*groupGB); err != nil {
		t.Errorf("admin create blocked by the reseller's users limit: %v", err)
	}
}

// --- ordering, broken flag, summary ------------------------------------------------------

func TestGroupMembershipOrdering(t *testing.T) {
	f := seedGroupFixture(t)
	// Post the membership in reverse id order: the posted order rules.
	if err := f.gs.SetGroupInbounds(f.super, f.group.Id, []GroupInboundInput{
		{InboundId: f.other.Id, Alias: "Second"}, {InboundId: f.inbound.Id, Alias: "First"},
	}); err != nil {
		t.Fatalf("SetGroupInbounds: %v", err)
	}
	view, err := f.gs.GroupDetail(f.super, f.group.Id)
	if err != nil {
		t.Fatalf("GroupDetail: %v", err)
	}
	if len(view.Inbounds) != 2 || view.Inbounds[0].InboundId != f.other.Id || view.Inbounds[1].InboundId != f.inbound.Id {
		t.Fatalf("view order = %+v; want other,inbound (posted order)", view.Inbounds)
	}
	if view.Inbounds[0].Sort != 0 || view.Inbounds[1].Sort != 1 {
		t.Errorf("stored sorts = %d,%d; want 0,1 (posted positions)", view.Inbounds[0].Sort, view.Inbounds[1].Sort)
	}
	cs := &ClientService{}
	ids, err := cs.ExpandGroupIds([]int{f.group.Id})
	if err != nil {
		t.Fatalf("ExpandGroupIds: %v", err)
	}
	if len(ids) != 2 || ids[0] != f.other.Id || ids[1] != f.inbound.Id {
		t.Errorf("expansion order = %v; want [%d %d]", ids, f.other.Id, f.inbound.Id)
	}
	// Reorder: move the first inbound to the top explicitly.
	top := 0
	second := 5
	if err := f.gs.SetGroupInbounds(f.super, f.group.Id, []GroupInboundInput{
		{InboundId: f.inbound.Id, Alias: "First", Sort: &top},
		{InboundId: f.other.Id, Alias: "Second", Sort: &second},
	}); err != nil {
		t.Fatalf("SetGroupInbounds reorder: %v", err)
	}
	ids, err = cs.ExpandGroupIds([]int{f.group.Id})
	if err != nil || len(ids) != 2 || ids[0] != f.inbound.Id {
		t.Errorf("expansion after reorder = %v, %v; want inbound first", ids, err)
	}
}

func TestGroupBrokenFlagAndSummary(t *testing.T) {
	f := seedGroupFixture(t)
	empty, err := f.gs.CreateGroup(f.super, "grp-empty", "", 0, 0, 0)
	if err != nil {
		t.Fatalf("CreateGroup empty: %v", err)
	}
	view, err := f.gs.GroupDetail(f.super, empty.Id)
	if err != nil {
		t.Fatalf("GroupDetail empty: %v", err)
	}
	if !view.Broken {
		t.Errorf("memberless group not flagged broken")
	}
	full, err := f.gs.GroupDetail(f.super, f.group.Id)
	if err != nil {
		t.Fatalf("GroupDetail full: %v", err)
	}
	if full.Broken {
		t.Errorf("group with a member flagged broken")
	}
	sum, err := f.gs.GroupsSummary(f.super)
	if err != nil {
		t.Fatalf("GroupsSummary: %v", err)
	}
	if sum.TotalGroups != 2 || sum.BrokenCount != 1 || sum.TotalInbounds != 1 {
		t.Errorf("summary = %+v; want 2 groups / 1 broken / 1 inbound", sum)
	}
	if _, err := f.gs.GroupsSummary(f.reseller); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("reseller GroupsSummary err = %v; want ErrGroupForbidden", err)
	}
}

// --- group clients list + bulk actions ------------------------------------------------------

func TestGroupClientsListAndActions(t *testing.T) {
	f := seedGroupFixture(t)
	if _, err := f.createViaFunnel(t, f.reseller, "gc-one@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("create: %v", err)
	}
	seedLiveClient(t, f.inbound, "gc-one@x", true, 777)

	clients, err := f.gs.GroupClients(f.super, f.group.Id)
	if err != nil {
		t.Fatalf("GroupClients super: %v", err)
	}
	if len(clients) != 1 || clients[0].Email != "gc-one@x" || !clients[0].Pool ||
		clients[0].OwnerUserId != f.reseller.Id || clients[0].UsageBytes != 777 {
		t.Fatalf("super client list = %+v; want gc-one@x pool-owned by the reseller at 777", clients)
	}
	// The assignee sees their own clients while traffic is shown.
	mine, err := f.gs.GroupClients(f.reseller, f.group.Id)
	if err != nil || len(mine) != 1 {
		t.Fatalf("GroupClients reseller = %+v, %v; want their one client", mine, err)
	}
	// Hiding user traffic on the assignment hides the list (Rebecca 403).
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		TrafficLimitMode: "used", ShowUserTraffic: false,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits hide: %v", err)
	}
	if _, err := f.gs.GroupClients(f.reseller, f.group.Id); !errors.Is(err, ErrGroupTrafficHidden) {
		t.Errorf("hidden-traffic list err = %v; want ErrGroupTrafficHidden", err)
	}
	if err := f.gs.SetAssignmentLimits(f.super, f.group.Id, f.reseller.Id, AssignmentLimitsInput{
		TrafficLimitMode: "used", ShowUserTraffic: true,
	}); err != nil {
		t.Fatalf("SetAssignmentLimits show: %v", err)
	}
	// Bulk actions are scoped to the group's clients: a foreign email is
	// dropped silently, the real one is disabled then re-enabled.
	n, err := f.gs.GroupClientsAction(f.super, f.group.Id, []string{"foreign@x"}, "disable", nil)
	if err != nil || n != 0 {
		t.Errorf("foreign action = %d, %v; want 0, nil", n, err)
	}
	n, err = f.gs.GroupClientsAction(f.super, f.group.Id, []string{"gc-one@x"}, "disable", nil)
	if err != nil || n != 1 {
		t.Fatalf("disable action = %d, %v; want 1, nil", n, err)
	}
	if entryEnabled(t, f.inbound.Id, "gc-one@x") {
		t.Errorf("client still enabled after the group bulk disable")
	}
	if _, err := f.gs.GroupClientsAction(f.super, f.group.Id, []string{"gc-one@x"}, "enable", nil); err != nil {
		t.Fatalf("enable action: %v", err)
	}
	if !entryEnabled(t, f.inbound.Id, "gc-one@x") {
		t.Errorf("client not re-enabled by the group bulk enable")
	}
	if _, err := f.gs.GroupClientsAction(f.super, f.group.Id, []string{"gc-one@x"}, "bogus", nil); !errors.Is(err, ErrGroupActionUnknown) {
		t.Errorf("bogus action err = %v; want ErrGroupActionUnknown", err)
	}
	if _, err := f.gs.GroupClientsAction(f.reseller, f.group.Id, []string{"gc-one@x"}, "disable", nil); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("reseller action err = %v; want ErrGroupForbidden", err)
	}
}
