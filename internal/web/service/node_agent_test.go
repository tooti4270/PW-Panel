package service

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	dbtest "github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/web/runtime"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// The multiplier scales the fetched counters exactly once, and only
// when it is above 1: raw bytes are what the agent counted, the scaled
// copy is what users are billed.
func TestScaleAgentTraffic(t *testing.T) {
	in := []*xray.Traffic{{Tag: "in-1", Up: 100, Down: 250}}
	cl := []*xray.ClientTraffic{{Email: "a@example.com", Up: 40, Down: 60}}
	scaleAgentTraffic(1, in, cl)
	if in[0].Up != 100 || cl[0].Down != 60 {
		t.Fatalf("multiplier 1 must not scale: %+v %+v", in[0], cl[0])
	}
	scaleAgentTraffic(2, in, cl)
	if in[0].Up != 200 || in[0].Down != 500 || cl[0].Up != 80 || cl[0].Down != 120 {
		t.Fatalf("multiplier 2 must double exactly once: %+v %+v", in[0], cl[0])
	}
}

// Daemon counters are cumulative: the fold emits only the delta since
// the persisted baseline, advances the baseline, treats a backwards
// counter as a daemon restart, and never invents traffic for emails
// the inbound does not serve.
func TestFoldAgentDaemonCounters(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	db := database.GetDB()
	inbound := &model.Inbound{
		Tag:      "in-mieru",
		Protocol: model.Protocol("mieru"),
		Settings: `{"clients":[{"email":"a@example.com"}]}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	node := &model.Node{Id: 5, Name: "agent-fold", Kind: "agent"}
	counters := []runtime.AgentDaemonCounter{
		{Engine: "mieru", InboundId: inbound.Id, Email: "a@example.com", Up: 500, Down: 700},
		{Engine: "mieru", InboundId: inbound.Id, Email: "ghost@example.com", Up: 999, Down: 999},
	}
	out := foldAgentDaemonCounters(db, node, counters)
	if len(out) != 1 || out[0].Email != "a@example.com" || out[0].Up != 500 || out[0].Down != 700 {
		t.Fatalf("first fold should emit the full counters for the known client only: %+v", out)
	}
	// Same counters again: no delta, nothing double-counted.
	out = foldAgentDaemonCounters(db, node, counters)
	if len(out) != 0 {
		t.Fatalf("second fold of identical counters must emit nothing: %+v", out)
	}
	// Growth folds as the delta only.
	counters[0].Up, counters[0].Down = 650, 700
	out = foldAgentDaemonCounters(db, node, counters)
	if len(out) != 1 || out[0].Up != 150 || out[0].Down != 0 {
		t.Fatalf("delta fold wrong: %+v", out)
	}
	// A backwards counter means the daemon restarted: the whole
	// current value is new traffic.
	counters[0].Up, counters[0].Down = 10, 5
	out = foldAgentDaemonCounters(db, node, counters)
	if len(out) != 1 || out[0].Up != 10 || out[0].Down != 5 {
		t.Fatalf("restart fold wrong: %+v", out)
	}
	var baseline model.NodeDaemonBaseline
	if err := db.Where("node_id = ? AND email = ?", node.Id, "a@example.com").First(&baseline).Error; err != nil {
		t.Fatal(err)
	}
	if baseline.Up != 10 || baseline.Down != 5 {
		t.Fatalf("baseline not advanced: %+v", baseline)
	}
}

// The fork-migrated secret scheme round-trips, and the resolver chain
// accepts it for a stored row (this is what lets a migrated node row
// keep its agent token without re-enrolment).
func TestAgentSecretForkSchemeRoundTrip(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	enc, err := encryptAgentForkSecret("plain-token-for-test")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := decryptAgentSecret(9, enc)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "plain-token-for-test" {
		t.Fatalf("fork scheme round trip failed: %q", plain)
	}
	var _ *gorm.DB = database.GetDB()
}
