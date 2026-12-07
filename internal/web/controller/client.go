package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/entity"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/web/websocket"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func notifyClientsChanged() {
	websocket.BroadcastInvalidate(websocket.MessageTypeClients)
}

func parseInboundIdsQuery(raw string) []int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	ids := make([]int, 0, len(parts))
	for _, p := range parts {
		if id, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

type ClientController struct {
	clientService  service.ClientService
	inboundService service.InboundService
	xrayService    service.XrayService
	settingService service.SettingService
	happGenerator  service.HappLinkGenerator
}

func NewClientController(g *gin.RouterGroup) *ClientController {
	a := &ClientController{}
	a.happGenerator = service.NewHappService(&a.clientService, &a.settingService)
	a.initRouter(g)
	return a
}

func (a *ClientController) initRouter(g *gin.RouterGroup) {
	g.GET("/list", a.list)
	g.GET("/list/paged", a.listPaged)
	g.GET("/attachCandidates", a.attachCandidates)
	g.GET("/get", a.get)
	g.GET("/get/:email", a.get)
	g.GET("/get/subId/:subId", a.getBySubId)
	g.GET("/get/tgId/:tgId", a.getByTgId)
	g.GET("/traffic/:email", a.getTrafficByEmail)
	g.GET("/usageHistory/:email", a.getUsageHistory)
	g.GET("/subLinks/:subId", a.getSubLinks)
	g.GET("/links/:email", a.getClientLinks)
	g.POST("/happLink/:id", a.generateHappLink)

	g.POST("/add", a.create)
	g.POST("/renewalPreview", a.renewalPreview)
	g.POST("/update", a.update)
	g.POST("/update/:email", a.update)
	g.POST("/del", a.delete)
	g.POST("/del/:email", a.delete)
	g.POST("/:email/attach", a.attach)
	g.POST("/:email/detach", a.detach)
	g.POST("/:email/groups", a.setGroups)
	g.POST("/:email/externalLinks", a.setExternalLinks)
	g.GET("/wireguardDevices", a.wireguardDevices)
	g.POST("/wireguardDevices", a.addWireguardDevice)
	g.PUT("/wireguardDevices/limit", a.setWireguardDeviceLimit)
	g.PATCH("/wireguardDevices/:deviceId", a.updateWireguardDevice)
	g.DELETE("/wireguardDevices/:deviceId", a.deleteWireguardDevice)
	g.GET("/export", a.export)
	g.POST("/import", a.importClients)
	g.POST("/delOrphans", a.delOrphans)
	g.POST("/resetAllTraffics", a.resetAllTraffics)
	g.POST("/delDepleted", a.delDepleted)
	g.POST("/bulkAdjust", a.bulkAdjust)
	g.POST("/bulkEnable", a.bulkEnable)
	g.POST("/bulkDisable", a.bulkDisable)
	g.POST("/bulkDel", a.bulkDelete)
	g.POST("/bulkCreate", a.bulkCreate)
	g.POST("/bulkAttach", a.bulkAttach)
	g.GET("/bulkAttach/:id", a.attachStatus)
	g.POST("/bulkDetach", a.bulkDetach)
	g.POST("/bulkResetTraffic", a.bulkResetTraffic)
	g.POST("/resetTraffic/:email", a.resetTrafficByEmail)
	g.POST("/revokeSub/:email", a.revokeSubscription)
	g.POST("/updateTraffic/:email", a.updateTrafficByEmail)
	g.POST("/ips/:email", a.getIps)
	g.POST("/clearIps/:email", a.clearIps)
	g.POST("/hwids/:email", a.getHwids)
	g.DELETE("/hwids/:email", a.clearHwids)
	g.DELETE("/hwids/:email/:id", a.deleteHwid)
	g.POST("/hwids/:email/:id/block", a.setHwidBlocked)
	g.POST("/onlines", a.onlines)
	g.POST("/onlinesByGuid", a.onlinesByGuid)
	g.POST("/clientIpsByGuid", a.clientIpsByGuid)
	g.POST("/activeInbounds", a.activeInbounds)
	g.POST("/lastOnline", a.lastOnline)
}

func (a *ClientController) list(c *gin.Context) {
	rows, err := a.clientService.List()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	// §7a: resellers see only their own clients; admins do not see reseller
	// customers unless the showResellerClients opt-in is set.
	if actor := actorOf(c); actor != nil && actor.IsReseller {
		owned, _ := resellerSvc.OwnedEmails(actor.Id)
		filtered := rows[:0]
		for _, r := range rows {
			if owned[strings.ToLower(r.Email)] {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	} else if actor != nil {
		if c.Query("showResellerClients") != "1" {
			owned, _ := resellerSvc.AllOwnedEmails()
			filtered := rows[:0]
			for _, r := range rows {
				if !owned[strings.ToLower(r.Email)] {
					filtered = append(filtered, r)
				}
			}
			rows = filtered
		}
	}
	jsonObj(c, rows, nil)
}

func (a *ClientController) renewalPreview(c *gin.Context) {
	var request service.ClientRenewalPreviewRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		jsonObj(c, nil, err)
		return
	}
	preview, err := a.clientService.PreviewRenewal(request, &a.settingService)
	jsonObj(c, preview, err)
}

func (a *ClientController) listPaged(c *gin.Context) {
	var params service.ClientPageParams
	if err := c.ShouldBindQuery(&params); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	// §7a scoping (service applies it inside the paging query).
	if actor := actorOf(c); actor != nil {
		if actor.IsReseller {
			params.OwnerScopeUserId = actor.Id
		} else if !actor.IsSuperAdmin && actor.ClientScope() == model.ClientScopeOwn {
			params.ScopeEmails = ownScopeVisibleEmails(actor)
		} else if c.Query("showResellerClients") != "1" {
			params.HideResellerOwned = true
		}
	}
	resp, err := a.clientService.ListPaged(&a.inboundService, &a.settingService, params)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	jsonObj(c, resp, nil)
}

func (a *ClientController) attachCandidates(c *gin.Context) {
	var params service.AttachCandidateParams
	if err := c.ShouldBindQuery(&params); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	result, err := a.clientService.ListAttachCandidates(c.Request.Context(), params)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	jsonObj(c, result, nil)
}

func (a *ClientController) buildClientPayload(rec *model.ClientRecord) (gin.H, error) {
	inboundIds, err := a.clientService.GetInboundIdsForRecord(rec.Id)
	if err != nil {
		return nil, err
	}
	externalLinks, err := a.clientService.GetExternalLinksForRecord(rec.Id)
	if err != nil {
		return nil, err
	}
	flow, err := a.clientService.EffectiveFlow(nil, rec.Id)
	if err != nil {
		return nil, err
	}
	rec.Flow = flow
	var usedTraffic int64
	var emergencyQuota, emergencyUsed int64
	if t, tErr := a.inboundService.GetClientTrafficByEmail(rec.Email); tErr == nil && t != nil {
		usedTraffic = t.Up + t.Down
		emergencyQuota = t.EmergencyQuotaBytes
		emergencyUsed = t.EmergencyUsedBytes
	}
	tunnelAllowedIPs, err := a.clientService.TunnelAllowedIPsByInbound(&a.inboundService, rec.Email, inboundIds)
	if err != nil {
		return nil, err
	}
	groupIds, err := a.clientService.GetGroupIdsForRecord(rec.Id)
	if err != nil {
		return nil, err
	}
	return gin.H{
		"client":              rec,
		"inboundIds":          inboundIds,
		"groupIds":            groupIds,
		"externalLinks":       externalLinks,
		"usedTraffic":         usedTraffic,
		"tunnelAllowedIPs":    tunnelAllowedIPs,
		"emergencyQuotaBytes": emergencyQuota,
		"emergencyUsedBytes":  emergencyUsed,
	}, nil
}

// Query aliases keep legacy dot-segment names addressable without changing path clients.
func clientEmailParam(c *gin.Context) (string, bool) {
	email := c.Param("email")
	if email == "" {
		email = c.Query("email")
	}
	if email == "" {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), errors.New("client email is required"))
		return "", false
	}
	return email, true
}

func (a *ClientController) get(c *gin.Context) {
	email, ok := clientEmailParam(c)
	if !ok {
		return
	}
	if !guardOwned(c, email) {
		return
	}
	rec, err := a.clientService.GetRecordByEmail(nil, email)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	payload, err := a.buildClientPayload(rec)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	jsonObj(c, payload, nil)
}

func (a *ClientController) getBySubId(c *gin.Context) {
	records, err := a.clientService.GetRecordsBySubID(c.Param("subId"))
	if err == nil && len(records) == 0 {
		err = gorm.ErrRecordNotFound
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	results := make([]gin.H, 0, len(records))
	for _, rec := range records {
		payload, err := a.buildClientPayload(rec)
		if err != nil {
			jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
			return
		}
		results = append(results, payload)
	}
	jsonObj(c, results, nil)
}

func (a *ClientController) getByTgId(c *gin.Context) {
	tgIdStr := c.Param("tgId")
	tgId, err := strconv.ParseInt(tgIdStr, 10, 64)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	records, err := a.clientService.GetRecordsByTgID(tgId)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	results := make([]gin.H, 0, len(records))
	for _, rec := range records {
		payload, err := a.buildClientPayload(rec)
		if err != nil {
			jsonMsg(c, I18nWeb(c, "get"), err)
			return
		}
		results = append(results, payload)
	}
	jsonObj(c, results, nil)
}

func (a *ClientController) create(c *gin.Context) {
	var payload service.ClientCreatePayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	// Group model: a create naming groups is expanded to their inbound
	// union BEFORE pricing, so the charge seam and grant checks below see
	// ordinary inbound ids exactly as an inbound-named create presents.
	if len(payload.GroupIds) > 0 {
		groupSvc := &service.GroupService{}
		expanded, gerr := groupSvc.ExpandGroupsForUser(actorOf(c), payload.GroupIds)
		if gerr != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), gerr)
			return
		}
		payload.InboundIds = expanded
	}
	// §7a charge seam: price once on the home inbound before any write; a
	// refusal here leaves NO charge and NO client.
	ticket, terr := resellerSvc.PrepareClientCreateForT(actorOf(c), payload.Client.Email, payload.InboundIds, &payload.Client)
	payload.PreferredGroupId = ticket.GroupId
	if terr != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), terr)
		return
	}
	if ticket.Active && ticket.Quote.ForceExpiry {
		payload.Client.ExpiryTime = ticket.Quote.ExpiryTime
	}
	needRestart, err := a.clientService.Create(&a.inboundService, &payload)
	if err != nil {
		_ = resellerSvc.Rollback(ticket)
	}
	// Flagged before the error check: a partly-applied create leaves clients
	// committed on the inbounds that succeeded, and those still need the restart.
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	// A partly-applied call committed real clients; a rejected one touched
	// nothing, and broadcasting those would refetch every panel for nothing.
	if needRestart || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientAddSuccess"), pendingNodeObj(a.inboundService.AnyNodePending(payload.InboundIds)), nil)
}

func (a *ClientController) update(c *gin.Context) {
	email, ok := clientEmailParam(c)
	if !ok {
		return
	}
	body, err := c.GetRawData()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if !guardOwned(c, email) {
		return
	}
	inboundFilter := parseInboundIdsQuery(c.Query("inboundIds"))
	// §7a charge seam: price the resulting client before the write.
	var ticket service.ChargeTicket
	if actor := actorOf(c); actor != nil && actor.IsReseller {
		old, oerr := a.clientService.GetRecordByEmail(nil, email)
		if oerr != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), oerr)
			return
		}
		var terr error
		ticket, terr = resellerSvc.PrepareClientUpdate(actor, email, *old, parseUpdateClient(body, old))
		if terr != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), terr)
			return
		}
	}
	needRestart, err := a.clientService.UpdateByEmailJSON(&a.inboundService, email, body, inboundFilter...)
	if err != nil {
		_ = resellerSvc.Rollback(ticket)
	}
	// Flagged before the error check: a partly-applied edit leaves the change
	// committed on the inbounds that succeeded, and those still need the restart.
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	// A partly-applied call committed real changes; a rejected one touched
	// nothing, and broadcasting those would refetch every panel for nothing.
	if needRestart || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientUpdateSuccess"), pendingNodeObj(a.clientService.HasPendingNode(&a.inboundService, email)), nil)
}

func (a *ClientController) delete(c *gin.Context) {
	email, ok := clientEmailParam(c)
	if !ok {
		return
	}
	if !guardOwned(c, email) {
		return
	}
	keepTraffic := c.Query("keepTraffic") == "1"
	// §7a: snapshot usage BEFORE the delete (the traffic row is the only
	// proof of consumption) and settle the refund after it lands.
	usageSnap, _ := resellerSvc.UsageSnapshot([]string{email})
	ownerId, _ := resellerSvc.ClientOwner(email)
	needRestart, err := a.clientService.DeleteByEmail(&a.inboundService, email, keepTraffic)
	if err == nil && ownerId > 0 {
		_ = resellerSvc.RefundDeleted(0, email, usageSnap[strings.ToLower(email)])
	}
	// Flagged before the error check: a partly-applied delete already removed
	// the client from the inbounds that succeeded, and those need the restart.
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	// A partly-applied call committed real removals; a rejected one touched
	// nothing, and broadcasting those would refetch every panel for nothing.
	if needRestart || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientDeleteSuccess"), nil)
}

type attachDetachBody struct {
	InboundIds []int `json:"inboundIds"`
	// GroupIds switches the call to the group model: attach adds the
	// groups to the client's memberships, detach removes them, and the
	// client's inbounds follow the groups' union.
	GroupIds []int `json:"groupIds"`
}

type externalLinksBody struct {
	ExternalLinks []service.ExternalLinkInput `json:"externalLinks"`
}

func (a *ClientController) attach(c *gin.Context) {
	email := c.Param("email")
	if !guardOwned(c, email) {
		return
	}
	var body attachDetachBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var needRestart bool
	var err error
	if len(body.GroupIds) > 0 {
		groupSvc := &service.GroupService{}
		if verr := groupSvc.ValidateGroupsForUser(actorOf(c), body.GroupIds); verr != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), verr)
			return
		}
		needRestart, err = a.clientService.AddClientGroupsByEmail(&a.inboundService, email, body.GroupIds)
		if err == nil {
			body.InboundIds, _ = a.clientService.ExpandGroupIds(body.GroupIds)
		}
	} else {
		needRestart, err = a.clientService.AttachByEmail(&a.inboundService, email, body.InboundIds)
	}
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	// A partly-applied call committed real clients; a rejected one touched
	// nothing, and broadcasting those would refetch every panel for nothing.
	if needRestart || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientAddSuccess"), pendingNodeObj(a.inboundService.AnyNodePending(body.InboundIds)), nil)
}

type setGroupsBody struct {
	GroupIds []int `json:"groupIds"`
}

// setGroups replaces the client's group assignment wholesale — the group
// model's answer to the edit form's picker: the client's inbounds are
// reconciled to the new groups' union.
func (a *ClientController) setGroups(c *gin.Context) {
	email := c.Param("email")
	if !guardOwned(c, email) {
		return
	}
	var body setGroupsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	groupSvc := &service.GroupService{}
	if verr := groupSvc.ValidateGroupsForUser(actorOf(c), body.GroupIds); verr != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), verr)
		return
	}
	needRestart, err := a.clientService.SetClientGroupsByEmail(&a.inboundService, email, body.GroupIds)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	if needRestart || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	expanded, _ := a.clientService.ExpandGroupIds(body.GroupIds)
	jsonMsgObj(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientUpdateSuccess"), pendingNodeObj(a.inboundService.AnyNodePending(expanded)), nil)
}

func (a *ClientController) setExternalLinks(c *gin.Context) {
	email := c.Param("email")
	var body externalLinksBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.clientService.SetExternalLinksByEmail(email, body.ExternalLinks); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientUpdateSuccess"), nil)
	notifyClientsChanged()
}

func (a *ClientController) resetAllTraffics(c *gin.Context) {
	needRestart, err := a.clientService.ResetAllTraffics()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.resetAllClientTrafficSuccess"), nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

type bulkAdjustRequest struct {
	Emails        []string                    `json:"emails"`
	AddDays       int                         `json:"addDays"`
	AddBytes      int64                       `json:"addBytes"`
	Flow          string                      `json:"flow"`
	LimitHwid     *int                        `json:"limitHwid"`
	AdTag         string                      `json:"adTag"`
	ExternalLinks []service.ExternalLinkInput `json:"externalLinks"`
}

func (a *ClientController) bulkAdjust(c *gin.Context) {
	var req bulkAdjustRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var result service.BulkAdjustResult
	var needRestart bool
	var err error
	if req.ExternalLinks != nil {
		if req.AddDays != 0 || req.AddBytes != 0 || req.Flow != "" || req.LimitHwid != nil || req.AdTag != "" {
			jsonMsg(c, "append external links separately from other adjustments", errors.New("externalLinks cannot be combined with other adjustments"))
			return
		}
		result, err = a.clientService.BulkAppendExternalLinks(req.Emails, req.ExternalLinks)
	} else {
		var bulkTicket service.ChargeTicket
		req.Emails, bulkTicket, err = resellerSvc.PrepareBulk(actorOf(c), req.Emails, req.AddBytes)
		if err != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
			return
		}
		result, needRestart, err = a.clientService.BulkAdjust(&a.inboundService, req.Emails, req.AddDays, req.AddBytes, req.Flow, req.LimitHwid, req.AdTag)
		if err != nil {
			_ = resellerSvc.RollbackBulk(bulkTicket)
		}
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

type bulkDeleteRequest struct {
	Emails      []string `json:"emails"`
	KeepTraffic bool     `json:"keepTraffic"`
}

type bulkAttachRequest struct {
	Emails     []string                 `json:"emails"`
	InboundIds []int                    `json:"inboundIds"`
	GroupIds   []int                    `json:"groupIds"`
	Selection  *service.AttachSelection `json:"selection,omitempty"`
}

func (a *ClientController) bulkAttach(c *gin.Context) {
	var req bulkAttachRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if req.Selection != nil {
		if len(req.Emails) > 0 {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), fmt.Errorf("use either emails or an attachment selection"))
			return
		}
		a.beginBulkAttach(c, req.InboundIds, *req.Selection)
		return
	}
	req.Emails = scopeEmails(c, req.Emails)
	// Group model: groupIds add those groups to every listed client.
	if len(req.GroupIds) > 0 {
		groupSvc := &service.GroupService{}
		if verr := groupSvc.ValidateGroupsForUser(actorOf(c), req.GroupIds); verr != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), verr)
			return
		}
		result, needRestart, err := a.clientService.BulkAddClientGroups(&a.inboundService, req.Emails, req.GroupIds)
		if err != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
			return
		}
		jsonObj(c, result, nil)
		if needRestart {
			a.xrayService.SetToNeedRestart()
		}
		notifyClientsChanged()
		return
	}
	result, needRestart, err := a.clientService.BulkAttach(&a.inboundService, req.Emails, req.InboundIds)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

type bulkDetachRequest struct {
	Emails     []string `json:"emails"`
	InboundIds []int    `json:"inboundIds"`
	GroupIds   []int    `json:"groupIds"`
}

func (a *ClientController) bulkDetach(c *gin.Context) {
	var req bulkDetachRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	req.Emails = scopeEmails(c, req.Emails)
	// Group model: groupIds remove those groups from every listed client.
	if len(req.GroupIds) > 0 {
		result, needRestart, err := a.clientService.BulkRemoveClientGroups(&a.inboundService, req.Emails, req.GroupIds)
		if err != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
			return
		}
		jsonObj(c, result, nil)
		if needRestart {
			a.xrayService.SetToNeedRestart()
		}
		notifyClientsChanged()
		return
	}
	result, needRestart, err := a.clientService.BulkDetach(&a.inboundService, req.Emails, req.InboundIds)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

func (a *ClientController) bulkDelete(c *gin.Context) {
	var req bulkDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	req.Emails = scopeEmails(c, req.Emails)
	usageSnap, _ := resellerSvc.UsageSnapshot(req.Emails)
	result, needRestart, err := a.clientService.BulkDelete(&a.inboundService, req.Emails, req.KeepTraffic)
	if err == nil {
		for _, e := range req.Emails {
			if ownerId, _ := resellerSvc.ClientOwner(e); ownerId > 0 {
				_ = resellerSvc.RefundDeleted(0, e, usageSnap[strings.ToLower(e)])
			}
		}
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

type bulkEnableRequest struct {
	Emails []string `json:"emails"`
}

func (a *ClientController) bulkEnable(c *gin.Context) {
	a.bulkSetEnable(c, true)
}

func (a *ClientController) bulkDisable(c *gin.Context) {
	a.bulkSetEnable(c, false)
}

func (a *ClientController) bulkSetEnable(c *gin.Context, enable bool) {
	var req bulkEnableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	req.Emails = scopeEmails(c, req.Emails)
	result, needRestart, err := a.clientService.BulkSetEnable(&a.inboundService, req.Emails, enable)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

func (a *ClientController) bulkCreate(c *gin.Context) {
	var payloads []service.ClientCreatePayload
	if err := c.ShouldBindJSON(&payloads); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	// §7a: price every payload first; any refusal aborts the whole batch
	// before a single client or charge exists.
	var tickets []service.ChargeTicket
	for i := range payloads {
		// Group model: expand group-named payloads before pricing, as in
		// the single-create handler.
		if len(payloads[i].GroupIds) > 0 {
			groupSvc := &service.GroupService{}
			expanded, gerr := groupSvc.ExpandGroupsForUser(actorOf(c), payloads[i].GroupIds)
			if gerr != nil {
				for _, pt := range tickets {
					_ = resellerSvc.Rollback(pt)
				}
				jsonMsg(c, I18nWeb(c, "somethingWentWrong"), gerr)
				return
			}
			payloads[i].InboundIds = expanded
		}
		t, terr := resellerSvc.PrepareClientCreateFor(actorOf(c), payloads[i].Client.Email, payloads[i].InboundIds, payloads[i].Client)
		if terr != nil {
			for _, pt := range tickets {
				_ = resellerSvc.Rollback(pt)
			}
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), terr)
			return
		}
		if t.Active && t.Quote.ForceExpiry {
			payloads[i].Client.ExpiryTime = t.Quote.ExpiryTime
		}
		payloads[i].PreferredGroupId = t.GroupId
		tickets = append(tickets, t)
	}
	result, needRestart, err := a.clientService.BulkCreate(&a.inboundService, payloads)
	if err != nil {
		for _, t := range tickets {
			_ = resellerSvc.Rollback(t)
		}
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

func (a *ClientController) delDepleted(c *gin.Context) {
	deleted, needRestart, err := a.clientService.DelDepleted(&a.inboundService)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"deleted": deleted}, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

// export returns every client as a {client, inboundIds} list in the standard
// envelope. The frontend renders it in a read-only CodeMirror viewer (Copy /
// Download), so this hands back data rather than streaming a file attachment.
func (a *ClientController) export(c *gin.Context) {
	items, err := a.clientService.ExportAll()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, items, nil)
}

type importClientsRequest struct {
	Data string `json:"data"`
}

// importClients accepts the pasted export text as a JSON body { "data": "..." },
// mirroring the inbound import flow. The data string is itself a JSON-encoded
// []ClientCreatePayload, so it is unmarshalled in a second step.
func (a *ClientController) importClients(c *gin.Context) {
	var req importClientsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var items []service.ClientCreatePayload
	if err := json.Unmarshal([]byte(req.Data), &items); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	result, needRestart, err := a.clientService.ImportClients(&a.inboundService, items)
	// Flagged before the error check: a failed traffic restore still leaves the
	// clients created before it committed, and those need the restart and refresh.
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	if needRestart || result.Created > 0 || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
}

func (a *ClientController) delOrphans(c *gin.Context) {
	deleted, err := a.clientService.DeleteOrphans()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"deleted": deleted}, nil)
	notifyClientsChanged()
}

func (a *ClientController) resetTrafficByEmail(c *gin.Context) {
	email := c.Param("email")
	if !guardOwned(c, email) {
		return
	}
	// §7a: a reset is a purchase of the bytes it clears.
	var ticket service.ChargeTicket
	if actor := actorOf(c); actor != nil && actor.IsReseller {
		snap, _ := resellerSvc.UsageSnapshot([]string{email})
		var terr error
		ticket, terr = resellerSvc.PrepareClientReset(actor, email, snap[strings.ToLower(email)])
		if terr != nil {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), terr)
			return
		}
	}
	needRestart, err := a.clientService.ResetTrafficByEmail(&a.inboundService, email)
	if err != nil {
		_ = resellerSvc.Rollback(ticket)
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.resetInboundClientTrafficSuccess"), nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

// revokeSubscription regenerates the client's subscription token (wave-1
// clients, Rebecca parity): every previously shared sub link dies. Not a
// §7a purchase — no charge seam — but ownership is still guarded.
func (a *ClientController) revokeSubscription(c *gin.Context) {
	email := c.Param("email")
	if !guardOwned(c, email) {
		return
	}
	newSubID, needRestart, err := a.clientService.RevokeSubscription(&a.inboundService, email)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"subId": newSubID}, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

type trafficUpdateRequest struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
}

func (a *ClientController) updateTrafficByEmail(c *gin.Context) {
	email := c.Param("email")
	var req trafficUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.inboundService.UpdateClientTrafficByEmail(email, req.Upload, req.Download); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientUpdateSuccess"), nil)
	notifyClientsChanged()
}

func (a *ClientController) getIps(c *gin.Context) {
	email := c.Param("email")
	infos, err := a.inboundService.GetClientIpsWithNodes(email)
	jsonObj(c, infos, err)
}

func (a *ClientController) clientIpsByGuid(c *gin.Context) {
	data, err := a.inboundService.GetClientIpsByGuid()
	jsonObj(c, data, err)
}

func (a *ClientController) clearIps(c *gin.Context) {
	email := c.Param("email")
	if err := a.inboundService.ClearClientIps(email); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.updateSuccess"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.logCleanSuccess"), nil)
}

func (a *ClientController) getHwids(c *gin.Context) {
	infos, err := a.clientService.ListClientHwids(c.Param("email"))
	jsonObj(c, infos, err)
}

func (a *ClientController) clearHwids(c *gin.Context) {
	if err := a.clientService.ClearClientHwids(c.Param("email")); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.updateSuccess"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.logCleanSuccess"), nil)
}

func (a *ClientController) deleteHwid(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	if err := a.clientService.DeleteClientHwid(c.Param("email"), id); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.clients.hwidDeleted"), nil)
}

func (a *ClientController) setHwidBlocked(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), errors.New("invalid device id"))
		return
	}
	var body struct {
		Blocked *bool `json:"blocked" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	err = a.clientService.SetClientHwidBlocked(c.Param("email"), id, *body.Blocked)
	jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.updateSuccess"), err)
}

func (a *ClientController) onlines(c *gin.Context) {
	jsonObj(c, a.inboundService.GetOnlineClients(), nil)
}

func (a *ClientController) onlinesByGuid(c *gin.Context) {
	jsonObj(c, a.inboundService.GetOnlineClientsByGuid(), nil)
}

func (a *ClientController) activeInbounds(c *gin.Context) {
	jsonObj(c, a.inboundService.GetActiveInboundsByGuid(), nil)
}

func (a *ClientController) lastOnline(c *gin.Context) {
	data, err := a.inboundService.GetClientsLastOnline()
	jsonObj(c, data, err)
}

func (a *ClientController) getTrafficByEmail(c *gin.Context) {
	email := c.Param("email")
	traffic, err := a.inboundService.GetClientTrafficByEmail(email)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.trafficGetError"), err)
		return
	}
	jsonObj(c, traffic, nil)
}

func (a *ClientController) getUsageHistory(c *gin.Context) {
	email := c.Param("email")
	history, err := a.clientService.GetUsageHistory(email)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.trafficGetError"), err)
		return
	}
	jsonObj(c, history, nil)
}

func (a *ClientController) getSubLinks(c *gin.Context) {
	links, err := a.inboundService.GetSubLinks(resolveHost(c), c.Param("subId"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	jsonObj(c, links, nil)
}

func (a *ClientController) getClientLinks(c *gin.Context) {
	links, err := a.inboundService.GetAllClientLinks(resolveHost(c), c.Param("email"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	jsonObj(c, links, nil)
}

func (a *ClientController) generateHappLink(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	clientID, err := strconv.Atoi(c.Param("id"))
	if err != nil || clientID < 1 {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrHappLinkUnavailable)
		return
	}
	result, err := a.happGenerator.Generate(c.Request.Context(), clientID, c.Request.Host)
	if err != nil {
		if errors.Is(err, service.ErrHappSourceTooLong) {
			// Keep the code exact so clients can localize it without exposing internal error details.
			c.JSON(http.StatusOK, entity.Msg{Success: false, Msg: "happ_source_too_long", Obj: nil})
			return
		}
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), service.ErrHappLinkUnavailable)
		return
	}
	jsonObj(c, result, nil)
}

func (a *ClientController) detach(c *gin.Context) {
	email := c.Param("email")
	var body attachDetachBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	var needRestart bool
	var err error
	if len(body.GroupIds) > 0 {
		needRestart, err = a.clientService.RemoveClientGroupsByEmail(&a.inboundService, email, body.GroupIds)
		if err == nil {
			body.InboundIds, _ = a.clientService.ExpandGroupIds(body.GroupIds)
		}
	} else {
		needRestart, err = a.clientService.DetachByEmailMany(&a.inboundService, email, body.InboundIds)
	}
	// Flagged before the error check: a partly-applied detach already removed
	// the client from the inbounds that succeeded, and those need the restart.
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	// A partly-applied call committed real removals; a rejected one touched
	// nothing, and broadcasting those would refetch every panel for nothing.
	if needRestart || err == nil {
		notifyClientsChanged()
	}
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.inbounds.toasts.inboundClientDeleteSuccess"), pendingNodeObj(a.inboundService.AnyNodePending(body.InboundIds)), nil)
}

type bulkResetRequest struct {
	Emails []string `json:"emails"`
}

func (a *ClientController) bulkResetTraffic(c *gin.Context) {
	var req bulkResetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	req.Emails = scopeEmails(c, req.Emails)
	affected, err := a.clientService.BulkResetTraffic(&a.inboundService, req.Emails)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"affected": affected}, nil)
	a.xrayService.SetToNeedRestart()
	notifyClientsChanged()
}
