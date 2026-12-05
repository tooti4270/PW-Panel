package controller

// §7b personal API keys: users manage their OWN keys; admins (super, or
// PermManageResellers for resellers they created) may manage keys for
// users they administer via ?userId=. Plaintext is shown exactly once.

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/web/service/panel"
)

type ApiKeyController struct {
	svc panel.ApiTokenService
}

func NewApiKeyController(g *gin.RouterGroup) *ApiKeyController {
	a := &ApiKeyController{}
	g.GET("/list", a.list)
	g.POST("/create", a.create)
	g.POST("/del/:id", a.del)
	g.POST("/setEnabled/:id", a.setEnabled)
	return a
}

// targetUser resolves whose keys are being managed: self by default; an
// explicit userId requires administer rights over that user.
func (a *ApiKeyController) targetUser(c *gin.Context) (int, bool) {
	actor := actorOf(c)
	if actor == nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrClientNotOwned)
		return 0, false
	}
	raw := c.Query("userId")
	if raw == "" {
		if b := c.PostForm("userId"); b != "" {
			raw = b
		}
	}
	if raw == "" {
		return actor.Id, true
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id == actor.Id {
		return actor.Id, err == nil
	}
	if actor.IsSuperAdmin {
		return id, true
	}
	// An admin may administer keys of a reseller they manage.
	if p, err := resellerSvc.ProfileFor(id); err == nil && service.CanManageReseller(actor, p) {
		return id, true
	}
	jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrClientNotOwned)
	return 0, false
}

type apiKeyCreateBody struct {
	Name      string `json:"name"`
	Scope     string `json:"scope"`
	ExpiresAt int64  `json:"expiresAt"`
	UserId    int    `json:"userId"`
}

func (a *ApiKeyController) list(c *gin.Context) {
	uid, ok := a.targetUser(c)
	if !ok {
		return
	}
	rows, err := a.svc.ListForUser(uid)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ApiKeyController) create(c *gin.Context) {
	var body apiKeyCreateBody
	_ = c.ShouldBindJSON(&body)
	uid := actorOf(c).Id
	if body.UserId > 0 && body.UserId != uid {
		// Re-run the administer check for the requested owner.
		c.Request.URL.RawQuery = "userId=" + strconv.Itoa(body.UserId)
		var ok bool
		uid, ok = a.targetUser(c)
		if !ok {
			return
		}
	}
	view, err := a.svc.CreateForUser(uid, body.Name, body.Scope, body.ExpiresAt)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, view, nil)
}

func (a *ApiKeyController) del(c *gin.Context) {
	uid, ok := a.targetUser(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.DeleteForUser(uid, id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}

func (a *ApiKeyController) setEnabled(c *gin.Context) {
	uid, ok := a.targetUser(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	_ = c.ShouldBindJSON(&body)
	if err := a.svc.SetEnabledForUser(uid, id, body.Enabled); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

var _ = model.User{}
