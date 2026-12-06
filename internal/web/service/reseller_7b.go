package service

// §7b surfaces on the §7a foundation: account templates + template-only
// funnel, sub-resellers (one level, carve-out funding), and reseller
// branding. Fork sources: reseller_template.go, reseller_subreseller.go.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/util/crypto"
)

var (
	ErrTemplateRequired    = errors.New("this reseller must create accounts from an assigned template")
	ErrTemplateNotAssigned = errors.New("template not assigned to this reseller")
	ErrTemplateInbound     = errors.New("the template cannot be sold on the requested inbound")
	ErrTemplateNotFound    = errors.New("not found")
	ErrSubNotAllowed       = errors.New("this reseller may not create sub-resellers")
	ErrSubNesting          = errors.New("a sub-reseller cannot create sub-resellers")
	ErrSubClawback         = errors.New("cannot take back more than the sub-reseller still has available")
	ErrSubCapOverParent    = errors.New("a sub-reseller's cap may not exceed the parent's cap")
	ErrInvalidSubDomain    = errors.New("invalid subscription domain")
)

// ---------- templates ----------

func DecodeTemplateInbounds(raw string) []int {
	var ids []int
	_ = json.Unmarshal([]byte(raw), &ids)
	return ids
}

func (s *ResellerService) ListTemplates() ([]model.AccountTemplate, error) {
	var rows []model.AccountTemplate
	return rows, database.GetDB().Order("id ASC").Find(&rows).Error
}

func (s *ResellerService) CreateTemplate(actor *model.User, t model.AccountTemplate, inboundIds []int) (*model.AccountTemplate, error) {
	if actor == nil || !(actor.IsSuperAdmin || actor.Can(model.PermManageResellers)) {
		return nil, ErrOnlySuperAdmin
	}
	if strings.TrimSpace(t.Name) == "" {
		return nil, errors.New("template name is required")
	}
	b, _ := json.Marshal(inboundIds)
	t.InboundIds = string(b)
	t.CreatedBy = actor.Id
	if err := database.GetDB().Create(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *ResellerService) DeleteTemplate(actor *model.User, id int) error {
	if actor == nil || !(actor.IsSuperAdmin || actor.Can(model.PermManageResellers)) {
		return ErrOnlySuperAdmin
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		_ = tx.Where("template_id = ?", id).Delete(&model.ResellerTemplate{}).Error
		return tx.Where("id = ?", id).Delete(&model.AccountTemplate{}).Error
	})
}

func (s *ResellerService) AssignedTemplateIds(userId int) ([]int, error) {
	var ids []int
	err := database.GetDB().Model(&model.ResellerTemplate{}).Where("reseller_id = ?", userId).Pluck("template_id", &ids).Error
	return ids, err
}

func (s *ResellerService) AssignTemplate(actor *model.User, resellerId, templateId int, assign bool) error {
	p, err := s.ProfileFor(resellerId)
	if err != nil {
		return ErrResellerNotFound
	}
	if !CanManageReseller(actor, p) && !(actor != nil && actor.Id == resellerId) {
		// A parent may assign its own templates to its subs via subs flow; here admin-only.
		return ErrOnlySuperAdmin
	}
	if assign {
		return database.GetDB().FirstOrCreate(&model.ResellerTemplate{}, model.ResellerTemplate{ResellerId: resellerId, TemplateId: templateId}).Error
	}
	return database.GetDB().Where("reseller_id = ? AND template_id = ?", resellerId, templateId).Delete(&model.ResellerTemplate{}).Error
}

// ApplyTemplateForCreate enforces template rules for a create and rewrites
// the client to the template shape. Returns the template in force (nil for
// a free-form create). A nonexistent template answers as not-assigned
// (anti-enumeration, fork parity).
func (s *ResellerService) ApplyTemplateForCreate(profile *model.ResellerProfile, templateId int, inboundIds []int, c *model.Client) (*model.AccountTemplate, error) {
	if templateId <= 0 {
		if profile.TemplateOnly {
			return nil, ErrTemplateRequired
		}
		return nil, nil
	}
	t := &model.AccountTemplate{}
	if err := database.GetDB().Where("id = ?", templateId).First(t).Error; err != nil {
		return nil, ErrTemplateNotAssigned
	}
	assigned, err := s.AssignedTemplateIds(profile.UserId)
	if err != nil {
		return nil, err
	}
	ok := false
	for _, id := range assigned {
		if id == templateId {
			ok = true
		}
	}
	if !ok {
		return nil, ErrTemplateNotAssigned
	}
	allowed := map[int]bool{}
	for _, id := range DecodeTemplateInbounds(t.InboundIds) {
		allowed[id] = true
	}
	if len(allowed) > 0 {
		for _, id := range inboundIds {
			if !allowed[id] {
				return nil, ErrTemplateInbound
			}
		}
	}
	c.TotalGB = t.TotalGB
	// Phase 4: the plan's emergency volume replaces any requested one,
	// exactly as TotalGB replaces the requested volume.
	c.EmergencyQuotaBytes = t.EmergencyBytes
	if profile.DaysPerGB <= 0 && t.DurationDays > 0 {
		c.ExpiryTime = time.Now().Add(time.Duration(t.DurationDays) * 24 * time.Hour).UnixMilli()
	}
	return t, nil
}

// MatchesTemplate reports whether a free-form create is template-shaped
// (used by tests / callers that pre-shape the client).
func TemplateMatches(t *model.AccountTemplate, totalBytes int64, inboundIds []int) bool {
	if t == nil || totalBytes != t.TotalGB {
		return false
	}
	allowed := map[int]bool{}
	for _, id := range DecodeTemplateInbounds(t.InboundIds) {
		allowed[id] = true
	}
	if len(allowed) == 0 {
		return true
	}
	for _, id := range inboundIds {
		if !allowed[id] {
			return false
		}
	}
	return true
}

// ---------- sub-resellers ----------

type SubSpec struct {
	Username          string `json:"username"`
	Password          string `json:"password"`
	Nickname          string `json:"nickname"`
	DaysPerGB         int    `json:"daysPerGb"`
	MinCreateGB       int    `json:"minCreateGb"`
	MinAddGB          int    `json:"minAddGb"`
	MaxClients        int    `json:"maxClients"`
	MaxCreateGB       int    `json:"maxCreateGb"`
	DeleteCreditBytes int64  `json:"deleteCreditBytes"`
	MaxSpeedKBs       int    `json:"maxSpeedKbs"`
	MaxIPCount        int    `json:"maxIpCount"`
	ExpireAt          int64  `json:"expireAt"`
	LowBalancePercent int    `json:"lowBalancePercent"`
	InboundIds        []int  `json:"inboundIds"`
}

func checkSubCaps(parent model.ResellerProfile, spec SubSpec) error {
	if parent.MaxCreateGB > 0 && (spec.MaxCreateGB <= 0 || spec.MaxCreateGB > parent.MaxCreateGB) {
		return fmt.Errorf("%w: maxCreateGb must be between 1 and %d", ErrSubCapOverParent, parent.MaxCreateGB)
	}
	if parent.MaxClients > 0 && (spec.MaxClients <= 0 || spec.MaxClients > parent.MaxClients) {
		return fmt.Errorf("%w: maxClients must be between 1 and %d", ErrSubCapOverParent, parent.MaxClients)
	}
	return nil
}

func (s *ResellerService) ownSub(parent *model.User, subId int) (*model.ResellerProfile, *model.ResellerProfile, error) {
	if parent == nil || !parent.IsReseller {
		return nil, nil, ErrNotAReseller
	}
	pp, err := s.ProfileFor(parent.Id)
	if err != nil {
		return nil, nil, err
	}
	sp, err := s.ProfileFor(subId)
	if err != nil || sp.ParentId != parent.Id {
		return nil, nil, ErrResellerNotFound
	}
	return sp, pp, nil
}

// CreateSubReseller: grant is CARVED from the parent — parent SpentBytes +=
// grant (so parent available drops by exactly the grant), sub allowance =
// grant. Sub inherits parent grants (copied) and parent's CreatedBy.
func (s *ResellerService) CreateSubReseller(parent *model.User, spec SubSpec, grantBytes int64) (*ResellerView, error) {
	if parent == nil || !parent.IsReseller {
		return nil, ErrNotAReseller
	}
	pp, err := s.ProfileFor(parent.Id)
	if err != nil {
		return nil, err
	}
	if pp.ParentId != 0 {
		return nil, ErrSubNesting
	}
	if !pp.AllowSubResellers {
		return nil, ErrSubNotAllowed
	}
	if grantBytes < 0 {
		return nil, errors.New("allowance cannot be negative")
	}
	if spec.Username == "" || spec.Password == "" {
		return nil, errors.New("username and password are required")
	}
	if err := checkSubCaps(*pp, spec); err != nil {
		return nil, err
	}
	if !pp.Unlimited && grantBytes > AvailableBytes(*pp) {
		return nil, shortBy(grantBytes, AvailableBytes(*pp))
	}
	var n int64
	if err := database.GetDB().Model(&model.User{}).Where("username = ?", spec.Username).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrUsernameTaken
	}
	hash, err := crypto.HashPasswordAsBcrypt(spec.Password)
	if err != nil {
		return nil, err
	}
	lbp := spec.LowBalancePercent
	if lbp == 0 {
		lbp = 10
	}
	u := &model.User{Username: spec.Username, Password: hash, Nickname: spec.Nickname, IsReseller: true, Enable: true, CreatedBy: pp.CreatedBy}
	sub := model.ResellerProfile{
		AllowanceBytes: grantBytes, DaysPerGB: spec.DaysPerGB, MinCreateGB: spec.MinCreateGB,
		MinAddGB: spec.MinAddGB, MaxClients: spec.MaxClients, MaxCreateGB: spec.MaxCreateGB,
		DeleteCreditBytes: spec.DeleteCreditBytes, MaxSpeedKBs: spec.MaxSpeedKBs, MaxIPCount: spec.MaxIPCount,
		ExpireAt: spec.ExpireAt, LowBalancePercent: lbp, ParentId: parent.Id, CreatedBy: pp.CreatedBy,
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		sub.UserId = u.Id
		if err := tx.Create(&sub).Error; err != nil {
			return err
		}
		if grantBytes > 0 {
			if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", parent.Id).
				Update("spent_bytes", gorm.Expr("spent_bytes + ?", grantBytes)).Error; err != nil {
				return err
			}
		}
		s.recordTx(tx, parent.Id, parent.Id, "sub_grant", grantBytes, 0, map[string]any{"subUserId": u.Id})
		s.recordTx(tx, u.Id, parent.Id, "create", 0, 0, nil)
		return nil
	})
	if err != nil {
		return nil, err
	}
	grants := spec.InboundIds
	if grants == nil {
		g, _ := s.GrantedInboundIds(parent.Id)
		for id := range g {
			grants = append(grants, id)
		}
	}
	_ = s.SetGrants(u.Id, grants)
	u.Password = ""
	return &ResellerView{User: *u, Profile: sub, AvailableBytes: AvailableBytes(sub), GrantedInboundIds: grants}, nil
}

func (s *ResellerService) ListSubs(parent *model.User) ([]ResellerView, error) {
	if parent == nil || !parent.IsReseller {
		return nil, ErrNotAReseller
	}
	var profiles []model.ResellerProfile
	if err := database.GetDB().Where("parent_id = ?", parent.Id).Find(&profiles).Error; err != nil {
		return nil, err
	}
	out := []ResellerView{}
	for i := range profiles {
		u := &model.User{}
		if err := database.GetDB().Where("id = ?", profiles[i].UserId).First(u).Error; err != nil {
			continue
		}
		u.Password, u.TwoFactorToken = "", ""
		n, _ := s.ActiveClientCount(u.Id)
		grantsMap, _ := s.GrantedInboundIds(u.Id)
		ids := []int{}
		for id := range grantsMap {
			ids = append(ids, id)
		}
		out = append(out, ResellerView{User: *u, Profile: profiles[i], AvailableBytes: AvailableBytes(profiles[i]), ActiveClients: n, LowBalance: LowBalance(profiles[i]), GrantedInboundIds: ids})
	}
	return out, nil
}

// AdjustSub moves allowance parent<->sub: positive carves more from the
// parent; negative claws back at most the sub's available.
func (s *ResellerService) AdjustSub(parent *model.User, subId int, deltaBytes int64) error {
	sp, pp, err := s.ownSub(parent, subId)
	if err != nil {
		return err
	}
	if deltaBytes > 0 && !pp.Unlimited && deltaBytes > AvailableBytes(*pp) {
		return shortBy(deltaBytes, AvailableBytes(*pp))
	}
	if deltaBytes < 0 && -deltaBytes > AvailableBytes(*sp) {
		return ErrSubClawback
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", parent.Id).
			Update("spent_bytes", gorm.Expr("spent_bytes + ?", deltaBytes)).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", subId).
			Update("allowance_bytes", gorm.Expr("allowance_bytes + ?", deltaBytes)).Error; err != nil {
			return err
		}
		s.recordTx(tx, parent.Id, parent.Id, "sub_adjust", deltaBytes, 0, map[string]any{"subUserId": subId})
		return nil
	})
}

// CloseSub settles back: the unused part of the carve (allowance - spent)
// returns to the parent (parent SpentBytes -= unused). Refused while the
// sub still owns clients.
func (s *ResellerService) CloseSub(parent *model.User, subId int) error {
	sp, _, err := s.ownSub(parent, subId)
	if err != nil {
		return err
	}
	if n, err := s.ActiveClientCount(subId); err != nil {
		return err
	} else if n > 0 {
		return ErrResellerHasClients
	}
	unused := AvailableBytes(*sp)
	if sp.Unlimited {
		unused = 0
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if unused > 0 {
			if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", parent.Id).
				Update("spent_bytes", gorm.Expr("spent_bytes - ?", unused)).Error; err != nil {
				return err
			}
		}
		s.recordTx(tx, parent.Id, parent.Id, "sub_settle", unused, 0, map[string]any{"subUserId": subId})
		_ = tx.Where("user_id = ?", subId).Delete(&model.InboundAccess{}).Error
		_ = tx.Where("reseller_id = ?", subId).Delete(&model.ResellerTemplate{}).Error
		_ = tx.Where("user_id = ?", subId).Delete(&model.ResellerProfile{}).Error
		return tx.Where("id = ?", subId).Delete(&model.User{}).Error
	})
}

// ---------- branding ----------

// Branding is a reseller's subscription presentation.
type Branding struct {
	SubDomain  string
	SubTitle   string
	SupportUrl string
}

// BrandingForEmail resolves the owning reseller's branding by client email
// via the ResellerClient ledger, cached for 30s so the sub/admin hot paths
// pay at most one small indexed lookup per email per window.
var brandingCache sync.Map // email(lower) -> brandingEntry
type brandingEntry struct {
	b  Branding
	at time.Time
}

func (s *ResellerService) BrandingForEmail(email string) Branding {
	key := strings.ToLower(email)
	if v, ok := brandingCache.Load(key); ok {
		if e := v.(brandingEntry); time.Since(e.at) < 30*time.Second {
			return e.b
		}
	}
	var b Branding
	row, err := s.LedgerRow(email)
	if err == nil {
		if p, err := s.ProfileFor(row.UserId); err == nil {
			b = Branding{SubDomain: p.SubDomain, SubTitle: p.SubTitle, SupportUrl: p.SupportUrl}
		}
	}
	brandingCache.Store(key, brandingEntry{b: b, at: time.Now()})
	return b
}

func InvalidateBranding(email string) { brandingCache.Delete(strings.ToLower(email)) }

// ApplyBrandingToLink replaces ONLY the host part of a subscription link
// with the reseller's SubDomain (which may itself carry a port); scheme,
// path and query are preserved (fork semantics).
func ApplyBrandingToLink(link string, b Branding) string {
	if b.SubDomain == "" || link == "" {
		return link
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return link
	}
	host := strings.TrimSpace(b.SubDomain)
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	host = strings.TrimSuffix(host, "/")
	if host == "" || strings.ContainsAny(host, "/?# ") {
		return link
	}
	u.Host = host
	return u.String()
}

func (s *ResellerService) SubLinkForClient(link, email string) string {
	return ApplyBrandingToLink(link, s.BrandingForEmail(email))
}

// ValidateSubDomain: host[:port] only, no scheme/path.
func ValidateSubDomain(d string) error {
	d = strings.TrimSpace(d)
	if d == "" {
		return nil
	}
	if strings.ContainsAny(d, "/?# ") || strings.Contains(d, "://") {
		return ErrInvalidSubDomain
	}
	return nil
}
