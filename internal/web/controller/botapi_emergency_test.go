package controller

// §7b Phase 4 contract tests: emergency volume on create (plan and
// template shapes), the emergency add-on with idempotency, status
// readback, and the admin grant.

import (
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func TestBotAPIEmergencyPhase4(t *testing.T) {
	r := setupBotRig(t)
	db := database.GetDB()
	// Widen the fixture wallet (5GB) so every purchase below fits.
	if err := db.Model(&model.ResellerProfile{}).Where("user_id = ?", r.reseller.Id).
		Update("allowance_bytes", 20*botTestGB).Error; err != nil {
		t.Fatal(err)
	}

	// Create with a plan shape: 1GB normal + 2GB emergency.
	// Wallet holds 5GB; the combined charge is exactly 3GB.
	code, body := r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{
		"inboundId": 1, "email": "emg-1", "totalGB": 1.0, "emergencyGB": 2.0, "expireDays": 30,
	})
	if code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	if !strings.Contains(string(body), `"emergencyQuotaBytes":2147483648`) ||
		!strings.Contains(string(body), `"emergencyUsedBytes":0`) ||
		!strings.Contains(string(body), `"emergencyRemainingBytes":2147483648`) {
		t.Fatalf("create body missing emergency pool: %s", body)
	}
	p := &model.ResellerProfile{}
	if err := db.Where("user_id = ?", r.reseller.Id).First(p).Error; err != nil {
		t.Fatal(err)
	}
	if p.SpentBytes != 3*botTestGB {
		t.Fatalf("spent after create = %d, want 3GB (1 normal + 2 emergency, charged once)", p.SpentBytes)
	}
	// The quota is on the traffic row (the pool's only store).
	tr := &xray.ClientTraffic{}
	if err := db.Where("email = ?", "emg-1").First(tr).Error; err != nil {
		t.Fatal(err)
	}
	if tr.EmergencyQuotaBytes != 2*botTestGB {
		t.Fatalf("traffic emergency quota = %d, want 2GB", tr.EmergencyQuotaBytes)
	}

	// Add-on with an idempotency key: +0.5GB, charged once.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/emg-1/emergency-addon", r.key, map[string]any{
		"addGB": 0.5, "idempotencyKey": "order-1001",
	})
	if code != 200 || !strings.Contains(string(body), `"emergencyQuotaBytes":2684354560`) {
		t.Fatalf("addon: %d %s", code, body)
	}
	if err := db.Where("user_id = ?", r.reseller.Id).First(p).Error; err != nil {
		t.Fatal(err)
	}
	if p.SpentBytes != 3*botTestGB+botTestGB/2 {
		t.Fatalf("spent after addon = %d, want 3.5GB", p.SpentBytes)
	}
	// Duplicate submission (same key): 200, NO second grant, NO charge.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/emg-1/emergency-addon", r.key, map[string]any{
		"addGB": 0.5, "idempotencyKey": "order-1001",
	})
	if code != 200 || !strings.Contains(string(body), `"emergencyQuotaBytes":2684354560`) {
		t.Fatalf("duplicate addon: %d %s", code, body)
	}
	if err := db.Where("user_id = ?", r.reseller.Id).First(p).Error; err != nil {
		t.Fatal(err)
	}
	if p.SpentBytes != 3*botTestGB+botTestGB/2 {
		t.Fatalf("duplicate charged: spent = %d", p.SpentBytes)
	}
	if err := db.Where("email = ?", "emg-1").First(tr).Error; err != nil {
		t.Fatal(err)
	}
	if tr.EmergencyQuotaBytes != 2*botTestGB+botTestGB/2 {
		t.Fatalf("duplicate granted: quota = %d", tr.EmergencyQuotaBytes)
	}
	// A different key is a new purchase.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/emg-1/emergency-addon", r.key, map[string]any{
		"addBytes": 1000, "idempotencyKey": "order-1002",
	})
	if code != 200 || !strings.Contains(string(body), `"emergencyQuotaBytes":2684355560`) {
		t.Fatalf("second addon: %d %s", code, body)
	}
	// Negative / empty add-on -> VALIDATION.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/emg-1/emergency-addon", r.key, map[string]any{"addGB": -1.0})
	if code != 400 || botCode(t, body) != "VALIDATION" {
		t.Fatalf("negative addon: %d %s", code, body)
	}
	// Foreign client -> NOT_FOUND.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/never-existed/emergency-addon", r.key, map[string]any{"addGB": 1.0})
	if code != 404 || botCode(t, body) != "NOT_FOUND" {
		t.Fatalf("foreign addon: %d %s", code, body)
	}

	// Template shape: the plan's emergencyBytes rides the template.
	tpl := &model.AccountTemplate{Name: "plan-emg", TotalGB: botTestGB, EmergencyBytes: botTestGB, DurationDays: 30, CreatedBy: 1}
	if err := db.Create(tpl).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ResellerTemplate{ResellerId: r.reseller.Id, TemplateId: tpl.Id}).Error; err != nil {
		t.Fatal(err)
	}
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{
		"inboundId": 1, "email": "emg-2", "templateId": tpl.Id,
	})
	if code != 201 || !strings.Contains(string(body), `"emergencyQuotaBytes":1073741824`) ||
		!strings.Contains(string(body), `"totalBytes":1073741824`) {
		t.Fatalf("template create: %d %s", code, body)
	}

	// Admin grant: the admin key adds emergency volume to a HOUSE
	// client (no ledger row), free of any wallet.
	if err := db.Create(&model.ClientRecord{Email: "house-1", SubID: "subhouse", Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: "house-1", Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	code, body = r.do(t, "POST", "/panel/api/bot/v1/admin/clients/house-1/emergency", r.adminKey, map[string]any{"addGB": 1.0})
	if code != 200 || !strings.Contains(string(body), `"emergencyQuotaBytes":1073741824`) {
		t.Fatalf("admin grant: %d %s", code, body)
	}
	// A reseller key may not use the admin operation.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/admin/clients/house-1/emergency", r.key, map[string]any{"addGB": 1.0})
	if code != 403 || botCode(t, body) != "FORBIDDEN" {
		t.Fatalf("reseller on admin op: %d %s", code, body)
	}
	// No key -> UNAUTHORIZED.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/admin/clients/house-1/emergency", "", map[string]any{"addGB": 1.0})
	if code != 401 || botCode(t, body) != "UNAUTHORIZED" {
		t.Fatalf("no-key admin op: %d %s", code, body)
	}
	// Unknown client -> NOT_FOUND.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/admin/clients/ghost-1/emergency", r.adminKey, map[string]any{"addGB": 1.0})
	if code != 404 || botCode(t, body) != "NOT_FOUND" {
		t.Fatalf("ghost admin grant: %d %s", code, body)
	}
}
