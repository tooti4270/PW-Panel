package controller

// §8 black-box groups API (PasarGuard model), ported from the fork's
// web/controller/group.go. Mounted at /panel/api/groups — NOT to be
// confused with v3's client groups at /panel/api/clients/groups (a client
// label feature; untouched).
//
// Every mutation — and every read of real inbound data — is SUPER-ADMIN
// ONLY, enforced in GroupService (requireGroupSuper), not merely here: the
// handlers pass the caller down and the service refuses anyone else. The
// one non-super route is /picker, which answers with the caller's own
// black-box list (aliases only).

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type InboundGroupController struct {
	groupService   service.GroupService
	inboundService service.InboundService
	xrayService    service.XrayService
}

// NewInboundGroupController creates the controller and registers its routes.
func NewInboundGroupController(g *gin.RouterGroup) *InboundGroupController {
	a := &InboundGroupController{}
	g.GET("/picker", a.picker)
	g.GET("/list", a.list)
	g.GET("/get/:id", a.get)
	g.POST("/add", a.add)
	g.POST("/update/:id", a.update)
	g.POST("/del/:id", a.del)
	g.POST("/inbounds/:id", a.setInbounds)
	g.POST("/assign/:id", a.assign)
	g.POST("/unassign/:id", a.unassign)
	g.POST("/freeze/:id", a.freeze)
	g.POST("/unfreeze/:id", a.unfreeze)
	g.POST("/transfer/:id", a.transfer)
	return a
}

func inboundGroupIdParam(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrGroupNotFound)
		return 0, false
	}
	return id, true
}

func (a *InboundGroupController) picker(c *gin.Context) {
	picker, err := a.groupService.PickerFor(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, picker, nil)
}

func (a *InboundGroupController) list(c *gin.Context) {
	groups, err := a.groupService.ListGroups(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, groups, nil)
}

func (a *InboundGroupController) get(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	view, err := a.groupService.GroupDetail(actorOf(c), id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, view, nil)
}

// The React page posts through HttpUtil, which form-encodes bodies
// (application/x-www-form-urlencoded); API clients post JSON. Bind with
// ShouldBind + dual tags — the sponsor/reseller convention — so both
// transports work. (ShouldBindJSON alone rejects the browser's form body
// in the JSON decoder: "invalid character 'a' in literal null".)
type inboundGroupForm struct {
	Name           string `json:"name" form:"name"`
	Note           string `json:"note" form:"note"`
	VolumeCapBytes int64  `json:"volumeCapBytes" form:"volumeCapBytes"`
	MaxClients     int    `json:"maxClients" form:"maxClients"`
}

func (a *InboundGroupController) add(c *gin.Context) {
	var form inboundGroupForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	g, err := a.groupService.CreateGroup(actorOf(c), form.Name, form.Note, form.VolumeCapBytes, form.MaxClients)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, g, nil)
}

func (a *InboundGroupController) update(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form inboundGroupForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.groupService.UpdateGroup(actorOf(c), id, form.Name, form.Note, form.VolumeCapBytes, form.MaxClients); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) del(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	if err := a.groupService.DeleteGroup(actorOf(c), id, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}

type setGroupInboundsForm struct {
	Inbounds []service.GroupInboundInput `json:"inbounds" form:"inbounds"`
}

func (a *InboundGroupController) setInbounds(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form setGroupInboundsForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if len(form.Inbounds) == 0 && c.ContentType() != "application/json" {
		form.Inbounds = parseFlattenedGroupInbounds(c)
	}
	if err := a.groupService.SetGroupInbounds(actorOf(c), id, form.Inbounds, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

// parseFlattenedGroupInbounds rebuilds the membership list from the
// browser transport's flattened form encoding: encodeForm emits repeated
// inbounds[inboundId]= / inbounds[alias]= pairs (no index), which Gin's
// form binder cannot zip into a slice of structs. The two value lists
// pair up by position; an alias list shorter than the id list (alias is
// optional) pads with empty aliases. A genuinely empty membership posts
// no pairs at all and still parses to an empty list.
func parseFlattenedGroupInbounds(c *gin.Context) []service.GroupInboundInput {
	ids := c.PostFormArray("inbounds[inboundId]")
	aliases := c.PostFormArray("inbounds[alias]")
	out := make([]service.GroupInboundInput, 0, len(ids))
	for i, raw := range ids {
		id, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || id <= 0 {
			continue
		}
		alias := ""
		if i < len(aliases) {
			alias = aliases[i]
		}
		out = append(out, service.GroupInboundInput{InboundId: id, Alias: alias})
	}
	return out
}

type groupAssignForm struct {
	UserId int `json:"userId" form:"userId"`
}

func (a *InboundGroupController) assign(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form groupAssignForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.groupService.Assign(actorOf(c), id, form.UserId); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) unassign(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form groupAssignForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.groupService.Unassign(actorOf(c), id, form.UserId); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) freeze(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	if err := a.groupService.Freeze(actorOf(c), id, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) unfreeze(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	if err := a.groupService.Unfreeze(actorOf(c), id, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

type groupTransferForm struct {
	FromUserId int `json:"fromUserId" form:"fromUserId"`
	ToUserId   int `json:"toUserId" form:"toUserId"`
}

func (a *InboundGroupController) transfer(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form groupTransferForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.groupService.Transfer(actorOf(c), id, form.FromUserId, form.ToUserId); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}
