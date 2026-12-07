package service

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func testOpenVPNInbound() *model.Inbound {
	return &model.Inbound{
		Id:       7,
		Tag:      "ovpn-in",
		Remark:   "test",
		Enable:   true,
		Protocol: model.OpenVPN,
		Port:     1194,
		Listen:   "0.0.0.0",
		Settings: `{"proto":"udp"}`,
	}
}

func TestRenderOpenVPNFiles(t *testing.T) {
	// Material persistence uses the real workdir machinery; point the
	// bin folder at a temp dir via the config env the codebase reads.
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	ib := testOpenVPNInbound()
	files, err := renderOpenVPNFiles(ib, "/srv/ovpn", "http://127.0.0.1:2053/openvpn/hook", mustMaterial(t))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(files["server.conf"])
	for _, want := range []string{
		"port 1194", "proto udp", "dev tun", "duplicate-cn",
		"verify-client-cert none", "username-as-common-name",
		"auth-user-pass-verify /srv/ovpn/auth.sh via-file",
		"client-connect /srv/ovpn/connect.sh",
		"client-disconnect /srv/ovpn/disconnect.sh",
		"management 127.0.0.1 39107",
		"tls-crypt /srv/ovpn/tc.key",
		"server 10.80.7.0 255.255.255.0",
		"dh none",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("server.conf missing %q:\n%s", want, conf)
		}
	}
	for _, name := range []string{"ca.crt", "ca.key", "server.crt", "server.key", "tc.key", "hook.env", "auth.sh", "connect.sh", "disconnect.sh"} {
		if len(files[name]) == 0 {
			t.Errorf("file %s missing/empty", name)
		}
	}
	if !strings.Contains(string(files["tc.key"]), "BEGIN OpenVPN Static key V1") {
		t.Error("tc.key is not an OpenVPN static key")
	}
	env := string(files["hook.env"])
	if !strings.Contains(env, "PANEL_HOOK_URL=http://127.0.0.1:2053/openvpn/hook") ||
		!strings.Contains(env, "OVPN_INBOUND_ID=7") || !strings.Contains(env, "OVPN_HOOK_SECRET=") {
		t.Errorf("hook.env malformed:\n%s", env)
	}
	auth := string(files["auth.sh"])
	if !strings.Contains(auth, "auth_failed_reason_file") || !strings.Contains(auth, "DENY") {
		t.Error("auth.sh lacks the deferred-auth reason plumbing")
	}
	// Node render (dir "") must reference basenames only.
	nodeFiles, err := renderOpenVPNFiles(ib, "", "https://panel.example.test/openvpn/hook", mustMaterial(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(nodeFiles["server.conf"]), "/srv/ovpn") {
		t.Error("node render leaked the local workdir into server.conf")
	}
	if !strings.Contains(string(nodeFiles["server.conf"]), "auth-user-pass-verify auth.sh via-file") {
		t.Error("node render should reference auth.sh by basename")
	}
}

func mustMaterial(t *testing.T) *openvpnMaterial {
	t.Helper()
	m, err := generateOpenVPNMaterial()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBuildOpenVPNClientConfigShape(t *testing.T) {
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	ib := testOpenVPNInbound()
	cfg, err := BuildOpenVPNClientConfig(ib, "203.0.113.10", model.Client{Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"client", "remote 203.0.113.10 1194", "auth-user-pass",
		"<ca>", "BEGIN CERTIFICATE", "<tls-crypt>", "BEGIN OpenVPN Static key V1",
		"remote-cert-tls server",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("client config missing %q:\n%s", want, cfg)
		}
	}
}

func TestEvaluateOpenVPNAuth(t *testing.T) {
	base := openVPNAuthFacts{Found: true, Attached: true, PasswordOK: true, Enabled: true}
	cases := []struct {
		name   string
		mutate func(*openVPNAuthFacts)
		allow  bool
		reason string
	}{
		{"happy", func(f *openVPNAuthFacts) {}, true, ""},
		{"unknown user", func(f *openVPNAuthFacts) { f.Found = false }, false, OvpnReasonBadCredentials},
		{"not attached", func(f *openVPNAuthFacts) { f.Attached = false }, false, OvpnReasonBadCredentials},
		{"wrong password", func(f *openVPNAuthFacts) { f.PasswordOK = false }, false, OvpnReasonBadCredentials},
		{"disabled", func(f *openVPNAuthFacts) { f.Enabled = false }, false, OvpnReasonDisabled},
		{"disabled with wrong password reports credentials", func(f *openVPNAuthFacts) {
			f.Enabled = false
			f.PasswordOK = false
		}, false, OvpnReasonBadCredentials},
		{"expired", func(f *openVPNAuthFacts) { f.Expired = true }, false, OvpnReasonExpired},
		{"exhausted", func(f *openVPNAuthFacts) { f.Exhausted = true }, false, OvpnReasonExhausted},
		{"cap reached", func(f *openVPNAuthFacts) { f.DeviceLimit = 1; f.LiveSessions = 1 }, false, OvpnReasonCap},
		{"cap not reached", func(f *openVPNAuthFacts) { f.DeviceLimit = 2; f.LiveSessions = 1 }, true, ""},
		{"zero limit is unlimited", func(f *openVPNAuthFacts) { f.DeviceLimit = 0; f.LiveSessions = 99 }, true, ""},
	}
	for _, tc := range cases {
		f := base
		tc.mutate(&f)
		allow, reason := evaluateOpenVPNAuth(f)
		if allow != tc.allow || reason != tc.reason {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", tc.name, allow, reason, tc.allow, tc.reason)
		}
	}
	// The cap reason is the exact string Ali specified.
	if OvpnReasonCap != "به سقف تعداد کاربر اشتراک خود رسیده‌اید؛ برای اضافه کردن کاربر با @AliPW2 در تماس باشید" {
		t.Errorf("cap reason drifted: %q", OvpnReasonCap)
	}
	// The exhausted reason keeps its meaning and carries the
	// renewal contact Ali ordered (2026-12-07).
	if OvpnReasonExhausted != "حجم اشتراک شما به پایان رسیده است؛ برای تمدید: @AliPW2" {
		t.Errorf("exhausted reason drifted: %q", OvpnReasonExhausted)
	}
}

func TestParseOpenVPNStatus(t *testing.T) {
	// The management `status` reply as OpenVPN 2.6 actually emits it
	// (captured on the staging rig, values neutralised): bare CSV
	// rows under headers, split across CLIENT LIST + ROUTING TABLE.
	out := "OpenVPN CLIENT LIST\n" +
		"Updated,2026-12-06 11:00:00\n" +
		"Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since\n" +
		"user@example.test,198.51.100.9:51234,12345,67890,2026-12-06 10:59:00\n" +
		"ROUTING TABLE\n" +
		"Virtual Address,Common Name,Real Address,Last Ref\n" +
		"10.80.7.2,user@example.test,198.51.100.9:51234,2026-12-06 10:59:30\n" +
		"GLOBAL STATS\n" +
		"Max bcast/mcast queue length,0\n" +
		"END\n"
	got := parseOpenVPNStatus(out)
	if len(got) != 1 {
		t.Fatalf("want 1 client, got %d (%+v)", len(got), got)
	}
	st := got[0]
	if st.Email != "user@example.test" || st.VirtualIP != "10.80.7.2" || st.Up != 12345 || st.Down != 67890 {
		t.Errorf("bad parse: %+v", st)
	}
	wantSince, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-06 10:59:00", time.Local)
	if st.ConnectedAt != wantSince.Unix() {
		t.Errorf("connectedAt: got %d, want %d", st.ConnectedAt, wantSince.Unix())
	}
	// Long layout: virtual address + epoch carried on the client row.
	long := "OpenVPN CLIENT LIST\n" +
		"Updated,2026-12-06 11:00:00\n" +
		"Common Name,Real Address,Virtual Address,Bytes Received,Bytes Sent,Connected Since,Connected Since (time_t)\n" +
		"long@example.test,198.51.100.9:40000,10.80.7.9,111,222,2026-12-06 10:00:00,1790000000\n" +
		"ROUTING TABLE\n" +
		"Virtual Address,Common Name,Real Address,Last Ref\n" +
		"GLOBAL STATS\nEND\n"
	got = parseOpenVPNStatus(long)
	if len(got) != 1 || got[0].VirtualIP != "10.80.7.9" || got[0].Up != 111 || got[0].Down != 222 || got[0].ConnectedAt != 1790000000 {
		t.Errorf("long layout parse failed: %+v", got)
	}
	if got := parseOpenVPNStatus(""); len(got) != 0 {
		t.Errorf("empty status should parse to no clients, got %+v", got)
	}
}

func TestOpenVPNSessionRegistryLifecycle(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))
	db := database.GetDB()
	if err := db.AutoMigrate(&model.OpenVPNSession{}); err != nil {
		t.Fatal(err)
	}
	email := "cap@example.test"
	if n := CountLiveOpenVPNSessions(email); n != 0 {
		t.Fatalf("empty registry counts %d", n)
	}
	// Connect: one session, counted.
	RecordOpenVPNSessionConnect(7, 0, email, "10.80.7.2", "198.51.100.9", time.Now().Unix())
	if n := CountLiveOpenVPNSessions(email); n != 1 {
		t.Fatalf("after connect counts %d, want 1", n)
	}
	// duplicate-cn: a second simultaneous session (other virtual IP).
	RecordOpenVPNSessionConnect(7, 0, email, "10.80.7.3", "198.51.100.9", time.Now().Unix())
	if n := CountLiveOpenVPNSessions(email); n != 2 {
		t.Fatalf("after second connect counts %d, want 2", n)
	}
	// Refresh of the same session must not double-count.
	RecordOpenVPNSessionConnect(7, 0, email, "10.80.7.3", "198.51.100.9", time.Now().Unix())
	if n := CountLiveOpenVPNSessions(email); n != 2 {
		t.Fatalf("after refresh counts %d, want 2", n)
	}
	// Clean disconnect frees exactly its slot.
	RecordOpenVPNSessionDisconnect(7, email, "10.80.7.2")
	if n := CountLiveOpenVPNSessions(email); n != 1 {
		t.Fatalf("after disconnect counts %d, want 1", n)
	}
	// Abrupt death: backdate last-seen past the timeout; the slot must
	// free itself with no manual cleanup.
	stale := time.Now().Add(-OpenVPNSessionTimeout - time.Minute).Unix()
	if err := db.Model(&model.OpenVPNSession{}).Where("email = ?", email).
		Update("last_seen", stale).Error; err != nil {
		t.Fatal(err)
	}
	if n := CountLiveOpenVPNSessions(email); n != 0 {
		t.Fatalf("after expiry counts %d, want 0", n)
	}
	rows, err := ListOpenVPNSessions(7)
	if err != nil || len(rows) != 0 {
		t.Fatalf("registry not empty after expiry: %v %+v", err, rows)
	}
}

// --- Phase 2: emergency window gate -------------------------------------------

func TestEvaluateOpenVPNAuthEmergencyGate(t *testing.T) {
	base := openVPNAuthFacts{Found: true, Attached: true, PasswordOK: true, Enabled: true, InWindow: true}
	cases := []struct {
		name   string
		mutate func(*openVPNAuthFacts)
		allow  bool
		reason string
	}{
		{"in window with emergency volume", func(f *openVPNAuthFacts) { f.EmergencyRemaining = 1024 }, true, ""},
		{"in window without emergency volume", func(f *openVPNAuthFacts) { f.EmergencyRemaining = 0 }, false, OvpnReasonEmergency},
		{"in window, emergency ran out mid-window", func(f *openVPNAuthFacts) { f.EmergencyRemaining = -5 }, false, OvpnReasonEmergency},
		{"in window: normal exhaustion does not block emergency volume", func(f *openVPNAuthFacts) {
			f.EmergencyRemaining = 1024
			f.Exhausted = true
		}, true, ""},
		{"in window: cap still applies after the emergency gate", func(f *openVPNAuthFacts) {
			f.EmergencyRemaining = 1024
			f.DeviceLimit = 1
			f.LiveSessions = 1
		}, false, OvpnReasonCap},
		{"in window: expired still reports expired", func(f *openVPNAuthFacts) {
			f.EmergencyRemaining = 1024
			f.Expired = true
		}, false, OvpnReasonExpired},
		{"outside window: emergency balance is irrelevant", func(f *openVPNAuthFacts) {
			f.InWindow = false
			f.EmergencyRemaining = 0
		}, true, ""},
		{"outside window: normal exhaustion still denies", func(f *openVPNAuthFacts) {
			f.InWindow = false
			f.EmergencyRemaining = 1024
			f.Exhausted = true
		}, false, OvpnReasonExhausted},
	}
	for _, tc := range cases {
		f := base
		tc.mutate(&f)
		allow, reason := evaluateOpenVPNAuth(f)
		if allow != tc.allow || reason != tc.reason {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", tc.name, allow, reason, tc.allow, tc.reason)
		}
	}
	if OvpnReasonEmergency != "حجم اضطراری شما تموم شده است؛ برای تمدید: @AliPW2" {
		t.Errorf("emergency reason drifted: %q", OvpnReasonEmergency)
	}
}

// --- Depletion disable: the reason names the pool that ran dry ----------------

// A client the panel switched off because a pool ran out must hear
// "volume finished" (with the renewal contact), not «غیرفعال است» —
// while a client switched off by hand with volume remaining keeps
// the plain disabled reason (Ali's order, 2026-12-07).
func TestEvaluateOpenVPNAuthDepletionDisable(t *testing.T) {
	base := openVPNAuthFacts{Found: true, Attached: true, PasswordOK: true, Enabled: false}
	cases := []struct {
		name   string
		mutate func(*openVPNAuthFacts)
		reason string
	}{
		{"manual disable with volume remaining", func(f *openVPNAuthFacts) {}, OvpnReasonDisabled},
		{"disable for expiry only stays disabled", func(f *openVPNAuthFacts) {
			f.Expired = true
		}, OvpnReasonDisabled},
		{"depletion disable: own quota spent", func(f *openVPNAuthFacts) {
			f.Exhausted = true
		}, OvpnReasonExhausted},
		{"depletion disable inside window, emergency pool empty: emergency names it", func(f *openVPNAuthFacts) {
			f.Exhausted = true
			f.InWindow = true
			f.EmergencyRemaining = 0
		}, OvpnReasonEmergency},
		{"depletion disable inside window, emergency volume remains: normal pool names it", func(f *openVPNAuthFacts) {
			f.Exhausted = true
			f.InWindow = true
			f.EmergencyRemaining = 1024
		}, OvpnReasonExhausted},
		{"group pool cutoff disable", func(f *openVPNAuthFacts) {
			f.GroupPoolCutoff = true
		}, OvpnReasonExhausted},
		{"group cutoff inside window, emergency pool empty: emergency names it", func(f *openVPNAuthFacts) {
			f.GroupPoolCutoff = true
			f.InWindow = true
			f.EmergencyRemaining = 0
		}, OvpnReasonEmergency},
		{"group cutoff inside window, emergency volume remains", func(f *openVPNAuthFacts) {
			f.GroupPoolCutoff = true
			f.InWindow = true
			f.EmergencyRemaining = 1024
		}, OvpnReasonExhausted},
		{"group cutoff does not rescue a wrong password", func(f *openVPNAuthFacts) {
			f.GroupPoolCutoff = true
			f.PasswordOK = false
		}, OvpnReasonBadCredentials},
	}
	for _, tc := range cases {
		f := base
		tc.mutate(&f)
		allow, reason := evaluateOpenVPNAuth(f)
		if allow || reason != tc.reason {
			t.Errorf("%s: got (%v, %q), want (false, %q)", tc.name, allow, reason, tc.reason)
		}
	}
}

// --- Emergency rework: per-client window resolution ---------------------------

func TestResolveEmergencyWindowPerClientAndForce(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))
	db := database.GetDB()

	seed := func(email string, enabled bool, start, end string) {
		rec := &model.ClientRecord{
			Email: email, Enable: true,
			EmergencyEnabled: enabled, EmergencyWindowStart: start, EmergencyWindowEnd: end,
		}
		if err := db.Create(rec).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed("own@example.test", true, "22:00", "06:00")
	seed("off@example.test", false, "22:00", "06:00")

	var ss SettingService
	// Force off: the client's own window rules when its switch is on.
	w, _ := ResolveEmergencyWindowForClient("own@example.test")
	if !w.Set || w.StartMin != 22*60 || w.EndMin != 6*60 {
		t.Fatalf("client window not resolved: %+v", w)
	}
	// Switch off: no regime even with bounds stored.
	if w, _ := ResolveEmergencyWindowForClient("off@example.test"); w.Set {
		t.Fatalf("disabled client resolved a window: %+v", w)
	}
	// Unknown client: no regime.
	if w, _ := ResolveEmergencyWindowForClient("ghost@example.test"); w.Set {
		t.Fatalf("unknown client resolved a window: %+v", w)
	}
	// The stored global window alone (force still off) changes nothing.
	if err := ss.SetOpenVPNEmergencyWindow("09:00", "18:00"); err != nil {
		t.Fatal(err)
	}
	if w, _ := ResolveEmergencyWindowForClient("off@example.test"); w.Set {
		t.Fatalf("global window leaked into per-client resolution: %+v", w)
	}
	// Force ON: the global window is mandatory for everyone — it
	// overrides the client's own window and reaches switch-off and
	// unknown clients alike.
	if err := ss.SetOpenVPNForceEnabled(true); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"own@example.test", "off@example.test", "ghost@example.test"} {
		w, _ := ResolveEmergencyWindowForClient(email)
		if !w.Set || w.StartMin != 540 || w.EndMin != 1080 {
			t.Fatalf("force window not resolved for %s: %+v", email, w)
		}
	}
	// Force ON with the global window cleared: no regime.
	if err := ss.SetOpenVPNEmergencyWindow("", ""); err != nil {
		t.Fatal(err)
	}
	if w, _ := ResolveEmergencyWindowForClient("own@example.test"); w.Set {
		t.Fatalf("force with cleared window still set: %+v", w)
	}
}

// --- Ali's live-test fix (2026-12-06): total 0 inside the emergency regime ---

// The panel-wide convention reads a traffic total of 0 as
// UNLIMITED; the emergency regime must read it as an empty normal
// pool — but ONLY for clients whose emergency switch is on.
func TestOpenVPNNormalPoolEmpty(t *testing.T) {
	cases := []struct {
		name             string
		emergencyEnabled bool
		total            int64
		want             bool
	}{
		{"switch on, total 0: empty", true, 0, true},
		{"switch on, negative total: empty", true, -1, true},
		{"switch on, real quota: not empty", true, 1024, false},
		{"switch off, total 0: panel-wide unlimited stands", false, 0, false},
		{"switch off, real quota: not empty", false, 1024, false},
	}
	for _, tc := range cases {
		if got := OpenVPNNormalPoolEmpty(tc.emergencyEnabled, tc.total); got != tc.want {
			t.Errorf("%s: OpenVPNNormalPoolEmpty(%v, %d) = %v, want %v",
				tc.name, tc.emergencyEnabled, tc.total, got, tc.want)
		}
	}
}

func TestOpenVPNDeviceLimitFor(t *testing.T) {
	if got := OpenVPNDeviceLimitFor(nil); got != 0 {
		t.Errorf("nil client limit = %d, want 0", got)
	}
	if got := OpenVPNDeviceLimitFor(&model.Client{}); got != 0 {
		t.Errorf("zero client limit = %d, want 0", got)
	}
	if got := OpenVPNDeviceLimitFor(&model.Client{WgDeviceLimit: 2}); got != 2 {
		t.Errorf("fallback limit = %d, want 2 (WgDeviceLimit)", got)
	}
	if got := OpenVPNDeviceLimitFor(&model.Client{WgDeviceLimit: 2, OpenVPNDeviceLimit: 5}); got != 5 {
		t.Errorf("per-client limit = %d, want 5 (OpenVPNDeviceLimit wins)", got)
	}
}

// --- Phase 1.5: hook node_id derivation ----------------------------------------

func TestOpenVPNHookNodeIDDerivation(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))
	db := database.GetDB()

	nodeId := 42
	nodeInbound := testOpenVPNInbound()
	nodeInbound.Id = 71
	nodeInbound.Tag = "ovpn-in-node"
	nodeInbound.NodeID = &nodeId
	if err := db.Create(nodeInbound).Error; err != nil {
		t.Fatal(err)
	}
	localInbound := testOpenVPNInbound()
	localInbound.Id = 72
	localInbound.Tag = "ovpn-in-local"
	if err := db.Create(localInbound).Error; err != nil {
		t.Fatal(err)
	}
	if got := OpenVPNHookNodeID(71, 0); got != 42 {
		t.Errorf("payload without node id: got %d, want the inbound's node 42", got)
	}
	if got := OpenVPNHookNodeID(71, 9); got != 9 {
		t.Errorf("payload node id must win: got %d, want 9", got)
	}
	if got := OpenVPNHookNodeID(72, 0); got != 0 {
		t.Errorf("panel-local inbound: got %d, want 0", got)
	}
	// End to end: a hook-shaped connect lands in the registry with
	// the derived node id.
	RecordOpenVPNSessionConnect(71, OpenVPNHookNodeID(71, 0), "nodeuser@example.test", "10.80.71.2", "198.51.100.9", time.Now().Unix())
	rows, err := ListOpenVPNSessions(71)
	if err != nil || len(rows) != 1 {
		t.Fatalf("registry rows: %v %+v", err, rows)
	}
	if rows[0].NodeId != 42 {
		t.Errorf("registry node_id = %d, want 42", rows[0].NodeId)
	}
}

// --- Emergency rework: the pool NEVER burns ------------------------------------

func TestEmergencySurvivesTrafficReset(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))
	db := database.GetDB()

	email := "keep@example.test"
	row := &xray.ClientTraffic{
		Email: email, Enable: true, Up: 500, Down: 700, Total: 10000,
		EmergencyQuotaBytes: 4096, EmergencyUsedBytes: 1000,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	if got := row.EmergencyRemainingBytes(); got != 3096 {
		t.Fatalf("remaining before reset = %d, want 3096", got)
	}
	// The reset choke point the reset/renew flows share.
	tx := db.Begin()
	if _, zerr := zeroClientTraffics(tx, []string{email}, nil); zerr != nil {
		tx.Rollback()
		t.Fatal(zerr)
	}
	if cerr := tx.Commit().Error; cerr != nil {
		t.Fatal(cerr)
	}
	var after xray.ClientTraffic
	if err := db.Where("email = ?", email).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.Up != 0 || after.Down != 0 {
		t.Errorf("normal counters not zeroed: up=%d down=%d", after.Up, after.Down)
	}
	// Ali's final spec: the emergency balance survives a reset
	// untouched — quota and used both unchanged, remaining intact.
	if after.EmergencyQuotaBytes != 4096 || after.EmergencyUsedBytes != 1000 {
		t.Errorf("emergency pool changed by reset: quota=%d used=%d, want 4096/1000",
			after.EmergencyQuotaBytes, after.EmergencyUsedBytes)
	}
	if got := after.EmergencyRemainingBytes(); got != 3096 {
		t.Errorf("emergency remaining after reset = %d, want 3096 (never burns)", got)
	}
}

func TestEmergencySurvivesAutoRenewal(t *testing.T) {
	setupBulkDB(t)
	svc := &InboundService{}
	db := database.GetDB()

	past := time.Now().Add(-48 * time.Hour).UnixMilli()
	clients := []model.Client{
		{Email: "renew-keep@x", ID: "44444444-4444-4444-4444-444444444444", Enable: false, Reset: 30, ExpiryTime: past},
	}
	ib := mkInbound(t, 30193, model.VLESS, clientsSettings(t, clients))
	if err := svc.clientService.SyncInbound(nil, ib.Id, clients); err != nil {
		t.Fatalf("SyncInbound: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId: ib.Id, Email: "renew-keep@x", Enable: false, Reset: 30, ExpiryTime: past,
		Up: 500, Down: 700, EmergencyQuotaBytes: 4096, EmergencyUsedBytes: 1000,
	}).Error; err != nil {
		t.Fatalf("seed traffic: %v", err)
	}
	if _, count, err := svc.autoRenewClients(db, newTrafficMutationBatch()); err != nil {
		t.Fatalf("autoRenewClients: %v", err)
	} else if count != 1 {
		t.Fatalf("renewed count = %d, want 1", count)
	}
	var after xray.ClientTraffic
	if err := db.Where("email = ?", "renew-keep@x").First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.ExpiryTime <= past {
		t.Fatal("client was not renewed")
	}
	if after.Up != 0 || after.Down != 0 {
		t.Errorf("normal counters not zeroed by renewal: up=%d down=%d", after.Up, after.Down)
	}
	// Ali's final spec: renewal never burns the emergency pool.
	if after.EmergencyQuotaBytes != 4096 || after.EmergencyUsedBytes != 1000 {
		t.Errorf("emergency pool changed by renewal: quota=%d used=%d, want 4096/1000 (never burns)",
			after.EmergencyQuotaBytes, after.EmergencyUsedBytes)
	}
}

func TestOpenVPNSessionTimeoutSane(t *testing.T) {
	// The timeout must exceed several DaemonsJob poll cycles (10s)
	// yet free a dead slot in minutes, not hours.
	if OpenVPNSessionTimeout < 30*time.Second || OpenVPNSessionTimeout > 10*time.Minute {
		t.Errorf("session timeout out of sane range: %v", OpenVPNSessionTimeout)
	}
}
