package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/crypto/nodetoken"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/maskcompat"
	"github.com/tooti4270/pw-panel/v3/internal/web/runtime"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// PW-Panel §3: the panel side of the lightweight pw-panel-node agent
// flavour. The wire driver lives in internal/web/runtime/agent.go; this
// file owns everything that needs the panel's own state: agent-secret
// encryption at rest, rendering the node's complete Xray config,
// folding agent traffic into the panel's accounting, and the periodic
// per-node sync (status + traffic + online + drift heal).

// --- Agent-secret encryption at rest ----------------------------------
//
// New agent tokens and egress-proxy passwords are stored with the
// panel's nodetoken codec (the same at-rest scheme as panel-node API
// tokens). Rows migrated from the fork panel carry the fork's scheme
// instead: AES-256-GCM under a key derived as SHA-256 of the panel
// `secret` setting, stored as base64(nonce || ciphertext). The resolver
// understands both, so a migrated node row keeps working with no
// re-enrolment; a value that decrypts under neither is an error the
// node's status surfaces, never a silent plaintext fallback — except
// for a not-yet-saved node (Id == 0, e.g. the form's test-connection),
// whose value is the plaintext the operator just typed.

func agentForkKey() ([]byte, error) {
	var settingService SettingService
	secret, err := settingService.GetSecret()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(secret)
	return sum[:], nil
}

func decryptAgentForkSecret(stored string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", err
	}
	key, err := agentForkKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("stored agent secret is too short")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func encryptAgentForkSecret(plain string) (string, error) {
	key, err := agentForkKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// decryptAgentSecret resolves one stored agent secret (token or proxy
// password) for node id to plaintext, accepting the nodetoken scheme
// and the fork-migrated scheme.
func decryptAgentSecret(nodeId int, stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if strings.HasPrefix(stored, "enc:") {
		return nodetoken.Decrypt(nodeId, stored)
	}
	if plain, err := decryptAgentForkSecret(stored); err == nil {
		return plain, nil
	}
	if nodeId == 0 {
		// Unsaved form value (test-connection before enrolment): the
		// operator's plaintext, not a stored ciphertext.
		return stored, nil
	}
	if !nodetoken.Enabled() {
		// Encryption off: legacy rows may hold plaintext.
		return stored, nil
	}
	return "", fmt.Errorf("cannot decrypt agent secret for node %d (panel secret rotated?)", nodeId)
}

// encryptAgentSecret stores one agent secret for node id under the
// panel's active nodetoken policy.
func encryptAgentSecret(nodeId int, plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return nodetoken.Encrypt(nodeId, plain)
}

// AgentTokenPlain is the runtime.AgentTokenResolver the Manager uses:
// it resolves the node's stored agent token to the plaintext the
// driver presents to the agent.
func AgentTokenPlain(n *model.Node) (string, error) {
	if n == nil {
		return "", errors.New("agent token: node is nil")
	}
	return decryptAgentSecret(n.Id, n.AgentToken)
}

// agentDriverFor builds a one-off driver for a node row (probe and
// test-connection paths, where the Manager's cache does not apply).
func agentDriverFor(n *model.Node) (*runtime.AgentDriver, error) {
	plain, err := AgentTokenPlain(n)
	if err != nil {
		return nil, err
	}
	return runtime.NewAgentDriver(n, plain)
}

// --- Probe --------------------------------------------------------------

// probeAgent answers a heartbeat/test-connection for an agent node from
// GET /node/v1/status: agent version rides in PanelVersion (prefixed so
// the UI can tell it apart from a panel build), core state in
// XrayState. There is no GUID, CPU or memory on an agent — those stay
// zero and the metrics are marked unavailable.
func (s *NodeService) probeAgent(ctx context.Context, n *model.Node) (HeartbeatPatch, error) {
	patch := HeartbeatPatch{LastHeartbeat: time.Now().Unix()}
	driver, err := agentDriverFor(n)
	if err != nil {
		patch.LastError = err.Error()
		return patch, err
	}
	start := time.Now()
	status, err := driver.Status(ctx)
	if err != nil {
		patch.LastError = err.Error()
		return patch, err
	}
	patch.LatencyMs = int(time.Since(start) / time.Millisecond)
	patch.PanelVersion = status.Version
	patch.UptimeSecs = uint64(status.UptimeSec)
	patch.UnavailableMetrics = []string{"cpu", "mem", "netUp", "netDown"}
	if status.CoreUp {
		patch.XrayState = "running"
	} else {
		patch.XrayState = "stopped"
		patch.XrayError = "agent reports its core is down"
	}
	// Persist the agent-only observed fields alongside the heartbeat.
	if n.Id > 0 {
		_ = database.GetDB().Model(model.Node{}).Where("id = ?", n.Id).Updates(map[string]any{
			"version":           status.Version,
			"core_up":           status.CoreUp,
			"engines":           strings.Join(status.Engines, ","),
			"agent_config_hash": status.ConfigHash,
			"last_seen":         patch.LastHeartbeat,
		}).Error
	}
	return patch, nil
}

// TestAgentConnection performs the enrolment handshake for the Nodes
// form: the pinned-TLS /node/v1/status call IS the fingerprint
// verification (the driver refuses a mismatched certificate before any
// application data flows), and the reply carries the agent version,
// core state and engine set the form reports back.
func (s *NodeService) TestAgentConnection(ctx context.Context, n *model.Node) (*runtime.AgentStatus, error) {
	driver, err := agentDriverFor(n)
	if err != nil {
		return nil, err
	}
	return driver.Status(ctx)
}

// --- Config rendering ---------------------------------------------------

// agentNodeOverDataLimit reports whether the node has served its
// DataLimit: such a node renders EMPTY (no inbounds), so the drift heal
// stops its core serving anyone. Raising the limit or resetting the
// node's usage renders the inbounds again and restores service.
func agentNodeOverDataLimit(n *model.Node) bool {
	return n.DataLimit > 0 && n.UsedTraffic >= n.DataLimit
}

// RenderNodeConfig renders ONE agent node's complete Xray config: the
// same template and per-inbound pipeline the local core render uses,
// over only this node's inbounds, with the node's egress proxy applied.
// It implements runtime.NodeConfigRenderer.
func (s *XrayService) RenderNodeConfig(_ context.Context, node *model.Node) ([]byte, error) {
	templateConfig, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	xrayConfig := &xray.Config{}
	if err := json.Unmarshal([]byte(templateConfig), xrayConfig); err != nil {
		return nil, err
	}
	xrayConfig.LogConfig = resolveXrayLogPaths(xrayConfig.LogConfig)
	xrayConfig.API = ensureAPIServices(xrayConfig.API)
	xrayConfig.Policy = ensureStatsPolicy(xrayConfig.Policy)
	xrayConfig.RouterConfig = stripDisabledRules(xrayConfig.RouterConfig)
	xrayConfig.OutboundConfigs = healOutboundStreams(xrayConfig.OutboundConfigs,
		liftXhttpSessionIDKeys, upgradeStreamLegacyXdns, upgradeStreamLegacyUDPHop, normalizeStreamUDPHop)
	xrayConfig.OutboundConfigs = dropXDriveOutboundsRefusedByCore(xrayConfig.OutboundConfigs)
	if err := transformAmneziaWGOutbounds(xrayConfig); err != nil {
		return nil, err
	}
	if xray.KernelTunBlocked() {
		xrayConfig.OutboundConfigs = forceUserspaceWireGuardTun(xrayConfig.OutboundConfigs)
	}

	// The template's metrics listener is the panel's own: an agent
	// core has no use for it (the agent reports through its own API),
	// and on a shared host it would collide with the panel's core.
	xrayConfig.Metrics = nil

	// The template's API inbound port is the panel's own local API
	// port. An agent core that shares a host with a panel (staging
	// rigs, all-in-one boxes) would collide with the panel's core on
	// it and fail to start at all, so agent renders shift the API
	// port by the node id — the agent learns the port from the applied
	// config, so any free port works, and on a dedicated host the
	// shift is a no-op in practice.
	for i := range xrayConfig.InboundConfigs {
		if xrayConfig.InboundConfigs[i].Tag == "api" && xrayConfig.InboundConfigs[i].Port > 0 {
			xrayConfig.InboundConfigs[i].Port += node.Id * 100
		}
	}

	if agentNodeOverDataLimit(node) {
		return json.Marshal(xrayConfig)
	}

	db := database.GetDB()
	var inbounds []*model.Inbound
	if err := db.Model(model.Inbound{}).
		Where("node_id = ? AND enable = ?", node.Id, true).
		Order("id ASC").Find(&inbounds).Error; err != nil {
		return nil, err
	}
	if err := attachClientStats(db, inbounds); err != nil {
		return nil, err
	}
	own := make([]*model.Inbound, 0, len(inbounds))
	for _, inbound := range inbounds {
		// §4 parity with the local render (xray.go): sidecar-shaped
		// inbounds (shadowtls/snell/anytls/naive, gecko Hysteria2, and
		// vless/vmess/trojan on quic/http transports) are served by the
		// node's sing-box engine, never its Xray core — the core rejects
		// those shapes outright (a gecko finalmask makes it refuse the
		// WHOLE config, every inbound on the node). They reach the agent
		// only through the engines document (NodeEnginesDocument). The
		// sidecar set has ONE source of truth — IsSidecarShaped, shared
		// with the local render; do not fork a second list here.
		if IsSidecarShaped(inbound) {
			logger.Warningf("agent node %q: skipping inbound %q (protocol %q is sidecar-shaped; served via the engines document)", node.Name, inbound.Tag, inbound.Protocol)
			continue
		}
		// In-process protocols of a full panel (mtproto, amneziawg)
		// cannot run on an agent at all (v3 serves them in-panel), and
		// protocols this panel does not know would make the core reject
		// the whole config — skip both, like the local render does.
		// TUIC is NOT in that set: the agent's core is the PW patched
		// core (§10, build/core), which serves TUIC in-core exactly as
		// the fork's node bundle did, so TUIC inbounds render here.
		switch inbound.Protocol {
		case model.VMESS, model.VLESS, model.Tunnel, model.HTTP, model.Trojan,
			model.Shadowsocks, model.Mixed, model.WireGuard, model.Hysteria,
			model.TUIC, model.MASQUE, model.Protocol("tun"), model.Protocol("socks"):
		default:
			logger.Warningf("agent node %q: skipping inbound %q (protocol %q not served by the agent core)", node.Name, inbound.Tag, inbound.Protocol)
			continue
		}
		rendered, err := s.nodeRenderInbound(inbound)
		if err != nil {
			return nil, err
		}
		xrayConfig.InboundConfigs = append(xrayConfig.InboundConfigs, *rendered.GenXrayInboundConfig())
		own = append(own, inbound)
	}
	xrayConfig.InboundConfigs = dropInboundsRefusedByXDrive(xrayConfig.InboundConfigs)

	if node.ProxyEnabled {
		if err := applyNodeProxy(xrayConfig, node, own); err != nil {
			return nil, err
		}
	}
	return json.Marshal(xrayConfig)
}

// nodeRenderInbound returns a copy of the inbound whose Settings carry
// the live client set — the same merge the local render performs
// (enabled clients from the client tables, traffic-disabled clients
// excluded, WireGuard clients converted to peers by GenXrayInboundConfig).
func (s *XrayService) nodeRenderInbound(inbound *model.Inbound) (*model.Inbound, error) {
	out := *inbound
	settings := map[string]any{}
	_ = json.Unmarshal([]byte(inbound.Settings), &settings)

	flowAllowed := !inbound.DisableFlow &&
		inboundCanEnableTlsFlow(string(inbound.Protocol), inbound.StreamSettings, inbound.Settings)
	var wireguardClientsByEmail map[string]model.Client
	if inbound.Protocol == model.WireGuard {
		if inboundClients, _ := ParseInboundSettingsClients(inbound.Settings); len(inboundClients) > 0 {
			wireguardClientsByEmail = make(map[string]model.Client, len(inboundClients))
			for _, client := range inboundClients {
				wireguardClientsByEmail[strings.ToLower(strings.TrimSpace(client.Email))] = client
			}
		}
	}
	dbClients, err := s.inboundService.clientService.ListForInbound(nil, inbound.Id)
	if err != nil {
		return nil, err
	}
	enableMap := make(map[string]bool, len(inbound.ClientStats))
	for _, clientTraffic := range inbound.ClientStats {
		enableMap[clientTraffic.Email] = clientTraffic.Enable
	}
	finalClients := make([]any, 0, len(dbClients))
	var wgPeers []any
	for i := range dbClients {
		c := dbClients[i]
		if enable, exists := enableMap[c.Email]; exists && !enable {
			continue
		}
		if !c.Enable {
			continue
		}
		flow := c.Flow
		if !flowAllowed {
			flow = ""
		}
		entry := map[string]any{"email": c.Email}
		switch inbound.Protocol {
		case model.VLESS:
			if c.ID != "" {
				entry["id"] = c.ID
			}
			if flow != "" {
				entry["flow"] = flow
			}
			if c.Reverse != nil {
				entry["reverse"] = c.Reverse
			}
		case model.VMESS:
			if c.ID != "" {
				entry["id"] = c.ID
			}
			if c.Security != "" {
				entry["security"] = c.Security
			}
		case model.Trojan:
			if c.Password != "" {
				entry["password"] = c.Password
			}
			if flow != "" {
				entry["flow"] = flow
			}
		case model.Shadowsocks:
			if c.Password != "" {
				entry["password"] = c.Password
			}
		case model.Hysteria:
			if c.Auth != "" {
				entry["auth"] = c.Auth
			}
		case model.TUIC:
			// The patched core's TUIC account shape (infra/conf
			// TuicClientConfigEntry): id + password, email carried by
			// the entry itself.
			if c.ID != "" {
				entry["id"] = c.ID
			}
			if c.Password != "" {
				entry["password"] = c.Password
			}
		case model.MASQUE:
			if c.Password != "" {
				entry["password"] = c.Password
			}
		case model.WireGuard:
			if inboundClient, ok := wireguardClientsByEmail[strings.ToLower(strings.TrimSpace(c.Email))]; ok {
				c.AllowedIPs = inboundClient.AllowedIPs
				c.PreSharedKey = inboundClient.PreSharedKey
				c.PublicKey = inboundClient.PublicKey
				c.WireguardDevices = inboundClient.WireguardDevices
				if inboundClient.KeepAlive == nil {
					c.KeepAlive = nil
				} else {
					keepalive := *inboundClient.KeepAlive
					c.KeepAlive = &keepalive
				}
			}
			wgPeers = append(wgPeers, model.WireguardPeersFromClient(c)...)
			continue
		}
		finalClients = append(finalClients, entry)
	}
	if inbound.Protocol == model.WireGuard {
		delete(settings, "clients")
		if wgPeers == nil {
			wgPeers = []any{}
		}
		settings["peers"] = wgPeers
	} else {
		if _, hadClients := settings["clients"]; hadClients || len(finalClients) > 0 {
			settings["clients"] = finalClients
		}
		if inbound.Protocol == model.Shadowsocks {
			raw, _ := json.Marshal(settings)
			if healed, ok := model.HealShadowsocksClientMethods(string(raw)); ok {
				_ = json.Unmarshal([]byte(healed), &settings)
			}
		}
	}
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	out.Settings = string(modifiedSettings)

	if len(inbound.StreamSettings) > 0 {
		var stream map[string]any
		_ = json.Unmarshal([]byte(inbound.StreamSettings), &stream)
		if tlsSettings, ok := stream["tlsSettings"].(map[string]any); ok {
			delete(tlsSettings, "settings")
		} else if realitySettings, ok := stream["realitySettings"].(map[string]any); ok {
			delete(realitySettings, "settings")
		}
		delete(stream, "externalProxy")
		if len(finalMaskRealityTcpMasks(stream)) > 0 {
			logger.Warningf("agent node inbound %q: dropping finalmask, incompatible with REALITY security", inbound.Tag)
			delete(stream, "finalmask")
		}
		dropEmptyRandPackets(stream["finalmask"])
		if dropped := stripIncompleteXmcMasks(stream); dropped > 0 {
			logger.Warningf("agent node inbound %q: dropping %d incomplete XMC finalmask mask(s)", inbound.Tag, dropped)
		}
		maskcompat.UpgradeLegacyXdns(stream["finalmask"])
		liftXhttpSessionIDKeys(stream)
		newStream, err := json.MarshalIndent(stream, "", "  ")
		if err != nil {
			return nil, err
		}
		out.StreamSettings = string(newStream)
	}
	return &out, nil
}

// applyNodeProxy rewrites a rendered node config so every one of the
// node's inbounds egresses through the node's upstream proxy instead of
// directly: it adds (or replaces) a "node-proxy" outbound and prepends
// a routing rule matching the node's inbound tags. Ported from the fork
// panel's NodeService.applyNodeProxy, unchanged in semantics — a failure
// fails the whole render on purpose, so the drift heal keeps the node's
// LAST config (proxy included) rather than pushing a render that
// silently drops the proxy.
func applyNodeProxy(config *xray.Config, node *model.Node, own []*model.Inbound) error {
	tags := make([]string, 0, len(own))
	for _, inbound := range own {
		if inbound.Enable && inbound.Tag != "" {
			tags = append(tags, inbound.Tag)
		}
	}
	if len(tags) == 0 {
		return nil
	}
	pass, err := decryptAgentSecret(node.Id, node.ProxyPass)
	if err != nil {
		return fmt.Errorf("node %d proxy password: %w", node.Id, err)
	}
	server := map[string]any{"address": node.ProxyHost, "port": node.ProxyPort}
	if node.ProxyUser != "" || pass != "" {
		server["users"] = []any{map[string]any{"user": node.ProxyUser, "pass": pass}}
	}
	protocol := "socks"
	if node.ProxyType == "http" {
		protocol = "http"
	}
	proxyOutbound := map[string]any{
		"tag":      "node-proxy",
		"protocol": protocol,
		"settings": map[string]any{"servers": []any{server}},
	}

	var obs []map[string]any
	if len(config.OutboundConfigs) > 0 {
		if err := json.Unmarshal(config.OutboundConfigs, &obs); err != nil {
			return fmt.Errorf("node %d proxy: parse template outbounds: %w", node.Id, err)
		}
	}
	replaced := false
	for i, ob := range obs {
		if tag, _ := ob["tag"].(string); tag == "node-proxy" {
			obs[i] = proxyOutbound
			replaced = true
			break
		}
	}
	if !replaced {
		obs = append(obs, proxyOutbound)
	}
	out, err := json.Marshal(obs)
	if err != nil {
		return err
	}
	config.OutboundConfigs = out

	routing := map[string]any{}
	if len(config.RouterConfig) > 0 {
		if err := json.Unmarshal(config.RouterConfig, &routing); err != nil {
			return fmt.Errorf("node %d proxy: parse template routing: %w", node.Id, err)
		}
	}
	rule := map[string]any{"type": "field", "inboundTag": tags, "outboundTag": "node-proxy"}
	rules, _ := routing["rules"].([]any)
	routing["rules"] = append([]any{rule}, rules...)
	rawRouting, err := json.Marshal(routing)
	if err != nil {
		return err
	}
	config.RouterConfig = rawRouting
	return nil
}

// --- Traffic folding ----------------------------------------------------

// scaleAgentTraffic multiplies a fetched counter set by the node's
// traffic coefficient. Only the fetched copy is scaled — the agent's
// own counters stay raw, and the node quota is charged separately with
// the raw total.
func scaleAgentTraffic(multiplier int, inboundTraffics []*xray.Traffic, clientTraffics []*xray.ClientTraffic) {
	if multiplier <= 1 {
		return
	}
	m := int64(multiplier)
	for _, t := range inboundTraffics {
		t.Up *= m
		t.Down *= m
	}
	for _, t := range clientTraffics {
		t.Up *= m
		t.Down *= m
		t.EmergencyUp *= m
		t.EmergencyDown *= m
	}
}

// foldAgentDaemonCounters turns the agent's CUMULATIVE daemon counters
// into delta records against the persisted baselines, and advances the
// baselines. A counter that moved backwards means the daemon restarted:
// its whole current value is the delta. Counters for emails the inbound
// does not know are skipped (the baseline still advances, so a later
// enrolment does not inherit a backlog). This path only sees data once
// an agent reports daemon counters — those arrive with the §4/§5 engine
// pushes; the core traffic path does not depend on it.
func foldAgentDaemonCounters(db *gorm.DB, node *model.Node, counters []runtime.AgentDaemonCounter) []*xray.ClientTraffic {
	if len(counters) == 0 {
		return nil
	}
	var inboundSvc InboundService
	knownByInbound := map[int]map[string]bool{}
	var out []*xray.ClientTraffic
	for _, c := range counters {
		known, ok := knownByInbound[c.InboundId]
		if !ok {
			known = map[string]bool{}
			if inbound, err := inboundSvc.GetInbound(c.InboundId); err == nil {
				if clients, err := inboundSvc.GetClients(inbound); err == nil {
					for _, cl := range clients {
						known[cl.Email] = true
					}
				}
			}
			knownByInbound[c.InboundId] = known
		}
		var prev model.NodeDaemonBaseline
		prevErr := db.Where("node_id = ? AND engine = ? AND inbound_id = ? AND email = ?",
			node.Id, c.Engine, c.InboundId, c.Email).First(&prev).Error
		var prevUp, prevDown int64
		if prevErr == nil {
			prevUp, prevDown = prev.Up, prev.Down
		}
		up := c.Up - prevUp
		if up < 0 {
			up = c.Up
		}
		down := c.Down - prevDown
		if down < 0 {
			down = c.Down
		}
		row := model.NodeDaemonBaseline{NodeId: node.Id, Engine: c.Engine, InboundId: c.InboundId, Email: c.Email, Up: c.Up, Down: c.Down}
		_ = db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "node_id"}, {Name: "engine"}, {Name: "inbound_id"}, {Name: "email"}},
			DoUpdates: clause.AssignmentColumns([]string{"up", "down"}),
		}).Create(&row).Error
		if !known[c.Email] || (up == 0 && down == 0) {
			continue
		}
		rec := &xray.ClientTraffic{Email: c.Email, Up: up, Down: down}
		if c.Engine == engineOpenVPN {
			// OpenVPN Phase 2: the delta covers the interval since
			// this counter's previous fold on this node; split it
			// between the normal and emergency pools by the
			// interval's overlap with the resolved window — the same
			// helper the panel-local lane uses.
			start, end := agentOvpnFoldInterval(node.Id, c.InboundId, c.Email)
			w, loc := ResolveEmergencyWindowForClient(c.Email)
			rec.Up, rec.Down, rec.EmergencyUp, rec.EmergencyDown = SplitIntervalBytes(rec.Up, rec.Down, start, end, w, loc)
		}
		out = append(out, rec)
	}
	return out
}

// agentOvpnFoldStamps remembers the previous fold instant per
// (node, inbound, email) OpenVPN counter for the emergency
// time-split; the first fold of a counter is a degenerate interval
// attributed by its end instant.
var agentOvpnFoldStamps = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func agentOvpnFoldInterval(nodeId, inboundId int, email string) (time.Time, time.Time) {
	now := time.Now()
	key := fmt.Sprintf("%d/%d/%s", nodeId, inboundId, email)
	agentOvpnFoldStamps.Lock()
	defer agentOvpnFoldStamps.Unlock()
	start, ok := agentOvpnFoldStamps.m[key]
	agentOvpnFoldStamps.m[key] = now
	if !ok {
		start = now
	}
	return start, now
}

// --- Periodic sync ------------------------------------------------------

// SyncAgentNode runs one sync tick for an agent node: status probe,
// traffic fold (multiplier-scaled, folded through the same AddTraffic
// sink as local traffic, node quota charged raw, counters confirmed
// reset only after a successful fold), online set, and the drift heal
// that re-pushes the rendered config when the agent's running hash
// differs. It mirrors the fork panel's ReconcileNodes + ConfirmNodeTraffic
// discipline. Returns the node's currently-online client emails.
func (s *NodeService) SyncAgentNode(ctx context.Context, node *model.Node) ([]string, error) {
	// PWPANEL_NODE_SYNC=off kill-switch (config.NodeSyncDisabled):
	// no sync tick at all — no probe side effects, no traffic fold,
	// and above all no config/engines push. Rig boots over a database
	// containing a real node row rely on this.
	if config.NodeSyncDisabled() {
		return nil, nil
	}
	mgr := runtime.GetManager()
	if mgr == nil {
		return nil, errors.New("agent sync: runtime manager is not configured")
	}
	rt, err := mgr.AgentFor(node)
	if err != nil {
		return nil, err
	}
	driver := rt.Driver()
	db := database.GetDB()

	status, err := driver.Status(ctx)
	if err != nil {
		_ = db.Model(model.Node{}).Where("id = ?", node.Id).Updates(map[string]any{
			"status": "offline", "core_up": false, "last_error": err.Error(),
		}).Error
		var inboundSvc InboundService
		inboundSvc.ClearNodeOnlineClients(node.Id)
		return nil, err
	}
	now := time.Now().Unix()
	_ = db.Model(model.Node{}).Where("id = ?", node.Id).Updates(map[string]any{
		"status":            "online",
		"last_heartbeat":    now,
		"last_seen":         now,
		"version":           status.Version,
		"panel_version":     status.Version,
		"core_up":           status.CoreUp,
		"engines":           strings.Join(status.Engines, ","),
		"agent_config_hash": status.ConfigHash,
		"uptime_secs":       status.UptimeSec,
		"last_error":        "",
	}).Error
	node.AgentConfigHash = status.ConfigHash

	var online []string
	if users, oerr := driver.Online(ctx); oerr == nil {
		online = users
		var inboundSvc InboundService
		tree := map[string][]string{}
		if len(users) > 0 && node.Guid != "" {
			tree[node.Guid] = users
		}
		inboundSvc.SetNodeOnlineTree(node.Id, tree)
	} else if errors.Is(oerr, runtime.ErrOnlineUnsupported) {
		// This agent build has no /node/v1/online (404): the driver
		// remembered it and logged once — degrade silently, no
		// warning every sync.
	} else {
		logger.Warningf("agent sync: node %d (%s) online fetch failed: %v", node.Id, node.Name, oerr)
	}

	traffic, terr := driver.Traffic(ctx)
	if terr != nil {
		logger.Warningf("agent sync: node %d (%s) traffic fetch failed: %v", node.Id, node.Name, terr)
	} else if traffic != nil {
		// The node's raw served volume this fetch, summed BEFORE the
		// multiplier scaling: the DataLimit quota is charged with what
		// the node really carried. The agent reports up/down separately,
		// so the directional split is charged alongside the total.
		var rawTotal, rawUp, rawDown int64
		for _, t := range traffic.InboundTraffics {
			rawTotal += t.Up + t.Down
			rawUp += t.Up
			rawDown += t.Down
		}
		clientTraffics := traffic.ClientTraffics
		if len(traffic.AuxClientTraffics) > 0 {
			clientTraffics = append(append([]*xray.ClientTraffic{}, clientTraffics...), traffic.AuxClientTraffics...)
		}
		if len(traffic.DaemonCounters) > 0 {
			deltas := foldAgentDaemonCounters(db, node, traffic.DaemonCounters)
			for _, d := range deltas {
				// The emergency share was split out of Up/Down but is
				// still volume the node really carried.
				rawTotal += d.Up + d.Down + d.EmergencyUp + d.EmergencyDown
				rawUp += d.Up + d.EmergencyUp
				rawDown += d.Down + d.EmergencyDown
			}
			clientTraffics = append(clientTraffics, deltas...)
		}
		scaleAgentTraffic(node.Multiplier, traffic.InboundTraffics, clientTraffics)
		if len(traffic.InboundTraffics) > 0 || len(clientTraffics) > 0 {
			var inboundSvc InboundService
			if _, _, ferr := inboundSvc.AddTraffic(traffic.InboundTraffics, clientTraffics); ferr != nil {
				// No reset, no quota charge: the counters keep
				// accumulating on the agent and are re-fetched — and
				// charged — exactly once, next tick.
				logger.Warningf("agent sync: node %d (%s) traffic fold failed: %v", node.Id, node.Name, ferr)
				return online, nil
			}
		}
		if rerr := driver.ResetTraffic(ctx); rerr != nil {
			logger.Warningf("agent sync: node %d (%s) traffic reset failed: %v", node.Id, node.Name, rerr)
			return online, nil
		}
		if rawTotal > 0 {
			if uerr := db.Model(model.Node{}).Where("id = ?", node.Id).
				Updates(map[string]any{
					"used_traffic": gorm.Expr("used_traffic + ?", rawTotal),
					"used_up":      gorm.Expr("used_up + ?", rawUp),
					"used_down":    gorm.Expr("used_down + ?", rawDown),
				}).Error; uerr != nil {
				logger.Warningf("agent sync: charging node %d (%s) usage failed: %v", node.Id, node.Name, uerr)
			}
			node.UsedTraffic += rawTotal
			node.UsedUp += rawUp
			node.UsedDown += rawDown
		}
	}

	// Drift heal: re-render and push when the agent's running config
	// hash differs from the render (or the node was marked dirty by an
	// edit the runtime could not push live). The agent restarts its
	// core only on an actual hash change, so an unchanged render is a
	// cheap no-op push.
	var xraySvc XrayService
	rendered, rerr := xraySvc.RenderNodeConfig(ctx, node)
	if rerr != nil {
		logger.Warningf("agent sync: node %d (%s) render failed: %v", node.Id, node.Name, rerr)
		return online, nil
	}
	if node.ConfigDirty || agentConfigHash(rendered) != status.ConfigHash {
		if perr := rt.PushConfig(ctx); perr != nil {
			logger.Warningf("agent sync: node %d (%s) config push failed: %v", node.Id, node.Name, perr)
		} else if node.ConfigDirty {
			_ = s.ClearNodeDirty(node.Id, node.ConfigDirtyAt)
		}
	}

	// §4: the sing-box engines + auxlimits documents ride the same
	// drift-heal tick (full-state, hash-idempotent on the agent).
	s.pushNodeSidecarEngines(ctx, node)

	// §10: the speed-limit document rides the same tick (full-state;
	// the agent reconciles its core sidecar against it).
	if serr := s.PushAgentSpeedLimits(ctx, node); serr != nil {
		logger.Warningf("agent speedlimits: node %d (%s) push failed: %v", node.Id, node.Name, serr)
	}
	return online, nil
}

// agentConfigHash mirrors the agent's own config hash (SHA-256 of the
// exact config bytes), so the drift heal can compare without asking.
func agentConfigHash(configJSON []byte) string {
	sum := sha256.Sum256(configJSON)
	return fmt.Sprintf("%x", sum)
}

// ResetAgentNodeUsage zeroes an agent node's accumulated UsedTraffic,
// so an over-limit node whose quota the operator wants to reopen
// serves again on the next sync's render.
func (s *NodeService) ResetAgentNodeUsage(id int) error {
	return database.GetDB().Model(model.Node{}).Where("id = ?", id).
		UpdateColumn("used_traffic", 0).Error
}

// PushAgentSpeedLimits renders the node's speed-limit document from
// the §10 model (inbound defaults + per-client overrides, resolved in
// speedlimit.go — the same schema the local core's sidecar file
// carries) and pushes it over /node/v1/speedlimits. §10 un-deferred
// this §3 hook. An empty-but-valid document is pushed when the node
// has no limited inbounds: that is how a removed limit is lifted.
func (s *NodeService) PushAgentSpeedLimits(ctx context.Context, node *model.Node) error {
	if config.NodeSyncDisabled() {
		return fmt.Errorf("%w: node sync disabled by PWPANEL_NODE_SYNC=off", runtime.ErrNodeSyncDisabled)
	}
	if node == nil || !node.IsAgent() {
		return fmt.Errorf("%w: speed limits push is agent-node only", runtime.ErrAgentUnsupported)
	}
	driver, err := agentDriverFor(node)
	if err != nil {
		return err
	}
	doc, err := NodeSpeedLimitDocument(node.Id)
	if err != nil {
		return err
	}
	return driver.PushSpeedLimits(ctx, doc)
}
