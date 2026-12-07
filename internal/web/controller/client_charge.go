package controller

// §7a charge seam — the funnel inventory for client writes.
//
// Every HTTP client-write funnel in this controller passes through the
// ResellerService Prepare*/Rollback seam below when the caller is a
// reseller, and explicitly bypasses (inactive ticket) for admins/super
// admins, whose clients are house-owned:
//
//   create            → PrepareClientCreateFor (priced ONCE on the home
//                       inbound; the node/local fan-out inside Create is one
//                       logical sale, never per-inbound)
//   update            → PrepareClientUpdate (ownership = byte-identical 404)
//   delete            → ownership guard + usage snapshot BEFORE the delete,
//                       RefundDeleted after it lands
//   resetTraffic      → PrepareClientReset (a reset is a purchase)
//   bulkCreate        → PrepareClientCreateFor per payload, all-or-rollback
//   bulkAdjust        → PrepareBulk (scoped to own + wallet-priced delta)
//   bulkDelete        → scoped + per-email RefundDeleted after success
//   bulkEnable/Disable→ scoped only (no charge; fork parity)
//   bulkAttach/Detach → scoped + grant check on target inbounds
//   bulkResetTraffic  → scoped + PrepareClientReset per email
//
// Non-HTTP funnels are operator funnels and bypass by design: node sync
// adoption, the Telegram bot service (admin-operated), DB import and the
// periodic traffic-reset/renewal jobs act on house authority, not on a
// reseller session. API tokens authenticate as the first user (super admin)
// until §7b's per-user keys land, so they take the same bypass.

import (
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/web/session"
)

var resellerSvc = service.ResellerService{}

// actorOf resolves the calling operator. It first honours the API-auth user
// the auth middleware stashed on the context (which never touches the
// session store), and guards the session lookup with a recover: bare gin
// contexts in tests carry no session middleware, and sessions.Default
// panics there instead of returning nil.
func actorOf(c *gin.Context) (actor *model.User) {
	if v, ok := c.Get("api_auth_user"); ok {
		if u, ok2 := v.(*model.User); ok2 {
			return u
		}
	}
	defer func() {
		if recover() != nil {
			actor = nil
		}
	}()
	return session.GetLoginUser(c)
}

// guardOwned enforces the IDOR rule for single-client routes: a reseller may
// only touch clients in their own ledger; anyone else's client — and a house
// client — answers exactly like a nonexistent one.
func guardOwned(c *gin.Context, email string) bool {
	actor := actorOf(c)
	if actor == nil || !actor.IsReseller {
		return true
	}
	owned, err := resellerSvc.OwnsClientEmail(email, actor.Id)
	if err != nil || !owned {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), service.ErrClientNotOwned)
		return false
	}
	return true
}

// scopeEmails drops foreign emails for a reseller caller (never an error:
// naming which ones were dropped would enumerate other people's clients).
func scopeEmails(c *gin.Context, emails []string) []string {
	actor := actorOf(c)
	if actor == nil || !actor.IsReseller {
		return emails
	}
	owned, err := resellerSvc.OwnedEmails(actor.Id)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(emails))
	for _, e := range emails {
		if owned[strings.ToLower(e)] {
			out = append(out, e)
		}
	}
	return out
}

// parseUpdateClient extracts the effective new client from an update body,
// filling quota fields the body omitted from the stored record (the update
// funnel itself is partial; pricing must judge the RESULTING client).
func parseUpdateClient(body []byte, old *model.ClientRecord) model.Client {
	var wrap struct {
		Client model.Client `json:"client"`
	}
	var cl model.Client
	if err := json.Unmarshal(body, &wrap); err == nil && wrap.Client.Email != "" {
		cl = wrap.Client
	} else {
		_ = json.Unmarshal(body, &cl)
	}
	if cl.Email == "" {
		cl.Email = old.Email
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(body, &raw)
	has := func(k string) bool {
		for key := range raw {
			if strings.EqualFold(key, k) {
				return true
			}
		}
		if wrap.Client.Email != "" {
			inner, _ := json.Marshal(wrap.Client)
			var m map[string]json.RawMessage
			_ = json.Unmarshal(inner, &m)
			for key := range m {
				if strings.EqualFold(key, k) {
					return true
				}
			}
		}
		return false
	}
	if !has("totalGB") {
		cl.TotalGB = old.TotalGB
	}
	if !has("expiryTime") {
		cl.ExpiryTime = old.ExpiryTime
	}
	if !has("limitIp") {
		cl.LimitIP = old.LimitIP
	}
	if !has("speedLimitDown") {
		cl.SpeedLimitDown = old.SpeedLimitDown
	}
	if !has("speedLimitUp") {
		cl.SpeedLimitUp = old.SpeedLimitUp
	}
	if !has("contact") {
		cl.Contact = old.Contact
	}
	if !has("autoDeleteDays") {
		cl.AutoDeleteDays = old.AutoDeleteDays
	}
	return cl
}

// ownScopeVisibleEmails computes an OWN-scope admin's visible client set:
// house clients on inbounds they are granted, plus every client owned by a
// reseller they created (fork ClientScopeOwn semantics).
func ownScopeVisibleEmails(actor *model.User) []string {
	db := database.GetDB()
	out := map[string]bool{}
	grants, _ := resellerSvc.GrantedInboundIds(actor.Id)
	if len(grants) > 0 {
		ids := make([]int, 0, len(grants))
		for id := range grants {
			ids = append(ids, id)
		}
		var emails []string
		_ = db.Table("client_inbounds AS ci").
			Joins("JOIN clients AS c ON c.id = ci.client_id").
			Where("ci.inbound_id IN (?)", ids).Pluck("c.email", &emails).Error
		owned, _ := resellerSvc.AllOwnedEmails()
		for _, e := range emails {
			if !owned[strings.ToLower(e)] {
				out[e] = true
			}
		}
	}
	var resellerIds []int
	_ = db.Model(&model.ResellerProfile{}).Where("created_by = ?", actor.Id).Pluck("user_id", &resellerIds).Error
	for _, rid := range resellerIds {
		emails, _ := resellerSvc.OwnedEmails(rid)
		for e := range emails {
			out[e] = true
		}
	}
	res := make([]string, 0, len(out))
	for e := range out {
		res = append(res, e)
	}
	return res
}
