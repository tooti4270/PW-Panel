package service

// §7b unit proofs: sub-reseller carve-out math, template-only matrix,
// branding link generation.

import (
	"errors"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

func TestSubResellerCarveAdjustSettle(t *testing.T) {
	svc, _, parent := setupResellerTest(t)
	db := database.GetDB()
	// Allow subs on the parent (allowance is 10GB from the fixture).
	if err := db.Model(&model.ResellerProfile{}).Where("user_id = ?", parent.Id).
		Update("allow_sub_resellers", true).Error; err != nil {
		t.Fatal(err)
	}
	parentUser := &model.User{}
	if err := db.Where("id = ?", parent.Id).First(parentUser).Error; err != nil {
		t.Fatal(err)
	}
	before, _ := svc.ProfileFor(parent.Id)
	if got := AvailableBytes(*before); got != 10*oneGB {
		t.Fatalf("parent available before = %d", got)
	}
	view, err := svc.CreateSubReseller(parentUser, SubSpec{Username: "sub-a", Password: "pw-sub-123456"}, 1*oneGB)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := svc.ProfileFor(parent.Id)
	if got := AvailableBytes(*after); got != 9*oneGB {
		t.Fatalf("parent available after 1GB grant = %d, want 9GB", got)
	}
	subP, _ := svc.ProfileFor(view.User.Id)
	if subP.AllowanceBytes != 1*oneGB || subP.ParentId != parent.Id || subP.CreatedBy != before.CreatedBy {
		t.Fatalf("sub profile wrong: %+v", subP)
	}
	// Sub creates a client: charged to the SUB, never the parent.
	subUser := &model.User{}
	if err := db.Where("id = ?", view.User.Id).First(subUser).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PrepareClientCreate(subUser, "subc@example.test", 1, client(oneGB/2)); err != nil {
		t.Fatal(err)
	}
	subAfter, _ := svc.ProfileFor(view.User.Id)
	if subAfter.SpentBytes != oneGB/2 {
		t.Fatalf("sub spent = %d, want %d", subAfter.SpentBytes, oneGB/2)
	}
	parentAfterSale, _ := svc.ProfileFor(parent.Id)
	if parentAfterSale.SpentBytes != after.SpentBytes {
		t.Fatalf("parent was charged for sub sale: %d -> %d", after.SpentBytes, parentAfterSale.SpentBytes)
	}
	// A sub can never create a sub.
	if _, err := svc.CreateSubReseller(subUser, SubSpec{Username: "sub-b", Password: "pw-sub-123456"}, oneGB); !errors.Is(err, ErrSubNesting) {
		t.Fatalf("sub-create-sub err = %v, want ErrSubNesting", err)
	}
	// Adjust +0.5GB carves more; close is refused while the sub owns a client.
	if err := svc.AdjustSub(parentUser, view.User.Id, oneGB/2); err != nil {
		t.Fatal(err)
	}
	p2, _ := svc.ProfileFor(parent.Id)
	if got := AvailableBytes(*p2); got != 9*oneGB-oneGB/2 {
		t.Fatalf("parent available after adjust = %d", got)
	}
	if err := svc.CloseSub(parentUser, view.User.Id); !errors.Is(err, ErrResellerHasClients) {
		t.Fatalf("close with clients err = %v", err)
	}
	// Settle math on a fresh, clientless sub: unused returns to the parent.
	v2, err := svc.CreateSubReseller(parentUser, SubSpec{Username: "sub-c", Password: "pw-sub-123456"}, 2*oneGB)
	if err != nil {
		t.Fatal(err)
	}
	pre, _ := svc.ProfileFor(parent.Id)
	if err := svc.CloseSub(parentUser, v2.User.Id); err != nil {
		t.Fatal(err)
	}
	post, _ := svc.ProfileFor(parent.Id)
	if post.SpentBytes != pre.SpentBytes-2*oneGB {
		t.Fatalf("settle: parent spent %d -> %d, want -2GB", pre.SpentBytes, post.SpentBytes)
	}
}

func TestTemplateOnlyMatrix(t *testing.T) {
	svc, super, reseller := setupResellerTest(t)
	db := database.GetDB()
	tpl, err := svc.CreateTemplate(super, model.AccountTemplate{Name: "t-2gb-30d", TotalGB: 2 * oneGB, DurationDays: 30}, []int{1})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AssignTemplate(super, reseller.Id, tpl.Id, true); err != nil {
		t.Fatal(err)
	}
	profile, _ := svc.ProfileFor(reseller.Id)
	// Free-form refused in template-only mode.
	profile.TemplateOnly = true
	if _, err := svc.ApplyTemplateForCreate(profile, 0, []int{1}, &model.Client{}); !errors.Is(err, ErrTemplateRequired) {
		t.Fatalf("no template err = %v", err)
	}
	// Unassigned template refused.
	if _, err := svc.ApplyTemplateForCreate(profile, 9999, []int{1}, &model.Client{}); !errors.Is(err, ErrTemplateNotAssigned) {
		t.Fatalf("unassigned err = %v", err)
	}
	// Wrong inbound refused.
	if _, err := svc.ApplyTemplateForCreate(profile, tpl.Id, []int{77}, &model.Client{}); !errors.Is(err, ErrTemplateInbound) {
		t.Fatalf("inbound err = %v", err)
	}
	// On-template accepted and shapes the client.
	cl := model.Client{TotalGB: 999}
	got, err := svc.ApplyTemplateForCreate(profile, tpl.Id, []int{1}, &cl)
	if err != nil || got == nil || cl.TotalGB != 2*oneGB || cl.ExpiryTime <= 0 {
		t.Fatalf("on-template: tpl=%v cl=%+v err=%v", got, cl, err)
	}
	// Through the real funnel: off-template (no templateId) refused, on-template charged at template volume.
	if err := db.Model(&model.ResellerProfile{}).Where("user_id = ?", reseller.Id).Update("template_only", true).Error; err != nil {
		t.Fatal(err)
	}
	rUser := &model.User{}
	if err := db.Where("id = ?", reseller.Id).First(rUser).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PrepareClientCreateFor(rUser, "off@example.test", []int{1}, client(oneGB)); !errors.Is(err, ErrTemplateRequired) {
		t.Fatalf("funnel off-template err = %v", err)
	}
	onCl := client(12345)
	onCl.TemplateId = tpl.Id
	ticket, err := svc.PrepareClientCreateForT(rUser, "on@example.test", []int{1}, &onCl)
	if err != nil {
		t.Fatal(err)
	}
	if onCl.TotalGB != 2*oneGB || ticket.Quote.DeltaSpent != 2*oneGB {
		t.Fatalf("funnel on-template: client=%d delta=%d", onCl.TotalGB, ticket.Quote.DeltaSpent)
	}
	_ = svc.Rollback(ticket)
}

func TestBrandingLinkGeneration(t *testing.T) {
	svc, _, reseller := setupResellerTest(t)
	db := database.GetDB()
	if err := db.Model(&model.ResellerProfile{}).Where("user_id = ?", reseller.Id).
		Updates(map[string]any{"sub_domain": "brand.example.test:8443", "sub_title": "Brand", "support_url": "https://help.example.test"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PrepareClientCreate(reseller, "brandc@example.test", 1, client(oneGB)); err != nil {
		t.Fatal(err)
	}
	InvalidateBranding("brandc@example.test")
	got := svc.SubLinkForClient("https://panel.example.test:2053/sub/abc123", "brandc@example.test")
	want := "https://brand.example.test:8443/sub/abc123"
	if got != want {
		t.Fatalf("branded link = %q, want %q", got, want)
	}
	b := svc.BrandingForEmail("brandc@example.test")
	if b.SubTitle != "Brand" || b.SupportUrl != "https://help.example.test" {
		t.Fatalf("branding = %+v", b)
	}
	// House client: link untouched.
	if got := svc.SubLinkForClient("https://panel.example.test/sub/x", "nobody@example.test"); got != "https://panel.example.test/sub/x" {
		t.Fatalf("house link changed: %q", got)
	}
	if got := ApplyBrandingToLink("https://h.test/sub/x", Branding{SubDomain: "https://evil.test/path"}); got != "https://h.test/sub/x" {
		t.Fatalf("scheme/path domain must be rejected, got %q", got)
	}
}
