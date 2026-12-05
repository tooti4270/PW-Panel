package controller

// §7a RBAC gate for the panel API (fork web/controller/permission.go,
// adapted to v3's route layout). Runs after checkAPIAuth:
//   - super admin (incl. API-token callers, who authenticate as the first
//     user): unrestricted;
//   - reseller role: an ALLOWLIST — dashboard status, own clients, granted
//     inbounds (read), own wallet (/resellers/me), own subscription links.
//     Everything else answers 404, never 403 (IDOR discipline);
//   - other admins: per-prefix permission bits; /admins is super-only.

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/session"
)

func deny404(c *gin.Context) {
	c.AbortWithStatus(http.StatusNotFound)
}

func (a *APIController) enforceRBAC(c *gin.Context) {
	actor := session.GetLoginUser(c)
	if actor == nil || actor.IsSuperAdmin {
		c.Next()
		return
	}
	path := relAPIPath(c.Request.URL.Path)
	method := c.Request.Method

	if actor.IsReseller {
		switch {
		case strings.HasPrefix(path, "/clients"),
			path == "/groups/picker",
			strings.HasPrefix(path, "/bot"),
			strings.HasPrefix(path, "/apikeys"),
			strings.HasPrefix(path, "/resellers/me"),
			strings.HasPrefix(path, "/resellers/subs"),
			strings.HasPrefix(path, "/resellers/templates"),
			path == "/server/status",
			method == http.MethodGet && strings.HasPrefix(path, "/inbounds"):
			c.Next()
			return
		default:
			deny404(c)
			return
		}
	}

	// Plain admins.
	need := func(p model.Permission) bool { return actor.Can(p) }
	switch {
	case strings.HasPrefix(path, "/apikeys"):
		c.Next()
		return
	case strings.HasPrefix(path, "/admins"):
		deny404(c)
		return
	case strings.HasPrefix(path, "/resellers"):
		if !need(model.PermManageResellers) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/inbounds"):
		if method == http.MethodGet {
			if !need(model.PermAccessInbounds) {
				deny404(c)
				return
			}
		} else if strings.Contains(path, "/add") || strings.Contains(path, "/import") {
			if !need(model.PermCreateInbound) {
				deny404(c)
				return
			}
		} else if strings.Contains(path, "/del") {
			if !need(model.PermDeleteInbound) {
				deny404(c)
				return
			}
		} else if !need(model.PermEditInbound) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/clients"):
		if method == http.MethodGet {
			if !need(model.PermAccessInbounds) {
				deny404(c)
				return
			}
		} else if strings.Contains(path, "/add") || strings.Contains(path, "bulkCreate") {
			if !need(model.PermCreateClient) {
				deny404(c)
				return
			}
		} else if strings.Contains(path, "/del") || strings.Contains(path, "bulkDel") {
			if !need(model.PermDeleteClient) {
				deny404(c)
				return
			}
		} else if strings.Contains(path, "bulk") {
			if !need(model.PermBulkOperation) {
				deny404(c)
				return
			}
		} else if !need(model.PermEditClient) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/nodes"):
		if !need(model.PermAccessNodes) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/hosts"):
		if !need(model.PermAccessHosts) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/setting"):
		if !need(model.PermPanelSettings) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/xray"):
		if !need(model.PermXraySettings) {
			deny404(c)
			return
		}
	case strings.HasPrefix(path, "/server"):
		if method == http.MethodGet {
			if !need(model.PermAccessOverview) {
				deny404(c)
				return
			}
		} else if !need(model.PermOverviewManage) {
			deny404(c)
			return
		}
	}
	c.Next()
}
