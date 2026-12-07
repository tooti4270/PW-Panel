package service

// Wave-1: plain-admin lifecycle (expiry / global caps reconcile), bulk
// admin ops, soft delete, and group delete-with-transfer.

import (
	"errors"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func waveSuper(t *testing.T) *model.User {
	t.Helper()
	u := &model.User{}
	if err := database.GetDB().Order("id ASC").First(u).Error; err != nil {
		t.Fatal(err)
	}
	if !u.IsSuperAdmin {
		t.Fatal("first user must be the seeded super admin")
	}
	return u
}

func reloadUser(t *testing.T, id int) *model.User {
	t.Helper()
	u := &model.User{}
	if err := database.GetDB().Where("id = ?", id).First(u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

// attributeClient plants a live client owned by userId via a GroupClient
// row (the group-flow attribution) plus its record and traffic row.
func attributeClient(t *testing.T, userId int, email string, totalGB int64, usage int64) {
	t.Helper()
	db := database.GetDB()
	rec := &model.ClientRecord{Email: email, SubID: "sub-" + email, Enable: true, TotalGB: totalGB}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := db.Create(&model.GroupClient{GroupId: 990001, UserId: userId, Email: email}).Error; err != nil {
		t.Fatalf("group client: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: email, Enable: true, Up: usage}).Error; err != nil {
		t.Fatalf("traffic: %v", err)
	}
}

func TestAdminLifecycleUsersCapDisablesAndRecovers(t *testing.T) {
	setupBulkDB(t)
	super := waveSuper(t)
	svc := &AdminService{}
	admin, err := svc.CreateAdmin(super, AdminInput{
		Username: "cap-admin", Password: "pw-c-123456", UsersLimit: 2,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	attributeClient(t, admin.Id, "cap1@x", 5, 100)
	attributeClient(t, admin.Id, "cap2@x", 5, 100)

	if _, err := svc.EvaluateAdminLifecycleFor(admin.Id, nil); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	u := reloadUser(t, admin.Id)
	if u.Enable || !u.AutoDisabled || u.DisabledReason != model.AdminReasonUsersLimit {
		t.Fatalf("after cap hit: enable=%v auto=%v reason=%q, want disabled/users_limit", u.Enable, u.AutoDisabled, u.DisabledReason)
	}
	var disabled int64
	database.GetDB().Model(&model.ClientRecord{}).Where("enable = ?", false).Count(&disabled)
	if disabled != 2 {
		t.Fatalf("clients disabled = %d, want 2", disabled)
	}

	// Raise the cap: the cause clears, the exact set + login come back.
	if err := svc.UpdateAdmin(super, admin.Id, AdminInput{
		Username: "cap-admin", UsersLimit: 10,
	}); err != nil {
		t.Fatalf("raise cap: %v", err)
	}
	if _, err := svc.EvaluateAdminLifecycleFor(admin.Id, nil); err != nil {
		t.Fatalf("re-evaluate: %v", err)
	}
	u = reloadUser(t, admin.Id)
	if !u.Enable || u.AutoDisabled || u.DisabledReason != "" {
		t.Fatalf("after recovery: enable=%v auto=%v reason=%q, want restored", u.Enable, u.AutoDisabled, u.DisabledReason)
	}
	var enabled int64
	database.GetDB().Model(&model.ClientRecord{}).Where("enable = ?", true).Count(&enabled)
	if enabled != 2 {
		t.Fatalf("clients re-enabled = %d, want 2", enabled)
	}
}

func TestAdminLifecycleExpiryAndDataLimit(t *testing.T) {
	setupBulkDB(t)
	super := waveSuper(t)
	svc := &AdminService{}

	exp, err := svc.CreateAdmin(super, AdminInput{
		Username: "exp-admin", Password: "pw-e-123456",
		ExpireAt: time.Now().Add(-time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EvaluateAdminLifecycleFor(exp.Id, nil); err != nil {
		t.Fatal(err)
	}
	if u := reloadUser(t, exp.Id); u.Enable || u.DisabledReason != model.AdminReasonExpired {
		t.Fatalf("expiry: enable=%v reason=%q, want expired", u.Enable, u.DisabledReason)
	}

	// Used-mode data cap: 150 bytes used against a 100-byte cap.
	data, err := svc.CreateAdmin(super, AdminInput{
		Username: "data-admin", Password: "pw-d-123456",
		DataLimitBytes: 100, TrafficLimitMode: model.TrafficLimitUsed,
	})
	if err != nil {
		t.Fatal(err)
	}
	attributeClient(t, data.Id, "data1@x", 5, 150)
	if _, err := svc.EvaluateAdminLifecycleFor(data.Id, nil); err != nil {
		t.Fatal(err)
	}
	if u := reloadUser(t, data.Id); u.Enable || u.DisabledReason != model.AdminReasonDataLimit {
		t.Fatalf("data used: enable=%v reason=%q, want data_limit", u.Enable, u.DisabledReason)
	}

	// Created-mode reads quotas instead: same usage, tiny usage but a
	// 5-byte quota against a 4-byte cap still trips; a 6-byte cap clears.
	created, err := svc.CreateAdmin(super, AdminInput{
		Username: "created-admin", Password: "pw-cr-123456",
		DataLimitBytes: 4, TrafficLimitMode: model.TrafficLimitCreated,
	})
	if err != nil {
		t.Fatal(err)
	}
	attributeClient(t, created.Id, "created1@x", 5, 0)
	if _, err := svc.EvaluateAdminLifecycleFor(created.Id, nil); err != nil {
		t.Fatal(err)
	}
	if u := reloadUser(t, created.Id); u.Enable || u.DisabledReason != model.AdminReasonDataLimit {
		t.Fatalf("data created: enable=%v reason=%q, want data_limit", u.Enable, u.DisabledReason)
	}

	// Super admin and resellers are never lifecycle-disabled.
	if _, err := svc.EvaluateAdminLifecycleFor(super.Id, nil); err != nil {
		t.Fatal(err)
	}
	if u := reloadUser(t, super.Id); !u.Enable {
		t.Fatal("super admin must stay enabled")
	}
}

func TestAdminBulkOpsSkipSuperAndSelf(t *testing.T) {
	setupBulkDB(t)
	super := waveSuper(t)
	svc := &AdminService{}
	a1, err := svc.CreateAdmin(super, AdminInput{Username: "bulk-1", Password: "pw-b1-123456"})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := svc.CreateAdmin(super, AdminInput{Username: "bulk-2", Password: "pw-b2-123456"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := svc.BulkSetAdminEnable(super, []int{a1.Id, a2.Id, super.Id}, false)
	if err != nil || n != 2 {
		t.Fatalf("bulk disable: n=%d err=%v, want 2", n, err)
	}
	if u := reloadUser(t, super.Id); !u.Enable {
		t.Fatal("super must be skipped by bulk disable")
	}
	n, err = svc.BulkSetAdminEnable(super, []int{a1.Id}, true)
	if err != nil || n != 1 {
		t.Fatalf("bulk enable: n=%d err=%v, want 1", n, err)
	}
	n, err = svc.BulkDeleteAdmins(super, []int{a2.Id, super.Id})
	if err != nil || n != 1 {
		t.Fatalf("bulk delete: n=%d err=%v, want 1", n, err)
	}
	if u := reloadUser(t, a2.Id); !u.Deleted || u.Enable {
		t.Fatalf("bulk-deleted admin: deleted=%v enable=%v, want soft-deleted+disabled", u.Deleted, u.Enable)
	}
	admins, err := svc.ListAdmins(super)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range admins {
		if u.Id == a2.Id {
			t.Fatal("soft-deleted admin must be hidden from ListAdmins")
		}
	}
}

func TestSoftDeleteResellerPreservesLedger(t *testing.T) {
	setupBulkDB(t)
	super := waveSuper(t)
	adminSvc := &AdminService{}
	rs := &ResellerService{}
	r, err := adminSvc.CreateAdmin(super, AdminInput{
		Username: "soft-reseller", Password: "pw-s-123456", IsReseller: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	if err := db.Create(&model.ResellerTransaction{
		ResellerUserId: r.Id, ActorUserId: super.Id, Type: "recharge", DeltaBytes: 12345,
	}).Error; err != nil {
		t.Fatalf("seed tx: %v", err)
	}
	var txBefore int64
	db.Model(&model.ResellerTransaction{}).Where("reseller_user_id = ?", r.Id).Count(&txBefore)
	profileBefore, err := rs.ProfileFor(r.Id)
	if err != nil {
		t.Fatal(err)
	}

	if err := rs.DeleteReseller(super, r.Id); err != nil {
		t.Fatalf("delete reseller: %v", err)
	}
	u := reloadUser(t, r.Id)
	if !u.Deleted || u.Enable {
		t.Fatalf("soft delete: deleted=%v enable=%v", u.Deleted, u.Enable)
	}
	profileAfter, err := rs.ProfileFor(r.Id)
	if err != nil {
		t.Fatalf("wallet profile must survive soft delete: %v", err)
	}
	if profileAfter.AllowanceBytes != profileBefore.AllowanceBytes || profileAfter.SpentBytes != profileBefore.SpentBytes {
		t.Fatal("wallet figures changed by soft delete")
	}
	var txAfter int64
	db.Model(&model.ResellerTransaction{}).Where("reseller_user_id = ?", r.Id).Count(&txAfter)
	if txAfter != txBefore {
		t.Fatalf("ledger rows changed: before=%d after=%d", txBefore, txAfter)
	}
	views, err := rs.ListResellers(super)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.User.Id == r.Id {
			t.Fatal("soft-deleted reseller must be hidden from ListResellers")
		}
	}
	if err := rs.DeleteReseller(super, r.Id); !errors.Is(err, ErrResellerNotFound) {
		t.Fatalf("second delete: err=%v, want ErrResellerNotFound", err)
	}
}

func TestGroupDeleteWithTransferMovesMembers(t *testing.T) {
	setupBulkDB(t)
	super := groupTestSuper()
	gs := &GroupService{}
	cs := &ClientService{}
	inboundSvc := &InboundService{}
	ibA := mkInbound(t, 24101, model.VLESS, `{"clients":[]}`)
	ibB := mkInbound(t, 24102, model.VLESS, `{"clients":[]}`)
	ga := mkGroupWithInbounds(t, gs, "src-group", ibA.Id)
	gb := mkGroupWithInbounds(t, gs, "dst-group", ibB.Id)

	if _, err := cs.Create(inboundSvc, &ClientCreatePayload{
		Client:   model.Client{Email: "move-me@x", ID: "ffffffff-1111-2222-3333-999999999999", SubID: "sub-move-me", Enable: true},
		GroupIds: []int{ga.Id},
	}); err != nil {
		t.Fatalf("create client in source group: %v", err)
	}
	rec := lookupClientRecord(t, "move-me@x")
	// Pool bookkeeping row in the source group.
	if err := database.GetDB().Create(&model.GroupClient{GroupId: ga.Id, UserId: super.Id, Email: "move-me@x"}).Error; err != nil {
		t.Fatal(err)
	}

	// Plain delete is refused: the source is the client's only group.
	if err := gs.DeleteGroup(super, ga.Id, inboundSvc); !errors.Is(err, ErrGroupSoleMembership) {
		t.Fatalf("plain delete: err=%v, want ErrGroupSoleMembership", err)
	}
	// Transfer-delete succeeds and lands the client in the target.
	if err := gs.DeleteGroupWithTransfer(super, ga.Id, gb.Id, inboundSvc); err != nil {
		t.Fatalf("transfer delete: %v", err)
	}
	gids, err := cs.GetGroupIdsForRecord(rec.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(gids) != 1 || gids[0] != gb.Id {
		t.Fatalf("memberships after transfer = %v, want [%d]", gids, gb.Id)
	}
	if got := attachedSet(t, cs, rec.Id); len(got) != 1 || got[0] != ibB.Id {
		t.Fatalf("attachments after transfer = %v, want [%d]", got, ibB.Id)
	}
	var pool model.GroupClient
	if err := database.GetDB().Where("email = ?", "move-me@x").First(&pool).Error; err != nil {
		t.Fatalf("pool row must follow the client: %v", err)
	}
	if pool.GroupId != gb.Id {
		t.Fatalf("pool row group = %d, want %d", pool.GroupId, gb.Id)
	}
	if _, err := gs.GetGroup(ga.Id); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("source group after delete: err=%v, want ErrGroupNotFound", err)
	}
	// Bad targets are refused.
	if err := gs.DeleteGroupWithTransfer(super, gb.Id, gb.Id, inboundSvc); err == nil {
		t.Fatal("transfer to self must be refused")
	}
	if err := gs.DeleteGroupWithTransfer(super, gb.Id, 99999, inboundSvc); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("transfer to missing group: err=%v, want ErrGroupNotFound", err)
	}
}
