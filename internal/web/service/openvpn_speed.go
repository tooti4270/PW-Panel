package service

import (
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// OpenVPN per-window speeds (Phase 3) — resolved exactly like the
// Phase 2 emergency window (openvpn_window.go): a panel-global
// default in the settings store (openvpnSpeedNormalMbps /
// openvpnSpeedEmergencyMbps), overridable per OpenVPN inbound in the
// inbound's own settings JSON (speedNormalMbps /
// speedEmergencyMbps). Values are megabits per second; 0 means
// unlimited, and a negative value is meaningless input that resolves
// to 0. Each of the two values resolves independently: an inbound
// override for one value never disturbs the other.
//
// The applicable rate for a live session is the emergency rate while
// the session's inbound is inside its emergency window and the
// normal rate otherwise — ApplicableOpenVPNSpeed is the single
// entry point the Phase 3 enforcer and the hook directive use, so
// the choice can never drift between the panel-local lane and the
// node lane.

// GetOpenVPNSpeeds reads the panel-global default speeds.
func (s *SettingService) GetOpenVPNSpeeds() (normalMbps, emergencyMbps int, err error) {
	normalMbps, err = s.getInt("openvpnSpeedNormalMbps")
	if err != nil {
		return 0, 0, err
	}
	emergencyMbps, err = s.getInt("openvpnSpeedEmergencyMbps")
	if err != nil {
		return 0, 0, err
	}
	return clampSpeedMbps(normalMbps), clampSpeedMbps(emergencyMbps), nil
}

// SetOpenVPNSpeeds stores the panel-global default speeds.
func (s *SettingService) SetOpenVPNSpeeds(normalMbps, emergencyMbps int) error {
	if err := s.setInt("openvpnSpeedNormalMbps", clampSpeedMbps(normalMbps)); err != nil {
		return err
	}
	return s.setInt("openvpnSpeedEmergencyMbps", clampSpeedMbps(emergencyMbps))
}

// clampSpeedMbps normalises a speed value: negative input is
// unlimited (0), everything else passes through.
func clampSpeedMbps(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// ResolveOpenVPNSpeeds resolves THE effective (normal, emergency)
// speeds for one OpenVPN inbound: each value's per-inbound override
// when present, otherwise the panel-global default.
func ResolveOpenVPNSpeeds(inbound *model.Inbound) (normalMbps, emergencyMbps int) {
	var ss SettingService
	normalMbps, emergencyMbps, err := ss.GetOpenVPNSpeeds()
	if err != nil {
		logger.Warning("openvpn speeds: could not read the global speeds, treating as unlimited:", err)
		normalMbps, emergencyMbps = 0, 0
	}
	if inbound != nil {
		st := parseOpenVPNSettings(inbound)
		if st.SpeedNormalMbps != nil {
			normalMbps = clampSpeedMbps(*st.SpeedNormalMbps)
		}
		if st.SpeedEmergencyMbps != nil {
			emergencyMbps = clampSpeedMbps(*st.SpeedEmergencyMbps)
		}
	}
	return normalMbps, emergencyMbps
}

// ResolveOpenVPNSpeedsForInbound resolves the speeds for an inbound
// id (the hook knows only the id). A missing inbound resolves to the
// global defaults.
func ResolveOpenVPNSpeedsForInbound(inboundId int) (normalMbps, emergencyMbps int) {
	var inboundSvc InboundService
	if ib, err := inboundSvc.GetInbound(inboundId); err == nil && ib != nil {
		return ResolveOpenVPNSpeeds(ib)
	}
	return ResolveOpenVPNSpeeds(nil)
}

// ApplicableOpenVPNSpeed returns the rate that applies to one
// client's session on this inbound at instant now: the emergency
// rate while the client is inside its effective emergency window
// (per-client resolution, rework), the normal rate otherwise.
func ApplicableOpenVPNSpeed(inbound *model.Inbound, email string, now time.Time) int {
	normal, emergency := ResolveOpenVPNSpeeds(inbound)
	w, loc := ResolveEmergencyWindowForClient(email)
	if w.Contains(now, loc) {
		return emergency
	}
	return normal
}
