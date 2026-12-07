package service

import (
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// Wave-1 nodes cleanup: remark/note merge mechanics, the derived
// "limited" status, and the write-path fold.

func TestMergeNodeRemark(t *testing.T) {
	cases := []struct{ remark, note, want string }{
		{"", "", ""},
		{"edge", "", "edge"},
		{"", "agent note", "agent note"},
		{"edge", "agent note", "edge; agent note"},
		{"edge", "edge", "edge"},
		{"  edge  ", "  note ", "edge; note"},
	}
	for _, tc := range cases {
		if got := mergeNodeRemark(tc.remark, tc.note); got != tc.want {
			t.Errorf("mergeNodeRemark(%q, %q) = %q, want %q", tc.remark, tc.note, got, tc.want)
		}
	}
}

func TestNodeViewMergesNoteIntoRemark(t *testing.T) {
	n := &model.Node{Name: "n1", Remark: "primary", Note: "legacy note", Status: "online"}
	v := toNodeView(n)
	if v.Remark != "primary; legacy note" {
		t.Errorf("view remark = %q, want merged", v.Remark)
	}
	if v.Note != v.Remark {
		t.Errorf("compat note = %q, want same merged value as remark %q", v.Note, v.Remark)
	}
}

func TestNodeViewLimitedStatus(t *testing.T) {
	atLimit := &model.Node{Name: "lim", Status: "online", DataLimit: 100, UsedTraffic: 100}
	if v := toNodeView(atLimit); v.Status != "limited" || !v.Limited {
		t.Errorf("at-limit online node: status=%q limited=%v, want limited/true", v.Status, v.Limited)
	}
	below := &model.Node{Name: "ok", Status: "online", DataLimit: 100, UsedTraffic: 99}
	if v := toNodeView(below); v.Status != "online" || v.Limited {
		t.Errorf("below-limit node: status=%q limited=%v, want online/false", v.Status, v.Limited)
	}
	unlimited := &model.Node{Name: "inf", Status: "online", DataLimit: 0, UsedTraffic: 1 << 40}
	if v := toNodeView(unlimited); v.Status != "online" || v.Limited {
		t.Errorf("unlimited node: status=%q limited=%v, want online/false", v.Status, v.Limited)
	}
	offlineAtLimit := &model.Node{Name: "off", Status: "offline", DataLimit: 10, UsedTraffic: 10}
	if v := toNodeView(offlineAtLimit); v.Status != "offline" || !v.Limited {
		t.Errorf("offline at-limit node: status=%q limited=%v, want offline/true (offline wins the label, flag stays)", v.Status, v.Limited)
	}
}

func TestNodeMutationFoldsNoteIntoRemark(t *testing.T) {
	req := &NodeMutationRequest{
		Name: "agent-1", Address: "10.0.0.9", Port: 23889,
		Kind: "agent", AgentPort: 23889, Remark: "main remark", Note: "legacy note",
	}
	n := req.toNode()
	if n.Remark != "main remark; legacy note" {
		t.Errorf("toNode remark = %q, want note folded in", n.Remark)
	}
	if n.Note != "" {
		t.Errorf("toNode note = %q, want empty (single surviving field)", n.Note)
	}
}

func TestNodeViewMemBytesAndTrafficSplit(t *testing.T) {
	n := &model.Node{Name: "m", Status: "online", MemUsed: 512, MemTotal: 2048, UsedUp: 30, UsedDown: 70, UsedTraffic: 100}
	v := toNodeView(n)
	if v.MemUsed != 512 || v.MemTotal != 2048 {
		t.Errorf("mem bytes = %d/%d, want 512/2048", v.MemUsed, v.MemTotal)
	}
	if v.UsedUp != 30 || v.UsedDown != 70 {
		t.Errorf("split = %d/%d, want 30/70", v.UsedUp, v.UsedDown)
	}
}
