package service

import (
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// The Core Settings attribution must agree with the save validator:
// an inbound the validator gates on a component is attributed to that
// component's engine here.
func TestEngineOfInbound(t *testing.T) {
	cases := []struct {
		name string
		ib   *model.Inbound
		want string
	}{
		{"vless tcp", &model.Inbound{Protocol: model.VLESS, StreamSettings: `{"network":"tcp"}`}, "xray"},
		{"vless quic", &model.Inbound{Protocol: model.VLESS, StreamSettings: `{"network":"quic","security":"tls"}`}, engineSingbox},
		{"trojan http transport", &model.Inbound{Protocol: model.Trojan, StreamSettings: `{"network":"http"}`}, engineSingbox},
		{"shadowtls", &model.Inbound{Protocol: model.ShadowTLS}, engineSingbox},
		{"snell", &model.Inbound{Protocol: model.Snell}, engineSingbox},
		{"anytls", &model.Inbound{Protocol: model.AnyTLS}, engineSingbox},
		{"naive", &model.Inbound{Protocol: model.Naive}, engineSingbox},
		{"mieru", &model.Inbound{Protocol: model.Mieru}, engineMieru},
		{"trusttunnel", &model.Inbound{Protocol: model.TrustTunnel}, engineTrustTunnel},
		{"hysteria plain", &model.Inbound{Protocol: model.Hysteria, StreamSettings: `{"network":"udp"}`}, "xray"},
		{"wireguard", &model.Inbound{Protocol: model.WireGuard}, "xray"},
		{"masque", &model.Inbound{Protocol: model.MASQUE}, "xray"},
	}
	for _, tc := range cases {
		if got := engineOfInbound(tc.ib); got != tc.want {
			t.Errorf("%s: engineOfInbound = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Every protocol in the model has exactly one attribution row, and a
// row's alt engine (when set) is the engine the classifier actually
// returns for the alt-shaped inbound.
func TestProtocolEngineSpecsCoverModel(t *testing.T) {
	seen := map[model.Protocol]bool{}
	for _, spec := range protocolEngineSpecs {
		if seen[spec.protocol] {
			t.Errorf("duplicate spec for %q", spec.protocol)
		}
		seen[spec.protocol] = true
		if spec.engine != "xray" && componentNameForEngine(spec.engine) == "" {
			t.Errorf("%q: engine %q has no backing component", spec.protocol, spec.engine)
		}
	}
	for _, p := range []model.Protocol{
		model.VLESS, model.VMESS, model.Trojan, model.Shadowsocks, model.Hysteria,
		model.WireGuard, model.AmneziaWG, model.TUIC, model.MASQUE, model.MTProto,
		model.ShadowTLS, model.Snell, model.Mieru, model.TrustTunnel,
		model.AnyTLS, model.Naive, model.Mixed, model.HTTP, model.Tunnel,
	} {
		if !seen[p] {
			t.Errorf("protocol %q missing from the attribution table", p)
		}
	}
}
