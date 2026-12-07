package controller

// §8 groups at the API seam: a non-super assignee must get aliases and
// nothing else — no group management, no other groups, and no full inbound
// JSON for a group-only inbound through the detail route (byte-identical
// to a nonexistent inbound) — while the super admin's management view
// keeps the real remarks. Mirrors the fork's group_idor_test.go.

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/locale"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type groupAPIFixture struct {
	super    *model.User
	member   *model.User
	inbound  *model.Inbound
	group    *model.Group
	otherGrp *model.Group
}

func newGroupAPIFixture(t *testing.T) *groupAPIFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "group_idor.db"))
	db := database.GetDB()

	super := &model.User{}
	if err := db.Order("id ASC").First(super).Error; err != nil {
		t.Fatal(err)
	}
	member := &model.User{Username: "g-member", Password: "x", Enable: true, IsReseller: true}
	if err := db.Create(member).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}
	if err := db.Create(&model.ResellerProfile{UserId: member.Id, AllowanceBytes: 100 * (int64(1024) * 1024 * 1024), CreatedBy: super.Id}).Error; err != nil {
		t.Fatalf("create profile: %v", err)
	}
	inbound := &model.Inbound{
		UserId: super.Id, Port: 47301, Protocol: model.VLESS,
		Remark: "TOP-SECRET-REMARK", Enable: true,
		Settings:       `{"clients":[{"id":"u-1","email":"g-client@x","enable":true}]}`,
		StreamSettings: `{"network":"ws","security":"reality"}`,
		Sniffing:       `{"enabled":true}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).
		Update("tag", fmt.Sprintf("inbound-%d", inbound.Id)).Error; err != nil {
		t.Fatal(err)
	}
	var gs service.GroupService
	g, err := gs.CreateGroup(super, "idor-group", "", 0, 0, 0)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	other, err := gs.CreateGroup(super, "other-group", "", 0, 0, 0)
	if err != nil {
		t.Fatalf("CreateGroup other: %v", err)
	}
	if err := gs.SetGroupInbounds(super, g.Id, []service.GroupInboundInput{{InboundId: inbound.Id, Alias: "Public Alias"}}); err != nil {
		t.Fatalf("SetGroupInbounds: %v", err)
	}
	if err := gs.Assign(super, g.Id, member.Id); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	return &groupAPIFixture{super: super, member: member, inbound: inbound, group: g, otherGrp: other}
}

func (f *groupAPIFixture) as(t *testing.T, user *model.User, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("api_auth_user", user)
		c.Set("base_path", "/")
		c.Set("I18n", func(i18nType locale.I18nType, key string, keyParams ...string) string { return key })
		c.Next()
	})
	NewInboundGroupController(r.Group("/panel/api/groups"))
	NewInboundController(r.Group("/panel/api/inbounds"))

	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type groupAPIResponse struct {
	Success bool            `json:"success"`
	Msg     string          `json:"msg"`
	Obj     json.RawMessage `json:"obj"`
}

func decodeGroupResp(t *testing.T, w *httptest.ResponseRecorder) groupAPIResponse {
	t.Helper()
	var resp groupAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return resp
}

func TestGroupAPINonSuperDeniedManagement(t *testing.T) {
	f := newGroupAPIFixture(t)
	cases := []struct{ method, path, body string }{
		{"GET", "/panel/api/groups/list", ""},
		{"GET", fmt.Sprintf("/panel/api/groups/get/%d", f.group.Id), ""},
		{"GET", fmt.Sprintf("/panel/api/groups/get/%d", f.otherGrp.Id), ""},
		{"POST", "/panel/api/groups/add", `{"name":"evil"}`},
		{"POST", fmt.Sprintf("/panel/api/groups/freeze/%d", f.group.Id), `{}`},
		{"POST", fmt.Sprintf("/panel/api/groups/unfreeze/%d", f.group.Id), `{}`},
		{"POST", fmt.Sprintf("/panel/api/groups/del/%d", f.group.Id), `{}`},
		{"POST", fmt.Sprintf("/panel/api/groups/transfer/%d", f.group.Id),
			fmt.Sprintf(`{"fromUserId":%d,"toUserId":%d}`, f.member.Id, f.member.Id)},
	}
	for _, tc := range cases {
		w := f.as(t, f.member, tc.method, tc.path, tc.body)
		resp := decodeGroupResp(t, w)
		if resp.Success {
			t.Errorf("member %s %s succeeded; want denial (body %s)", tc.method, tc.path, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "TOP-SECRET-REMARK") {
			t.Errorf("member %s %s leaked the real remark: %s", tc.method, tc.path, w.Body.String())
		}
	}
}

func TestGroupAPIPickerIsBlackBox(t *testing.T) {
	f := newGroupAPIFixture(t)
	w := f.as(t, f.member, "GET", "/panel/api/groups/picker", "")
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("picker failed for assignee: %s", w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "Public Alias") {
		t.Errorf("picker does not carry the alias: %s", body)
	}
	for _, forbidden := range []string{
		"TOP-SECRET-REMARK", "remark", "protocol", "streamSettings",
		"settings", "sniffing", "47301", "reality",
	} {
		if strings.Contains(body, forbidden) {
			t.Errorf("picker payload leaks %q: %s", forbidden, body)
		}
	}
	// Shape exactness at the wire: each entry has exactly the four keys.
	var payload struct {
		Obj []map[string]any `json:"obj"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Obj) != 1 || len(payload.Obj[0]) != 4 {
		t.Fatalf("picker obj = %v; want one entry with exactly 4 keys", payload.Obj)
	}
}

func TestGroupAPIInboundDetailDeniedForGroupOnly(t *testing.T) {
	f := newGroupAPIFixture(t)
	w := f.as(t, f.member, "GET", fmt.Sprintf("/panel/api/inbounds/get/%d", f.inbound.Id), "")
	resp := decodeGroupResp(t, w)
	if resp.Success {
		t.Errorf("group-only member read inbound detail: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "TOP-SECRET-REMARK") ||
		strings.Contains(w.Body.String(), "streamSettings") {
		t.Errorf("inbound detail leaked to group-only member: %s", w.Body.String())
	}
	// Byte-equality: the group-only detail answer must be indistinguishable
	// from a nonexistent inbound's.
	wMissing := f.as(t, f.member, "GET", "/panel/api/inbounds/get/99999", "")
	if w.Body.String() != wMissing.Body.String() {
		t.Errorf("group-only detail body differs from nonexistent:\n got: %s\nwant: %s", w.Body.String(), wMissing.Body.String())
	}

	// Management :id routes answer the same way for a group-only inbound.
	wMgmt := f.as(t, f.member, "POST", fmt.Sprintf("/panel/api/inbounds/setEnable/%d", f.inbound.Id), `{"enable":false}`)
	if decodeGroupResp(t, wMgmt).Success {
		t.Errorf("group-only member toggled inbound enable: %s", wMgmt.Body.String())
	}
	if strings.Contains(wMgmt.Body.String(), "TOP-SECRET-REMARK") {
		t.Errorf("management route leaked: %s", wMgmt.Body.String())
	}

	// The inbound LIST, by contrast, includes the group inbound sanitized:
	// no remark, no protocol/port/stream settings, counters zeroed.
	w = f.as(t, f.member, "GET", "/panel/api/inbounds/list", "")
	resp = decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("list failed for member: %s", w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, fmt.Sprintf(`"id":%d`, f.inbound.Id)) {
		t.Errorf("list does not include the group inbound at all: %s", body)
	}
	for _, forbidden := range []string{"TOP-SECRET-REMARK", "reality", `"port":47301`, "g-client@x", "decryption"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("list payload leaks %q: %s", forbidden, body)
		}
	}
}

func TestGroupAPISuperSeesRealRemarks(t *testing.T) {
	f := newGroupAPIFixture(t)
	w := f.as(t, f.super, "GET", "/panel/api/groups/list", "")
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("super list failed: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "TOP-SECRET-REMARK") {
		t.Errorf("super management view lost the real remark: %s", w.Body.String())
	}
}
