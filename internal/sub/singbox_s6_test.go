package sub

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func trafficForTemplate() xray.ClientTraffic {
	return xray.ClientTraffic{Up: 10, Down: 20, Total: 1000, ExpiryTime: 1893456000000}
}

func s6Service(t *testing.T) *SubService {
	t.Helper()
	initSubDB(t)
	s := &SubService{}
	s.PrepareForRequest("sub.example.com")
	return s
}

func realityKeyPair(t *testing.T) (privB64, pubB64 string) {
	t.Helper()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen x25519: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(priv.Bytes()),
		base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
}

// §6/§3h: a REALITY inbound that stored only the private key must yield a
// sing-box outbound whose reality block carries the DERIVED public key and
// a uTLS fingerprint.
func TestSingboxRealityDerivesPublicKey(t *testing.T) {
	subReq := s6Service(t)
	priv, pub := realityKeyPair(t)
	inbound := &model.Inbound{
		Listen: "203.0.113.9", Port: 443, Protocol: model.VLESS, Remark: "r",
		Settings:       `{"clients":[]}`,
		StreamSettings: ``,
	}
	stream := map[string]any{
		"network": "tcp", "security": "reality",
		"realitySettings": map[string]any{
			"serverNames": []any{"www.example.com"},
			"shortIds":    []any{"abcd"},
			"privateKey":  priv,
		},
	}
	client := model.Client{ID: "11111111-1111-1111-1111-111111111111", Email: "u@example.test"}
	ob := NewSubSingboxService(subReq).buildOutbound(subReq, inbound, client, stream, "r")
	if ob == nil {
		t.Fatal("no outbound")
	}
	tls, _ := ob["tls"].(map[string]any)
	reality, _ := tls["reality"].(map[string]any)
	if reality["public_key"] != pub {
		t.Fatalf("public_key = %v, want derived %q", reality["public_key"], pub)
	}
	if _, ok := tls["utls"]; !ok {
		t.Fatalf("utls block missing: %v", tls)
	}
}

// §6: WireGuard rides as an endpoint spec, not an outbound.
func TestSingboxWireguardEndpoint(t *testing.T) {
	subReq := s6Service(t)
	priv, pub := wgKeyPair(t)
	inbound := &model.Inbound{
		Listen: "203.0.113.9", Port: 51820, Protocol: model.WireGuard, Remark: "wg",
		Settings: `{"secretKey":"` + priv + `"}`,
	}
	client := model.Client{Email: "u@example.test", PrivateKey: priv, AllowedIPs: []string{"10.0.0.2/32"}}
	_ = pub
	entries := NewSubSingboxService(subReq).buildWireguardEndpoints(subReq, inbound, client, "sub.example.com")
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	spec, _ := entries[0]["_endpointSpec"].(map[string]any)
	if spec["type"] != "wireguard" || spec["private_key"] != priv {
		t.Fatalf("spec = %v", spec)
	}
	peers, _ := spec["peers"].([]any)
	peer, _ := peers[0].(map[string]any)
	if peer["public_key"] != pub {
		t.Fatalf("peer public_key = %v, want %q", peer["public_key"], pub)
	}
}

func wgKeyPair(t *testing.T) (privB64, pubB64 string) {
	t.Helper()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen x25519: %v", err)
	}
	return base64.StdEncoding.EncodeToString(priv.Bytes()),
		base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())
}

// §6 sidecar shapes: shadowtls detour pair, snell, anytls; and the
// format-gate exclusions (mieru/trusttunnel/masque emit nothing).
func TestSingboxSidecarShapesAndGates(t *testing.T) {
	subReq := s6Service(t)
	svc := NewSubSingboxService(subReq)
	client := model.Client{Email: "u@example.test", Password: "pw", ShadowTlsPassword: "stpw", SnellUserkey: "uk"}

	st := &model.Inbound{Listen: "203.0.113.9", Port: 8443, Protocol: model.ShadowTLS,
		Settings: `{"method":"aes-128-gcm","handshakeServer":"www.example.com"}`}
	ob := svc.buildOutbound(subReq, st, client, map[string]any{"network": "tcp", "security": "none"}, "st")
	if ob == nil || ob["type"] != "shadowsocks" {
		t.Fatalf("shadowtls entry = %v", ob)
	}
	detour, _ := ob["_detourSpec"].(map[string]any)
	if detour["type"] != "shadowtls" || detour["password"] != "stpw" {
		t.Fatalf("detour = %v", detour)
	}

	sn := &model.Inbound{Listen: "203.0.113.9", Port: 8444, Protocol: model.Snell,
		Settings: `{"psk":"sharedpsk","obfsMode":"tls"}`}
	ob = svc.buildOutbound(subReq, sn, client, map[string]any{"network": "tcp", "security": "none"}, "sn")
	if ob == nil || ob["type"] != "snell" || ob["psk"] != "sharedpsk" || ob["userkey"] != "uk" {
		t.Fatalf("snell = %v", ob)
	}

	at := &model.Inbound{Listen: "203.0.113.9", Port: 8445, Protocol: model.AnyTLS, Settings: `{}`}
	ob = svc.buildOutbound(subReq, at, client, map[string]any{"network": "tcp", "security": "tls",
		"tlsSettings": map[string]any{"serverName": "at.example.com"}}, "at")
	if ob == nil || ob["type"] != "anytls" || ob["password"] != "pw" {
		t.Fatalf("anytls = %v", ob)
	}

	for _, proto := range []model.Protocol{model.Mieru, model.TrustTunnel, model.MASQUE} {
		ib := &model.Inbound{Listen: "203.0.113.9", Port: 8446, Protocol: proto, Settings: `{}`}
		if ob := svc.buildOutbound(subReq, ib, client, map[string]any{"network": "tcp", "security": "none"}, "x"); ob != nil {
			t.Fatalf("%s must be excluded from sing-box, got %v", proto, ob)
		}
	}
}

// §6: the delivered sing-box document for a DB-backed subscription parses
// and carries selector + entries.
func TestGetSingboxDocument(t *testing.T) {
	subReq := s6Service(t)
	db := database.GetDB()
	priv, pub := realityKeyPair(t)
	in := &model.Inbound{Port: 443, Protocol: model.VLESS, Enable: true, Tag: "sb-vless", Remark: "vless",
		Settings:       `{"clients":[{"email":"sb@example.test","id":"11111111-1111-1111-1111-111111111111","subId":"sbsub"}]}`,
		StreamSettings: `{"network":"tcp","security":"reality","realitySettings":{"serverNames":["www.example.com"],"shortIds":["abcd"],"privateKey":"` + priv + `"}}`}
	if err := db.Create(in).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	rec := &model.ClientRecord{Email: "sb@example.test", SubID: "sbsub", UUID: "11111111-1111-1111-1111-111111111111", Enable: true}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: in.Id}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	out, _, err := NewSubSingboxService(subReq).GetSingbox("sbsub", "sub.example.com")
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("document does not parse: %v\n%s", err, out)
	}
	if !strings.Contains(out, pub) {
		t.Fatalf("derived public key missing from document:\n%s", out)
	}
	obs, _ := doc["outbounds"].([]any)
	var hasSelector bool
	for _, o := range obs {
		if m, _ := o.(map[string]any); m["type"] == "selector" {
			hasSelector = true
		}
	}
	if !hasSelector {
		t.Fatalf("no selector outbound:\n%s", out)
	}
}

// §6 templates: a sing-box template wraps the fragments; a broken stored
// template falls back to the built-in document.
func TestSingboxTemplateWrapAndFallback(t *testing.T) {
	subReq := s6Service(t)
	svc := NewSubSingboxService(subReq)
	svc.SetTemplate(`{"custom":true,"outbounds":{{ .Outbounds }},"email":"{{ .Email }}"}`)
	// Render through the same helper GetSingbox uses.
	ctx := subReq.templateContext("sbsub", "sub.example.com", "u@example.test", "tag1", trafficForTemplate())
	ctx.Outbounds = `[{"type":"direct","tag":"direct"}]`
	out := renderClientTemplate(service.ClientTemplateSingbox, svc.template, ctx, `{"builtin":true}`)
	if !strings.Contains(out, `"custom":true`) || !strings.Contains(out, "u@example.test") {
		t.Fatalf("templated out = %s", out)
	}
	broken := renderClientTemplate(service.ClientTemplateSingbox, `{"x":{{ .Nope }}}`, ctx, `{"builtin":true}`)
	if broken != `{"builtin":true}` {
		t.Fatalf("broken template must fall back, got %s", broken)
	}
}

// §6: raw share links for the sidecar families (fork parity).
func TestSidecarRawLinks(t *testing.T) {
	mk := func(id int, proto model.Protocol, settings, stream string, client model.Client) (*SubService, *model.Inbound) {
		s := s6Service(t)
		ib := &model.Inbound{Id: id, Listen: "203.0.113.9", Port: 8443, Protocol: proto, Remark: "r", Settings: settings, StreamSettings: stream}
		s.primeLinkClients(id, []model.Client{client}, true)
		return s, ib
	}
	s, ib := mk(901, model.MASQUE, `{"clients":[]}`, `{"network":"masque","security":"tls","masqueSettings":{"path":"/.well-known/masque/ip/*/*/"}`, model.Client{Email: "u@example.com", Password: "mpass"})
	// fix the stream json (balanced braces)
	ib.StreamSettings = `{"network":"masque","security":"tls","masqueSettings":{"path":"/.well-known/masque/ip/*/*/"},"tlsSettings":{"alpn":["h3"]}}`
	link := s.genMasqueLink(ib, "u@example.com")
	if !strings.HasPrefix(link, "masque://u%40example.com:mpass@") || !strings.Contains(link, "path=") {
		t.Fatalf("masque link wrong: %s", link)
	}
	s2, ib2 := mk(902, model.AnyTLS, `{"clients":[]}`, `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"example.com"}}`, model.Client{Email: "u@example.com", Password: "apass"})
	if l := s2.genAnytlsLink(ib2, "u@example.com"); !strings.HasPrefix(l, "anytls://apass@") {
		t.Fatalf("anytls link wrong: %s", l)
	}
	s3, ib3 := mk(903, model.Naive, `{"network":"tcp","clients":[]}`, `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"example.com"}}`, model.Client{Email: "u@example.com", Password: "npass"})
	if l := s3.genNaiveLink(ib3, "u@example.com"); !strings.HasPrefix(l, "naive+https://u%40example.com:npass@") {
		t.Fatalf("naive link wrong: %s", l)
	}
	s4, ib4 := mk(904, model.Mieru, `{"transport":"tcp","clients":[]}`, `{}`, model.Client{Email: "u@example.com", Password: "ppass"})
	if l := s4.genMieruLink(ib4, "u@example.com"); !strings.HasPrefix(l, "mierus://u%40example.com:ppass@") || !strings.Contains(l, "protocol=TCP") {
		t.Fatalf("mieru link wrong: %s", l)
	}
}
