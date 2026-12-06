package controller

// §7a resellers API: admin management (PermManageResellers / super) plus the
// reseller's own wallet surface under /me (the only reseller-prefixed routes
// the RBAC allowlist lets a reseller session reach).

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type ResellerController struct {
	svc            service.ResellerService
	settingService service.SettingService
}

func NewResellerController(g *gin.RouterGroup) *ResellerController {
	a := &ResellerController{}
	g.GET("/list", a.list)
	g.POST("/add", a.add)
	g.POST("/update/:id", a.update)
	g.POST("/del/:id", a.del)
	g.POST("/recharge/:id", a.recharge)
	g.GET("/history/:id", a.history)
	g.GET("/usage/:id", a.usage)
	g.GET("/silos/:id", a.listSilos)
	g.POST("/silos", a.upsertSilo)
	g.POST("/silos/del/:id", a.delSilo)
	g.GET("/pricing", a.getPricing)
	g.POST("/pricing", a.setPricing)
	// §7b sub-resellers (parent reseller session) + templates.
	g.GET("/subs/list", a.subsList)
	g.POST("/subs/add", a.subsAdd)
	g.POST("/subs/adjust/:id", a.subsAdjust)
	g.POST("/subs/del/:id", a.subsDel)
	g.GET("/templates/list", a.templatesList)
	g.POST("/templates/add", a.templatesAdd)
	g.POST("/templates/del/:id", a.templatesDel)
	g.POST("/templates/assign", a.templatesAssign)
	g.GET("/templates/assigned/:id", a.templatesAssigned)
	// Own wallet (reseller session).
	g.GET("/me", a.me)
	g.GET("/me/history", a.meHistory)
	return a
}

func (a *ResellerController) target(c *gin.Context) (int, *model.ResellerProfile, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return 0, nil, false
	}
	p, err := a.svc.ProfileFor(id)
	if err != nil || !service.CanManageReseller(actorOf(c), p) {
		// Foreign and nonexistent resellers answer identically.
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrClientNotOwned)
		return 0, nil, false
	}
	return id, p, true
}

func (a *ResellerController) list(c *gin.Context) {
	views, err := a.svc.ListResellers(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, views, nil)
}

func (a *ResellerController) add(c *gin.Context) {
	var in service.ResellerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	v, err := a.svc.CreateReseller(actorOf(c), in)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, v, nil)
}

func (a *ResellerController) update(c *gin.Context) {
	id, _, ok := a.target(c)
	if !ok {
		return
	}
	var in service.ResellerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.UpdateReseller(actorOf(c), id, in); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *ResellerController) del(c *gin.Context) {
	id, _, ok := a.target(c)
	if !ok {
		return
	}
	if err := a.svc.DeleteReseller(actorOf(c), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}

type rechargeBody struct {
	AddBytes int64 `json:"addBytes"`
}

func (a *ResellerController) recharge(c *gin.Context) {
	id, _, ok := a.target(c)
	if !ok {
		return
	}
	var body rechargeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	actor := actorOf(c)
	if err := a.svc.Recharge(actor.Id, id, body.AddBytes); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	// Recharge may restore a cut-off reseller; run the full funnel so client
	// re-enables go through BulkSetEnable, not just the records.
	var inboundSvc service.InboundService
	_, _ = a.svc.EvaluateCutoffFor(id, &inboundSvc)
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *ResellerController) history(c *gin.Context) {
	id, _, ok := a.target(c)
	if !ok {
		return
	}
	rows, err := a.svc.History(id, 200)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) usage(c *gin.Context) {
	id, _, ok := a.target(c)
	if !ok {
		return
	}
	rows, err := a.svc.UsageReport(id, 30)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) listSilos(c *gin.Context) {
	id, _, ok := a.target(c)
	if !ok {
		return
	}
	rows, err := a.svc.ListSilos(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) upsertSilo(c *gin.Context) {
	var silo model.ResellerSilo
	if err := c.ShouldBindJSON(&silo); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.UpsertSilo(actorOf(c), silo); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *ResellerController) delSilo(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.DeleteSilo(actorOf(c), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}

// Panel money-layer settings (reporting only).
func (a *ResellerController) getPricing(c *gin.Context) {
	price, _ := a.settingService.GetPricePerGB()
	label, _ := a.settingService.GetCurrencyLabel()
	jsonObj(c, gin.H{"pricePerGB": price, "currencyLabel": label}, nil)
}

type pricingBody struct {
	PricePerGB    float64 `json:"pricePerGB"`
	CurrencyLabel string  `json:"currencyLabel"`
}

func (a *ResellerController) setPricing(c *gin.Context) {
	var body pricingBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.settingService.SetPricePerGB(body.PricePerGB); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.settingService.SetCurrencyLabel(body.CurrencyLabel); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *ResellerController) me(c *gin.Context) {
	actor := actorOf(c)
	if actor == nil || !actor.IsReseller {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrClientNotOwned)
		return
	}
	p, err := a.svc.ProfileFor(actor.Id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	n, _ := a.svc.ActiveClientCount(actor.Id)
	jsonObj(c, gin.H{
		"profile": p, "availableBytes": service.AvailableBytes(*p),
		"activeClients": n, "lowBalance": service.LowBalance(*p),
		"user": gin.H{"id": actor.Id, "username": actor.Username, "nickname": actor.Nickname},
	}, nil)
}

func (a *ResellerController) meHistory(c *gin.Context) {
	actor := actorOf(c)
	if actor == nil || !actor.IsReseller {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrClientNotOwned)
		return
	}
	rows, err := a.svc.History(actor.Id, 200)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, rows, nil)
}

// --- §7b sub-resellers ---

func (a *ResellerController) subsList(c *gin.Context) {
	views, err := a.svc.ListSubs(actorOf(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, views, nil)
}

type subAddBody struct {
	Spec       service.SubSpec `json:"spec"`
	GrantBytes int64           `json:"grantBytes"`
}

func (a *ResellerController) subsAdd(c *gin.Context) {
	var body subAddBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	v, err := a.svc.CreateSubReseller(actorOf(c), body.Spec, body.GrantBytes)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, v, nil)
}

func (a *ResellerController) subsAdjust(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var body struct {
		DeltaBytes int64 `json:"deltaBytes"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.AdjustSub(actorOf(c), id, body.DeltaBytes); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *ResellerController) subsDel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.CloseSub(actorOf(c), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}

// --- §7b templates ---

func (a *ResellerController) templatesList(c *gin.Context) {
	rows, err := a.svc.ListTemplates()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, rows, nil)
}

type templateAddBody struct {
	Name         string  `json:"name"`
	TotalBytes   int64   `json:"totalBytes"`
	DurationDays int     `json:"durationDays"`
	Price        float64 `json:"price"`
	InboundIds   []int   `json:"inboundIds"`
	// Phase 4: the plan's emergency volume (bytes), sold with the plan.
	EmergencyBytes int64 `json:"emergencyBytes"`
}

func (a *ResellerController) templatesAdd(c *gin.Context) {
	var body templateAddBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	tpl, err := a.svc.CreateTemplate(actorOf(c), model.AccountTemplate{
		Name: body.Name, TotalGB: body.TotalBytes, DurationDays: body.DurationDays, Price: body.Price,
		EmergencyBytes: body.EmergencyBytes,
	}, body.InboundIds)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, tpl, nil)
}

func (a *ResellerController) templatesDel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.DeleteTemplate(actorOf(c), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.deleteSuccess"), nil)
}

func (a *ResellerController) templatesAssign(c *gin.Context) {
	var body struct {
		ResellerId int  `json:"resellerId"`
		TemplateId int  `json:"templateId"`
		Assign     bool `json:"assign"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.svc.AssignTemplate(actorOf(c), body.ResellerId, body.TemplateId, body.Assign); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySuccess"), nil)
}

func (a *ResellerController) templatesAssigned(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	ids, err := a.svc.AssignedTemplateIds(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, ids, nil)
}
