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
	"time"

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
	g.GET("/summary", a.summary)
	g.GET("/users", a.users)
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
	// Rebecca-hybrid endpoints: per-assignee limits, reset-usage,
	// per-group clients with bulk actions, usage analytics.
	g.POST("/admins/:id", a.setAdminLimits)
	g.POST("/reset-usage/:id", a.resetUsage)
	g.POST("/reset-deleted-usage/:id", a.resetDeletedUsage)
	g.GET("/clients/:id", a.clients)
	g.POST("/clients-action/:id", a.clientsAction)
	g.GET("/usage/timeseries/:id", a.usageTimeseries)
	g.GET("/usage/admins/:id", a.usageAdmins)
	g.GET("/usage/admin-timeseries/:id", a.usageAdminTimeseries)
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
	Name             string  `json:"name" form:"name"`
	Note             string  `json:"note" form:"note"`
	VolumeCapBytes   int64   `json:"volumeCapBytes" form:"volumeCapBytes"`
	MaxClients       int     `json:"maxClients" form:"maxClients"`
	UsageCoefficient float64 `json:"usageCoefficient" form:"usageCoefficient"`
}

func (a *InboundGroupController) add(c *gin.Context) {
	var form inboundGroupForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	g, err := a.groupService.CreateGroup(actorOf(c), form.Name, form.Note, form.VolumeCapBytes, form.MaxClients, form.UsageCoefficient)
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
	if err := a.groupService.UpdateGroup(actorOf(c), id, form.Name, form.Note, form.VolumeCapBytes, form.MaxClients, form.UsageCoefficient); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

type groupDeleteForm struct {
	TransferToGroupId int `json:"transferToGroupId" form:"transferToGroupId"`
}

func (a *InboundGroupController) del(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	// Optional transfer-delete (wave-1): when transferToGroupId is set,
	// member clients move to that group before the delete, satisfying
	// the sole-membership guard. An empty body keeps the plain delete.
	var form groupDeleteForm
	_ = c.ShouldBind(&form)
	var err error
	if form.TransferToGroupId > 0 {
		err = a.groupService.DeleteGroupWithTransfer(actorOf(c), id, form.TransferToGroupId, &a.inboundService)
	} else {
		err = a.groupService.DeleteGroup(actorOf(c), id, &a.inboundService)
	}
	if err != nil {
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
	sorts := c.PostFormArray("inbounds[sort]")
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
		in := service.GroupInboundInput{InboundId: id, Alias: alias}
		if i < len(sorts) {
			if sv, err := strconv.Atoi(strings.TrimSpace(sorts[i])); err == nil {
				in.Sort = &sv
			}
		}
		out = append(out, in)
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

// --- Rebecca-hybrid handlers ------------------------------------------------------

// summary feeds the services page's summary band (super only, enforced
// in the service).
func (a *InboundGroupController) summary(c *gin.Context) {
	sum, err := a.groupService.GroupsSummary(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, sum, nil)
}

type groupUserOption struct {
	Id         int    `json:"id"`
	Username   string `json:"username"`
	IsReseller bool   `json:"isReseller"`
}

// users lists the assignable panel users (non-super admins and
// resellers) for the page's name-based pickers. Super only.
func (a *InboundGroupController) users(c *gin.Context) {
	actor := actorOf(c)
	if actor == nil || !actor.IsSuperAdmin {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrGroupForbidden)
		return
	}
	var adminService service.AdminService
	users, err := adminService.ListAdmins(actor)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	out := make([]groupUserOption, 0, len(users))
	for _, u := range users {
		if u.IsSuperAdmin {
			continue
		}
		out = append(out, groupUserOption{Id: u.Id, Username: u.Username, IsReseller: u.IsReseller})
	}
	jsonObj(c, out, nil)
}

// groupAdminLimitsForm carries the limits dialog's fields. The
// coefficient rides as a string so the form transport can express
// "inherit" (empty) distinctly from a number.
type groupAdminLimitsForm struct {
	UserId                      int    `json:"userId" form:"userId"`
	DataLimit                   int64  `json:"dataLimit" form:"dataLimit"`
	UsersLimit                  int    `json:"usersLimit" form:"usersLimit"`
	TrafficLimitMode            string `json:"trafficLimitMode" form:"trafficLimitMode"`
	ShowUserTraffic             bool   `json:"showUserTraffic" form:"showUserTraffic"`
	UsageCoefficient            string `json:"usageCoefficient" form:"usageCoefficient"`
	DeleteUserUsageLimitEnabled bool   `json:"deleteUserUsageLimitEnabled" form:"deleteUserUsageLimitEnabled"`
	DeleteUserUsageLimit        int64  `json:"deleteUserUsageLimit" form:"deleteUserUsageLimit"`
}

func (a *InboundGroupController) setAdminLimits(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form groupAdminLimitsForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	in := service.AssignmentLimitsInput{
		DataLimit:                   form.DataLimit,
		UsersLimit:                  form.UsersLimit,
		TrafficLimitMode:            form.TrafficLimitMode,
		ShowUserTraffic:             form.ShowUserTraffic,
		DeleteUserUsageLimitEnabled: form.DeleteUserUsageLimitEnabled,
		DeleteUserUsageLimit:        form.DeleteUserUsageLimit,
	}
	if raw := strings.TrimSpace(form.UsageCoefficient); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
			return
		}
		in.UsageCoefficient = &v
	}
	if err := a.groupService.SetAssignmentLimits(actorOf(c), id, form.UserId, in, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) resetUsage(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	if err := a.groupService.ResetGroupUsage(actorOf(c), id, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) resetDeletedUsage(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form groupAssignForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.groupService.ResetDeletedUsersUsage(actorOf(c), id, form.UserId, &a.inboundService); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *InboundGroupController) clients(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	clients, err := a.groupService.GroupClients(actorOf(c), id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, clients, nil)
}

type groupClientsActionForm struct {
	Emails []string `json:"emails" form:"emails"`
	Action string   `json:"action" form:"action"`
}

func (a *InboundGroupController) clientsAction(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	var form groupClientsActionForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if len(form.Emails) == 0 && c.ContentType() != "application/json" {
		form.Emails = c.PostFormArray("emails")
	}
	n, err := a.groupService.GroupClientsAction(actorOf(c), id, form.Emails, form.Action, &a.inboundService)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, map[string]any{"affected": n}, nil)
}

// usageRange parses the analytics range query: start/end unix seconds
// with Rebecca-like defaults (last 24 h for hour granularity, last 30
// days for day).
func usageRange(c *gin.Context) (start, end int64, granularity string) {
	granularity = c.DefaultQuery("granularity", "hour")
	if granularity != "day" {
		granularity = "hour"
	}
	now := time.Now().Unix()
	end = now
	if v, err := strconv.ParseInt(c.Query("end"), 10, 64); err == nil && v > 0 {
		end = v
	}
	span := int64(24 * 3600)
	if granularity == "day" {
		span = 30 * 86400
	}
	start = end - span
	if v, err := strconv.ParseInt(c.Query("start"), 10, 64); err == nil && v > 0 {
		start = v
	}
	if start >= end {
		start = end - span
	}
	return start, end, granularity
}

func (a *InboundGroupController) usageTimeseries(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	start, end, granularity := usageRange(c)
	points, err := a.groupService.GroupUsageTimeseries(actorOf(c), id, start, end, granularity)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, map[string]any{
		"serviceId": id, "start": start, "end": end,
		"granularity": granularity, "points": points,
	}, nil)
}

func (a *InboundGroupController) usageAdmins(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	start, end, _ := usageRange(c)
	admins, err := a.groupService.GroupUsageAdmins(actorOf(c), id, start, end)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, map[string]any{
		"serviceId": id, "start": start, "end": end, "admins": admins,
	}, nil)
}

func (a *InboundGroupController) usageAdminTimeseries(c *gin.Context) {
	id, ok := inboundGroupIdParam(c)
	if !ok {
		return
	}
	userId, err := strconv.Atoi(c.Query("userId"))
	if err != nil || userId <= 0 {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrGroupNotAssigned)
		return
	}
	start, end, granularity := usageRange(c)
	points, err := a.groupService.GroupUsageAdminTimeseries(actorOf(c), id, userId, start, end, granularity)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, map[string]any{
		"serviceId": id, "userId": userId, "start": start, "end": end,
		"granularity": granularity, "points": points,
	}, nil)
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
