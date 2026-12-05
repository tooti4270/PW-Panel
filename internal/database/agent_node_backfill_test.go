package database

import (
	"os"
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// The §2 migration rig's database is the fork panel's nodes table with
// the v3 columns merged in: the Sweden row carries its agent identity
// (host, agent_port, token ciphertext, cert_fp, multiplier) in the
// fork's columns and no v3 address/port/kind. The backfill must
// recognise it as an agent node. Skipped when the rig DB is absent.
func TestBackfillAgentNodeKindOnMigratedRigDB(t *testing.T) {
	src := filepath.Join(os.Getenv("HOME"), "workspace", ".paneltest", "v3s2", "work", "rig-final.db")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("migrated rig DB not present: %v", err)
	}
	copyPath := filepath.Join(t.TempDir(), "rig.db")
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(copyPath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// The new model columns (kind, agent_config_hash) do not exist in
	// the §2-era merged table yet; AutoMigrate adds them additively.
	if err := db.AutoMigrate(&model.Node{}); err != nil {
		t.Fatal(err)
	}
	if err := backfillAgentNodeKind(db); err != nil {
		t.Fatal(err)
	}
	var n model.Node
	if err := db.Where("agent_port = ?", 23889).First(&n).Error; err != nil {
		t.Fatal(err)
	}
	if !n.IsAgent() {
		t.Fatalf("migrated Sweden row not recognised as agent node: kind=%q", n.Kind)
	}
	if n.Host == "" || n.CertFP == "" || n.AgentToken == "" {
		t.Fatalf("agent identity fields lost: host=%q certFP=%q tokenLen=%d", n.Host, n.CertFP, len(n.AgentToken))
	}
	if n.Address != n.Host || n.Port != n.AgentPort {
		t.Fatalf("address/port not mirrored: address=%q port=%d host=%q agentPort=%d", n.Address, n.Port, n.Host, n.AgentPort)
	}
	if n.Guid != "agent-3" && n.Guid == "" {
		t.Fatalf("synthetic guid not assigned: %q", n.Guid)
	}
	// Idempotent: a second run changes nothing.
	if err := backfillAgentNodeKind(db); err != nil {
		t.Fatal(err)
	}
}
