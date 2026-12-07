package model

// §7a reseller / multi-user models, ported from the fork
// (vpn-ui-coresettings/database/model/model.go). Bytes everywhere, never GB
// floats. §7b fields (ParentId sub-resellers, templates, branding) are NOT
// here on purpose — 7b adds them additively on these same rows.

const (
	ClientScopeAll = "all"
	ClientScopeOwn = "own"
)

// Admin traffic-limit modes (User.TrafficLimitMode): which counter a plain
// admin's global DataLimitBytes reads — live usage or created quota.
const (
	TrafficLimitUsed    = "used"
	TrafficLimitCreated = "created"
)

// Admin lifecycle disabled reasons (User.DisabledReason codes; the UI maps
// them to localized text).
const (
	AdminReasonExpired    = "expired"
	AdminReasonUsersLimit = "users_limit"
	AdminReasonDataLimit  = "data_limit"
)

func NormalizeTrafficLimitMode(s string) string {
	if s == TrafficLimitCreated {
		return TrafficLimitCreated
	}
	return TrafficLimitUsed
}

// PermissionProfile: a named mask + client scope layered over an admin.
type PermissionProfile struct {
	Id          int        `json:"id" gorm:"primaryKey;autoIncrement"`
	Name        string     `json:"name" gorm:"uniqueIndex"`
	Permissions Permission `json:"-" gorm:"default:0"`
	ClientScope string     `json:"clientScope" gorm:"default:all"`
}

func NormalizeClientScope(s string) string {
	if s == ClientScopeOwn {
		return ClientScopeOwn
	}
	return ClientScopeAll
}

// InboundAccess grants one operator access to one inbound (direct grants;
// §8 group grants compose with these). Super admins are never listed.
type InboundAccess struct {
	Id        int `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId    int `json:"userId" gorm:"uniqueIndex:idx_access_user_inbound,priority:1;index"`
	InboundId int `json:"inboundId" gorm:"uniqueIndex:idx_access_user_inbound,priority:2;index"`
}

// ResellerProfile: one reseller's wallet + caps. Allowance/Spent in BYTES.
// Unlimited skips the balance CHECK, never the accrual.
type ResellerProfile struct {
	Id     int `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId int `json:"userId" gorm:"uniqueIndex"`

	AllowanceBytes int64 `json:"allowanceBytes" gorm:"default:0"`
	SpentBytes     int64 `json:"spentBytes" gorm:"default:0"`
	Unlimited      bool  `json:"unlimited" gorm:"default:0"`

	DaysPerGB   int `json:"daysPerGb" gorm:"default:0"`
	MinCreateGB int `json:"minCreateGb" gorm:"default:0"`
	MinAddGB    int `json:"minAddGb" gorm:"default:0"`
	MaxClients  int `json:"maxClients" gorm:"default:0"`
	MaxCreateGB int `json:"maxCreateGb" gorm:"default:0"`

	DeleteCreditBytes int64 `json:"deleteCreditBytes" gorm:"default:0"`
	MaxSpeedKBs       int   `json:"maxSpeedKbs" gorm:"column:max_speed_kbs;default:0"`
	MaxIPCount        int   `json:"maxIpCount" gorm:"column:max_ip_count;default:0"`
	ExpireAt          int64 `json:"expireAt" gorm:"default:0"` // unix SECONDS; 0 = never
	LowBalancePercent int   `json:"lowBalancePercent" gorm:"default:10"`

	PricingEnabled bool    `json:"pricingEnabled" gorm:"default:0"`
	PricePerGB     float64 `json:"pricePerGb" gorm:"default:0"`

	// Cutoff worker bookkeeping — written only by the cutoff evaluator.
	AutoDisabled       bool   `json:"autoDisabled" gorm:"default:0"`
	AutoDisabledReason string `json:"autoDisabledReason" gorm:"default:''"`
	CutoffClients      string `json:"-" gorm:"default:''"` // JSON []string of emails it disabled
	CutoffHadLogin     bool   `json:"-" gorm:"default:0"`

	CreatedBy int `json:"createdBy" gorm:"index"`

	// §7b sub-resellers (one level): ParentId>0 means this reseller is a sub
	// funded by carve-outs from the parent's wallet; a sub's ParentId is
	// never itself a parent. AllowSubResellers gates creating subs.
	ParentId          int  `json:"parentId" gorm:"default:0;index"`
	AllowSubResellers bool `json:"allowSubResellers" gorm:"default:0"`
	// §7b templates: in TemplateOnly mode the creation funnel accepts only
	// template-shaped creations.
	TemplateOnly bool `json:"templateOnly" gorm:"default:0"`
	// §7b branding: subscription links for this reseller's clients are
	// generated on SubDomain (host[:port] only) when set; the sub page
	// shows SubTitle/SupportUrl for their clients.
	SubDomain  string `json:"subDomain" gorm:"default:''"`
	SubTitle   string `json:"subTitle" gorm:"default:''"`
	SupportUrl string `json:"supportUrl" gorm:"default:''"`
}

// AccountTemplate (§7b): a sellable shape — volume/duration/inbound set.
// TotalGB is BYTES despite the name (fork parity).
type AccountTemplate struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Name         string `json:"name" gorm:"uniqueIndex;not null"`
	TotalGB      int64  `json:"totalBytes" gorm:"default:0"`
	// OpenVPN Phase 4: emergency-pool volume (bytes) sold with this
	// plan, granted to the created client's traffic row alongside
	// TotalGB. 0 = the plan carries no emergency volume.
	EmergencyBytes int64 `json:"emergencyBytes" gorm:"default:0"`
	DurationDays int    `json:"durationDays" gorm:"default:0"`
	Price        float64 `json:"price" gorm:"default:0"`
	InboundIds   string `json:"-" gorm:"default:'[]'"` // JSON []int
	CreatedBy    int    `json:"createdBy" gorm:"index"`
}

// ResellerTemplate assigns an AccountTemplate to a reseller.
type ResellerTemplate struct {
	Id         int `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerId int `json:"resellerId" gorm:"uniqueIndex:idx_reseller_template,priority:1;index"`
	TemplateId int `json:"templateId" gorm:"uniqueIndex:idx_reseller_template,priority:2;index"`
}

// ResellerClient: ownership + charge ledger, one row per owned client.
// Absence of a row = house-owned. InboundId is the DISPLAY home only.
type ResellerClient struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Email     string `json:"email" gorm:"uniqueIndex"`
	InboundId int    `json:"inboundId" gorm:"index"`
	UserId    int    `json:"userId" gorm:"index"`
	// SiloId is fixed at first charge forever; 0 = global wallet.
	SiloId       int   `json:"siloId" gorm:"default:0;index"`
	ChargedBytes int64 `json:"chargedBytes" gorm:"default:0"`
	// AllTimeBase: the client's cumulative usage (Up+Down of its traffic row)
	// at charge time; Consumed = current cumulative − base, clamped ≥ 0.
	AllTimeBase int64 `json:"allTimeBase" gorm:"default:0"`
}

// ResellerTransaction: audit history. Type ∈ create, recharge, limit_change,
// delete, low_balance, sale. MoneyAmount is a charge-time snapshot (reporting
// only; money never gates a charge).
type ResellerTransaction struct {
	Id             int     `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerUserId int     `json:"resellerUserId" gorm:"index"`
	ActorUserId    int     `json:"actorUserId"`
	Type           string  `json:"type" gorm:"index"`
	DeltaBytes     int64   `json:"deltaBytes" gorm:"default:0"`
	MoneyAmount    float64 `json:"moneyAmount" gorm:"default:0"`
	Detail         string  `json:"detail"`
	CreatedAt      int64   `json:"createdAt" gorm:"index"` // unix seconds
}

// ResellerDailyUsage: one cumulative snapshot per reseller per day.
type ResellerDailyUsage struct {
	Id             int   `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerUserId int   `json:"resellerUserId" gorm:"uniqueIndex:idx_reseller_daily,priority:1"`
	Day            int64 `json:"day" gorm:"uniqueIndex:idx_reseller_daily,priority:2"`
	AllTimeBytes   int64 `json:"allTimeBytes" gorm:"default:0"`
}

// ResellerSilo: per-inbound hard bucket. Charges land in CHARGED units
// (ceil(raw × Coefficient)); the profile's Unlimited does NOT bypass it.
type ResellerSilo struct {
	Id             int     `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerId     int     `json:"resellerId" gorm:"uniqueIndex:idx_reseller_silo,priority:1;index"`
	InboundId      int     `json:"inboundId" gorm:"uniqueIndex:idx_reseller_silo,priority:2;index"`
	AllowanceBytes int64   `json:"allowanceBytes" gorm:"default:0"`
	SpentBytes     int64   `json:"spentBytes" gorm:"default:0"`
	Coefficient    float64 `json:"coefficient" gorm:"default:1"`
}
