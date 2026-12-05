package service

// §7a money-math + IDOR/security suite. Ported in spirit from the fork's
// reseller_test.go / reseller_caps_test.go / reseller_silo_test.go /
// reseller_security_test.go / reseller_cutoff_test.go, against v3's models.

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func setupResellerTest(t *testing.T) (*ResellerService, *model.User, *model.User) {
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
	admin := &AdminService{}
	ru, err := admin.CreateAdmin(super, AdminInput{Username: "reseller-a", Password: "pw-a-123456", IsReseller: true})
	if err != nil {
		t.Fatal(err)
	}
	// Fund + grant inbound 1.
	svc := &ResellerService{}
	if err := db.Model(&model.ResellerProfile{}).Where("user_id = ?", ru.Id).
		Updates(map[string]any{"allowance_bytes": 10 * oneGB}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.SetGrants(ru.Id, []int{1}); err != nil {
		t.Fatal(err)
	}
	reseller := &model.User{}
	if err := db.Where("id = ?", ru.Id).First(reseller).Error; err != nil {
		t.Fatal(err)
	}
	return svc, super, reseller
}

func client(total int64) model.Client {
	return model.Client{Email: "c1@example.test", TotalGB: total, Enable: true}
}

func TestQuoteCreateExactAndCaps(t *testing.T) {
	p := model.ResellerProfile{AllowanceBytes: 10 * oneGB}
	q, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB})
	if err != nil || q.DeltaSpent != 3*oneGB || q.NewCharged != 3*oneGB || q.RawDeltaSpent != 3*oneGB {
		t.Fatalf("create quote: %+v err=%v", q, err)
	}
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 11 * oneGB}); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("over-balance create must refuse, got %v", err)
	}
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 0}); !errors.Is(err, ErrUnlimitedAccount) {
		t.Fatalf("unlimited account from limited wallet must refuse, got %v", err)
	}
	p.MinCreateGB, p.MaxCreateGB = 2, 5
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: oneGB}); !errors.Is(err, ErrBelowMinCreate) {
		t.Fatalf("below min create: %v", err)
	}
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 6 * oneGB}); !errors.Is(err, ErrAboveMaxCreate) {
		t.Fatalf("above max create: %v", err)
	}
	p.MaxSpeedKBs = 100
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB, HasSpeed: true, SpeedDown: 200}); !errors.Is(err, ErrSpeedOverCap) {
		t.Fatalf("speed over cap: %v", err)
	}
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB, HasSpeed: true, SpeedDown: 0}); !errors.Is(err, ErrSpeedOverCap) {
		t.Fatalf("explicit unlimited speed under a cap must refuse: %v", err)
	}
	p.MaxIPCount = 3
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB, LimitIP: 0}); !errors.Is(err, ErrIPOverCap) {
		t.Fatalf("unlimited IPs under a cap must refuse: %v", err)
	}
}

func TestQuoteUpdateDeductNeverRefundsConsumed(t *testing.T) {
	p := model.ResellerProfile{AllowanceBytes: 10 * oneGB}
	// Charged 10, consumed 4, deduct to 5 → new charged = max(5, consumed 4)=5, refund 5.
	q, err := Quote(QuoteInput{Profile: p, OldTotal: 10 * oneGB, NewTotal: 5 * oneGB, OldCharged: 10 * oneGB, Consumed: 4 * oneGB})
	if err != nil || q.DeltaSpent != -5*oneGB || q.NewCharged != 5*oneGB {
		t.Fatalf("deduct: %+v err=%v", q, err)
	}
	// Consumed 8, deduct to 5 → charged stays 8, refund only 2.
	q, err = Quote(QuoteInput{Profile: p, OldTotal: 10 * oneGB, NewTotal: 5 * oneGB, OldCharged: 10 * oneGB, Consumed: 8 * oneGB})
	if err != nil || q.DeltaSpent != -2*oneGB || q.NewCharged != 8*oneGB {
		t.Fatalf("deduct past consumption: %+v err=%v", q, err)
	}
	// Top-up below MinAddGB refused.
	p.MinAddGB = 2
	if _, err := Quote(QuoteInput{Profile: p, OldTotal: 5 * oneGB, NewTotal: 6 * oneGB, OldCharged: 5 * oneGB}); !errors.Is(err, ErrBelowMinAdd) {
		t.Fatalf("below min add: %v", err)
	}
}

func TestQuoteResetIsAPurchase(t *testing.T) {
	p := model.ResellerProfile{AllowanceBytes: 10 * oneGB, SpentBytes: 9 * oneGB}
	if _, err := Quote(QuoteInput{Profile: p, Reset: true, ClearedBytes: 2 * oneGB, OldCharged: 5 * oneGB}); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("reset beyond balance must refuse: %v", err)
	}
	q, err := Quote(QuoteInput{Profile: p, Reset: true, ClearedBytes: oneGB, OldCharged: 5 * oneGB})
	if err != nil || q.DeltaSpent != oneGB || q.NewCharged != 6*oneGB {
		t.Fatalf("reset quote: %+v err=%v", q, err)
	}
}

func TestQuoteSiloCeilAndHardBucket(t *testing.T) {
	silo := &model.ResellerSilo{AllowanceBytes: 10 * oneGB, Coefficient: 1.5}
	p := model.ResellerProfile{Unlimited: true} // Unlimited must NOT bypass a silo
	q, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB, Silo: silo})
	want := int64(3*oneGB) * 3 / 2 // ceil(3GB * 1.5) exact here
	if err != nil || q.DeltaSpent != want || q.RawDeltaSpent != 3*oneGB {
		t.Fatalf("silo quote: %+v err=%v want delta %d", q, err, want)
	}
	// Ceil rounding: 1 byte at coeff 0.5 → 1 unit.
	q, err = Quote(QuoteInput{Profile: p, Create: true, NewTotal: 1, Silo: &model.ResellerSilo{AllowanceBytes: 100, Coefficient: 0.5}})
	if err != nil || q.DeltaSpent != 1 {
		t.Fatalf("ceil rounding: %+v err=%v", q, err)
	}
	// Exhausted silo refuses even for an unlimited reseller.
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: oneGB, Silo: &model.ResellerSilo{AllowanceBytes: oneGB, SpentBytes: oneGB, Coefficient: 1}}); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("exhausted silo must refuse: %v", err)
	}
}

func TestQuoteDaysPerGB(t *testing.T) {
	p := model.ResellerProfile{AllowanceBytes: 100 * oneGB, DaysPerGB: 2}
	now := time.Now().UnixMilli()
	q, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB, NowMillis: now})
	if err != nil || !q.ForceExpiry {
		t.Fatalf("daysPerGB must force expiry: %+v err=%v", q, err)
	}
	want := now + 6*24*60*60*1000 // 3 GB × 2 days
	if q.ExpiryTime != want {
		t.Fatalf("expiry = %d, want %d", q.ExpiryTime, want)
	}
}

func TestChargeExactlyOnceAndRollback(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	ticket, err := svc.PrepareClientCreate(reseller, "c1@example.test", 1, client(3*oneGB))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := svc.ProfileFor(reseller.Id)
	if p.SpentBytes != 3*oneGB {
		t.Fatalf("spent = %d, want 3GB", p.SpentBytes)
	}
	// Sale row written exactly once with the money snapshot rule applied.
	var sales int64
	database.GetDB().Model(&model.ResellerTransaction{}).
		Where("reseller_user_id = ? AND type = ?", reseller.Id, "sale").Count(&sales)
	if sales != 1 {
		t.Fatalf("sale rows = %d, want 1", sales)
	}
	if err := svc.Rollback(ticket); err != nil {
		t.Fatal(err)
	}
	p, _ = svc.ProfileFor(reseller.Id)
	if p.SpentBytes != 0 {
		t.Fatalf("after rollback spent = %d, want 0", p.SpentBytes)
	}
	if n, _ := svc.ActiveClientCount(reseller.Id); n != 0 {
		t.Fatalf("after rollback ledger rows = %d, want 0", n)
	}
	database.GetDB().Model(&model.ResellerTransaction{}).
		Where("reseller_user_id = ? AND type = ?", reseller.Id, "sale").Count(&sales)
	if sales != 0 {
		t.Fatalf("sale rows after rollback = %d, want 0", sales)
	}
}

func TestCreateRefusalsLeaveNoCharge(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	// Non-granted inbound.
	if _, err := svc.PrepareClientCreate(reseller, "x@example.test", 99, client(oneGB)); !errors.Is(err, ErrInboundNotGranted) {
		t.Fatalf("non-granted inbound: %v", err)
	}
	// Over balance.
	if _, err := svc.PrepareClientCreate(reseller, "x@example.test", 1, client(50*oneGB)); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("over balance: %v", err)
	}
	p, _ := svc.ProfileFor(reseller.Id)
	if p.SpentBytes != 0 {
		t.Fatalf("refusals charged %d bytes", p.SpentBytes)
	}
	if n, _ := svc.ActiveClientCount(reseller.Id); n != 0 {
		t.Fatalf("refusals left %d ledger rows", n)
	}
	// MaxClients cap.
	database.GetDB().Model(&model.ResellerProfile{}).Where("user_id = ?", reseller.Id).Update("max_clients", 1)
	if _, err := svc.PrepareClientCreate(reseller, "a@example.test", 1, client(oneGB)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PrepareClientCreate(reseller, "b@example.test", 1, client(oneGB)); !errors.Is(err, ErrTooManyClients) {
		t.Fatalf("max clients: %v", err)
	}
}

func TestIDORForeignClientLooksNonexistent(t *testing.T) {
	svc, super, resellerA := setupResellerTest(t)
	admin := &AdminService{}
	ub, err := admin.CreateAdmin(super, AdminInput{Username: "reseller-b", Password: "pw-b-123456", IsReseller: true})
	if err != nil {
		t.Fatal(err)
	}
	resellerB := &model.User{}
	database.GetDB().Where("id = ?", ub.Id).First(resellerB)

	if _, err := svc.PrepareClientCreate(resellerA, "owned@example.test", 1, client(2*oneGB)); err != nil {
		t.Fatal(err)
	}
	old := model.ClientRecord{Email: "owned@example.test", TotalGB: 2 * oneGB}
	// B updating A's client: the error must be the plain not-found error.
	_, errB := svc.PrepareClientUpdate(resellerB, "owned@example.test", old, client(3*oneGB))
	_, errNone := svc.PrepareClientUpdate(resellerB, "ghost@example.test", old, client(3*oneGB))
	if !errors.Is(errB, ErrClientNotOwned) || !errors.Is(errNone, ErrClientNotOwned) || errB.Error() != errNone.Error() {
		t.Fatalf("foreign vs nonexistent must be identical: %v vs %v", errB, errNone)
	}
	// B resetting A's client: same.
	if _, err := svc.PrepareClientReset(resellerB, "owned@example.test", oneGB); !errors.Is(err, ErrClientNotOwned) {
		t.Fatalf("foreign reset: %v", err)
	}
	// PrepareBulk silently drops foreign emails.
	scoped, _, err := svc.PrepareBulk(resellerB, []string{"owned@example.test"}, oneGB)
	if err != nil || len(scoped) != 0 {
		t.Fatalf("bulk scope: %v %v", scoped, err)
	}
	// A's balance untouched by all of B's attempts.
	p, _ := svc.ProfileFor(resellerA.Id)
	if p.SpentBytes != 2*oneGB {
		t.Fatalf("A spent = %d after B's attempts, want 2GB", p.SpentBytes)
	}
}

func TestDeleteRefundWindow(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	db := database.GetDB()
	if _, err := svc.PrepareClientCreate(reseller, "d1@example.test", 1, client(4*oneGB)); err != nil {
		t.Fatal(err)
	}
	// Simulate 1 GB consumed.
	if err := db.Create(&xray.ClientTraffic{Email: "d1@example.test", Up: oneGB}).Error; err != nil {
		t.Fatal(err)
	}
	// Ordinary delete: refund only the unused 3 GB.
	if err := svc.RefundDeleted(0, "d1@example.test", oneGB); err != nil {
		t.Fatal(err)
	}
	p, _ := svc.ProfileFor(reseller.Id)
	if p.SpentBytes != oneGB {
		t.Fatalf("spent after delete = %d, want 1GB (consumed stays burned)", p.SpentBytes)
	}
	// Delete-credit window: consumption within DeleteCreditBytes → full refund.
	db.Model(&model.ResellerProfile{}).Where("user_id = ?", reseller.Id).
		Update("delete_credit_bytes", 2*oneGB)
	if _, err := svc.PrepareClientCreate(reseller, "d2@example.test", 1, client(4*oneGB)); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: "d2@example.test", Down: oneGB}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.RefundDeleted(0, "d2@example.test", oneGB); err != nil {
		t.Fatal(err)
	}
	p, _ = svc.ProfileFor(reseller.Id)
	if p.SpentBytes != oneGB {
		t.Fatalf("spent after credit-window delete = %d, want 1GB (full 4GB credited)", p.SpentBytes)
	}
}

func TestCutoffAndRestoreExactness(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	db := database.GetDB()
	if _, err := svc.PrepareClientCreate(reseller, "live@example.test", 1, client(oneGB)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PrepareClientCreate(reseller, "off@example.test", 1, client(oneGB)); err != nil {
		t.Fatal(err)
	}
	// One client record live, one already off.
	db.Create(&model.ClientRecord{Email: "live@example.test", TotalGB: oneGB, Enable: true})
	db.Create(&model.ClientRecord{Email: "off@example.test", TotalGB: oneGB, Enable: true})
	// GORM's default:true on Enable swallows a false at Create; flip it after.
	db.Model(&model.ClientRecord{}).Where("email = ?", "off@example.test").Update("enable", false)
	// Drain the wallet to zero available.
	db.Model(&model.ResellerProfile{}).Where("user_id = ?", reseller.Id).
		Update("allowance_bytes", 2*oneGB) // spent is 2GB → available 0
	changed, err := svc.EvaluateCutoffFor(reseller.Id, nil)
	if err != nil || !changed {
		t.Fatalf("cutoff: changed=%v err=%v", changed, err)
	}
	p, _ := svc.ProfileFor(reseller.Id)
	if !p.AutoDisabled || p.AutoDisabledReason != "exhausted" || p.CutoffClients != `["live@example.test"]` {
		t.Fatalf("cutoff bookkeeping: %+v", p)
	}
	u := &model.User{}
	db.Where("id = ?", reseller.Id).First(u)
	if u.Enable {
		t.Fatalf("cutoff must disable the login")
	}
	rec := &model.ClientRecord{}
	db.Where("email = ?", "live@example.test").First(rec)
	if rec.Enable {
		t.Fatalf("cutoff must disable the live client")
	}
	// Recharge → exact restore: live client back on, the already-off one stays off.
	if err := svc.Recharge(1, reseller.Id, 5*oneGB); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EvaluateCutoffFor(reseller.Id, nil); err != nil {
		t.Fatal(err)
	}
	recLive := &model.ClientRecord{}
	db.Where("email = ?", "live@example.test").First(recLive)
	if !recLive.Enable {
		t.Fatalf("restore must re-enable the cut client")
	}
	recOff := &model.ClientRecord{}
	db.Where("email = ?", "off@example.test").First(recOff)
	if recOff.Enable {
		t.Fatalf("restore must NOT re-enable a client that was already off")
	}
	db.Where("id = ?", reseller.Id).First(u)
	if !u.Enable {
		t.Fatalf("restore must re-enable the login (it was on at cutoff)")
	}
}

func TestAdminRules(t *testing.T) {
	_, super, reseller := setupResellerTest(t)
	admin := &AdminService{}
	// A reseller cannot manage admins.
	if _, err := admin.CreateAdmin(reseller, AdminInput{Username: "x1", Password: "pw-123456"}); !errors.Is(err, ErrOnlySuperAdmin) {
		t.Fatalf("reseller managing admins: %v", err)
	}
	// Super admin cannot be disabled or deleted.
	enable := false
	if err := admin.UpdateAdmin(super, super.Id, AdminInput{Enable: &enable}); !errors.Is(err, ErrSuperAdminImmutable) {
		t.Fatalf("disable super: %v", err)
	}
	if err := admin.DeleteAdmin(super, super.Id); !errors.Is(err, ErrSuperAdminImmutable) {
		t.Fatalf("delete super: %v", err)
	}
	// Profiles CRUD + scope resolution.
	prof, err := admin.CreateProfile(super, ProfileInput{Name: "own-only", Permissions: []string{"accessInbounds", "createClient"}, ClientScope: "own"})
	if err != nil {
		t.Fatal(err)
	}
	u2, err := admin.CreateAdmin(super, AdminInput{Username: "scoped", Password: "pw-123456", ProfileId: prof.Id})
	if err != nil {
		t.Fatal(err)
	}
	fetched := &model.User{}
	database.GetDB().Where("id = ?", u2.Id).First(fetched)
	ResolveProfile(fetched)
	if fetched.ClientScope() != model.ClientScopeOwn {
		t.Fatalf("scope = %s, want own", fetched.ClientScope())
	}
	if !fetched.Can(model.PermCreateClient) || fetched.Can(model.PermPanelSettings) {
		t.Fatalf("profile mask not applied: %v", fetched.EffectivePermissions().Slugs())
	}
	// Reseller role: stored mask ignored, derived mask only.
	if reseller.Can(model.PermPanelSettings) || !reseller.Can(model.PermCreateClient) {
		t.Fatalf("reseller derived mask wrong")
	}
}

func TestSiloPinning(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	db := database.GetDB()
	admin := &model.User{}
	db.Order("id ASC").First(admin)
	silo := model.ResellerSilo{ResellerId: reseller.Id, InboundId: 1, AllowanceBytes: 10 * oneGB, Coefficient: 2}
	if err := svc.UpsertSilo(admin, silo); err != nil {
		t.Fatal(err)
	}
	ticket, err := svc.PrepareClientCreate(reseller, "s1@example.test", 1, client(2*oneGB))
	if err != nil {
		t.Fatal(err)
	}
	if ticket.SiloId == 0 {
		t.Fatalf("create on a silo inbound must pin the silo")
	}
	row, _ := svc.LedgerRow("s1@example.test")
	if row.SiloId != ticket.SiloId || row.ChargedBytes != 4*oneGB {
		t.Fatalf("ledger: %+v", row)
	}
	// Global wallet untouched; silo spent moved by charged units.
	p, _ := svc.ProfileFor(reseller.Id)
	if p.SpentBytes != 0 {
		t.Fatalf("global spent = %d, want 0 (silo routed)", p.SpentBytes)
	}
	silos, _ := svc.ListSilos(reseller.Id)
	if len(silos) != 1 || silos[0].SpentBytes != 4*oneGB {
		t.Fatalf("silo spent: %+v", silos)
	}
	// Later update keeps routing to the pinned silo.
	old := model.ClientRecord{Email: "s1@example.test", TotalGB: 2 * oneGB}
	if _, err := svc.PrepareClientUpdate(reseller, "s1@example.test", old, client(3*oneGB)); err != nil {
		t.Fatal(err)
	}
	silos, _ = svc.ListSilos(reseller.Id)
	if silos[0].SpentBytes != 6*oneGB {
		t.Fatalf("silo spent after update = %d, want 6GB units", silos[0].SpentBytes)
	}
}

func TestLowBalanceCrossingWritesHistory(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	db := database.GetDB()
	db.Model(&model.ResellerProfile{}).Where("user_id = ?", reseller.Id).
		Updates(map[string]any{"allowance_bytes": 10 * oneGB, "low_balance_percent": 50})
	// Spend 6 GB → available 40% < 50% threshold: crossing row appears once.
	if _, err := svc.PrepareClientCreate(reseller, "lb@example.test", 1, client(6*oneGB)); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.ResellerTransaction{}).
		Where("reseller_user_id = ? AND type = ?", reseller.Id, "low_balance").Count(&n)
	if n != 1 {
		t.Fatalf("low_balance rows = %d, want 1", n)
	}
	p, _ := svc.ProfileFor(reseller.Id)
	if !LowBalance(*p) {
		t.Fatalf("badge predicate must be true below threshold")
	}
}

func TestMoneySnapshotNeverGates(t *testing.T) {
	p := model.ResellerProfile{PricingEnabled: true, PricePerGB: 2.5}
	if got := MoneyFor(p, 4*oneGB); got != 10 {
		t.Fatalf("money = %v, want 10", got)
	}
	p.PricingEnabled = false
	if got := MoneyFor(p, 4*oneGB); got != 0 {
		t.Fatalf("pricing off must snapshot 0, got %v", got)
	}
}
