package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// fakeAgent is an in-process stand-in for the pw-panel-node agent: it
// serves the /node/v1/* routes over TLS with a self-signed certificate,
// enforces the bearer token, and records what the driver sent.
type fakeAgent struct {
	srv   *httptest.Server
	token string

	mu          sync.Mutex
	authHeaders []string
	applies     [][]byte
	userAdds    []map[string]any
	userRemoves []map[string]any
	resets      int
	speedDocs   [][]byte

	traffic *AgentTraffic
	online  []string
}

func newFakeAgent(t *testing.T, token string) *fakeAgent {
	t.Helper()
	f := &fakeAgent{token: token, online: []string{}}
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.authHeaders = append(f.authHeaders, r.Header.Get("Authorization"))
			f.mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid token"}`))
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /node/v1/status", auth(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(AgentStatus{
			Version: "1.2.0", CoreUp: true, ConfigHash: "abc123", APIPort: 10085,
			UptimeSec: 42, Engines: []string{"singbox"},
		})
	}))
	mux.HandleFunc("POST /node/v1/apply", auth(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.applies = append(f.applies, raw)
		f.mu.Unlock()
		sum := sha256.Sum256(raw)
		_ = json.NewEncoder(w).Encode(map[string]any{"applied": true, "hash": hex.EncodeToString(sum[:])})
	}))
	mux.HandleFunc("POST /node/v1/users/add", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.userAdds = append(f.userAdds, body)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /node/v1/users/remove", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.userRemoves = append(f.userRemoves, body)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /node/v1/traffic", auth(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(f.traffic)
	}))
	mux.HandleFunc("GET /node/v1/online", auth(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"users": f.online})
	}))
	mux.HandleFunc("POST /node/v1/traffic/reset", auth(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.resets++
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"reset": true})
	}))
	mux.HandleFunc("POST /node/v1/speedlimits", auth(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.speedDocs = append(f.speedDocs, raw)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	}))
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAgent) node(t *testing.T) *model.Node {
	t.Helper()
	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(f.srv.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	cert := f.srv.Certificate()
	sum := sha256.Sum256(cert.Raw)
	return &model.Node{
		Id: 7, Name: "agent-test", Kind: "agent",
		Host: host, Address: host, AgentPort: port, Port: port,
		CertFP: hex.EncodeToString(sum[:]),
	}
}

func TestAgentDriverStatusAndAuth(t *testing.T) {
	f := newFakeAgent(t, "test-token-123")
	d, err := NewAgentDriver(f.node(t), "test-token-123")
	if err != nil {
		t.Fatal(err)
	}
	status, err := d.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Version != "1.2.0" || !status.CoreUp || status.ConfigHash != "abc123" || len(status.Engines) != 1 {
		t.Fatalf("unexpected status: %+v", status)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.authHeaders) != 1 || f.authHeaders[0] != "Bearer test-token-123" {
		t.Fatalf("auth header wrong: %v", f.authHeaders)
	}
}

func TestAgentDriverRejectsWrongToken(t *testing.T) {
	f := newFakeAgent(t, "right-token")
	d, err := NewAgentDriver(f.node(t), "wrong-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error, got %v", err)
	}
}

func TestAgentDriverRejectsFingerprintMismatch(t *testing.T) {
	f := newFakeAgent(t, "tok")
	n := f.node(t)
	n.CertFP = strings.Repeat("0", 64)
	d, err := NewAgentDriver(n, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("expected fingerprint mismatch, got %v", err)
	}
}

func TestAgentDriverRequiresFingerprint(t *testing.T) {
	f := newFakeAgent(t, "tok")
	n := f.node(t)
	n.CertFP = ""
	if _, err := NewAgentDriver(n, "tok"); err == nil {
		t.Fatal("expected error for missing fingerprint pin")
	}
}

func TestAgentDriverApplyUsersTrafficOnlineReset(t *testing.T) {
	f := newFakeAgent(t, "tok")
	f.traffic = &AgentTraffic{
		InboundTraffics:   []*xray.Traffic{{Tag: "in-1", Up: 100, Down: 200}},
		ClientTraffics:    []*xray.ClientTraffic{{Email: "a@example.com", Up: 40, Down: 60}},
		AuxClientTraffics: []*xray.ClientTraffic{{Email: "b@example.com", Up: 1, Down: 2}},
		DaemonCounters:    []AgentDaemonCounter{{Engine: "mieru", InboundId: 3, Email: "a@example.com", Up: 500, Down: 700}},
	}
	f.online = []string{"a@example.com"}
	d, err := NewAgentDriver(f.node(t), "tok")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	applied, hash, err := d.Apply(ctx, []byte(`{"inbounds":[]}`))
	if err != nil || !applied || hash == "" {
		t.Fatalf("apply: applied=%v hash=%q err=%v", applied, hash, err)
	}
	if err := d.AddUser(ctx, "vless", "in-1", map[string]any{"email": "a@example.com", "id": "uuid-1"}); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveUser(ctx, "in-1", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	tr, err := d.Traffic(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.InboundTraffics) != 1 || tr.InboundTraffics[0].Up != 100 ||
		len(tr.ClientTraffics) != 1 || len(tr.AuxClientTraffics) != 1 ||
		len(tr.DaemonCounters) != 1 || tr.DaemonCounters[0].Down != 700 {
		t.Fatalf("traffic shape wrong: %+v", tr)
	}
	users, err := d.Online(ctx)
	if err != nil || len(users) != 1 || users[0] != "a@example.com" {
		t.Fatalf("online: %v %v", users, err)
	}
	if err := d.ResetTraffic(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.PushSpeedLimits(ctx, []byte(`{"policies":[]}`)); err != nil {
		t.Fatal(err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.applies) != 1 || string(f.applies[0]) != `{"inbounds":[]}` {
		t.Fatalf("apply body wrong: %q", f.applies)
	}
	if len(f.userAdds) != 1 || f.userAdds[0]["inboundTag"] != "in-1" || f.userAdds[0]["protocol"] != "vless" {
		t.Fatalf("user add payload wrong: %v", f.userAdds)
	}
	if len(f.userRemoves) != 1 || f.userRemoves[0]["email"] != "a@example.com" {
		t.Fatalf("user remove payload wrong: %v", f.userRemoves)
	}
	if f.resets != 1 {
		t.Fatalf("resets = %d, want 1", f.resets)
	}
	if len(f.speedDocs) != 1 {
		t.Fatalf("speed docs = %d, want 1", len(f.speedDocs))
	}
}

type stubRenderer struct{ config []byte }

func (s stubRenderer) RenderNodeConfig(context.Context, *model.Node) ([]byte, error) {
	return s.config, nil
}

func TestAgentRuntimeOps(t *testing.T) {
	f := newFakeAgent(t, "tok")
	d, err := NewAgentDriver(f.node(t), "tok")
	if err != nil {
		t.Fatal(err)
	}
	rt := NewAgentRuntime(f.node(t), d, stubRenderer{config: []byte(`{"inbounds":[{"tag":"in-1"}]}`)})
	ctx := context.Background()
	ib := &model.Inbound{Id: 1, Tag: "in-1", Protocol: model.VLESS}

	// Structural ops re-render + apply.
	if err := rt.AddInbound(ctx, ib); err != nil {
		t.Fatal(err)
	}
	// User delta with an email goes to /users/add, not a full apply.
	if err := rt.AddUser(ctx, ib, map[string]any{"email": "a@example.com", "id": "uuid-1"}); err != nil {
		t.Fatal(err)
	}
	// User delta without an email cannot be proven equivalent: full apply.
	if err := rt.AddUser(ctx, ib, map[string]any{"id": "uuid-2"}); err != nil {
		t.Fatal(err)
	}
	if err := rt.RemoveUser(ctx, ib, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := rt.ResetAllTraffics(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.RestartXray(ctx); !errors.Is(err, ErrAgentUnsupported) {
		t.Fatalf("RestartXray should be capability-gated, got %v", err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.applies) != 2 {
		t.Fatalf("applies = %d, want 2 (AddInbound + non-delta AddUser)", len(f.applies))
	}
	if len(f.userAdds) != 1 || len(f.userRemoves) != 1 || f.resets != 1 {
		t.Fatalf("deltas wrong: adds=%d removes=%d resets=%d", len(f.userAdds), len(f.userRemoves), f.resets)
	}
}
