package controller

import (
	"net/http"
	"strings"
	"text/template"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/entity"
	"github.com/tooti4270/pw-panel/v3/internal/web/middleware"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/web/service/panel"
	"github.com/tooti4270/pw-panel/v3/internal/web/service/tgbot"
	"github.com/tooti4270/pw-panel/v3/internal/web/session"

	"github.com/gin-gonic/gin"
)

// LoginForm represents the login request structure.
type LoginForm struct {
	Username      string `json:"username" form:"username"`
	Password      string `json:"password" form:"password"`
	TwoFactorCode string `json:"twoFactorCode" form:"twoFactorCode"`
}

// IndexController handles the main index and login-related routes.
type IndexController struct {
	BaseController

	settingService service.SettingService
	userService    panel.UserService
	panelService   panel.PanelService
	tgbot          tgbot.Tgbot
}

// NewIndexController creates a new IndexController and initializes its routes.
func NewIndexController(g *gin.RouterGroup) *IndexController {
	a := &IndexController{}
	a.initRouter(g)
	return a
}

// initRouter sets up the routes for index, login, logout, and two-factor authentication.
func (a *IndexController) initRouter(g *gin.RouterGroup) {
	g.GET("/", a.index)
	g.GET("/csrf-token", a.csrfToken)
	g.GET("/sponsors", a.sponsors)
	g.GET("/sponsors/logo/:name", a.sponsorLogo)
	// OpenVPN hook scripts (rendered per inbound by the panel) report
	// auth/connect/disconnect events here; the per-inbound hook secret
	// is the credential, so the route is pre-auth like /sponsors.
	g.POST("/openvpn/hook", middleware.MaxBodyBytes(16<<10), a.openvpnHook)

	// The route carries three short fields; anything longer is refused unread.
	g.POST("/login", middleware.MaxBodyBytes(16<<10), middleware.CSRFMiddleware(getRemoteIp), a.login)
	g.POST("/logout", middleware.CSRFMiddleware(getRemoteIp), a.logout)
	g.POST("/getTwoFactorEnable", middleware.CSRFMiddleware(getRemoteIp), a.getTwoFactorEnable)
}

// sponsors is public so the login page can render its slot; failures stay silent.
//
// §9: logo values leave here as ABSOLUTE URLs (absolutizeSponsorLogos):
// this payload doubles as the sponsor FEED that distributed panels fetch
// and cache verbatim, and a relative "/sponsors/logo/<name>" would
// resolve against the CONSUMING panel — which does not hold the file.
func (a *IndexController) sponsors(c *gin.Context) {
	list, err := a.panelService.GetSponsors()
	if err != nil {
		logger.Debug("sponsors fetch failed:", err)
		c.JSON(http.StatusOK, entity.Msg{Success: false})
		return
	}
	absolutizeSponsorLogos(c, list)
	jsonObj(c, list, nil)
}

// absolutizeSponsorLogos rewrites each relative logo path
// ("/sponsors/logo/<name>") into an absolute URL for THIS request:
// scheme://host + the routed base-path prefix + the logo path. The host
// keeps its port; the scheme honours X-Forwarded-Proto behind a reverse
// proxy, then the request's own TLS state. Already-absolute values (a
// distributed panel re-serving its cached feed items) pass through.
func absolutizeSponsorLogos(c *gin.Context, list *panel.SponsorList) {
	if list == nil {
		return
	}
	scheme := "http"
	if proto := c.GetHeader("X-Forwarded-Proto"); proto != "" {
		scheme = strings.TrimSpace(strings.Split(proto, ",")[0])
	} else if c.Request.TLS != nil {
		scheme = "https"
	}
	host := c.GetHeader("X-Forwarded-Host")
	if host == "" {
		host = c.Request.Host
	}
	if i := strings.IndexByte(host, ','); i >= 0 {
		host = strings.TrimSpace(host[:i])
	}
	// The route is <base path>/sponsors, so stripping the suffix leaves
	// the base path prefix ("/" or "/<secret>/") the logo route shares.
	prefix := strings.TrimSuffix(c.Request.URL.Path, "sponsors")
	for i := range list.Sponsors {
		logo := list.Sponsors[i].Logo
		if logo == "" || strings.Contains(logo, "://") {
			continue
		}
		list.Sponsors[i].Logo = scheme + "://" + host + prefix + strings.TrimPrefix(logo, "/")
	}
}

func (a *IndexController) sponsorLogo(c *gin.Context) {
	data, contentType, err := a.panelService.GetSponsorLogo(c.Param("name"))
	if err != nil {
		logger.Debug("sponsor logo failed:", err)
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=3600")
	c.Header("X-Content-Type-Options", "nosniff")
	if contentType == "image/svg+xml" {
		// An uploaded SVG navigated to directly must never run script in
		// the panel's origin (uploads are script-sniffed too; belt and
		// braces, as in the fork).
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	c.Data(http.StatusOK, contentType, data)
}

// index handles the root route, redirecting logged-in users to the panel or showing the login page.
func (a *IndexController) index(c *gin.Context) {
	if session.IsLogin(c) {
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusTemporaryRedirect, c.GetString("base_path")+"panel/")
		return
	}
	serveDistPage(c, "login.html")
}

// login handles user authentication and session creation.
func (a *IndexController) login(c *gin.Context) {
	var form LoginForm

	if err := c.ShouldBind(&form); err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.login.toasts.invalidFormData"))
		return
	}
	if form.Username == "" {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.login.toasts.emptyUsername"))
		return
	}
	if form.Password == "" {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.login.toasts.emptyPassword"))
		return
	}

	remoteIP := getRemoteIp(c)
	// No stored name is longer; the log buffer, the limiter and the notifiers keep what follows.
	if len(form.Username) > panel.MaxUsernameLength {
		logger.Warningf("failed login: IP=%q, reason=%q", remoteIP, "username too long")
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.login.toasts.wrongUsernameOrPassword"))
		return
	}
	safeUser := template.HTMLEscapeString(form.Username)
	timeStr := time.Now().Format("2006-01-02 15:04:05")
	if blockedUntil, ok := defaultLoginLimiter.allow(remoteIP, form.Username); !ok {
		reason := "too many failed attempts"
		logger.Warningf("failed login: username=%q, IP=%q, reason=%q, blocked_until=%s", form.Username, remoteIP, reason, blockedUntil.Format(time.RFC3339))
		a.tgbot.UserLoginNotify(tgbot.LoginAttempt{
			Username: safeUser,
			IP:       remoteIP,
			Time:     timeStr,
			Status:   tgbot.LoginFail,
			Reason:   reason,
		})
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.login.toasts.wrongUsernameOrPassword"))
		return
	}

	user, checkErr := a.userService.CheckUser(form.Username, form.Password, form.TwoFactorCode)

	if user == nil {
		reason := loginFailureReason(checkErr)
		if blockedUntil, blocked := defaultLoginLimiter.registerFailure(remoteIP, form.Username); blocked {
			logger.Warningf("failed login: username=%q, IP=%q, reason=%q, blocked_until=%s", form.Username, remoteIP, reason, blockedUntil.Format(time.RFC3339))
		} else {
			logger.Warningf("failed login: username=%q, IP=%q, reason=%q", form.Username, remoteIP, reason)
		}
		a.tgbot.UserLoginNotify(tgbot.LoginAttempt{
			Username: safeUser,
			IP:       remoteIP,
			Time:     timeStr,
			Status:   tgbot.LoginFail,
			Reason:   reason,
		})
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.login.toasts.wrongUsernameOrPassword"))
		return
	}

	defaultLoginLimiter.registerSuccess(remoteIP, form.Username)
	logger.Infof("logged in successfully: username=%q, IP=%q", form.Username, remoteIP)
	a.tgbot.UserLoginNotify(tgbot.LoginAttempt{
		Username: safeUser,
		IP:       remoteIP,
		Time:     timeStr,
		Status:   tgbot.LoginSuccess,
	})

	if err := session.SetLoginUser(c, user); err != nil {
		logger.Warning("Unable to save session:", err)
		return
	}

	jsonMsg(c, I18nWeb(c, "pages.login.toasts.successLogin"), nil)
}

func loginFailureReason(err error) string {
	if err != nil && err.Error() == "invalid 2fa code" {
		return "invalid 2FA code"
	}
	return "invalid credentials"
}

func (a *IndexController) logout(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user != nil {
		logger.Infof("logged out successfully: username=%q", user.Username)
	}
	if err := session.ClearSession(c); err != nil {
		logger.Warning("Unable to clear session on logout:", err)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// csrfToken returns the session CSRF token. Public — the login page
// needs a token before authenticating.
func (a *IndexController) csrfToken(c *gin.Context) {
	token, err := session.EnsureCSRFToken(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": token})
}

// getTwoFactorEnable retrieves the current status of two-factor authentication.
func (a *IndexController) getTwoFactorEnable(c *gin.Context) {
	status, err := a.settingService.GetTwoFactorEnable()
	jsonObj(c, status, err)
}
