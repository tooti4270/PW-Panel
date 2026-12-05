package controller

// §7a inbound visibility (fork web/service/inbound.go + group sanitiser,
// adapted): direct grants decide which inbounds a non-super caller sees at
// all; a reseller additionally gets a SANITISED view (no settings payload —
// the inbound's credentials and other customers are not theirs to see) with
// only their own clients in the stats. Admin views hide reseller customers
// from the stats by default (showResellerClients opt-in).

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

func hideResellerStats(inbounds []*model.Inbound) {
	owned, err := resellerSvc.AllOwnedEmails()
	if err != nil || len(owned) == 0 {
		return
	}
	for _, ib := range inbounds {
		if ib == nil {
			continue
		}
		kept := ib.ClientStats[:0]
		for _, st := range ib.ClientStats {
			if !owned[strings.ToLower(st.Email)] {
				kept = append(kept, st)
			}
		}
		ib.ClientStats = kept
	}
}

func sanitiseInboundForReseller(user *model.User, ib *model.Inbound) *model.Inbound {
	if ib == nil {
		return nil
	}
	cp := *ib
	cp.Settings = "" // black-box: no client credentials of the inbound itself
	owned, _ := resellerSvc.OwnedEmails(user.Id)
	stats := make([]xray.ClientTraffic, 0, len(ib.ClientStats))
	for _, st := range ib.ClientStats {
		if owned[strings.ToLower(st.Email)] {
			stats = append(stats, st)
		}
	}
	cp.ClientStats = stats
	return &cp
}

var groupSvc = service.GroupService{}

func scopeInboundsFor(c *gin.Context, user *model.User, all []*model.Inbound, showReseller bool) []*model.Inbound {
	grants, err := resellerSvc.EffectiveInboundIds(user)
	if err != nil {
		return []*model.Inbound{}
	}
	// §8: group-only inbounds (reachable through a group, not directly)
	// are a black box — sanitised in place for ANY non-super caller,
	// reseller or admin. Directly granted inbounds keep the §7a scoped
	// view (direct wins).
	groupOnly, _ := groupSvc.GroupOnlyInboundIds(user)
	out := make([]*model.Inbound, 0, len(all))
	for _, ib := range all {
		if grants != nil && !grants[ib.Id] {
			continue
		}
		if groupOnly[ib.Id] {
			cp := *ib
			cp.ClientStats = append([]xray.ClientTraffic(nil), ib.ClientStats...)
			groupSvc.SanitizeInboundForGroupOnly(&cp, user)
			out = append(out, &cp)
		} else if user.IsReseller {
			out = append(out, sanitiseInboundForReseller(user, ib))
		} else {
			out = append(out, ib)
		}
	}
	if !user.IsReseller && !showReseller {
		hideResellerStats(out)
	}
	return out
}

// guardNotGroupOnly answers a group-only inbound's :id management/detail
// route exactly like an ungranted (nonexistent) one: the same error the
// detail route returns for an inbound the caller may not see at all.
func guardNotGroupOnly(c *gin.Context, user *model.User, id int) bool {
	if user == nil || user.IsSuperAdmin {
		return true
	}
	groupOnly, err := groupSvc.GroupOnlyInboundIds(user)
	if err == nil && groupOnly[id] {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.obtain"), service.ErrInboundNotGranted)
		return false
	}
	return true
}
