package service

import (
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// Core overview (Core Settings page): the fork's core.html content
// model carried onto v3's engine set. The fork listed one card per
// installable VPN core (xl2tpd, pptpd, ocserv, …) plus the components
// registry; v3's data plane is four ENGINES instead — the Xray core,
// the sing-box sidecar and the mieru / TrustTunnel per-inbound
// daemons — so the cards and the protocol attribution are computed
// for those, from the same predicates the rest of the panel enforces
// with (IsSidecarShaped for the sing-box lane, the protocol match for
// the daemons). Nothing here invents a second opinion: if the save
// validator would gate an inbound on a component, this page attributes
// that inbound to the component's engine.
//
// Counts split local vs node-assigned rows: a node row's engine runs
// on the node (its engines document), not on this server, so folding
// the two together would misstate what this host serves.

// CoreEngineInfo is one engine card on the Core Settings page.
type CoreEngineInfo struct {
	Name      string `json:"name"` // xray | singbox | mieru | trusttunnel
	Title     string `json:"title"`
	Backend   string `json:"backend"`
	Builtin   bool   `json:"builtin"`
	Component string `json:"component,omitempty"` // on-demand component backing the engine, "" for the built-in core
	State     string `json:"state"`               // running | stopped | installed | notInstalled
	Version   string `json:"version"`
	// Inbounds counts LOCAL rows this engine serves; NodeInbounds the
	// node-assigned rows of the same shape (served on their node).
	Inbounds     int `json:"inbounds"`
	NodeInbounds int `json:"nodeInbounds"`
}

// ProtocolEngineInfo is one row of the protocol attribution table:
// which engine serves the protocol, whether that engine is usable on
// this server right now, and how many inbounds use it.
type ProtocolEngineInfo struct {
	Protocol string `json:"protocol"`
	// Engine is the engine a typical local inbound of this protocol
	// runs on. AltEngine, when non-empty, is the engine the protocol
	// moves to under the condition AltNote names (a translation key
	// suffix under pages.coreSettings.protocols).
	Engine    string `json:"engine"`
	AltEngine string `json:"altEngine,omitempty"`
	AltNote   string `json:"altNote,omitempty"`
	Component string `json:"component,omitempty"` // component the primary engine needs, "" for Xray
	Available bool   `json:"available"`           // primary engine usable locally now
	Inbounds  int    `json:"inbounds"`            // local rows on the primary engine
	AltInbd   int    `json:"altInbounds"`         // local rows on the alt engine
	NodeInbd  int    `json:"nodeInbounds"`        // node-assigned rows (either engine)
}

// CoreOverview is the Core Settings page's header data: engine cards
// plus the protocol attribution table.
type CoreOverview struct {
	Cores     []CoreEngineInfo     `json:"cores"`
	Protocols []ProtocolEngineInfo `json:"protocols"`
}

// engineOfInbound classifies one inbound to its engine using the same
// rules as the save validator: the daemon protocols by name, the
// sing-box lane by shape, everything else to the Xray core.
func engineOfInbound(ib *model.Inbound) string {
	switch ib.Protocol {
	case model.Mieru:
		return engineMieru
	case model.TrustTunnel:
		return engineTrustTunnel
	}
	if IsSidecarShaped(ib) {
		return engineSingbox
	}
	return "xray"
}

// protocolEngineSpec is the static half of the attribution table: the
// primary engine per protocol and the conditional lane, if any. The
// dynamic half (counts, availability) is computed per request.
type protocolEngineSpec struct {
	protocol  model.Protocol
	engine    string
	altEngine string
	altNote   string
}

var protocolEngineSpecs = []protocolEngineSpec{
	{model.VLESS, "xray", engineSingbox, "noteTransport"},
	{model.VMESS, "xray", engineSingbox, "noteTransport"},
	{model.Trojan, "xray", engineSingbox, "noteTransport"},
	{model.Shadowsocks, "xray", "", ""},
	{model.Hysteria, "xray", engineSingbox, "noteGecko"},
	{model.WireGuard, "xray", "", ""},
	{model.AmneziaWG, "xray", "", ""},
	{model.TUIC, "xray", "", ""},
	{model.MASQUE, "xray", "", ""},
	{model.MTProto, "xray", "", ""},
	{model.ShadowTLS, engineSingbox, "", ""},
	{model.Snell, engineSingbox, "", ""},
	{model.AnyTLS, engineSingbox, "", ""},
	{model.Naive, engineSingbox, "", ""},
	{model.Mieru, engineMieru, "", ""},
	{model.TrustTunnel, engineTrustTunnel, "", ""},
	{model.Mixed, "xray", "", ""},
	{model.HTTP, "xray", "", ""},
	{model.Tunnel, "xray", "", ""},
}

// CoreOverview computes the engine cards and the protocol attribution
// from the live inbound set and the component registry.
func (s *ComponentService) CoreOverview() CoreOverview {
	var inbounds []*model.Inbound
	if db := database.GetDB(); db != nil {
		if err := db.Model(&model.Inbound{}).Find(&inbounds).Error; err != nil {
			logger.Warning("core overview: listing inbounds failed:", err)
		}
	}

	// Per-engine and per-protocol tallies in one pass.
	engineLocal := map[string]int{}
	engineNode := map[string]int{}
	type protoTally struct{ primary, alt, node int }
	tallies := map[model.Protocol]*protoTally{}
	specByProtocol := map[model.Protocol]protocolEngineSpec{}
	for _, spec := range protocolEngineSpecs {
		specByProtocol[spec.protocol] = spec
		tallies[spec.protocol] = &protoTally{}
	}
	for _, ib := range inbounds {
		engine := engineOfInbound(ib)
		if ib.NodeID != nil {
			engineNode[engine]++
			if t := tallies[ib.Protocol]; t != nil {
				t.node++
			}
			continue
		}
		engineLocal[engine]++
		if t := tallies[ib.Protocol]; t != nil {
			if spec := specByProtocol[ib.Protocol]; spec.altEngine != "" && engine == spec.altEngine {
				t.alt++
			} else {
				t.primary++
			}
		}
	}

	// Engine cards. Component-backed engines take version/state from
	// the same catalog the Components block renders.
	catalog := map[string]ComponentOption{}
	for _, opt := range s.ComponentsCatalog() {
		catalog[opt.Name] = opt
	}
	var xs XrayService
	xrayState := "stopped"
	if xs.IsXrayRunning() {
		xrayState = "running"
	}
	cores := []CoreEngineInfo{
		{
			Name: "xray", Title: "Xray", Backend: "Xray-core", Builtin: true,
			State: xrayState, Version: xs.GetXrayVersion(),
			Inbounds: engineLocal["xray"], NodeInbounds: engineNode["xray"],
		},
	}
	for _, e := range []struct{ name, title, backend, component string }{
		{engineSingbox, "sing-box", "sing-box sidecar", "singbox"},
		{engineMieru, "mieru", "mita daemon", "mieru"},
		{engineTrustTunnel, "TrustTunnel", "TrustTunnel endpoint daemon", "trusttunnel"},
	} {
		opt := catalog[e.component]
		state := "notInstalled"
		if opt.Installed {
			state = "installed"
		}
		cores = append(cores, CoreEngineInfo{
			Name: e.name, Title: e.title, Backend: e.backend, Component: e.component,
			State: state, Version: opt.Version,
			Inbounds: engineLocal[e.name], NodeInbounds: engineNode[e.name],
		})
	}

	protocols := make([]ProtocolEngineInfo, 0, len(protocolEngineSpecs))
	for _, spec := range protocolEngineSpecs {
		t := tallies[spec.protocol]
		row := ProtocolEngineInfo{
			Protocol:  string(spec.protocol),
			Engine:    spec.engine,
			AltEngine: spec.altEngine,
			AltNote:   spec.altNote,
			Available: true,
			Inbounds:  t.primary,
			AltInbd:   t.alt,
			NodeInbd:  t.node,
		}
		if spec.engine != "xray" {
			row.Component = componentNameForEngine(spec.engine)
			row.Available = componentInstalled(row.Component)
		}
		protocols = append(protocols, row)
	}

	return CoreOverview{Cores: cores, Protocols: protocols}
}
