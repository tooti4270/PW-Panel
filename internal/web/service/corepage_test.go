package service

import (
	"slices"
	"testing"
)

// After the wave-1 sweep the catalog carries only the cores that exist
// in this build: mtproto and xray, both built in.
func TestFaithfulCatalogShape(t *testing.T) {
	wantOrder := []string{"mtproto", "xray"}
	if len(faithfulCatalog) != len(wantOrder) {
		t.Fatalf("catalog has %d rows, want %d", len(faithfulCatalog), len(wantOrder))
	}
	for i, name := range wantOrder {
		if faithfulCatalog[i].name != name {
			t.Errorf("catalog[%d] = %q, want %q", i, faithfulCatalog[i].name, name)
		}
		if faithfulCatalog[i].title == "" || faithfulCatalog[i].backend == "" || faithfulCatalog[i].desc == "" {
			t.Errorf("catalog row %q is missing title/backend/desc", name)
		}
		if !faithfulCatalog[i].builtin {
			t.Errorf("catalog row %q must be built-in (no installable cores remain)", name)
		}
	}
}

// The removed daemon cores (and the SSH/RADIUS cards) must not come
// back: no catalog row, no spec.
func TestRemovedCoresStayGone(t *testing.T) {
	for _, name := range []string{
		"l2tp", "ipsec", "pptp", "openvpn", "openconnect", "sstp",
		"ikev2", "wgc", "awg", "gre", "ssh", "radius",
	} {
		if faithfulSpecFor(name) != nil {
			t.Errorf("removed core %q has a catalog spec again", name)
		}
	}
}

// Status: exactly the two real cores, in page order.
func TestFaithfulStatusShape(t *testing.T) {
	var s CorePageService
	st := s.CorePageStatus()
	wantOrder := []string{"xray", "mtproto"}
	if len(st.Cores) != len(wantOrder) {
		t.Fatalf("status has %d cores, want %d", len(st.Cores), len(wantOrder))
	}
	for i, name := range wantOrder {
		if st.Cores[i].Name != name {
			t.Errorf("cores[%d] = %q, want %q", i, st.Cores[i].Name, name)
		}
	}
	names := make([]string, 0, len(st.Cores))
	for _, c := range st.Cores {
		names = append(names, c.Name)
		if c.State == "not_installed" {
			t.Errorf("core %q must never read not_installed after the sweep", c.Name)
		}
	}
	if !slices.Contains(names, "xray") || !slices.Contains(names, "mtproto") {
		t.Errorf("status cores = %v, want xray + mtproto", names)
	}
}

// Control and logs refuse/empty for cores that do not exist here, and
// the two real cores are the only accepted names.
func TestCorePageControlScope(t *testing.T) {
	var s CorePageService
	if err := s.RestartCorePageCore("l2tp"); err == nil {
		t.Error("restarting a removed core must error")
	}
	if err := s.StopCorePageCore("openvpn"); err == nil {
		t.Error("stopping a removed core must error")
	}
	if got := s.CorePageLogs("gre"); got != "" {
		t.Errorf("logs for a removed core = %q, want empty", got)
	}
}
