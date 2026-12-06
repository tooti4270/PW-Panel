package controller

// §7b sales-bot API — implementation of docs/reseller-bot-api.md.
// A transport over the panel's own services: creates/topup go through the
// §7a Prepare* seams (via the same ClientService funnels the panel uses),
// so a refusal charges nothing and a success charges exactly once.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

type BotController struct {
	clientService  service.ClientService
	inboundService service.InboundService
	xrayService    service.XrayService
	settingService service.SettingService
}

func NewBotController(g *gin.RouterGroup) *BotController {
	b := &BotController{}
	g.GET("/balance", b.balance)
	g.POST("/clients", b.createClient)
	g.POST("/clients/:email/topup", b.topup)
	g.POST("/clients/:email/emergency-addon", b.emergencyAddon)
	g.GET("/clients/:email", b.clientStatus)
	g.GET("/usage", b.usage)
	// Phase 4 admin operation: an admin key (no reseller wallet)
	// grants emergency volume to ANY client, house money — the
	// management-bot counterpart of the reseller add-on below.
	g.POST("/admin/clients/:email/emergency", b.adminEmergencyGrant)
	return b
}

type botEnvelope struct {
	Success bool      `json:"success"`
	Data    any       `json:"data,omitempty"`
	Error   *botError `json:"error,omitempty"`
}
type botError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func botOK(c *gin.Context, status int, data any) { c.JSON(status, botEnvelope{Success: true, Data: data}) }
func botFail(c *gin.Context, status int, code, msg string) {
	c.JSON(status, botEnvelope{Success: false, Error: &botError{Code: code, Message: msg}})
}

// BotErrorMapping maps service sentinels to the contract's machine codes.
func BotErrorMapping(err error) (int, string) {
	switch {
	case errors.Is(err, service.ErrInsufficientBalance):
		return 422, "INSUFFICIENT_BALANCE"
	case errors.Is(err, service.ErrTooManyClients):
		return 422, "MAX_CLIENTS"
	case errors.Is(err, service.ErrAboveMaxCreate):
		return 422, "MAX_CREATE_GB"
	case errors.Is(err, service.ErrBelowMinCreate):
		return 422, "BELOW_MIN_CREATE"
	case errors.Is(err, service.ErrBelowMinAdd):
		return 422, "BELOW_MIN_ADD"
	case errors.Is(err, service.ErrUnlimitedAccount):
		return 422, "UNLIMITED_ACCOUNT"
	case errors.Is(err, service.ErrInvalidQuota):
		return 422, "INVALID_QUOTA"
	case errors.Is(err, service.ErrSpeedOverCap):
		return 422, "SPEED_OVER_CAP"
	case errors.Is(err, service.ErrIPOverCap):
		return 422, "IP_OVER_CAP"
	case errors.Is(err, service.ErrResellerExpired):
		return 403, "RESELLER_EXPIRED"
	case errors.Is(err, service.ErrNotAReseller):
		return 404, "WALLET_NOT_FOUND"
	case errors.Is(err, service.ErrTemplateRequired):
		return 422, "TEMPLATE_REQUIRED"
	case errors.Is(err, service.ErrTemplateInbound):
		return 422, "TEMPLATE_INBOUND"
	case errors.Is(err, service.ErrTemplateNotAssigned):
		return 403, "FORBIDDEN"
	case errors.Is(err, service.ErrClientNotOwned), errors.Is(err, service.ErrInboundNotGranted), errors.Is(err, service.ErrTemplateNotFound):
		return 404, "NOT_FOUND"
	case errors.Is(err, service.ErrInvalidSubDomain):
		return 400, "VALIDATION"
	}
	if strings.Contains(err.Error(), "email already in use") || strings.Contains(err.Error(), "Duplicate email") {
		return 409, "EMAIL_TAKEN"
	}
	return 500, "INTERNAL"
}

func botErr(c *gin.Context, err error) {
	status, code := BotErrorMapping(err)
	msg := err.Error()
	if code == "INTERNAL" {
		logger.Warning("bot api: unmapped error: ", err)
		msg = "internal error"
	}
	if code == "NOT_FOUND" {
		msg = "not found" // identical body for foreign and nonexistent
	}
	botFail(c, status, code, msg)
}

func (b *BotController) botCaller(c *gin.Context) *model.User {
	user := actorOf(c)
	if user == nil {
		botFail(c, 401, "UNAUTHORIZED", "a valid personal API key is required")
		return nil
	}
	if !user.IsReseller {
		botFail(c, 404, "WALLET_NOT_FOUND", "this account has no reseller wallet")
		return nil
	}
	return user
}

const botGB = float64(int64(1) << 30)

func (b *BotController) subscriptionLink(email, subId string) string {
	if subId == "" {
		return ""
	}
	ss := b.settingService
	link := ""
	if subURI, _ := ss.GetSubURI(); subURI != "" {
		link = strings.TrimSuffix(subURI, "/") + "/" + subId
	} else {
		domain, _ := ss.GetSubDomain()
		if domain == "" {
			if d, err := ss.GetWebDomain(); err == nil && d != "" {
				domain = d
			} else {
				domain = "localhost"
			}
		}
		keyFile, _ := ss.GetSubKeyFile()
		certFile, _ := ss.GetSubCertFile()
		tls := keyFile != "" && certFile != ""
		scheme := "http"
		if tls {
			scheme = "https"
		}
		port, _ := ss.GetSubPort()
		host := domain
		if port > 0 && !((port == 443 && tls) || (port == 80 && !tls)) {
			host = domain + ":" + itoa(port)
		}
		path, _ := ss.GetSubPath()
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		if !strings.HasSuffix(path, "/") {
			path += "/"
		}
		link = scheme + "://" + host + path + subId
	}
	return resellerSvc.SubLinkForClient(link, email)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var buf [12]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

// --- balance ---

func (b *BotController) balance(c *gin.Context) {
	user := b.botCaller(c)
	if user == nil {
		return
	}
	p, err := resellerSvc.ProfileFor(user.Id)
	if err != nil {
		botErr(c, err)
		return
	}
	silos, _ := resellerSvc.ListSilos(user.Id)
	if silos == nil {
		silos = []model.ResellerSilo{}
	}
	type siloView struct {
		InboundId      int   `json:"inboundId"`
		AllowanceBytes int64 `json:"allowanceBytes"`
		SpentBytes     int64 `json:"spentBytes"`
		AvailableBytes int64 `json:"availableBytes"`
		Coefficient    float64 `json:"coefficient"`
	}
	sv := []siloView{}
	for _, s := range silos {
		sv = append(sv, siloView{s.InboundId, s.AllowanceBytes, s.SpentBytes, service.SiloAvailableBytes(s), s.Coefficient})
	}
	avail := service.AvailableBytes(*p)
	currency := ""
	if p.PricingEnabled {
		currency, _ = b.settingService.GetCurrencyLabel()
	}
	botOK(c, 200, gin.H{
		"unlimited": p.Unlimited, "allowanceBytes": p.AllowanceBytes, "spentBytes": p.SpentBytes,
		"availableBytes": avail, "allowanceGB": float64(p.AllowanceBytes) / botGB,
		"spentGB": float64(p.SpentBytes) / botGB, "availableGB": float64(avail) / botGB,
		"silos": sv, "pricingEnabled": p.PricingEnabled, "pricePerGb": p.PricePerGB, "currencyLabel": currency,
	})
}

// --- status ---

type botClientStatus struct {
	Email            string `json:"email"`
	InboundId        int    `json:"inboundId"`
	Enabled          bool   `json:"enabled"`
	Unlimited        bool   `json:"unlimited"`
	TotalBytes       int64  `json:"totalBytes"`
	UsedBytes        int64  `json:"usedBytes"`
	RemainingBytes   int64  `json:"remainingBytes"`
	AllTimeBytes     int64  `json:"allTimeBytes"`
	ExpiryTime       int64  `json:"expiryTime"`
	SubId            string `json:"subId"`
	SubscriptionLink string `json:"subscriptionLink"`
	Online           bool   `json:"online"`
	LastOnline       int64  `json:"lastOnline"`
	Comment          string `json:"comment"`
	LimitIP          int    `json:"limitIp"`
	// OpenVPN Phase 4: the emergency pool (bytes), read from the
	// client's traffic row. All zero for clients without emergency
	// volume — the fields are additive for existing bot consumers.
	EmergencyQuotaBytes     int64 `json:"emergencyQuotaBytes"`
	EmergencyUsedBytes      int64 `json:"emergencyUsedBytes"`
	EmergencyRemainingBytes int64 `json:"emergencyRemainingBytes"`
}

func (b *BotController) statusData(email string) (*botClientStatus, error) {
	rec, err := b.clientService.GetRecordByEmail(nil, email)
	if err != nil {
		return nil, service.ErrClientNotOwned
	}
	ledger, lerr := resellerSvc.LedgerRow(email)
	inboundId := 0
	if lerr == nil {
		inboundId = ledger.InboundId
	}
	var used, allTime, lastOnline int64
	var emergencyQuota, emergencyUsed int64
	if t, terr := b.inboundService.GetClientTrafficByEmail(email); terr == nil && t != nil {
		used = t.Up + t.Down
		allTime = used // v3 deviation: no separate AllTime column; cumulative Up+Down IS the lifetime counter (see docs)
		lastOnline = t.LastOnline
		emergencyQuota = t.EmergencyQuotaBytes
		emergencyUsed = t.EmergencyUsedBytes
	}
	emergencyRemaining := emergencyQuota - emergencyUsed
	if emergencyRemaining < 0 {
		emergencyRemaining = 0
	}
	remaining := int64(0)
	if rec.TotalGB > used {
		remaining = rec.TotalGB - used
	}
	online := false
	for _, e := range b.inboundService.GetOnlineClients() {
		if strings.EqualFold(e, email) {
			online = true
		}
	}
	return &botClientStatus{
		Email: rec.Email, InboundId: inboundId, Enabled: rec.Enable, Unlimited: rec.TotalGB == 0,
		TotalBytes: rec.TotalGB, UsedBytes: used, RemainingBytes: remaining, AllTimeBytes: allTime,
		ExpiryTime: rec.ExpiryTime, SubId: rec.SubID, SubscriptionLink: b.subscriptionLink(rec.Email, rec.SubID),
		Online: online, LastOnline: lastOnline, Comment: rec.Comment, LimitIP: rec.LimitIP,
		EmergencyQuotaBytes: emergencyQuota, EmergencyUsedBytes: emergencyUsed,
		EmergencyRemainingBytes: emergencyRemaining,
	}, nil
}

func (b *BotController) clientStatus(c *gin.Context) {
	user := b.botCaller(c)
	if user == nil {
		return
	}
	email := c.Param("email")
	owns, err := resellerSvc.OwnsClientEmail(email, user.Id)
	if err != nil {
		botErr(c, err)
		return
	}
	if !owns {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	st, err := b.statusData(email)
	if err != nil {
		botErr(c, err)
		return
	}
	botOK(c, 200, st)
}

// --- create ---

type botCreateReq struct {
	InboundId      int     `json:"inboundId"`
	Email          string  `json:"email"`
	TotalGB        float64 `json:"totalGB"`
	TotalBytes     int64   `json:"totalBytes"`
	ExpireDays     int     `json:"expireDays"`
	ExpiryTime     int64   `json:"expiryTime"`
	TemplateId     int     `json:"templateId"`
	Comment        string  `json:"comment"`
	LimitIP        *int    `json:"limitIp"`
	SpeedLimitDown *int    `json:"speedLimitDown"`
	SpeedLimitUp   *int    `json:"speedLimitUp"`
	Flow           string  `json:"flow"`
	// OpenVPN Phase 4: the plan's emergency volume, sold alongside
	// the normal volume ("X GB normal + Y GB emergency"). Bytes win
	// over GB, exactly like totalBytes/totalGB. Charged through the
	// same Quote as the normal volume and granted on the client's
	// traffic row. With a templateId, the template's emergencyBytes
	// replaces these (template shape wins, as for totalGB).
	EmergencyGB    float64 `json:"emergencyGB"`
	EmergencyBytes int64   `json:"emergencyBytes"`
}

func (b *BotController) createClient(c *gin.Context) {
	user := b.botCaller(c)
	if user == nil {
		return
	}
	var req botCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		botFail(c, 400, "VALIDATION", "request body must be valid JSON")
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if req.InboundId <= 0 || req.Email == "" {
		botFail(c, 400, "VALIDATION", "inboundId and email are required")
		return
	}
	totalBytes := req.TotalBytes
	if totalBytes == 0 && req.TotalGB != 0 {
		totalBytes = int64(req.TotalGB * botGB)
	}
	emergencyBytes := req.EmergencyBytes
	if emergencyBytes == 0 && req.EmergencyGB != 0 {
		emergencyBytes = int64(req.EmergencyGB * botGB)
	}
	if totalBytes < 0 || emergencyBytes < 0 || req.ExpireDays < 0 || req.ExpiryTime < 0 {
		botFail(c, 400, "VALIDATION", "amounts must not be negative")
		return
	}
	if totalBytes == 0 && req.TemplateId <= 0 {
		botFail(c, 400, "VALIDATION", "totalGB (or totalBytes, or a templateId) is required")
		return
	}
	// Anti-enumeration: unassigned and nonexistent inbounds answer identically.
	grants, _ := resellerSvc.EffectiveInboundIds(user)
	if grants != nil && !grants[req.InboundId] {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	if _, err := b.inboundService.GetInbound(req.InboundId); err != nil {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	// Duplicate email anywhere = EMAIL_TAKEN (panel-wide uniqueness is public contract).
	if _, err := b.clientService.GetRecordByEmail(nil, req.Email); err == nil {
		botFail(c, 409, "EMAIL_TAKEN", "email already in use")
		return
	}
	expiry := req.ExpiryTime
	if expiry == 0 && req.ExpireDays > 0 {
		expiry = time.Now().Add(time.Duration(req.ExpireDays) * 24 * time.Hour).UnixMilli()
	}
	cl := model.Client{
		Email: req.Email, TotalGB: totalBytes, ExpiryTime: expiry, Enable: true,
		Comment: req.Comment, Flow: req.Flow, TemplateId: req.TemplateId,
		EmergencyQuotaBytes: emergencyBytes,
	}
	if emergencyBytes > 0 {
		// Emergency rework bridge: a plan sold WITH emergency volume
		// switches the client's emergency feature ON, with the stored
		// global window as its starting window (the migration
		// posture: existing global values are the default suggestion).
		// An admin can retime or disable it per client in the panel.
		cl.EmergencyEnabled = true
		var settingSvc service.SettingService
		if w, werr := settingSvc.GetOpenVPNEmergencyWindow(); werr == nil && w.Set {
			cl.EmergencyWindowStart = fmt.Sprintf("%02d:%02d", w.StartMin/60, w.StartMin%60)
			cl.EmergencyWindowEnd = fmt.Sprintf("%02d:%02d", w.EndMin/60, w.EndMin%60)
		}
	}
	if req.LimitIP != nil {
		cl.LimitIP = *req.LimitIP
	}
	if req.SpeedLimitDown != nil {
		cl.SpeedLimitDown = *req.SpeedLimitDown
	}
	if req.SpeedLimitUp != nil {
		cl.SpeedLimitUp = *req.SpeedLimitUp
	}
	payload := service.ClientCreatePayload{Client: cl, InboundIds: []int{req.InboundId}}
	ticket, terr := resellerSvc.PrepareClientCreateForT(user, req.Email, payload.InboundIds, &payload.Client)
	if terr != nil {
		botErr(c, terr)
		return
	}
	payload.PreferredGroupId = ticket.GroupId
	if ticket.Active && ticket.Quote.ForceExpiry {
		payload.Client.ExpiryTime = ticket.Quote.ExpiryTime
	}
	needRestart, err := b.clientService.Create(&b.inboundService, &payload)
	if err != nil {
		_ = resellerSvc.Rollback(ticket)
		if needRestart {
			b.xrayService.SetToNeedRestart()
		}
		botErr(c, err)
		return
	}
	if needRestart {
		b.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
	st, err := b.statusData(req.Email)
	if err != nil {
		botErr(c, err)
		return
	}
	botOK(c, 201, st)
}

// --- topup ---

type botTopupReq struct {
	AddGB      float64 `json:"addGB"`
	AddBytes   int64   `json:"addBytes"`
	ExtendDays int     `json:"extendDays"`
}

func (b *BotController) topup(c *gin.Context) {
	user := b.botCaller(c)
	if user == nil {
		return
	}
	email := c.Param("email")
	owns, err := resellerSvc.OwnsClientEmail(email, user.Id)
	if err != nil {
		botErr(c, err)
		return
	}
	if !owns {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	var req botTopupReq
	if err := c.ShouldBindJSON(&req); err != nil {
		botFail(c, 400, "VALIDATION", "request body must be valid JSON")
		return
	}
	addBytes := req.AddBytes
	if addBytes == 0 && req.AddGB != 0 {
		addBytes = int64(req.AddGB * botGB)
	}
	if addBytes < 0 || req.ExtendDays < 0 {
		botFail(c, 400, "VALIDATION", "a topup cannot deduct")
		return
	}
	if addBytes == 0 && req.ExtendDays == 0 {
		botFail(c, 400, "VALIDATION", "at least one of addGB/addBytes/extendDays is required")
		return
	}
	old, err := b.clientService.GetRecordByEmail(nil, email)
	if err != nil {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	newClient := old.ToClient()
	newClient.TotalGB = old.TotalGB + addBytes
	if req.ExtendDays > 0 {
		now := time.Now().UnixMilli()
		base := old.ExpiryTime
		if base < now {
			base = now
		}
		if old.ExpiryTime == 0 {
			base = now
		}
		newClient.ExpiryTime = base + int64(req.ExtendDays)*24*60*60*1000
	}
	ticket, terr := resellerSvc.PrepareClientUpdate(user, email, *old, *newClient)
	if terr != nil {
		botErr(c, terr)
		return
	}
	if ticket.Active && ticket.Quote.ForceExpiry {
		newClient.ExpiryTime = ticket.Quote.ExpiryTime
	}
	needRestart, err := b.clientService.UpdateByEmail(&b.inboundService, email, *newClient, 0)
	if err != nil {
		_ = resellerSvc.Rollback(ticket)
		botErr(c, err)
		return
	}
	if needRestart {
		b.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
	st, err := b.statusData(email)
	if err != nil {
		botErr(c, err)
		return
	}
	botOK(c, 200, st)
}

// --- emergency add-on (Phase 4) ---

type botEmergencyAddonReq struct {
	AddGB          float64 `json:"addGB"`
	AddBytes       int64   `json:"addBytes"`
	IdempotencyKey string  `json:"idempotencyKey"`
}

// emergencyAddon buys additional emergency volume for one of the
// caller's own clients. It mirrors topup exactly — ownership first,
// the wallet charged through the Quote/ChargeTicket seam, the charge
// rolled back when the grant fails — with one addition: a caller
// supplied idempotencyKey makes a duplicate submission (a retried
// Telegram callback, a resent request) answer with the current
// status instead of granting or charging twice. The key is recorded
// in the reseller ledger (ResellerTransaction "emergency_addon"), so
// duplicate detection uses the API's own audit store.
func (b *BotController) emergencyAddon(c *gin.Context) {
	user := b.botCaller(c)
	if user == nil {
		return
	}
	email := c.Param("email")
	owns, err := resellerSvc.OwnsClientEmail(email, user.Id)
	if err != nil {
		botErr(c, err)
		return
	}
	if !owns {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	var req botEmergencyAddonReq
	if err := c.ShouldBindJSON(&req); err != nil {
		botFail(c, 400, "VALIDATION", "request body must be valid JSON")
		return
	}
	addBytes := req.AddBytes
	if addBytes == 0 && req.AddGB != 0 {
		addBytes = int64(req.AddGB * botGB)
	}
	if addBytes < 0 {
		botFail(c, 400, "VALIDATION", "an add-on cannot deduct")
		return
	}
	if addBytes == 0 {
		botFail(c, 400, "VALIDATION", "addGB (or addBytes) is required")
		return
	}
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	if req.IdempotencyKey != "" {
		granted, gerr := resellerSvc.EmergencyAddonGranted(user.Id, email, req.IdempotencyKey)
		if gerr != nil {
			botErr(c, gerr)
			return
		}
		if granted {
			// Duplicate submission: no grant, no charge — the
			// current status is the answer, exactly as the first
			// call returned it.
			st, serr := b.statusData(email)
			if serr != nil {
				botErr(c, serr)
				return
			}
			botOK(c, 200, st)
			return
		}
	}
	ticket, terr := resellerSvc.PrepareEmergencyAddon(user, email, addBytes)
	if terr != nil {
		botErr(c, terr)
		return
	}
	if _, gerr := service.AddEmergencyQuota(email, addBytes); gerr != nil {
		_ = resellerSvc.Rollback(ticket)
		botErr(c, gerr)
		return
	}
	if rerr := resellerSvc.RecordEmergencyAddon(user.Id, email, addBytes, req.IdempotencyKey); rerr != nil {
		// The grant landed and was paid for; the audit row is
		// best-effort from here (a missing row only weakens future
		// duplicate detection for this key, it never double-grants
		// on its own).
		logger.Warning("bot api: emergency add-on granted but not recorded: ", rerr)
	}
	notifyClientsChanged()
	st, err := b.statusData(email)
	if err != nil {
		botErr(c, err)
		return
	}
	botOK(c, 200, st)
}

// --- admin emergency grant (Phase 4) ---

type botAdminEmergencyReq struct {
	AddGB    float64 `json:"addGB"`
	AddBytes int64   `json:"addBytes"`
}

// adminEmergencyGrant is the management-side counterpart of the
// add-on: an ADMIN actor (a personal key whose owner is not a
// reseller and holds the client-edit permission) adds emergency
// volume to ANY client. House money — no wallet, no ticket — exactly
// like an admin raising TotalGB in the panel. A reseller key gets
// FORBIDDEN: resellers buy through the add-on above.
func (b *BotController) adminEmergencyGrant(c *gin.Context) {
	user := actorOf(c)
	if user == nil {
		botFail(c, 401, "UNAUTHORIZED", "a valid personal API key is required")
		return
	}
	if user.IsReseller || !user.Can(model.PermEditClient) {
		botFail(c, 403, "FORBIDDEN", "this operation requires an admin account")
		return
	}
	email := c.Param("email")
	if _, err := b.clientService.GetRecordByEmail(nil, email); err != nil {
		botFail(c, 404, "NOT_FOUND", "not found")
		return
	}
	var req botAdminEmergencyReq
	if err := c.ShouldBindJSON(&req); err != nil {
		botFail(c, 400, "VALIDATION", "request body must be valid JSON")
		return
	}
	addBytes := req.AddBytes
	if addBytes == 0 && req.AddGB != 0 {
		addBytes = int64(req.AddGB * botGB)
	}
	if addBytes < 0 {
		botFail(c, 400, "VALIDATION", "a grant cannot deduct")
		return
	}
	if addBytes == 0 {
		botFail(c, 400, "VALIDATION", "addGB (or addBytes) is required")
		return
	}
	if _, err := service.AddEmergencyQuota(email, addBytes); err != nil {
		botErr(c, err)
		return
	}
	notifyClientsChanged()
	st, err := b.statusData(email)
	if err != nil {
		botErr(c, err)
		return
	}
	botOK(c, 200, st)
}

// --- usage ---

func (b *BotController) usage(c *gin.Context) {
	user := b.botCaller(c)
	if user == nil {
		return
	}
	owned, _ := resellerSvc.OwnedEmails(user.Id)
	emails := make([]string, 0, len(owned))
	for e := range owned {
		emails = append(emails, e)
	}
	snap, _ := resellerSvc.UsageSnapshot(emails)
	var total int64
	for _, v := range snap {
		total += v
	}
	// Per-inbound breakdown from the ledger + traffic rows.
	type perInbound struct {
		InboundId int   `json:"inboundId"`
		Remark    string `json:"remark"`
		Protocol  string `json:"protocol"`
		Port      int   `json:"port"`
		Clients   int   `json:"clients"`
		Up        int64 `json:"up"`
		Down      int64 `json:"down"`
		AllTime   int64 `json:"allTime"`
		Shared    bool  `json:"shared"`
	}
	byInbound := map[int]*perInbound{}
	var ledgerRows []model.ResellerClient
	_ = database.GetDB().Where("user_id = ?", user.Id).Find(&ledgerRows).Error
	for _, row := range ledgerRows {
		pi, ok := byInbound[row.InboundId]
		if !ok {
			pi = &perInbound{InboundId: row.InboundId}
			if ib, err := b.inboundService.GetInbound(row.InboundId); err == nil && ib != nil {
				pi.Remark, pi.Protocol, pi.Port = ib.Remark, string(ib.Protocol), ib.Port
			}
			byInbound[row.InboundId] = pi
		}
		pi.Clients++
		if t, err := b.inboundService.GetClientTrafficByEmail(row.Email); err == nil && t != nil {
			pi.Up += t.Up
			pi.Down += t.Down
			pi.AllTime += t.Up + t.Down
		}
	}
	per := []perInbound{}
	for _, pi := range byInbound {
		per = append(per, *pi)
	}
	dailyRows, _ := resellerSvc.UsageReport(user.Id, 366)
	type dailyView struct {
		Day          int64 `json:"day"`
		AllTimeBytes int64 `json:"allTimeBytes"`
		UsedBytes    int64 `json:"usedBytes"`
	}
	daily := []dailyView{}
	var prev int64
	for i, r := range dailyRows {
		used := int64(-1)
		if i > 0 {
			used = r.AllTimeBytes - prev
			if used < 0 {
				used = 0
			}
		}
		prev = r.AllTimeBytes
		daily = append(daily, dailyView{Day: r.Day, AllTimeBytes: r.AllTimeBytes, UsedBytes: used})
	}
	var totalUp, totalDown int64
	for _, pi := range per {
		totalUp += pi.Up
		totalDown += pi.Down
	}
	botOK(c, 200, gin.H{
		"resellerUserId": user.Id, "username": user.Username,
		"totalUp": totalUp, "totalDown": totalDown, "totalAllTime": total,
		"clientCount": len(emails), "perInbound": per, "daily": daily, "hasDaily": len(dailyRows) > 0,
	})
}
