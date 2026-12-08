package sub

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// Wave-1: sing-box was the one negotiated format without placeholder
// configs — an expired/depleted/disabled client got an empty body that
// the controller turned into an error. These tests pin the replacement:
// a minimal importable sing-box config tagged with the state's message,
// mirroring the links/Clash/JSON info-node behaviour.

func seedSingboxStateClient(t *testing.T, subId, email string, enable bool, expiryTime int64, up, down, total int64) {
	t.Helper()
	db := database.GetDB()
	ib := &model.Inbound{
		Id:             1,
		UserId:         1,
		Remark:         "Germany-VLESS",
		Enable:         true,
		Port:           443,
		Protocol:       model.VLESS,
		Settings:       fmt.Sprintf(`{"clients":[{"id":"c1-uuid","email":%q,"subId":%q,"enable":%t,"expiryTime":%d}]}`, email, subId, enable, expiryTime),
		StreamSettings: `{"network":"tcp","security":"none"}`,
	}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	rec := &model.ClientRecord{
		Id:         1,
		Email:      email,
		SubID:      subId,
		UUID:       "c1-uuid",
		Enable:     enable,
		ExpiryTime: expiryTime,
		TotalGB:    total,
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if !enable {
		// ClientRecord.Enable carries gorm:"default:true", so Create
		// drops the zero value and the DB default (enabled) wins; force
		// the disabled state with an explicit update, as the panel's
		// own disable path does.
		if err := db.Model(&model.ClientRecord{}).Where("id = ?", rec.Id).
			Update("enable", false).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.ClientInbound{InboundId: 1, ClientId: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId:  1,
		Email:      email,
		Up:         up,
		Down:       down,
		Total:      total,
		ExpiryTime: expiryTime,
		Enable:     enable,
	}).Error; err != nil {
		t.Fatal(err)
	}
}

func assertSingboxPlaceholder(t *testing.T, out, wantRemarkPart string) {
	t.Helper()
	if out == "" {
		t.Fatal("expected a placeholder sing-box body, got empty (the old dead end)")
	}
	var cfg struct {
		Outbounds []struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		} `json:"outbounds"`
		Route struct {
			Final string `json:"final"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("placeholder body is not valid JSON: %v\n%s", err, out)
	}
	found := false
	for _, ob := range cfg.Outbounds {
		if ob.Type == "socks" && strings.Contains(ob.Tag, wantRemarkPart) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no socks outbound tagged with %q in placeholder:\n%s", wantRemarkPart, out)
	}
	if cfg.Route.Final != "proxy" {
		t.Fatalf("placeholder route.final = %q, want proxy", cfg.Route.Final)
	}
}

func TestSubSingbox_InfoNode_Expired(t *testing.T) {
	setupInfoNodeTestDB(t)
	expired := time.Now().Add(-24 * time.Hour).UnixMilli()
	seedSingboxStateClient(t, "sub-sb-exp", "exp@test.com", true, expired, 0, 0, 0)

	sub := NewSubService("{{INBOUND}}")
	sub.subInfoNodeEnable = true
	sub.subExpiredTemplate = service.DefaultSubExpiredTemplate
	sb := NewSubSingboxService(sub)

	out, _, err := sb.GetSingbox("sub-sb-exp", "sub.example.com")
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	assertSingboxPlaceholder(t, out, "Expired")
}

func TestSubSingbox_InfoNode_Depleted(t *testing.T) {
	setupInfoNodeTestDB(t)
	seedSingboxStateClient(t, "sub-sb-dep", "dep@test.com", true, 0, 600, 400, 1000)

	sub := NewSubService("{{INBOUND}}")
	sub.subInfoNodeEnable = true
	sub.subTrafficDepletedTemplate = service.DefaultSubTrafficDepletedTemplate
	sb := NewSubSingboxService(sub)

	out, _, err := sb.GetSingbox("sub-sb-dep", "sub.example.com")
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	assertSingboxPlaceholder(t, out, "Traffic Depleted")
}

func TestSubSingbox_InfoNode_Disabled(t *testing.T) {
	setupInfoNodeTestDB(t)
	seedSingboxStateClient(t, "sub-sb-dis", "dis@test.com", false, 0, 0, 0, 0)

	sub := NewSubService("{{INBOUND}}")
	sub.subInfoNodeEnable = true
	sub.subDisabledTemplate = service.DefaultSubDisabledTemplate
	sb := NewSubSingboxService(sub)

	out, _, err := sb.GetSingbox("sub-sb-dis", "sub.example.com")
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	assertSingboxPlaceholder(t, out, "Subscription Disabled")
}

func TestSubSingbox_InfoNode_ActiveUnchanged(t *testing.T) {
	setupInfoNodeTestDB(t)
	seedSingboxStateClient(t, "sub-sb-ok", "ok@test.com", true, 0, 10, 10, 1000)

	sub := NewSubService("{{INBOUND}}")
	sub.subInfoNodeEnable = true
	sb := NewSubSingboxService(sub)

	out, _, err := sb.GetSingbox("sub-sb-ok", "sub.example.com")
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	if !strings.Contains(out, "Germany-VLESS") {
		t.Fatalf("active client lost its real outbound:\n%s", out)
	}
	if strings.Contains(out, "Subscription Disabled") || strings.Contains(out, "Traffic Depleted") {
		t.Fatalf("active client got a state placeholder:\n%s", out)
	}
}
