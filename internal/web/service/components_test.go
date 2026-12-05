package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/componentsbundle"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §4 registry tests: pins, seeding, install/remove lifecycle,
// dependents blocking, the bilingual gate, the download fallback.

func setupComponentTest(t *testing.T) string {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	binDir := t.TempDir()
	t.Setenv("PWPANEL_BIN_FOLDER", binDir)
	return binDir
}

func TestComponentRegistryPins(t *testing.T) {
	specs := componentSpecs()
	if len(specs) != 4 {
		t.Fatalf("registry has %d components, want 4", len(specs))
	}
	want := map[string]struct {
		pin  string
		size int64
	}{
		"singbox":     {"1.14.6", 74867149},
		"mieru":       {"3.40.0", 13115576},
		"trusttunnel": {"1.3.1", 19592528},
		"xray-legacy": {"26.4.17", 32927870},
	}
	for _, s := range specs {
		w, ok := want[s.name]
		if !ok {
			t.Fatalf("unexpected component %q", s.name)
		}
		if s.pin != w.pin {
			t.Errorf("%s pin = %s, want %s", s.name, s.pin, w.pin)
		}
		if s.sizeAMD64 != w.size {
			t.Errorf("%s sizeAMD64 = %d, want %d", s.name, s.sizeAMD64, w.size)
		}
	}
	if componentsbundle.SingboxVersion != "1.14.6" || componentsbundle.LegacyCoreVersion != "26.4.17" ||
		componentsbundle.NewCoreVersion != "26.11.9" {
		t.Fatal("componentsbundle pins drifted from the fork's")
	}
}

func waitComponentRun(t *testing.T) ComponentRunState {
	t.Helper()
	var cs ComponentService
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		st := cs.ComponentRunState()
		if st.Done && !st.Running {
			return st
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("component run did not finish")
	return ComponentRunState{}
}

func TestComponentInstallRemoveLifecycle(t *testing.T) {
	binDir := setupComponentTest(t)
	var cs ComponentService

	// Fresh state: nothing recorded, nothing on disk → empty set.
	if got := InstalledComponents(); len(got) != 0 {
		t.Fatalf("fresh InstalledComponents = %v, want empty", got)
	}
	if _, recorded := recordedComponents(); !recorded {
		t.Fatal("seeding must persist the (empty) set")
	}

	// Install mieru (small) from the embedded bundle.
	started, err := cs.StartComponentInstall("mieru")
	if err != nil || !started {
		t.Fatalf("install start: started=%v err=%v", started, err)
	}
	st := waitComponentRun(t)
	for _, step := range st.Steps {
		if !step.OK {
			t.Fatalf("install step failed: %+v", step)
		}
	}
	if !componentInstalled("mieru") {
		t.Fatal("mieru not installed after install run")
	}
	if _, err := os.Stat(filepath.Join(binDir, componentsbundle.MitaBinaryName())); err != nil {
		t.Fatal("mita binary missing in bin dir:", err)
	}
	// Catalog reports it installed with the probed/pinned version.
	found := false
	for _, opt := range cs.ComponentsCatalog() {
		if opt.Name == "mieru" {
			found = true
			if !opt.Installed || opt.Version != "3.40.0" {
				t.Fatalf("catalog mieru = %+v", opt)
			}
		}
	}
	if !found {
		t.Fatal("catalog lacks mieru")
	}
	// Double install is refused synchronously.
	if _, err := cs.StartComponentInstall("mieru"); err == nil {
		t.Fatal("second install of an installed component must be refused")
	}

	// Remove it; the recorded set must keep it removed (no disk seed
	// resurrection) even though this simulates a restart by re-reading.
	started, err = cs.StartComponentRemove("mieru")
	if err != nil || !started {
		t.Fatalf("remove start: started=%v err=%v", started, err)
	}
	waitComponentRun(t)
	if componentInstalled("mieru") {
		t.Fatal("mieru still installed after remove")
	}
	if got := InstalledComponents(); got["mieru"] {
		t.Fatal("removed component resurrected from disk seeding")
	}
	if _, err := os.Stat(filepath.Join(binDir, componentsbundle.MitaBinaryName())); !os.IsNotExist(err) {
		t.Fatal("mita binary still on disk after remove")
	}
}

func TestComponentRemoveBlockedByDependents(t *testing.T) {
	setupComponentTest(t)
	db := database.GetDB()
	ib := &model.Inbound{
		Remark:   "dep-snell",
		Protocol: model.Snell,
		Port:     31016,
		Enable:   true,
		Settings: `{"psk":"psk-test","obfsMode":"off"}`,
		Tag:      "inbound-31016",
	}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	deps := ComponentDependents("singbox")
	if len(deps) != 1 || deps[0].Id != ib.Id {
		t.Fatalf("dependents = %v, want the snell inbound", deps)
	}
	var cs ComponentService
	_, err := cs.StartComponentRemove("singbox")
	if err == nil || !strings.Contains(err.Error(), "dep-snell") {
		t.Fatalf("remove must be blocked naming the dependent, got: %v", err)
	}
	// mieru has no dependents in this fixture.
	if got := ComponentDependents("mieru"); len(got) != 0 {
		t.Fatalf("mieru dependents = %v, want none", got)
	}
}

func TestComponentGateBilingual(t *testing.T) {
	setupComponentTest(t)
	// Record the empty set (as a fresh panel would after seeding).
	if err := persistComponents(map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	cases := []*model.Inbound{
		{Protocol: model.ShadowTLS, Settings: `{}`},
		{Protocol: model.Snell, Settings: `{"psk":"x"}`},
		{Protocol: model.Mieru, Settings: `{}`},
		{Protocol: model.TrustTunnel, Settings: `{}`},
		{Protocol: model.VLESS, StreamSettings: `{"network":"quic","security":"tls"}`},
		{Protocol: model.VMESS, StreamSettings: `{"network":"http","security":"none"}`},
	}
	for _, ib := range cases {
		err := validateSidecarInbound(ib)
		if err == nil {
			t.Fatalf("protocol %s: gate did not fire", ib.Protocol)
		}
		if !strings.Contains(err.Error(), "component is not installed") ||
			!strings.Contains(err.Error(), "کامپوننت") {
			t.Fatalf("protocol %s: gate error is not the bilingual component-missing error: %v", ib.Protocol, err)
		}
	}
	// A plain core inbound is not gated.
	if err := validateSidecarInbound(&model.Inbound{Protocol: model.VLESS, StreamSettings: `{"network":"tcp","security":"tls"}`}); err != nil {
		t.Fatalf("plain vless must not be gated: %v", err)
	}
	// Shape rules fire independently of the gate.
	bad := &model.Inbound{Protocol: model.Shadowsocks, StreamSettings: `{"network":"quic","security":"tls"}`}
	if err := validateSidecarInbound(bad); err == nil || !strings.Contains(err.Error(), "only supports vless, vmess and trojan") {
		t.Fatalf("shadowsocks+quic must be shape-refused, got: %v", err)
	}
}

func TestComponentDownloadFallbackVerified(t *testing.T) {
	binDir := t.TempDir()
	payload := []byte("fake-mita-binary-for-test")
	sum := sha256.Sum256(payload)
	asset := "mita-linux-amd64"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/SHA256SUMS") {
			fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), asset)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/"+asset) {
			_, _ = w.Write(payload)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("PWPANEL_RELEASE_BASE", srv.URL)

	spec := componentSpecFor("mieru")
	sums, err := fetchReleaseSums(componentReleaseBase())
	if err != nil {
		t.Fatal(err)
	}
	if err := downloadComponentAsset(componentReleaseBase(), sums, spec.files[0], binDir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(binDir, spec.files[0].diskName))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded asset mismatch: %q %v", got, err)
	}

	// A corrupted sums entry must refuse and leave nothing behind.
	bad := map[string]string{asset: strings.Repeat("0", 64)}
	dir2 := t.TempDir()
	if err := downloadComponentAsset(componentReleaseBase(), bad, spec.files[0], dir2); err == nil {
		t.Fatal("sha256 mismatch must be refused")
	}
	if _, err := os.Stat(filepath.Join(dir2, spec.files[0].diskName)); !os.IsNotExist(err) {
		t.Fatal("mismatched download left a file behind")
	}
}

func TestUpdateXrayGated(t *testing.T) {
	var ss ServerService
	err := ss.UpdateXray("v26.12.0")
	if err == nil {
		t.Fatal("UpdateXray must be gated")
	}
	if !strings.Contains(err.Error(), "disabled") || !strings.Contains(err.Error(), "Core Settings") {
		t.Fatalf("gate message must be operator-facing and point at Core Settings: %v", err)
	}
}

func TestCoreCapRules(t *testing.T) {
	if !CoreSupportsMasque("26.11.9") {
		t.Fatal("26.11.9 must support MASQUE")
	}
	if CoreSupportsMasque("26.4.17") {
		t.Fatal("26.4.17 must NOT support MASQUE (arrived in 26.9.30)")
	}
	if CoreSupportsMasque("") {
		t.Fatal("unknown version must fail safe (no MASQUE)")
	}
	if !agentVersionAtLeast("agent-1.2.0", "1.2.0") || agentVersionAtLeast("agent-1.1.0", "1.2.0") {
		t.Fatal("agent version comparison wrong")
	}
}
