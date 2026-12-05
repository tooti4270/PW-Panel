package panel

// §9 proofs: Tehran window matrix, both-or-neither validation, master
// gate ordering, master display filtering, logo content-sniffing.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
)

// tehranAt builds the UTC instant whose Tehran wall clock is hh:mm on
// 2026-10-15 (Tehran = UTC+03:30, no DST since 2022).
func tehranAt(hh, mm int) time.Time {
	loc, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t := time.Date(2026, 10, 15, hh, mm, 0, 0, time.UTC)
		return t.Add(-3*time.Hour - 30*time.Minute)
	}
	return time.Date(2026, 10, 15, hh, mm, 0, 0, loc)
}

func TestSponsorVisibleAtWindowMatrix(t *testing.T) {
	base := &model.Sponsor{Enable: true}
	cases := []struct {
		name       string
		start, end string
		at         time.Time
		want       bool
	}{
		{"no window", "", "", tehranAt(3, 0), true},
		{"normal inside", "08:00", "12:00", tehranAt(9, 30), true},
		{"normal start inclusive", "08:00", "12:00", tehranAt(8, 0), true},
		{"normal end exclusive", "08:00", "12:00", tehranAt(12, 0), false},
		{"normal before", "08:00", "12:00", tehranAt(7, 59), false},
		{"crossing evening", "22:00", "02:00", tehranAt(23, 30), true},
		{"crossing after midnight", "22:00", "02:00", tehranAt(1, 30), true},
		{"crossing end exclusive", "22:00", "02:00", tehranAt(2, 0), false},
		{"crossing daytime hidden", "22:00", "02:00", tehranAt(15, 0), false},
		{"all day equal bounds", "07:00", "07:00", tehranAt(3, 0), true},
		{"all day equal bounds 2", "07:00", "07:00", tehranAt(19, 45), true},
		{"unparseable treated as none", "9am", "x", tehranAt(3, 0), true},
		{"half window treated as none", "08:00", "", tehranAt(3, 0), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := *base
			sp.StartTime, sp.EndTime = tc.start, tc.end
			if got := SponsorVisibleAt(&sp, tc.at); got != tc.want {
				t.Errorf("visible = %v, want %v", got, tc.want)
			}
		})
	}

	disabled := *base
	disabled.Enable = false
	disabled.StartTime, disabled.EndTime = "00:00", "23:59"
	if SponsorVisibleAt(&disabled, tehranAt(10, 0)) {
		t.Error("disabled sponsor must never be visible")
	}
	if SponsorVisibleAt(nil, tehranAt(10, 0)) {
		t.Error("nil sponsor must not be visible")
	}

	// Campaign gate composes with the window gate: both must pass.
	campaign := *base
	until := tehranAt(12, 0).Unix()
	campaign.UntilAt = until
	campaign.StartTime, campaign.EndTime = "08:00", "20:00"
	if !SponsorVisibleAt(&campaign, tehranAt(11, 0)) {
		t.Error("inside both gates: want visible")
	}
	if SponsorVisibleAt(&campaign, tehranAt(13, 0)) {
		t.Error("campaign expired (window still open): want hidden")
	}
	from := tehranAt(18, 0).Unix()
	campaign2 := *base
	campaign2.FromAt = from
	campaign2.StartTime, campaign2.EndTime = "08:00", "20:00"
	if SponsorVisibleAt(&campaign2, tehranAt(17, 0)) {
		t.Error("campaign not started (window open): want hidden")
	}
}

func TestValidateSponsorWindowBothOrNeither(t *testing.T) {
	for _, tc := range []struct {
		start, end string
		ok         bool
	}{
		{"", "", true},
		{"08:00", "12:00", true},
		{"22:00", "02:00", true},
		{"08:00", "", false},
		{"", "12:00", false},
		{"8:00", "12:00", false},
		{"24:00", "12:00", false},
		{"08:00", "12:60", false},
	} {
		err := ValidateSponsorWindow(tc.start, tc.end)
		if (err == nil) != tc.ok {
			t.Errorf("window %q-%q: err = %v, want ok=%v", tc.start, tc.end, err, tc.ok)
		}
	}
}

func setupSponsorAdminDB(t *testing.T) {
	t.Helper()
	t.Setenv("PWPANEL_DB_FOLDER", t.TempDir())
	dbtest.InitDB(t, config.GetDBPath())
	prevNow := sponsorNow
	sponsorNow = func() time.Time { return sponsorTestNow }
	t.Cleanup(func() { sponsorNow = prevNow })
}

var (
	superCaller    = &model.User{Id: 1, Username: "root", IsSuperAdmin: true}
	nonSuperCaller = &model.User{Id: 2, Username: "op"}
)

// THE GATE ORDER: distributed refuses even the super admin with
// ErrSponsorNotMaster; on the master, a non-super is refused only after
// the master gate passes (ErrSponsorForbidden).
func TestSponsorGateOrdering(t *testing.T) {
	setupSponsorAdminDB(t)
	svc := &PanelService{}
	in := SponsorInput{Name: "Acme", Link: "https://acme.example/", Enable: true}

	// Distributed (env unset): super admin refused with NotMaster on
	// every management method.
	if _, err := svc.ListSponsors(superCaller); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed list: err = %v, want ErrSponsorNotMaster", err)
	}
	if _, err := svc.CreateSponsor(superCaller, in); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed create: err = %v, want ErrSponsorNotMaster", err)
	}
	if err := svc.UpdateSponsor(superCaller, 1, in); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed update: err = %v, want ErrSponsorNotMaster", err)
	}
	if err := svc.DeleteSponsor(superCaller, 1); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed delete: err = %v, want ErrSponsorNotMaster", err)
	}
	if err := svc.ReorderSponsors(superCaller, []int{1}); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed reorder: err = %v, want ErrSponsorNotMaster", err)
	}
	if _, err := svc.SaveSponsorLogo(superCaller, bytes.NewReader(pngMagic)); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed logo: err = %v, want ErrSponsorNotMaster", err)
	}
	// Distributed + non-super: still NotMaster (gate runs FIRST).
	if _, err := svc.ListSponsors(nonSuperCaller); !errors.Is(err, ErrSponsorNotMaster) {
		t.Errorf("distributed list non-super: err = %v, want ErrSponsorNotMaster", err)
	}

	// Master: non-super refused with Forbidden (after the gate).
	t.Setenv("PWPANEL_SPONSOR_MASTER", "1")
	if _, err := svc.ListSponsors(nonSuperCaller); !errors.Is(err, ErrSponsorForbidden) {
		t.Errorf("master list non-super: err = %v, want ErrSponsorForbidden", err)
	}
	if _, err := svc.ListSponsors(nil); !errors.Is(err, ErrSponsorForbidden) {
		t.Errorf("master list nil caller: err = %v, want ErrSponsorForbidden", err)
	}
	// Master + super works.
	if _, err := svc.ListSponsors(superCaller); err != nil {
		t.Errorf("master list super: err = %v, want nil", err)
	}
}

func TestSponsorCRUDAndMasterDisplayFiltering(t *testing.T) {
	setupSponsorAdminDB(t)
	t.Setenv("PWPANEL_SPONSOR_MASTER", "1")
	svc := &PanelService{}

	// sponsorTestNow is 03:30 Tehran.
	always, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "Always", Link: "https://a.example/", Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "WindowIn", Link: "https://b.example/", Enable: true, StartTime: "03:00", EndTime: "04:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "WindowOut", Link: "https://c.example/", Enable: true, StartTime: "05:00", EndTime: "06:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "Off", Link: "https://d.example/", Enable: false}); err != nil {
		t.Fatal(err)
	}
	past := sponsorTestNow.Add(-time.Hour)
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "Expired", Link: "https://e.example/", Enable: true, Until: &past}); err != nil {
		t.Fatal(err)
	}

	list, err := svc.ListSponsors(superCaller)
	if err != nil || len(list) != 5 {
		t.Fatalf("list = %d rows, %v; want 5", len(list), err)
	}
	visible := map[string]bool{}
	for _, row := range list {
		visible[row.Name] = row.VisibleNow
	}
	want := map[string]bool{"Always": true, "WindowIn": true, "WindowOut": false, "Off": false, "Expired": false}
	for name, w := range want {
		if visible[name] != w {
			t.Errorf("visibleNow[%s] = %v, want %v", name, visible[name], w)
		}
	}

	// Master display serves only the visible set, in order.
	got, err := svc.GetSponsors()
	if err != nil || len(got.Sponsors) != 2 || got.Sponsors[0].Name != "Always" || got.Sponsors[1].Name != "WindowIn" {
		t.Fatalf("master display = %+v, %v; want [Always WindowIn]", got, err)
	}

	// Half-window create is refused; http link is refused.
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "Half", Enable: true, StartTime: "01:00"}); err == nil {
		t.Error("half window create: want error")
	}
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "Http", Link: "http://x.example/", Enable: true}); err == nil {
		t.Error("http link create: want error")
	}

	// Reorder + delete.
	if err := svc.ReorderSponsors(superCaller, []int{always.Id}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteSponsor(superCaller, always.Id); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteSponsor(superCaller, always.Id); !errors.Is(err, ErrSponsorNotFound) {
		t.Errorf("second delete: err = %v, want ErrSponsorNotFound", err)
	}
}

func TestSponsorLogoSniffingAndUpload(t *testing.T) {
	setupSponsorAdminDB(t)
	t.Setenv("PWPANEL_SPONSOR_MASTER", "1")
	svc := &PanelService{}

	for _, tc := range []struct {
		name string
		data []byte
		ext  string
		ok   bool
	}{
		{"png", pngMagic, ".png", true},
		{"jpeg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF"), ".jpg", true},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), ".svg", true},
		{"svg with prolog", []byte(`<?xml version="1.0"?><svg></svg>`), ".svg", true},
		{"svg with script", []byte(`<svg><script>alert(1)</script></svg>`), "", false},
		// Fork parity: a bare <svg> root sniffs as SVG even with other
		// attributes; script-bearing SVGs are refused above, and every
		// SVG is additionally served sandboxed (controller CSP header).
		{"svg root with attributes", []byte("<svg onload=alert(1)>"), ".svg", true},
		{"html document", []byte("<html><body>x</body></html>"), "", false},
		{"plain text", []byte("hello world, not an image at all"), "", false},
	} {
		ext, err := SponsorLogoExt(tc.data)
		if (err == nil) != tc.ok || (tc.ok && ext != tc.ext) {
			t.Errorf("%s: ext = %q, err = %v; want %q ok=%v", tc.name, ext, err, tc.ext, tc.ok)
		}
	}

	// Upload round-trip: stored value shape + file on disk + proxy read.
	logo, err := svc.SaveSponsorLogo(superCaller, bytes.NewReader(pngMagic))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(logo, "sponsor-logo/") || !sponsorLogoNamePattern.MatchString(strings.TrimPrefix(logo, "sponsor-logo/")) {
		t.Fatalf("logo value = %q, want sponsor-logo/<32hex>.png", logo)
	}
	name := strings.TrimPrefix(logo, "sponsor-logo/")
	if _, err := os.Stat(filepath.Join(SponsorLogoDir(), name)); err != nil {
		t.Fatalf("logo file missing: %v", err)
	}
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "LogoCo", Logo: logo, Link: "https://l.example/", Enable: true}); err != nil {
		t.Fatal(err)
	}
	data, ctype, err := svc.GetSponsorLogo(name)
	if err != nil || ctype != "image/png" || !bytes.Equal(data, pngMagic) {
		t.Fatalf("GetSponsorLogo = %q, %v; want png bytes", ctype, err)
	}
	if _, _, err := svc.GetSponsorLogo("../secret.png"); !errors.Is(err, ErrSponsorLogoUnknown) {
		t.Errorf("traversal name: err = %v, want ErrSponsorLogoUnknown", err)
	}

	// Oversize upload refused.
	big := bytes.NewReader(make([]byte, MaxSponsorLogoSize+1))
	if _, err := svc.SaveSponsorLogo(superCaller, big); err == nil {
		t.Error("oversize logo: want error")
	}
	// A stored logo value that was not uploaded through the panel is refused.
	if _, err := svc.CreateSponsor(superCaller, SponsorInput{Name: "Bad", Logo: "https://evil.example/x.png", Enable: true}); err == nil {
		t.Error("foreign logo value: want error")
	}
}
