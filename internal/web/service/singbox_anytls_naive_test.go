package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §5: AnyTLS + Naive renderer goldens on the sing-box lane.

func anytlsStream(t *testing.T) string {
	crt, key := testCertLines(t)
	enc := func(lines []string) string {
		parts := make([]string, len(lines))
		for i, l := range lines {
			parts[i] = `"` + l + `"`
		}
		return strings.Join(parts, ",")
	}
	return `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"edge.example.local","certificates":[{"certificate":[` +
		enc(crt) + `],"key":[` + enc(key) + `]}]}}`
}

func naiveStream(t *testing.T) string {
	s := anytlsStream(t)
	return strings.Replace(s, `"network":"tcp"`, `"network":"naive"`, 1)
}

func TestRenderAnyTLSGolden(t *testing.T) {
	ib := &model.Inbound{Id: 179, Tag: "inbound-31005", Protocol: model.AnyTLS, Port: 31005,
		Settings:       `{"paddingScheme":["stop=8","0=30-30"]}`,
		StreamSettings: anytlsStream(t)}
	r, err := RenderSingboxConfig([]*model.Inbound{ib}, map[int][]model.Client{179: daemonClients()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Inbounds []map[string]any `json:"inbounds"`
	}
	if err := json.Unmarshal(r.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Inbounds) != 1 {
		t.Fatalf("inbounds = %v", cfg.Inbounds)
	}
	got := cfg.Inbounds[0]
	if got["type"] != "anytls" || got["listen_port"] != float64(31005) {
		t.Fatalf("anytls inbound = %v", got)
	}
	users, _ := got["users"].([]any)
	if len(users) != 2 || users[0].(map[string]any)["password"] != "pw-a" {
		t.Fatalf("anytls users = %v", users)
	}
	scheme, _ := got["padding_scheme"].([]any)
	if len(scheme) != 2 || scheme[0] != "stop=8" {
		t.Fatalf("padding_scheme = %v", got["padding_scheme"])
	}
	tls, _ := got["tls"].(map[string]any)
	if tls["enabled"] != true || tls["server_name"] != "edge.example.local" {
		t.Fatalf("anytls tls = %v", tls)
	}
	if !IsSidecarShaped(ib) || !IsSidecarInbound(&model.Inbound{Protocol: model.AnyTLS, Enable: true}) {
		t.Fatal("anytls must be a sidecar shape")
	}
}

func TestRenderNaiveGolden(t *testing.T) {
	ib := &model.Inbound{Id: 181, Tag: "inbound-31007", Protocol: model.Naive, Port: 31007,
		Settings:       `{"network":"tcp"}`,
		StreamSettings: naiveStream(t)}
	r, err := RenderSingboxConfig([]*model.Inbound{ib}, map[int][]model.Client{181: daemonClients()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(r.Config), `"type": "naive"`) {
		t.Fatalf("config lacks naive inbound:\n%s", r.Config)
	}
	var cfg struct {
		Inbounds []map[string]any `json:"inbounds"`
	}
	if err := json.Unmarshal(r.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	users, _ := cfg.Inbounds[0]["users"].([]any)
	if len(users) != 2 {
		t.Fatalf("naive users = %v", users)
	}
	u0 := users[0].(map[string]any)
	// Username falls back to the email (fork delivery rule).
	if u0["username"] != "user-a@example.local" || u0["password"] != "pw-a" {
		t.Fatalf("naive user = %v", u0)
	}
	if !IsSidecarShaped(ib) {
		t.Fatal("naive must be a sidecar shape")
	}
}
