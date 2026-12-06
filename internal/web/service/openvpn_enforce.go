package service

import (
	"bufio"
	"fmt"
	"net"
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
// simply attributes their traffic to the normal pool again.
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
// The disconnect is mandatory; delivering the Persian reason to the
// client app on an edge kill is best-effort — the management
// interface's plain `kill` carries no text, so KillOpenVPNSession
// first tries the reason-carrying form and reports honestly whether
// the reason went out with the kill.

// OvpnReasonEmergencyExhausted is the mid-window edge reason: the
// client HAD emergency volume and it ran out while connected.
const OvpnReasonEmergencyExhausted = "حجم اضطراری شما به پایان رسیده است"

// OpenVPNSessionDirective is the panel's current order for one live
// session: the speed that applies to it now (Mbps, 0 = unlimited /
// clear shaping) and, when Disconnect is set, the order to drop it
// with Reason as the best-effort client-facing text.
type OpenVPNSessionDirective struct {
	SpeedMbps  int
	Disconnect bool
	Reason     string
}

// evaluateSessionDirective is the pure Phase 3 decision. The reason
// distinguishes the two disconnect cases by the client's emergency
// QUOTA: a client who never had emergency volume gets the
// window-start reason («در ساعات اضطراری نیاز به حجم اضطراری
// دارید», the Phase 2 gate's text); a client whose granted pool is
// spent gets the exhausted reason.
func evaluateSessionDirective(inWindow bool, emergencyQuota, emergencyRemaining int64, speedNormal, speedEmergency int) OpenVPNSessionDirective {
	d := OpenVPNSessionDirective{SpeedMbps: speedNormal}
	if !inWindow {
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
// one inbound from the current window, speeds and the client's
// traffic row.
func SessionDirective(inbound *model.Inbound, email string) OpenVPNSessionDirective {
	w, loc := ResolveEmergencyWindow(inbound)
	normal, emergency := ResolveOpenVPNSpeeds(inbound)
	var quota, remaining int64
	var inboundSvc InboundService
	if traffic, err := inboundSvc.GetClientTrafficByEmail(email); err == nil && traffic != nil {
		quota = traffic.EmergencyQuotaBytes
		remaining = traffic.EmergencyRemainingBytes()
	}
	return evaluateSessionDirective(w.Contains(time.Now(), loc), quota, remaining, normal, emergency)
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
		if strings.HasPrefix(trimmed, "SUCCESS") || strings.HasPrefix(trimmed, "ERROR") {
			break
		}
	}
	return sb.String(), nil
}

// KillOpenVPNSession drops one live session through the daemon's
// management interface. When a reason is given it first attempts the
// reason-carrying kill form (`client-kill <cn> <reason>`, understood
// by OpenVPN builds whose management interface accepts it) and falls
// back to the plain `kill <cn>` every build accepts. The second
// return value reports whether the reason was accepted with the
// kill — false means the client app shows only its generic
// disconnect, never a fabricated message.
func KillOpenVPNSession(inboundId int, commonName, reason string) (killed bool, reasonDelivered bool) {
	if reason != "" {
		if out, err := openvpnMgmtCommandRunner(inboundId, "client-kill "+commonName+" "+reason); err == nil && strings.Contains(out, "SUCCESS") {
			return true, true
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
