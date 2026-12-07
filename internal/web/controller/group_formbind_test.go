package controller

// Regression: the React page posts through HttpUtil, whose transport
// form-encodes every body (application/x-www-form-urlencoded) unless the
// caller declares JSON. The groups controller bound with ShouldBindJSON,
// so the browser's real request — "name=Afjkn&note=&..." — died in the
// JSON decoder with "invalid character 'a' in literal null (expecting
// 'u')" (the decoder reads 'n' of "name=" as a null literal). These tests
// replay the frontend's exact wire bytes.

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/locale"
)

// postRaw issues one request with an explicit Content-Type, mirroring
// groupAPIFixture.as but without forcing application/json.
func (f *groupAPIFixture) postRaw(t *testing.T, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("api_auth_user", f.super)
		c.Set("base_path", "/")
		c.Set("I18n", func(i18nType locale.I18nType, key string, keyParams ...string) string { return key })
		c.Next()
	})
	NewInboundGroupController(r.Group("/panel/api/groups"))
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// formBody renders fields exactly like the frontend's encodeForm():
// keys and values percent-encoded, empty strings kept as "key=".
func formBody(pairs ...string) string {
	if len(pairs)%2 != 0 {
		panic("formBody needs key/value pairs")
	}
	parts := make([]string, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		parts = append(parts, url.QueryEscape(pairs[i])+"="+url.QueryEscape(pairs[i+1]))
	}
	return strings.Join(parts, "&")
}

func TestGroupAPIAddFormEncodedAliPayload(t *testing.T) {
	f := newGroupAPIFixture(t)
	// Ali's exact inputs from the live report: name "Afjkn", empty note,
	// caps 0/0 — as encodeForm() serializes them.
	body := formBody("name", "Afjkn", "note", "", "volumeCapBytes", "0", "maxClients", "0")
	w := f.postRaw(t, "/panel/api/groups/add", "application/x-www-form-urlencoded; charset=UTF-8", body)
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("form-encoded group create failed: %s", resp.Msg)
	}
	var g model.Group
	if err := database.GetDB().Where("name = ?", "Afjkn").First(&g).Error; err != nil {
		t.Fatalf("created group not in db: %v", err)
	}
	if g.VolumeCapBytes != 0 || g.MaxClients != 0 {
		t.Fatalf("caps = %d/%d, want 0/0", g.VolumeCapBytes, g.MaxClients)
	}
}

func TestGroupAPISetInboundsFormEncoded(t *testing.T) {
	f := newGroupAPIFixture(t)
	db := database.GetDB()
	second := &model.Inbound{
		UserId: f.super.Id, Port: 47302, Protocol: model.VLESS,
		Remark: "SECOND-SECRET", Enable: true,
		Settings:       `{"clients":[]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Sniffing:       `{"enabled":true}`,
	}
	if err := db.Create(second).Error; err != nil {
		t.Fatalf("create second inbound: %v", err)
	}
	if err := db.Model(&model.Inbound{}).Where("id = ?", second.Id).
		Update("tag", fmt.Sprintf("inbound-%d", second.Id)).Error; err != nil {
		t.Fatal(err)
	}
	// encodeForm flattens [{inboundId, alias}, ...] to repeated bracket
	// keys with NO index, in array order:
	// inbounds[inboundId]=..&inbounds[alias]=..&inbounds[inboundId]=..&...
	body := formBody(
		"inbounds[inboundId]", fmt.Sprint(f.inbound.Id), "inbounds[alias]", "Browser Alias",
		"inbounds[inboundId]", fmt.Sprint(second.Id), "inbounds[alias]", "",
	)
	w := f.postRaw(t, fmt.Sprintf("/panel/api/groups/inbounds/%d", f.otherGrp.Id),
		"application/x-www-form-urlencoded; charset=UTF-8", body)
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("form-encoded set-inbounds failed: %s", resp.Msg)
	}
	var rows []model.GroupInbound
	if err := db.Where("group_id = ?", f.otherGrp.Id).Order("inbound_id ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("membership rows = %+v, want 2 rows", rows)
	}
	byId := map[int]string{}
	for _, r := range rows {
		byId[r.InboundId] = r.Alias
	}
	if byId[f.inbound.Id] != "Browser Alias" || byId[second.Id] != "" {
		t.Fatalf("alias pairing wrong: %+v", byId)
	}
}

func TestGroupAPIAddJSONStillWorks(t *testing.T) {
	f := newGroupAPIFixture(t)
	w := f.postRaw(t, "/panel/api/groups/add", "application/json",
		`{"name":"json-group","note":"n","volumeCapBytes":1024,"maxClients":3}`)
	resp := decodeGroupResp(t, w)
	if !resp.Success {
		t.Fatalf("JSON group create failed: %s", resp.Msg)
	}
	var g model.Group
	if err := database.GetDB().Where("name = ?", "json-group").First(&g).Error; err != nil {
		t.Fatalf("created group not in db: %v", err)
	}
	if g.VolumeCapBytes != 1024 || g.MaxClients != 3 {
		t.Fatalf("caps = %d/%d, want 1024/3", g.VolumeCapBytes, g.MaxClients)
	}
}
