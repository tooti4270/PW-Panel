package service

// §8 black-box groups: the pool cap, the freeze/transfer semantics, the
// direct-wins composition and the creation-funnel gate. Mirrors the fork's
// web/service/group_test.go discipline against v3's models: the accounting
// tests go through PrepareClientCreateForT — the real creation funnel —
// because a pool rule tested anywhere else proves nothing about the path a
// creation actually takes.

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

const groupGB = oneGB

type groupFixture struct {
	gs       *GroupService
	rs       *ResellerService
	super    *model.User
	admin    *model.User
	reseller *model.User
	inbound  *model.Inbound
	other    *model.Inbound
	group    *model.Group
}

func seedGroupInbound(t *testing.T, superId, port int, remark string) *model.Inbound {
	t.Helper()
	ib := &model.Inbound{
		UserId: superId, Remark: remark, Enable: true, Port: port, Protocol: model.VLESS,
		Settings:       `{"clients":[],"decryption":"none"}`,
		StreamSettings: `{"network":"ws","security":"reality"}`,
		Sniffing:       `{"enabled":true}`,
	}
	if err := database.GetDB().Create(ib).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	// Set the tag after create (id known) to keep it unique.
	tag := "inbound-" + strconv.Itoa(ib.Id)
	if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", ib.Id).Update("tag", tag).Error; err != nil {
		t.Fatalf("set tag: %v", err)
	}
	ib.Tag = tag
	return ib
}

func intToStr(i int) string { return strconv.Itoa(i) }

func seedGroupFixture(t *testing.T) *groupFixture {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "test.db"))
	db := database.GetDB()

	super := &model.User{}
	if err := db.Order("id ASC").First(super).Error; err != nil {
		t.Fatal(err)
	}
	if !super.IsSuperAdmin {
		t.Fatalf("first user must be seeded super admin")
	}
	adminSvc := &AdminService{}
	adminU, err := adminSvc.CreateAdmin(super, AdminInput{Username: "grp-admin", Password: "pw-a-123456"})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	resellerU, err := adminSvc.CreateAdmin(super, AdminInput{Username: "grp-reseller", Password: "pw-r-123456", IsReseller: true})
	if err != nil {
		t.Fatalf("create reseller: %v", err)
	}
	if err := db.Model(&model.ResellerProfile{}).Where("user_id = ?", resellerU.Id).
		Updates(map[string]any{"allowance_bytes": 1000 * groupGB}).Error; err != nil {
		t.Fatalf("fund reseller: %v", err)
	}
	admin := &model.User{}
	if err := db.Where("id = ?", adminU.Id).First(admin).Error; err != nil {
		t.Fatal(err)
	}
	reseller := &model.User{}
	if err := db.Where("id = ?", resellerU.Id).First(reseller).Error; err != nil {
		t.Fatal(err)
	}

	inbound := seedGroupInbound(t, super.Id, 47201, "SECRET-REMARK")
	other := seedGroupInbound(t, super.Id, 47202, "OTHER-REMARK")

	gs := &GroupService{}
	g, err := gs.CreateGroup(super, "grp-pool", "", 100*groupGB, 0, 0)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if err := gs.SetGroupInbounds(super, g.Id, []GroupInboundInput{{InboundId: inbound.Id, Alias: "Pool Alias"}}); err != nil {
		t.Fatalf("SetGroupInbounds: %v", err)
	}
	if err := gs.Assign(super, g.Id, reseller.Id); err != nil {
		t.Fatalf("Assign reseller: %v", err)
	}
	if err := gs.Assign(super, g.Id, admin.Id); err != nil {
		t.Fatalf("Assign admin: %v", err)
	}
	return &groupFixture{
		gs: gs, rs: &ResellerService{}, super: super, admin: admin,
		reseller: reseller, inbound: inbound, other: other, group: g,
	}
}

func (f *groupFixture) groupClientRow(t *testing.T, email string) *model.GroupClient {
	t.Helper()
	row, err := f.gs.GroupClientOf(email)
	if err != nil {
		t.Fatalf("GroupClientOf: %v", err)
	}
	return row
}

func (f *groupFixture) createViaFunnel(t *testing.T, user *model.User, email string, inboundId int, total int64) (ChargeTicket, error) {
	t.Helper()
	c := model.Client{Email: email, TotalGB: total, Enable: true}
	return f.rs.PrepareClientCreateForT(user, email, []int{inboundId}, &c)
}

// seedLiveClient plants a full v3 client: record + client_inbounds mapping
// + inbound settings entry + traffic row, so the membership switch and the
// derived pool usage see exactly what a real creation leaves behind.
func seedLiveClient(t *testing.T, inbound *model.Inbound, email string, enable bool, usage int64) {
	t.Helper()
	db := database.GetDB()
	settings := map[string]any{"clients": []any{map[string]any{
		"id": "uuid-" + email, "email": email, "enable": enable,
	}}, "decryption": "none"}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", string(raw)).Error; err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	rec := &model.ClientRecord{Email: email, SubID: "sub-" + email, Enable: enable, TotalGB: 10 * groupGB}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("seed record: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: inbound.Id}).Error; err != nil {
		t.Fatalf("seed mapping: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId: inbound.Id, Email: email, Enable: enable, Up: usage,
	}).Error; err != nil {
		t.Fatalf("seed traffic: %v", err)
	}
}

func entryEnabled(t *testing.T, inboundId int, email string) bool {
	t.Helper()
	ib := &model.Inbound{}
	if err := database.GetDB().Where("id = ?", inboundId).First(ib).Error; err != nil {
		t.Fatal(err)
	}
	on, found := renderedEnable(ib.Settings, email)
	if !found {
		t.Fatalf("no settings entry for %s on inbound %d", email, inboundId)
	}
	return on
}

// --- super-only mutations ---------------------------------------------------------

func TestGroupMutationsAreSuperOnly(t *testing.T) {
	f := seedGroupFixture(t)
	if _, err := f.gs.CreateGroup(f.admin, "nope", "", 0, 0, 0); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("admin CreateGroup err = %v; want ErrGroupForbidden", err)
	}
	if _, err := f.gs.CreateGroup(f.reseller, "nope", "", 0, 0, 0); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("reseller CreateGroup err = %v; want ErrGroupForbidden", err)
	}
	if err := f.gs.DeleteGroup(f.admin, f.group.Id); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("admin DeleteGroup err = %v; want ErrGroupForbidden", err)
	}
	if err := f.gs.Freeze(f.reseller, f.group.Id); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("reseller Freeze err = %v; want ErrGroupForbidden", err)
	}
	if _, err := f.gs.ListGroups(f.admin); !errors.Is(err, ErrGroupForbidden) {
		t.Errorf("admin ListGroups err = %v; want ErrGroupForbidden", err)
	}
	views, err := f.gs.ListGroups(f.super)
	if err != nil {
		t.Fatalf("super ListGroups: %v", err)
	}
	if len(views) != 1 || len(views[0].Inbounds) != 1 || views[0].Inbounds[0].Remark != "SECRET-REMARK" {
		t.Errorf("super view = %+v; want the real remark on the group inbound", views)
	}
}

// --- black box ----------------------------------------------------------------------

func TestGroupPickerIsBlackBox(t *testing.T) {
	f := seedGroupFixture(t)
	picker, err := f.gs.PickerFor(f.reseller)
	if err != nil {
		t.Fatalf("PickerFor: %v", err)
	}
	if len(picker) != 1 {
		t.Fatalf("picker = %+v; want exactly the one group inbound", picker)
	}
	if picker[0].InboundId != f.inbound.Id || picker[0].Alias != "Pool Alias" || picker[0].GroupId != f.group.Id || picker[0].GroupName != "grp-pool" {
		t.Errorf("picker entry = %+v; want group/inbound/alias", picker[0])
	}
	raw, err := json.Marshal(picker)
	if err != nil {
		t.Fatalf("marshal picker: %v", err)
	}
	// Shape exactness: exactly the four keys, nothing else.
	var entries []map[string]any
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || len(entries[0]) != 4 {
		t.Fatalf("picker entry keys = %v; want exactly 4 keys", entries)
	}
	for _, k := range []string{"groupId", "groupName", "inboundId", "alias"} {
		if _, ok := entries[0][k]; !ok {
			t.Errorf("picker entry missing key %q: %s", k, raw)
		}
	}
	for _, forbidden := range []string{
		"SECRET-REMARK", "remark", "protocol", "port", "settings",
		"streamSettings", "sniffing", "address", "nodeId", "47201",
	} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("picker payload leaks %q: %s", forbidden, raw)
		}
	}

	stranger := &model.User{Username: "grp-stranger", Password: "x", Enable: true}
	if err := database.GetDB().Create(stranger).Error; err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	if p, err := f.gs.PickerFor(stranger); err != nil || len(p) != 0 {
		t.Errorf("stranger picker = %v, %v; want empty", p, err)
	}
	only, err := f.gs.GroupOnlyInboundIds(f.reseller)
	if err != nil {
		t.Fatalf("GroupOnlyInboundIds: %v", err)
	}
	if !only[f.inbound.Id] || only[f.other.Id] {
		t.Errorf("group-only set = %v; want only inbound %d", only, f.inbound.Id)
	}
	eff, err := f.rs.EffectiveInboundIds(f.reseller)
	if err != nil {
		t.Fatalf("EffectiveInboundIds: %v", err)
	}
	if len(eff) != 1 || !eff[f.inbound.Id] {
		t.Errorf("effective access = %v; want {%d}", eff, f.inbound.Id)
	}
	// Empty alias reads back as the neutral fallback, never the remark.
	g2, err := f.gs.CreateGroup(f.super, "grp-noalias", "", 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.gs.SetGroupInbounds(f.super, g2.Id, []GroupInboundInput{{InboundId: f.other.Id}}); err != nil {
		t.Fatal(err)
	}
	if err := f.gs.Assign(f.super, g2.Id, f.reseller.Id); err != nil {
		t.Fatal(err)
	}
	p2, err := f.gs.PickerFor(f.reseller)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range p2 {
		if e.InboundId == f.other.Id {
			found = true
			if e.Alias != "Inbound #"+intToStr(f.other.Id) {
				t.Errorf("empty-alias fallback = %q; want neutral Inbound #<id>", e.Alias)
			}
		}
	}
	if !found {
		t.Errorf("picker missing no-alias entry: %+v", p2)
	}
}

// The list sanitizer must leave a group-only inbound with no configuration
// at all — only the caller's own group clients survive inside settings.
func TestGroupSanitizeInboundStripsConfig(t *testing.T) {
	f := seedGroupFixture(t)
	nodeId := 7
	inbound := &model.Inbound{
		Id: f.inbound.Id, Remark: "SECRET-REMARK", Protocol: model.VLESS,
		Port: 47201, Tag: "tag-secret", Listen: "0.0.0.0", NodeID: &nodeId,
		StreamSettings: `{"network":"ws"}`, Sniffing: `{"enabled":true}`,
		Settings: `{"clients":[{"id":"u1","email":"mine@x","enable":true},{"id":"u2","email":"theirs@x","enable":true}],"decryption":"none"}`,
		Up:       10, Down: 20, Total: 40,
		ClientStats: []xray.ClientTraffic{
			{Email: "mine@x", Up: 1}, {Email: "theirs@x", Up: 2},
		},
	}
	if err := f.gs.RecordGroupClient(f.group.Id, f.reseller.Id, "mine@x"); err != nil {
		t.Fatalf("RecordGroupClient: %v", err)
	}
	f.gs.SanitizeInboundForGroupOnly(inbound, f.reseller)
	if inbound.Remark != "" || inbound.Protocol != "" || inbound.Port != 0 ||
		inbound.StreamSettings != "" || inbound.Sniffing != "" || inbound.Tag != "" ||
		inbound.Up != 0 || inbound.Down != 0 || inbound.Total != 0 || inbound.NodeID != nil || inbound.Listen != "" {
		t.Errorf("sanitized inbound still carries config: %+v", inbound)
	}
	if strings.Contains(inbound.Settings, "theirs@x") || strings.Contains(inbound.Settings, "decryption") {
		t.Errorf("sanitized settings leak: %s", inbound.Settings)
	}
	if !strings.Contains(inbound.Settings, "mine@x") {
		t.Errorf("sanitized settings dropped the caller's own client: %s", inbound.Settings)
	}
	if len(inbound.ClientStats) != 1 || inbound.ClientStats[0].Email != "mine@x" {
		t.Errorf("sanitized stats = %+v; want only the caller's own", inbound.ClientStats)
	}
}

// --- pool accounting through the real creation funnel ------------------------------

func TestGroupPoolAccountingThroughCreate(t *testing.T) {
	f := seedGroupFixture(t)
	db := database.GetDB()

	ticket, err := f.createViaFunnel(t, f.reseller, "pool-one@x", f.inbound.Id, 10*groupGB)
	if err != nil {
		t.Fatalf("create via funnel: %v", err)
	}
	if ticket.GroupId != f.group.Id {
		t.Errorf("ticket.GroupId = %d; want %d", ticket.GroupId, f.group.Id)
	}
	row := f.groupClientRow(t, "pool-one@x")
	if row == nil || row.GroupId != f.group.Id || row.UserId != f.reseller.Id {
		t.Fatalf("group client row = %+v; want group %d by reseller %d", row, f.group.Id, f.reseller.Id)
	}
	profile, err := f.rs.ProfileFor(f.reseller.Id)
	if err != nil {
		t.Fatalf("ProfileFor: %v", err)
	}
	if profile.SpentBytes != 10*groupGB {
		t.Errorf("profile spent = %d; want exactly one charge of %d (no double count)", profile.SpentBytes, 10*groupGB)
	}

	// The client write lands (record + traffic), then usage is attributed:
	// the pool derives from the same UsageSnapshot figure (Up+Down).
	seedLiveClient(t, f.inbound, "pool-one@x", true, 95*groupGB)
	usage, count, err := f.gs.PoolUsage(f.group.Id)
	if err != nil {
		t.Fatalf("PoolUsage: %v", err)
	}
	if usage != 95*groupGB || count != 1 {
		t.Errorf("pool = %d bytes / %d clients; want %d / 1", usage, count, 95*groupGB)
	}

	// 95 used of a 100 GB cap: a 10 GB account would push the pool past it.
	if _, err := f.createViaFunnel(t, f.reseller, "pool-two@x", f.inbound.Id, 10*groupGB); !errors.Is(err, ErrGroupPoolFull) {
		t.Errorf("over-cap create err = %v; want ErrGroupPoolFull", err)
	}
	if r := f.groupClientRow(t, "pool-two@x"); r != nil {
		t.Errorf("refused creation left a pool row: %+v", r)
	}
	profile2, _ := f.rs.ProfileFor(f.reseller.Id)
	if profile2.SpentBytes != 10*groupGB {
		t.Errorf("refused creation moved the wallet: spent = %d; want %d", profile2.SpentBytes, 10*groupGB)
	}
	// A 5 GB account fits exactly (95 + 5 = 100, not over).
	ticket2, err := f.createViaFunnel(t, f.reseller, "pool-two@x", f.inbound.Id, 5*groupGB)
	if err != nil {
		t.Errorf("at-cap create: %v", err)
	}
	// Rollback of a failed write drops the pool row with the charge.
	if err := f.rs.Rollback(ticket2); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if r := f.groupClientRow(t, "pool-two@x"); r != nil {
		t.Errorf("rollback left a pool row: %+v", r)
	}
	profile3, _ := f.rs.ProfileFor(f.reseller.Id)
	if profile3.SpentBytes != 10*groupGB {
		t.Errorf("rollback did not refund the wallet: spent = %d; want %d", profile3.SpentBytes, 10*groupGB)
	}

	// A creation on a non-group inbound carries no pool row.
	ticket3, err := f.createViaFunnel(t, f.reseller, "pool-three@x", f.other.Id, 1*groupGB)
	if err == nil {
		t.Errorf("create on ungranted inbound unexpectedly succeeded")
		_ = ticket3
	} else if !errors.Is(err, ErrInboundNotGranted) {
		t.Errorf("create on ungranted inbound err = %v; want ErrInboundNotGranted", err)
	}
	if r := f.groupClientRow(t, "pool-three@x"); r != nil {
		t.Errorf("non-group creation recorded a pool row: %+v", r)
	}
	_ = db
}

func TestGroupPoolMaxClientsAndFrozen(t *testing.T) {
	f := seedGroupFixture(t)

	g2, err := f.gs.CreateGroup(f.super, "grp-capped", "", 0, 1, 0)
	if err != nil {
		t.Fatalf("CreateGroup capped: %v", err)
	}
	if err := f.gs.SetGroupInbounds(f.super, g2.Id, []GroupInboundInput{{InboundId: f.other.Id}}); err != nil {
		t.Fatalf("SetGroupInbounds capped: %v", err)
	}
	if err := f.gs.Assign(f.super, g2.Id, f.reseller.Id); err != nil {
		t.Fatalf("Assign capped: %v", err)
	}
	if _, err := f.createViaFunnel(t, f.reseller, "cap-one@x", f.other.Id, 1*groupGB); err != nil {
		t.Fatalf("first capped create: %v", err)
	}
	seedLiveClient(t, f.other, "cap-one@x", true, 0)
	if _, err := f.createViaFunnel(t, f.reseller, "cap-two@x", f.other.Id, 1*groupGB); !errors.Is(err, ErrGroupPoolFull) {
		t.Errorf("second create over MaxClients err = %v; want ErrGroupPoolFull", err)
	}
	if r := f.groupClientRow(t, "cap-two@x"); r != nil {
		t.Errorf("max-clients refusal left a pool row: %+v", r)
	}

	// Frozen refuses creations under the group (bilingually, naming it).
	if err := f.gs.Freeze(f.super, f.group.Id); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	_, ferr := f.createViaFunnel(t, f.reseller, "frozen-one@x", f.inbound.Id, 1*groupGB)
	if !errors.Is(ferr, ErrGroupFrozen) {
		t.Errorf("frozen create err = %v; want ErrGroupFrozen", ferr)
	}
	if ferr != nil && !strings.Contains(ferr.Error(), "grp-pool") {
		t.Errorf("frozen refusal does not name the group: %v", ferr)
	}
	if err := f.gs.Unfreeze(f.super, f.group.Id); err != nil {
		t.Fatalf("Unfreeze: %v", err)
	}
}

// Deleting an account removes its pool row in the delete settlement,
// freeing both caps.
func TestGroupDeleteFreesPool(t *testing.T) {
	f := seedGroupFixture(t)
	if _, err := f.createViaFunnel(t, f.reseller, "del-one@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("create: %v", err)
	}
	seedLiveClient(t, f.inbound, "del-one@x", true, 3*groupGB)
	if _, count, err := f.gs.PoolUsage(f.group.Id); err != nil || count != 1 {
		t.Fatalf("pool count before delete = %d, %v; want 1", count, err)
	}
	snap, _ := f.rs.UsageSnapshot([]string{"del-one@x"})
	if err := f.rs.RefundDeleted(0, "del-one@x", snap["del-one@x"]); err != nil {
		t.Fatalf("RefundDeleted: %v", err)
	}
	if r := f.groupClientRow(t, "del-one@x"); r != nil {
		t.Errorf("pool row survived the delete settlement: %+v", r)
	}
	// Simulate the account actually being gone (record + traffic removed
	// by the delete funnel): the derived count drops too.
	db := database.GetDB()
	_ = db.Where("email = ?", "del-one@x").Delete(&model.ClientRecord{}).Error
	_ = db.Where("email = ?", "del-one@x").Delete(&xray.ClientTraffic{}).Error
	if usage, count, err := f.gs.PoolUsage(f.group.Id); err != nil || count != 0 || usage != 0 {
		t.Errorf("pool after delete = %d/%d, %v; want 0/0", usage, count, err)
	}
}

// Direct grant + group on the SAME inbound: the direct path wins — no pool
// row, no pool draw, creation judged by the reseller's wallet alone.
func TestGroupDirectGrantWinsOverPool(t *testing.T) {
	f := seedGroupFixture(t)
	db := database.GetDB()
	if err := db.Create(&model.InboundAccess{UserId: f.reseller.Id, InboundId: f.inbound.Id}).Error; err != nil {
		t.Fatalf("direct grant: %v", err)
	}
	if err := f.gs.UpdateGroup(f.super, f.group.Id, "grp-pool", "", 1*groupGB, 0, 0); err != nil {
		t.Fatalf("UpdateGroup: %v", err)
	}
	if _, err := f.createViaFunnel(t, f.reseller, "direct-one@x", f.inbound.Id, 10*groupGB); err != nil {
		t.Fatalf("direct create: %v", err)
	}
	if r := f.groupClientRow(t, "direct-one@x"); r != nil {
		t.Errorf("direct creation recorded a pool row: %+v", r)
	}
	if _, count, err := f.gs.PoolUsage(f.group.Id); err != nil || count != 0 {
		t.Errorf("pool count = %d, %v; want 0", count, err)
	}
	picker, err := f.gs.PickerFor(f.reseller)
	if err != nil {
		t.Fatalf("PickerFor: %v", err)
	}
	if len(picker) != 0 {
		t.Errorf("picker = %+v; want empty once the inbound is directly granted", picker)
	}
	only, err := f.gs.GroupOnlyInboundIds(f.reseller)
	if err != nil || only[f.inbound.Id] {
		t.Errorf("group-only set = %v, %v; want inbound not group-only", only, err)
	}
}

// --- freeze / unfreeze -----------------------------------------------------------------

func seedGroupAccounts(t *testing.T) *groupFixture {
	t.Helper()
	f := seedGroupFixture(t)
	seedLiveClient(t, f.inbound, "live@x", true, 0)
	// Second client starts disabled: append to settings + own record/mapping/traffic.
	db := database.GetDB()
	ib := &model.Inbound{}
	if err := db.Where("id = ?", f.inbound.Id).First(ib).Error; err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(ib.Settings), &root); err != nil {
		t.Fatal(err)
	}
	root["clients"] = append(root["clients"].([]any), map[string]any{
		"id": "uuid-off@x", "email": "off@x", "enable": false,
	})
	raw, _ := json.Marshal(root)
	if err := db.Model(&model.Inbound{}).Where("id = ?", f.inbound.Id).Update("settings", string(raw)).Error; err != nil {
		t.Fatal(err)
	}
	rec := &model.ClientRecord{Email: "off@x", SubID: "sub-off@x", Enable: false, TotalGB: 10 * groupGB}
	if err := db.Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: f.inbound.Id}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&xray.ClientTraffic{InboundId: f.inbound.Id, Email: "off@x", Enable: false}).Error; err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"live@x", "off@x"} {
		if err := f.gs.RecordGroupClient(f.group.Id, f.admin.Id, email); err != nil {
			t.Fatalf("RecordGroupClient %s: %v", email, err)
		}
	}
	return f
}

func TestGroupFreezeUnfreezeRestoresExactStates(t *testing.T) {
	f := seedGroupAccounts(t)

	if err := f.gs.Freeze(f.super, f.group.Id); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	if entryEnabled(t, f.inbound.Id, "live@x") {
		t.Error("live client still enabled after freeze")
	}
	if entryEnabled(t, f.inbound.Id, "off@x") {
		t.Error("pre-disabled client enabled by freeze")
	}
	var states []model.GroupFreezeState
	if err := database.GetDB().Model(&model.GroupFreezeState{}).
		Where("group_id = ?", f.group.Id).Find(&states).Error; err != nil {
		t.Fatalf("read freeze states: %v", err)
	}
	if len(states) != 2 {
		t.Fatalf("freeze states = %d; want 2 (one per client/inbound)", len(states))
	}
	// The global record follows the membership switch.
	rec := &model.ClientRecord{}
	if err := database.GetDB().Where("email = ?", "live@x").First(rec).Error; err != nil {
		t.Fatal(err)
	}
	if rec.Enable {
		t.Error("live client's record still enabled after freeze")
	}

	// Freezing again must not re-snapshot the frozen state.
	if err := f.gs.Freeze(f.super, f.group.Id); err != nil {
		t.Fatalf("second Freeze: %v", err)
	}
	var states2 int64
	database.GetDB().Model(&model.GroupFreezeState{}).Where("group_id = ?", f.group.Id).Count(&states2)
	if states2 != 2 {
		t.Errorf("freeze states after double freeze = %d; want 2 (no re-snapshot)", states2)
	}

	if err := f.gs.Unfreeze(f.super, f.group.Id); err != nil {
		t.Fatalf("Unfreeze: %v", err)
	}
	if !entryEnabled(t, f.inbound.Id, "live@x") {
		t.Error("live client not restored by unfreeze")
	}
	if entryEnabled(t, f.inbound.Id, "off@x") {
		t.Error("pre-disabled client was switched on by unfreeze")
	}
	var left int64
	database.GetDB().Model(&model.GroupFreezeState{}).Where("group_id = ?", f.group.Id).Count(&left)
	if left != 0 {
		t.Errorf("freeze states left = %d; want 0 after unfreeze", left)
	}
}

// --- pool cutoff ---------------------------------------------------------------------------

func TestGroupPoolCutoffDisablesAndRestores(t *testing.T) {
	f := seedGroupAccounts(t)
	db := database.GetDB()
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", "live@x").
		Update("up", 50*groupGB).Error; err != nil {
		t.Fatalf("set usage: %v", err)
	}
	if err := f.gs.UpdateGroup(f.super, f.group.Id, "grp-pool", "", 10*groupGB, 0, 0); err != nil {
		t.Fatalf("UpdateGroup cap: %v", err)
	}
	if err := f.gs.EvaluateGroupCutoffs(nil); err != nil {
		t.Fatalf("EvaluateGroupCutoffs: %v", err)
	}
	if entryEnabled(t, f.inbound.Id, "live@x") {
		t.Error("pool-exhausted client still enabled after cutoff")
	}
	g, err := f.gs.GetGroup(f.group.Id)
	if err != nil {
		t.Fatal(err)
	}
	if !g.CutoffActive || !strings.Contains(g.CutoffClients, "live@x") || strings.Contains(g.CutoffClients, "off@x") {
		t.Errorf("cutoff bookkeeping = active:%v clients:%q; want exactly {live@x}", g.CutoffActive, g.CutoffClients)
	}
	// Raising the cap restores exactly the cutoff set.
	if err := f.gs.UpdateGroup(f.super, f.group.Id, "grp-pool", "", 100*groupGB, 0, 0); err != nil {
		t.Fatalf("UpdateGroup raise: %v", err)
	}
	if err := f.gs.EvaluateGroupCutoffs(nil); err != nil {
		t.Fatalf("EvaluateGroupCutoffs restore: %v", err)
	}
	if !entryEnabled(t, f.inbound.Id, "live@x") {
		t.Error("client not restored after the cap was raised")
	}
	if entryEnabled(t, f.inbound.Id, "off@x") {
		t.Error("client that was off before the cutoff got switched on")
	}
	g2, _ := f.gs.GetGroup(f.group.Id)
	if g2.CutoffActive {
		t.Error("cutoff still active after restore")
	}
}

// --- transfer ---------------------------------------------------------------------------------

func TestGroupTransferMovesRightsOnly(t *testing.T) {
	f := seedGroupFixture(t)
	db := database.GetDB()
	seedLiveClient(t, f.inbound, "keep@x", true, 7*groupGB)
	if err := f.gs.RecordGroupClient(f.group.Id, f.reseller.Id, "keep@x"); err != nil {
		t.Fatalf("RecordGroupClient: %v", err)
	}
	usageBefore, countBefore, err := f.gs.PoolUsage(f.group.Id)
	if err != nil {
		t.Fatalf("PoolUsage before: %v", err)
	}
	if usageBefore != 7*groupGB || countBefore != 1 {
		t.Fatalf("pool before = %d/%d; want %d/1", usageBefore, countBefore, 7*groupGB)
	}

	if err := f.gs.Transfer(f.super, f.group.Id, f.reseller.Id, f.admin.Id); err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	usageAfter, countAfter, err := f.gs.PoolUsage(f.group.Id)
	if err != nil {
		t.Fatalf("PoolUsage after: %v", err)
	}
	if usageAfter != usageBefore || countAfter != countBefore {
		t.Errorf("pool changed across transfer: %d/%d -> %d/%d", usageBefore, countBefore, usageAfter, countAfter)
	}
	row := f.groupClientRow(t, "keep@x")
	if row == nil || row.UserId != f.reseller.Id {
		t.Errorf("group client row after transfer = %+v; want creator unchanged", row)
	}
	if p, _ := f.gs.PickerFor(f.reseller); len(p) != 0 {
		t.Errorf("old assignee picker = %+v; want empty after transfer", p)
	}
	if p, _ := f.gs.PickerFor(f.admin); len(p) != 1 {
		t.Errorf("new assignee picker = %+v; want the group inbound", p)
	}
	var hist int64
	db.Model(&model.ResellerTransaction{}).
		Where("type = ? AND reseller_user_id = ?", "group_transfer", f.admin.Id).Count(&hist)
	if hist != 1 {
		t.Errorf("transfer history rows = %d; want 1", hist)
	}
	// The new assignee can create through the group; the old one cannot.
	if _, err := f.createViaFunnel(t, f.admin, "new-by-admin@x", f.inbound.Id, 1*groupGB); err != nil {
		t.Errorf("new assignee create: %v", err)
	}
	if r := f.groupClientRow(t, "new-by-admin@x"); r == nil || r.UserId != f.admin.Id {
		t.Errorf("new assignee's group row = %+v; want creator = admin", r)
	}
	if _, err := f.createViaFunnel(t, f.reseller, "old-try@x", f.inbound.Id, 1*groupGB); !errors.Is(err, ErrInboundNotGranted) {
		t.Errorf("old assignee create err = %v; want ErrInboundNotGranted", err)
	}
	// Transferring from someone who no longer holds it is refused.
	if err := f.gs.Transfer(f.super, f.group.Id, f.reseller.Id, f.admin.Id); !errors.Is(err, ErrGroupNotAssigned) {
		t.Errorf("stale transfer err = %v; want ErrGroupNotAssigned", err)
	}
	// Transfer target must be an existing non-super user.
	if err := f.gs.Transfer(f.super, f.group.Id, f.admin.Id, f.super.Id); err == nil {
		t.Errorf("transfer to super admin must be refused")
	}
	if err := f.gs.Transfer(f.super, f.group.Id, f.admin.Id, 99999); err == nil {
		t.Errorf("transfer to nonexistent user must be refused")
	}
}

// --- membership removal / group deletion ---------------------------------------------------------

func TestGroupMembershipRemovalAndDeleteKeepClients(t *testing.T) {
	f := seedGroupFixture(t)
	db := database.GetDB()
	seedLiveClient(t, f.inbound, "stay@x", true, 3*groupGB)
	if err := f.gs.RecordGroupClient(f.group.Id, f.reseller.Id, "stay@x"); err != nil {
		t.Fatalf("RecordGroupClient: %v", err)
	}

	// Removing the inbound from the group: the client keeps counting (it
	// still exists and works), but the group no longer grants the inbound.
	if err := f.gs.SetGroupInbounds(f.super, f.group.Id, []GroupInboundInput{}); err != nil {
		t.Fatalf("SetGroupInbounds empty: %v", err)
	}
	if _, count, err := f.gs.PoolUsage(f.group.Id); err != nil || count != 1 {
		t.Errorf("pool count after membership removal = %d, %v; want 1 (client untouched)", count, err)
	}
	ok, err := f.gs.CanAccessInboundEffective(f.reseller, f.inbound.Id)
	if err != nil {
		t.Fatalf("CanAccessInboundEffective: %v", err)
	}
	if ok {
		t.Error("reseller still reaches the inbound after its removal from the group")
	}
	if g, err := f.gs.CheckGroupCreate(f.reseller, f.inbound.Id, 1*groupGB); err != nil || g != nil {
		t.Errorf("CheckGroupCreate after removal = %v, %v; want no group", g, err)
	}

	// Deleting the group deletes no clients: the account and its traffic
	// survive; only the pool bookkeeping goes.
	if err := f.gs.DeleteGroup(f.super, f.group.Id); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	var traffics int64
	db.Model(&xray.ClientTraffic{}).Where("email = ?", "stay@x").Count(&traffics)
	if traffics != 1 {
		t.Error("client traffic row was deleted with the group")
	}
	var records int64
	db.Model(&model.ClientRecord{}).Where("email = ?", "stay@x").Count(&records)
	if records != 1 {
		t.Error("client record was deleted with the group")
	}
	if r := f.groupClientRow(t, "stay@x"); r != nil {
		t.Errorf("pool row survived group deletion: %+v", r)
	}
}
