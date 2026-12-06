package service

import (
	"regexp"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// OpenVPN emergency window (Phase 2; per-client rework 2026-12-06)
// — the ONE shared place that knows when the emergency regime is
// active for a given client. The connect gate (DecideOpenVPNAuth),
// the time-split accounting in both daemon lanes, and Phase 3's
// boundary enforcer / speed logic all resolve the window through
// ResolveEmergencyWindowForClient and evaluate it through the
// helpers below, so the semantics can never drift apart.
//
// The window is a daily time-of-day range ("HH:MM" start/end)
// evaluated in the PANEL's time zone — SettingService.GetTimeLocation,
// the same mechanism auto-renew uses — with the daily-window math
// mirrored from §9's sponsor windows (panel/sponsor.go): start < end
// is [start, end); start > end crosses midnight (m >= start OR
// m < end); start == end is the whole day. The one deliberate
// difference from sponsors: an UNSET window (either bound empty or
// unparseable) means NO emergency regime at all, never "always on".
//
// Definition levels (Ali's FINAL spec, 2026-12-06, superseding the
// Phase 2 defaults): the window lives on the CLIENT. Each client
// record carries an emergency switch plus its own window bounds
// (clients.emergency_enabled / emergency_window_start /
// emergency_window_end); a client whose switch is off has NO
// emergency regime at all. Above that sits ONE panel-level force
// switch (openvpnEmergencyForceEnabled): while it is on, the
// panel-global window (openvpnEmergencyWindowStart/End) is mandatory
// for every client and overrides all per-client windows. The old
// per-inbound override in the inbound settings JSON is no longer
// consulted — the window is neither the panel's nor the inbound's.
// The stored global bounds double as the default suggestion the
// client form offers for a new client's window.

// EmergencyWindow is a resolved daily window in minutes of day.
type EmergencyWindow struct {
	Set      bool // false = no emergency regime
	StartMin int  // minutes since local midnight, inclusive
	EndMin   int  // minutes since local midnight, exclusive (may be <= StartMin: crosses midnight)
}

var emergencyTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// parseEmergencyTime converts a strict "HH:MM" value to minutes of
// day (the §9 sponsor parser's shape).
func parseEmergencyTime(v string) (int, bool) {
	v = strings.TrimSpace(v)
	if !emergencyTimePattern.MatchString(v) {
		return 0, false
	}
	return int(v[0]-'0')*600 + int(v[1]-'0')*60 + int(v[3]-'0')*10 + int(v[4]-'0'), true
}

// emergencyWindowFromBounds builds a window from raw "HH:MM" bounds.
// Both bounds must parse; anything else is unset.
func emergencyWindowFromBounds(start, end string) EmergencyWindow {
	s, sok := parseEmergencyTime(start)
	e, eok := parseEmergencyTime(end)
	if !sok || !eok {
		return EmergencyWindow{}
	}
	return EmergencyWindow{Set: true, StartMin: s, EndMin: e}
}

// durationMin is the window's length in minutes: (end-start) wrapped
// into (0, 1440]; start == end means the whole day.
func (w EmergencyWindow) durationMin() int {
	d := (w.EndMin - w.StartMin + 1440) % 1440
	if d == 0 {
		return 1440
	}
	return d
}

// Contains reports whether instant t falls inside the window,
// evaluated in loc.
func (w EmergencyWindow) Contains(t time.Time, loc *time.Location) bool {
	if !w.Set {
		return false
	}
	if loc == nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	m := lt.Hour()*60 + lt.Minute()
	switch {
	case w.StartMin < w.EndMin:
		return w.StartMin <= m && m < w.EndMin
	case w.StartMin > w.EndMin:
		return m >= w.StartMin || m < w.EndMin
	default:
		return true // start == end: whole day
	}
}

// Overlap returns the total length of [start, end] that falls inside
// the window, evaluated in loc. It walks the window occurrence that
// starts on each local date the interval touches (an occurrence may
// cross midnight into the next date, so the walk starts one date
// early) and sums the intersections. Pure; the accounting split and
// its unit tests build on this.
func (w EmergencyWindow) Overlap(start, end time.Time, loc *time.Location) time.Duration {
	if !w.Set || !end.After(start) {
		return 0
	}
	if loc == nil {
		loc = time.UTC
	}
	dur := time.Duration(w.durationMin()) * time.Minute
	var total time.Duration
	// First candidate occurrence: the one starting on the local date
	// BEFORE start's date (a midnight-crossing window that began
	// yesterday may still cover this morning).
	ls := start.In(loc)
	day := time.Date(ls.Year(), ls.Month(), ls.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1)
	for {
		occStart := day.Add(time.Duration(w.StartMin) * time.Minute)
		if !occStart.Before(end) {
			break
		}
		occEnd := occStart.Add(dur)
		lo := start
		if occStart.After(lo) {
			lo = occStart
		}
		hi := end
		if occEnd.Before(hi) {
			hi = occEnd
		}
		if hi.After(lo) {
			total += hi.Sub(lo)
		}
		day = day.AddDate(0, 0, 1)
	}
	return total
}

// SplitIntervalBytes splits one timestamped traffic interval's byte
// counts between the normal pool and the emergency pool by the
// interval's temporal overlap with the window — the hourly analogue
// of §7's period attribution for reseller reporting (closed windows
// there, overlap fractions here). Bytes are assumed spread uniformly
// over the interval; the emergency share is
// floor(bytes * overlap / duration) per direction, so normal +
// emergency always sums back to the input. A degenerate interval
// (end <= start) is attributed wholesale by whether its end instant
// is inside the window. An unset window attributes everything to the
// normal pool.
func SplitIntervalBytes(up, down int64, start, end time.Time, w EmergencyWindow, loc *time.Location) (normalUp, normalDown, emergencyUp, emergencyDown int64) {
	if !w.Set {
		return up, down, 0, 0
	}
	if !end.After(start) {
		if w.Contains(end, loc) {
			return 0, 0, up, down
		}
		return up, down, 0, 0
	}
	overlap := w.Overlap(start, end, loc)
	if overlap <= 0 {
		return up, down, 0, 0
	}
	total := end.Sub(start)
	if overlap >= total {
		return 0, 0, up, down
	}
	emergencyUp = int64(float64(up) * float64(overlap) / float64(total))
	emergencyDown = int64(float64(down) * float64(overlap) / float64(total))
	return up - emergencyUp, down - emergencyDown, emergencyUp, emergencyDown
}

// --- resolution ---------------------------------------------------------------

// GetOpenVPNEmergencyWindow reads the panel-global window from the
// settings store — the force window while the force switch is on,
// and the client form's default suggestion otherwise.
func (s *SettingService) GetOpenVPNEmergencyWindow() (EmergencyWindow, error) {
	start, err := s.getString("openvpnEmergencyWindowStart")
	if err != nil {
		return EmergencyWindow{}, err
	}
	end, err := s.getString("openvpnEmergencyWindowEnd")
	if err != nil {
		return EmergencyWindow{}, err
	}
	return emergencyWindowFromBounds(start, end), nil
}

// SetOpenVPNEmergencyWindow stores the panel-global window.
// Both bounds empty clears it; a half-set or malformed pair
// is stored as-is and resolves to unset (resolution is forgiving,
// the same posture as the sponsor windows).
func (s *SettingService) SetOpenVPNEmergencyWindow(start, end string) error {
	if err := s.setString("openvpnEmergencyWindowStart", strings.TrimSpace(start)); err != nil {
		return err
	}
	return s.setString("openvpnEmergencyWindowEnd", strings.TrimSpace(end))
}

// GetOpenVPNForceEnabled reads the panel-level emergency force
// switch: while on, the global window is mandatory for ALL clients.
func (s *SettingService) GetOpenVPNForceEnabled() (bool, error) {
	return s.getBool("openvpnEmergencyForceEnabled")
}

// SetOpenVPNForceEnabled stores the force switch.
func (s *SettingService) SetOpenVPNForceEnabled(on bool) error {
	return s.setBool("openvpnEmergencyForceEnabled", on)
}

// panelLocation is the panel time zone every window evaluation uses.
func panelLocation() *time.Location {
	var ss SettingService
	loc, err := ss.GetTimeLocation()
	if err != nil || loc == nil {
		logger.Warning("openvpn window: could not read the panel time zone, using local time:", err)
		return time.Local
	}
	return loc
}

// ResolveEmergencyWindowForClient resolves THE effective emergency
// window for one client (Ali's final spec): the panel force window
// while the force switch is on — mandatory for every client —
// otherwise the client's own window when its emergency switch is on,
// otherwise NO window (the client has no emergency regime). The
// returned location is the panel time zone the window is evaluated
// in. This is the single resolution entry point for the gate, the
// accounting split and the enforcer, so the semantics can never
// drift apart.
func ResolveEmergencyWindowForClient(email string) (EmergencyWindow, *time.Location) {
	loc := panelLocation()
	var ss SettingService
	if force, err := ss.GetOpenVPNForceEnabled(); err != nil {
		logger.Warning("openvpn window: could not read the force switch, treating as off:", err)
	} else if force {
		w, werr := ss.GetOpenVPNEmergencyWindow()
		if werr != nil {
			logger.Warning("openvpn window: could not read the force window, treating as unset:", werr)
			return EmergencyWindow{}, loc
		}
		return w, loc
	}
	if strings.TrimSpace(email) != "" {
		var clientSvc ClientService
		if rec, err := clientSvc.GetRecordByEmail(nil, email); err == nil && rec != nil && rec.EmergencyEnabled {
			return emergencyWindowFromBounds(rec.EmergencyWindowStart, rec.EmergencyWindowEnd), loc
		}
	}
	return EmergencyWindow{}, loc
}
