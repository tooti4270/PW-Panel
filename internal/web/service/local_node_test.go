package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	dbtest "github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
)

const testEnrolFP = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func writeEnrolment(t *testing.T, dir string, enr localNodeEnrolment) string {
	t.Helper()
	raw, err := json.Marshal(enr)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, LocalNodeEnrolmentName)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func setupLocalNodeTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PWPANEL_DB_FOLDER", dir)
	dbtest.InitDB(t, filepath.Join(dir, "pw-panel.db"))
	return dir
}

func validEnrolment() localNodeEnrolment {
	return localNodeEnrolment{
		Name:            "لوکال",
		Host:            "127.0.0.1",
		Port:            23889,
		Token:           "test-agent-token",
		CertFingerprint: testEnrolFP,
	}
}

// A fresh install's hand-off creates exactly one agent node, wired
// the way the Add Node form would wire it, and the plaintext-token
// file does not survive consumption.
func TestEnsureLocalNodeCreatesNodeAndConsumesFile(t *testing.T) {
	dir := setupLocalNodeTest(t)
	path := writeEnrolment(t, dir, validEnrolment())

	if err := EnsureLocalNode(); err != nil {
		t.Fatalf("EnsureLocalNode: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("enrolment file must be deleted after consumption, stat err = %v", err)
	}

	db := database.GetDB()
	var nodes []model.Node
	if err := db.Find(&nodes).Error; err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected exactly 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if !n.IsAgent() || n.Host != "127.0.0.1" || n.AgentPort != 23889 || !n.Enable {
		t.Fatalf("local node wired wrong: %+v", n)
	}
	if !n.AllowPrivateAddress {
		t.Fatal("local node must allow its loopback address")
	}
	if n.CertFP != testEnrolFP || n.TlsVerifyMode != "pin" {
		t.Fatalf("cert pin not carried over: fp=%q mode=%q", n.CertFP, n.TlsVerifyMode)
	}
	plain, err := AgentTokenPlain(&n)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "test-agent-token" {
		t.Fatalf("stored token does not resolve back: %q", plain)
	}

	// Second start: no file, no duplicate.
	if err := EnsureLocalNode(); err != nil {
		t.Fatalf("second EnsureLocalNode: %v", err)
	}
	var count int64
	if err := db.Model(&model.Node{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("second run created a duplicate: %d nodes", count)
	}
}

// The live-panel addition path: other nodes already exist (the
// Sweden agent), and the enrolment still registers the local node —
// presence of the file is the operator's deliberate act.
func TestEnsureLocalNodeAlongsideExistingNode(t *testing.T) {
	dir := setupLocalNodeTest(t)
	db := database.GetDB()
	if err := db.Create(&model.Node{Name: "sweden", Kind: "agent", Host: "10.0.0.9", Address: "10.0.0.9", AgentPort: 23889}).Error; err != nil {
		t.Fatal(err)
	}
	writeEnrolment(t, dir, validEnrolment())

	if err := EnsureLocalNode(); err != nil {
		t.Fatalf("EnsureLocalNode: %v", err)
	}
	var count int64
	if err := db.Model(&model.Node{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("expected the local node next to the existing one, got %d nodes", count)
	}
}

// An enrolment for the same endpoint as an existing node is a no-op
// that discards the file (idempotent re-install / re-boot).
func TestEnsureLocalNodeAlreadyRegisteredDiscardsFile(t *testing.T) {
	dir := setupLocalNodeTest(t)
	db := database.GetDB()
	if err := db.Create(&model.Node{Name: "لوکال", Kind: "agent", Host: "127.0.0.1", Address: "127.0.0.1", AgentPort: 23889}).Error; err != nil {
		t.Fatal(err)
	}
	path := writeEnrolment(t, dir, validEnrolment())

	if err := EnsureLocalNode(); err != nil {
		t.Fatalf("EnsureLocalNode: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("enrolment file must be discarded when already registered, stat err = %v", err)
	}
	var count int64
	if err := db.Model(&model.Node{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("duplicate local node created: %d", count)
	}
}

// The hard rail: an enrolment file naming a non-loopback host is
// refused — this mechanism must never auto-register a remote node.
func TestEnsureLocalNodeRefusesRemoteHost(t *testing.T) {
	dir := setupLocalNodeTest(t)
	enr := validEnrolment()
	enr.Host = "203.0.113.7"
	writeEnrolment(t, dir, enr)

	if err := EnsureLocalNode(); err == nil {
		t.Fatal("expected a refusal error for a remote host")
	}
	var count int64
	if err := database.GetDB().Model(&model.Node{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("a remote-host enrolment created %d nodes", count)
	}
}

// No file (every existing install, every upgrade): a clean no-op.
func TestEnsureLocalNodeNoFile(t *testing.T) {
	setupLocalNodeTest(t)
	if err := EnsureLocalNode(); err != nil {
		t.Fatalf("EnsureLocalNode without a file: %v", err)
	}
}
