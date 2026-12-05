package service

import (
	"path/filepath"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// §10 coefficient tests — the fork's coefficient_test.go spec, plus the
// full composition chain (node multiplier → coefficient → threshold →
// silo charge), each layer applied exactly once.

const (
	mb = 1024 * 1024
	gb = 1024 * mb
)

func policy(after int64, mult float64) *model.Inbound {
	return &model.Inbound{
		TrafficMultiplierEnable: true,
		TrafficMultiplierAfter:  after,
		TrafficMultiplier:       mult,
	}
}

func TestBillDeltaCoefficientOnly(t *testing.T) {
	inb := &model.Inbound{Coefficient: 2}
	up, down := billDelta(inb, 0, 10*mb, 30*mb)
	if up != 20*mb || down != 60*mb {
		t.Errorf("billDelta coef=2 (10,30)MB = (%d,%d); want (20,60)MB", up, down)
	}
	half := &model.Inbound{Coefficient: 0.5}
	up, down = billDelta(half, 0, 0, 101)
	if up+down != 51 {
		t.Errorf("billDelta coef=0.5 down=101 total = %d; want 51", up+down)
	}
}

func TestBillDeltaCoefficientOneIsIdentity(t *testing.T) {
	for _, coef := range []float64{1, 0} {
		inb := policy(gb, 2)
		inb.Coefficient = coef
		gotUp, gotDown := billDelta(inb, gb-4*mb, 5*mb, 5*mb)
		wantUp, wantDown := multiplyDelta(policy(gb, 2), gb-4*mb, 5*mb, 5*mb)
		if gotUp != wantUp || gotDown != wantDown {
			t.Errorf("coef=%v: billDelta = (%d,%d); want multiplyDelta (%d,%d)", coef, gotUp, gotDown, wantUp, wantDown)
		}
	}
}

// Canonical composition case: raw alone stays below the threshold, the
// coefficient-scaled delta crosses it. current=0, threshold=100,
// coef=2, mult=3, raw=60: scaled=120; 100 at 1x + 20 at 3x = 160.
func TestBillDeltaCompositionCoefficientFirst(t *testing.T) {
	inb := policy(100, 3)
	inb.Coefficient = 2
	up, down := billDelta(inb, 0, 0, 60)
	if up != 0 || down != 160 {
		t.Errorf("billDelta composition = (%d,%d); want (0,160)", up, down)
	}
	inb2 := policy(100, 3)
	inb2.Coefficient = 0.5
	up, down = billDelta(inb2, 0, 0, 120) // scaled 60 < 100
	if up+down != 60 {
		t.Errorf("billDelta coef<1 composition total = %d; want 60", up+down)
	}
}

func TestApplyCoefficientInvalidIsRaw(t *testing.T) {
	for _, c := range []float64{-1, 101, 0.001} {
		up, down := applyCoefficient(&model.Inbound{Coefficient: c}, 100, 100)
		if up != 100 || down != 100 {
			t.Errorf("coef=%v: got (%d,%d); want raw (100,100)", c, up, down)
		}
	}
}

// TestCompositionChainExactlyOnce runs the whole stack the way the
// panel does: an agent node's raw delta is scaled by the node
// multiplier (§3 scaleAgentTraffic), folded through billDelta
// (coefficient → threshold), and finally charged to a reseller silo at
// its coefficient (§7a applyCoeff). Numbers: raw down=60 on a
// multiplier-2 node → 120; inbound coef 2 → 240; threshold 100 at 3x →
// 100 + 140×3 = 520 billed; silo coefficient 1.5 → ceil(520×1.5)=780
// charged units.
func TestCompositionChainExactlyOnce(t *testing.T) {
	clientTraffics := []*xray.ClientTraffic{{Email: "chain@test", Down: 60}}
	scaleAgentTraffic(2, nil, clientTraffics)
	if clientTraffics[0].Down != 120 {
		t.Fatalf("node multiplier: down = %d; want 120", clientTraffics[0].Down)
	}
	inb := policy(100, 3)
	inb.Coefficient = 2
	_, billed := billDelta(inb, 0, 0, clientTraffics[0].Down)
	if billed != 520 {
		t.Fatalf("coefficient→threshold fold: billed = %d; want 520", billed)
	}
	charged := applyCoeff(billed, 1.5)
	if charged != 780 {
		t.Fatalf("silo charge: = %d; want 780", charged)
	}
	// Exactly-once: re-running billDelta on the RAW delta (not the
	// billed figure) is the only sanctioned second call — the fold
	// consumes source counters, so production never re-feeds billed
	// bytes. Pin that billDelta is pure in its inputs:
	_, again := billDelta(inb, 0, 0, 120)
	if again != billed {
		t.Fatalf("billDelta not deterministic: %d vs %d", again, billed)
	}
}

// TestAddClientTrafficCoefficientFold is the DB-level fold: a client on
// a coefficient-2 inbound moving (100, 1000) is billed (200, 2000).
func TestAddClientTrafficCoefficientFold(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	db := database.GetDB()
	inb := &model.Inbound{
		UserId: 1, Remark: "coef", Enable: true, Protocol: model.VLESS,
		Tag: "in-coef", Coefficient: 2,
		Settings: `{"clients":[{"id":"11111111-1111-1111-1111-111111111111","email":"coef@test","enable":true}]}`,
	}
	if err := db.Create(inb).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	client := &model.ClientRecord{Email: "coef@test", Enable: true, UUID: "11111111-1111-1111-1111-111111111111"}
	if err := db.Create(client).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: client.Id, InboundId: inb.Id}).Error; err != nil {
		t.Fatalf("link client: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{InboundId: inb.Id, Email: "coef@test", Enable: true}).Error; err != nil {
		t.Fatalf("create traffic row: %v", err)
	}
	s := &InboundService{}
	_, _, err := s.AddTraffic(nil, []*xray.ClientTraffic{{Email: "coef@test", Up: 100, Down: 1000}})
	if err != nil {
		t.Fatalf("AddTraffic: %v", err)
	}
	var got xray.ClientTraffic
	if err := db.Where("email = ?", "coef@test").First(&got).Error; err != nil {
		t.Fatalf("read traffic: %v", err)
	}
	if got.Up != 200 || got.Down != 2000 {
		t.Errorf("up/down = %d/%d; want 200/2000 (delta x coefficient 2)", got.Up, got.Down)
	}
}
