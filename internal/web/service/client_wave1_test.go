package service

import (
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// Wave-1 clients: RevokeSubscription, AutoDeleteExpiredClients and the
// match-case / whole-word search modes.

func TestRevokeSubscriptionRotatesToken(t *testing.T) {
	setupBulkDB(t)
	svc := &ClientService{}
	inboundSvc := &InboundService{}

	clients := []model.Client{
		{Email: "revoke@x", ID: "11111111-1111-1111-1111-111111111111", SubID: "oldtoken12345678", Enable: true},
	}
	ib := mkInboundStream(t, 30011, model.VLESS, clientsSettings(t, clients), realityStream)
	if err := svc.SyncInbound(nil, ib.Id, clients); err != nil {
		t.Fatalf("seed: %v", err)
	}

	newSubID, _, err := svc.RevokeSubscription(inboundSvc, "revoke@x")
	if err != nil {
		t.Fatalf("RevokeSubscription: %v", err)
	}
	if newSubID == "" || newSubID == "oldtoken12345678" {
		t.Fatalf("expected a fresh subId, got %q", newSubID)
	}
	rec, err := svc.GetRecordByEmail(nil, "revoke@x")
	if err != nil {
		t.Fatalf("GetRecordByEmail: %v", err)
	}
	if rec.SubID != newSubID {
		t.Fatalf("record subId = %q, want %q", rec.SubID, newSubID)
	}
	// The old token must no longer resolve to any client.
	olds, err := svc.GetRecordsBySubID("oldtoken12345678")
	if err != nil {
		t.Fatalf("GetRecordsBySubID(old): %v", err)
	}
	if len(olds) != 0 {
		t.Fatalf("old subId still resolves to %d client(s)", len(olds))
	}
	news, err := svc.GetRecordsBySubID(newSubID)
	if err != nil {
		t.Fatalf("GetRecordsBySubID(new): %v", err)
	}
	if len(news) != 1 || news[0].Email != "revoke@x" {
		t.Fatalf("new subId resolves to %v, want revoke@x only", news)
	}
	// The inbound settings JSON carries the new token too. (Reload the
	// inbound first: GetClients parses the passed object's Settings, and
	// the seeded ib still holds the pre-revoke settings string.)
	freshIb, err := inboundSvc.GetInbound(ib.Id)
	if err != nil {
		t.Fatalf("GetInbound: %v", err)
	}
	ibClients, err := inboundSvc.GetClients(freshIb)
	if err != nil {
		t.Fatalf("GetClients: %v", err)
	}
	if len(ibClients) != 1 || ibClients[0].SubID != newSubID {
		t.Fatalf("inbound settings subId = %+v, want %q", ibClients, newSubID)
	}
}

func TestAutoDeleteExpiredClients(t *testing.T) {
	setupBulkDB(t)
	svc := &ClientService{}
	inboundSvc := &InboundService{}

	now := time.Now().UnixMilli()
	day := int64(24 * 60 * 60 * 1000)
	clients := []model.Client{
		// Expired 10 days ago, auto-delete after 7 → must be deleted.
		{Email: "gone@x", ID: "11111111-1111-1111-1111-111111111111", SubID: "gone", Enable: true, ExpiryTime: now - 10*day, AutoDeleteDays: 7},
		// Expired 3 days ago, auto-delete after 7 → kept.
		{Email: "recent@x", ID: "22222222-2222-2222-2222-222222222222", SubID: "recent", Enable: true, ExpiryTime: now - 3*day, AutoDeleteDays: 7},
		// Expired long ago but auto-delete off → kept.
		{Email: "off@x", ID: "33333333-3333-3333-3333-333333333333", SubID: "off", Enable: true, ExpiryTime: now - 90*day},
		// Never expires → kept even with a delay set.
		{Email: "forever@x", ID: "44444444-4444-4444-4444-444444444444", SubID: "forever", Enable: true, AutoDeleteDays: 1},
	}
	ib := mkInboundStream(t, 30012, model.VLESS, clientsSettings(t, clients), realityStream)
	if err := svc.SyncInbound(nil, ib.Id, clients); err != nil {
		t.Fatalf("seed: %v", err)
	}

	deleted, _, err := svc.AutoDeleteExpiredClients(inboundSvc)
	if err != nil {
		t.Fatalf("AutoDeleteExpiredClients: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	if _, err := svc.GetRecordByEmail(nil, "gone@x"); err == nil {
		t.Fatalf("gone@x still present after auto-delete")
	}
	for _, email := range []string{"recent@x", "off@x", "forever@x"} {
		if _, err := svc.GetRecordByEmail(nil, email); err != nil {
			t.Fatalf("%s should have been kept: %v", email, err)
		}
	}
	// Idempotent: a second run deletes nothing.
	deleted, _, err = svc.AutoDeleteExpiredClients(inboundSvc)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("second run deleted = %d, want 0", deleted)
	}
}

func TestClientSearchCondModes(t *testing.T) {
	setupBulkDB(t)
	svc := &ClientService{}

	clients := []model.Client{
		{Email: "Alpha@x", ID: "11111111-1111-1111-1111-111111111111", SubID: "s1", Enable: true},
		{Email: "alpha-two@x", ID: "22222222-2222-2222-2222-222222222222", SubID: "s2", Enable: true},
		{Email: "betaalpha@x", ID: "33333333-3333-3333-3333-333333333333", SubID: "s3", Enable: true},
	}
	ib := mkInboundStream(t, 30013, model.VLESS, clientsSettings(t, clients), realityStream)
	if err := svc.SyncInbound(nil, ib.Id, clients); err != nil {
		t.Fatalf("seed: %v", err)
	}
	_ = database.GetDB()

	settingSvc := &SettingService{}
	search := func(params ClientPageParams) []string {
		params.Page = 1
		params.PageSize = 50
		resp, err := svc.ListPaged(&InboundService{}, settingSvc, params)
		if err != nil {
			t.Fatalf("ListPaged(%+v): %v", params, err)
		}
		var out []string
		for _, r := range resp.Items {
			out = append(out, r.Email)
		}
		return out
	}
	contains := func(list []string, email string) bool {
		for _, e := range list {
			if e == email {
				return true
			}
		}
		return false
	}

	// Default mode: case-insensitive contains — all three match "alpha".
	if got := search(ClientPageParams{Search: "alpha"}); len(got) != 3 {
		t.Fatalf("default search = %v, want 3 rows", got)
	}
	// Match case: only the exactly-cased row matches "Alpha" as a
	// contains-search on the email's first segment… "Alpha" appears in
	// Alpha@x only (alpha-two and betaalpha are lower-case).
	if got := search(ClientPageParams{Search: "Alpha", MatchCase: true}); len(got) != 1 || got[0] != "Alpha@x" {
		t.Fatalf("match-case search = %v, want [Alpha@x]", got)
	}
	// Whole word (case-insensitive): "alpha" is a whole word in
	// alpha-two@x (bounded by '-') but not in Alpha@x (bounded by '@' —
	// also a boundary, so it matches) — betaalpha@x must NOT match
	// because the needle is glued to "beta".
	got := search(ClientPageParams{Search: "alpha", MatchWhole: true})
	if contains(got, "betaalpha@x") {
		t.Fatalf("whole-word search matched betaalpha@x: %v", got)
	}
	if !contains(got, "alpha-two@x") || !contains(got, "Alpha@x") {
		t.Fatalf("whole-word search = %v, want alpha-two@x and Alpha@x", got)
	}
	// Match case + whole word: only Alpha@x.
	if got := search(ClientPageParams{Search: "Alpha", MatchCase: true, MatchWhole: true}); len(got) != 1 || got[0] != "Alpha@x" {
		t.Fatalf("match-case+whole search = %v, want [Alpha@x]", got)
	}
}
