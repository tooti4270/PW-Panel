package service

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §10 presets: the built-in shelf + sanitize (clients stripped on save).
func TestBuiltinPresetsShelf(t *testing.T) {
	presets := BuiltinPresets()
	if len(presets) != 7 {
		t.Fatalf("builtin presets = %d; want 7", len(presets))
	}
	want := []string{"VLESS + REALITY (TCP)", "VLESS + WS + TLS", "VMess + WS + TLS", "Trojan + TLS", "Hysteria2", "Shadowsocks", "WireGuard"}
	for i, name := range want {
		if presets[i].Name != name {
			t.Errorf("preset %d = %q; want %q", i, presets[i].Name, name)
		}
		if !presets[i].Builtin {
			t.Errorf("preset %q not marked builtin", name)
		}
	}
}

func TestSanitizePresetStripsClients(t *testing.T) {
	data := `{"protocol":"vless","settings":{"clients":[{"email":"a@b"}],"decryption":"none"},"streamSettings":{"network":"tcp"}}`
	clean, err := SanitizePresetData(data)
	if err != nil {
		t.Fatalf("sanitize: %v", err)
	}
	if strings.Contains(clean, "clients") || strings.Contains(clean, "a@b") {
		t.Errorf("sanitized preset still carries clients: %s", clean)
	}
	if _, err := SanitizePresetData(`{"settings":{}}`); err == nil {
		t.Error("preset without protocol must be refused")
	}
	if _, err := SanitizePresetData(`not json`); err == nil {
		t.Error("non-JSON preset must be refused")
	}
}

// §10 Exit-via binding: rule maintenance on the template document.
func TestBindingRuleMaintenance(t *testing.T) {
	tpl := `{"outbounds":[{"tag":"direct"},{"tag":"warp-out"}],"routing":{"rules":[{"type":"field","network":"tcp,udp","outboundTag":"direct"}]}}`
	tags, err := TemplateOutboundTags(tpl)
	if err != nil || len(tags) != 2 || tags[1] != "warp-out" {
		t.Fatalf("outbound tags = %v, err %v", tags, err)
	}
	updated, err := ApplyBinding(tpl, "in-443", "warp-out")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	bindings, err := BindingsFromTemplate(updated)
	if err != nil || bindings["in-443"] != "warp-out" {
		t.Fatalf("bindings = %v, err %v", bindings, err)
	}
	// The binding rule is prepended (first-match wins in xray routing).
	if !strings.HasPrefix(strings.ReplaceAll(updated, " ", ""), `{"outbounds"`) {
		t.Fatalf("template mangled: %s", updated)
	}
	// A shared rule (several inbound tags) is never claimed as a binding.
	shared := `{"routing":{"rules":[{"type":"field","inboundTag":["a","b"],"outboundTag":"x"}]}}`
	b2, _ := BindingsFromTemplate(shared)
	if len(b2) != 0 {
		t.Errorf("shared rule claimed as binding: %v", b2)
	}
	// Removing restores no binding; a no-op set is byte-identical.
	removed, err := ApplyBinding(updated, "in-443", "")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	b3, _ := BindingsFromTemplate(removed)
	if len(b3) != 0 {
		t.Errorf("binding survived removal: %v", b3)
	}
	same, err := ApplyBinding(tpl, "in-443", "")
	if err != nil || same != tpl {
		t.Errorf("no-op remove changed the template")
	}
}

// §10 decoy: handler serves the neutral page; the default is appended
// only when no catch-all exists.
func TestDecoyHandlerAndDefault(t *testing.T) {
	rec := httptest.NewRecorder()
	DecoyHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/anything", nil))
	if rec.Code != 200 {
		t.Fatalf("decoy status = %d; want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "temporarily unavailable") {
		t.Errorf("decoy page missing its text")
	}
	for _, fingerprint := range []string{"PW-Panel", "pw-panel", "x-ui", "Xray"} {
		if strings.Contains(body, fingerprint) {
			t.Errorf("decoy page leaks fingerprint %q", fingerprint)
		}
	}
	out := withDecoyDefault([]map[string]any{{"dest": "127.0.0.1:8443", "name": "a.com"}})
	if len(out) != 2 || out[1]["dest"] != DecoyDest() {
		t.Errorf("decoy default not appended last: %v", out)
	}
	withCatchAll := []map[string]any{{"dest": "127.0.0.1:8443"}}
	if got := withDecoyDefault(withCatchAll); len(got) != 1 {
		t.Errorf("decoy appended despite operator catch-all: %v", got)
	}
}

// §10 speed documents: resolution, arming, merging, shapes.
func TestComputeSpeedLimits(t *testing.T) {
	inb := &model.Inbound{Id: 1, Enable: true, Protocol: model.VLESS, Port: 443,
		SpeedLimitEnable: true, SpeedLimitDown: 512} // non-separate: mirrors to up
	clients := map[int][]model.Client{
		1: {
			{Email: "plain@test", Enable: true},
			{Email: "vip@test", Enable: true, SpeedLimitDown: 1024},
			{Email: "off@test", Enable: false},
		},
	}
	users := computeSpeedLimits([]*model.Inbound{inb}, clients, map[string]int64{})
	byEmail := map[string]speedLimitUser{}
	for _, u := range users {
		byEmail[u.Email] = u
	}
	if u := byEmail["plain@test"]; u.DownBps != 512*1024 || u.UpBps != 512*1024 {
		t.Errorf("plain = %+v; want 512KB/s both ways", u)
	}
	if u := byEmail["vip@test"]; u.DownBps != 1024*1024 || u.UpBps != 512*1024 {
		t.Errorf("vip = %+v; want down override 1024KB/s, up inherited 512KB/s", u)
	}
	if _, ok := byEmail["off@test"]; ok {
		t.Error("disabled client published")
	}
	// Arming: threshold 1000 not yet reached → nothing published.
	inb2 := &model.Inbound{Id: 2, Enable: true, Protocol: model.VLESS, Port: 8443,
		SpeedLimitEnable: true, SpeedLimitDown: 512, SpeedLimitAfter: 1000}
	users = computeSpeedLimits([]*model.Inbound{inb2}, map[int][]model.Client{2: {{Email: "plain@test", Enable: true}}}, map[string]int64{"plain@test": 999})
	if len(users) != 0 {
		t.Errorf("unarmed limit published: %+v", users)
	}
	users = computeSpeedLimits([]*model.Inbound{inb2}, map[int][]model.Client{2: {{Email: "plain@test", Enable: true}}}, map[string]int64{"plain@test": 1000})
	if len(users) != 1 {
		t.Errorf("armed limit missing: %+v", users)
	}
	// Shapes: one per limited inbound port.
	shapes := auxShapesForInbounds([]*model.Inbound{inb})
	if len(shapes) != 1 || shapes[0].Port != 443 || shapes[0].DownBps != 512*1024 {
		t.Errorf("shapes = %+v", shapes)
	}
}
