package models

import (
	"time"

	"gorm.io/gorm"
)

type AppSettings struct {
	ID                     uint   `gorm:"primarykey" json:"id"`
	UserID                 uint   `gorm:"uniqueIndex;not null" json:"user_id"`
	Theme                  string `gorm:"size:20;default:light" json:"theme"`
	Language               string `gorm:"size:10;default:zh-CN" json:"language"`
	RefreshInterval        int    `gorm:"default:30" json:"refresh_interval"`
	RestAPIRefreshInterval int    `gorm:"default:10" json:"rest_api_refresh_interval"`
	ReconciliationInterval int    `gorm:"default:300" json:"reconciliation_interval"`
	HideEmptyExchanges     bool   `gorm:"default:true" json:"hide_empty_exchanges"`
	ExcludedStablecoins    string `gorm:"size:500;default:USDT,USDC,BUSD,DAI,TUSD,USD1,FDUSD" json:"excluded_stablecoins"`
	SoundNotification      bool   `gorm:"default:true" json:"sound_notification"`
	SoundPreset            string `gorm:"size:50;default:default" json:"sound_preset"`
	SoundCustomPath        string `gorm:"size:500" json:"sound_custom_path"`
	SoundVolume            int    `gorm:"default:80" json:"sound_volume"`
	DesktopNotification    bool   `gorm:"default:true" json:"desktop_notification"`
	DefaultExchange        string `gorm:"size:30" json:"default_exchange"`
	DefaultProxyID         *uint  `json:"default_proxy_id"`

	ProxyEnabled bool `gorm:"default:false" json:"proxy_enabled"`

	AutoSyncBinanceTime bool           `gorm:"default:false" json:"auto_sync_binance_time"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
	DeletedAt           gorm.DeletedAt `gorm:"index" json:"-"`
}
