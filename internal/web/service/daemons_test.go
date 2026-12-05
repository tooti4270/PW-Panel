package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §5 daemon renderer goldens + traffic folding.

func daemonClients() []model.Client {
	return []model.Client{
		{Email: "user-a@example.local", Password: "pw-a", Enable: true},
		{Email: "user-b@example.local", Password: "pw-b", Enable: true},
		{Email: "user-off@example.local", Password: "pw-off", Enable: false},
		{Email: "user-nopw@example.local", Enable: true},
	}
}

func TestRenderMieruConfigGolden(t *testing.T) {
	ib := &model.Inbound{Id: 191, Tag: "inbound-31017", Protocol: model.Mieru, Port: 31017,
		Settings: `{"transport":"tcp+udp"}`}
	data, names, err := RenderMieruConfig(ib, daemonClients(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 {
		t.Fatalf("names = %v", names)
	}
	var cfg struct {
		PortBindings []struct {
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
		} `json:"portBindings"`
		Users []struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		} `json:"users"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.PortBindings) != 2 || cfg.PortBindings[0].Protocol != "TCP" || cfg.PortBindings[1].Protocol != "UDP" ||
		cfg.PortBindings[0].Port != 31017 {
		t.Fatalf("bindings = %+v", cfg.PortBindings)
	}
	if len(cfg.Users) != 2 || cfg.Users[0].Name != "user-a@example.local" || cfg.Users[0].Password != "pw-a" {
		t.Fatalf("users = %+v", cfg.Users)
	}
	// Default transport is TCP only.
	ib.Settings = `{}`
	data, _, err = RenderMieruConfig(ib, daemonClients(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), `"protocol"`) != 1 || !strings.Contains(string(data), `"TCP"`) {
		t.Fatalf("default transport render = %s", data)
	}
	// No servable users → no config (daemon stops).
	if data, _, _ := RenderMieruConfig(ib, []model.Client{{Email: "x@example.local", Enable: true}}, nil); data != nil {
		t.Fatalf("expected nil config for passwordless users, got %s", data)
	}
}

func TestRenderTrustTunnelConfigsGolden(t *testing.T) {
	ib := &model.Inbound{Id: 192, Tag: "inbound-31018", Protocol: model.TrustTunnel, Port: 31018,
		Settings: `{"hostname":"tt.example.local"}`}
	files, names, err := renderTrustTunnelConfigs(ib, daemonClients(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || len(files) != 3 {
		t.Fatalf("names=%v files=%d", names, len(files))
	}
	vpn := string(files["vpn.toml"])
	for _, want := range []string{`listen_address = "0.0.0.0:31018"`, "[listen_protocols.http1]", "[listen_protocols.http2]",
		"[listen_protocols.quic]", `credentials_file = "credentials.toml"`, `address = "127.0.0.1:31192"`, "per_client_metrics = true"} {
		if !strings.Contains(vpn, want) {
			t.Fatalf("vpn.toml missing %q:\n%s", want, vpn)
		}
	}
	hosts := string(files["hosts.toml"])
	if !strings.Contains(hosts, `hostname = "tt.example.local"`) || !strings.Contains(hosts, `cert_chain_path = "cert.pem"`) {
		t.Fatalf("hosts.toml = %s", hosts)
	}
	cred := string(files["credentials.toml"])
	if strings.Count(cred, "[[client]]") != 2 || !strings.Contains(cred, `username = "user-a@example.local"`) {
		t.Fatalf("credentials.toml = %s", cred)
	}
	if err := checkTrustTunnelConfigs(files); err != nil {
		t.Fatal(err)
	}
	// An IP hostname falls back to localhost (IP-as-SNI is dead by construction).
	ib.Settings = `{"hostname":"203.0.113.7"}`
	if got := trustTunnelHostname(ib); got != "localhost" {
		t.Fatalf("IP hostname must fall back to localhost, got %q", got)
	}
}

func TestFoldDaemonDeltas(t *testing.T) {
	known := map[string]bool{"a@example.local": true, "b@example.local": true}
	cur := map[string]daemonUserCounters{
		"a@example.local":        {Up: 100, Down: 300},
		"b@example.local":        {Up: 50, Down: 60},
		"stranger@example.local": {Up: 999, Down: 999},
	}
	// First sight: full cumulative folds; unknown user ignored entirely.
	recs, state := foldDaemonDeltas(7, cur, map[string]daemonUserCounters{}, known)
	if len(recs) != 2 || len(state) != 2 {
		t.Fatalf("first fold recs=%v state=%v", recs, state)
	}
	// Steady state: only the delta folds.
	cur["a@example.local"] = daemonUserCounters{Up: 130, Down: 380}
	recs, state = foldDaemonDeltas(7, cur, state, known)
	if len(recs) != 1 || recs[0].Email != "a@example.local" || recs[0].Up != 30 || recs[0].Down != 80 || recs[0].InboundId != 7 {
		t.Fatalf("delta fold = %+v", recs)
	}
	// Restart (counters went backwards): the whole current value folds.
	cur["a@example.local"] = daemonUserCounters{Up: 5, Down: 7}
	recs, _ = foldDaemonDeltas(7, cur, state, known)
	if len(recs) != 1 || recs[0].Up != 5 || recs[0].Down != 7 {
		t.Fatalf("restart fold = %+v", recs)
	}
	// No movement → no records.
	recs, _ = foldDaemonDeltas(7, cur, map[string]daemonUserCounters{"a@example.local": {Up: 5, Down: 7}, "b@example.local": {Up: 50, Down: 60}}, known)
	if len(recs) != 0 {
		t.Fatalf("idle fold = %+v", recs)
	}
}

func TestParseMieruMetrics(t *testing.T) {
	out := []byte("INFO some log line\n{\"users\":{\"a@example.local\":{\"DownloadBytes\":300,\"UploadBytes\":100}}}\n")
	m, err := parseMieruMetrics(out)
	if err != nil {
		t.Fatal(err)
	}
	if m["a@example.local"] != (daemonUserCounters{Up: 100, Down: 300}) {
		t.Fatalf("metrics = %v", m)
	}
}

func TestParseTrustTunnelClientsDirectionSwap(t *testing.T) {
	// v1.3.1 labels are swapped: endpoint "inbound" = client download.
	out := []byte(`[{"username":"a@example.local","ip":null,"sessions":0,"inbound":306000,"outbound":1200},{"username":"","ip":"127.0.0.1","sessions":2,"inbound":0,"outbound":0}]`)
	m, err := parseTrustTunnelClients(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || m["a@example.local"] != (daemonUserCounters{Up: 1200, Down: 306000}) {
		t.Fatalf("clients = %v", m)
	}
}

func TestTrustTunnelCertRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c1, k1, err := loadOrCreateTrustTunnelCert(dir, "tt.example.local")
	if err != nil {
		t.Fatal(err)
	}
	c2, k2, err := loadOrCreateTrustTunnelCert(dir, "tt.example.local")
	if err != nil {
		t.Fatal(err)
	}
	if string(c1) != string(c2) || string(k1) != string(k2) {
		t.Fatal("persisted cert pair must be reused for the same hostname")
	}
	c3, _, err := loadOrCreateTrustTunnelCert(dir, "other.example.local")
	if err != nil {
		t.Fatal(err)
	}
	if string(c3) == string(c1) {
		t.Fatal("hostname change must regenerate the cert")
	}
}

func TestBuildTrustTunnelLinkShape(t *testing.T) {
	link := BuildTrustTunnelLink("tt.example.local", "198.51.100.9:31018", "a@example.local", "pw", []byte{1, 2, 3})
	if !strings.HasPrefix(link, "tt://?") {
		t.Fatalf("link = %s", link)
	}
}
