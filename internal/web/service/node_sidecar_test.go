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
	// §5 slots exist but stay empty in this section.
	if doc.Mieru != nil || doc.TrustTunnel != nil {
		t.Fatal("mieru/trusttunnel halves must arrive in §5, not here")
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
