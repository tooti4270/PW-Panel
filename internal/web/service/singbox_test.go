package service

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §4 sing-box renderer golden tests: one fixture per protocol family
// (gecko Hy2, QUIC transport, plain-HTTP transport, ShadowTLS, Snell),
// mirroring the migrated backup's row shapes with test-only values.

func testCertLines(t *testing.T) (crt, key []string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	crtPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	split := func(b []byte) []string {
		var out []string
		for _, ln := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			out = append(out, ln)
		}
		return out
	}
	return split(crtPEM), split(keyPEM)
}

func tlsStream(t *testing.T, extra string) string {
	t.Helper()
	crt, key := testCertLines(t)
	crtJSON, _ := json.Marshal(crt)
	keyJSON, _ := json.Marshal(key)
	return strings.Replace(extra, "__CERTS__",
		`"certificates":[{"certificate":`+string(crtJSON)+`,"key":`+string(keyJSON)+`}]`, 1)
}

const testEmail = "tester@example.local"
const testUUID = "11111111-2222-3333-4444-555555555555"

func renderOne(t *testing.T, ib *model.Inbound, clients []model.Client) map[string]any {
	t.Helper()
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	r, err := RenderSingboxConfig([]*model.Inbound{ib}, map[int][]model.Client{ib.Id: clients}, map[string]bool{sbAccountKey(testEmail): true})
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(r.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func firstInbound(t *testing.T, cfg map[string]any) map[string]any {
	t.Helper()
	ibs, _ := cfg["inbounds"].([]any)
	if len(ibs) == 0 {
		t.Fatal("render produced no inbounds")
	}
	m, _ := ibs[0].(map[string]any)
	return m
}

func TestRenderGeckoHysteria2(t *testing.T) {
	stream := tlsStream(t, `{"network":"hysteria","security":"tls","tlsSettings":{"alpn":["h3"],__CERTS__},"finalmask":{"udp":[{"type":"gecko","settings":{"password":"obfs-test","minPacketSize":512,"maxPacketSize":1200}}]}}`)
	ib := &model.Inbound{Id: 1, Tag: "inbound-31010", Protocol: model.Hysteria, Port: 31010, Enable: true,
		Settings: `{"version":2}`, StreamSettings: stream}
	clients := []model.Client{{Email: testEmail, Auth: "auth-test", Enable: true}}
	cfg := renderOne(t, ib, clients)
	got := firstInbound(t, cfg)
	if got["type"] != "hysteria2" {
		t.Fatalf("type = %v, want hysteria2", got["type"])
	}
	obfs, _ := got["obfs"].(map[string]any)
	if obfs["type"] != "gecko" || obfs["password"] != "obfs-test" ||
		obfs["min_packet_size"] != float64(512) || obfs["max_packet_size"] != float64(1200) {
		t.Fatalf("obfs = %v", obfs)
	}
	users, _ := got["users"].([]any)
	if len(users) != 1 || users[0].(map[string]any)["password"] != "auth-test" {
		t.Fatalf("users = %v", users)
	}
	if !IsSidecarInbound(ib) {
		t.Fatal("gecko inbound must be in the sidecar set")
	}
}

func TestRenderVlessQUIC(t *testing.T) {
	stream := tlsStream(t, `{"network":"quic","security":"tls","quicSettings":{"security":"none","key":"","header":{"type":"none"}},"tlsSettings":{"alpn":["h3"],__CERTS__}}`)
	ib := &model.Inbound{Id: 2, Tag: "inbound-31012", Protocol: model.VLESS, Port: 31012, Enable: true,
		Settings: `{"decryption":"none"}`, StreamSettings: stream}
	clients := []model.Client{{Email: testEmail, ID: testUUID, Enable: true}}
	cfg := renderOne(t, ib, clients)
	got := firstInbound(t, cfg)
	if got["type"] != "vless" {
		t.Fatalf("type = %v", got["type"])
	}
	tr, _ := got["transport"].(map[string]any)
	if tr["type"] != "quic" {
		t.Fatalf("transport = %v, want quic", tr)
	}
	users, _ := got["users"].([]any)
	if users[0].(map[string]any)["uuid"] != testUUID {
		t.Fatalf("users = %v", users)
	}
}

func TestRenderVmessHTTP(t *testing.T) {
	ib := &model.Inbound{Id: 3, Tag: "inbound-31013", Protocol: model.VMESS, Port: 31013, Enable: true,
		Settings:       `{"clients":[]}`,
		StreamSettings: `{"network":"http","security":"none","httpSettings":{"path":"/","host":[]}}`}
	clients := []model.Client{{Email: testEmail, ID: testUUID, Enable: true}}
	cfg := renderOne(t, ib, clients)
	got := firstInbound(t, cfg)
	if got["type"] != "vmess" {
		t.Fatalf("type = %v", got["type"])
	}
	tr, _ := got["transport"].(map[string]any)
	if tr["type"] != "http" || tr["path"] != "/" {
		t.Fatalf("transport = %v", tr)
	}
	if _, hasTLS := got["tls"]; hasTLS {
		t.Fatal("security none must render no tls block")
	}
}

func TestRenderShadowTLS(t *testing.T) {
	ib := &model.Inbound{Id: 4, Tag: "inbound-31015", Protocol: model.ShadowTLS, Port: 31015, Enable: true,
		Settings: `{"handshakeServer":"www.example.com","handshakePort":443,"handshakePassword":"hs-test","method":"aes-128-gcm","detourPassword":""}`}
	clients := []model.Client{{Email: testEmail, Password: "ss-test", ShadowTlsPassword: "st-test", Enable: true}}
	cfg := renderOne(t, ib, clients)
	ibs, _ := cfg["inbounds"].([]any)
	if len(ibs) != 2 {
		t.Fatalf("shadowtls must render ST + detour, got %d entries", len(ibs))
	}
	st, _ := ibs[0].(map[string]any)
	if st["type"] != "shadowtls" || st["version"] != float64(3) || st["detour"] != "inbound-31015-ss" {
		t.Fatalf("st = %v", st)
	}
	hs, _ := st["handshake"].(map[string]any)
	if hs["server"] != "www.example.com" || hs["server_port"] != float64(443) {
		t.Fatalf("handshake = %v", hs)
	}
	users, _ := st["users"].([]any)
	if users[0].(map[string]any)["password"] != "st-test" {
		t.Fatalf("st users = %v", users)
	}
	ss, _ := ibs[1].(map[string]any)
	if ss["type"] != "shadowsocks" || ss["listen"] != "127.0.0.1" || ss["method"] != "aes-128-gcm" {
		t.Fatalf("detour = %v", ss)
	}
	ssUsers, _ := ss["users"].([]any)
	if ssUsers[0].(map[string]any)["password"] != "ss-test" {
		t.Fatalf("detour users = %v", ssUsers)
	}
}

func TestRenderSnell(t *testing.T) {
	ib := &model.Inbound{Id: 5, Tag: "inbound-31016", Protocol: model.Snell, Port: 31016, Enable: true,
		Settings: `{"psk":"psk-test","obfsMode":"off"}`}
	clients := []model.Client{{Email: testEmail, SnellUserkey: "uk-test", Enable: true}}
	cfg := renderOne(t, ib, clients)
	got := firstInbound(t, cfg)
	if got["type"] != "snell" || got["version"] != float64(5) || got["psk"] != "psk-test" {
		t.Fatalf("snell = %v", got)
	}
	users, _ := got["users"].([]any)
	if users[0].(map[string]any)["userkey"] != "uk-test" {
		t.Fatalf("users = %v", users)
	}
	if _, hasObfs := got["obfs_mode"]; hasObfs {
		t.Fatal("obfsMode off must render no obfs_mode")
	}
}

func TestSidecarSetMembership(t *testing.T) {
	if IsSidecarInbound(&model.Inbound{Protocol: model.ShadowTLS, Enable: false}) {
		t.Fatal("disabled shadowtls must leave the live set")
	}
	if !IsSidecarShaped(&model.Inbound{Protocol: model.ShadowTLS, Enable: false}) {
		t.Fatal("disabled shadowtls must stay shaped (dependents view)")
	}
	if IsSidecarInbound(&model.Inbound{Protocol: model.VLESS, Enable: true, StreamSettings: `{"network":"tcp"}`}) {
		t.Fatal("plain tcp vless is not a sidecar inbound")
	}
	nodeID := 7
	if IsSidecarInbound(&model.Inbound{Protocol: model.Snell, Enable: true, NodeID: &nodeID}) {
		t.Fatal("node-assigned snell is not in the LOCAL sidecar set")
	}
}

func TestFoldSingboxStats(t *testing.T) {
	r := &singboxRender{
		Tags:         map[string]int{"inbound-31015": 4},
		EmailInbound: map[string]int{sbAccountKey(testEmail): 4},
	}
	stats := map[string]int64{
		"user>>>" + testEmail + ">>>traffic>>>uplink":   100,
		"user>>>" + testEmail + ">>>traffic>>>downlink": 250,
		"inbound>>>inbound-31015>>>traffic>>>uplink":    100,
		"inbound>>>inbound-31015>>>traffic>>>downlink":  250,
		"inbound>>>unknown>>>traffic>>>uplink":          999,
	}
	inb, cli := FoldSingboxStats(stats, r)
	if len(cli) != 1 || cli[0].Up != 100 || cli[0].Down != 250 || cli[0].InboundId != 4 {
		t.Fatalf("client fold = %+v", cli)
	}
	if len(inb) != 1 || inb[0].Tag != "inbound-31015" {
		t.Fatalf("inbound fold = %+v", inb)
	}
}

func TestPlanIPLimitCuts(t *testing.T) {
	base := time.Unix(1700000000, 0)
	conns := []clashConnection{
		{ID: "1", Tag: "inbound-31015", User: testEmail, SourceIP: "203.0.113.1", Start: base},
		{ID: "2", Tag: "inbound-31015", User: testEmail, SourceIP: "203.0.113.2", Start: base.Add(time.Minute)},
		{ID: "3", Tag: "inbound-31015", User: testEmail, SourceIP: "203.0.113.2", Start: base.Add(2 * time.Minute)},
		{ID: "4", Tag: "inbound-31015", User: testEmail, SourceIP: "127.0.0.1", Start: base},
		{ID: "5", Tag: "inbound-31015", User: "", SourceIP: "203.0.113.9", Start: base},
	}
	caps := map[string]map[string]sidecarIPCap{
		"inbound-31015": {testEmail: {Limit: 1, Strategy: "reject"}},
	}
	cuts, observed := planIPLimitCuts(conns, caps)
	if len(cuts) != 2 {
		t.Fatalf("cuts = %v, want the two connections from the second address", cuts)
	}
	for _, c := range cuts {
		if c.SourceIP != "203.0.113.2" {
			t.Fatalf("cut wrong connection: %+v", c)
		}
	}
	if len(observed[testEmail]) != 2 {
		t.Fatalf("observed = %v", observed)
	}
}
