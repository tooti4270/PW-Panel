package service

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// OpenVPN window-edge enforcer (Phase 3) — the piece that acts on
// LIVE sessions when the emergency window's edges move over them.
// The connect gate (Phase 2) can only judge new connections; a
// session that connected outside the window and is still connected
// when the window starts must be dropped when its client has no
// emergency volume (Ali's decision 4), and a session whose emergency
// pool runs dry mid-window must be dropped too. Sessions crossing
// the window END are never touched — the time-split accounting
// simply attributes their traffic to the normal pool again —
// EXCEPT a client whose normal pool is empty by configuration
// (emergency switch on, normal total 0: OpenVPNNormalPoolEmpty):
// it has nothing to cross over TO, so the window's end edge cuts
// its session exactly like the start edge cuts a volume-less
// client's (Ali's live phone test, 2026-12-06).
//
// ONE decision function serves both daemon lanes:
//
//   - evaluateSessionDirective is the pure decision (speed +
//     optional disconnect + Persian reason);
//   - the panel-local lane: OpenVPNEnforceJob ticks
//     EnforceOpenVPNWindowEdges, which applies the directives
//     itself — tc reconcile on the inbound's tun interface and a
//     management-interface kill;
//   - the node lane: the hook endpoint returns the SAME directive
//     in its reply to the agent's connect/refresh events (the
//     agent's management poll re-sends them continuously), and the
//     agent applies tc / the kill on the node.
//
// The disconnect is mandatory. Delivering the Persian reason to
// the client app on an edge kill turned out to be IMPOSSIBLE over
// the management interface (proven on the staging rig against
// OpenVPN 2.6.19): `client-kill <cid> <M>` accepts only a single
// control keyword as M — free text is truncated to its first word,
// which the client logs as an unknown control message and ignores.
// So the edge kill uses `client-kill <cid> HALT`, which makes the
// client exit immediately and cleanly (its log shows
// "SIGTERM[soft,server-pushed-halt] received, process exiting"),
// with plain `kill <cn>` as the fallback for builds without a
// resolvable client id. The Persian reason still reaches the user
// on the client's next connect attempt inside the window, through
// the Phase 2 gate's AUTH_FAILED reason. KillOpenVPNSession's
// second return value therefore reports reason delivery honestly:
// it is false for every established-session kill on this OpenVPN
// version, never a fabricated success.

// OvpnReasonEmergencyExhausted is the mid-window edge reason: the
// client HAD emergency volume and it ran out while connected.
// Ali's order (2026-12-07): it carries the SAME text as the auth
// gate's OvpnReasonEmergency — one «emergency volume is finished»
// message with the renewal contact, whichever path delivers it.
const OvpnReasonEmergencyExhausted = "حجم اضطراری شما تموم شده است؛ برای تمدید: @AliPW2"

// OpenVPNSessionDirective is the panel's current order for one live
// session: the speed that applies to it now (Mbps, 0 = unlimited /
// clear shaping) and, when Disconnect is set, the order to drop it
// with Reason as the best-effort client-facing text.
type OpenVPNSessionDirective struct {
	SpeedMbps  int
	Disconnect bool
	Reason     string
}

// evaluateSessionDirective is the pure Phase 3 decision. The two
// in-window disconnect cases are still selected by the client's
// emergency QUOTA (never had volume vs granted pool spent), but
// since Ali's 2026-12-07 order both constants carry the SAME
// «emergency volume is finished» text, so the delivered message is
// identical either way. A third case sits outside the
// window: normalEmpty (OpenVPNNormalPoolEmpty — emergency switch
// on, normal total 0) means the session's client has no normal
// pool to be running on at all, so it is dropped with the plain
// exhausted reason whenever it is found outside its window.
func evaluateSessionDirective(inWindow bool, emergencyQuota, emergencyRemaining int64, normalEmpty bool, speedNormal, speedEmergency int) OpenVPNSessionDirective {
	d := OpenVPNSessionDirective{SpeedMbps: speedNormal}
	if !inWindow {
		if normalEmpty {
			d.Disconnect = true
			d.Reason = OvpnReasonExhausted
		}
		return d
	}
	d.SpeedMbps = speedEmergency
	if emergencyRemaining > 0 {
		return d
	}
	d.Disconnect = true
	if emergencyQuota > 0 {
		d.Reason = OvpnReasonEmergencyExhausted
	} else {
		d.Reason = OvpnReasonEmergency
	}
	return d
}

// SessionDirective resolves the live directive for one session of
// one inbound from the session CLIENT's current effective window,
// the inbound's speeds and the client's traffic row. Because the
// directive is re-evaluated from the current instant on every
// enforcer tick / hook refresh, a session that connected BEFORE its
// client's window started is judged in-window the moment the window
// opens — there is no grandfathering (Ali's hard requirement,
// 2026-12-06).
func SessionDirective(inbound *model.Inbound, email string) OpenVPNSessionDirective {
	w, loc := ResolveEmergencyWindowForClient(email)
	normal, emergency := ResolveOpenVPNSpeeds(inbound)
	var quota, remaining int64
	var normalEmpty bool
	var inboundSvc InboundService
	if traffic, err := inboundSvc.GetClientTrafficByEmail(email); err == nil && traffic != nil {
		quota = traffic.EmergencyQuotaBytes
		remaining = traffic.EmergencyRemainingBytes()
		// The window-end cut for a configured-empty normal pool
		// judges through the SAME predicate as the connect gate
		// (OpenVPNNormalPoolEmpty), fed by the client's switch.
		var clientSvc ClientService
		if rec, err := clientSvc.GetRecordByEmail(nil, email); err == nil && rec != nil {
			normalEmpty = OpenVPNNormalPoolEmpty(rec.EmergencyEnabled, traffic.Total)
		}
	}
	return evaluateSessionDirective(w.Contains(time.Now(), loc), quota, remaining, normalEmpty, normal, emergency)
}

// OpenVPNSessionDirectiveFor is SessionDirective for a caller that
// knows only the inbound id (the hook endpoint). A missing inbound
// resolves against the global defaults.
func OpenVPNSessionDirectiveFor(inboundId int, email string) OpenVPNSessionDirective {
	var inboundSvc InboundService
	if ib, err := inboundSvc.GetInbound(inboundId); err == nil && ib != nil {
		return SessionDirective(ib, email)
	}
	return SessionDirective(nil, email)
}

// --- management-interface kill -------------------------------------------------

// openvpnMgmtCommandRunner sends one command to one inbound's
// management interface and returns its reply lines. A variable so
// tests can substitute a recorded peer.
var openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", openvpnMgmtPort(inboundId)), 3*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	// One greeting line precedes the command channel (see the status
	// runner in openvpn.go).
	if _, err := r.ReadString('\n'); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintf(conn, "%s\n", command); err != nil {
		return "", err
	}
	var sb strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			// A kill closes the management reply after its SUCCESS
			// line; a read error after content is not a failure.
			if sb.Len() > 0 {
				break
			}
			return "", err
		}
		sb.WriteString(line)
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "END" || strings.HasPrefix(trimmed, "SUCCESS") || strings.HasPrefix(trimmed, "ERROR") {
			break
		}
	}
	return sb.String(), nil
}

// parseOpenVPNStatus3ClientIDs parses the management interface's
// `status 3` reply (tab-separated, with a HEADER row naming the
// columns) into common name -> client id — the CID `client-kill`
// addresses. Pure.
func parseOpenVPNStatus3ClientIDs(out string) map[string]int {
	res := map[string]int{}
	var cols map[string]int
	for _, line := range strings.Split(out, "\n") {
		parts := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(parts) < 2 {
			continue
		}
		switch {
		case parts[0] == "HEADER" && parts[1] == "CLIENT_LIST":
			// The HEADER line carries an extra leading marker, so
			// its names are indexed from parts[1:] to align with
			// the data rows (which start at the common name).
			cols = map[string]int{}
			for i, name := range parts[1:] {
				cols[name] = i
			}
		case parts[0] == "CLIENT_LIST" && cols != nil:
			ci, ok1 := cols["Client ID"]
			ni, ok2 := cols["Common Name"]
			if ok1 && ok2 && ci < len(parts) && ni < len(parts) {
				if id, err := strconv.Atoi(parts[ci]); err == nil {
					res[parts[ni]] = id
				}
			}
		}
	}
	return res
}

// KillOpenVPNSession drops one live session through the daemon's
// management interface: it resolves the session's client id from
// `status 3` and sends `client-kill <cid> HALT` (immediate, clean
// client exit), falling back to the plain `kill <cn>` every build
// accepts. The reason is accepted for logging/symmetry with the
// gate reasons but CANNOT be delivered to an established session —
// see the family comment above; reasonDelivered is always false
// here and reports exactly that.
func KillOpenVPNSession(inboundId int, commonName, reason string) (killed bool, reasonDelivered bool) {
	if out, err := openvpnMgmtCommandRunner(inboundId, "status 3"); err == nil {
		if cid, ok := parseOpenVPNStatus3ClientIDs(out)[commonName]; ok {
			if out2, err := openvpnMgmtCommandRunner(inboundId, fmt.Sprintf("client-kill %d HALT", cid)); err == nil && strings.Contains(out2, "SUCCESS") {
				return true, false
			}
		}
	}
	out, err := openvpnMgmtCommandRunner(inboundId, "kill "+commonName)
	if err == nil && strings.Contains(out, "SUCCESS") {
		return true, false
	}
	if err != nil {
		logger.Warning("openvpn enforcer: management kill failed for inbound", inboundId, "client", commonName, ":", err)
	} else {
		logger.Warning("openvpn enforcer: management kill refused for inbound", inboundId, "client", commonName, ":", strings.TrimSpace(out))
	}
	return false, false
}

// --- the enforcer pass (panel-local lane) --------------------------------------

// EnforceOpenVPNWindowEdges is one enforcer tick for the
// PANEL-LOCAL lane: for every local OpenVPN inbound it walks the
// live registry sessions, kills the ones the directive condemns
// (window entered / emergency pool spent, no emergency volume) and
// reconciles the tun interface's tc shaping to the survivors'
// applicable speeds. Node-lane sessions are deliberately NOT acted
// on here — the panel cannot reach a node's management interface or
// tc; their directives ride the hook refresh channel instead (see
// the hook controller).
func (s *OpenVPNService) EnforceOpenVPNWindowEdges() {
	set, _, _, err := loadDaemonInbounds(model.OpenVPN)
	if err != nil {
		logger.Warning("openvpn enforcer: load failed:", err)
		return
	}
	for _, ib := range set {
		sessions, err := ListOpenVPNSessions(ib.Id)
		if err != nil {
			logger.Warning("openvpn enforcer: session list failed for inbound", ib.Id, ":", err)
			continue
		}
		desired := map[string]int{}
		for _, sess := range sessions {
			if sess.NodeId != 0 {
				continue // node lane: the hook directive channel governs
			}
			d := SessionDirective(ib, sess.Email)
			if d.Disconnect {
				killed, withReason := KillOpenVPNSession(ib.Id, sess.Email, d.Reason)
				logger.Infof("openvpn enforcer: window-edge disconnect inbound %d client %s (killed=%v, reason delivered=%v): %s",
					ib.Id, sess.Email, killed, withReason, d.Reason)
				if killed {
					RecordOpenVPNSessionDisconnect(ib.Id, sess.Email, sess.VirtualIP)
				}
				continue
			}
			if d.SpeedMbps > 0 && sess.VirtualIP != "" {
				desired[sess.VirtualIP] = d.SpeedMbps
			}
		}
		ReconcileOvpnTC(OpenVPNTunInterface(ib), desired)
	}
}
