package controller

import (
	"net"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/web/session"

	"github.com/gin-gonic/gin"
)

// OpenVPN inbound form support (2026-12-07): the capabilities probe
// the form's warnings are based on, and the «تست اتصال» action. Both
// are super-admin diagnostics — the test spends a real connection
// from the panel host and authenticates as one of the inbound's own
// clients, so they do not ride the reseller grant surface.

// getOpenVPNCapabilities answers GET /panel/api/inbounds/openvpnCapabilities.
func (a *InboundController) getOpenVPNCapabilities(c *gin.Context) {
	if user := session.GetLoginUser(c); user == nil || !user.IsSuperAdmin {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), service.ErrInboundNotGranted)
		return
	}
	jsonObj(c, service.GetOpenVPNCapabilities(), nil)
}

type openvpnTestRequest struct {
	Address string `json:"address"`
	Email   string `json:"email"`
}

// resolveOpenVPNTestAddress picks the endpoint the test client dials:
// an explicit address wins, then the node's address, then a routable
// listen address, then the host the admin is browsing the panel on
// (a panel-local daemon lives behind that same public address).
func resolveOpenVPNTestAddress(c *gin.Context, inbound *model.Inbound, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	if inbound.NodeID != nil {
		if db := database.GetDB(); db != nil {
			var node model.Node
			if err := db.First(&node, *inbound.NodeID).Error; err == nil && node.Address != "" {
				return node.Address
			}
		}
	}
	if listen := strings.TrimSpace(inbound.Listen); listen != "" && listen != "0.0.0.0" && listen != "::" {
		if ip := net.ParseIP(listen); ip == nil || (!ip.IsLoopback() && !ip.IsUnspecified()) {
			return listen
		}
	}
	host := c.Request.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// testOpenVPNConnection answers POST /panel/api/inbounds/:id/openvpn/test.
func (a *InboundController) testOpenVPNConnection(c *gin.Context) {
	if user := session.GetLoginUser(c); user == nil || !user.IsSuperAdmin {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), service.ErrInboundNotGranted)
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "get"), err)
		return
	}
	inbound, err := a.inboundService.GetInbound(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), err)
		return
	}
	if inbound.Protocol != model.OpenVPN {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), service.ErrInboundNotGranted)
		return
	}
	var req openvpnTestRequest
	_ = c.ShouldBindJSON(&req)
	email, password := strings.TrimSpace(req.Email), ""
	if email != "" {
		var clientSvc service.ClientService
		record, rerr := clientSvc.GetRecordByEmail(nil, email)
		if rerr != nil || record == nil {
			jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), service.ErrInboundNotGranted)
			return
		}
		password = record.Password
	} else {
		email, password, err = service.PickOpenVPNTestClient(id)
		if err != nil {
			jsonObj(c, &service.OpenVPNTestResult{
				OK: false, Stage: "config", PushedDNS: []string{},
				Message: err.Error(),
			}, nil)
			return
		}
	}
	address := resolveOpenVPNTestAddress(c, inbound, req.Address)
	result, terr := service.TestOpenVPNConnection(inbound, address, email, password)
	if terr != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), terr)
		return
	}
	jsonObj(c, result, nil)
}
