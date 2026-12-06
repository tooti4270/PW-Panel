package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// This file is the PW-Panel §3 driver for the lightweight pw-panel-node
// agent (the agent binary that already runs on enrolled servers,
// AgentVersion 1.2.0). The agent is NOT a panel: it has no database and
// no inbound logic — the panel renders the node's complete Xray config
// and pushes it to POST /node/v1/apply, and the agent supervises the
// core beside it. The wire protocol is the fork panel's, unchanged:
//
//	GET  /node/v1/status         {version, coreUp, configHash, apiPort, uptimeSec, engines[]}
//	POST /node/v1/apply          body = the node's complete rendered Xray config (hash-idempotent)
//	POST /node/v1/users/add      {protocol, inboundTag, user}
//	POST /node/v1/users/remove   {inboundTag, email}
//	GET  /node/v1/traffic        {inboundTraffics, clientTraffics, auxClientTraffics, daemonCounters} (no reset)
//	GET  /node/v1/online         {users: [email, ...]}
//	POST /node/v1/traffic/reset  confirm a folded traffic fetch; zeroes the core counters
//	POST /node/v1/speedlimits    full speed-limit sidecar document
//	POST /node/v1/engines        auxiliary-engine document (§4/§5 renderers)
//	POST /node/v1/auxlimits      auxiliary-limits document (§4/§5 renderers)
//
// Transport is HTTPS with CA verification disabled and the peer
// certificate's SHA-256 fingerprint pinned against the node's enrolled
// CertFP — a different certificate is a hard failure, exactly as in the
// fork panel's client. Auth is a single Bearer token; the agent stores
// only its hash.

// ErrAgentUnsupported marks operations a pw-panel-node agent cannot
// perform at all (it has no panel to restart or update, no adoption, no
// descendants, no snapshot revisions). Callers capability-gate on it the
// way they already gate features older panels lack.
var ErrAgentUnsupported = errors.New("operation not supported by agent nodes")

// ErrNodeSyncDisabled marks a node push refused by the
// PWPANEL_NODE_SYNC=off kill-switch (config.NodeSyncDisabled): while
// it is set, no mutating call reaches any node — rig boots over a
// database containing a real node row rely on it. See docs/node-sync.md.
var ErrNodeSyncDisabled = errors.New("node sync disabled by PWPANEL_NODE_SYNC=off")

// ErrOnlineUnsupported marks an agent build with no /node/v1/online
// endpoint (it answers 404 — observed on a live agent whose build
// differs despite reporting the same 1.2.0 version string). The driver
// detects it once per node, remembers it, and returns this sentinel
// without calling the endpoint again; callers degrade silently.
var ErrOnlineUnsupported = errors.New("agent does not support /node/v1/online")

// AgentHTTPError is a non-2xx agent reply, typed so callers can
// capability-detect on the status code (errors.As) instead of matching
// the message text. Its Error() string keeps the historical format.
type AgentHTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *AgentHTTPError) Error() string {
	return fmt.Sprintf("agent %s %s: HTTP %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

// NodeConfigRenderer renders one agent node's complete Xray config —
// the document POST /node/v1/apply carries. Implemented by the web
// service layer (which owns the inbound/client pipeline) and injected
// into the Manager; the runtime package never renders configs itself.
type NodeConfigRenderer interface {
	RenderNodeConfig(ctx context.Context, n *model.Node) ([]byte, error)
}

// AgentTokenResolver returns the PLAIN agent bearer token for a node
// row. Implemented by the web service layer (it owns the at-rest
// encryption schemes) and injected into the Manager.
type AgentTokenResolver func(n *model.Node) (string, error)

// AgentStatus is the agent's GET /node/v1/status document.
type AgentStatus struct {
	Version    string   `json:"version"`
	CoreUp     bool     `json:"coreUp"`
	ConfigHash string   `json:"configHash"`
	APIPort    int      `json:"apiPort"`
	UptimeSec  int64    `json:"uptimeSec"`
	Engines    []string `json:"engines"`
}

// AgentDaemonCounter is one cumulative per-user counter from an
// auxiliary daemon family (Mieru / TrustTunnel). The agent never resets
// these; the panel folds them against persisted baselines.
type AgentDaemonCounter struct {
	Engine    string `json:"engine"`
	InboundId int    `json:"inboundId"`
	Email     string `json:"email"`
	Up        int64  `json:"up"`
	Down      int64  `json:"down"`
}

// AgentTraffic is the agent's GET /node/v1/traffic document: core
// counters in the same shapes the local core's GetTraffic returns, plus
// the sing-box family's fetch-then-reset client counters and the daemon
// families' cumulative counters.
type AgentTraffic struct {
	InboundTraffics   []*xray.Traffic       `json:"inboundTraffics"`
	ClientTraffics    []*xray.ClientTraffic `json:"clientTraffics"`
	AuxClientTraffics []*xray.ClientTraffic `json:"auxClientTraffics"`
	DaemonCounters    []AgentDaemonCounter  `json:"daemonCounters"`
}

// AgentDriver is the /node/v1/* HTTP client for one agent node. It is
// safe for concurrent use; the pinned transport is built once.
type AgentDriver struct {
	node   *model.Node
	token  string
	client *http.Client
	// onlineUnsupported is set once this agent answers 404 on
	// /node/v1/online; Online then degrades without calling again.
	onlineUnsupported atomic.Bool
}

// NewAgentDriver builds a driver for node with the PLAIN token. The
// certificate fingerprint pin is mandatory: a node without one (or with
// a malformed one) cannot be driven.
func NewAgentDriver(node *model.Node, plainToken string) (*AgentDriver, error) {
	if node == nil {
		return nil, errors.New("agent driver: node is nil")
	}
	wantFP := NormalizeCertFP(node.CertFP)
	if wantFP == "" {
		return nil, fmt.Errorf("agent node %q has no certificate fingerprint pinned", node.Name)
	}
	if _, err := hex.DecodeString(wantFP); err != nil || len(wantFP) != sha256.Size*2 {
		return nil, fmt.Errorf("agent node %q has a malformed certificate fingerprint", node.Name)
	}
	host := node.Host
	if host == "" {
		host = node.Address
	}
	if host == "" {
		return nil, fmt.Errorf("agent node %q has no host", node.Name)
	}
	port := node.AgentPort
	if port <= 0 {
		port = node.Port
	}
	if port <= 0 || port > 65535 {
		return nil, fmt.Errorf("agent node %q has an invalid agent port", node.Name)
	}
	transport := &http.Transport{
		DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // the pin check below replaces CA verification
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("agent presented no certificate")
				}
				sum := sha256.Sum256(rawCerts[0])
				if got := hex.EncodeToString(sum[:]); got != wantFP {
					return fmt.Errorf("agent certificate fingerprint mismatch: got %s, pinned %s", got, wantFP)
				}
				return nil
			},
		},
	}
	d := &AgentDriver{
		node:   node,
		token:  plainToken,
		client: &http.Client{Transport: transport, Timeout: 15 * time.Second},
	}
	// Cache the resolved endpoint on the driver-private copy fields the
	// URL builder reads, so a later row edit cannot reroute a live driver.
	d.node = cloneRemoteNode(node)
	d.node.Host = host
	d.node.AgentPort = port
	return d, nil
}

// NormalizeCertFP canonicalises a SHA-256 certificate fingerprint for
// comparison: lowercase hex, no colons or spaces.
func NormalizeCertFP(fp string) string {
	fp = strings.ToLower(strings.TrimSpace(fp))
	fp = strings.ReplaceAll(fp, ":", "")
	fp = strings.ReplaceAll(fp, " ", "")
	return fp
}

func (d *AgentDriver) url(path string) string {
	return fmt.Sprintf("https://%s:%d%s", d.node.Host, d.node.AgentPort, path)
}

// do performs one agent call and JSON-decodes the reply into out (nil to
// ignore the body). The agent's error shape is {"error": "..."}.
func (d *AgentDriver) do(ctx context.Context, method, path string, body []byte, out any) error {
	// PWPANEL_NODE_SYNC=off kill-switch: reads (status probes) stay
	// available, but nothing mutating ever leaves this process.
	if method != http.MethodGet && config.NodeSyncDisabled() {
		return fmt.Errorf("%w: agent %s %s refused", ErrNodeSyncDisabled, method, path)
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.url(path), reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &AgentHTTPError{Method: method, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(respBody))}
	}
	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("agent %s %s: decoding reply: %w", method, path, err)
		}
	}
	return nil
}

// Status fetches the agent's live status (version, core state, the hash
// of the config it currently runs, its engine set).
func (d *AgentDriver) Status(ctx context.Context) (*AgentStatus, error) {
	var status AgentStatus
	if err := d.do(ctx, http.MethodGet, "/node/v1/status", nil, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

// Apply pushes the node's FULL rendered config. The agent writes it and
// restarts its core only if the hash changed (idempotent apply).
func (d *AgentDriver) Apply(ctx context.Context, configJSON []byte) (applied bool, hash string, err error) {
	var result struct {
		Applied bool   `json:"applied"`
		Hash    string `json:"hash"`
	}
	if err := d.do(ctx, http.MethodPost, "/node/v1/apply", configJSON, &result); err != nil {
		return false, "", err
	}
	return result.Applied, result.Hash, nil
}

// AddUser applies one account delta through the agent's core API — no
// core restart, unlike a full config push. The user map is exactly the
// map the local core API would receive for this account.
func (d *AgentDriver) AddUser(ctx context.Context, protocol, inboundTag string, user map[string]any) error {
	body, err := json.Marshal(map[string]any{"inboundTag": inboundTag, "protocol": protocol, "user": user})
	if err != nil {
		return err
	}
	return d.do(ctx, http.MethodPost, "/node/v1/users/add", body, nil)
}

// RemoveUser removes one account from the agent's core by email.
func (d *AgentDriver) RemoveUser(ctx context.Context, inboundTag, email string) error {
	body, err := json.Marshal(map[string]any{"inboundTag": inboundTag, "email": email})
	if err != nil {
		return err
	}
	return d.do(ctx, http.MethodPost, "/node/v1/users/remove", body, nil)
}

// Traffic fetches the node's counters WITHOUT resetting them. The reset
// is a separate confirm (ResetTraffic) sent only after the panel has
// folded the counters into its database — if folding fails, the
// counters keep accumulating on the agent and the next fetch sees them
// again, so no byte is lost between fetch and fold.
func (d *AgentDriver) Traffic(ctx context.Context) (*AgentTraffic, error) {
	var traffic AgentTraffic
	if err := d.do(ctx, http.MethodGet, "/node/v1/traffic", nil, &traffic); err != nil {
		return nil, err
	}
	return &traffic, nil
}

// Online fetches the emails the agent's core reports as having a live
// connection right now. It consumes nothing, so polling it can never
// disturb accounting.
//
// Capability detection: an agent build without this endpoint answers
// 404. The first 404 is remembered for the life of this driver (one
// info log), and every later call returns ErrOnlineUnsupported
// immediately — no repeated request, no repeated warning. Any other
// error keeps the ordinary behaviour (returned as-is, retried next
// sync).
func (d *AgentDriver) Online(ctx context.Context) ([]string, error) {
	if d.onlineUnsupported.Load() {
		return nil, ErrOnlineUnsupported
	}
	var reply struct {
		Users []string `json:"users"`
	}
	if err := d.do(ctx, http.MethodGet, "/node/v1/online", nil, &reply); err != nil {
		var httpErr *AgentHTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			if d.onlineUnsupported.CompareAndSwap(false, true) {
				logger.Infof("agent node %q: /node/v1/online unsupported on this agent build (404) — online reporting disabled for this node", d.node.Name)
			}
			return nil, ErrOnlineUnsupported
		}
		return nil, err
	}
	return reply.Users, nil
}

// ResetTraffic confirms a successful traffic fold: the agent may now
// zero the counters Traffic returned.
func (d *AgentDriver) ResetTraffic(ctx context.Context) error {
	return d.do(ctx, http.MethodPost, "/node/v1/traffic/reset", nil, nil)
}

// PushSpeedLimits delivers a rendered speed-limit sidecar document.
// The panel-side renderer for this document is §4 scope (v3 has no
// per-client speed-limit fields yet); the call path is complete so §4
// only has to produce the document.
func (d *AgentDriver) PushSpeedLimits(ctx context.Context, doc []byte) error {
	return d.do(ctx, http.MethodPost, "/node/v1/speedlimits", doc, nil)
}

// PushEngines delivers an auxiliary-engine document. §4/§5 scope: the
// panel-side renderers do not exist in v3 yet, so nothing in this
// section calls it — the call path is here so those sections only add
// the render + trigger.
func (d *AgentDriver) PushEngines(ctx context.Context, doc []byte) error {
	return d.do(ctx, http.MethodPost, "/node/v1/engines", doc, nil)
}

// PushAuxLimits delivers a resolved auxiliary-limits document. §4/§5
// scope, same status as PushEngines.
func (d *AgentDriver) PushAuxLimits(ctx context.Context, doc []byte) error {
	return d.do(ctx, http.MethodPost, "/node/v1/auxlimits", doc, nil)
}

// AgentRuntime is the Runtime implementation for agent nodes. The agent
// model is whole-config push, so per-object inbound operations re-render
// the node's complete config and apply it (the agent restarts its core
// only when the hash changed). Per-user deltas use the agent's user
// endpoints when the delta is provably equivalent to one core-API user
// operation, and fall back to a full re-apply otherwise.
type AgentRuntime struct {
	node     *model.Node
	driver   *AgentDriver
	renderer NodeConfigRenderer
}

func NewAgentRuntime(node *model.Node, driver *AgentDriver, renderer NodeConfigRenderer) *AgentRuntime {
	return &AgentRuntime{node: node, driver: driver, renderer: renderer}
}

func (r *AgentRuntime) Name() string { return "agent:" + r.node.Name }

// Driver exposes the underlying agent client for the service-layer sync
// (status/traffic/online) that has no Runtime-interface counterpart.
func (r *AgentRuntime) Driver() *AgentDriver { return r.driver }

// Node returns the node row this runtime was built for.
func (r *AgentRuntime) Node() *model.Node { return r.node }

// PushConfig re-renders the node's complete config and pushes it —
// the drift-heal entry point for the service-layer agent sync.
func (r *AgentRuntime) PushConfig(ctx context.Context) error { return r.applyFull(ctx) }

// applyFull re-renders the node's complete config and pushes it. This
// is the agent model's answer to every structural change.
func (r *AgentRuntime) applyFull(ctx context.Context) error {
	if r.renderer == nil {
		return errors.New("agent runtime: no node config renderer configured")
	}
	configJSON, err := r.renderer.RenderNodeConfig(ctx, r.node)
	if err != nil {
		return err
	}
	_, _, err = r.driver.Apply(ctx, configJSON)
	return err
}

func (r *AgentRuntime) AddInbound(ctx context.Context, _ *model.Inbound) error {
	return r.applyFull(ctx)
}

func (r *AgentRuntime) DelInbound(ctx context.Context, _ *model.Inbound) error {
	return r.applyFull(ctx)
}

func (r *AgentRuntime) UpdateInbound(ctx context.Context, _, _ *model.Inbound) error {
	return r.applyFull(ctx)
}

// clientUserMap renders a model.Client as the user map the core API —
// and therefore the agent's /users/add — expects for one account.
func clientUserMap(client model.Client) (map[string]any, error) {
	raw, err := json.Marshal(client)
	if err != nil {
		return nil, err
	}
	user := map[string]any{}
	if err := json.Unmarshal(raw, &user); err != nil {
		return nil, err
	}
	return user, nil
}

func (r *AgentRuntime) AddUser(ctx context.Context, ib *model.Inbound, userMap map[string]any) error {
	email, _ := userMap["email"].(string)
	if email == "" || ib == nil || ib.Tag == "" {
		// Not provably a single-user delta: re-render is authoritative.
		return r.applyFull(ctx)
	}
	if err := r.driver.AddUser(ctx, string(ib.Protocol), ib.Tag, userMap); err != nil {
		// A rejected delta (e.g. the inbound is not in the running
		// config yet) heals through the full render, which carries the
		// user by construction.
		return r.applyFull(ctx)
	}
	return nil
}

func (r *AgentRuntime) RemoveUser(ctx context.Context, ib *model.Inbound, email string) error {
	if ib == nil || ib.Tag == "" || email == "" {
		return r.applyFull(ctx)
	}
	if err := r.driver.RemoveUser(ctx, ib.Tag, email); err != nil {
		return r.applyFull(ctx)
	}
	return nil
}

func (r *AgentRuntime) AddClient(ctx context.Context, ib *model.Inbound, client model.Client) error {
	user, err := clientUserMap(client)
	if err != nil {
		return r.applyFull(ctx)
	}
	return r.AddUser(ctx, ib, user)
}

func (r *AgentRuntime) UpdateUser(ctx context.Context, ib *model.Inbound, email string, payload model.Client) error {
	// The agent has no user-update endpoint; a remove+add pair is the
	// equivalent core-API sequence. If either half fails the full
	// render heals the state.
	if ib == nil || ib.Tag == "" || email == "" {
		return r.applyFull(ctx)
	}
	user, err := clientUserMap(payload)
	if err != nil {
		return r.applyFull(ctx)
	}
	if err := r.driver.RemoveUser(ctx, ib.Tag, email); err != nil {
		return r.applyFull(ctx)
	}
	if err := r.driver.AddUser(ctx, string(ib.Protocol), ib.Tag, user); err != nil {
		return r.applyFull(ctx)
	}
	return nil
}

func (r *AgentRuntime) DeleteUser(ctx context.Context, ib *model.Inbound, email string) error {
	return r.RemoveUser(ctx, ib, email)
}

func (r *AgentRuntime) DeleteClient(ctx context.Context, _ string) error {
	// A client can sit on several of the node's inbounds; only the full
	// render knows the resulting set.
	return r.applyFull(ctx)
}

// RestartXray is capability-gated off for agent nodes: the agent API
// has no restart route (its core restarts itself when an applied
// config's hash changes).
func (r *AgentRuntime) RestartXray(_ context.Context) error {
	return fmt.Errorf("%w: agent core restarts only via config apply", ErrAgentUnsupported)
}

// The agent's traffic reset is node-global (it zeroes the core counters
// the sync folds), so per-client and per-inbound resets map onto it —
// the same mapping the fork panel used, whose only reset route this is.
func (r *AgentRuntime) ResetClientTraffic(ctx context.Context, _ *model.Inbound, _ string) error {
	return r.driver.ResetTraffic(ctx)
}

func (r *AgentRuntime) ResetInboundTraffic(ctx context.Context, _ *model.Inbound) error {
	return r.driver.ResetTraffic(ctx)
}

func (r *AgentRuntime) ResetAllTraffics(ctx context.Context) error {
	return r.driver.ResetTraffic(ctx)
}
