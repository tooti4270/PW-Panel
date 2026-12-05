package service

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §4 node push: the engines + auxlimits documents for an agent node
// render from the node's own sidecar rows (the push itself rides the
// §3 AgentDriver call paths).
func TestNodeEnginesAndAuxLimitsDocuments(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	db := database.GetDB()

	node := &model.Node{Name: "agent-node", Kind: "agent", Address: "127.0.0.1", AgentPort: 23889}
	if err := db.Create(node).Error; err != nil {
		t.Fatal(err)
	}
	ib := &model.Inbound{
		Remark: "node-snell", Protocol: model.Snell, Port: 32016, Enable: true,
		Settings: `{"psk":"psk-node","obfsMode":"off"}`, Tag: "inbound-32016",
		NodeID: &node.Id,
	}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	rec := &model.ClientRecord{
		Email: "nodeuser@example.local", UUID: "11111111-2222-3333-4444-555555555555",
		SubID: "nodeuser", Enable: true, SnellUserkey: "uk-node", LimitIP: 2,
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: ib.Id}).Error; err != nil {
		t.Fatal(err)
	}

	var ns NodeService
	doc, raw, err := ns.NodeEnginesDocument(node)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Singbox == nil || len(doc.Singbox.Config) == 0 {
		t.Fatal("engines document lacks the sing-box half")
	}
	var cfg map[string]any
	if err := json.Unmarshal(doc.Singbox.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	ibs, _ := cfg["inbounds"].([]any)
	if len(ibs) != 1 || ibs[0].(map[string]any)["type"] != "snell" {
		t.Fatalf("node sing-box config inbounds = %v", ibs)
	}
	if !strings.Contains(string(raw), `"singbox"`) {
		t.Fatal("wire document lacks the singbox key the agent expects")
	}
	// §5: the mieru/trusttunnel slots are now always present in the
	// document (empty lists while the node has no daemon inbounds).
	if doc.Mieru == nil || doc.TrustTunnel == nil || len(doc.Mieru.Inbounds) != 0 || len(doc.TrustTunnel.Inbounds) != 0 {
		t.Fatal("§5 daemon halves must be present and empty for a snell-only node")
	}

	aux, _, err := ns.NodeAuxLimitsDocument(node)
	if err != nil {
		t.Fatal(err)
	}
	if len(aux.IPCaps) != 1 || aux.IPCaps[0].Tag != "inbound-32016" ||
		aux.IPCaps[0].Caps["nodeuser@example.local"].Limit != 2 {
		t.Fatalf("auxlimits = %+v", aux)
	}
	if aux.Shapes == nil || len(aux.Shapes) != 0 {
		t.Fatalf("shapes must be the empty list in §4 (no speed-limit fields in v3): %+v", aux.Shapes)
	}
	// A local (non-node) sidecar row must NOT leak into the node document.
	local := &model.Inbound{
		Remark: "local-snell", Protocol: model.Snell, Port: 32017, Enable: true,
		Settings: `{"psk":"psk-local","obfsMode":"off"}`, Tag: "inbound-32017",
	}
	if err := db.Create(local).Error; err != nil {
		t.Fatal(err)
	}
	_, raw2, err := ns.NodeEnginesDocument(node)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw2), "inbound-32017") {
		t.Fatal("local inbound leaked into the node engines document")
	}
}

// §5: the engines document's daemon halves render from the node's
// mieru/trusttunnel rows with the same renderers the local daemons use.
func TestNodeEnginesDaemonHalves(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	db := database.GetDB()

	node := &model.Node{Name: "agent-node-5", Kind: "agent", Address: "127.0.0.1", AgentPort: 23890}
	if err := db.Create(node).Error; err != nil {
		t.Fatal(err)
	}
	mib := &model.Inbound{
		Remark: "node-mieru", Protocol: model.Mieru, Port: 32017, Enable: true,
		Settings: `{"transport":"tcp"}`, Tag: "inbound-32017", NodeID: &node.Id,
	}
	if err := db.Create(mib).Error; err != nil {
		t.Fatal(err)
	}
	tib := &model.Inbound{
		Remark: "node-tt", Protocol: model.TrustTunnel, Port: 32018, Enable: true,
		Settings: `{"hostname":"tt.example.local"}`, Tag: "inbound-32018", NodeID: &node.Id,
	}
	if err := db.Create(tib).Error; err != nil {
		t.Fatal(err)
	}
	rec := &model.ClientRecord{
		Email: "daemonuser@example.local", UUID: "11111111-2222-3333-4444-555555555555",
		SubID: "daemonuser", Enable: true,
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	// The daemon families authenticate by password; the client record
	// carries it via the settings-JSON overlay in this fixture shape —
	// set it directly on both inbounds' settings clients instead.
	for _, ib := range []*model.Inbound{mib, tib} {
		ib.Settings = strings.Replace(ib.Settings, `}`, `,"clients":[{"email":"daemonuser@example.local","password":"pw-daemon","enable":true}]}` , 1)
		if err := db.Save(ib).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: ib.Id}).Error; err != nil {
			t.Fatal(err)
		}
	}

	var ns NodeService
	doc, raw, err := ns.NodeEnginesDocument(node)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Mieru.Inbounds) != 1 || doc.Mieru.Inbounds[0].Id != mib.Id {
		t.Fatalf("mieru half = %+v", doc.Mieru)
	}
	if !strings.Contains(string(doc.Mieru.Inbounds[0].Config), `"portBindings"`) {
		t.Fatalf("mieru config = %s", doc.Mieru.Inbounds[0].Config)
	}
	if len(doc.TrustTunnel.Inbounds) != 1 || doc.TrustTunnel.Inbounds[0].Id != tib.Id {
		t.Fatalf("trusttunnel half = %+v", doc.TrustTunnel)
	}
	tt := doc.TrustTunnel.Inbounds[0]
	for _, name := range []string{"vpn.toml", "hosts.toml", "credentials.toml", "cert.pem", "key.pem"} {
		if tt.Files[name] == "" {
			t.Fatalf("trusttunnel files missing %s: %v", name, tt.Files)
		}
	}
	// Node renders reference basenames (the agent's workdir is the cwd).
	if strings.Contains(tt.Files["vpn.toml"], t.TempDir()) {
		t.Fatalf("node vpn.toml must not carry panel paths:\n%s", tt.Files["vpn.toml"])
	}
	if !strings.Contains(string(raw), `"trusttunnel"`) || !strings.Contains(string(raw), `"mieru"`) {
		t.Fatal("wire document lacks the daemon keys the agent expects")
	}
}
