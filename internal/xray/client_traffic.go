package xray

// ClientTraffic represents traffic statistics and limits for a specific client.
// It tracks upload/download usage, expiry times, and online status for inbound clients.
type ClientTraffic struct {
	Id            int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement" example:"14825"`
	InboundId     int    `json:"inboundId" form:"inboundId" gorm:"index:idx_client_traffics_inbound" example:"1"`
	Enable        bool   `json:"enable" form:"enable" example:"true"`
	Email         string `json:"email" form:"email" gorm:"unique" example:"user1"`
	UUID          string `json:"uuid" form:"uuid" gorm:"-" example:"e18c9a96-71bf-48d4-933f-8b9a46d4290c"`
	TuicTrafficID int    `json:"-" gorm:"-"`
	TuicUUID      string `json:"-" gorm:"-"`
	TuicInboundId int    `json:"-" gorm:"-"`
	SubId         string `json:"subId" form:"subId" gorm:"-" example:"i7tvdpeffi0hvvf1"`
	Up            int64  `json:"up" form:"up" example:"1048576"`
	Down          int64  `json:"down" form:"down" example:"2097152"`
	ExpiryTime    int64  `json:"expiryTime" form:"expiryTime" gorm:"index:idx_client_traffics_renew,priority:1" example:"1735689600000"`
	Total         int64  `json:"total" form:"total" example:"10737418240"`
	Reset         int    `json:"reset" form:"reset" gorm:"default:0;index:idx_client_traffics_renew,priority:2" example:"0"`
	// ResetDay renews on that day of each calendar month instead of every
	// Reset days; 0 disables monthly renewal.
	ResetDay int `json:"resetDay" form:"resetDay" gorm:"default:0" example:"0"`
	// ResetWeekday renews weekly at panel-local midnight: 1 Monday through 7 Sunday.
	ResetWeekday int `json:"resetWeekday" form:"resetWeekday" gorm:"default:0" example:"0"`
	// ResetMax caps how many times auto-renew may fire; 0 means no cap.
	ResetMax int `json:"resetMax" form:"resetMax" gorm:"default:0" example:"0"`
	// ResetCount is how many have fired, so a prepaid plan stops on its own.
	ResetCount   int   `json:"resetCount" form:"resetCount" gorm:"default:0" example:"0"`
	LastOnline   int64 `json:"lastOnline" form:"lastOnline" gorm:"default:0" example:"1735680000000"`
	LastSubFetch int64 `json:"lastSubFetch" form:"lastSubFetch" gorm:"default:0" example:"1735680000000"`
	// Emergency pool (OpenVPN Phase 2): a second, independent volume
	// pool that only OpenVPN-attached usage can draw from, and only
	// inside the emergency window (see service.EmergencyWindow). For
	// every other protocol the pair stays zero and nothing reads it.
	// EmergencyQuotaBytes is the granted emergency volume;
	// EmergencyUsedBytes is what the window-time accounting has
	// charged against it. The remaining balance does NOT survive
	// subscription expiry/reset/renewal — those flows burn it (the
	// used counter is raised to the quota), see zeroClientTraffics.
	EmergencyQuotaBytes int64 `json:"emergencyQuotaBytes" form:"emergencyQuotaBytes" gorm:"default:0" example:"1073741824"`
	EmergencyUsedBytes  int64 `json:"emergencyUsedBytes" form:"emergencyUsedBytes" gorm:"default:0" example:"0"`
	// EmergencyUp / EmergencyDown are TRANSIENT fold inputs, never
	// stored on this row: a daemon traffic delta's emergency-window
	// share, produced by the OpenVPN lanes' time-split and consumed
	// by addClientTraffic, which adds their sum to EmergencyUsedBytes
	// instead of the normal Up/Down counters.
	EmergencyUp   int64 `json:"-" gorm:"-"`
	EmergencyDown int64 `json:"-" gorm:"-"`
}

// EmergencyRemainingBytes is the spendable emergency balance: quota
// minus used, floored at zero (a burned or over-drawn pool reads 0).
func (t *ClientTraffic) EmergencyRemainingBytes() int64 {
	if t == nil {
		return 0
	}
	if r := t.EmergencyQuotaBytes - t.EmergencyUsedBytes; r > 0 {
		return r
	}
	return 0
}
