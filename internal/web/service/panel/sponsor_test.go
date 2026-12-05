package panel

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
)

var sponsorTestNow = time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)

func validSponsor() Sponsor {
	return Sponsor{
		ID:    "acme",
		Name:  "Acme",
		Slots: []string{"dashboard"},
		Until: sponsorTestNow.Add(24 * time.Hour),
		Logo:  "acme.png",
		Link:  "https://acme.example/",
	}
}

func TestActiveSponsorsFilters(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Sponsor)
		kept   bool
	}{
		{"valid", func(*Sponsor) {}, true},
		{"expired", func(s *Sponsor) { s.Until = sponsorTestNow }, false},
		{"not started yet", func(s *Sponsor) { s.From = new(sponsorTestNow.Add(time.Hour)) }, false},
		{"starts exactly now", func(s *Sponsor) { s.From = new(sponsorTestNow) }, true},
		{"enable false with future until", func(s *Sponsor) { s.Enable = new(false) }, false},
		{"enable true without until", func(s *Sponsor) { s.Enable, s.Until = new(true), time.Time{} }, false},
		{"enable true with future until", func(s *Sponsor) { s.Enable = new(true) }, true},
		{"missing id", func(s *Sponsor) { s.ID = "" }, false},
		{"http link", func(s *Sponsor) { s.Link = "http://acme.example/" }, false},
		{"javascript link", func(s *Sponsor) { s.Link = "javascript:alert(1)" }, false},
		{"only unknown slots", func(s *Sponsor) { s.Slots = []string{"subpage"} }, false},
		// §9 daily Tehran window (sponsorTestNow = 03:30 Tehran).
		{"window includes now", func(s *Sponsor) { s.StartTime, s.EndTime = "03:00", "04:00" }, true},
		{"window excludes now", func(s *Sponsor) { s.StartTime, s.EndTime = "05:00", "06:00" }, false},
		{"crossing window includes now", func(s *Sponsor) { s.StartTime, s.EndTime = "22:00", "04:00" }, true},
		{"all-day window", func(s *Sponsor) { s.StartTime, s.EndTime = "07:00", "07:00" }, true},
		{"half window treated as none", func(s *Sponsor) { s.StartTime = "05:00" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := validSponsor()
			tc.mutate(&sp)
			got := activeSponsors(&SponsorList{Sponsors: []Sponsor{sp}}, sponsorTestNow)
			if kept := len(got.Sponsors) == 1; kept != tc.kept {
				t.Fatalf("kept = %v, want %v", kept, tc.kept)
			}
		})
	}
}

func TestActiveSponsorsLogoName(t *testing.T) {
	cases := []struct{ logo, want string }{
		{"acme.png", "/sponsors/logo/acme.png"},
		{"VPS.png", "/sponsors/logo/VPS.png"},
		{"../x.png", ""},
		{"https://evil.example/x.png", "https://evil.example/x.png"}, // absolute feed values pass through verbatim (§9)
		{"..png", ""},
		{"logo.svg", "/sponsors/logo/logo.svg"}, // §9: svg joins the allow-list (fork parity, script-sniffed)
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.logo, func(t *testing.T) {
			sp := validSponsor()
			sp.Logo = tc.logo
			got := activeSponsors(&SponsorList{Sponsors: []Sponsor{sp}}, sponsorTestNow)
			if len(got.Sponsors) != 1 {
				t.Fatalf("sponsor dropped for logo %q; want it kept", tc.logo)
			}
			if got.Sponsors[0].Logo != tc.want {
				t.Errorf("logo = %q, want %q", got.Sponsors[0].Logo, tc.want)
			}
		})
	}
}

func TestActiveSponsorsResolvesLogoAndSlots(t *testing.T) {
	sp := validSponsor()
	sp.Slots = []string{"subpage", "sidebar", "login"}
	got := activeSponsors(&SponsorList{Contact: "javascript:x", Sponsors: []Sponsor{sp}}, sponsorTestNow)
	if len(got.Sponsors) != 1 {
		t.Fatalf("got %d sponsors, want 1", len(got.Sponsors))
	}
	if want := "/sponsors/logo/acme.png"; got.Sponsors[0].Logo != want {
		t.Errorf("logo = %q, want %q", got.Sponsors[0].Logo, want)
	}
	if s := got.Sponsors[0].Slots; len(s) != 1 || s[0] != "login" {
		t.Errorf("slots = %v, want [login]", s)
	}
	if got.Contact != "" {
		t.Errorf("contact = %q, want empty for non-https", got.Contact)
	}
}

func resetSponsorCache() {
	logosMu.Lock()
	defer logosMu.Unlock()
	logos = map[string]sponsorLogo{}
}

var pngMagic = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// --- §9 feed + cache -----------------------------------------------------------

// setupFeedServer serves a sponsor feed body (envelope-wrapped SponsorList
// JSON) and counts hits; failFeed makes it answer 502.
var failFeed atomic.Bool

func setupFeedServer(t *testing.T, body string) *atomic.Int32 {
	t.Helper()
	t.Setenv("PWPANEL_DB_FOLDER", t.TempDir())
	dbtest.InitDB(t, config.GetDBPath())

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if failFeed.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/media/") {
			_, _ = w.Write(pngMagic)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	prevURL, prevNow := sponsorsURL, sponsorNow
	sponsorsURL = srv.URL + "/sponsors"
	resetSponsorCache()
	t.Cleanup(func() {
		sponsorsURL, sponsorNow = prevURL, prevNow
		failFeed.Store(false)
		resetSponsorCache()
	})
	return &hits
}

const feedOneSponsor = `{"success":true,"obj":{"sponsors":[{"id":"acme","name":"Acme","slots":["dashboard","page","login"],"until":"2099-01-01T00:00:00Z","link":"https://acme.example/","logo":"https://master.example/sponsors/logo/acme.png","title":{},"text":{}}]}}`

func TestFetchSponsorFeedCachesAndDisplayReadsCache(t *testing.T) {
	setupFeedServer(t, feedOneSponsor)
	sponsorNow = func() time.Time { return sponsorTestNow }
	svc := &PanelService{}

	// No cache yet → empty display, and display alone never fetches.
	if got, err := svc.GetSponsors(); err != nil || len(got.Sponsors) != 0 {
		t.Fatalf("before fetch = %+v, %v; want empty", got, err)
	}
	FetchSponsorFeed()
	got, err := svc.GetSponsors()
	if err != nil || len(got.Sponsors) != 1 || got.Sponsors[0].ID != "acme" {
		t.Fatalf("after fetch = %+v, %v; want the acme sponsor", got, err)
	}
	if got.Sponsors[0].Logo != "https://master.example/sponsors/logo/acme.png" {
		t.Errorf("logo = %q, want the master's absolute URL kept verbatim", got.Sponsors[0].Logo)
	}
}

func TestFetchSponsorFeedFailureKeepsLastGoodAndEmptyClears(t *testing.T) {
	setupFeedServer(t, feedOneSponsor)
	sponsorNow = func() time.Time { return sponsorTestNow }
	svc := &PanelService{}

	FetchSponsorFeed()
	if got, _ := svc.GetSponsors(); len(got.Sponsors) != 1 {
		t.Fatalf("seed fetch: got %d sponsors, want 1", len(got.Sponsors))
	}

	// Master unreachable → last good cache survives.
	failFeed.Store(true)
	FetchSponsorFeed()
	if got, _ := svc.GetSponsors(); len(got.Sponsors) != 1 {
		t.Fatalf("after failed fetch: got %d sponsors, want the last good 1", len(got.Sponsors))
	}
	failFeed.Store(false)

	// Master answers with an empty list → display clears.
	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"obj":{"sponsors":[]}}`))
	}))
	t.Cleanup(emptySrv.Close)
	sponsorsURL = emptySrv.URL
	FetchSponsorFeed()
	if got, _ := svc.GetSponsors(); len(got.Sponsors) != 0 {
		t.Fatalf("after empty feed: got %d sponsors, want 0 (cleared)", len(got.Sponsors))
	}
}

func TestFetchSponsorFeedMasterIsNoop(t *testing.T) {
	t.Setenv("PWPANEL_SPONSOR_MASTER", "1")
	setupFeedServer(t, feedOneSponsor)
	FetchSponsorFeed()
	if _, err := cachedFeedList(); err != nil {
		t.Fatal(err)
	}
	row, err := cachedFeedList()
	if err != nil || len(row.Sponsors) != 0 {
		t.Fatalf("master fetch wrote cache: %+v, %v", row, err)
	}
}

// The feed decides which logo names exist, so it must not decide how many the panel holds in memory.
func TestSponsorLogoCacheStaysBounded(t *testing.T) {
	var logoHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logoHits.Add(1)
		_, _ = w.Write(pngMagic)
	}))
	t.Cleanup(srv.Close)

	var items []string
	for i := range 3 * maxSponsorLogos {
		items = append(items, fmt.Sprintf(`{"id":"s%d","name":"S%d","slots":["page"],"until":"2099-01-01T00:00:00Z","link":"https://s.example/","logo":"%s/sponsors/logo/many%d.png","title":{},"text":{}}`, i, i, srv.URL, i))
	}
	setupFeedServer(t, `{"success":true,"obj":{"sponsors":[`+strings.Join(items, ",")+`]}}`)
	sponsorNow = func() time.Time { return sponsorTestNow }
	svc := &PanelService{}
	FetchSponsorFeed()

	got, err := svc.GetSponsors()
	if err != nil || len(got.Sponsors) != 3*maxSponsorLogos {
		t.Fatalf("GetSponsors() = %d sponsors, %v; want all %d kept (only surplus logos drop)", len(got.Sponsors), err, 3*maxSponsorLogos)
	}
	served := 0
	for i := range 3 * maxSponsorLogos {
		if _, _, err := svc.GetSponsorLogo(fmt.Sprintf("many%d.png", i)); err == nil {
			served++
		} else if !errors.Is(err, ErrSponsorLogoUnknown) {
			t.Fatalf("many%d.png: err = %v, want nil or ErrSponsorLogoUnknown", i, err)
		}
	}
	if served != maxSponsorLogos || len(logos) != maxSponsorLogos {
		t.Errorf("served %d logos, cache holds %d, want %d for both", served, len(logos), maxSponsorLogos)
	}
}
