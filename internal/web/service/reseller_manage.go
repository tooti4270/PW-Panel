package service

// §7a reseller management (admin side): create/edit profile, recharge,
// silos, usage report data. Fork: web/service/reseller.go admin halves +
// reseller_silo.go + reseller_history.go.

import (
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/util/crypto"
)

// CanManageReseller: super admin manages all; a PermManageResellers admin
// manages only resellers they created (fork CreatedBy rule).
func CanManageReseller(actor *model.User, profile *model.ResellerProfile) bool {
	if actor == nil {
		return false
	}
	if actor.IsSuperAdmin {
		return true
	}
	if !actor.Can(model.PermManageResellers) {
		return false
	}
	return profile != nil && profile.CreatedBy == actor.Id
}

type ResellerView struct {
	User            model.User          `json:"user"`
	Profile         model.ResellerProfile `json:"profile"`
	AvailableBytes  int64               `json:"availableBytes"`
	ActiveClients   int64               `json:"activeClients"`
	LowBalance      bool                `json:"lowBalance"`
	GrantedInboundIds []int             `json:"grantedInboundIds"`
}

func (s *ResellerService) ListResellers(actor *model.User) ([]ResellerView, error) {
	if actor == nil || !(actor.IsSuperAdmin || actor.Can(model.PermManageResellers)) {
		return nil, ErrOnlySuperAdmin
	}
	var users []model.User
	q := database.GetDB().Where("is_reseller = ? AND deleted = ?", true, false)
	if !actor.IsSuperAdmin {
		q = q.Where("created_by = ?", actor.Id)
	}
	if err := q.Order("id ASC").Find(&users).Error; err != nil {
		return nil, err
	}
	out := make([]ResellerView, 0, len(users))
	for i := range users {
		users[i].Password, users[i].TwoFactorToken = "", ""
		p, err := s.ProfileFor(users[i].Id)
		if err != nil {
			continue
		}
		n, _ := s.ActiveClientCount(users[i].Id)
		grants, _ := s.GrantedInboundIds(users[i].Id)
		ids := make([]int, 0, len(grants))
		for id := range grants {
			ids = append(ids, id)
		}
		out = append(out, ResellerView{
			User: users[i], Profile: *p, AvailableBytes: AvailableBytes(*p),
			ActiveClients: n, LowBalance: LowBalance(*p), GrantedInboundIds: ids,
		})
	}
	return out, nil
}

type ResellerInput struct {
	Username          string  `json:"username"`
	Password          string  `json:"password"`
	Nickname          string  `json:"nickname"`
	AllowanceBytes    int64   `json:"allowanceBytes"`
	Unlimited         bool    `json:"unlimited"`
	DaysPerGB         int     `json:"daysPerGb"`
	MinCreateGB       int     `json:"minCreateGb"`
	MinAddGB          int     `json:"minAddGb"`
	MaxClients        int     `json:"maxClients"`
	MaxCreateGB       int     `json:"maxCreateGb"`
	DeleteCreditBytes int64   `json:"deleteCreditBytes"`
	MaxSpeedKBs       int     `json:"maxSpeedKbs"`
	MaxIPCount        int     `json:"maxIpCount"`
	ExpireAt          int64   `json:"expireAt"`
	LowBalancePercent int     `json:"lowBalancePercent"`
	PricingEnabled    bool    `json:"pricingEnabled"`
	PricePerGB        float64 `json:"pricePerGb"`
	Enable            *bool   `json:"enable"`
	InboundIds        []int   `json:"inboundIds"`
	AllowSubResellers bool    `json:"allowSubResellers"`
	TemplateOnly      bool    `json:"templateOnly"`
	SubDomain         string  `json:"subDomain"`
	SubTitle          string  `json:"subTitle"`
	SupportUrl        string  `json:"supportUrl"`
}

func profileFromInput(in ResellerInput) model.ResellerProfile {
	lbp := in.LowBalancePercent
	if lbp == 0 {
		lbp = 10
	}
	return model.ResellerProfile{
		AllowanceBytes: in.AllowanceBytes, Unlimited: in.Unlimited,
		DaysPerGB: in.DaysPerGB, MinCreateGB: in.MinCreateGB, MinAddGB: in.MinAddGB,
		MaxClients: in.MaxClients, MaxCreateGB: in.MaxCreateGB,
		DeleteCreditBytes: in.DeleteCreditBytes, MaxSpeedKBs: in.MaxSpeedKBs,
		MaxIPCount: in.MaxIPCount, ExpireAt: in.ExpireAt, LowBalancePercent: lbp,
		PricingEnabled: in.PricingEnabled, PricePerGB: in.PricePerGB,
		AllowSubResellers: in.AllowSubResellers, TemplateOnly: in.TemplateOnly,
		SubDomain: in.SubDomain, SubTitle: in.SubTitle, SupportUrl: in.SupportUrl,
	}
}

func (s *ResellerService) CreateReseller(actor *model.User, in ResellerInput) (*ResellerView, error) {
	if actor == nil || !(actor.IsSuperAdmin || actor.Can(model.PermManageResellers)) {
		return nil, ErrOnlySuperAdmin
	}
	if in.Username == "" || in.Password == "" {
		return nil, errors.New("username and password are required")
	}
	var n int64
	if err := database.GetDB().Model(&model.User{}).Where("username = ?", in.Username).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrUsernameTaken
	}
	hash, err := crypto.HashPasswordAsBcrypt(in.Password)
	if err != nil {
		return nil, err
	}
	enable := true
	if in.Enable != nil {
		enable = *in.Enable
	}
	u := &model.User{Username: in.Username, Password: hash, Nickname: in.Nickname, IsReseller: true, Enable: enable, CreatedBy: actor.Id}
	p := profileFromInput(in)
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		p.UserId = u.Id
		p.CreatedBy = actor.Id
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		s.recordTx(tx, u.Id, actor.Id, "create", 0, 0, nil)
		if in.AllowanceBytes > 0 {
			s.recordTx(tx, u.Id, actor.Id, "recharge", in.AllowanceBytes, 0, nil)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if in.InboundIds != nil {
		if err := s.SetGrants(u.Id, in.InboundIds); err != nil {
			return nil, err
		}
	}
	u.Password = ""
	return &ResellerView{User: *u, Profile: p, AvailableBytes: AvailableBytes(p), GrantedInboundIds: in.InboundIds}, nil
}

// UpdateReseller edits profile levers (never the cutoff bookkeeping, never
// SpentBytes) and records a limit_change row; then re-evaluates cutoff.
func (s *ResellerService) UpdateReseller(actor *model.User, userId int, in ResellerInput) error {
	p, err := s.ProfileFor(userId)
	if err != nil {
		return ErrResellerNotFound
	}
	if !CanManageReseller(actor, p) {
		return ErrOnlySuperAdmin
	}
	np := profileFromInput(in)
	updates := map[string]any{
		"allowance_bytes": np.AllowanceBytes, "unlimited": np.Unlimited,
		"days_per_gb": np.DaysPerGB, "min_create_gb": np.MinCreateGB, "min_add_gb": np.MinAddGB,
		"max_clients": np.MaxClients, "max_create_gb": np.MaxCreateGB,
		"delete_credit_bytes": np.DeleteCreditBytes, "max_speed_kbs": np.MaxSpeedKBs,
		"max_ip_count": np.MaxIPCount, "expire_at": np.ExpireAt,
		"low_balance_percent": np.LowBalancePercent, "pricing_enabled": np.PricingEnabled,
		"price_per_gb": np.PricePerGB,
		"allow_sub_resellers": np.AllowSubResellers, "template_only": np.TemplateOnly,
		"sub_domain": np.SubDomain, "sub_title": np.SubTitle, "support_url": np.SupportUrl,
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", userId).Updates(updates).Error; err != nil {
			return err
		}
		s.recordTx(tx, userId, actor.Id, "limit_change", np.AllowanceBytes-p.AllowanceBytes, 0,
			map[string]any{"allowanceBytes": np.AllowanceBytes})
		if in.Enable != nil || in.Nickname != "" || in.Password != "" {
			uu := map[string]any{"login_epoch": gorm.Expr("login_epoch + 1")}
			if in.Enable != nil {
				uu["enable"] = *in.Enable
			}
			if in.Nickname != "" {
				uu["nickname"] = in.Nickname
			}
			if in.Password != "" {
				hash, err := crypto.HashPasswordAsBcrypt(in.Password)
				if err != nil {
					return err
				}
				uu["password"] = hash
			}
			if err := tx.Model(&model.User{}).Where("id = ?", userId).Updates(uu).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if in.InboundIds != nil {
		if err := s.SetGrants(userId, in.InboundIds); err != nil {
			return err
		}
	}
	_, _ = s.EvaluateCutoffFor(userId, nil)
	return nil
}

func (s *ResellerService) DeleteReseller(actor *model.User, userId int) error {
	p, err := s.ProfileFor(userId)
	if err != nil {
		return ErrResellerNotFound
	}
	u := &model.User{}
	if database.GetDB().Where("id = ?", userId).First(u).Error == nil && u.Deleted {
		return ErrResellerNotFound
	}
	if !CanManageReseller(actor, p) {
		return ErrOnlySuperAdmin
	}
	if n, err := s.ActiveClientCount(userId); err != nil {
		return err
	} else if n > 0 {
		return ErrResellerHasClients
	}
	// Soft delete (wave-1): profile, silos, grants and the full ledger
	// history are preserved; only the login dies and the lists hide it.
	// (The pre-wave-1 code hard-deleted the profile + silos, erasing the
	// wallet record — the ledger rows pointed at a user that was gone.)
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		return softDeleteUserTx(tx, userId)
	})
}

// --- silos ---

func (s *ResellerService) ListSilos(userId int) ([]model.ResellerSilo, error) {
	var rows []model.ResellerSilo
	return rows, database.GetDB().Where("reseller_id = ?", userId).Order("id ASC").Find(&rows).Error
}

func (s *ResellerService) UpsertSilo(actor *model.User, silo model.ResellerSilo) error {
	p, err := s.ProfileFor(silo.ResellerId)
	if err != nil {
		return ErrResellerNotFound
	}
	if !CanManageReseller(actor, p) {
		return ErrOnlySuperAdmin
	}
	if silo.Coefficient <= 0 {
		silo.Coefficient = 1
	}
	existing := &model.ResellerSilo{}
	err = database.GetDB().Where("reseller_id = ? AND inbound_id = ?", silo.ResellerId, silo.InboundId).First(existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		silo.SpentBytes = 0
		return database.GetDB().Create(&silo).Error
	}
	if err != nil {
		return err
	}
	// SpentBytes is internal bookkeeping; an edit never resets it.
	return database.GetDB().Model(&model.ResellerSilo{}).Where("id = ?", existing.Id).Updates(map[string]any{
		"allowance_bytes": silo.AllowanceBytes, "coefficient": silo.Coefficient,
	}).Error
}

func (s *ResellerService) DeleteSilo(actor *model.User, id int) error {
	row := &model.ResellerSilo{}
	if err := database.GetDB().Where("id = ?", id).First(row).Error; err != nil {
		return ErrResellerNotFound
	}
	p, err := s.ProfileFor(row.ResellerId)
	if err != nil || !CanManageReseller(actor, p) {
		return ErrOnlySuperAdmin
	}
	// Accounts pinned to this silo keep their SiloId (fixed forever); deleting
	// the bucket is refused while any live ledger row points at it.
	var n int64
	if err := database.GetDB().Model(&model.ResellerClient{}).Where("silo_id = ?", id).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return errors.New("silo still has accounts charged against it")
	}
	return database.GetDB().Where("id = ?", id).Delete(&model.ResellerSilo{}).Error
}

// UsageReport: daily cumulative snapshots for one reseller.
func (s *ResellerService) UsageReport(userId int, days int) ([]model.ResellerDailyUsage, error) {
	if days <= 0 || days > 366 {
		days = 30
	}
	since := time.Now().AddDate(0, 0, -days).Unix()
	var rows []model.ResellerDailyUsage
	err := database.GetDB().Where("reseller_user_id = ? AND day >= ?", userId, since).
		Order("day ASC").Find(&rows).Error
	return rows, err
}
