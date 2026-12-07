package service

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// The speedLimitEnabled master toggle (Settings mirror, Rebecca's
// user_speed_limit_enabled): off must empty both speed-limit documents,
// on (and unset) must render the configured limits.
func TestSpeedLimitMasterToggle(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	db := database.GetDB()
	inb := &model.Inbound{
		UserId: 1, Enable: true, Remark: "gate", Protocol: model.VLESS, Port: 443,
		SpeedLimitEnable: true, SpeedLimitDown: 512,
		Settings: `{"clients":[{"email":"plain@test","enable":true,"id":"11111111-1111-1111-1111-111111111111"}]}`,
	}
	if err := db.Create(inb).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	doc, err := LocalSpeedLimitDocument()
	if err != nil {
		t.Fatalf("document (default): %v", err)
	}
	if !strings.Contains(string(doc), "plain@test") {
		t.Fatalf("default document missing the limited user:\n%s", doc)
	}

	var svc SettingService
	if err := svc.setString("speedLimitEnabled", "false"); err != nil {
		t.Fatalf("set toggle off: %v", err)
	}
	doc, err = LocalSpeedLimitDocument()
	if err != nil {
		t.Fatalf("document (off): %v", err)
	}
	if strings.Contains(string(doc), "plain@test") {
		t.Errorf("toggle off still publishes limits:\n%s", doc)
	}
	nodeDoc, err := NodeSpeedLimitDocument(1)
	if err != nil {
		t.Fatalf("node document (off): %v", err)
	}
	if strings.Contains(string(nodeDoc), "plain@test") {
		t.Errorf("toggle off still publishes node limits:\n%s", nodeDoc)
	}

	if err := svc.setString("speedLimitEnabled", "true"); err != nil {
		t.Fatalf("set toggle on: %v", err)
	}
	doc, err = LocalSpeedLimitDocument()
	if err != nil {
		t.Fatalf("document (on): %v", err)
	}
	if !strings.Contains(string(doc), "plain@test") {
		t.Errorf("toggle on lost the limited user:\n%s", doc)
	}
}
