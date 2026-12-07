package sub

import (
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// subReadOnly (Settings mirror, Rebecca's subscription_read_only): when
// on, RecordSubscriptionFetch must leave last_sub_fetch untouched.
func TestRecordSubscriptionFetchReadOnly(t *testing.T) {
	initSubDB(t)
	db := database.GetDB()
	client := &model.ClientRecord{Email: "ro@example.com", SubID: "sub-ro", Enable: true}
	if err := db.Create(client).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: client.Email}).Error; err != nil {
		t.Fatalf("create traffic: %v", err)
	}
	if err := db.Create(&model.Setting{Key: "subReadOnly", Value: "true"}).Error; err != nil {
		t.Fatalf("set subReadOnly: %v", err)
	}

	svc := &SubService{}
	if err := svc.RecordSubscriptionFetch("sub-ro"); err != nil {
		t.Fatalf("RecordSubscriptionFetch (read-only): %v", err)
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", client.Email).First(&traffic).Error; err != nil {
		t.Fatalf("load traffic: %v", err)
	}
	if traffic.LastSubFetch != 0 {
		t.Fatalf("read-only mode recorded a fetch: lastSubFetch = %d", traffic.LastSubFetch)
	}

	if err := db.Model(&model.Setting{}).Where("key = ?", "subReadOnly").Update("value", "false").Error; err != nil {
		t.Fatalf("clear subReadOnly: %v", err)
	}
	if err := svc.RecordSubscriptionFetch("sub-ro"); err != nil {
		t.Fatalf("RecordSubscriptionFetch (writable): %v", err)
	}
	if err := db.Where("email = ?", client.Email).First(&traffic).Error; err != nil {
		t.Fatalf("reload traffic: %v", err)
	}
	if traffic.LastSubFetch == 0 {
		t.Fatal("writable mode did not record the fetch")
	}
}

// The disabled info node (Settings mirror): a subscription whose
// clients are all disabled resolves to the disabled remark template.
// traffic.Enable carries "at least one enabled client" here.
func TestResolveInfoNodeRemarkDisabled(t *testing.T) {
	svc := &SubService{
		subInfoNodeEnable:   true,
		subscriptionBody:    true,
		subDisabledTemplate: "🚫 {{EMAIL}} | Subscription Disabled",
	}
	mode, remark := svc.resolveInfoNodeRemark(
		"sub-off",
		[]string{"off@example.com"},
		xray.ClientTraffic{Email: "off@example.com", Enable: false},
		false,
	)
	if mode != infoNodeDisabled {
		t.Fatalf("mode = %v, want infoNodeDisabled", mode)
	}
	if !strings.Contains(remark, "off@example.com") || !strings.Contains(remark, "Subscription Disabled") {
		t.Errorf("remark = %q", remark)
	}

	// An enabled client never resolves to the disabled node.
	mode, _ = svc.resolveInfoNodeRemark(
		"sub-off",
		[]string{"off@example.com"},
		xray.ClientTraffic{Email: "off@example.com", Enable: true},
		true,
	)
	if mode == infoNodeDisabled {
		t.Error("enabled client resolved to the disabled node")
	}

	// A custom template is honoured.
	svc.subDisabledTemplate = "CUSTOM {{EMAIL}}"
	_, remark = svc.resolveInfoNodeRemark(
		"sub-off",
		[]string{"off@example.com"},
		xray.ClientTraffic{Email: "off@example.com", Enable: false},
		false,
	)
	if remark != "CUSTOM off@example.com" {
		t.Errorf("custom template remark = %q", remark)
	}

	// No clients at all: not the disabled state (an unknown subId is a
	// 404 upstream, not a disabled subscription).
	mode, _ = svc.resolveInfoNodeRemark(
		"sub-none",
		nil,
		xray.ClientTraffic{Enable: false},
		false,
	)
	if mode == infoNodeDisabled {
		t.Error("empty subscription resolved to the disabled node")
	}
}
