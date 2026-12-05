package panel

// §7b per-user key proofs: owner resolution, role inheritance, instant
// revocation, legacy ownerless back-compat.

import (
	"path/filepath"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

func TestPersonalKeyOwnerResolutionAndRevocation(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "test.db"))
	db := database.GetDB()
	svc := ApiTokenService{}
	us := UserService{}
	first, err := us.GetFirstUser()
	if err != nil {
		t.Fatal(err)
	}
	// A second (reseller-shaped) user.
	other := &model.User{Username: "key-owner", Password: "x", IsReseller: true, Enable: true}
	if err := db.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	view, err := svc.CreateForUser(other.Id, "owner-key", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if view.Token == "" || view.Prefix == "" {
		t.Fatal("plaintext/prefix missing at creation")
	}
	// List shows metadata only.
	list, err := svc.ListForUser(other.Id)
	if err != nil || len(list) != 1 || list[0].Token != "" || list[0].UserId != other.Id {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	row, ok := svc.MatchToken(view.Token)
	if !ok {
		t.Fatal("fresh key does not match")
	}
	owner, ok := svc.ResolveOwner(row)
	if !ok || owner.Id != other.Id || !owner.IsReseller {
		t.Fatalf("owner resolution = %+v ok=%v (role must be inherited)", owner, ok)
	}
	if owner.Id == first.Id {
		t.Fatal("personal key resolved to first user")
	}
	// Last-used stamped.
	again, _ := svc.ListForUser(other.Id)
	if again[0].LastUsedAt <= 0 {
		t.Fatal("lastUsedAt not stamped on auth")
	}
	// Revocation is instant.
	if err := svc.DeleteForUser(other.Id, row.Id); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.MatchToken(view.Token); ok {
		t.Fatal("revoked key still matches")
	}
	// Disable also kills instantly; and another user cannot revoke it.
	v2, err := svc.CreateForUser(other.Id, "owner-key-2", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	row2, _ := svc.MatchToken(v2.Token)
	if err := svc.DeleteForUser(first.Id, row2.Id); err == nil {
		t.Fatal("foreign revoke succeeded")
	}
	if err := svc.SetEnabledForUser(other.Id, row2.Id, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.MatchToken(v2.Token); ok {
		t.Fatal("disabled key still matches")
	}
	// Disabled owner: key dies.
	v3, err := svc.CreateForUser(other.Id, "owner-key-3", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.User{}).Where("id = ?", other.Id).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	row3, ok := svc.MatchToken(v3.Token)
	if !ok {
		t.Fatal("match should succeed at token layer")
	}
	if _, ok := svc.ResolveOwner(row3); ok {
		t.Fatal("disabled owner's key resolved")
	}
	// Legacy ownerless token resolves to the first user.
	legacy, err := svc.Create("legacy-panel-token", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	lrow, ok := svc.MatchToken(legacy.Token)
	if !ok || lrow.UserId != 0 {
		t.Fatalf("legacy row = %+v ok=%v", lrow, ok)
	}
	lowner, ok := svc.ResolveOwner(lrow)
	if !ok || lowner.Id != first.Id {
		t.Fatalf("legacy owner = %+v ok=%v, want first user %d", lowner, ok, first.Id)
	}
}
