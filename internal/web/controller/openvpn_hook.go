package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"

	"github.com/gin-gonic/gin"
)

// OpenVPN hook endpoint (Phase 1): the standalone hook scripts the
// panel renders next to each OpenVPN server config (auth / connect /
// disconnect) POST their events here, form-encoded, authenticated by
// the per-inbound hook secret — the same trust shape as the node
// token on /node/v1/*, since the scripts run on node machines too.
// It lives on the pre-auth group (like the public sponsor feed): the
// secret IS the credential, so no session or CSRF applies.
//
// The auth reply is plain text by design — "ALLOW" or
// "DENY <persian reason>" — because the consumer is a POSIX shell
// script, and the reason is what the script forwards into OpenVPN's
// auth_failed_reason_file so the client app displays it.
func (a *IndexController) openvpnHook(c *gin.Context) {
	inboundId, err := strconv.Atoi(c.PostForm("inboundId"))
	if err != nil || inboundId <= 0 {
		c.String(http.StatusBadRequest, "DENY")
		return
	}
	if !service.VerifyOpenVPNHookSecret(inboundId, c.PostForm("secret")) {
		c.String(http.StatusForbidden, "DENY")
		return
	}
	username := strings.TrimSpace(c.PostForm("username"))
	switch c.PostForm("event") {
	case "auth":
		allow, reason := service.DecideOpenVPNAuth(inboundId, username, c.PostForm("password"))
		if allow {
			c.String(http.StatusOK, "ALLOW")
			return
		}
		logger.Infof("openvpn: auth rejected for %q on inbound %d: %s", username, inboundId, reason)
		c.String(http.StatusOK, "DENY "+reason)
	case "connect":
		connectedAt, _ := strconv.ParseInt(c.PostForm("connectedAt"), 10, 64)
		payloadNodeId, _ := strconv.Atoi(c.PostForm("nodeId"))
		// The hook scripts send no node id: derive it from the
		// inbound's node assignment (Phase 1.5 fix).
		nodeId := service.OpenVPNHookNodeID(inboundId, payloadNodeId)
		service.RecordOpenVPNSessionConnect(inboundId, nodeId, username,
			c.PostForm("virtualIp"), c.PostForm("realIp"), connectedAt)
		c.String(http.StatusOK, "OK")
	case "disconnect":
		service.RecordOpenVPNSessionDisconnect(inboundId, username, c.PostForm("virtualIp"))
		c.String(http.StatusOK, "OK")
	default:
		c.String(http.StatusBadRequest, "DENY")
	}
}
