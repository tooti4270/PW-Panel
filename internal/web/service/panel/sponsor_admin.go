package panel

// §9 sponsor MANAGEMENT (master only), ported from the fork's
// web/service/sponsor.go. Every management method is gated by
// requireSponsorManage, IN THIS ORDER:
//
//  1. MASTER GATE (config.SponsorMaster) — a distributed panel refuses
//     EVERYONE, even its own super admin, with ErrSponsorNotMaster: the
//     list they would edit is never displayed anywhere.
//  2. SUPER-ADMIN GATE — on the master, only the super admin manages.
//
// Display is not management and is never gated (see sponsor.go).

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"

	"gorm.io/gorm"
)

var (
	ErrSponsorForbidden = errors.New("only a super admin may manage sponsors | فقط مدیر اصلی می‌تواند اسپانسرها را مدیریت کند")
	// ErrSponsorNotMaster refuses every sponsor MANAGEMENT call on a
	// distributed panel. Checked BEFORE the super-admin gate.
	ErrSponsorNotMaster = errors.New("sponsors are managed on the master panel only | اسپانسرها فقط از پنل اصلی مدیریت می‌شوند")
	ErrSponsorNotFound  = errors.New("sponsor not found")
)

// MaxSponsorLogoSize caps an uploaded logo (fork: 256 KB).
const MaxSponsorLogoSize = 256 << 10

// sponsorLogoNamePattern is the full shape of a server-generated logo file
// name: 32 lowercase hex chars and one allow-listed extension.
var sponsorLogoNamePattern = regexp.MustCompile(`^[a-f0-9]{32}\.(png|jpg|svg|webp)$`)

// sponsorLogoPathPrefix prefixes a generated file name to form the value
// stored in model.Sponsor.Logo.
const sponsorLogoPathPrefix = "sponsor-logo/"

func requireSponsorSuper(caller *model.User) error {
	if caller == nil || !caller.IsSuperAdmin {
		return ErrSponsorForbidden
	}
	return nil
}

func requireSponsorMaster() error {
	if !config.SponsorMaster() {
		return ErrSponsorNotMaster
	}
	return nil
}

// requireSponsorManage is the combined management gate, in order: master
// first, then super admin.
func requireSponsorManage(caller *model.User) error {
	if err := requireSponsorMaster(); err != nil {
		return err
	}
	return requireSponsorSuper(caller)
}

// SponsorMasterMode reports the panel's sponsor mode (for tests and the
// controller's 404 mapping).
func SponsorMasterMode() bool { return config.SponsorMaster() }

// --- validation -----------------------------------------------------------------

// validateSponsorLink: empty is allowed (name/logo-only entry); otherwise
// https only (§9/fork-v3 contract: no other scheme reaches the login page).
func validateSponsorLink(link string) error {
	if link == "" {
		return nil
	}
	if len(link) > 2048 {
		return errors.New("sponsor link is too long")
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.Scheme != "https" {
		return errors.New("sponsor link must be an https:// URL")
	}
	return nil
}

// validateSponsorLogo: empty (text-only) or exactly a path this panel's
// own upload endpoint generated.
func validateSponsorLogo(logo string) error {
	if logo == "" {
		return nil
	}
	name, ok := strings.CutPrefix(logo, sponsorLogoPathPrefix)
	if !ok || !sponsorLogoNamePattern.MatchString(name) {
		return errors.New("sponsor logo must be a file uploaded through the panel")
	}
	return nil
}

func validateSponsorFields(name, logo, link, startTime, endTime string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("sponsor name is required")
	}
	if len(name) > 128 {
		return "", errors.New("sponsor name is too long")
	}
	if err := validateSponsorLogo(logo); err != nil {
		return "", err
	}
	if err := validateSponsorLink(link); err != nil {
		return "", err
	}
	if err := ValidateSponsorWindow(startTime, endTime); err != nil {
		return "", err
	}
	return name, nil
}

// --- CRUD -----------------------------------------------------------------------

// MasterSponsor is the management view of one master-table row: the stored
// fields plus the computed VisibleNow.
type MasterSponsor struct {
	Id         int        `json:"id"`
	Name       string     `json:"name"`
	Logo       string     `json:"logo"`
	Link       string     `json:"link"`
	SortOrder  int        `json:"sortOrder"`
	Enable     bool       `json:"enable"`
	StartTime  string     `json:"startTime"`
	EndTime    string     `json:"endTime"`
	From       *time.Time `json:"from,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
	VisibleNow bool       `json:"visibleNow"`
}

func masterSponsorView(r *model.Sponsor, now time.Time) MasterSponsor {
	v := MasterSponsor{
		Id: r.Id, Name: r.Name, Logo: r.Logo, Link: r.Link,
		SortOrder: r.SortOrder, Enable: r.Enable,
		StartTime: r.StartTime, EndTime: r.EndTime,
		VisibleNow: SponsorVisibleAt(r, now),
	}
	if r.FromAt > 0 {
		t := time.Unix(r.FromAt, 0).UTC()
		v.From = &t
	}
	if r.UntilAt > 0 {
		t := time.Unix(r.UntilAt, 0).UTC()
		v.Until = &t
	}
	return v
}

// SponsorInput is one create/update payload (the management form posts the
// full row).
type SponsorInput struct {
	Name      string
	Logo      string
	Link      string
	SortOrder int
	Enable    bool
	StartTime string
	EndTime   string
	From      *time.Time
	Until     *time.Time
}

func (in *SponsorInput) campaignUnix() (int64, int64) {
	var from, until int64
	if in.From != nil {
		from = in.From.Unix()
	}
	if in.Until != nil {
		until = in.Until.Unix()
	}
	return from, until
}

// ListSponsors is the management list: every sponsor, enabled or not, in
// strip order, with VisibleNow computed per row.
func (s *PanelService) ListSponsors(caller *model.User) ([]MasterSponsor, error) {
	if err := requireSponsorManage(caller); err != nil {
		return nil, err
	}
	rows := []model.Sponsor{}
	if err := database.GetDB().Model(&model.Sponsor{}).
		Order("sort_order asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	now := sponsorNow()
	out := make([]MasterSponsor, 0, len(rows))
	for i := range rows {
		out = append(out, masterSponsorView(&rows[i], now))
	}
	return out, nil
}

// CreateSponsor adds one sponsor. A zero SortOrder appends to the end.
func (s *PanelService) CreateSponsor(caller *model.User, in SponsorInput) (*MasterSponsor, error) {
	if err := requireSponsorManage(caller); err != nil {
		return nil, err
	}
	name, err := validateSponsorFields(in.Name, in.Logo, in.Link, in.StartTime, in.EndTime)
	if err != nil {
		return nil, err
	}
	db := database.GetDB()
	sortOrder := in.SortOrder
	if sortOrder == 0 {
		var max int
		if err := db.Model(&model.Sponsor{}).
			Select("COALESCE(MAX(sort_order), 0)").Scan(&max).Error; err != nil {
			return nil, err
		}
		sortOrder = max + 1
	}
	from, until := in.campaignUnix()
	sp := &model.Sponsor{Name: name, Logo: in.Logo, Link: in.Link, SortOrder: sortOrder,
		Enable: in.Enable, StartTime: in.StartTime, EndTime: in.EndTime, FromAt: from, UntilAt: until}
	if err := db.Create(sp).Error; err != nil {
		return nil, err
	}
	v := masterSponsorView(sp, sponsorNow())
	return &v, nil
}

// UpdateSponsor edits one sponsor's fields wholesale.
func (s *PanelService) UpdateSponsor(caller *model.User, id int, in SponsorInput) error {
	if err := requireSponsorManage(caller); err != nil {
		return err
	}
	name, err := validateSponsorFields(in.Name, in.Logo, in.Link, in.StartTime, in.EndTime)
	if err != nil {
		return err
	}
	from, until := in.campaignUnix()
	res := database.GetDB().Model(&model.Sponsor{}).Where("id = ?", id).
		Updates(map[string]any{
			"name": name, "logo": in.Logo, "link": in.Link,
			"sort_order": in.SortOrder, "enable": in.Enable,
			"start_time": in.StartTime, "end_time": in.EndTime,
			"from_at": from, "until_at": until,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrSponsorNotFound
	}
	return nil
}

// DeleteSponsor removes one sponsor and, when no remaining sponsor uses
// its logo file, the file too.
func (s *PanelService) DeleteSponsor(caller *model.User, id int) error {
	if err := requireSponsorManage(caller); err != nil {
		return err
	}
	db := database.GetDB()
	sp := &model.Sponsor{}
	if err := db.Model(&model.Sponsor{}).Where("id = ?", id).First(sp).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSponsorNotFound
		}
		return err
	}
	if err := db.Delete(sp).Error; err != nil {
		return err
	}
	if sp.Logo != "" {
		var n int64
		if err := db.Model(&model.Sponsor{}).Where("logo = ?", sp.Logo).Count(&n).Error; err == nil && n == 0 {
			removeSponsorLogoFile(sp.Logo)
		}
	}
	return nil
}

// ReorderSponsors persists a new strip order: ids[i] gets SortOrder i+1.
// Every id must name an existing sponsor.
func (s *PanelService) ReorderSponsors(caller *model.User, ids []int) error {
	if err := requireSponsorManage(caller); err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("no sponsors to reorder")
	}
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return errors.New("invalid sponsor order")
		}
		seen[id] = true
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			res := tx.Model(&model.Sponsor{}).Where("id = ?", id).
				Update("sort_order", i+1)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrSponsorNotFound
			}
		}
		return nil
	})
}

// --- logo upload ------------------------------------------------------------------

// SaveSponsorLogo stores one uploaded logo and returns the value to keep
// in Sponsor.Logo ("sponsor-logo/<generated name>"). The name is 128
// random bits generated here — the uploader's filename is never used.
func (s *PanelService) SaveSponsorLogo(caller *model.User, r io.Reader) (string, error) {
	if err := requireSponsorManage(caller); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxSponsorLogoSize+1))
	if err != nil {
		return "", fmt.Errorf("logo upload failed: %w", err)
	}
	if len(data) == 0 {
		return "", errors.New("that file is empty")
	}
	if len(data) > MaxSponsorLogoSize {
		return "", fmt.Errorf("that logo is larger than the %d KB limit", MaxSponsorLogoSize>>10)
	}
	ext, err := SponsorLogoExt(data)
	if err != nil {
		return "", err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	name := hex.EncodeToString(raw[:]) + ext
	dir := SponsorLogoDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		return "", err
	}
	return sponsorLogoPathPrefix + name, nil
}

func removeSponsorLogoFile(logo string) {
	name, ok := strings.CutPrefix(logo, sponsorLogoPathPrefix)
	if !ok || !sponsorLogoNamePattern.MatchString(name) {
		return
	}
	_ = os.Remove(filepath.Join(SponsorLogoDir(), name))
}
