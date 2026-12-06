package service

// OpenVPN Phase 4 proofs (service layer): the emergency volume is
// priced by the same Quote as normal volume, grants land on the
// traffic row only, and the add-on's idempotency marker lives in the
// reseller ledger.

import (
	"errors"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func TestQuoteEmergencyCreateAndAddon(t *testing.T) {
	p := model.ResellerProfile{AllowanceBytes: 10 * oneGB}
	// Create: 3GB normal + 2GB emergency charges 5GB combined.
	q, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB, EmergencyBytes: 2 * oneGB})
	if err != nil || q.DeltaSpent != 5*oneGB || q.NewCharged != 5*oneGB || q.RawDeltaSpent != 5*oneGB {
		t.Fatalf("create+emergency quote: %+v err=%v", q, err)
	}
	// Combined charge over balance refuses even when each pool alone fits.
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: 6 * oneGB, EmergencyBytes: 6 * oneGB}); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("combined over-balance must refuse, got %v", err)
	}
	// Min/max-create judge the account quota only: a 1GB account with
	// a 1GB emergency pool passes a 2GB max-create cap.
	p2 := model.ResellerProfile{AllowanceBytes: 10 * oneGB, MaxCreateGB: 2}
	if _, err := Quote(QuoteInput{Profile: p2, Create: true, NewTotal: oneGB, EmergencyBytes: oneGB}); err != nil {
		t.Fatalf("emergency must not trip max-create: %v", err)
	}
	// Add-on shape: totals unchanged, emergency increase charged as an add.
	q, err = Quote(QuoteInput{Profile: p, OldTotal: 3 * oneGB, NewTotal: 3 * oneGB, OldCharged: 3 * oneGB, EmergencyBytes: oneGB})
	if err != nil || q.DeltaSpent != oneGB || q.NewCharged != 4*oneGB || q.RawDeltaSpent != oneGB {
		t.Fatalf("addon quote: %+v err=%v", q, err)
	}
	// Min-add judges the emergency add too.
	p3 := model.ResellerProfile{AllowanceBytes: 10 * oneGB, MinAddGB: 2}
	if _, err := Quote(QuoteInput{Profile: p3, OldTotal: 3 * oneGB, NewTotal: 3 * oneGB, OldCharged: 3 * oneGB, EmergencyBytes: oneGB}); !errors.Is(err, ErrBelowMinAdd) {
		t.Fatalf("addon below min-add must refuse, got %v", err)
	}
	// Negative emergency is invalid.
	if _, err := Quote(QuoteInput{Profile: p, Create: true, NewTotal: oneGB, EmergencyBytes: -1}); !errors.Is(err, ErrInvalidQuota) {
		t.Fatalf("negative emergency must refuse, got %v", err)
	}
	// Zero emergency reproduces the pre-Phase-4 quotes exactly.
	q, err = Quote(QuoteInput{Profile: p, Create: true, NewTotal: 3 * oneGB})
	if err != nil || q.DeltaSpent != 3*oneGB {
		t.Fatalf("plain create quote drifted: %+v err=%v", q, err)
	}
}

func TestEmergencyAddonFlowAndIdempotency(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	db := database.GetDB()
	email := "emg@example.test"
	// A reseller-owned client with a traffic row (as a create leaves).
	if _, err := svc.PrepareClientCreate(reseller, email, 1, client(2*oneGB)); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientRecord{Email: email, TotalGB: 2 * oneGB, Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: email, Enable: true, Total: 2 * oneGB}).Error; err != nil {
		t.Fatal(err)
	}
	// Add-on of 1GB: charged exactly once, quota grows by exactly 1GB.
	ticket, err := svc.PrepareEmergencyAddon(reseller, email, oneGB)
	if err != nil {
		t.Fatal(err)
	}
	if !ticket.Active || ticket.Quote.DeltaSpent != oneGB {
		t.Fatalf("addon ticket: %+v", ticket)
	}
	newQuota, err := AddEmergencyQuota(email, oneGB)
	if err != nil || newQuota != oneGB {
		t.Fatalf("quota after addon = %d err=%v", newQuota, err)
	}
	if err := svc.RecordEmergencyAddon(reseller.Id, email, oneGB, "order-42"); err != nil {
		t.Fatal(err)
	}
	prof, _ := svc.ProfileFor(reseller.Id)
	if prof.SpentBytes != 3*oneGB { // 2GB create + 1GB add-on
		t.Fatalf("spent = %d, want 3GB", prof.SpentBytes)
	}
	// The same idempotency key now reads as granted.
	granted, err := svc.EmergencyAddonGranted(reseller.Id, email, "order-42")
	if err != nil || !granted {
		t.Fatalf("granted = %v err=%v", granted, err)
	}
	// A different key / different client does not.
	if granted, _ := svc.EmergencyAddonGranted(reseller.Id, email, "order-43"); granted {
		t.Fatal("unknown key reported granted")
	}
	if granted, _ := svc.EmergencyAddonGranted(reseller.Id, "other@example.test", "order-42"); granted {
		t.Fatal("key leaked across clients")
	}
	// Rollback of a second ticket restores the wallet exactly.
	ticket2, err := svc.PrepareEmergencyAddon(reseller, email, oneGB)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Rollback(ticket2); err != nil {
		t.Fatal(err)
	}
	prof, _ = svc.ProfileFor(reseller.Id)
	if prof.SpentBytes != 3*oneGB {
		t.Fatalf("spent after rollback = %d, want 3GB", prof.SpentBytes)
	}
	// SetEmergencyQuota is absolute and never touches used.
	if err := db.Model(xray.ClientTraffic{}).Where("email = ?", email).
		Update("emergency_used_bytes", 123).Error; err != nil {
		t.Fatal(err)
	}
	if err := SetEmergencyQuota(email, 5*oneGB); err != nil {
		t.Fatal(err)
	}
	quota, used, found := EmergencyQuotaOf(email)
	if !found || quota != 5*oneGB || used != 123 {
		t.Fatalf("quota=%d used=%d found=%v", quota, used, found)
	}
	// Unknown client: no traffic row.
	if err := SetEmergencyQuota("ghost@example.test", oneGB); !errors.Is(err, ErrEmergencyNoTraffic) {
		t.Fatalf("ghost set err = %v", err)
	}
	if _, err := AddEmergencyQuota("ghost@example.test", oneGB); !errors.Is(err, ErrEmergencyNoTraffic) {
		t.Fatalf("ghost add err = %v", err)
	}
	// A foreign reseller cannot buy add-ons for this client.
	_, other := setupResellerTest2(t, svc)
	if _, err := svc.PrepareEmergencyAddon(other, email, oneGB); !errors.Is(err, ErrClientNotOwned) {
		t.Fatalf("foreign addon err = %v", err)
	}
}

// setupResellerTest2 creates a second reseller in the same test DB.
func setupResellerTest2(t *testing.T, svc *ResellerService) (*model.User, *model.User) {
	t.Helper()
	db := database.GetDB()
	super := &model.User{}
	if err := db.Order("id ASC").First(super).Error; err != nil {
		t.Fatal(err)
	}
	admin := &AdminService{}
	ru, err := admin.CreateAdmin(super, AdminInput{Username: "reseller-b", Password: "pw-b-123456", IsReseller: true})
	if err != nil {
		t.Fatal(err)
	}
	other := &model.User{}
	if err := db.Where("id = ?", ru.Id).First(other).Error; err != nil {
		t.Fatal(err)
	}
	return super, other
}
