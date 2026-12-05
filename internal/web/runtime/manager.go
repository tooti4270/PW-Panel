package runtime

import (
	"errors"
	"fmt"
	"sync"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

type NodeEgressResolver interface {
	NodeEgressProxyURL(nodeID int) string
}

type Manager struct {
	local Runtime

	mu             sync.RWMutex
	remotes        map[int]*Remote
	agents         map[int]*AgentRuntime
	overrides      map[int]Runtime // test-only: forces RuntimeFor to return a stub
	localOverride  Runtime         // test-only: forces RuntimeFor(nil) to return a stub
	egressResolver NodeEgressResolver
	// Agent-flavour wiring (PW-Panel §3), injected by the web layer:
	// the service package renders node configs and resolves agent
	// tokens, the runtime package only drives the wire protocol.
	agentRenderer NodeConfigRenderer
	agentTokens   AgentTokenResolver
}

func NewManager(localDeps LocalDeps) *Manager {
	return &Manager{
		local:   NewLocal(localDeps),
		remotes: make(map[int]*Remote),
	}
}

// SetRuntimeOverride makes RuntimeFor(nodeID) return rt instead of building a
// real Remote. Test seam for exercising node-dispatch paths without a network
// node; pass nil rt to clear.
func (m *Manager) SetRuntimeOverride(nodeID int, rt Runtime) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt == nil {
		delete(m.overrides, nodeID)
		return
	}
	if m.overrides == nil {
		m.overrides = make(map[int]Runtime)
	}
	m.overrides[nodeID] = rt
}

// SetLocalRuntimeOverride makes RuntimeFor(nil) return rt instead of the real
// local runtime. Test seam for exercising the local dispatch path (MTProto
// sidecar, local Xray) without a running child process; pass nil rt to clear.
func (m *Manager) SetLocalRuntimeOverride(rt Runtime) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.localOverride = rt
}

// SetAgentSupport injects the service-layer pieces the agent runtime
// needs (node config renderer + agent token resolver). Called once at
// server startup; without it, agent nodes fail their runtime lookup
// with a clear error instead of silently falling back to the panel
// remote driver, which an agent cannot answer.
func (m *Manager) SetAgentSupport(renderer NodeConfigRenderer, tokens AgentTokenResolver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.agentRenderer = renderer
	m.agentTokens = tokens
}

// AgentFor returns the agent runtime for an agent-flavour node,
// building (and caching) it on first use. It is the service sync's
// entry point to the driver for status/traffic/online, which have no
// Runtime-interface counterpart.
func (m *Manager) AgentFor(node *model.Node) (*AgentRuntime, error) {
	if node == nil || !node.IsAgent() {
		return nil, errors.New("node is not an agent node")
	}
	m.mu.RLock()
	if rt, ok := m.agents[node.Id]; ok && sameAgentIdentity(rt.node, node) {
		m.mu.RUnlock()
		return rt, nil
	}
	renderer, tokens := m.agentRenderer, m.agentTokens
	m.mu.RUnlock()
	if tokens == nil {
		return nil, errors.New("agent support is not configured on this panel")
	}
	plain, err := tokens(node)
	if err != nil {
		return nil, err
	}
	driver, err := NewAgentDriver(node, plain)
	if err != nil {
		return nil, err
	}
	rt := NewAgentRuntime(cloneRemoteNode(node), driver, renderer)
	m.mu.Lock()
	if m.agents == nil {
		m.agents = make(map[int]*AgentRuntime)
	}
	m.agents[node.Id] = rt
	m.mu.Unlock()
	return rt, nil
}

func sameAgentIdentity(a, b *model.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Id == b.Id &&
		a.Host == b.Host &&
		a.Address == b.Address &&
		a.AgentPort == b.AgentPort &&
		a.Port == b.Port &&
		a.CertFP == b.CertFP &&
		a.AgentToken == b.AgentToken
}

func (m *Manager) SetNodeEgressResolver(r NodeEgressResolver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.egressResolver = r
}

func (m *Manager) NodeEgressProxyURL(nodeID int) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.egressResolver == nil {
		return ""
	}
	return m.egressResolver.NodeEgressProxyURL(nodeID)
}

func (m *Manager) RuntimeFor(nodeID *int) (Runtime, error) {
	if nodeID == nil {
		m.mu.RLock()
		if m.localOverride != nil {
			rt := m.localOverride
			m.mu.RUnlock()
			return rt, nil
		}
		m.mu.RUnlock()
		return m.local, nil
	}
	m.mu.RLock()
	if rt, ok := m.overrides[*nodeID]; ok {
		m.mu.RUnlock()
		return rt, nil
	}
	if rt, ok := m.remotes[*nodeID]; ok {
		m.mu.RUnlock()
		return rt, nil
	}
	m.mu.RUnlock()

	m.mu.Lock()
	if rt, ok := m.remotes[*nodeID]; ok {
		m.mu.Unlock()
		return rt, nil
	}
	n, err := loadNode(*nodeID)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if !n.Enable {
		m.mu.Unlock()
		return nil, errors.New("node " + n.Name + " is disabled")
	}
	if n.IsAgent() {
		// AgentFor takes the manager lock itself; release ours first.
		m.mu.Unlock()
		return m.AgentFor(n)
	}
	rt := NewRemote(n, m.egressResolver)
	m.remotes[*nodeID] = rt
	m.mu.Unlock()
	return rt, nil
}

func (m *Manager) Local() Runtime { return m.local }

func (m *Manager) RemoteFor(node *model.Node) (*Remote, error) {
	if node == nil {
		return nil, errors.New("node is nil")
	}
	if node.IsAgent() {
		// Agent nodes have no panel API: the snapshot/adoption machinery
		// behind Remote cannot speak to them. Their sync runs through
		// AgentFor + the service-layer agent sync instead.
		return nil, fmt.Errorf("%w: node %q is an agent node", ErrAgentUnsupported, node.Name)
	}
	m.mu.RLock()
	if rt, ok := m.remotes[node.Id]; ok {
		if sameRemoteIdentity(rt.node, node) {
			m.mu.RUnlock()
			return rt, nil
		}
		m.mu.RUnlock()
	} else {
		m.mu.RUnlock()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.remotes[node.Id]; ok {
		if sameRemoteIdentity(rt.node, node) {
			return rt, nil
		}
	} else {
		rt := NewRemote(cloneRemoteNode(node), m.egressResolver)
		m.remotes[node.Id] = rt
		return rt, nil
	}
	rt := NewRemote(cloneRemoteNode(node), m.egressResolver)
	m.remotes[node.Id] = rt
	return rt, nil
}

func cloneRemoteNode(n *model.Node) *model.Node {
	if n == nil {
		return nil
	}
	clone := *n
	if n.InboundTags != nil {
		clone.InboundTags = append([]string(nil), n.InboundTags...)
	}
	return &clone
}

func sameRemoteIdentity(a, b *model.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Id == b.Id &&
		a.Scheme == b.Scheme &&
		a.Address == b.Address &&
		a.Port == b.Port &&
		a.BasePath == b.BasePath &&
		a.ApiToken == b.ApiToken &&
		a.AllowPrivateAddress == b.AllowPrivateAddress &&
		a.TlsVerifyMode == b.TlsVerifyMode &&
		a.PinnedCertSha256 == b.PinnedCertSha256 &&
		a.OutboundTag == b.OutboundTag
}

// InvalidateNode forgets everything cached for a node, its pooled HTTP client too:
// only a later call for that node would prune it, and a deleted node never makes one.
func (m *Manager) InvalidateNode(nodeID int) {
	m.mu.Lock()
	delete(m.remotes, nodeID)
	delete(m.agents, nodeID)
	m.mu.Unlock()
	nodeClientsMu.Lock()
	dropNodeClients(nodeID, "")
	nodeClientsMu.Unlock()
}

func loadNode(id int) (*model.Node, error) {
	db := database.GetDB()
	n := &model.Node{}
	if err := db.Model(model.Node{}).Where("id = ?", id).First(n).Error; err != nil {
		return nil, err
	}
	return n, nil
}

var (
	managerMu sync.RWMutex
	manager   *Manager
)

func SetManager(m *Manager) {
	managerMu.Lock()
	defer managerMu.Unlock()
	manager = m
}

func GetManager() *Manager {
	managerMu.RLock()
	defer managerMu.RUnlock()
	return manager
}
