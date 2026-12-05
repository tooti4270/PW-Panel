package panel

// §9 sponsors — Ali's developer-ads model on v3's display contract
// (docs/sponsors.md; behavioural source: the fork's web/service/sponsor.go
// + sponsor_feed.go).
//
// DISPLAY HALF (v3, unchanged contract): the public GET /sponsors endpoint
// serves a SponsorList; slots live in dashboard / page / login; a single
// sponsor renders per slot; the frontend keeps v3's 24h dismiss; logos are
// proxied through the panel at /sponsors/logo/:name.
//
// SOURCE HALF (Ali's model, replacing the upstream GitHub JSON):
//   - MASTER (config.SponsorMaster, PWPANEL_SPONSOR_MASTER=1): the display
//     list is built from the local sponsors table (model.Sponsor), filtered
//     by SponsorVisibleAt — enabled AND campaign dates AND the daily
//     Tehran window must all pass. Management lives in sponsor_admin.go.
//   - DISTRIBUTED (default): a fetcher pulls the master's public feed
//     (config.SponsorFeedURL) on startup and every 3h into the
//     SponsorFeedCache DB table; display renders from that cache only. A
//     failed fetch keeps the last good cache; a successful empty feed
//     clears the display.
//
// PAYLOAD EXTENSION: Sponsor gains startTime/endTime (the daily window).
// The master already filters by window before serving, so a distributed
// panel needs no clock logic of its own; the fields ride along so the
// payload stays self-describing, and activeSponsors re-checks the window
// in Asia/Tehran (a zone-fixed evaluation, identical on every host) as a
// second gate alongside v3's from/until campaign check.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	// Embed the timezone database: sponsor display windows are evaluated
	// in Asia/Tehran, and a stripped-down install must not silently fall
	// back to another zone.
	_ "time/tzdata"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"

	"gorm.io/gorm"
)

// Sponsor is one paid placement published in the sponsors feed.
type Sponsor struct {
	ID     string            `json:"id" example:"acme-2026-10"`
	Name   string            `json:"name" example:"Acme VPS"`
	Enable *bool             `json:"enable,omitempty" example:"true"`
	Slots  []string          `json:"slots"`
	From   *time.Time        `json:"from,omitempty" example:"2026-10-01T00:00:00Z"`
	Until  time.Time         `json:"until" example:"2026-11-01T00:00:00Z"`
	Logo   string            `json:"logo,omitempty" example:"/sponsors/logo/acme.png"`
	Title  map[string]string `json:"title"`
	Text   map[string]string `json:"text"`
	Link   string            `json:"link" example:"https://acme.example/?utm_source=pw-panel"`
	// StartTime / EndTime are the §9 daily Tehran window ("HH:MM"),
	// both empty = no window. Extension over the upstream payload;
	// see the package comment.
	StartTime string `json:"startTime,omitempty" example:"22:00"`
	EndTime   string `json:"endTime,omitempty" example:"02:00"`
}

// SponsorList is the active sponsor set plus the contact link for new sponsors.
type SponsorList struct {
	Contact  string    `json:"contact,omitempty" example:"https://t.me/example"`
	Sponsors []Sponsor `json:"sponsors"`
}

const (
	sponsorsTTL      = time.Hour
	sponsorsErrTTL   = 10 * time.Minute
	maxSponsorsBytes = 256 << 10
	maxLogoBytes     = 256 << 10
	maxSponsorLogos  = 32
	sponsorLogoPath  = "/sponsors/logo/"
	// sponsorFeedInterval is how often a distributed panel re-fetches the
	// master feed (fork: 3h).
	sponsorFeedInterval = 3 * time.Hour
)

// ErrSponsorLogoUnknown rejects logo names not used by an active sponsor.
var ErrSponsorLogoUnknown = errors.New("unknown sponsor logo")

type sponsorLogo struct {
	data        []byte
	contentType string
	err         error
	retryAt     time.Time
}

var (
	// sponsorsURL / sponsorLogoBase are TEST HOOKS only (the §1 inert-feed
	// vars, kept so the pre-§9 tests' harness shape survives): when set,
	// the feed fetcher and the distributed logo proxy use them instead of
	// config.SponsorFeedURL / the cached absolute URLs. Production code
	// paths read config at call time.
	sponsorsURL     = ""
	sponsorLogoBase = ""
	sponsorNow      = time.Now

	// The panel proxies logos: CSP stays 'self' and no third party sees admin IPs.
	// §9: svg joins png/webp/jpg (the fork's allow-list); an SVG is only
	// ever served after the script-free sniff in sponsorLogoContentType.
	sponsorLogoRe = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*\.(png|webp|jpg|svg)$`)
	sponsorSlots  = map[string]bool{"dashboard": true, "page": true, "login": true}

	logosMu sync.Mutex
	logos   = map[string]sponsorLogo{}
)

// --- display -----------------------------------------------------------------

// GetSponsors returns the currently active sponsors, per mode: master →
// the local table; distributed → the feed cache. Both pass through
// activeSponsors, which re-checks enable, campaign dates and the Tehran
// daily window on every call so a slot starts and ends on time.
func (s *PanelService) GetSponsors() (*SponsorList, error) {
	if config.SponsorMaster() {
		list, err := masterSponsorList()
		if err != nil {
			return nil, err
		}
		return activeSponsors(list, sponsorNow()), nil
	}
	raw, err := cachedFeedList()
	if err != nil {
		return nil, err
	}
	return activeSponsors(raw, sponsorNow()), nil
}

// masterSponsorList builds the payload list from the local sponsors table
// (master mode). Only rows SponsorVisibleAt admits are included; the
// stored fork-shaped logo value ("sponsor-logo/<name>") is reduced to the
// bare file name activeSponsors expects.
func masterSponsorList() (*SponsorList, error) {
	out := &SponsorList{Sponsors: []Sponsor{}}
	if database.GetDB() == nil {
		return out, nil
	}
	var rows []model.Sponsor
	if err := database.GetDB().Model(&model.Sponsor{}).
		Order("sort_order asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	now := sponsorNow()
	for i := range rows {
		r := &rows[i]
		if !SponsorVisibleAt(r, now) {
			continue
		}
		sp := Sponsor{
			ID:    strconv.Itoa(r.Id),
			Name:  r.Name,
			Slots: []string{"dashboard", "page", "login"},
			Logo:  strings.TrimPrefix(r.Logo, "sponsor-logo/"),
			Title: map[string]string{},
			Text:  map[string]string{},
			Link:  r.Link,
			StartTime: r.StartTime,
			EndTime:   r.EndTime,
		}
		if r.FromAt > 0 {
			from := time.Unix(r.FromAt, 0).UTC()
			sp.From = &from
		}
		if r.UntilAt > 0 {
			sp.Until = time.Unix(r.UntilAt, 0).UTC()
		} else {
			// v3's payload requires an until; an unset campaign end means
			// "no end", rendered as a far-future date.
			sp.Until = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		out.Sponsors = append(out.Sponsors, sp)
	}
	return out, nil
}

// cachedFeedList reads the distributed feed cache: no row yet (never
// fetched) yields the empty list; an undecodable row also yields empty
// (with a log line) rather than failing the login page.
func cachedFeedList() (*SponsorList, error) {
	out := &SponsorList{Sponsors: []Sponsor{}}
	if database.GetDB() == nil {
		return out, nil
	}
	row := &model.SponsorFeedCache{}
	err := database.GetDB().Model(&model.SponsorFeedCache{}).First(row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return out, nil
		}
		return nil, err
	}
	var list SponsorList
	if err := json.Unmarshal([]byte(row.Payload), &list); err != nil {
		logger.Warning("sponsor feed cache is undecodable, serving empty list:", err)
		return out, nil
	}
	if list.Sponsors == nil {
		list.Sponsors = []Sponsor{}
	}
	return &list, nil
}

// --- visibility: campaign dates + Tehran daily window -------------------------

// sponsorTimePattern is the strict stored shape of a window bound: HH:MM,
// 00:00–23:59, always two digits per field.
var sponsorTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// parseSponsorTime converts a strict "HH:MM" value to minutes of day.
func parseSponsorTime(v string) (int, bool) {
	if !sponsorTimePattern.MatchString(v) {
		return 0, false
	}
	return int(v[0]-'0')*600 + int(v[1]-'0')*60 + int(v[3]-'0')*10 + int(v[4]-'0'), true
}

// ValidateSponsorWindow checks a create/update window: both bounds empty
// (no window) or both strict HH:MM. One bound alone is refused.
func ValidateSponsorWindow(startTime, endTime string) error {
	if startTime == "" && endTime == "" {
		return nil
	}
	_, sok := parseSponsorTime(startTime)
	_, eok := parseSponsorTime(endTime)
	if !sok || !eok {
		return errors.New("sponsor display window must be start and end times in HH:MM format | بازه نمایش اسپانسر باید ساعت شروع و پایان به قالب HH:MM باشد")
	}
	return nil
}

// sponsorTehran is the zone every daily window is evaluated in. The
// embedded tzdata makes the load succeed even with no system timezone
// database; UTC is the last-resort fallback.
var sponsorTehran = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		return time.UTC
	}
	return loc
}()

// sponsorWindowVisibleAt reports whether the daily window (start/end
// "HH:MM") admits instant t, evaluated in Asia/Tehran: start < end is
// [start, end); start > end crosses midnight (m >= start OR m < end);
// start == end is the whole day. Unparseable values = no window.
func sponsorWindowVisibleAt(startTime, endTime string, t time.Time) bool {
	start, sok := parseSponsorTime(startTime)
	end, eok := parseSponsorTime(endTime)
	if !sok || !eok {
		return true
	}
	lt := t.In(sponsorTehran)
	m := lt.Hour()*60 + lt.Minute()
	switch {
	case start < end:
		return start <= m && m < end
	case start > end:
		return m >= start || m < end
	default:
		return true
	}
}

// SponsorVisibleAt reports whether a master-table sponsor would render at
// instant t: enabled, inside its campaign dates (FromAt/UntilAt, 0 =
// unset), and inside its daily Tehran window.
func SponsorVisibleAt(sp *model.Sponsor, t time.Time) bool {
	if sp == nil || !sp.Enable {
		return false
	}
	if sp.FromAt > 0 && t.Unix() < sp.FromAt {
		return false
	}
	if sp.UntilAt > 0 && t.Unix() >= sp.UntilAt {
		return false
	}
	return sponsorWindowVisibleAt(sp.StartTime, sp.EndTime, t)
}

// --- feed fetcher (distributed mode) ------------------------------------------

// sponsorFeedEnvelope is the master endpoint's wire shape: the standard
// {success, obj} envelope around a SponsorList. A bare SponsorList body is
// also accepted, so a statically hosted copy of the feed still works.
type sponsorFeedEnvelope struct {
	Success bool         `json:"success"`
	Obj     *SponsorList `json:"obj"`
}

// sponsorFeedURL resolves the feed endpoint at call time: the test hook
// wins, else config (env override or the build-time default).
func sponsorFeedURL() string {
	if sponsorsURL != "" {
		return sponsorsURL
	}
	return config.SponsorFeedURL()
}

// FetchSponsorFeed fetches the master feed once and, on success, replaces
// the DB cache with it. It is a no-op in master mode. A successful answer
// REPLACES the cache — including an empty sponsor list, which clears the
// display (the master saying "no strip" is an answer, not an outage).
// Any transport or parse failure keeps the previous cache untouched.
func FetchSponsorFeed() {
	if config.SponsorMaster() {
		return
	}
	if database.GetDB() == nil {
		return
	}
	body, err := fetchLimited(sponsorFeedURL(), maxSponsorsBytes)
	if err != nil {
		logger.Warning("sponsor feed fetch failed, keeping cached list:", err)
		return
	}
	list, err := parseSponsorFeed(body)
	if err != nil {
		logger.Warning("sponsor feed: malformed payload, keeping cached list:", err)
		return
	}
	payload, err := json.Marshal(list)
	if err != nil {
		logger.Warning("sponsor feed: could not encode list, keeping cached list:", err)
		return
	}
	db := database.GetDB()
	row := &model.SponsorFeedCache{}
	err = db.Model(&model.SponsorFeedCache{}).First(row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = db.Create(&model.SponsorFeedCache{Payload: string(payload), FetchedAt: sponsorNow().Unix()}).Error
	case err == nil:
		err = db.Model(&model.SponsorFeedCache{}).Where("id = ?", row.Id).
			Updates(map[string]any{"payload": string(payload), "fetched_at": sponsorNow().Unix()}).Error
	}
	if err != nil {
		logger.Warning("sponsor feed: could not store list:", err)
	}
}

func parseSponsorFeed(body []byte) (*SponsorList, error) {
	var env sponsorFeedEnvelope
	if err := json.Unmarshal(body, &env); err == nil && env.Obj != nil {
		if !env.Success {
			return nil, errors.New("feed envelope reports success=false")
		}
		if env.Obj.Sponsors == nil {
			env.Obj.Sponsors = []Sponsor{}
		}
		return env.Obj, nil
	}
	var list SponsorList
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	if list.Sponsors == nil {
		list.Sponsors = []Sponsor{}
	}
	return &list, nil
}

// StartSponsorFeedFetcher launches the distributed-mode feed loop: one
// fetch shortly after startup, then one every sponsorFeedInterval. The
// master check lives inside FetchSponsorFeed, so starting it on a master
// panel is harmless.
func StartSponsorFeedFetcher() {
	go func() {
		time.Sleep(5 * time.Second)
		FetchSponsorFeed()
		ticker := time.NewTicker(sponsorFeedInterval)
		defer ticker.Stop()
		for range ticker.C {
			FetchSponsorFeed()
		}
	}()
}

// --- logos ---------------------------------------------------------------------

// GetSponsorLogo returns the image bytes for a logo of a currently active
// sponsor, proxied through this panel: master mode reads the uploaded
// file; distributed mode fetches the master's absolute logo URL (from the
// cached feed) and caches it in memory.
func (s *PanelService) GetSponsorLogo(name string) ([]byte, string, error) {
	// Validated here, not only via list membership, so name can never carry a path or URL.
	if !sponsorLogoRe.MatchString(name) {
		return nil, "", ErrSponsorLogoUnknown
	}
	sponsors, err := s.GetSponsors()
	if err != nil {
		return nil, "", err
	}
	if !sponsors.hasLogo(name) {
		return nil, "", ErrSponsorLogoUnknown
	}
	logosMu.Lock()
	defer logosMu.Unlock()
	now := sponsorNow()
	l, ok := logos[name]
	if ok && !config.IsDebug() && now.Before(l.retryAt) {
		return l.data, l.contentType, l.err
	}
	data, contentType, err := fetchSponsorLogo(name, sponsors)
	switch {
	case err == nil:
		l = sponsorLogo{data: data, contentType: contentType, retryAt: now.Add(sponsorsTTL)}
	case l.data != nil:
		l.retryAt = now.Add(sponsorsErrTTL)
	default:
		l = sponsorLogo{err: err, retryAt: now.Add(sponsorsErrTTL)}
	}
	// Logos that left the active list go with every store, so the cache never outgrows maxSponsorLogos.
	maps.DeleteFunc(logos, func(cached string, _ sponsorLogo) bool { return !sponsors.hasLogo(cached) })
	logos[name] = l
	return l.data, l.contentType, l.err
}

func (list *SponsorList) hasLogo(name string) bool {
	return slices.ContainsFunc(list.Sponsors, func(sp Sponsor) bool {
		return sp.Logo == sponsorLogoPath+name || strings.HasSuffix(sp.Logo, sponsorLogoPath+name)
	})
}

func fetchSponsorLogo(name string, sponsors *SponsorList) ([]byte, string, error) {
	var data []byte
	var err error
	switch {
	case config.SponsorMaster():
		data, err = os.ReadFile(filepath.Join(SponsorLogoDir(), name))
		if err != nil {
			return nil, "", ErrSponsorLogoUnknown
		}
	case sponsorLogoBase != "":
		// Test hook (pre-§9 harness shape).
		data, err = fetchLimited(sponsorLogoBase+name, maxLogoBytes)
		if err != nil {
			return nil, "", err
		}
	default:
		// Distributed: the logo's absolute URL on the master, from the
		// cached feed payload this panel already trusts for display.
		url := ""
		for _, sp := range sponsors.Sponsors {
			if strings.HasSuffix(sp.Logo, sponsorLogoPath+name) && strings.Contains(sp.Logo, "://") {
				url = sp.Logo
				break
			}
		}
		if url == "" {
			return nil, "", ErrSponsorLogoUnknown
		}
		data, err = fetchLimited(url, maxLogoBytes)
		if err != nil {
			return nil, "", err
		}
	}
	contentType, err := sponsorLogoContentType(data)
	if err != nil {
		return nil, "", fmt.Errorf("sponsor logo %s: %w", name, err)
	}
	return data, contentType, nil
}

// sponsorLogoContentType sniffs the real type of logo bytes. The claimed
// filename and Content-Type are never trusted: raster formats must match
// their magic bytes (http.DetectContentType), and SVG — undetectable that
// way — must carry an <svg> root and NO script anywhere in the file.
func sponsorLogoContentType(data []byte) (string, error) {
	switch http.DetectContentType(data) {
	case "image/png":
		return "image/png", nil
	case "image/jpeg":
		return "image/jpeg", nil
	case "image/webp":
		return "image/webp", nil
	}
	text := strings.TrimSpace(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})))
	lower := strings.ToLower(text)
	if strings.Contains(lower, "<script") {
		return "", errors.New("SVG logos may not contain scripts")
	}
	rest := lower
	for {
		switch {
		case strings.HasPrefix(rest, "<?xml"):
			end := strings.Index(rest, "?>")
			if end < 0 {
				return "", errors.New("that file is not a supported logo image (png, jpg, svg or webp)")
			}
			rest = strings.TrimSpace(rest[end+2:])
		case strings.HasPrefix(rest, "<!--"):
			end := strings.Index(rest, "-->")
			if end < 0 {
				return "", errors.New("that file is not a supported logo image (png, jpg, svg or webp)")
			}
			rest = strings.TrimSpace(rest[end+3:])
		case strings.HasPrefix(rest, "<!doctype"):
			end := strings.Index(rest, ">")
			if end < 0 {
				return "", errors.New("that file is not a supported logo image (png, jpg, svg or webp)")
			}
			rest = strings.TrimSpace(rest[end+1:])
		default:
			if strings.HasPrefix(rest, "<svg") {
				return "image/svg+xml", nil
			}
			return "", errors.New("that file is not a supported logo image (png, jpg, svg or webp)")
		}
	}
}

// SponsorLogoExt returns the canonical extension for sniffed logo bytes.
func SponsorLogoExt(data []byte) (string, error) {
	contentType, err := sponsorLogoContentType(data)
	if err != nil {
		return "", err
	}
	switch contentType {
	case "image/png":
		return ".png", nil
	case "image/jpeg":
		return ".jpg", nil
	case "image/webp":
		return ".webp", nil
	default:
		return ".svg", nil
	}
}

// SponsorLogoDir is the one directory uploaded logo files live in: a
// dedicated folder next to the panel database.
func SponsorLogoDir() string {
	return filepath.Join(config.GetDBFolderPath(), "sponsor-logos")
}

// fetchLimited GETs url with a 10s timeout and a hard body cap.
func fetchLimited(url string, limit int) ([]byte, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s returned status %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", url, limit)
	}
	return body, nil
}

// --- active filtering -----------------------------------------------------------

func activeSponsors(raw *SponsorList, now time.Time) *SponsorList {
	out := &SponsorList{Sponsors: []Sponsor{}}
	if raw == nil {
		return out
	}
	if strings.HasPrefix(raw.Contact, "https://") {
		out.Contact = raw.Contact
	}
	logoNames := map[string]bool{}
	for _, sp := range raw.Sponsors {
		// A missing enable counts as on, so a forgotten field never hides a paid slot.
		disabled := sp.Enable != nil && !*sp.Enable
		notStarted := sp.From != nil && now.Before(*sp.From)
		if disabled || notStarted || sp.ID == "" || !now.Before(sp.Until) || !strings.HasPrefix(sp.Link, "https://") {
			continue
		}
		// §9 second gate: the daily Tehran window.
		if !sponsorWindowVisibleAt(sp.StartTime, sp.EndTime, now) {
			continue
		}
		slots := make([]string, 0, len(sp.Slots))
		for _, slot := range sp.Slots {
			if sponsorSlots[slot] {
				slots = append(slots, slot)
			}
		}
		if len(slots) == 0 {
			continue
		}
		// A bad or surplus logo drops only the logo; the paid slot renders with its initial.
		// An absolute logo URL (a distributed panel's cached feed item,
		// pointing at the master's proxy route) is kept verbatim.
		switch {
		case strings.Contains(sp.Logo, "://") && (logoNames[sp.Logo] || len(logoNames) < maxSponsorLogos):
			// keep as-is, but the distinct-logo cap still applies: the
			// feed must not decide how many logos this panel caches.
			logoNames[sp.Logo] = true
		case strings.Contains(sp.Logo, "://"):
			sp.Logo = ""
		case sponsorLogoRe.MatchString(sp.Logo) && (logoNames[sp.Logo] || len(logoNames) < maxSponsorLogos):
			logoNames[sp.Logo] = true
			sp.Logo = sponsorLogoPath + sp.Logo
		default:
			sp.Logo = ""
		}
		sp.Slots = slots
		out.Sponsors = append(out.Sponsors, sp)
	}
	return out
}
