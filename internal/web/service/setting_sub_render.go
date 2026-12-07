package service

import (
	"strconv"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

type SubscriptionRenderSettings struct {
	HostSortMode            string
	Datepicker              string
	ShowIdentityOnAllLinks  bool
	InfoNodeEnabled         bool
	ExpiredTemplate         string
	TrafficDepletedTemplate string
	DisabledTemplate        string
	// ReadOnly mirrors the subReadOnly setting: subscription serving
	// must not write last_sub_fetch bookkeeping while it is on.
	ReadOnly bool
	CalendarExpireInclusive bool
	CalendarExpireLocation  *time.Location
	// PublicHost is subDomain, else webDomain: the address links fall back to.
	PublicHost string
	// HostCustomVars is the raw subHostCustomVars setting (one KEY=value per
	// line), consulted by the host address/remark template engine (§6).
	HostCustomVars string
}

// GetSubscriptionRenderSettings loads the presentation settings for one preparation.
// Fall back to single-key reads on query failure to preserve partial results.
func (s *SettingService) GetSubscriptionRenderSettings() SubscriptionRenderSettings {
	keys := []string{
		"subHostSortMode", "datepicker", "subShowIdentityOnAllLinks", "subInfoNodeEnable",
		"subExpiredTemplate", "subTrafficDepletedTemplate", "subDisabledTemplate", "subReadOnly", "subCalendarExpireInclusive", "timeLocation",
		"subDomain", "webDomain", "subHostCustomVars",
	}
	get := s.getString
	var rows []model.Setting
	if err := database.GetDB().Select("key", "value").Where("key IN ?", keys).Order("id").Find(&rows).Error; err == nil {
		values := make(map[string]string, len(keys))
		for _, row := range rows {
			// The single-key getters use First, so keep the lowest id for duplicate keys.
			if _, exists := values[row.Key]; !exists {
				values[row.Key] = row.Value
			}
		}
		get = func(key string) (string, error) {
			if value, exists := values[key]; exists {
				return value, nil
			}
			return defaultValueMap[key], nil
		}
	}

	getBool := func(key string) bool {
		value, err := get(key)
		if err != nil {
			return false
		}
		enabled, _ := strconv.ParseBool(effectiveSettingValue(key, value))
		return enabled
	}
	var settings SubscriptionRenderSettings
	settings.HostSortMode, _ = get("subHostSortMode")
	settings.Datepicker, _ = get("datepicker")
	settings.ShowIdentityOnAllLinks = getBool("subShowIdentityOnAllLinks")
	settings.InfoNodeEnabled = getBool("subInfoNodeEnable")
	settings.ExpiredTemplate, _ = get("subExpiredTemplate")
	settings.TrafficDepletedTemplate, _ = get("subTrafficDepletedTemplate")
	settings.DisabledTemplate, _ = get("subDisabledTemplate")
	settings.ReadOnly = getBool("subReadOnly")
	settings.CalendarExpireInclusive = getBool("subCalendarExpireInclusive")
	if settings.CalendarExpireInclusive {
		if value, err := get("timeLocation"); err == nil {
			settings.CalendarExpireLocation = loadSettingTimeLocation(value)
		}
	}
	settings.HostCustomVars, _ = get("subHostCustomVars")
	settings.PublicHost, _ = get("subDomain")
	if settings.PublicHost == "" {
		settings.PublicHost, _ = get("webDomain")
	}
	return settings
}
