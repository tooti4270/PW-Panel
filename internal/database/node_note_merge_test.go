package database

import (
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// Wave-1: the legacy agent-only note column folds into remark at boot.
func TestMergeNodeNoteIntoRemark(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "note-merge.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Node{}); err != nil {
		t.Fatal(err)
	}
	rows := []*model.Node{
		{Name: "both", Remark: "edge", Note: "agent note"},
		{Name: "note-only", Note: "moved"},
		{Name: "remark-only", Remark: "kept"},
		{Name: "same", Remark: "dup", Note: "dup"},
		{Name: "neither"},
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := mergeNodeNoteIntoRemark(db); err != nil {
		t.Fatal(err)
	}
	// Idempotent: a second run changes nothing.
	if err := mergeNodeNoteIntoRemark(db); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"both":        {"edge; agent note", ""},
		"note-only":   {"moved", ""},
		"remark-only": {"kept", ""},
		"same":        {"dup", ""},
		"neither":     {"", ""},
	}
	var got []*model.Node
	if err := db.Order("id asc").Find(&got).Error; err != nil {
		t.Fatal(err)
	}
	for _, n := range got {
		w := want[n.Name]
		if n.Remark != w[0] || n.Note != w[1] {
			t.Errorf("node %q: remark=%q note=%q, want remark=%q note=%q", n.Name, n.Remark, n.Note, w[0], w[1])
		}
	}
}
