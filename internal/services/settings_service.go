package services

import (
	"strings"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
)

type SettingsService struct{}

func NewSettingsService() *SettingsService {
	return &SettingsService{}
}

func (s *SettingsService) GetSettings(userID uint) (*models.AppSettings, error) {
	var settings models.AppSettings
	result := database.GetDB().Where("user_id = ?", userID).First(&settings)
	if result.Error != nil {

		settings = models.AppSettings{
			UserID:                 userID,
			Theme:                  "light",
			Language:               "zh-CN",
			RefreshInterval:        30,
			RestAPIRefreshInterval: 10,
			ReconciliationInterval: 300,
			HideEmptyExchanges:     true,
			ExcludedStablecoins:    "USDT,USDC,BUSD,DAI,TUSD,USD1,FDUSD",
			SoundNotification:      true,
			DesktopNotification:    true,
		}
		database.GetDB().Create(&settings)
	}
	return &settings, nil
}

func (s *SettingsService) UpdateSettings(userID uint, updates map[string]interface{}) (*models.AppSettings, error) {
	var settings models.AppSettings
	result := database.GetDB().Where("user_id = ?", userID).First(&settings)
	if result.Error != nil {
		return nil, result.Error
	}

	if theme, ok := updates["theme"].(string); ok {
		settings.Theme = theme
	}
	if lang, ok := updates["language"].(string); ok {
		settings.Language = lang
	}
	if interval, ok := updates["refresh_interval"].(float64); ok {
		settings.RefreshInterval = int(interval)
	}
	if restInterval, ok := updates["rest_api_refresh_interval"].(float64); ok {
		settings.RestAPIRefreshInterval = int(restInterval)
	}
	if reconInterval, ok := updates["reconciliation_interval"].(float64); ok {
		settings.ReconciliationInterval = int(reconInterval)
	}
	if hide, ok := updates["hide_empty_exchanges"].(bool); ok {
		settings.HideEmptyExchanges = hide
	}
	if stablecoins, ok := updates["excluded_stablecoins"].(string); ok {
		settings.ExcludedStablecoins = stablecoins
	}
	if sound, ok := updates["sound_notification"].(bool); ok {
		settings.SoundNotification = sound
	}
	if preset, ok := updates["sound_preset"].(string); ok {
		settings.SoundPreset = preset
	}
	if customPath, ok := updates["sound_custom_path"].(string); ok {
		settings.SoundCustomPath = customPath
	}
	if volume, ok := updates["sound_volume"].(float64); ok {
		settings.SoundVolume = int(volume)
	}
	if desktop, ok := updates["desktop_notification"].(bool); ok {
		settings.DesktopNotification = desktop
	}
	if exchange, ok := updates["default_exchange"].(string); ok {
		settings.DefaultExchange = exchange
	}

	if proxyEnabled, ok := updates["proxy_enabled"].(bool); ok {
		settings.ProxyEnabled = proxyEnabled
	}

	if autoTime, ok := updates["auto_sync_binance_time"].(bool); ok {
		settings.AutoSyncBinanceTime = autoTime
	}

	database.GetDB().Save(&settings)
	return &settings, nil
}

func (s *SettingsService) GetExcludedStablecoins(userID uint) ([]string, error) {
	settings, err := s.GetSettings(userID)
	if err != nil {
		return nil, err
	}

	if settings.ExcludedStablecoins == "" {
		return []string{}, nil
	}

	coins := strings.Split(settings.ExcludedStablecoins, ",")
	result := make([]string, 0, len(coins))
	for _, coin := range coins {
		trimmed := strings.TrimSpace(coin)
		if trimmed != "" {
			result = append(result, strings.ToUpper(trimmed))
		}
	}
	return result, nil
}
