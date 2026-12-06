package database

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// The §4 sidecar credentials (shadowtls password / snell userkey) of
// fork-migrated clients live only in inbound settings JSON; the boot
// backfill must promote them into the client records' columns without
// ever overwriting a value the record already carries.
func TestClientSidecarCredentialsBackfillFromSettings(t *testing.T) {
	dbDir := t.TempDir()
	dbPath := filepath.Join(dbDir, "pw-panel.db")
	legacy, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"CREATE TABLE clients (id INTEGER PRIMARY KEY AUTOINCREMENT, email TEXT NOT NULL UNIQUE, shadow_tls_password TEXT DEFAULT '', snell_userkey TEXT DEFAULT '', created_at INTEGER DEFAULT 0, updated_at INTEGER DEFAULT 0)",
		"INSERT INTO clients (email, shadow_tls_password, snell_userkey) VALUES ('migrated@example', '', ''), ('settled@example', 'keep-st', 'keep-uk'), ('orphan@example', '', '')",
		"CREATE TABLE inbounds (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, port INTEGER NOT NULL, protocol TEXT, settings TEXT)",
		`INSERT INTO inbounds (id, user_id, port, protocol, settings) VALUES (51, 1, 31015, 'shadowtls', '{"clients":[{"email":"migrated@example","shadowTlsPassword":"st-from-settings"}]}'), (52, 1, 31016, 'snell', '{"clients":[{"email":"migrated@example","snellUserkey":"uk-from-settings"}]}')`,
	} {
		if _, err := legacy.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XUI_DB_FOLDER", dbDir)
	t.Setenv("XUI_DB_TYPE", "sqlite")
	if err := InitDB(dbPath); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = CloseDB() })

	got := map[string]model.ClientRecord{}
	var records []model.ClientRecord
	if err := GetDB().Find(&records).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		got[r.Email] = r
	}

	migrated, ok := got["migrated@example"]
	if !ok {
		t.Fatalf("migrated@example record missing: %v", got)
	}
	if migrated.ShadowTlsPassword != "st-from-settings" {
		t.Fatalf("shadow_tls_password = %q, want backfilled %q", migrated.ShadowTlsPassword, "st-from-settings")
	}
	if migrated.SnellUserkey != "uk-from-settings" {
		t.Fatalf("snell_userkey = %q, want backfilled %q", migrated.SnellUserkey, "uk-from-settings")
	}

	settled := got["settled@example"]
	if settled.ShadowTlsPassword != "keep-st" || settled.SnellUserkey != "keep-uk" {
		t.Fatalf("pre-filled record overwritten: %+v", settled)
	}

	orphan := got["orphan@example"]
	if orphan.ShadowTlsPassword != "" || orphan.SnellUserkey != "" {
		t.Fatalf("record without a settings source gained credentials: %+v", orphan)
	}

	// Idempotent: a second run changes nothing.
	if err := migrateClientSidecarCredentialsFromSettings(); err != nil {
		t.Fatalf("second run: %v", err)
	}
	var again model.ClientRecord
	if err := GetDB().Where("email = ?", "migrated@example").Take(&again).Error; err != nil {
		t.Fatal(err)
	}
	if again.ShadowTlsPassword != "st-from-settings" || again.SnellUserkey != "uk-from-settings" {
		t.Fatalf("second run altered the record: %+v", again)
	}
}
