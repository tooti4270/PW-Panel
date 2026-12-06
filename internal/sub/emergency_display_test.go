package sub

// OpenVPN Phase 4: the subscription page's dual-pool block — shown
// only for an OpenVPN client holding emergency quota, with the
// resolved window hours; every other client renders as before.

import (
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func seedEmergencySub(t *testing.T, subId, email string, protocol model.Protocol) int {
	t.Helper()
	db := database.GetDB()
	ib := &model.Inbound{UserId: 1, Remark: "emg-in", Enable: true, Port: 31194,
		Protocol: protocol, Settings: `{"clients":[]}`, StreamSettings: `{}`, Tag: "emg-" + subId}
	if err := db.Create(ib).Error; err != nil {
		t.Fatalf("seed inbound: %v", err)
	}
	rec := &model.ClientRecord{Email: email, SubID: subId, Enable: true,
		EmergencyEnabled: true, EmergencyWindowStart: "09:00", EmergencyWindowEnd: "18:00"}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: ib.Id}).Error; err != nil {
		t.Fatalf("seed link: %v", err)
	}
	return ib.Id
}

func TestEmergencyDisplayOpenVPNClient(t *testing.T) {
	initSubDB(t)
	seedEmergencySub(t, "emg-sub", "emg@x", model.OpenVPN)
	s := &SubService{}
	traffic := xray.ClientTraffic{Email: "emg@x", EmergencyQuotaBytes: 2 << 30, EmergencyUsedBytes: 1 << 29}
	disp := s.emergencyDisplay("emg-sub", traffic)
	if disp == nil {
		t.Fatal("display must appear for an OpenVPN client with emergency quota")
	}
	if disp.QuotaBytes != 2<<30 || disp.UsedBytes != 1<<29 || disp.RemainingBytes != (2<<30)-(1<<29) {
		t.Fatalf("pool figures wrong: %+v", disp)
	}
	// The displayed hours are the CLIENT's own window (rework).
	if disp.WindowStart != "09:00" || disp.WindowEnd != "18:00" {
		t.Fatalf("window = %q-%q, want the client's own 09:00-18:00", disp.WindowStart, disp.WindowEnd)
	}
	if disp.Timezone == "" {
		t.Fatal("timezone must be named")
	}
	// The view model carries the block for page + info payload.
	page := PageData{Emergency: disp}
	ctx := (&SUBController{}).subPageContext(page)
	if ctx["emergencyQuotaByte"] != int64(2<<30) || ctx["emergencyWindowStart"] != "09:00" {
		t.Fatalf("context missing emergency block: %v", ctx["emergencyQuotaByte"])
	}
	// Force switch on: the panel force window replaces the client's
	// own hours on the page too.
	var ss service.SettingService
	if err := ss.SetOpenVPNEmergencyWindow("22:00", "06:00"); err != nil {
		t.Fatal(err)
	}
	if err := ss.SetOpenVPNForceEnabled(true); err != nil {
		t.Fatal(err)
	}
	disp = s.emergencyDisplay("emg-sub", traffic)
	if disp == nil || disp.WindowStart != "22:00" || disp.WindowEnd != "06:00" {
		t.Fatalf("force window not displayed: %+v", disp)
	}
}

func TestEmergencyDisplayDegrades(t *testing.T) {
	initSubDB(t)
	seedEmergencySub(t, "plain-sub", "plain@x", model.OpenVPN)
	seedEmergencySub(t, "vless-sub", "vless@x", model.VLESS)
	s := &SubService{}
	// No emergency quota -> no block, even on an OpenVPN inbound.
	if disp := s.emergencyDisplay("plain-sub", xray.ClientTraffic{}); disp != nil {
		t.Fatalf("no-quota client got a block: %+v", disp)
	}
	// Quota but no OpenVPN inbound -> no block.
	if disp := s.emergencyDisplay("vless-sub", xray.ClientTraffic{EmergencyQuotaBytes: 1 << 30}); disp != nil {
		t.Fatalf("non-OpenVPN client got a block: %+v", disp)
	}
	// Unknown subscription -> no block.
	if disp := s.emergencyDisplay("nope", xray.ClientTraffic{EmergencyQuotaBytes: 1 << 30}); disp != nil {
		t.Fatalf("unknown sub got a block: %+v", disp)
	}
	// And the view model stays clean without a block.
	ctx := (&SUBController{}).subPageContext(PageData{})
	if _, present := ctx["emergencyQuotaByte"]; present {
		t.Fatal("context must omit emergency keys when there is no block")
	}
}
