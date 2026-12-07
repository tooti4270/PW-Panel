package service

// §7a reseller wallet + transactional charging, ported from the fork's
// web/service/reseller.go / reseller_silo.go / reseller_money.go and adapted
// to v3's data model:
//   - consumption is measured from xray.ClientTraffic Up+Down (v3 has no
//     AllTime column; the pair is the cumulative counter the traffic job
//     maintains, and ResellerClient.AllTimeBase stores its value at charge
//     time exactly as the fork stores AllTime).
//   - the charge seam is Prepare*/Rollback around ClientService funnels,
//     invoked by the client controller (the single HTTP entry for client
//     writes) — see controller/client_charge.go for the funnel inventory.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

type ResellerService struct{}

const oneGB = int64(1024 * 1024 * 1024)

var (
	ErrNotAReseller        = errors.New("that account is not a reseller")
	ErrResellerNotFound    = errors.New("reseller not found")
	ErrInsufficientBalance = errors.New("not enough traffic left on your balance")
	ErrBelowMinCreate      = errors.New("below the minimum traffic you may create an account with")
	ErrBelowMinAdd         = errors.New("below the minimum traffic you may add in one edit")
	ErrSpeedOverCap        = errors.New("above the maximum speed limit you may set on an account")
	ErrIPOverCap           = errors.New("above the maximum IP limit you may set on an account")
	ErrTooManyClients      = errors.New("you already have the maximum number of active accounts you may hold")
	ErrAboveMaxCreate      = errors.New("above the maximum traffic you may create an account with")
	ErrResellerExpired     = errors.New("this reseller account has expired; ask an admin to extend it")
	ErrUnlimitedAccount    = errors.New("you cannot create an account with unlimited traffic")
	ErrInvalidQuota        = errors.New("that traffic quota is not a number of bytes an account can hold")
	// ErrClientNotOwned deliberately reads as a plain not-found: foreign-owned
	// objects must be indistinguishable from nonexistent ones (IDOR discipline).
	ErrClientNotOwned     = errors.New("not found")
	ErrInboundNotGranted  = errors.New("not found")
	ErrResellerHasClients = errors.New("this reseller still owns accounts; delete them first")
)

func gbToBytes(gb int) int64 {
	if gb <= 0 {
		return 0
	}
	if int64(gb) > math.MaxInt64/oneGB {
		return math.MaxInt64
	}
	return int64(gb) * oneGB
}

// AvailableBytes: clamped at both ends (fork semantics).
func AvailableBytes(p model.ResellerProfile) int64 {
	if p.Unlimited {
		return 0
	}
	spent := p.SpentBytes
	if spent < 0 {
		spent = 0
	}
	if available := p.AllowanceBytes - spent; available > 0 {
		return available
	}
	return 0
}

func IsExpired(p model.ResellerProfile, now time.Time) bool {
	return p.ExpireAt > 0 && now.Unix() >= p.ExpireAt
}

func shortBy(want, available int64) error {
	short := want - available
	if short < 0 {
		short = 0
	}
	return fmt.Errorf("%w: short by %d bytes", ErrInsufficientBalance, short)
}

// --- silo arithmetic (fork reseller_silo.go) ---

func siloCoeff(s *model.ResellerSilo) float64 {
	if s == nil || s.Coefficient <= 0 {
		return 1
	}
	return s.Coefficient
}

func applyCoeff(raw int64, coeff float64) int64 {
	if raw <= 0 || coeff <= 0 || coeff == 1 {
		return raw
	}
	units := math.Ceil(float64(raw) * coeff)
	if units >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(units)
}

func rawFromCharged(charged int64, coeff float64) int64 {
	if charged <= 0 || coeff <= 0 || coeff == 1 {
		return charged
	}
	raw := math.Ceil(float64(charged) / coeff)
	if raw >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(raw)
}

func SiloAvailableBytes(s model.ResellerSilo) int64 {
	spent := s.SpentBytes
	if spent < 0 {
		spent = 0
	}
	if available := s.AllowanceBytes - spent; available > 0 {
		return available
	}
	return 0
}

// --- Quote (pure; fork reseller.go) ---

type QuoteInput struct {
	Profile       model.ResellerProfile
	Create        bool
	OldTotal      int64
	NewTotal      int64
	OldCharged    int64
	Consumed      int64
	CurrentExpiry int64
	NowMillis     int64
	Silo          *model.ResellerSilo
	Reset         bool
	ClearedBytes  int64
	// §7a: per-client field caps judged inside Quote so no funnel can skip them.
	SpeedDown int // KB/s; -1 = inherit (not judged), 0 = explicit unlimited
	SpeedUp   int
	LimitIP   int
	HasSpeed  bool // the caller posted an explicit speed override
	// OpenVPN Phase 4: emergency-pool bytes granted by this operation
	// (create: the plan's full emergency quota; update/add-on: the
	// positive increase over the traffic row's current quota). They
	// are charged through THIS quote — same wallet, same silo
	// coefficient, same reserve/rollback — never a parallel money
	// path. Min/max-create caps judge the account quota (NewTotal)
	// only; the balance check judges the combined charge.
	EmergencyBytes int64
}

type ChargeQuote struct {
	DeltaSpent    int64 // charged units (silo-weighted when Silo set)
	RawDeltaSpent int64 // raw bytes the customer actually received
	NewCharged    int64
	ForceExpiry   bool
	ExpiryTime    int64
}

func Quote(in QuoteInput) (ChargeQuote, error) {
	p := in.Profile
	// Field caps first: they are refusals about the request itself.
	if p.MaxSpeedKBs > 0 && in.HasSpeed {
		for _, v := range []int{in.SpeedDown, in.SpeedUp} {
			if v == 0 || v > p.MaxSpeedKBs {
				return ChargeQuote{}, ErrSpeedOverCap
			}
		}
	}
	if p.MaxIPCount > 0 && (in.LimitIP == 0 || in.LimitIP > p.MaxIPCount) {
		return ChargeQuote{}, ErrIPOverCap
	}
	available := AvailableBytes(p)
	unlimited := p.Unlimited
	coeff := 1.0
	if in.Silo != nil {
		coeff = siloCoeff(in.Silo)
		available = SiloAvailableBytes(*in.Silo)
		unlimited = false // a silo is a hard bucket; Unlimited never bypasses it
	}
	if in.Reset {
		cleared := in.ClearedBytes
		if cleared < 0 {
			cleared = 0
		}
		units := applyCoeff(cleared, coeff)
		if !unlimited && units > available {
			return ChargeQuote{}, shortBy(units, available)
		}
		q := ChargeQuote{DeltaSpent: units, NewCharged: in.OldCharged + units, RawDeltaSpent: cleared}
		q.ForceExpiry, q.ExpiryTime = forcedExpiry(p, in, cleared)
		return q, nil
	}
	if in.NewTotal < 0 {
		return ChargeQuote{}, ErrInvalidQuota
	}
	if in.NewTotal == 0 && (!unlimited || in.OldCharged > 0) {
		return ChargeQuote{}, ErrUnlimitedAccount
	}
	if in.EmergencyBytes < 0 {
		return ChargeQuote{}, ErrInvalidQuota
	}
	var q ChargeQuote
	var rawDelta int64
	switch {
	case in.Create:
		if min := gbToBytes(p.MinCreateGB); min > 0 && in.NewTotal < min {
			return ChargeQuote{}, fmt.Errorf("%w: %d GB", ErrBelowMinCreate, p.MinCreateGB)
		}
		if max := gbToBytes(p.MaxCreateGB); max > 0 && in.NewTotal > max {
			return ChargeQuote{}, fmt.Errorf("%w: %d GB", ErrAboveMaxCreate, p.MaxCreateGB)
		}
		units := applyCoeff(in.NewTotal+in.EmergencyBytes, coeff)
		if !unlimited && units > available {
			return ChargeQuote{}, shortBy(units, available)
		}
		q.DeltaSpent, q.NewCharged, rawDelta = units, units, in.NewTotal+in.EmergencyBytes
	case in.NewTotal >= in.OldTotal && in.EmergencyBytes > 0:
		// Emergency-only (or emergency + normal) increase: priced as
		// one add over the combined delta, min-add judged on it.
		delta := in.NewTotal - in.OldTotal + in.EmergencyBytes
		if min := gbToBytes(p.MinAddGB); min > 0 && delta < min {
			return ChargeQuote{}, fmt.Errorf("%w: %d GB", ErrBelowMinAdd, p.MinAddGB)
		}
		units := applyCoeff(delta, coeff)
		if !unlimited && units > available {
			return ChargeQuote{}, shortBy(units, available)
		}
		q.DeltaSpent, q.NewCharged, rawDelta = units, in.OldCharged+units, delta
	case in.NewTotal > in.OldTotal:
		delta := in.NewTotal - in.OldTotal
		if min := gbToBytes(p.MinAddGB); min > 0 && delta < min {
			return ChargeQuote{}, fmt.Errorf("%w: %d GB", ErrBelowMinAdd, p.MinAddGB)
		}
		if in.NewTotal > in.OldTotal {
			if max := gbToBytes(p.MaxCreateGB); max > 0 && in.NewTotal > max {
				return ChargeQuote{}, fmt.Errorf("%w: %d GB", ErrAboveMaxCreate, p.MaxCreateGB)
			}
		}
		units := applyCoeff(delta, coeff)
		if !unlimited && units > available {
			return ChargeQuote{}, shortBy(units, available)
		}
		q.DeltaSpent, q.NewCharged, rawDelta = units, in.OldCharged+units, delta
	case in.NewTotal < in.OldTotal:
		rawOldCharged := rawFromCharged(in.OldCharged, coeff)
		newChargedRaw := in.NewTotal
		if in.Consumed > newChargedRaw {
			newChargedRaw = in.Consumed // consumed bytes are never refunded
		}
		if newChargedRaw > rawOldCharged {
			newChargedRaw = rawOldCharged
		}
		newCharged := applyCoeff(newChargedRaw, coeff)
		if newCharged > in.OldCharged {
			newCharged = in.OldCharged
		}
		q.DeltaSpent = newCharged - in.OldCharged
		q.NewCharged = newCharged
		rawDelta = newChargedRaw - rawOldCharged
		if in.EmergencyBytes > 0 {
			// A normal-pool decrease combined with an emergency
			// increase: the refund above stands, the emergency part
			// is charged on top (the freed units count towards it).
			eUnits := applyCoeff(in.EmergencyBytes, coeff)
			if net := q.DeltaSpent + eUnits; !unlimited && net > available {
				return ChargeQuote{}, shortBy(net, available)
			}
			q.DeltaSpent += eUnits
			q.NewCharged += eUnits
			rawDelta += in.EmergencyBytes
		}
	default:
		q.NewCharged = in.OldCharged
	}
	q.RawDeltaSpent = rawDelta
	q.ForceExpiry, q.ExpiryTime = forcedExpiry(p, in, rawDelta)
	return q, nil
}

func forcedExpiry(p model.ResellerProfile, in QuoteInput, deltaSpent int64) (bool, int64) {
	if p.DaysPerGB <= 0 || deltaSpent == 0 || in.NewTotal <= 0 {
		return false, 0
	}
	base := in.CurrentExpiry
	if base < in.NowMillis {
		base = in.NowMillis
	}
	days := float64(deltaSpent) / float64(oneGB) * float64(p.DaysPerGB)
	ms := days * 24 * 60 * 60 * 1000
	const maxOffsetMs = int64(100*365*24) * 60 * 60 * 1000
	var out int64
	switch {
	case ms > float64(maxOffsetMs):
		out = base + maxOffsetMs
	case ms < float64(-maxOffsetMs):
		out = base - maxOffsetMs
	default:
		out = base + int64(ms)
	}
	if out < in.NowMillis {
		out = in.NowMillis
	}
	return true, out
}

// --- profile / ownership lookups ---

func (s *ResellerService) ProfileFor(userId int) (*model.ResellerProfile, error) {
	p := &model.ResellerProfile{}
	err := database.GetDB().Model(&model.ResellerProfile{}).Where("user_id = ?", userId).First(p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotAReseller
	}
	return p, err
}

func (s *ResellerService) LedgerRow(email string) (*model.ResellerClient, error) {
	row := &model.ResellerClient{}
	err := database.GetDB().Model(&model.ResellerClient{}).
		Where("LOWER(email) = LOWER(?)", email).First(row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrClientNotOwned
	}
	return row, err
}

func (s *ResellerService) OwnsClientEmail(email string, userId int) (bool, error) {
	var n int64
	err := database.GetDB().Model(&model.ResellerClient{}).
		Where("LOWER(email) = LOWER(?) AND user_id = ?", email, userId).Count(&n).Error
	return n > 0, err
}

// ClientOwner: 0 = house-owned.
func (s *ResellerService) ClientOwner(email string) (int, error) {
	row, err := s.LedgerRow(email)
	if errors.Is(err, ErrClientNotOwned) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return row.UserId, nil
}

func (s *ResellerService) OwnedEmails(userId int) (map[string]bool, error) {
	var emails []string
	err := database.GetDB().Model(&model.ResellerClient{}).Where("user_id = ?", userId).Pluck("email", &emails).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(emails))
	for _, e := range emails {
		out[strings.ToLower(e)] = true
	}
	return out, nil
}

func (s *ResellerService) AllOwnedEmails() (map[string]bool, error) {
	var emails []string
	err := database.GetDB().Model(&model.ResellerClient{}).Pluck("email", &emails).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(emails))
	for _, e := range emails {
		out[strings.ToLower(e)] = true
	}
	return out, nil
}

func (s *ResellerService) ActiveClientCount(userId int) (int64, error) {
	var n int64
	err := database.GetDB().Model(&model.ResellerClient{}).Where("user_id = ?", userId).Count(&n).Error
	return n, err
}

// UsageSnapshot: cumulative usage (Up+Down) per email. MUST be taken before a
// delete — the traffic row is the only proof of consumption.
func (s *ResellerService) UsageSnapshot(emails []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(emails) == 0 {
		return out, nil
	}
	var rows []xray.ClientTraffic
	if err := database.GetDB().Model(&xray.ClientTraffic{}).Where("email IN (?)", emails).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, ct := range rows {
		out[strings.ToLower(ct.Email)] = ct.Up + ct.Down
	}
	return out, nil
}

func (s *ResellerService) consumed(row *model.ResellerClient) (int64, error) {
	snap, err := s.UsageSnapshot([]string{row.Email})
	if err != nil {
		return 0, err
	}
	used := snap[strings.ToLower(row.Email)] - row.AllTimeBase
	if used < 0 {
		used = 0
	}
	return used, nil
}

// --- grants (direct inbound access; §8 group grants compose here) ---

func (s *ResellerService) GrantedInboundIds(userId int) (map[int]bool, error) {
	var ids []int
	err := database.GetDB().Model(&model.InboundAccess{}).Where("user_id = ?", userId).Pluck("inbound_id", &ids).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// EffectiveInboundIds is THE seam §8 extends: direct grants ∪ group grants.
// Group grants come from GroupService (the user's group assignments × group
// inbound membership). DIRECT WINS is not decided here — this set is the
// union used for access checks; GroupOnlyInboundIds reports which of these
// inbounds are reachable ONLY through a group (the black-box set), and
// GroupService.groupForCreate applies the direct-wins rule at creation.
func (s *ResellerService) EffectiveInboundIds(user *model.User) (map[int]bool, error) {
	if user == nil {
		return map[int]bool{}, nil
	}
	if user.IsSuperAdmin {
		return nil, nil // nil = unrestricted
	}
	out, err := s.GrantedInboundIds(user.Id)
	if err != nil {
		return nil, err
	}
	gs := &GroupService{}
	viaGroup, err := gs.GroupInboundIdsForUser(user.Id)
	if err != nil {
		return nil, err
	}
	for _, id := range viaGroup {
		out[id] = true
	}
	return out, nil
}

// GroupOnlyInboundIds is the §8 companion to EffectiveInboundIds: the
// inbounds in the effective set that are reachable ONLY through a group
// (no direct grant). Every read path must treat these as a black box for
// this caller (see GroupService.SanitizeInboundForGroupOnly and the
// inbound detail route's not-found rule).
func (s *ResellerService) GroupOnlyInboundIds(user *model.User) (map[int]bool, error) {
	gs := &GroupService{}
	return gs.GroupOnlyInboundIds(user)
}

func (s *ResellerService) SetGrants(userId int, inboundIds []int) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userId).Delete(&model.InboundAccess{}).Error; err != nil {
			return err
		}
		for _, id := range inboundIds {
			if err := tx.Create(&model.InboundAccess{UserId: userId, InboundId: id}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// --- money layer (reporting only; fork reseller_money.go rule) ---

// MoneyFor snapshots a charge's money value: raw GB × PricePerGB, only when
// pricing is enabled. Never gates anything.
func MoneyFor(p model.ResellerProfile, rawBytes int64) float64 {
	if !p.PricingEnabled || p.PricePerGB <= 0 || rawBytes <= 0 {
		return 0
	}
	return float64(rawBytes) / float64(oneGB) * p.PricePerGB
}

// --- history ---

func (s *ResellerService) recordTx(tx *gorm.DB, resellerId, actorId int, typ string, delta int64, moneyAmt float64, detail any) {
	var d string
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			d = string(b)
		}
	}
	row := &model.ResellerTransaction{
		ResellerUserId: resellerId, ActorUserId: actorId, Type: typ,
		DeltaBytes: delta, MoneyAmount: moneyAmt, Detail: d, CreatedAt: time.Now().Unix(),
	}
	if err := tx.Create(row).Error; err != nil {
		logger.Warning("reseller history write failed: ", err)
	}
}

func (s *ResellerService) RecordTx(resellerId, actorId int, typ string, delta int64, detail any) {
	s.recordTx(database.GetDB(), resellerId, actorId, typ, delta, 0, detail)
}

func (s *ResellerService) History(userId int, limit int) ([]model.ResellerTransaction, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows []model.ResellerTransaction
	err := database.GetDB().Model(&model.ResellerTransaction{}).
		Where("reseller_user_id = ?", userId).Order("id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// LowBalance: available below LowBalancePercent of allowance (fork rule;
// meaningless while Unlimited or allowance is 0).
func LowBalance(p model.ResellerProfile) bool {
	if p.Unlimited || p.AllowanceBytes <= 0 || p.LowBalancePercent <= 0 {
		return false
	}
	return AvailableBytes(p)*100 < p.AllowanceBytes*int64(p.LowBalancePercent)
}

func (s *ResellerService) checkLowBalanceCrossing(userId, actorId int, before *model.ResellerProfile) {
	if before == nil || LowBalance(*before) {
		return
	}
	after, err := s.ProfileFor(userId)
	if err != nil || !LowBalance(*after) {
		return
	}
	s.RecordTx(userId, actorId, "low_balance", 0, map[string]any{
		"availableBytes": AvailableBytes(*after), "allowanceBytes": after.AllowanceBytes,
		"percent": after.LowBalancePercent,
	})
}

func (s *ResellerService) profileBefore(userId int) *model.ResellerProfile {
	p, err := s.ProfileFor(userId)
	if err != nil {
		return nil
	}
	cp := *p
	return &cp
}

// --- the charge ticket ---

// ChargeTicket is a reservation already applied to the ledger. The funnel
// either lets it stand (the client write succeeded) or calls Rollback.
type ChargeTicket struct {
	Active      bool
	UserId      int
	Email       string
	InboundId   int
	SiloId      int
	Create      bool
	Quote       ChargeQuote
	PrevCharged int64
	SaleTxId    int
	// §8: the group this creation drew on (0 = not a group creation). The
	// pool row is recorded with the reservation and removed by Rollback.
	GroupId int
}

func addBucketSpent(tx *gorm.DB, userId, siloId int, delta int64) error {
	if delta == 0 {
		return nil
	}
	if siloId > 0 {
		return tx.Model(&model.ResellerSilo{}).Where("id = ?", siloId).
			Update("spent_bytes", gorm.Expr("spent_bytes + ?", delta)).Error
	}
	return tx.Model(&model.ResellerProfile{}).Where("user_id = ?", userId).
		Update("spent_bytes", gorm.Expr("spent_bytes + ?", delta)).Error
}

func (s *ResellerService) siloFor(userId, inboundId int, fixedSiloId int) (*model.ResellerSilo, error) {
	if fixedSiloId > 0 {
		row := &model.ResellerSilo{}
		if err := database.GetDB().Where("id = ?", fixedSiloId).First(row).Error; err != nil {
			return nil, err
		}
		return row, nil
	}
	row := &model.ResellerSilo{}
	err := database.GetDB().Where("reseller_id = ? AND inbound_id = ?", userId, inboundId).First(row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return row, err
}

func (s *ResellerService) prepare(user *model.User, email string, inboundId int, in QuoteInput, create bool, existing *model.ResellerClient) (ChargeTicket, error) {
	t := ChargeTicket{UserId: user.Id, Email: email, InboundId: inboundId, Create: create}
	if existing != nil {
		t.PrevCharged = existing.ChargedBytes
	}
	profile, err := s.ProfileFor(user.Id)
	if err != nil {
		return t, err
	}
	if IsExpired(*profile, time.Now()) {
		return t, ErrResellerExpired
	}
	silo, err := s.siloFor(user.Id, inboundId, func() int {
		if existing != nil {
			return existing.SiloId
		}
		return 0
	}())
	if err != nil {
		return t, err
	}
	in.Profile = *profile
	in.Silo = silo
	q, err := Quote(in)
	if err != nil {
		return t, err
	}
	t.Quote = q
	if silo != nil {
		t.SiloId = silo.Id
	}
	t.Active = true
	if err := s.reserve(&t, profile); err != nil {
		return ChargeTicket{}, err
	}
	return t, nil
}

func (s *ResellerService) reserve(t *ChargeTicket, profile *model.ResellerProfile) error {
	before := s.profileBefore(t.UserId)
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := addBucketSpent(tx, t.UserId, t.SiloId, t.Quote.DeltaSpent); err != nil {
			return err
		}
		if t.Create {
			var base int64
			snap, err := s.UsageSnapshot([]string{t.Email})
			if err == nil {
				base = snap[strings.ToLower(t.Email)]
			}
			return tx.Create(&model.ResellerClient{
				Email: t.Email, InboundId: t.InboundId, UserId: t.UserId,
				SiloId: t.SiloId, ChargedBytes: t.Quote.NewCharged, AllTimeBase: base,
			}).Error
		}
		return tx.Model(&model.ResellerClient{}).Where("email = ?", t.Email).
			Update("charged_bytes", t.Quote.NewCharged).Error
	})
	if err != nil {
		return err
	}
	// Sale row (money snapshot at charge time) for positive charges.
	if t.Quote.DeltaSpent > 0 && profile != nil {
		row := &model.ResellerTransaction{
			ResellerUserId: t.UserId, ActorUserId: t.UserId, Type: "sale",
			DeltaBytes: t.Quote.RawDeltaSpent, MoneyAmount: MoneyFor(*profile, t.Quote.RawDeltaSpent),
			Detail: fmt.Sprintf(`{"email":%q}`, t.Email), CreatedAt: time.Now().Unix(),
		}
		if err := database.GetDB().Create(row).Error; err == nil {
			t.SaleTxId = row.Id
		}
	}
	s.checkLowBalanceCrossing(t.UserId, t.UserId, before)
	return nil
}

// Rollback undoes a reservation whose client write failed.
func (s *ResellerService) Rollback(t ChargeTicket) error {
	// §8: the pool row recorded with the reservation goes first — it must
	// be removed even for an INACTIVE ticket (an admin assignee's group
	// creation carries a pool row but no wallet reservation).
	if t.GroupId > 0 && t.Email != "" {
		gs := &GroupService{}
		_ = gs.RollbackGroupClient(t.GroupId, t.Email)
	}
	if !t.Active {
		return nil
	}
	if t.SaleTxId > 0 {
		_ = database.GetDB().Where("id = ?", t.SaleTxId).Delete(&model.ResellerTransaction{}).Error
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := addBucketSpent(tx, t.UserId, t.SiloId, -t.Quote.DeltaSpent); err != nil {
			return err
		}
		if t.Create {
			return tx.Where("email = ?", t.Email).Delete(&model.ResellerClient{}).Error
		}
		return tx.Model(&model.ResellerClient{}).Where("email = ?", t.Email).
			Update("charged_bytes", t.PrevCharged).Error
	})
}

func quoteInputFor(c model.Client, old *model.ClientRecord, consumed int64, create bool) QuoteInput {
	in := QuoteInput{
		Create: create, NewTotal: c.TotalGB, CurrentExpiry: c.ExpiryTime,
		NowMillis: time.Now().UnixMilli(), LimitIP: c.LimitIP, HasSpeed: true,
		SpeedDown: c.SpeedLimitDown, SpeedUp: c.SpeedLimitUp, Consumed: consumed,
	}
	if create {
		// Phase 4: a create charges the plan's full emergency quota
		// alongside the normal volume, through the same quote.
		in.EmergencyBytes = c.EmergencyQuotaBytes
	}
	if old != nil {
		in.OldTotal = old.TotalGB
		in.CurrentExpiry = old.ExpiryTime
	}
	return in
}

// PrepareClientCreate prices a create for a reseller caller. Non-reseller
// callers get an inactive ticket (explicit super/admin bypass — house money).
// inboundId is the home inbound: grants, silo and MaxClients are judged here.
func (s *ResellerService) PrepareClientCreate(user *model.User, email string, inboundId int, c model.Client) (ChargeTicket, error) {
	if user == nil || !user.IsReseller {
		return ChargeTicket{}, nil
	}
	grants, err := s.EffectiveInboundIds(user)
	if err != nil {
		return ChargeTicket{}, err
	}
	if grants != nil && !grants[inboundId] {
		return ChargeTicket{}, ErrInboundNotGranted
	}
	profile, err := s.ProfileFor(user.Id)
	if err != nil {
		return ChargeTicket{}, err
	}
	if profile.MaxClients > 0 {
		n, err := s.ActiveClientCount(user.Id)
		if err != nil {
			return ChargeTicket{}, err
		}
		if n >= int64(profile.MaxClients) {
			return ChargeTicket{}, ErrTooManyClients
		}
	}
	return s.prepare(user, email, inboundId, quoteInputFor(c, nil, 0, true), true, nil)
}

// PrepareClientCreateFor prices a multi-inbound create ONCE, on its home
// (first) inbound — the fan-out must never charge per inbound.
func (s *ResellerService) PrepareClientCreateFor(user *model.User, email string, inboundIds []int, c model.Client) (ChargeTicket, error) {
	return s.PrepareClientCreateForT(user, email, inboundIds, &c)
}

// PrepareClientCreateForT is PrepareClientCreateFor with the client passed
// by pointer so a template in force rewrites its volume/expiry in place
// (§7b) and the funnel persists exactly what was priced.
func (s *ResellerService) PrepareClientCreateForT(user *model.User, email string, inboundIds []int, cp *model.Client) (ChargeTicket, error) {
	c := *cp
	defer func() { *cp = c }()
	if len(inboundIds) == 0 {
		return ChargeTicket{}, ErrInboundNotGranted
	}
	// §7b template gate: template-only resellers and template-shaped
	// creates are judged here so EVERY funnel (panel, bot, bulk) obeys it.
	if user != nil && user.IsReseller && (c.TemplateId > 0 || true) {
		if profile, perr := s.ProfileFor(user.Id); perr == nil && (profile.TemplateOnly || c.TemplateId > 0) {
			if _, terr := s.ApplyTemplateForCreate(profile, c.TemplateId, inboundIds, &c); terr != nil {
				return ChargeTicket{}, terr
			}
		}
	}
	if user != nil && user.IsReseller {
		grants, err := s.EffectiveInboundIds(user)
		if err != nil {
			return ChargeTicket{}, err
		}
		for _, id := range inboundIds {
			if grants != nil && !grants[id] {
				return ChargeTicket{}, ErrInboundNotGranted
			}
		}
	}
	// §8 pool gate: AFTER template forcing (c.TotalGB is now the total the
	// account will actually hold) and BEFORE any charge — a refusal leaves
	// no charge and no pool row. Runs for every non-super caller (reseller
	// or admin assignee); groupForCreate resolves nil when the home inbound
	// is not a group creation for this caller (direct wins included).
	var group *model.Group
	if user != nil && !user.IsSuperAdmin {
		gs := &GroupService{}
		g, gerr := gs.CheckGroupCreate(user, inboundIds[0], c.TotalGB)
		if gerr != nil {
			return ChargeTicket{}, gerr
		}
		group = g
	}
	ticket, err := s.PrepareClientCreate(user, email, inboundIds[0], c)
	if err != nil {
		return ChargeTicket{}, err
	}
	if group != nil {
		gs := &GroupService{}
		if rerr := gs.RecordGroupClient(group.Id, user.Id, email); rerr != nil {
			_ = s.Rollback(ticket)
			return ChargeTicket{}, rerr
		}
		ticket.GroupId = group.Id
		if ticket.Email == "" {
			ticket.Email = email
		}
		if ticket.UserId == 0 {
			ticket.UserId = user.Id
		}
	}
	return ticket, nil
}

// PrepareClientUpdate prices an edit of a reseller-owned client. A reseller
// touching a client they do not own gets ErrClientNotOwned ("not found").
func (s *ResellerService) PrepareClientUpdate(user *model.User, email string, old model.ClientRecord, c model.Client) (ChargeTicket, error) {
	if user == nil || !user.IsReseller {
		return ChargeTicket{}, nil
	}
	row, err := s.LedgerRow(email)
	if err != nil || row.UserId != user.Id {
		return ChargeTicket{}, ErrClientNotOwned
	}
	consumed, err := s.consumed(row)
	if err != nil {
		return ChargeTicket{}, err
	}
	in := quoteInputFor(c, &old, consumed, false)
	in.OldCharged = row.ChargedBytes
	// Phase 4: c.EmergencyQuotaBytes is the desired ABSOLUTE emergency
	// quota; only a positive delta over the traffic row's current
	// quota is charged (a reduction is the reseller's own loss and is
	// never refunded, mirroring consumed normal bytes).
	if cur, _, found := EmergencyQuotaOf(email); found && c.EmergencyQuotaBytes > cur {
		in.EmergencyBytes = c.EmergencyQuotaBytes - cur
	}
	return s.prepare(user, email, row.InboundId, in, false, row)
}

// PrepareClientReset prices a traffic reset (a purchase of the cleared bytes).
func (s *ResellerService) PrepareClientReset(user *model.User, email string, cleared int64) (ChargeTicket, error) {
	if user == nil || !user.IsReseller {
		return ChargeTicket{}, nil
	}
	row, err := s.LedgerRow(email)
	if err != nil || row.UserId != user.Id {
		return ChargeTicket{}, ErrClientNotOwned
	}
	rec := &model.ClientRecord{}
	_ = database.GetDB().Where("email = ?", email).First(rec).Error
	in := QuoteInput{
		Reset: true, ClearedBytes: cleared, OldCharged: row.ChargedBytes,
		OldTotal: rec.TotalGB, NewTotal: rec.TotalGB, CurrentExpiry: rec.ExpiryTime,
		NowMillis: time.Now().UnixMilli(),
	}
	return s.prepare(user, email, row.InboundId, in, false, row)
}

// RefundDeleted settles a delete AFTER the client is gone: only the unused
// part returns, unless total consumption fits the DeleteCreditBytes window,
// in which case the full charge returns (fork rule). usageAllTime MUST be a
// snapshot taken before the delete.
func (s *ResellerService) RefundDeleted(userId int, email string, usageAllTime int64) error {
	row, err := s.LedgerRow(email)
	if err != nil {
		// House client: nothing to settle — but a group pool row (an admin
		// assignee's group creation has no wallet ledger row) still frees.
		gs := &GroupService{}
		_ = gs.AttributeDeletedUsage(email, usageAllTime)
		_ = gs.ForgetGroupClient(email)
		return nil
	}
	if row.UserId != userId && userId != 0 {
		return ErrClientNotOwned
	}
	profile, err := s.ProfileFor(row.UserId)
	if err != nil {
		return err
	}
	consumed := usageAllTime - row.AllTimeBase
	if consumed < 0 {
		consumed = 0
	}
	coeff := 1.0
	if row.SiloId > 0 {
		if silo, err := s.siloFor(row.UserId, row.InboundId, row.SiloId); err == nil && silo != nil {
			coeff = siloCoeff(silo)
		}
	}
	refundRaw := rawFromCharged(row.ChargedBytes, coeff) - consumed
	if consumed <= profile.DeleteCreditBytes {
		refundRaw = rawFromCharged(row.ChargedBytes, coeff) // full-credit window
	}
	if refundRaw < 0 {
		refundRaw = 0
	}
	refund := applyCoeff(refundRaw, coeff)
	if refund > row.ChargedBytes {
		refund = row.ChargedBytes
	}
	// Deleted-users accounting (Rebecca hybrid): attribute the client's
	// un-recorded usage tail to its group assignment BEFORE the pool row
	// is deleted inside the transaction below.
	gs := &GroupService{}
	_ = gs.AttributeDeletedUsage(email, usageAllTime)
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := addBucketSpent(tx, row.UserId, row.SiloId, -refund); err != nil {
			return err
		}
		if err := tx.Where("email = ?", email).Delete(&model.ResellerClient{}).Error; err != nil {
			return err
		}
		// §8 delete settlement: the account is gone, so its pool row goes
		// too — deleting frees both group caps (count and derived usage).
		if err := tx.Where("email = ?", email).Delete(&model.GroupClient{}).Error; err != nil {
			return err
		}
		s.recordTx(tx, row.UserId, userId, "delete", 0, 0, map[string]any{"email": email, "refundBytes": refund})
		return nil
	})
}

// PrepareBulk scopes + prices a bulk operation for a reseller caller
// (fork reseller_bulk.go pattern): foreign emails are dropped silently
// (never an error that would enumerate them), and an adjust is priced as one
// Quote over the summed delta. Returns the scoped email list + ticket.
func (s *ResellerService) PrepareBulk(user *model.User, emails []string, addBytes int64) ([]string, ChargeTicket, error) {
	if user == nil || !user.IsReseller {
		return emails, ChargeTicket{}, nil
	}
	owned, err := s.OwnedEmails(user.Id)
	if err != nil {
		return nil, ChargeTicket{}, err
	}
	scoped := make([]string, 0, len(emails))
	for _, e := range emails {
		if owned[strings.ToLower(e)] {
			scoped = append(scoped, e)
		}
	}
	if addBytes == 0 || len(scoped) == 0 {
		return scoped, ChargeTicket{}, nil
	}
	// Price the summed positive delta against the wallet as a single top-up
	// on a synthetic account (per-account caps are judged per client by the
	// single-update funnel; bulk is a wallet-level operation in the fork too).
	profile, err := s.ProfileFor(user.Id)
	if err != nil {
		return nil, ChargeTicket{}, err
	}
	if IsExpired(*profile, time.Now()) {
		return nil, ChargeTicket{}, ErrResellerExpired
	}
	total := addBytes * int64(len(scoped))
	if total > 0 {
		q, err := Quote(QuoteInput{Profile: *profile, OldTotal: 1, NewTotal: 1 + total, NowMillis: time.Now().UnixMilli()})
		if err != nil {
			return nil, ChargeTicket{}, err
		}
		t := ChargeTicket{Active: true, UserId: user.Id, Quote: q}
		if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
			return addBucketSpent(tx, user.Id, 0, q.DeltaSpent)
		}); err != nil {
			return nil, ChargeTicket{}, err
		}
		return scoped, t, nil
	}
	// Negative adjust: refund only down to consumption, per account — handled
	// conservatively as no wallet movement here; per-account deducts go
	// through PrepareClientUpdate. (Fork parity note in the section report.)
	return scoped, ChargeTicket{}, nil
}

// RollbackBulk reverses a PrepareBulk ticket.
func (s *ResellerService) RollbackBulk(t ChargeTicket) error {
	if !t.Active {
		return nil
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		return addBucketSpent(tx, t.UserId, 0, -t.Quote.DeltaSpent)
	})
}

// Recharge adds allowance (admin action) and re-evaluates cutoff restore.
func (s *ResellerService) Recharge(actorId, userId int, addBytes int64) error {
	if addBytes == 0 {
		return nil
	}
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ResellerProfile{}).Where("user_id = ?", userId).
			Update("allowance_bytes", gorm.Expr("allowance_bytes + ?", addBytes)).Error; err != nil {
			return err
		}
		s.recordTx(tx, userId, actorId, "recharge", addBytes, 0, nil)
		return nil
	})
	// NB: Recharge deliberately does NOT evaluate the cutoff itself: the
	// caller (controller / job) evaluates with a real InboundService so a
	// restore re-enables clients through BulkSetEnable (the runtime funnel),
	// not just the records. Service-level callers use EvaluateCutoffFor.
	return err
}

// SnapshotDailyUsage writes today's cumulative snapshot for every reseller.
func (s *ResellerService) SnapshotDailyUsage() error {
	var profiles []model.ResellerProfile
	if err := database.GetDB().Find(&profiles).Error; err != nil {
		return err
	}
	day := time.Now().Truncate(24 * time.Hour).Unix()
	for i := range profiles {
		emailsMap, err := s.OwnedEmails(profiles[i].UserId)
		if err != nil {
			continue
		}
		emails := make([]string, 0, len(emailsMap))
		for e := range emailsMap {
			emails = append(emails, e)
		}
		snap, err := s.UsageSnapshot(emails)
		if err != nil {
			continue
		}
		var total int64
		for _, v := range snap {
			total += v
		}
		row := model.ResellerDailyUsage{ResellerUserId: profiles[i].UserId, Day: day, AllTimeBytes: total}
		_ = database.GetDB().Where("reseller_user_id = ? AND day = ?", profiles[i].UserId, day).
			Assign(model.ResellerDailyUsage{AllTimeBytes: total}).FirstOrCreate(&row).Error
	}
	return nil
}
