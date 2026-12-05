package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// §5: Hy2 server-side port hopping — rule rendering + sync behaviour.

func TestParseHyHopPorts(t *testing.T) {
	if s, e, ok := ParseHyHopPorts(`{"hopPorts":"31020:31029"}`); !ok || s != 31020 || e != 31029 {
		t.Fatalf("valid range = %d %d %v", s, e, ok)
	}
	for _, bad := range []string{`{}`, `{"hopPorts":"31029:31020"}`, `{"hopPorts":"0:10"}`, `{"hopPorts":"abc"}`, `not json`} {
		if _, _, ok := ParseHyHopPorts(bad); ok {
			t.Fatalf("range %s must be rejected", bad)
		}
	}
}

func TestBuildHyHopNFTGolden(t *testing.T) {
	out := buildHyHopNFT([]hyHopInbound{
		{ListenPort: 31009, Start: 31030, End: 31039},
		{ListenPort: 31008, Start: 31020, End: 31029},
	})
	for _, want := range []string{
		"table ip hyhop {",
		"chain prerouting {",
		"chain output {",
		"udp dport 31020-31029 redirect to :31008",
		"udp dport 31030-31039 redirect to :31009",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("nft output missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "redirect to :31008") != 2 {
		t.Fatalf("each hop rule must appear in both chains:\n%s", out)
	}
	// Sorted by listen port for determinism.
	if strings.Index(out, ":31008") > strings.Index(out, ":31009") {
		t.Fatalf("hops not sorted:\n%s", out)
	}
}

func TestSyncHyHopRulesNoHopsDropsTable(t *testing.T) {
	// No DB in this test → SyncHyHopRules must be a safe no-op.
	SyncHyHopRules()
}

func TestHyHopFileOverride(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hyhop.nft")
	t.Setenv("PWPANEL_HYHOP_FILE", p)
	if got := hyHopFile(); got != p {
		t.Fatalf("hyHopFile = %q, want %q", got, p)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("override path must not be created by the getter")
	}
}
