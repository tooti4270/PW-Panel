package service

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// --- Phase 3: speed resolution -------------------------------------------------

func TestResolveOpenVPNSpeedsOverrideAndGlobal(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))

	var ss SettingService
	if err := ss.SetOpenVPNSpeeds(8, 2); err != nil {
		t.Fatal(err)
	}
	// No override: the global defaults apply.
	plain := testOpenVPNInbound()
	if n, e := ResolveOpenVPNSpeeds(plain); n != 8 || e != 2 {
		t.Fatalf("global speeds not resolved: normal=%d emergency=%d", n, e)
	}
	// Per-inbound override wins per value; the untouched value
	// still inherits the global default.
	over := testOpenVPNInbound()
	over.Settings = `{"proto":"udp","speedNormalMbps":20}`
	if n, e := ResolveOpenVPNSpeeds(over); n != 20 || e != 2 {
		t.Fatalf("partial override wrong: normal=%d emergency=%d", n, e)
	}
	over.Settings = `{"proto":"udp","speedNormalMbps":0,"speedEmergencyMbps":5}`
	if n, e := ResolveOpenVPNSpeeds(over); n != 0 || e != 5 {
		t.Fatalf("explicit-zero override wrong: normal=%d emergency=%d", n, e)
	}
	// Negative input clamps to unlimited on both levels.
	if err := ss.SetOpenVPNSpeeds(-3, -1); err != nil {
		t.Fatal(err)
	}
	if n, e := ResolveOpenVPNSpeeds(plain); n != 0 || e != 0 {
		t.Fatalf("negative globals not clamped: normal=%d emergency=%d", n, e)
	}
	over.Settings = `{"proto":"udp","speedEmergencyMbps":-7}`
	if _, e := ResolveOpenVPNSpeeds(over); e != 0 {
		t.Fatalf("negative override not clamped: emergency=%d", e)
	}
}

func TestApplicableOpenVPNSpeedFollowsWindow(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))

	var ss SettingService
	if err := ss.SetOpenVPNSpeeds(8, 2); err != nil {
		t.Fatal(err)
	}
	// Per-client window (rework): the client carries its own window.
	rec := &model.ClientRecord{
		Email: "speedy@example.test", Enable: true,
		EmergencyEnabled: true, EmergencyWindowStart: "09:00", EmergencyWindowEnd: "18:00",
	}
	if err := database.GetDB().Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	ib := testOpenVPNInbound()
	loc := panelLocation()
	inside := time.Date(2026, 12, 6, 12, 0, 0, 0, loc)
	outside := time.Date(2026, 12, 6, 20, 0, 0, 0, loc)
	if got := ApplicableOpenVPNSpeed(ib, rec.Email, inside); got != 2 {
		t.Fatalf("in-window speed = %d, want emergency 2", got)
	}
	if got := ApplicableOpenVPNSpeed(ib, rec.Email, outside); got != 8 {
		t.Fatalf("outside-window speed = %d, want normal 8", got)
	}
	// No window resolved for this client: always the normal rate.
	if got := ApplicableOpenVPNSpeed(ib, "windowless@example.test", inside); got != 8 {
		t.Fatalf("windowless speed = %d, want normal 8", got)
	}
}
