package controller

// §7b bot-API contract tests: envelope, machine codes, anti-enumeration
// byte-equality, charge-exactly-once through the §7a seams.

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/web/service/panel"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

const botTestGB = int64(1024 * 1024 * 1024)

type botRig struct {
	engine   *gin.Engine
	key      string
	adminKey string
	reseller *model.User
}

func setupBotRig(t *testing.T) *botRig {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "pw-panel.db"))
	db := database.GetDB()
	// Reseller with 5GB, grant on inbound 1.
	reseller := &model.User{Username: "bot-reseller", Password: "x", IsReseller: true, Enable: true}
	if err := db.Create(reseller).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ResellerProfile{UserId: reseller.Id, AllowanceBytes: 5 * botTestGB, CreatedBy: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundAccess{UserId: reseller.Id, InboundId: 1}).Error; err != nil {
		t.Fatal(err)
	}
	// Minimal vless inbound id=1.
	ib := &model.Inbound{Id: 1, UserId: 1, Remark: "bot-in", Enable: true, Port: 24443, Protocol: model.VLESS,
		Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`, Tag: "in-24443-tcp", Sniffing: `{"enabled":false}`}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	ts := panel.ApiTokenService{}
	kv, err := ts.CreateForUser(reseller.Id, "bot-key", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	// Admin (first user) personal key -> WALLET_NOT_FOUND on bot endpoints.
	akv, err := ts.CreateForUser(1, "admin-key", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	store := cookie.NewStore([]byte("bot-test-secret"))
	engine.Use(sessions.Sessions("PW-Panel", store))
	a := &APIController{}
	api := engine.Group("/panel/api")
	api.Use(a.checkAPIAuth)
	api.Use(a.enforceTokenScope)
	api.Use(a.enforceRBAC)
	NewBotController(api.Group("/bot/v1"))
	return &botRig{engine: engine, key: kv.Token, adminKey: akv.Token, reseller: reseller}
}

func (r *botRig) do(t *testing.T, method, path, key string, body any) (int, []byte) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.engine.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func botCode(t *testing.T, body []byte) string {
	t.Helper()
	var env struct {
		Success bool `json:"success"`
		Error   *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("envelope not JSON: %s", body)
	}
	if env.Error == nil {
		return ""
	}
	return env.Error.Code
}

func TestBotAPIContract(t *testing.T) {
	r := setupBotRig(t)
	db := database.GetDB()

	// No key -> 401 UNAUTHORIZED envelope.
	code, body := r.do(t, "GET", "/panel/api/bot/v1/balance", "", nil)
	if code != 401 || botCode(t, body) != "UNAUTHORIZED" {
		t.Fatalf("no-key: %d %s", code, body)
	}
	// Admin key -> WALLET_NOT_FOUND.
	code, body = r.do(t, "GET", "/panel/api/bot/v1/balance", r.adminKey, nil)
	if code != 404 || botCode(t, body) != "WALLET_NOT_FOUND" {
		t.Fatalf("admin-key balance: %d %s", code, body)
	}
	// Balance success.
	code, body = r.do(t, "GET", "/panel/api/bot/v1/balance", r.key, nil)
	if code != 200 || !strings.Contains(string(body), `"allowanceBytes":5368709120`) {
		t.Fatalf("balance: %d %s", code, body)
	}
	// Create success (201), charged exactly once.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{
		"inboundId": 1, "email": "cust-1", "totalGB": 1.0, "expireDays": 30,
	})
	if code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	if !strings.Contains(string(body), `"subscriptionLink"`) || !strings.Contains(string(body), `"email":"cust-1"`) {
		t.Fatalf("create body: %s", body)
	}
	p := &model.ResellerProfile{}
	if err := db.Where("user_id = ?", r.reseller.Id).First(p).Error; err != nil {
		t.Fatal(err)
	}
	if p.SpentBytes != botTestGB {
		t.Fatalf("spent after create = %d, want 1GB exactly once", p.SpentBytes)
	}
	// Duplicate -> 409 EMAIL_TAKEN, no extra charge.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{
		"inboundId": 1, "email": "cust-1", "totalGB": 1.0,
	})
	if code != 409 || botCode(t, body) != "EMAIL_TAKEN" {
		t.Fatalf("dup: %d %s", code, body)
	}
	// Insufficient balance -> 422 machine code, NO charge, NO client.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{
		"inboundId": 1, "email": "cust-big", "totalGB": 99.0,
	})
	if code != 422 || botCode(t, body) != "INSUFFICIENT_BALANCE" {
		t.Fatalf("insufficient: %d %s", code, body)
	}
	if err := db.Where("user_id = ?", r.reseller.Id).First(p).Error; err != nil {
		t.Fatal(err)
	}
	if p.SpentBytes != botTestGB {
		t.Fatalf("refusal charged: spent = %d", p.SpentBytes)
	}
	var n int64
	_ = db.Model(&model.ClientRecord{}).Where("email = ?", "cust-big").Count(&n).Error
	if n != 0 {
		t.Fatal("refused create left a client")
	}
	// Validation.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{"email": "x"})
	if code != 400 || botCode(t, body) != "VALIDATION" {
		t.Fatalf("validation: %d %s", code, body)
	}
	// Unassigned inbound -> NOT_FOUND.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients", r.key, map[string]any{
		"inboundId": 999, "email": "cust-2", "totalGB": 1.0,
	})
	if code != 404 || botCode(t, body) != "NOT_FOUND" {
		t.Fatalf("unassigned inbound: %d %s", code, body)
	}
	// Status of own client.
	code, body = r.do(t, "GET", "/panel/api/bot/v1/clients/cust-1", r.key, nil)
	if code != 200 || !strings.Contains(string(body), `"totalBytes":1073741824`) {
		t.Fatalf("status: %d %s", code, body)
	}
	// Anti-enumeration: foreign email and nonexistent email byte-identical.
	if err := db.Create(&model.ResellerClient{Email: "foreign-1", InboundId: 1, UserId: 999}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientRecord{Email: "foreign-1", SubID: "subforeign"}).Error; err != nil {
		t.Fatal(err)
	}
	c1, b1 := r.do(t, "GET", "/panel/api/bot/v1/clients/foreign-1", r.key, nil)
	c2, b2 := r.do(t, "GET", "/panel/api/bot/v1/clients/never-existed-1", r.key, nil)
	if c1 != 404 || c2 != 404 || !bytes.Equal(b1, b2) {
		t.Fatalf("anti-enumeration: %d %s vs %d %s", c1, b1, c2, b2)
	}
	// Topup: seed traffic so usage reflects it, then top up 1GB (charged).
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", "cust-1").Updates(map[string]any{"up": 100, "down": 23}).Error; err != nil {
		t.Fatal(err)
	}
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/cust-1/topup", r.key, map[string]any{"addGB": 1.0})
	if code != 200 || !strings.Contains(string(body), `"totalBytes":2147483648`) || !strings.Contains(string(body), `"usedBytes":123`) {
		t.Fatalf("topup: %d %s", code, body)
	}
	if err := db.Where("user_id = ?", r.reseller.Id).First(p).Error; err != nil {
		t.Fatal(err)
	}
	if p.SpentBytes != 2*botTestGB {
		t.Fatalf("spent after topup = %d, want 2GB", p.SpentBytes)
	}
	// Negative topup -> VALIDATION.
	code, body = r.do(t, "POST", "/panel/api/bot/v1/clients/cust-1/topup", r.key, map[string]any{"addGB": -1.0})
	if code != 400 || botCode(t, body) != "VALIDATION" {
		t.Fatalf("negative topup: %d %s", code, body)
	}
	// Usage reflects traffic.
	code, body = r.do(t, "GET", "/panel/api/bot/v1/usage", r.key, nil)
	if code != 200 || !strings.Contains(string(body), `"totalAllTime":123`) || !strings.Contains(string(body), `"clientCount":1`) {
		t.Fatalf("usage: %d %s", code, body)
	}
	// Revoked key dies on the very next call.
	ts := panel.ApiTokenService{}
	var rows []model.ApiToken
	_ = db.Where("user_id = ?", r.reseller.Id).Find(&rows).Error
	if err := ts.DeleteForUser(r.reseller.Id, rows[0].Id); err != nil {
		t.Fatal(err)
	}
	code, body = r.do(t, "GET", "/panel/api/bot/v1/balance", r.key, nil)
	if code != 401 || botCode(t, body) != "UNAUTHORIZED" {
		t.Fatalf("revoked: %d %s", code, body)
	}
}

func TestBotErrorMappingCodes(t *testing.T) {
	checks := []struct {
		err  error
		code string
	}{
		{service.ErrBelowMinCreate, "BELOW_MIN_CREATE"},
		{service.ErrBelowMinAdd, "BELOW_MIN_ADD"},
		{service.ErrTooManyClients, "MAX_CLIENTS"},
		{service.ErrAboveMaxCreate, "MAX_CREATE_GB"},
		{service.ErrSpeedOverCap, "SPEED_OVER_CAP"},
		{service.ErrIPOverCap, "IP_OVER_CAP"},
		{service.ErrTemplateRequired, "TEMPLATE_REQUIRED"},
		{service.ErrTemplateInbound, "TEMPLATE_INBOUND"},
		{service.ErrResellerExpired, "RESELLER_EXPIRED"},
		{service.ErrNotAReseller, "WALLET_NOT_FOUND"},
		{service.ErrClientNotOwned, "NOT_FOUND"},
	}
	for _, ch := range checks {
		if _, code := BotErrorMapping(ch.err); code != ch.code {
			t.Fatalf("mapping(%v) = %s, want %s", ch.err, code, ch.code)
		}
	}
}
