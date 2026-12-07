package service

import (
	"strconv"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
)

const (
	restartOnDepletedKey = "restartXrayOnClientDepleted"
	nodeFetchTimeoutKey  = "nodeTrafficFetchTimeout"
)

// GetRestartXrayOnClientDepleted inherits the disable switch unless a
// restartXrayOnClientDepleted row was explicitly stored (the setting is
// no longer exposed in the UI; a missing row means "inherit").
func (s *SettingService) GetRestartXrayOnClientDepleted() (bool, error) {
	setting, err := s.getSetting(restartOnDepletedKey)
	if err != nil {
		if database.IsNotFound(err) {
			return s.GetRestartXrayOnClientDisable()
		}
		return false, err
	}
	if setting.Value == "" {
		return s.GetRestartXrayOnClientDisable()
	}
	return strconv.ParseBool(setting.Value)
}

func (s *SettingService) GetNodeTrafficFetchTimeout() (time.Duration, error) {
	seconds, err := s.getInt(nodeFetchTimeoutKey)
	if err != nil {
		return 0, err
	}
	return time.Duration(seconds) * time.Second, nil
}
