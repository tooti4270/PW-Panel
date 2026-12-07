package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// Node side of the §4 sing-box lane: the engines + auxlimits documents
// for AGENT nodes (§3 driver), mirroring the fork's node_engines.go
// wire shapes (the agent's own types — cmd/pw-panel-node/engines.go /
// auxlimits.go — are the contract).
//
// When a node has sidecar inbounds, the panel renders the engines
// document (the sing-box config for the node's sidecar set + the TLS
// files it references, collected by the node cert sink) and pushes it
// via PushEngines; the auxlimits document carries the resolved
// per-inbound IP caps for the same set via PushAuxLimits. The mieru /
// trusttunnel halves of the engines document arrive in §5 — the
// document type already carries their slots so they slot in without a
// wire change.

// agentEnginesDoc mirrors the agent's enginesDoc.
type agentEnginesDoc struct {
	Singbox     *agentSingboxDoc `json:"singbox,omitempty"`
	Mieru       *agentDaemonDoc  `json:"mieru,omitempty"`
	TrustTunnel *agentDaemonDoc  `json:"trusttunnel,omitempty"`
	// OpenVPN carries the same daemon payload shape (rendered server
	// config + hook scripts + key material as Files). Agent builds
	// that predate the openvpn engine ignore the slot; the panel-side
	// render is complete so a supporting agent needs no panel change.
	OpenVPN *agentDaemonDoc `json:"openvpn,omitempty"`
}

type agentSingboxDoc struct {
	Config json.RawMessage   `json:"config,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
}

type agentDaemonDoc struct {
	Inbounds []agentDaemonInbound `json:"inbounds"`
}

type agentDaemonInbound struct {
	Id     int               `json:"id"`
	Config json.RawMessage   `json:"config,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
}

// agentAuxLimitsDoc mirrors the agent's auxLimitsDoc. Shapes is the
// per-port speed-shape list, resolved since §10 from the inbound
// speed-limit model (auxShapesForInbounds in speedlimit.go).
type agentAuxLimitsDoc struct {
	IPCaps []agentAuxIPCapInbound `json:"ipCaps"`
	Shapes []agentAuxShape        `json:"shapes"`
}

type agentAuxIPCapInbound struct {
	Tag      string                    `json:"tag"`
	ConnTags []string                  `json:"connTags"`
	Caps     map[string]sidecarIPCap   `json:"caps"`
}

type agentAuxShape struct {
	Port    int   `json:"port"`
	TCP     bool  `json:"tcp"`
	UDP     bool  `json:"udp"`
	DownBps int64 `json:"downBps"`
	UpBps   int64 `json:"upBps"`
}

// nodeSidecarSet loads one agent node's sidecar inbounds (rows whose
// NodeID is the node) with their clients, in the local lane's shapes.
func (s *NodeService) nodeSidecarSet(node *model.Node) ([]*model.Inbound, map[int][]model.Client, map[string]bool, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	if err := db.Model(&model.Inbound{}).Where("node_id = ?", node.Id).Find(&inbounds).Error; err != nil {
		return nil, nil, nil, err
	}
	var inboundSvc InboundService
	var clientSvc ClientService
	_ = inboundSvc
	var set []*model.Inbound
	clientsBy := map[int][]model.Client{}
	enableByEmail := map[string]bool{}
	for _, ib := range inbounds {
		if !ib.Enable || !IsSidecarShaped(ib) {
			continue
		}
		clients, err := clientSvc.ListForInbound(nil, ib.Id)
		if err != nil {
			return nil, nil, nil, err
		}
		clients = overlaySidecarCredentials(ib, clients)
		clientsBy[ib.Id] = clients
		for _, c := range clients {
			enableByEmail[sbAccountKey(c.Email)] = c.Enable
		}
		set = append(set, ib)
	}
	return set, clientsBy, enableByEmail, nil
}

// nodeDaemonSet loads one agent node's mieru/trusttunnel inbounds
// (rows whose NodeID is the node) with their clients — the daemon
// halves of the engines document (§5).
func (s *NodeService) nodeDaemonSet(node *model.Node, want model.Protocol) ([]*model.Inbound, map[int][]model.Client, map[string]bool, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	if err := db.Model(&model.Inbound{}).Where("node_id = ?", node.Id).Find(&inbounds).Error; err != nil {
		return nil, nil, nil, err
	}
	var clientSvc ClientService
	var set []*model.Inbound
	clientsBy := map[int][]model.Client{}
	enableByEmail := map[string]bool{}
	for _, ib := range inbounds {
		if !ib.Enable || ib.Protocol != want {
			continue
		}
		clients, err := clientSvc.ListForInbound(nil, ib.Id)
		if err != nil {
			return nil, nil, nil, err
		}
		clients = overlaySidecarCredentials(ib, clients)
		clientsBy[ib.Id] = clients
		for _, c := range clients {
			enableByEmail[sbAccountKey(c.Email)] = c.Enable
		}
		set = append(set, ib)
	}
	return set, clientsBy, enableByEmail, nil
}

// NodeEnginesDocument renders one agent node's engines document: the
// sing-box half for the node's sidecar set (nil when the node has no
// sidecar inbounds — the caller then pushes nothing, and the agent
// keeps its last state only when a document was pushed before; an
// explicit empty singbox document is rendered when the set is empty
// but the node previously had one — tracked by the caller via
// pushNodeSidecarEngines' always-push discipline below), plus the
// mieru and trusttunnel daemon halves (§5): the same renderers the
// local daemons run (RenderMieruConfig / renderTrustTunnelConfigs
// against basenames), with the TrustTunnel cert pair the panel
// persists — the node serves the very certificate the clients' links
// pin.
func (s *NodeService) NodeEnginesDocument(node *model.Node) (*agentEnginesDoc, []byte, error) {
	set, clientsBy, enableByEmail, err := s.nodeSidecarSet(node)
	if err != nil {
		return nil, nil, err
	}
	sink := &nodeCertSink{Files: map[string]string{}}
	render, err := renderSingboxConfig(set, clientsBy, enableByEmail, sink)
	if err != nil {
		return nil, nil, err
	}
	doc := &agentEnginesDoc{
		Singbox:     &agentSingboxDoc{Config: render.Config, Files: sink.Files},
		Mieru:       &agentDaemonDoc{Inbounds: []agentDaemonInbound{}},
		TrustTunnel: &agentDaemonDoc{Inbounds: []agentDaemonInbound{}},
	}
	mieruSet, mClients, mEnable, err := s.nodeDaemonSet(node, model.Mieru)
	if err != nil {
		return nil, nil, err
	}
	for _, ib := range mieruSet {
		data, _, rerr := RenderMieruConfig(ib, mClients[ib.Id], mEnable)
		if rerr != nil {
			return nil, nil, rerr
		}
		if len(data) == 0 {
			continue // no servable users: the daemon has nobody to serve
		}
		doc.Mieru.Inbounds = append(doc.Mieru.Inbounds, agentDaemonInbound{Id: ib.Id, Config: data})
	}
	ttSet, tClients, tEnable, err := s.nodeDaemonSet(node, model.TrustTunnel)
	if err != nil {
		return nil, nil, err
	}
	for _, ib := range ttSet {
		files, _, rerr := renderTrustTunnelConfigs(ib, tClients[ib.Id], tEnable, "")
		if rerr != nil {
			return nil, nil, rerr
		}
		if len(files) == 0 {
			continue
		}
		certPEM, keyPEM, cerr := loadOrCreateTrustTunnelCert(trusttunnelWorkDir(ib.Id), trustTunnelHostname(ib))
		if cerr != nil {
			return nil, nil, cerr
		}
		entry := agentDaemonInbound{Id: ib.Id, Files: map[string]string{
			"cert.pem": string(certPEM), "key.pem": string(keyPEM),
		}}
		for name, data := range files {
			entry.Files[name] = string(data)
		}
		doc.TrustTunnel.Inbounds = append(doc.TrustTunnel.Inbounds, entry)
	}
	doc.OpenVPN = &agentDaemonDoc{Inbounds: []agentDaemonInbound{}}
	ovpnSet, _, _, err := s.nodeDaemonSet(node, model.OpenVPN)
	if err != nil {
		return nil, nil, err
	}
	for _, ib := range ovpnSet {
		// Node renders reference basenames (the agent writes the files
		// into the daemon's workdir); the hook scripts call the panel
		// URL the inbound's settings carry. The local node needs no
		// operator-supplied URL: its agent runs on this host, so an
		// unset hookBaseUrl falls back to the panel's own loopback
		// hook URL, exactly like the panel-local lane.
		st := parseOpenVPNSettings(ib)
		hookURL := ""
		if st.HookBaseURL != "" {
			hookURL = strings.TrimSuffix(st.HookBaseURL, "/") + "/openvpn/hook"
		} else if IsLoopbackNode(node) {
			hookURL = LocalHookURL()
		}
		files, rerr := RenderOpenVPNFiles(ib, "", hookURL)
		if rerr != nil {
			return nil, nil, rerr
		}
		entry := agentDaemonInbound{Id: ib.Id, Files: map[string]string{}}
		for name, data := range files {
			entry.Files[name] = string(data)
		}
		doc.OpenVPN.Inbounds = append(doc.OpenVPN.Inbounds, entry)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}
	return doc, raw, nil
}

// NodeAuxLimitsDocument computes one agent node's resolved auxiliary
// limits: the sing-box inbounds' per-account IP caps (enabled clients
// only, exactly the local worker's resolution) and the per-port speed
// shapes resolved from the §10 inbound speed-limit defaults.
func (s *NodeService) NodeAuxLimitsDocument(node *model.Node) (*agentAuxLimitsDoc, []byte, error) {
	set, clientsBy, enableByEmail, err := s.nodeSidecarSet(node)
	if err != nil {
		return nil, nil, err
	}
	doc := &agentAuxLimitsDoc{IPCaps: []agentAuxIPCapInbound{}, Shapes: auxShapesForInbounds(set)}
	for _, ib := range set {
		var enabled []model.Client
		for _, c := range clientsBy[ib.Id] {
			if singboxClientEnabled(c, enableByEmail) {
				enabled = append(enabled, c)
			}
		}
		if caps := sidecarIPCaps(ib, enabled); len(caps) > 0 {
			doc.IPCaps = append(doc.IPCaps, agentAuxIPCapInbound{
				Tag: ib.Tag, ConnTags: sidecarConnTags(ib), Caps: caps,
			})
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}
	return doc, raw, nil
}

// pushNodeSidecarEngines renders and pushes the engines + auxlimits
// documents to an agent node. Called from the agent sync's drift-heal
// (alongside the Xray config push) and safe to call standalone: both
// documents are full-state and hash-idempotent on the agent side, and
// an agent without the sing-box engine binary answers the engines push
// with an error the caller logs — the Xray config path is unaffected.
func (s *NodeService) pushNodeSidecarEngines(ctx context.Context, node *model.Node) {
	if config.NodeSyncDisabled() {
		return // PWPANEL_NODE_SYNC=off kill-switch: no engines push.
	}
	if node == nil || !node.IsAgent() {
		return
	}
	// Capability gate: only push engines to an agent that reports one
	// of the engines (status engines list, §3 probe → AgentEngines).
	if !nodeHasEngine(node, engineSingbox) && !nodeHasEngine(node, engineMieru) &&
		!nodeHasEngine(node, engineTrustTunnel) && !nodeHasEngine(node, engineOpenVPN) &&
		!s.nodeHasSidecarRows(node) && !s.nodeHasDaemonRows(node) {
		return
	}
	driver, err := agentDriverFor(node)
	if err != nil {
		logger.Warningf("agent engines: node %d (%s) driver failed: %v", node.Id, node.Name, err)
		return
	}
	_, enginesRaw, err := s.NodeEnginesDocument(node)
	if err != nil {
		logger.Warningf("agent engines: node %d (%s) render failed: %v", node.Id, node.Name, err)
		return
	}
	if err := driver.PushEngines(ctx, enginesRaw); err != nil {
		logger.Warningf("agent engines: node %d (%s) push failed: %v", node.Id, node.Name, err)
		return
	}
	_, auxRaw, err := s.NodeAuxLimitsDocument(node)
	if err != nil {
		logger.Warningf("agent auxlimits: node %d (%s) render failed: %v", node.Id, node.Name, err)
		return
	}
	if err := driver.PushAuxLimits(ctx, auxRaw); err != nil {
		logger.Warningf("agent auxlimits: node %d (%s) push failed: %v", node.Id, node.Name, err)
	}
}

func (s *NodeService) nodeHasSidecarRows(node *model.Node) bool {
	set, _, _, err := s.nodeSidecarSet(node)
	return err == nil && len(set) > 0
}

// nodeHasDaemonRows reports whether the node carries any mieru or
// trusttunnel inbound (§5 daemon halves of the engines document).
func (s *NodeService) nodeHasDaemonRows(node *model.Node) bool {
	for _, p := range []model.Protocol{model.Mieru, model.TrustTunnel, model.OpenVPN} {
		if set, _, _, err := s.nodeDaemonSet(node, p); err == nil && len(set) > 0 {
			return true
		}
	}
	return false
}

// nodeHasEngine reports whether the node's last agent status listed
// the named engine (AgentEngines is the comma-joined engines list the
// §3 probe records).
func nodeHasEngine(node *model.Node, engine string) bool {
	if node == nil || node.AgentEngines == "" {
		return false
	}
	for _, e := range splitComma(node.AgentEngines) {
		if e == engine {
			return true
		}
	}
	return false
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			out = append(out, cur)
			cur = ""
		} else if r != ' ' {
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
