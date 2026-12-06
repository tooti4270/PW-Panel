package sub

// OpenVPN Phase 4 — emergency-pool display for the subscription
// page and the ?format=info payload.
//
// The dual-pool block appears ONLY for a client that (a) is attached
// to at least one OpenVPN inbound and (b) actually holds emergency
// quota; every other subscription renders exactly as before. The
// window hours are the client's OWN effective window
// (service.ResolveEmergencyWindowForClient: the panel force window
// while the force switch is on, else the client's own window),
// evaluated in the panel time zone.

import (
	"fmt"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// EmergencyDisplay is the view model of the emergency pool for one
// subscription. WindowStart/WindowEnd are "HH:MM" in the panel time
// zone (Timezone names it); both empty when no window is resolved.
type EmergencyDisplay struct {
	QuotaBytes     int64
	UsedBytes      int64
	RemainingBytes int64
	Remained       string // human-formatted remaining, e.g. "1.50GB"
	WindowStart    string
	WindowEnd      string
	Timezone       string
}

func formatWindowMinutes(min int) string {
	return fmt.Sprintf("%02d:%02d", min/60, min%60)
}

// openVPNInboundsForSub lists the OpenVPN inbounds the subscription's
// clients are attached to. It cannot reuse loadInboundsBySubId: that
// query's protocol list deliberately excludes openvpn (the .ovpn
// artefact rides its own endpoint), so the display resolves its
// inbounds with a dedicated lookup over the same link tables.
func openVPNInboundsForSub(subId string) ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).Where(`id in (
		SELECT DISTINCT inbounds.id
		FROM inbounds
		JOIN client_inbounds ON client_inbounds.inbound_id = inbounds.id
		JOIN clients ON clients.id = client_inbounds.client_id
		WHERE inbounds.protocol = 'openvpn' AND clients.sub_id = ?
	)`, subId).Order("id ASC").Find(&inbounds).Error
	return inbounds, err
}

// emergencyDisplay resolves the display block for one subscription,
// or nil when the dual-pool block must not appear.
func (s *SubService) emergencyDisplay(subId string, traffic xray.ClientTraffic) *EmergencyDisplay {
	if traffic.EmergencyQuotaBytes <= 0 {
		return nil
	}
	inbounds, err := openVPNInboundsForSub(subId)
	if err != nil || len(inbounds) == 0 {
		return nil
	}
	disp := &EmergencyDisplay{
		QuotaBytes:     traffic.EmergencyQuotaBytes,
		UsedBytes:      traffic.EmergencyUsedBytes,
		RemainingBytes: traffic.EmergencyRemainingBytes(),
	}
	disp.Remained = common.FormatTraffic(disp.RemainingBytes)
	// The client's own effective window is the display window.
	w, loc := service.ResolveEmergencyWindowForClient(traffic.Email)
	if w.Set {
		disp.WindowStart = formatWindowMinutes(w.StartMin)
		disp.WindowEnd = formatWindowMinutes(w.EndMin)
		if loc != nil {
			disp.Timezone = loc.String()
		}
	}
	return disp
}
