package controller

// §7a admins + permission profiles API (super-admin only; the service
// enforces it and the RBAC gate 404s the whole prefix for everyone else).

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type AdminController struct {
	adminService service.AdminService
}

func NewAdminController(g *gin.RouterGroup) *AdminController {
	a := &AdminController{}
	g.GET("/list", a.list)
	g.POST("/add", a.add)
	g.POST("/update/:id", a.update)
	g.POST("/del/:id", a.del)
	g.POST("/bulk/enable", a.bulkEnable)
	g.POST("/bulk/disable", a.bulkDisable)
	g.POST("/bulk/delete", a.bulkDelete)
	g.GET("/profiles/list", a.listProfiles)
	g.POST("/profiles/add", a.addProfile)
	g.POST("/profiles/update/:id", a.updateProfile)
	g.POST("/profiles/del/:id", a.delProfile)
	g.GET("/permissions", a.permissions)
	return a
}

// profileJSON renders a profile with its mask as slugs (the wire format).
func profileJSON(p model.PermissionProfile) gin.H {
	return gin.H{
		"id": p.Id, "name": p.Name, "clientScope": p.ClientScope,
		"permissions": p.Permissions.Slugs(),
	}
}

func userJSON(u model.User) gin.H {
	h := gin.H{
		"id": u.Id, "username": u.Username, "nickname": u.Nickname,
		"isSuperAdmin": u.IsSuperAdmin, "isReseller": u.IsReseller,
		"enable": u.Enable, "profileId": u.ProfileId,
		"permissions": u.EffectivePermissions().Slugs(),
		"clientScope": u.ClientScope(),
		// Wave-1 lifecycle fields + standing (the admins table's new
		// usage / user-count / expiry columns read these).
		"expireAt": u.ExpireAt, "usersLimit": u.UsersLimit,
		"dataLimitBytes": u.DataLimitBytes, "trafficLimitMode": u.TrafficLimitMode,
		"disabledReason": u.DisabledReason, "autoDisabled": u.AutoDisabled,
	}
	if !u.IsSuperAdmin {
		svc := &service.AdminService{}
		if count, used, created, err := svc.AdminUsage(u.Id); err == nil {
			h["userCount"] = count
			h["usedBytes"] = used
			h["createdBytes"] = created
		}
	}
	return h
}

type adminBulkBody struct {
	Ids []int `json:"ids" form:"ids"`
}

func (a *AdminController) bulkEnable(c *gin.Context)  { a.bulkSetEnable(c, true) }
func (a *AdminController) bulkDisable(c *gin.Context) { a.bulkSetEnable(c, false) }

func (a *AdminController) bulkSetEnable(c *gin.Context, enable bool) {
	var body adminBulkBody
	if err := c.ShouldBind(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	n, err := a.adminService.BulkSetAdminEnable(actorOf(c), body.Ids, enable)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"changed": n}, nil)
}

func (a *AdminController) bulkDelete(c *gin.Context) {
	var body adminBulkBody
	if err := c.ShouldBind(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	n, err := a.adminService.BulkDeleteAdmins(actorOf(c), body.Ids)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"changed": n}, nil)
}

func (a *AdminController) permissions(c *gin.Context) {
	slugs := make([]string, 0, len(model.AllPermissions))
	for _, d := range model.AllPermissions {
		slugs = append(slugs, d.Slug)
	}
	jsonObj(c, slugs, nil)
}

func (a *AdminController) list(c *gin.Context) {
	users, err := a.adminService.ListAdmins(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	out := make([]gin.H, 0, len(users))
	for _, u := range users {
		out = append(out, userJSON(u))
	}
	jsonObj(c, out, nil)
}

func (a *AdminController) add(c *gin.Context) {
	var in service.AdminInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	u, err := a.adminService.CreateAdmin(actorOf(c), in)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, userJSON(*u), nil)
}

func (a *AdminController) update(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var in service.AdminInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.adminService.UpdateAdmin(actorOf(c), id, in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifyUserSuccess"), nil)
}

func (a *AdminController) del(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.adminService.DeleteAdmin(actorOf(c), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteUserSuccess"), nil)
}

func (a *AdminController) listProfiles(c *gin.Context) {
	rows, err := a.adminService.ListProfiles(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, p := range rows {
		out = append(out, profileJSON(p))
	}
	jsonObj(c, out, nil)
}

func (a *AdminController) addProfile(c *gin.Context) {
	var in service.ProfileInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	p, err := a.adminService.CreateProfile(actorOf(c), in)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, profileJSON(*p), nil)
}

func (a *AdminController) updateProfile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var in service.ProfileInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.adminService.UpdateProfile(actorOf(c), id, in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *AdminController) delProfile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.adminService.DeleteProfile(actorOf(c), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}
