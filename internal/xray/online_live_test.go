package xray

import "testing"

// §10 online precision: the live-connection set is unioned into the
// local online view and leaves wholesale on the next poll; delta-only
// entries prune under the short live grace while it is fed.
func TestLiveOnlineSet(t *testing.T) {
	p := &Process{&process{}}
	p.SetLiveOnlineClients([]string{"a@test", "b@test"}, true)
	got := p.GetLocalOnlineClients()
	if len(got) != 2 {
		t.Fatalf("live set = %v; want 2 entries", got)
	}
	// A delta-active email joins the view.
	p.RefreshLocalOnline([]string{"c@test"}, nil, 100_000, 20_000)
	got = p.GetLocalOnlineClients()
	if len(got) != 3 {
		t.Fatalf("union = %v; want 3 entries", got)
	}
	// 7s later (past the 6s live delta grace, within the 20s grace):
	// the delta-only entry is gone, the live set remains.
	p.RefreshLocalOnline(nil, nil, 107_000, 20_000)
	got = p.GetLocalOnlineClients()
	if len(got) != 2 {
		t.Fatalf("after delta prune = %v; want the 2 live entries", got)
	}
	// Disconnect: the next poll's live set no longer names b@test.
	p.SetLiveOnlineClients([]string{"a@test"}, true)
	got = p.GetLocalOnlineClients()
	if len(got) != 1 || got[0] != "a@test" {
		t.Fatalf("after disconnect = %v; want [a@test]", got)
	}
	// Live mode off (core without the API): full grace restored.
	p.SetLiveOnlineClients(nil, false)
	p.RefreshLocalOnline([]string{"d@test"}, nil, 200_000, 20_000)
	p.RefreshLocalOnline(nil, nil, 207_000, 20_000)
	got = p.GetLocalOnlineClients()
	found := false
	for _, e := range got {
		if e == "d@test" {
			found = true
		}
	}
	if !found {
		t.Fatalf("delta entry pruned too early without live mode: %v", got)
	}
}
