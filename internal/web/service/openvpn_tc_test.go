package service

import (
	"strings"
	"testing"
)

// --- Phase 3: tc state parsing -------------------------------------------------

const testTCClassShow = `class htb 1:999 root rate 10Gbit ceil 10Gbit burst 0b cburst 0b
class htb 1:2 parent 1: leaf 2: prio 0 rate 8000Kbit ceil 8000Kbit burst 1600b cburst 1600b
class htb 1:5 parent 1: leaf 5: prio 0 rate 2Mbit ceil 2Mbit burst 1600b cburst 1600b
`

const testTCIngressShow = `filter parent ffff: protocol ip pref 2 u32 chain 0
filter parent ffff: protocol ip pref 2 u32 chain 0 fh 802: ht divisor 1
filter parent ffff: protocol ip pref 2 u32 chain 0 fh 802::800 order 2048 key ht 802 bkt 0 flowid :2 not_in_hw
  match 0a500202/ffffffff at 12
        police 0x1000002 rate 8000Kbit burst 100000b mtu 2Kb action drop overhead 0b
        ref 1 bind 1
filter parent ffff: protocol ip pref 5 u32 chain 0
filter parent ffff: protocol ip pref 5 u32 chain 0 fh 801: ht divisor 1
filter parent ffff: protocol ip pref 5 u32 chain 0 fh 801::800 order 2048 key ht 801 bkt 0 flowid :5 not_in_hw
  match 0a500205/ffffffff at 12
        police 0x1000005 rate 2Mbit burst 25000b mtu 2Kb action drop overhead 0b
        ref 1 bind 1
`

func TestParseOvpnTCState(t *testing.T) {
	classes := parseOvpnTCClasses(testTCClassShow)
	if classes[999] != 10_000_000 || classes[2] != 8000 || classes[5] != 2000 {
		t.Fatalf("classes = %v", classes)
	}
	ing := parseOvpnTCIngress(testTCIngressShow)
	if ing[2] != 8000 || ing[5] != 2000 {
		t.Fatalf("ingress = %v", ing)
	}
	_, ingCounts := parseOvpnTCFilterStats(testTCIngressShow, true)
	if ingCounts[2] != 1 || ingCounts[5] != 1 {
		t.Fatalf("ingress counts = %v, want one filter per pref", ingCounts)
	}
	if got, ok := parseTCRateKbit("8000Kbit"); !ok || got != 8000 {
		t.Fatalf("rate parse = %d,%v", got, ok)
	}
	if got, ok := parseTCRateKbit("1Gbit"); !ok || got != 1_000_000 {
		t.Fatalf("rate parse gbit = %d,%v", got, ok)
	}
}

// --- Phase 3: tc planner ---------------------------------------------------------

func joinCmds(cmds [][]string) string {
	var parts []string
	for _, c := range cmds {
		parts = append(parts, strings.Join(c, " "))
	}
	return strings.Join(parts, "\n")
}

func TestPlanOvpnTCFreshInterface(t *testing.T) {
	cur := ovpnTCState{Classes: map[int]int{}, Ingress: map[int]int{}}
	cmds := planOvpnTC("tun0", cur, map[string]int{"10.80.7.2": 8})
	got := joinCmds(cmds)
	for _, want := range []string{
		"qdisc add dev tun0 root handle 1: htb default 999",
		"class add dev tun0 parent 1: classid 1:999",
		"qdisc add dev tun0 handle ffff: ingress",
		"class add dev tun0 parent 1: classid 1:2 htb rate 8000kbit ceil 8000kbit",
		"filter add dev tun0 parent 1: protocol ip prio 2 u32 match ip dst 10.80.7.2/32 flowid 1:2",
		"filter add dev tun0 parent ffff: protocol ip prio 2 u32 match ip src 10.80.7.2/32 police rate 8000kbit",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan missing %q:\n%s", want, got)
		}
	}
}

func TestPlanOvpnTCRateChangeAndRemoval(t *testing.T) {
	cur := ovpnTCState{
		RootPresent: true, IngressPresent: true,
		Classes:      map[int]int{999: 10_000_000, 2: 8000, 5: 2000},
		Ingress:      map[int]int{2: 8000, 5: 2000},
		EgressCount:  map[int]int{2: 1, 5: 1},
		IngressCount: map[int]int{2: 1, 5: 1},
	}
	// .2 drops 8 -> 2 Mbps; .5's session is gone entirely.
	cmds := planOvpnTC("tun0", cur, map[string]int{"10.80.7.2": 2})
	got := joinCmds(cmds)
	if !strings.Contains(got, "class change dev tun0 parent 1: classid 1:2 htb rate 2000kbit ceil 2000kbit") {
		t.Errorf("rate change missing:\n%s", got)
	}
	// The policer carries its rate in the filter itself, and a
	// handle-less u32 replace would APPEND: the rate change must be
	// a del+add pair, and the healthy egress filter stays untouched.
	if !strings.Contains(got, "filter del dev tun0 parent ffff: prio 2") ||
		!strings.Contains(got, "filter add dev tun0 parent ffff: protocol ip prio 2 u32 match ip src 10.80.7.2/32 police rate 2000kbit") {
		t.Errorf("ingress rate change is not del+add:\n%s", got)
	}
	if strings.Contains(got, "filter add dev tun0 parent 1:") || strings.Contains(got, "filter del dev tun0 parent 1: prio 2") {
		t.Errorf("healthy egress filter was touched:\n%s", got)
	}
	for _, want := range []string{
		"filter del dev tun0 parent 1: prio 5",
		"filter del dev tun0 parent ffff: prio 5",
		"class del dev tun0 classid 1:5",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("removal missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "class del dev tun0 classid 1:999") || strings.Contains(got, "qdisc add") {
		t.Errorf("plan disturbed the root/default class:\n%s", got)
	}
}

func TestPlanOvpnTCSteadyStateIsMinimal(t *testing.T) {
	cur := ovpnTCState{
		RootPresent: true, IngressPresent: true,
		Classes:      map[int]int{999: 10_000_000, 2: 8000},
		Ingress:      map[int]int{2: 8000},
		EgressCount:  map[int]int{2: 1},
		IngressCount: map[int]int{2: 1},
	}
	cmds := planOvpnTC("tun0", cur, map[string]int{"10.80.7.2": 8})
	if len(cmds) != 0 {
		t.Fatalf("steady-state plan = %d commands, want none:\n%s", len(cmds), joinCmds(cmds))
	}
}

func TestPlanOvpnTCHealsStackedFilters(t *testing.T) {
	// The rig-proven failure mode: handle-less u32 replaces stacked
	// several policers on one pref. Even at the RIGHT rate, a count
	// other than one must be healed with del+add.
	cur := ovpnTCState{
		RootPresent: true, IngressPresent: true,
		Classes:      map[int]int{999: 10_000_000, 2: 8000},
		Ingress:      map[int]int{2: 8000},
		EgressCount:  map[int]int{2: 2},
		IngressCount: map[int]int{2: 3},
	}
	cmds := planOvpnTC("tun0", cur, map[string]int{"10.80.7.2": 8})
	got := joinCmds(cmds)
	if !strings.Contains(got, "filter del dev tun0 parent ffff: prio 2") ||
		!strings.Contains(got, "filter add dev tun0 parent ffff: protocol ip prio 2 u32 match ip src 10.80.7.2/32 police rate 8000kbit") {
		t.Errorf("stacked ingress filters not healed:\n%s", got)
	}
	if !strings.Contains(got, "filter del dev tun0 parent 1: prio 2") ||
		!strings.Contains(got, "filter add dev tun0 parent 1: protocol ip prio 2 u32 match ip dst 10.80.7.2/32 flowid 1:2") {
		t.Errorf("stacked egress filters not healed:\n%s", got)
	}
}

func TestPlanOvpnTCUnlimitedRemovesShaping(t *testing.T) {
	cur := ovpnTCState{
		RootPresent: true, IngressPresent: true,
		Classes: map[int]int{999: 10_000_000, 2: 8000},
		Ingress: map[int]int{2: 8000},
	}
	// Speed set to 0 (unlimited): the caller passes an empty desired
	// set and the session's shaping must be torn down.
	cmds := planOvpnTC("tun0", cur, map[string]int{})
	got := joinCmds(cmds)
	if !strings.Contains(got, "class del dev tun0 classid 1:2") {
		t.Errorf("unlimited session kept its class:\n%s", got)
	}
}

func TestReconcileOvpnTCExecutesPlan(t *testing.T) {
	var ran [][]string
	old := ovpnTCRun
	ovpnTCRun = func(args ...string) (string, error) {
		ran = append(ran, args)
		switch {
		case len(args) >= 2 && args[0] == "class" && args[1] == "show":
			return testTCClassShow, nil
		case len(args) >= 2 && args[0] == "filter" && args[1] == "show":
			return testTCIngressShow, nil
		}
		return "", nil
	}
	defer func() { ovpnTCRun = old }()
	ReconcileOvpnTC("tun0", map[string]int{"10.80.7.2": 8, "10.80.7.5": 2})
	// Recorded state already matches the desired set exactly (one
	// filter per pref at the right rates): no writes at all.
	for _, c := range ran {
		joined := strings.Join(c, " ")
		if strings.Contains(joined, "add") || strings.Contains(joined, "del") || strings.Contains(joined, "change") {
			t.Errorf("unexpected mutating command in steady state: %s", joined)
		}
	}
}
