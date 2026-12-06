package service

import (
	"slices"
	"testing"
)

// The faithful Core page's catalog must carry the fork's rows in the
// fork's order, with the fork's titles/backends/descriptions — the
// page renders them verbatim.
func TestFaithfulCatalogShape(t *testing.T) {
	wantOrder := []string{
		"l2tp", "pptp", "openvpn", "openconnect", "sstp", "ikev2",
		"wgc", "awg", "gre", "mtproto", "ssh", "xray", "radius",
	}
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
	}
}

// In v3 the built-in set is xray + ssh + radius + mtproto (which rides
// Xray here); every daemon core is uninstalled, always.
func TestFaithfulInstalledSet(t *testing.T) {
	for _, name := range []string{"xray", "ssh", "radius", "mtproto"} {
		if !faithfulInstalled(name) {
			t.Errorf("%s should read installed (built-in)", name)
		}
	}
	for _, name := range []string{"l2tp", "pptp", "openvpn", "openconnect", "sstp", "ikev2", "wgc", "awg", "gre"} {
		if faithfulInstalled(name) {
			t.Errorf("%s should read not installed in v3", name)
		}
	}
	if faithfulInstalled("nosuch") {
		t.Error("unknown core must not read installed")
	}
}

// The shared-requirement graph is the fork's: L2TP shares strongSwan
// with IKEv2 and pppd/kernel-modules with PPTP.
func TestFaithfulSharers(t *testing.T) {
	if got := faithfulSharers("l2tp"); !slices.Equal(got, []string{"ikev2", "pptp"}) {
		t.Errorf("sharers(l2tp) = %v, want [ikev2 pptp]", got)
	}
	if got := faithfulSharers("ikev2"); !slices.Equal(got, []string{"l2tp"}) {
		t.Errorf("sharers(ikev2) = %v, want [l2tp]", got)
	}
	if got := faithfulSharers("pptp"); !slices.Equal(got, []string{"l2tp"}) {
		t.Errorf("sharers(pptp) = %v, want [l2tp]", got)
	}
	if got := faithfulSharers("openvpn"); got != nil {
		t.Errorf("sharers(openvpn) = %v, want nil (no host features)", got)
	}
	if got := faithfulSharers("xray"); got != nil {
		t.Errorf("sharers(xray) = %v, want nil (built-in)", got)
	}
}

// Status: the fork's card order, provisioned always true in v3, the
// derived cores (ipsec, radius) not_installed, and the missing list
// naming exactly the installable daemon cores.
func TestFaithfulStatusShape(t *testing.T) {
	var s CorePageService
	st := s.CorePageStatus()
	wantOrder := []string{
		"xray", "l2tp", "ipsec", "pptp", "openvpn", "openconnect",
		"sstp", "ikev2", "wgc", "awg", "gre", "mtproto", "ssh", "radius",
	}
	if len(st.Cores) != len(wantOrder) {
		t.Fatalf("status has %d cores, want %d", len(st.Cores), len(wantOrder))
	}
	for i, name := range wantOrder {
		if st.Cores[i].Name != name {
			t.Errorf("cores[%d] = %q, want %q", i, st.Cores[i].Name, name)
		}
	}
	if !st.Provisioned {
		t.Error("v3 status must read provisioned")
	}
	if st.RebootRequired {
		t.Error("no v3 run may require a reboot")
	}
	byName := map[string]FaithfulCoreStatus{}
	for _, c := range st.Cores {
		byName[c.Name] = c
	}
	for _, name := range []string{"ipsec", "radius", "l2tp", "ssh"} {
		if byName[name].State != "not_installed" {
			t.Errorf("%s state = %q, want not_installed", name, byName[name].State)
		}
		if byName[name].Detail != "not installed on this host" {
			t.Errorf("%s detail = %q, want the fork's default detail", name, byName[name].Detail)
		}
	}
	wantMissing := []string{"l2tp", "pptp", "openvpn", "openconnect", "sstp", "ikev2", "wgc", "awg", "gre"}
	if !slices.Equal(st.MissingProtocols, wantMissing) {
		t.Errorf("missing = %v, want %v", st.MissingProtocols, wantMissing)
	}
}

// Catalog options: builtins installed and excluded from conflicts;
// daemon cores not installed, with shares from the graph.
func TestFaithfulCatalogOptions(t *testing.T) {
	var s CorePageService
	opts := s.CorePageCatalog()
	if len(opts) != len(faithfulCatalog) {
		t.Fatalf("catalog options = %d, want %d", len(opts), len(faithfulCatalog))
	}
	for _, o := range opts {
		if o.Builtin && !o.Installed {
			t.Errorf("built-in %s must read installed", o.Name)
		}
		if o.Builtin && len(o.Conflicts) > 0 {
			t.Errorf("built-in %s must not carry conflicts", o.Name)
		}
	}
}

// Uninstall refuses synchronously for a core that is not installed —
// the fork's discipline, so no console opens on a run that never began.
func TestFaithfulUninstallRefusesNotInstalled(t *testing.T) {
	var s CorePageService
	if _, err := s.StartCorePageUninstall([]string{"l2tp"}, ""); err == nil {
		t.Error("uninstalling a not-installed core must refuse")
	}
	if _, err := s.StartCorePageUninstall(nil, ""); err == nil {
		t.Error("uninstalling an empty selection must refuse")
	}
}

// Selection filtering drops unknown and built-in names.
func TestValidFaithfulCores(t *testing.T) {
	got := validFaithfulCores([]string{"l2tp", "xray", "nosuch", "l2tp", "gre"})
	if !slices.Equal(got, []string{"l2tp", "gre"}) {
		t.Errorf("validFaithfulCores = %v, want [l2tp gre]", got)
	}
}
