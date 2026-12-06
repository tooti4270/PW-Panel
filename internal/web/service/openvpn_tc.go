package service

import (
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// OpenVPN per-client speed shaping (Phase 3) — OpenVPN itself has no
// per-client rate limit, so the rate is enforced with tc on the host
// running the daemon, keyed by the client's virtual IP on the tun
// interface:
//
//   - download (daemon → client): an HTB root qdisc on the tun
//     device with one class per shaped virtual IP (class minor = the
//     IP's last octet, unique inside the inbound's /24) plus a u32
//     filter matching ip dst; an unshaped default class (1:999)
//     carries everything else at line rate;
//   - upload (client → daemon): an ingress qdisc whose u32 filters
//     match ip src and police at the same rate.
//
// There is no pre-existing tc machinery in the panel (§10's speed
// limits are xray/sing-box core limits, not tc), so this file is the
// lane's own. Application is RECONCILIATION, not event bookkeeping:
// ReconcileOvpnTC reads the interface's live class/filter state,
// diffs it against the desired {virtual IP → Mbps} set derived from
// the live session registry, and issues only the delta commands.
// That makes every application idempotent, self-healing after a
// daemon restart (a restarted daemon recreates its tun device, which
// destroys the old qdiscs — the next reconcile rebuilds exactly the
// live set), and orphan-free (a class whose session is gone is
// deleted). The node agent carries a mirror of this planner.

// ovpnTCDefaultClassMinor is the HTB minor of the unshaped default
// class; client last octets are 2..254 so it can never collide.
const ovpnTCDefaultClassMinor = 999

// ovpnTCState is the parsed live tc state of one interface.
type ovpnTCState struct {
	RootPresent    bool
	IngressPresent bool
	Classes        map[int]int // HTB class minor -> rate kbit (egress)
	Ingress        map[int]int // ingress filter pref -> police rate kbit
	EgressCount    map[int]int // egress filter pref -> number of u32 filters
	IngressCount   map[int]int // ingress filter pref -> number of u32 filters
}

// parseTCRateKbit converts a tc rate token ("8000Kbit", "2Mbit",
// "1Gbit", "1000bit") to kbit/s.
func parseTCRateKbit(tok string) (int, bool) {
	tok = strings.TrimSpace(tok)
	low := strings.ToLower(tok)
	var mult float64
	var num string
	switch {
	case strings.HasSuffix(low, "gbit"):
		mult, num = 1_000_000, tok[:len(tok)-4]
	case strings.HasSuffix(low, "mbit"):
		mult, num = 1_000, tok[:len(tok)-4]
	case strings.HasSuffix(low, "kbit"):
		mult, num = 1, tok[:len(tok)-4]
	case strings.HasSuffix(low, "bit"):
		mult, num = 0.001, tok[:len(tok)-3]
	default:
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil {
		return 0, false
	}
	return int(f * mult), true
}

// parseOvpnTCClasses parses `tc class show dev <iface>` output into
// minor -> rate kbit. Non-HTB lines are ignored.
func parseOvpnTCClasses(out string) map[int]int {
	res := map[int]int{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "class" || fields[1] != "htb" {
			continue
		}
		// fields[2] is "1:<minor>".
		parts := strings.Split(fields[2], ":")
		if len(parts) != 2 {
			continue
		}
		minor, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		for i, f := range fields {
			if f == "rate" && i+1 < len(fields) {
				if kbit, ok := parseTCRateKbit(fields[i+1]); ok {
					res[minor] = kbit
				}
				break
			}
		}
	}
	return res
}

// parseOvpnTCIngress parses `tc filter show dev <iface> parent
// ffff:` output into pref -> police rate kbit. A filter block starts
// with "filter ... pref <n> ..." and its police line ("... police
// 0x1 rate 2000Kbit burst ...") follows within the block.
func parseOvpnTCIngress(out string) map[int]int {
	rates, _ := parseOvpnTCFilterStats(out, true)
	return rates
}

// parseOvpnTCFilterStats walks one `tc filter show` output and
// returns, per filter pref, the shaped rate (ingress only: the
// police rate) and the NUMBER of concrete u32 filters. The count
// matters because a u32 `filter replace` without an explicit handle
// APPENDS a new filter instead of replacing (proven on the staging
// rig: three policers stacked on one pref), so the planner must
// know when a pref carries duplicates and heal it with del+add.
// Ingress blocks are counted by their police line, egress blocks by
// their match line — each concrete filter has exactly one of those.
func parseOvpnTCFilterStats(out string, ingress bool) (rates map[int]int, counts map[int]int) {
	rates = map[int]int{}
	counts = map[int]int{}
	pref := -1
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "filter" {
			// A new block header resets the pref only when it names
			// one; the fh continuation lines of the SAME filter also
			// start with "filter" and repeat the pref, so re-reading
			// it is harmless.
			for i, f := range fields {
				if f == "pref" && i+1 < len(fields) {
					if p, err := strconv.Atoi(fields[i+1]); err == nil {
						pref = p
					}
				}
			}
			continue
		}
		if pref < 0 {
			continue
		}
		for i, f := range fields {
			if ingress && f == "police" {
				counts[pref]++
				// The rate follows somewhere after "police 0x<id>".
				for j := i + 1; j+1 < len(fields); j++ {
					if fields[j] == "rate" {
						if kbit, ok := parseTCRateKbit(fields[j+1]); ok {
							rates[pref] = kbit
						}
						break
					}
				}
				break
			}
			if !ingress && f == "match" {
				counts[pref]++
				break
			}
		}
	}
	return rates, counts
}

// ovpnTCBurstBytes is the policer burst for a rate: ~100ms of the
// rate, floored at 16 KiB so low rates still pass a few full-size
// packets per window.
func ovpnTCBurstBytes(rateKbit int) int {
	b := rateKbit * 1000 / 8 / 10
	if b < 16384 {
		b = 16384
	}
	return b
}

// ovpnTCMinor is the class/filter id of one virtual IP: its last
// octet (unique inside the inbound's /24).
func ovpnTCMinor(vip string) (int, bool) {
	ip := net.ParseIP(vip)
	if ip == nil || ip.To4() == nil {
		return 0, false
	}
	return int(ip.To4()[3]), true
}

// planOvpnTC diffs the live state against the desired shaped set
// ({virtual IP -> Mbps > 0}) and returns the tc argv vectors (each
// starting with the subcommand, e.g. ["class","add",...]) that bring
// the interface to the desired state. Pure — the command
// construction the unit tests pin. Sessions absent from desired (or
// present at 0, which callers filter out) lose their class and
// filters; other sessions' entries are only touched when their rate
// actually changed (the filters are re-issued with `replace`, which
// is idempotent, so a class whose filter was lost externally heals).
func planOvpnTC(iface string, cur ovpnTCState, desired map[string]int) [][]string {
	var cmds [][]string
	want := map[int]int{}      // minor -> kbit
	wantIP := map[int]string{} // minor -> vip
	for vip, mbps := range desired {
		if mbps <= 0 {
			continue
		}
		minor, ok := ovpnTCMinor(vip)
		if !ok {
			continue
		}
		want[minor] = mbps * 1000
		wantIP[minor] = vip
	}
	if !cur.RootPresent {
		cmds = append(cmds, []string{"qdisc", "add", "dev", iface, "root", "handle", "1:", "htb", "default", strconv.Itoa(ovpnTCDefaultClassMinor)})
		cmds = append(cmds, []string{"class", "add", "dev", iface, "parent", "1:", "classid", "1:999", "htb", "rate", "10000000kbit", "ceil", "10000000kbit"})
	}
	if !cur.IngressPresent {
		cmds = append(cmds, []string{"qdisc", "add", "dev", iface, "handle", "ffff:", "ingress"})
	}
	minors := make([]int, 0, len(want))
	for minor := range want {
		minors = append(minors, minor)
	}
	sort.Ints(minors)
	for _, minor := range minors {
		kbit := want[minor]
		vip := wantIP[minor]
		rate := fmt.Sprintf("%dkbit", kbit)
		classid := fmt.Sprintf("1:%d", minor)
		if curRate, exists := cur.Classes[minor]; !exists {
			cmds = append(cmds, []string{"class", "add", "dev", iface, "parent", "1:", "classid", classid, "htb", "rate", rate, "ceil", rate})
		} else if curRate != kbit {
			cmds = append(cmds, []string{"class", "change", "dev", iface, "parent", "1:", "classid", classid, "htb", "rate", rate, "ceil", rate})
		}
		// Egress filter: it only POINTS at the class (the class
		// carries the rate), so a single healthy filter needs no
		// action at all; a missing one is added, duplicates (stacked
		// by handle-less replaces in older builds) are healed.
		switch cur.EgressCount[minor] {
		case 1:
			// healthy: nothing to do
		case 0:
			cmds = append(cmds, []string{"filter", "add", "dev", iface, "parent", "1:", "protocol", "ip", "prio", strconv.Itoa(minor), "u32", "match", "ip", "dst", vip + "/32", "flowid", classid})
		default:
			cmds = append(cmds, []string{"filter", "del", "dev", iface, "parent", "1:", "prio", strconv.Itoa(minor)})
			cmds = append(cmds, []string{"filter", "add", "dev", iface, "parent", "1:", "protocol", "ip", "prio", strconv.Itoa(minor), "u32", "match", "ip", "dst", vip + "/32", "flowid", classid})
		}
		// Ingress policer: the filter itself carries the rate, and a
		// handle-less u32 replace APPENDS instead of replacing — so
		// any state other than exactly one filter at the wanted rate
		// is rebuilt with del+add.
		if cur.IngressCount[minor] != 1 || cur.Ingress[minor] != kbit {
			if cur.IngressCount[minor] > 0 {
				cmds = append(cmds, []string{"filter", "del", "dev", iface, "parent", "ffff:", "prio", strconv.Itoa(minor)})
			}
			cmds = append(cmds, []string{"filter", "add", "dev", iface, "parent", "ffff:", "protocol", "ip", "prio", strconv.Itoa(minor), "u32", "match", "ip", "src", vip + "/32", "police", "rate", rate, "burst", strconv.Itoa(ovpnTCBurstBytes(kbit)), "drop"})
		}
	}
	// Removals: classes/filters whose session is no longer shaped.
	staleSet := map[int]bool{}
	for minor := range cur.Classes {
		if minor == ovpnTCDefaultClassMinor {
			continue
		}
		if _, ok := want[minor]; !ok {
			staleSet[minor] = true
		}
	}
	for minor := range cur.Ingress {
		if _, ok := want[minor]; !ok {
			staleSet[minor] = true
		}
	}
	for minor := range cur.EgressCount {
		if _, ok := want[minor]; !ok {
			staleSet[minor] = true
		}
	}
	for minor := range cur.IngressCount {
		if _, ok := want[minor]; !ok {
			staleSet[minor] = true
		}
	}
	var stale []int
	for minor := range staleSet {
		stale = append(stale, minor)
	}
	sort.Ints(stale)
	for _, minor := range stale {
		cmds = append(cmds, []string{"filter", "del", "dev", iface, "parent", "1:", "prio", strconv.Itoa(minor)})
		cmds = append(cmds, []string{"filter", "del", "dev", iface, "parent", "ffff:", "prio", strconv.Itoa(minor)})
		cmds = append(cmds, []string{"class", "del", "dev", iface, "classid", fmt.Sprintf("1:%d", minor)})
	}
	return cmds
}

// ovpnTCRun executes one tc invocation; a variable so tests can
// capture the plan instead of touching the host.
var ovpnTCRun = func(args ...string) (string, error) {
	out, err := exec.Command("tc", args...).CombinedOutput()
	return string(out), err
}

// readOvpnTCState snapshots one interface's live tc state. A missing
// qdisc (fresh tun device) reads as an empty state, not an error.
func readOvpnTCState(iface string) ovpnTCState {
	st := ovpnTCState{Classes: map[int]int{}, Ingress: map[int]int{}, EgressCount: map[int]int{}, IngressCount: map[int]int{}}
	if out, err := ovpnTCRun("class", "show", "dev", iface); err == nil {
		st.Classes = parseOvpnTCClasses(out)
		st.RootPresent = len(st.Classes) > 0
	}
	if out, err := ovpnTCRun("filter", "show", "dev", iface, "parent", "1:"); err == nil {
		_, st.EgressCount = parseOvpnTCFilterStats(out, false)
	}
	if out, err := ovpnTCRun("filter", "show", "dev", iface, "parent", "ffff:"); err == nil && strings.Contains(out, "filter") {
		st.IngressPresent = true
		st.Ingress, st.IngressCount = parseOvpnTCFilterStats(out, true)
	}
	return st
}

// ReconcileOvpnTC brings one tun interface's shaping to the desired
// set. Best-effort per command: a failed command is logged and the
// next reconcile (next enforcer tick) retries from the live state.
func ReconcileOvpnTC(iface string, desired map[string]int) {
	if iface == "" {
		return
	}
	cur := readOvpnTCState(iface)
	for _, args := range planOvpnTC(iface, cur, desired) {
		if out, err := ovpnTCRun(args...); err != nil {
			logger.Warning("openvpn tc: tc ", strings.Join(args, " "), " failed: ", err, " ", strings.TrimSpace(out))
		}
	}
}

// ovpnIfaceByServerIP finds the host interface that owns the given
// IPv4 address (the tunnel server address, subnet base + 1). A
// variable so tests can substitute the host's interface table.
var ovpnIfaceByServerIP = func(serverIP string) string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifc := range ifaces {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.String() == serverIP {
				return ifc.Name
			}
		}
	}
	return ""
}

// OpenVPNTunInterface resolves the tun interface of one inbound's
// daemon from its tunnel subnet: the interface holding the server
// address (subnet base + 1). Empty when the daemon is not up.
func OpenVPNTunInterface(inbound *model.Inbound) string {
	if inbound == nil {
		return ""
	}
	base := net.ParseIP(openvpnSubnet(inbound))
	if base == nil || base.To4() == nil {
		return ""
	}
	serverIP := base.To4()
	serverIP[3]++
	return ovpnIfaceByServerIP(serverIP.String())
}
