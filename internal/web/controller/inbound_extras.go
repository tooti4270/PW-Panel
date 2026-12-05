package controller

import (
	"strconv"

	"github.com/tooti4270/pw-panel/v3/internal/web/service"

	"github.com/gin-gonic/gin"
)

// §10 inbound extras: presets shelf + the "Exit via" outbound binding.
// Routes are registered from InboundController.initRouter via
// registerInboundExtras (kept in this file so the extras stay one
// reviewable unit).

func registerInboundExtras(g *gin.RouterGroup, a *InboundController) {
	g.GET("/presets", a.listPresets)
	g.POST("/presets/save", a.savePreset)
	g.POST("/presets/del", a.deletePreset)
	g.GET("/outboundTags", a.listOutboundTags)
	g.GET("/:id/binding", a.getBinding)
	g.POST("/:id/binding", a.setBinding)
}

func (a *InboundController) listPresets(c *gin.Context) {
	svc := service.InboundPresetService{}
	presets, err := svc.ListPresets()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	jsonObj(c, presets, nil)
}

type presetBody struct {
	Name string `json:"name" form:"name"`
	Data string `json:"data" form:"data"`
}

func (a *InboundController) savePreset(c *gin.Context) {
	var body presetBody
	if err := c.ShouldBind(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	svc := service.InboundPresetService{}
	if err := svc.SavePreset(body.Name, body.Data); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	jsonMsg(c, "saved", nil)
}

func (a *InboundController) deletePreset(c *gin.Context) {
	var body presetBody
	if err := c.ShouldBind(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	svc := service.InboundPresetService{}
	if err := svc.DeletePreset(body.Name); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	jsonMsg(c, "deleted", nil)
}

func (a *InboundController) listOutboundTags(c *gin.Context) {
	svc := service.InboundBindingService{}
	tags, err := svc.OutboundTags()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	jsonObj(c, tags, nil)
}

func (a *InboundController) getBinding(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	inbound, err := a.inboundService.GetInbound(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	svc := service.InboundBindingService{}
	binding, err := svc.BindingFor(inbound.Tag)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	jsonObj(c, gin.H{"outboundTag": binding}, nil)
}

type bindingBody struct {
	OutboundTag string `json:"outboundTag" form:"outboundTag"`
}

func (a *InboundController) setBinding(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	var body bindingBody
	if err := c.ShouldBind(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	inbound, err := a.inboundService.GetInbound(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	svc := service.InboundBindingService{}
	if err := svc.SetBinding(inbound.Tag, body.OutboundTag); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWrong"), err)
		return
	}
	a.xrayService.SetToNeedRestart()
	jsonMsg(c, "saved", nil)
}
