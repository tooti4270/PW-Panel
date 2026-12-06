package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §11 fix-forward (Phase A): an agent build that 404s /node/v1/online
// (observed live: same 1.2.0 version string, different build) must be
// capability-detected ONCE — the driver remembers it, stops calling,
// and degrades silently instead of warning every sync.
func TestAgentOnline404DegradesOnce(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /node/v1/online", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}`))
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	sum := sha256.Sum256(srv.Certificate().Raw)
	node := &model.Node{
		Id: 9, Name: "no-online-agent", Kind: "agent",
		Host: host, Address: host, AgentPort: port, Port: port,
		CertFP: hex.EncodeToString(sum[:]),
	}
	d, err := NewAgentDriver(node, "tok")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		users, err := d.Online(context.Background())
		if !errors.Is(err, ErrOnlineUnsupported) {
			t.Fatalf("call %d: err = %v, want ErrOnlineUnsupported", i, err)
		}
		if users != nil {
			t.Fatalf("call %d: users = %v, want nil", i, users)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("online endpoint hit %d times, want exactly 1 (capability remembered)", got)
	}
}

// Other online errors keep the ordinary behaviour: returned as-is and
// NOT latched as unsupported (the next call retries the endpoint).
func TestAgentOnline500NotLatched(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /node/v1/online", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	sum := sha256.Sum256(srv.Certificate().Raw)
	node := &model.Node{
		Id: 10, Name: "err-agent", Kind: "agent",
		Host: host, Address: host, AgentPort: port, Port: port,
		CertFP: hex.EncodeToString(sum[:]),
	}
	d, err := NewAgentDriver(node, "tok")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, err := d.Online(context.Background())
		if err == nil || errors.Is(err, ErrOnlineUnsupported) {
			t.Fatalf("call %d: err = %v, want a plain 500 error", i, err)
		}
		var httpErr *AgentHTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != 500 {
			t.Fatalf("call %d: err = %v, want AgentHTTPError 500", i, err)
		}
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("online endpoint hit %d times, want 2 (500s are retried)", got)
	}
}

// PWPANEL_NODE_SYNC=off: mutating agent calls are refused locally;
// reads still go through.
func TestAgentDriverKillSwitch(t *testing.T) {
	t.Setenv("PWPANEL_NODE_SYNC", "off")
	f := newFakeAgent(t, "test-token-123")
	d, err := NewAgentDriver(f.node(t), "test-token-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Status(context.Background()); err != nil {
		t.Fatalf("status (read) must still work with the kill-switch on: %v", err)
	}
	if _, _, err := d.Apply(context.Background(), []byte(`{}`)); !errors.Is(err, ErrNodeSyncDisabled) {
		t.Fatalf("apply err = %v, want ErrNodeSyncDisabled", err)
	}
	if err := d.PushEngines(context.Background(), []byte(`{}`)); !errors.Is(err, ErrNodeSyncDisabled) {
		t.Fatalf("engines push err = %v, want ErrNodeSyncDisabled", err)
	}
	if err := d.ResetTraffic(context.Background()); !errors.Is(err, ErrNodeSyncDisabled) {
		t.Fatalf("traffic reset err = %v, want ErrNodeSyncDisabled", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.applies) != 0 {
		t.Fatalf("kill-switch leaked %d applies to the agent", len(f.applies))
	}
}
