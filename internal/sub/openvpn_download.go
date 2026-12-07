package sub

// OpenVPN subscription-page delivery of the .ovpn artefact.
//
// An OpenVPN inbound has no link line (its artefact rides the dedicated
// /sub/<subId>/openvpn/<inboundId> endpoint), so an OpenVPN-only
// subscription's raw body is empty and its page shows no configs at all —
// the user has nothing to download. The subscription page (and the
// ?format=info payload, which shares the same view model) therefore
// carries one download entry per enabled OpenVPN inbound the
// subscription's clients are attached to, pointing at that endpoint.
//
// The raw subscription body stays untouched on purpose: app clients parse
// it as a link list, and a .ovpn blob there would corrupt it — and no app
// can consume an OpenVPN profile from a subscription list anyway. The
// page is the delivery surface for this artefact.

import (
	"strconv"
	"strings"
)

// OpenVPNDownload is one .ovpn download entry on the subscription page:
// the inbound it belongs to, its display remark, and the URL of the
// dedicated endpoint that serves the file.
type OpenVPNDownload struct {
	InboundID int    `json:"inboundId"`
	Remark    string `json:"remark"`
	URL       string `json:"url"`
}

// openVPNDownloads lists the .ovpn download entries for one subscription:
// one per enabled OpenVPN inbound attached to the subscription's clients,
// ordered by inbound id. Nil when there is nothing to download.
func (s *SubService) openVPNDownloads(subId, subURL string) []OpenVPNDownload {
	inbounds, err := openVPNInboundsForSub(subId)
	if err != nil || len(inbounds) == 0 {
		return nil
	}
	// BuildURLs may append a ?wgDevice= query to the Copy URL; the
	// dedicated endpoint takes no such parameter, so strip any query
	// before appending the /openvpn/<id> path.
	if q := strings.Index(subURL, "?"); q >= 0 {
		subURL = subURL[:q]
	}
	subURL = strings.TrimSuffix(subURL, "/")
	if subURL == "" {
		return nil
	}
	downloads := make([]OpenVPNDownload, 0, len(inbounds))
	for _, ib := range inbounds {
		if !ib.Enable {
			continue
		}
		downloads = append(downloads, OpenVPNDownload{
			InboundID: ib.Id,
			Remark:    ib.Remark,
			URL:       subURL + "/openvpn/" + strconv.Itoa(ib.Id),
		})
	}
	return downloads
}
