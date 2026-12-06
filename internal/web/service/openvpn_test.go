package service

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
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
	if OvpnReasonCap != "اشتراک شما به حداکثر اتصال همزمان خود رسیده است" {
		t.Errorf("cap reason drifted: %q", OvpnReasonCap)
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

func TestOpenVPNSessionTimeoutSane(t *testing.T) {
	// The timeout must exceed several DaemonsJob poll cycles (10s)
	// yet free a dead slot in minutes, not hours.
	if OpenVPNSessionTimeout < 30*time.Second || OpenVPNSessionTimeout > 10*time.Minute {
		t.Errorf("session timeout out of sane range: %v", OpenVPNSessionTimeout)
	}
}
