package service

import (
	"strings"
	"testing"
)

// --- Phase 3: directive evaluation ----------------------------------------------

func TestEvaluateSessionDirective(t *testing.T) {
	cases := []struct {
		name        string
		inWindow    bool
		quota       int64
		remaining   int64
		normalEmpty bool
		wantSpeed   int
		wantDrop    bool
		wantReason  string
	}{
		{"outside window: normal speed, never dropped", false, 0, 0, false, 8, false, ""},
		{"outside window with volume: normal speed", false, 100, 50, false, 8, false, ""},
		{"outside window, normal pool empty by configuration: dropped with the exhausted reason", false, 100, 50, true, 8, true, OvpnReasonExhausted},
		{"outside window, normal empty and no emergency volume: still the exhausted reason", false, 0, 0, true, 8, true, OvpnReasonExhausted},
		{"in window with volume: emergency speed, survives", true, 100, 50, false, 2, false, ""},
		{"in window, normal empty but emergency volume present: survives on the emergency pool", true, 100, 50, true, 2, false, ""},
		{"in window, never had volume: dropped with the gate reason", true, 0, 0, false, 2, true, OvpnReasonEmergency},
		{"in window, pool spent mid-window: dropped with the exhausted reason", true, 100, 0, false, 2, true, OvpnReasonEmergencyExhausted},
		{"in window, negative remaining counts as spent", true, 100, -5, false, 2, true, OvpnReasonEmergencyExhausted},
	}
	for _, tc := range cases {
		d := evaluateSessionDirective(tc.inWindow, tc.quota, tc.remaining, tc.normalEmpty, 8, 2)
		if d.SpeedMbps != tc.wantSpeed || d.Disconnect != tc.wantDrop || d.Reason != tc.wantReason {
			t.Errorf("%s: directive = %+v, want speed=%d drop=%v reason=%q",
				tc.name, d, tc.wantSpeed, tc.wantDrop, tc.wantReason)
		}
	}
	if OvpnReasonEmergencyExhausted != "حجم اضطراری شما تموم شده است؛ برای تمدید: @AliPW2" {
		t.Errorf("exhausted reason drifted: %q", OvpnReasonEmergencyExhausted)
	}
	// Ali's order (2026-12-07): the gate and the enforcer deliver
	// the SAME emergency-finished text — never two variants.
	if OvpnReasonEmergency != OvpnReasonEmergencyExhausted {
		t.Errorf("emergency reasons diverged: gate %q vs enforcer %q", OvpnReasonEmergency, OvpnReasonEmergencyExhausted)
	}
}

// --- Phase 3: management kill -----------------------------------------------------

// Recorded `status 3` reply (OpenVPN 2.6.19 shape): tab-separated,
// HEADER names the columns, Client ID is NOT the Peer ID column.
const testStatus3 = "HEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tVirtual IPv6 Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\tPeer ID\tData Channel Cipher\n" +
	"CLIENT_LIST\tuser@test\t203.0.113.7:51234\t10.80.7.2\t\t1475\t3209\t2026-12-06 09:59:00\t1796558340\tuser@test\t3\t0\tAES-256-GCM\n" +
	"HEADER\tROUTING_TABLE\tVirtual Address\tCommon Name\tReal Address\tLast Ref\tLast Ref (time_t)\n" +
	"ROUTING_TABLE\t10.80.7.2\tuser@test\t203.0.113.7:51234\t2026-12-06 10:00:00\t1796558400\n" +
	"GLOBAL_STATS\tMax bcast/mcast queue length\t0\n" +
	"END\n"

func TestParseOpenVPNStatus3ClientIDs(t *testing.T) {
	ids := parseOpenVPNStatus3ClientIDs(testStatus3)
	if ids["user@test"] != 3 {
		t.Fatalf("client ids = %v, want user@test -> 3 (the Client ID column, not Peer ID)", ids)
	}
}

func TestKillOpenVPNSessionReasonForms(t *testing.T) {
	var sent []string
	old := openvpnMgmtCommandRunner
	defer func() { openvpnMgmtCommandRunner = old }()

	// The HALT path: status 3 resolves the CID, client-kill HALT
	// drops the session. The Persian reason can NOT ride an
	// established-session kill (see the family comment), so
	// delivery must report false — never a fabricated success.
	openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
		sent = append(sent, command)
		if command == "status 3" {
			return testStatus3, nil
		}
		return "SUCCESS: client-kill command succeeded", nil
	}
	killed, delivered := KillOpenVPNSession(7, "user@test", OvpnReasonEmergency)
	if !killed || delivered {
		t.Fatalf("HALT kill = killed %v delivered %v, want killed only", killed, delivered)
	}
	if len(sent) != 2 || sent[1] != "client-kill 3 HALT" {
		t.Fatalf("commands = %v", sent)
	}

	// client-kill refused (stale CID): the plain kill follows.
	sent = nil
	openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
		sent = append(sent, command)
		switch {
		case command == "status 3":
			return testStatus3, nil
		case strings.HasPrefix(command, "client-kill"):
			return "ERROR: client-kill command failed", nil
		}
		return "SUCCESS: kill = 1", nil
	}
	killed, delivered = KillOpenVPNSession(7, "user@test", OvpnReasonEmergencyExhausted)
	if !killed || delivered {
		t.Fatalf("fallback kill = killed %v delivered %v, want killed only", killed, delivered)
	}
	if len(sent) != 3 || sent[2] != "kill user@test" {
		t.Fatalf("commands = %v", sent)
	}

	// Unknown client (no status row): straight to the plain kill,
	// whose refusal reports failure.
	sent = nil
	openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
		sent = append(sent, command)
		if command == "status 3" {
			return testStatus3, nil
		}
		return "ERROR: no such client", nil
	}
	killed, _ = KillOpenVPNSession(7, "ghost@test", "")
	if killed {
		t.Fatal("refused kill reported as killed")
	}
	if len(sent) != 2 || sent[1] != "kill ghost@test" {
		t.Fatalf("commands = %v", sent)
	}
}
