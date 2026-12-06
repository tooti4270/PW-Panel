package service

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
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
	ib := testOpenVPNInbound()
	ib.Settings = `{"proto":"udp","emergencyWindowStart":"09:00","emergencyWindowEnd":"18:00"}`
	loc := panelLocation()
	inside := time.Date(2026, 12, 6, 12, 0, 0, 0, loc)
	outside := time.Date(2026, 12, 6, 20, 0, 0, 0, loc)
	if got := ApplicableOpenVPNSpeed(ib, inside); got != 2 {
		t.Fatalf("in-window speed = %d, want emergency 2", got)
	}
	if got := ApplicableOpenVPNSpeed(ib, outside); got != 8 {
		t.Fatalf("outside-window speed = %d, want normal 8", got)
	}
	// No window resolved: always the normal rate.
	plain := testOpenVPNInbound()
	if got := ApplicableOpenVPNSpeed(plain, inside); got != 8 {
		t.Fatalf("windowless speed = %d, want normal 8", got)
	}
}
