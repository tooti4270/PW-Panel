package service

import (
	"strings"
	"testing"
)

// --- Phase 3: directive evaluation ----------------------------------------------

func TestEvaluateSessionDirective(t *testing.T) {
	cases := []struct {
		name       string
		inWindow   bool
		quota      int64
		remaining  int64
		wantSpeed  int
		wantDrop   bool
		wantReason string
	}{
		{"outside window: normal speed, never dropped", false, 0, 0, 8, false, ""},
		{"outside window with volume: normal speed", false, 100, 50, 8, false, ""},
		{"in window with volume: emergency speed, survives", true, 100, 50, 2, false, ""},
		{"in window, never had volume: dropped with the gate reason", true, 0, 0, 2, true, OvpnReasonEmergency},
		{"in window, pool spent mid-window: dropped with the exhausted reason", true, 100, 0, 2, true, OvpnReasonEmergencyExhausted},
		{"in window, negative remaining counts as spent", true, 100, -5, 2, true, OvpnReasonEmergencyExhausted},
	}
	for _, tc := range cases {
		d := evaluateSessionDirective(tc.inWindow, tc.quota, tc.remaining, 8, 2)
		if d.SpeedMbps != tc.wantSpeed || d.Disconnect != tc.wantDrop || d.Reason != tc.wantReason {
			t.Errorf("%s: directive = %+v, want speed=%d drop=%v reason=%q",
				tc.name, d, tc.wantSpeed, tc.wantDrop, tc.wantReason)
		}
	}
	if OvpnReasonEmergencyExhausted != "حجم اضطراری شما به پایان رسیده است" {
		t.Errorf("exhausted reason drifted: %q", OvpnReasonEmergencyExhausted)
	}
}

// --- Phase 3: management kill -----------------------------------------------------

func TestKillOpenVPNSessionReasonForms(t *testing.T) {
	var sent []string
	old := openvpnMgmtCommandRunner
	defer func() { openvpnMgmtCommandRunner = old }()

	// A build that accepts the reason-carrying form: one command,
	// reason reported delivered.
	openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
		sent = append(sent, command)
		return "SUCCESS: client-kill issued", nil
	}
	killed, delivered := KillOpenVPNSession(7, "user@test", OvpnReasonEmergency)
	if !killed || !delivered {
		t.Fatalf("reason-form kill = killed %v delivered %v", killed, delivered)
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "client-kill user@test ") || !strings.Contains(sent[0], OvpnReasonEmergency) {
		t.Fatalf("commands = %v", sent)
	}

	// A build that refuses the reason form (unknown command): the
	// plain kill must follow, and the reason honestly reported as
	// NOT delivered.
	sent = nil
	openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
		sent = append(sent, command)
		if strings.HasPrefix(command, "client-kill") {
			return "ERROR: unknown command", nil
		}
		return "SUCCESS: kill = 1", nil
	}
	killed, delivered = KillOpenVPNSession(7, "user@test", OvpnReasonEmergencyExhausted)
	if !killed || delivered {
		t.Fatalf("fallback kill = killed %v delivered %v, want killed only", killed, delivered)
	}
	if len(sent) != 2 || sent[1] != "kill user@test" {
		t.Fatalf("commands = %v", sent)
	}

	// No reason requested: straight to the plain kill.
	sent = nil
	killed, delivered = KillOpenVPNSession(7, "user@test", "")
	if !killed || delivered || len(sent) != 1 || sent[0] != "kill user@test" {
		t.Fatalf("plain kill = %v %v %v", killed, delivered, sent)
	}

	// A refused plain kill reports failure.
	openvpnMgmtCommandRunner = func(inboundId int, command string) (string, error) {
		return "ERROR: no such client", nil
	}
	killed, _ = KillOpenVPNSession(7, "ghost@test", "")
	if killed {
		t.Fatal("refused kill reported as killed")
	}
}
