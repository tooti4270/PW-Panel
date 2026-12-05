package controller

// §9 sponsor MANAGEMENT API, mounted at /panel/api/sponsors behind the
// panel API auth (api.go). Ported from the fork's web/controller/sponsor.go
// onto v3's controller shape.
//
// THE GATE LIVES IN THE SERVICE (PanelService.ListSponsors & friends):
// master first, then super admin. This controller only translates the
// refusal: ErrSponsorNotMaster answers HTTP 404 — in distributed mode the
// management surface does not exist, for anyone — while still carrying
// the fork's bilingual message in the body so an operator (or a test) can
// tell WHY. Display routes are NOT here: GET /sponsors and
// /sponsors/logo/:name stay on the IndexController's pre-auth group.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/web/service/panel"
)

type SponsorController struct {
	BaseController

	panelService panel.PanelService
}

func NewSponsorController(g *gin.RouterGroup) *SponsorController {
	a := &SponsorController{}
	g.GET("/list", a.list)
	g.POST("/add", a.add)
	g.POST("/update/:id", a.update)
	g.POST("/del/:id", a.del)
	g.POST("/reorder", a.reorder)
	g.POST("/logo", a.uploadLogo)
	return a
}

// sponsorErr answers a management error: the not-master refusal is a 404
// (the surface does not exist in distributed mode); everything else takes
// the standard envelope.
func sponsorErr(c *gin.Context, err error) {
	if errors.Is(err, panel.ErrSponsorNotMaster) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "msg": err.Error()})
		return
	}
	jsonMsg(c, "sponsors", err)
}

type sponsorForm struct {
	Name      string     `json:"name" form:"name"`
	Logo      string     `json:"logo" form:"logo"`
	Link      string     `json:"link" form:"link"`
	SortOrder int        `json:"sortOrder" form:"sortOrder"`
	Enable    bool       `json:"enable" form:"enable"`
	StartTime string     `json:"startTime" form:"startTime"`
	EndTime   string     `json:"endTime" form:"endTime"`
	From      *time.Time `json:"from" form:"-"`
	Until     *time.Time `json:"until" form:"-"`
}

func (f *sponsorForm) input() panel.SponsorInput {
	return panel.SponsorInput{
		Name: f.Name, Logo: f.Logo, Link: f.Link, SortOrder: f.SortOrder,
		Enable: f.Enable, StartTime: f.StartTime, EndTime: f.EndTime,
		From: f.From, Until: f.Until,
	}
}

func sponsorIdParam(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "sponsors", panel.ErrSponsorNotFound)
		return 0, false
	}
	return id, true
}

func (a *SponsorController) list(c *gin.Context) {
	sponsors, err := a.panelService.ListSponsors(actorOf(c))
	if err != nil {
		sponsorErr(c, err)
		return
	}
	jsonObj(c, sponsors, nil)
}

func (a *SponsorController) add(c *gin.Context) {
	form := &sponsorForm{}
	if err := c.ShouldBind(form); err != nil {
		jsonMsg(c, "sponsors", err)
		return
	}
	sp, err := a.panelService.CreateSponsor(actorOf(c), form.input())
	if err != nil {
		sponsorErr(c, err)
		return
	}
	jsonObj(c, sp, nil)
}

func (a *SponsorController) update(c *gin.Context) {
	id, ok := sponsorIdParam(c)
	if !ok {
		return
	}
	form := &sponsorForm{}
	if err := c.ShouldBind(form); err != nil {
		jsonMsg(c, "sponsors", err)
		return
	}
	if err := a.panelService.UpdateSponsor(actorOf(c), id, form.input()); err != nil {
		sponsorErr(c, err)
		return
	}
	jsonMsg(c, "sponsors", nil)
}

func (a *SponsorController) del(c *gin.Context) {
	id, ok := sponsorIdParam(c)
	if !ok {
		return
	}
	if err := a.panelService.DeleteSponsor(actorOf(c), id); err != nil {
		sponsorErr(c, err)
		return
	}
	jsonMsg(c, "sponsors", nil)
}

type sponsorReorderForm struct {
	Ids []int `json:"ids" form:"ids"`
}

func (a *SponsorController) reorder(c *gin.Context) {
	form := &sponsorReorderForm{}
	if err := c.ShouldBind(form); err != nil {
		jsonMsg(c, "sponsors", err)
		return
	}
	if err := a.panelService.ReorderSponsors(actorOf(c), form.Ids); err != nil {
		sponsorErr(c, err)
		return
	}
	jsonMsg(c, "sponsors", nil)
}

// uploadLogo accepts one logo file (multipart field "file") and answers
// with the logo value to store on the sponsor.
func (a *SponsorController) uploadLogo(c *gin.Context) {
	file, _, err := c.Request.FormFile("file")
	if err != nil {
		jsonMsg(c, "sponsors", err)
		return
	}
	defer file.Close()
	logo, err := a.panelService.SaveSponsorLogo(actorOf(c), file)
	if err != nil {
		sponsorErr(c, err)
		return
	}
	jsonObj(c, logo, nil)
}
