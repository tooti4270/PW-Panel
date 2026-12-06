package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §11 fix-forward (Phase A): the agent Xray render must mirror the
// local render's sidecar exclusion. Before the fix, RenderNodeConfig
// included sidecar-shaped inbounds in the node's Xray config — one
// gecko Hysteria2 inbound's finalmask made the agent's core reject the
// WHOLE config ("unknown config id: gecko"), taking every protocol on
// the node down. TUIC goes the other way: the agent's core is the PW
// patched core (§10), which serves TUIC in-core, so TUIC must render.
func TestRenderNodeConfigExcludesSidecarShapesAndIncludesTuic(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	db := database.GetDB()

	node := &model.Node{Name: "agent-render", Kind: "agent", Address: "127.0.0.1", AgentPort: 23890}
	if err := db.Create(node).Error; err != nil {
		t.Fatal(err)
	}
	geckoStream := tlsStream(t, `{"network":"hysteria","security":"tls","tlsSettings":{"alpn":["h3"],__CERTS__},"finalmask":{"udp":[{"type":"gecko","settings":{"password":"obfs-test","minPacketSize":512,"maxPacketSize":1200}}]}}`)
	quicStream := tlsStream(t, `{"network":"quic","security":"tls","quicSettings":{"security":"none","key":"","header":{"type":"none"}},"tlsSettings":{"alpn":["h3"],__CERTS__}}`)
	httpStream := `{"network":"http","security":"none"}`

	mk := func(tag string, proto model.Protocol, port int, settings, stream string) *model.Inbound {
		ib := &model.Inbound{
			Remark: tag, Tag: tag, Protocol: proto, Port: port, Enable: true,
			Settings: settings, StreamSettings: stream, NodeID: &node.Id,
		}
		if err := db.Create(ib).Error; err != nil {
			t.Fatal(err)
		}
		return ib
	}
	gecko := mk("in-gecko", model.Hysteria, 32101, `{"version":2}`, geckoStream)
	st := mk("in-shadowtls", model.ShadowTLS, 32102, `{"handshakeServer":"www.example.com","handshakePort":443,"handshakePassword":"hs-test","method":"aes-128-gcm","detourPassword":""}`, `{"network":"tcp","security":"none"}`)
	sn := mk("in-snell", model.Snell, 32103, `{"psk":"psk-x","obfsMode":"off"}`, "")
	at := mk("in-anytls", model.AnyTLS, 32104, `{"paddingScheme":["stop=8","0=30-30"]}`, anytlsStream(t))
	nv := mk("in-naive", model.Naive, 32105, `{"network":"tcp"}`, naiveStream(t))
	vq := mk("in-vless-quic", model.VLESS, 32106, `{"decryption":"none"}`, quicStream)
	th := mk("in-trojan-http", model.Trojan, 32107, `{}`, httpStream)
	mk("in-tuic", model.TUIC, 32108, `{"congestionControl":"bbr"}`, `{"network":"udp","security":"tls"}`)
	mk("in-vless-plain", model.VLESS, 32109, `{"decryption":"none"}`, `{"network":"tcp","security":"none"}`)
	mk("in-mtproto", model.MTProto, 32110, `{}`, "")
	mk("in-amneziawg", model.AmneziaWG, 32111, `{}`, "")

	// One client on the gecko inbound (engines doc user) and one on TUIC
	// (the patched core's account entry must carry id + password).
	rec := &model.ClientRecord{Email: "gecko@example.local", Auth: "auth-gecko", Enable: true, SubID: "gecko-user"}
	if err := db.Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: gecko.Id}).Error; err != nil {
		t.Fatal(err)
	}
	// Clients for the remaining sidecar inbounds (the sing-box renderer
	// only emits inbounds that have users to serve).
	for i, ib := range []*model.Inbound{st, sn, at, nv, vq, th} {
		r := &model.ClientRecord{
			Email: "side" + string(rune('a'+i)) + "@example.local", Password: "pw-side",
			UUID:              testUUID,
			ShadowTlsPassword: "st-side", SnellUserkey: "uk-side", Enable: true,
			SubID: "side-user",
		}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.ClientInbound{ClientId: r.Id, InboundId: ib.Id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	tuicIb := &model.Inbound{}
	if err := db.Where("tag = ?", "in-tuic").First(tuicIb).Error; err != nil {
		t.Fatal(err)
	}
	trec := &model.ClientRecord{Email: "tuic@example.local", UUID: testUUID, Password: "tuic-pass", Enable: true, SubID: "tuic-user"}
	if err := db.Create(trec).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: trec.Id, InboundId: tuicIb.Id}).Error; err != nil {
		t.Fatal(err)
	}

	var xs XrayService
	raw, err := xs.RenderNodeConfig(context.Background(), node)
	if err != nil {
		t.Fatalf("RenderNodeConfig: %v", err)
	}
	var cfg struct {
		Inbounds []struct {
			Tag      string          `json:"tag"`
			Protocol string          `json:"protocol"`
			Settings json.RawMessage `json:"settings"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	byTag := map[string]string{}
	var tuicSettings string
	for _, ib := range cfg.Inbounds {
		byTag[ib.Tag] = ib.Protocol
		if ib.Tag == "in-tuic" {
			tuicSettings = string(ib.Settings)
		}
	}
	// Sidecar shapes and agent-meaningless protocols: absent from the
	// Xray render.
	for _, tag := range []string{"in-gecko", "in-shadowtls", "in-snell", "in-anytls", "in-naive", "in-vless-quic", "in-trojan-http", "in-mtproto", "in-amneziawg"} {
		if _, ok := byTag[tag]; ok {
			t.Fatalf("inbound %s must NOT be in the agent Xray render (protocols: %v)", tag, byTag)
		}
	}
	if strings.Contains(string(raw), "gecko") {
		t.Fatal("agent Xray render still carries a gecko finalmask — the core would reject the whole config")
	}
	// TUIC and a plain core inbound: present.
	if byTag["in-tuic"] != "tuic" {
		t.Fatalf("TUIC inbound missing from agent render: %v", byTag)
	}
	if !strings.Contains(tuicSettings, testUUID) || !strings.Contains(tuicSettings, "tuic-pass") {
		t.Fatalf("TUIC settings lack the client id/password entry: %s", tuicSettings)
	}
	if byTag["in-vless-plain"] != "vless" {
		t.Fatalf("plain vless inbound missing from agent render: %v", byTag)
	}

	// The sidecar shapes are not lost: they travel in the engines doc.
	var ns NodeService
	doc, _, err := ns.NodeEnginesDocument(node)
	if err != nil {
		t.Fatalf("NodeEnginesDocument: %v", err)
	}
	if doc.Singbox == nil || len(doc.Singbox.Config) == 0 {
		t.Fatal("engines document lacks the sing-box half")
	}
	sb := string(doc.Singbox.Config)
	for _, want := range []string{"hysteria2", "gecko", "shadowtls", "snell", "anytls", "naive", "vless"} {
		if !strings.Contains(sb, want) {
			t.Fatalf("engines document sing-box config lacks %q: %s", want, sb)
		}
	}
}

// PWPANEL_NODE_SYNC=off: the agent sync tick is a complete no-op (the
// rig-boot kill-switch — no probe side effects, no push).
func TestSyncAgentNodeKillSwitch(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	t.Setenv("PWPANEL_NODE_SYNC", "off")
	var ns NodeService
	online, err := ns.SyncAgentNode(context.Background(), &model.Node{Id: 999, Name: "ghost", Kind: "agent"})
	if err != nil || online != nil {
		t.Fatalf("kill-switched sync = (%v, %v), want (nil, nil)", online, err)
	}
}
