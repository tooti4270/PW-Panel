package model

// §9 sponsors — Ali's developer-ads model on v3's display contract
// (spec: docs/sponsors.md in this tree; behavioural source: the fork's
// database/model/sponsor.go).
//
// Sponsor is one MASTER-side row: a name, an uploaded logo and a link, all
// PUBLIC display data by design. Rows exist only meaningfully on the master
// panel (PWPANEL_SPONSOR_MASTER=1); distributed panels never display their
// local table — they display the master feed cache (SponsorFeedCache).
//
// Logo holds the panel-relative path of an uploaded logo file
// ("sponsor-logo/<server-generated name>.<ext>") as returned by the logo
// upload endpoint — never a user-supplied path or an external URL. Empty
// means the sponsor renders as text only.
//
// Visibility is a DOUBLE gate (see SponsorVisibleAt in
// internal/web/service/panel): the campaign dates (FromAt/UntilAt, unix
// seconds, 0 = unset) AND the daily Tehran window (StartTime/EndTime) must
// both pass, on top of Enable.
type Sponsor struct {
	Id   int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Name string `json:"name"`
	Logo string `json:"logo"`
	// Link is the sponsor's outbound URL (https only, validated on write).
	Link string `json:"link"`
	// SortOrder orders the strip: ascending, ties broken by id.
	SortOrder int `json:"sortOrder" gorm:"default:0"`
	// No gorm default tag on Enable: with default:1, GORM omits a false
	// value on insert as a zero value and the column default silently
	// re-enables a sponsor the operator created disabled.
	Enable bool `json:"enable"`

	// StartTime / EndTime are the daily display window in strict "HH:MM"
	// (Asia/Tehran), both empty = no window. Setting only one is refused.
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`

	// FromAt / UntilAt are the campaign date gate (unix seconds; 0 = the
	// bound is unset). They mirror v3's payload from/until fields.
	FromAt  int64 `json:"fromAt" gorm:"default:0"`
	UntilAt int64 `json:"untilAt" gorm:"default:0"`

	// VisibleNow is computed by the management list, never stored.
	VisibleNow bool `gorm:"-" json:"visibleNow"`

	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime"`
}

func (Sponsor) TableName() string { return "sponsors" }

// SponsorFeedCache is the single-row cache of the sponsor feed a
// DISTRIBUTED panel last fetched from the master panel's public
// GET /sponsors endpoint. Display in distributed mode is served from this
// row alone. Payload is the raw JSON of the feed's SponsorList object;
// logo values inside it are the ABSOLUTE URLs the master emitted (they
// resolve against the master, which holds the files). FetchedAt is the
// unix time of the last successful fetch.
type SponsorFeedCache struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Payload   string `json:"payload"`
	FetchedAt int64  `json:"fetchedAt"`
}

func (SponsorFeedCache) TableName() string { return "sponsor_feed_cache" }
