package service

import (
	"testing"
	"time"
)

// Tehran is the panel zone the rigs run in; fixed-offset math in the
// tests below uses explicit wall-clock constructions in this zone.
var testWindowLoc, _ = time.LoadLocation("Asia/Tehran")

func at(day int, hh, mm int) time.Time {
	return time.Date(2026, 12, day, hh, mm, 0, 0, testWindowLoc)
}

func TestEmergencyWindowContains(t *testing.T) {
	w := emergencyWindowFromBounds("09:00", "18:00")
	if !w.Set {
		t.Fatal("window should be set")
	}
	cases := []struct {
		t    time.Time
		want bool
	}{
		{at(6, 8, 59), false},
		{at(6, 9, 0), true}, // start inclusive
		{at(6, 12, 30), true},
		{at(6, 17, 59), true},
		{at(6, 18, 0), false}, // end exclusive
		{at(6, 23, 0), false},
	}
	for _, c := range cases {
		if got := w.Contains(c.t, testWindowLoc); got != c.want {
			t.Errorf("Contains(%v) = %v, want %v", c.t, got, c.want)
		}
	}
}

func TestEmergencyWindowContainsCrossingMidnight(t *testing.T) {
	w := emergencyWindowFromBounds("22:00", "06:00")
	cases := []struct {
		t    time.Time
		want bool
	}{
		{at(6, 21, 59), false},
		{at(6, 22, 0), true},
		{at(6, 23, 59), true},
		{at(7, 0, 0), true},
		{at(7, 5, 59), true},
		{at(7, 6, 0), false},
		{at(7, 12, 0), false},
	}
	for _, c := range cases {
		if got := w.Contains(c.t, testWindowLoc); got != c.want {
			t.Errorf("Contains(%v) = %v, want %v", c.t, got, c.want)
		}
	}
}

func TestEmergencyWindowUnsetAndWholeDay(t *testing.T) {
	for _, w := range []EmergencyWindow{
		emergencyWindowFromBounds("", ""),
		emergencyWindowFromBounds("09:00", ""),
		emergencyWindowFromBounds("", "18:00"),
		emergencyWindowFromBounds("9:00", "18:00"), // not strict HH:MM
		emergencyWindowFromBounds("24:00", "18:00"),
		{},
	} {
		if w.Set {
			t.Errorf("window %+v should be unset", w)
		}
		if w.Contains(at(6, 12, 0), testWindowLoc) {
			t.Errorf("unset window %+v must contain nothing", w)
		}
		if got := w.Overlap(at(6, 0, 0), at(7, 0, 0), testWindowLoc); got != 0 {
			t.Errorf("unset window overlap = %v, want 0", got)
		}
	}
	whole := emergencyWindowFromBounds("09:00", "09:00")
	if !whole.Set || !whole.Contains(at(6, 3, 0), testWindowLoc) || !whole.Contains(at(6, 15, 0), testWindowLoc) {
		t.Error("start == end must be a set, whole-day window")
	}
	if got := whole.Overlap(at(6, 10, 0), at(6, 11, 30), testWindowLoc); got != 90*time.Minute {
		t.Errorf("whole-day overlap = %v, want 90m", got)
	}
}

func TestEmergencyWindowOverlap(t *testing.T) {
	w := emergencyWindowFromBounds("09:00", "18:00")
	cases := []struct {
		name       string
		start, end time.Time
		want       time.Duration
	}{
		{"fully inside", at(6, 10, 0), at(6, 11, 0), time.Hour},
		{"fully outside (before)", at(6, 6, 0), at(6, 8, 0), 0},
		{"fully outside (after)", at(6, 19, 0), at(6, 20, 0), 0},
		{"straddling start", at(6, 8, 30), at(6, 9, 30), 30 * time.Minute},
		{"straddling end", at(6, 17, 30), at(6, 18, 30), 30 * time.Minute},
		{"covering whole window", at(6, 8, 0), at(6, 19, 0), 9 * time.Hour},
		{"touching start boundary", at(6, 8, 0), at(6, 9, 0), 0},
		{"touching end boundary", at(6, 18, 0), at(6, 19, 0), 0},
		{"two days", at(6, 17, 0), at(7, 10, 0), 2 * time.Hour},
	}
	for _, c := range cases {
		if got := w.Overlap(c.start, c.end, testWindowLoc); got != c.want {
			t.Errorf("%s: Overlap = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEmergencyWindowOverlapCrossingMidnight(t *testing.T) {
	w := emergencyWindowFromBounds("22:00", "06:00")
	cases := []struct {
		name       string
		start, end time.Time
		want       time.Duration
	}{
		{"inside before midnight", at(6, 23, 0), at(6, 23, 30), 30 * time.Minute},
		{"inside after midnight", at(7, 2, 0), at(7, 3, 0), time.Hour},
		{"straddling window start", at(6, 21, 30), at(6, 22, 30), 30 * time.Minute},
		{"straddling window end", at(7, 5, 30), at(7, 6, 30), 30 * time.Minute},
		{"across midnight fully inside", at(6, 23, 0), at(7, 1, 0), 2 * time.Hour},
		{"daytime outside", at(6, 10, 0), at(6, 12, 0), 0},
		{"spanning a full day", at(6, 12, 0), at(7, 12, 0), 8 * time.Hour},
	}
	for _, c := range cases {
		if got := w.Overlap(c.start, c.end, testWindowLoc); got != c.want {
			t.Errorf("%s: Overlap = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSplitIntervalBytes(t *testing.T) {
	w := emergencyWindowFromBounds("09:00", "18:00")
	cases := []struct {
		name                   string
		up, down               int64
		start, end             time.Time
		win                    EmergencyWindow
		nUp, nDown, eUp, eDown int64
	}{
		{"unset window: all normal", 1000, 2000, at(6, 10, 0), at(6, 11, 0), EmergencyWindow{}, 1000, 2000, 0, 0},
		{"fully inside", 1000, 2000, at(6, 10, 0), at(6, 11, 0), w, 0, 0, 1000, 2000},
		{"fully outside", 1000, 2000, at(6, 20, 0), at(6, 21, 0), w, 1000, 2000, 0, 0},
		{"straddling start: half", 1000, 2000, at(6, 8, 30), at(6, 9, 30), w, 500, 1000, 500, 1000},
		{"straddling end: half", 1000, 2000, at(6, 17, 30), at(6, 18, 30), w, 500, 1000, 500, 1000},
		{"quarter inside", 1000, 2000, at(6, 8, 45), at(6, 9, 45), w, 250, 500, 750, 1500},
		{"degenerate inside", 1000, 2000, at(6, 10, 0), at(6, 10, 0), w, 0, 0, 1000, 2000},
		{"degenerate outside", 1000, 2000, at(6, 20, 0), at(6, 20, 0), w, 1000, 2000, 0, 0},
		{"midnight-crossing window, across midnight", 1200, 600, at(6, 23, 0), at(7, 1, 0), emergencyWindowFromBounds("22:00", "06:00"), 0, 0, 1200, 600},
		{"midnight-crossing window, straddling end", 1200, 600, at(7, 5, 0), at(7, 7, 0), emergencyWindowFromBounds("22:00", "06:00"), 600, 300, 600, 300},
	}
	for _, c := range cases {
		nUp, nDown, eUp, eDown := SplitIntervalBytes(c.up, c.down, c.start, c.end, c.win, testWindowLoc)
		if nUp != c.nUp || nDown != c.nDown || eUp != c.eUp || eDown != c.eDown {
			t.Errorf("%s: Split = (%d,%d,%d,%d), want (%d,%d,%d,%d)",
				c.name, nUp, nDown, eUp, eDown, c.nUp, c.nDown, c.eUp, c.eDown)
		}
		if nUp+eUp != c.up || nDown+eDown != c.down {
			t.Errorf("%s: split does not sum back to the input", c.name)
		}
	}
}

func TestSplitIntervalBytesConservationOddBytes(t *testing.T) {
	// Odd byte counts over a straddling interval: the emergency share
	// floors, the normal pool keeps the remainder, nothing is lost.
	w := emergencyWindowFromBounds("09:00", "18:00")
	nUp, nDown, eUp, eDown := SplitIntervalBytes(3, 5, at(6, 8, 30), at(6, 9, 30), w, testWindowLoc)
	if nUp+eUp != 3 || nDown+eDown != 5 {
		t.Fatalf("conservation broken: (%d,%d,%d,%d)", nUp, nDown, eUp, eDown)
	}
	if eUp != 1 || eDown != 2 { // floor(3/2), floor(5/2)
		t.Errorf("emergency share = (%d,%d), want (1,2)", eUp, eDown)
	}
}
