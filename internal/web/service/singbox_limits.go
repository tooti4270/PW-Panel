package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// Sidecar IP limits (§4) — per-client IP caps for the inbounds the Xray
// core does not serve. Ported from the fork's sidecar_limits.go.
//
// The patched Xray core never sees sidecar traffic, so the sing-box
// family is enforced through the Clash API the render enables on
// loopback: it lists every live connection with its account name (the
// panel build's clashapi-user patch), its source address and its start
// time, and DELETE /connections/{id} closes exactly one connection.
// The worker polls that view and closes the connections that put an
// account over its cap. Enforcement latency is one poll cycle, not
// admission time — the one honest difference from the core.
//
// v3 resolution note: v3 carries the cap on the client record
// (Client.LimitIP) and has no inbound-level IP-limit default or
// per-inbound strategy field, so the resolved cap here is the client's
// own LimitIP and the strategy is the core's default "reject" (keep
// the earliest addresses, cut the newcomers). The auxlimits document
// pushed to nodes resolves identically, so a cap means the same thing
// on a node as on this server.
//
// Speed shaping: since §10 the shapes half of the auxlimits document
// resolves from the inbound speed-limit model (auxShapesForInbounds in
// speedlimit.go) — see LocalAuxLimitsDocument below.

// LocalAuxLimitsDocument computes the LOCAL auxiliary-limits document
// (same shape nodes receive): the local sing-box inbounds' per-account
// IP caps plus the §10 per-port speed shapes. It is the local mirror
// of NodeService.NodeAuxLimitsDocument.
func LocalAuxLimitsDocument() (*agentAuxLimitsDoc, []byte, error) {
	var sb SingboxService
	set, clientsBy, enableByEmail, err := sb.loadSidecarInbounds()
	if err != nil {
		return nil, nil, err
	}
	doc := &agentAuxLimitsDoc{IPCaps: []agentAuxIPCapInbound{}, Shapes: auxShapesForInbounds(set)}
	for _, ib := range set {
		var enabled []model.Client
		for _, c := range clientsBy[ib.Id] {
			if singboxClientEnabled(c, enableByEmail) {
				enabled = append(enabled, c)
			}
		}
		if caps := sidecarIPCaps(ib, enabled); len(caps) > 0 {
			doc.IPCaps = append(doc.IPCaps, agentAuxIPCapInbound{
				Tag: ib.Tag, ConnTags: sidecarConnTags(ib), Caps: caps,
			})
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}
	return doc, raw, nil
}

// sidecarIPCap is one client's resolved IP limit on one sidecar inbound.
type sidecarIPCap struct {
	Limit    int    `json:"limit"`
	Strategy string `json:"strategy"` // "reject" | "accept"
}

// sidecarIPCaps resolves the capped clients of ONE sidecar inbound:
// email -> cap, for enabled clients carrying a LimitIP. Uncapped
// clients are absent.
func sidecarIPCaps(inbound *model.Inbound, clients []model.Client) map[string]sidecarIPCap {
	out := make(map[string]sidecarIPCap)
	for _, c := range clients {
		if strings.TrimSpace(c.Email) == "" || c.LimitIP <= 0 {
			continue
		}
		out[c.Email] = sidecarIPCap{Limit: c.LimitIP, Strategy: "reject"}
	}
	return out
}

// sidecarConnTags names every connection tag an inbound's sessions
// appear under in the Clash view (shadowtls sessions ride its detour tag).
func sidecarConnTags(ib *model.Inbound) []string {
	tags := []string{ib.Tag}
	if ib.Protocol == model.ShadowTLS {
		tags = append(tags, ib.Tag+"-ss")
	}
	return tags
}

// --- sing-box Clash API ------------------------------------------------------

type clashConnection struct {
	ID       string
	Tag      string
	User     string
	SourceIP string
	Start    time.Time
}

type clashConnectionsResponse struct {
	Connections []struct {
		ID       string `json:"id"`
		Metadata struct {
			Type     string `json:"type"`
			User     string `json:"user"`
			SourceIP string `json:"sourceIP"`
		} `json:"metadata"`
		Start time.Time `json:"start"`
	} `json:"connections"`
}

// clashAPIBase is a variable so tests can point the client at a fixture
// server. Production value: the loopback controller the render enables.
var clashAPIBase = fmt.Sprintf("http://127.0.0.1:%d", SingboxClashPort)

var clashHTTPClient = &http.Client{Timeout: 5 * time.Second}

func fetchClashConnections() ([]clashConnection, error) {
	resp, err := clashHTTPClient.Get(clashAPIBase + "/connections")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("clash api /connections: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	var doc clashConnectionsResponse
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	out := make([]clashConnection, 0, len(doc.Connections))
	for _, c := range doc.Connections {
		tag := c.Metadata.Type
		if i := strings.Index(tag, "/"); i >= 0 {
			tag = tag[i+1:]
		}
		out = append(out, clashConnection{
			ID: c.ID, Tag: tag, User: c.Metadata.User,
			SourceIP: c.Metadata.SourceIP, Start: c.Start,
		})
	}
	return out, nil
}

func closeClashConnection(id string) error {
	req, err := http.NewRequest(http.MethodDelete, clashAPIBase+"/connections/"+id, nil)
	if err != nil {
		return err
	}
	resp, err := clashHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("clash api close %s: %s", id, resp.Status)
	}
	return nil
}

// isLoopbackIP: the panel's own probes and the shadowtls loopback
// detour present as loopback; they never count toward a cap.
func isLoopbackIP(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil && ip.IsLoopback()
}

// planIPLimitCuts is the worker's pure core (fork semantics): given the
// live connections and the caps by inbound tag, decide which
// connections to close. "reject" keeps the first Limit addresses
// (by earliest connection start) and cuts the rest; "accept" keeps the
// last Limit and cuts the earlier ones.
func planIPLimitCuts(conns []clashConnection, capsByTag map[string]map[string]sidecarIPCap) (cuts []clashConnection, observed map[string][]string) {
	type groupKey struct{ tag, user string }
	type ipInfo struct {
		earliest time.Time
		conns    []clashConnection
	}
	groups := make(map[groupKey]map[string]*ipInfo)
	observed = make(map[string][]string)
	seenObs := make(map[string]map[string]bool)
	for _, c := range conns {
		if c.User == "" || isLoopbackIP(c.SourceIP) {
			continue
		}
		if seenObs[c.User] == nil {
			seenObs[c.User] = make(map[string]bool)
		}
		if !seenObs[c.User][c.SourceIP] {
			seenObs[c.User][c.SourceIP] = true
			observed[c.User] = append(observed[c.User], c.SourceIP)
		}
		caps, ok := capsByTag[c.Tag]
		if !ok {
			continue
		}
		if _, ok := caps[c.User]; !ok {
			continue
		}
		k := groupKey{c.Tag, c.User}
		if groups[k] == nil {
			groups[k] = make(map[string]*ipInfo)
		}
		info, ok := groups[k][c.SourceIP]
		if !ok {
			info = &ipInfo{earliest: c.Start}
			groups[k][c.SourceIP] = info
		}
		if c.Start.Before(info.earliest) {
			info.earliest = c.Start
		}
		info.conns = append(info.conns, c)
	}
	for k, byIP := range groups {
		capN := capsByTag[k.tag][k.user]
		if len(byIP) <= capN.Limit {
			continue
		}
		ips := make([]string, 0, len(byIP))
		for ip := range byIP {
			ips = append(ips, ip)
		}
		sort.Slice(ips, func(i, j int) bool {
			a, b := byIP[ips[i]].earliest, byIP[ips[j]].earliest
			if !a.Equal(b) {
				return a.Before(b)
			}
			return ips[i] < ips[j]
		})
		var drop []string
		if capN.Strategy == "accept" {
			drop = ips[:len(ips)-capN.Limit]
		} else {
			drop = ips[capN.Limit:]
		}
		for _, ip := range drop {
			cuts = append(cuts, byIP[ip].conns...)
		}
	}
	return cuts, observed
}

// EnforceSingboxIPLimits runs one IP-limit pass over the sing-box
// sidecar: fetch the live connections, close the over-limit ones, and
// return the observed account -> addresses map. A no-op when the
// sidecar is not running or nobody on it is capped.
func (s *SingboxService) EnforceSingboxIPLimits() (map[string][]string, error) {
	if !s.IsSingboxRunning() {
		return nil, nil
	}
	set, clientsBy, enableByEmail, err := s.loadSidecarInbounds()
	if err != nil {
		return nil, err
	}
	capsByTag := map[string]map[string]sidecarIPCap{}
	for _, ib := range set {
		var enabled []model.Client
		for _, c := range clientsBy[ib.Id] {
			if singboxClientEnabled(c, enableByEmail) {
				enabled = append(enabled, c)
			}
		}
		caps := sidecarIPCaps(ib, enabled)
		for _, tag := range sidecarConnTags(ib) {
			if len(caps) > 0 {
				capsByTag[tag] = caps
			}
		}
	}
	if len(capsByTag) == 0 {
		return nil, nil
	}
	conns, err := fetchClashConnections()
	if err != nil {
		return nil, err
	}
	cuts, observed := planIPLimitCuts(conns, capsByTag)
	for _, c := range cuts {
		if err := closeClashConnection(c.ID); err != nil {
			logger.Warning("sing-box sidecar: IP-limit cut failed:", err)
			continue
		}
		logger.Infof("sing-box sidecar: IP limit cut %s on %s from %s (cap exceeded)", c.User, c.Tag, c.SourceIP)
	}
	return observed, nil
}
