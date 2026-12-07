package controller

// Hybrid (Rebecca-parity) group endpoints under the browser's real
// form-encoded transport: per-assignee limits with the coefficient as a
// string, ordered membership posts, the summary/users reads, and the
// bulk client action with repeated emails keys.

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/locale"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

func (f *groupAPIFixture) getRaw(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("api_auth_user", f.super)
		c.Set("base_path", "/")
		c.Set("I18n", func(i18nType locale.I18nType, key string, keyParams ...string) string { return key })
		c.Next()
	})
	NewInboundGroupController(r.Group("/panel/api/groups"))
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestGroupAPISetAssignmentLimitsFormEncoded(t *testing.T) {
	f := newGroupAPIFixture(t)
	// The browser's encodeForm() bytes: booleans as "true"/"false", the
	// coefficient override as a plain string.
	body := formBody(
		"userId", fmt.Sprint(f.member.Id),
		"dataLimit", "5000", "usersLimit", "7",
		"trafficLimitMode", "created", "showUserTraffic", "false",
		"usageCoefficient", "2.5",
		"deleteUserUsageLimitEnabled", "true", "deleteUserUsageLimit", "900",
	)
	w := f.postRaw(t, fmt.Sprintf("/panel/api/groups/admins/%d", f.group.Id),
		"application/x-www-form-urlencoded; charset=UTF-8", body)
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("form-encoded set-limits failed: %s", resp.Msg)
	}
	var gs service.GroupService
	a, err := gs.AssignmentFor(f.group.Id, f.member.Id)
	if err != nil || a == nil {
		t.Fatalf("AssignmentFor: %v", err)
	}
	if a.DataLimit != 5000 || a.UsersLimit != 7 || a.TrafficLimitMode != "created" ||
		a.ShowUserTraffic || a.UsageCoefficient == nil || *a.UsageCoefficient != 2.5 ||
		!a.DeleteUserUsageLimitEnabled || a.DeleteUserUsageLimit != 900 {
		t.Errorf("assignment after form post = %+v; want the posted limits", a)
	}
	// Empty coefficient string = inherit (nil).
	body = formBody(
		"userId", fmt.Sprint(f.member.Id),
		"dataLimit", "0", "usersLimit", "0",
		"trafficLimitMode", "used", "showUserTraffic", "true",
		"usageCoefficient", "",
		"deleteUserUsageLimitEnabled", "false", "deleteUserUsageLimit", "0",
	)
	w = f.postRaw(t, fmt.Sprintf("/panel/api/groups/admins/%d", f.group.Id),
		"application/x-www-form-urlencoded; charset=UTF-8", body)
	if resp := decodeGroupResp(t, w); !resp.Success {
		t.Fatalf("second set-limits failed: %s", resp.Msg)
	}
	a, _ = gs.AssignmentFor(f.group.Id, f.member.Id)
	if a.UsageCoefficient != nil {
		t.Errorf("coefficient after empty post = %v; want nil (inherit)", *a.UsageCoefficient)
	}
}

func TestGroupAPISetInboundsFormEncodedWithSort(t *testing.T) {
	f := newGroupAPIFixture(t)
	db := database.GetDB()
	second := &model.Inbound{
		UserId: f.super.Id, Port: 47311, Protocol: model.VLESS,
		Remark: "SECOND", Enable: true,
		Settings:       `{"clients":[]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Sniffing:       `{"enabled":true}`,
	}
	if err := db.Create(second).Error; err != nil {
		t.Fatalf("create second inbound: %v", err)
	}
	// Posted order: second first (sort 0), fixture inbound second (sort 1).
	body := formBody(
		"inbounds[inboundId]", fmt.Sprint(second.Id), "inbounds[alias]", "B", "inbounds[sort]", "0",
		"inbounds[inboundId]", fmt.Sprint(f.inbound.Id), "inbounds[alias]", "A", "inbounds[sort]", "1",
	)
	w := f.postRaw(t, fmt.Sprintf("/panel/api/groups/inbounds/%d", f.group.Id),
		"application/x-www-form-urlencoded; charset=UTF-8", body)
	if resp := decodeGroupResp(t, w); !resp.Success {
		t.Fatalf("form-encoded ordered set-inbounds failed: %s", resp.Msg)
	}
	var rows []model.GroupInbound
	if err := db.Where("group_id = ?", f.group.Id).Order("sort ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].InboundId != second.Id || rows[1].InboundId != f.inbound.Id {
		t.Fatalf("stored order = %+v; want second,inbound", rows)
	}
	// The list view renders the same order.
	w = f.getRaw(t, "/panel/api/groups/list")
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("list failed: %s", resp.Msg)
	}
	if !strings.Contains(string(resp.Obj), `"sort":0`) {
		t.Errorf("list payload lacks the stored sort: %s", string(resp.Obj))
	}
}

func TestGroupAPISummaryAndUsers(t *testing.T) {
	f := newGroupAPIFixture(t)
	w := f.getRaw(t, "/panel/api/groups/summary")
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("summary failed: %s", resp.Msg)
	}
	if !strings.Contains(string(resp.Obj), `"totalGroups":2`) {
		t.Errorf("summary payload = %s; want totalGroups 2", string(resp.Obj))
	}
	w = f.getRaw(t, "/panel/api/groups/users")
	resp = decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("users failed: %s", resp.Msg)
	}
	if !strings.Contains(string(resp.Obj), `"username":"g-member"`) ||
		!strings.Contains(string(resp.Obj), `"isReseller":true`) {
		t.Errorf("users payload = %s; want the member by name", string(resp.Obj))
	}
}

func TestGroupAPIClientsActionFormEncoded(t *testing.T) {
	f := newGroupAPIFixture(t)
	// Repeated emails keys, exactly like encodeForm emits for an array.
	body := "emails=a%40x&emails=b%40x&action=disable"
	w := f.postRaw(t, fmt.Sprintf("/panel/api/groups/clients-action/%d", f.group.Id),
		"application/x-www-form-urlencoded; charset=UTF-8", body)
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("clients-action failed: %s", resp.Msg)
	}
	if !strings.Contains(string(resp.Obj), `"affected":0`) {
		t.Errorf("clients-action payload = %s; want affected 0 (foreign emails dropped)", string(resp.Obj))
	}
	body = formBody("action", "bogus", "emails", "a@x")
	w = f.postRaw(t, fmt.Sprintf("/panel/api/groups/clients-action/%d", f.group.Id),
		"application/x-www-form-urlencoded; charset=UTF-8", body)
	if resp := decodeGroupResp(t, w); resp.Success {
		t.Errorf("bogus action succeeded; want refusal")
	}
}
