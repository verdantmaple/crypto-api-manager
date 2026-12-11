package models

import (
	"time"

	"gorm.io/gorm"
)

type Exchange string

const (
	ExchangeBinance     Exchange = "binance"
	ExchangeOKX         Exchange = "okx"
	ExchangeHyperliquid Exchange = "hyperliquid"
	ExchangeBybit       Exchange = "bybit"
	ExchangeGate        Exchange = "gate"
	ExchangeBitget      Exchange = "bitget"
)

type APIMode string

const (
	APIModeREST      APIMode = "rest"
	APIModeWebSocket APIMode = "websocket"
)

type APIKey struct {
	ID            uint     `gorm:"primarykey" json:"id"`
	UserID        uint     `gorm:"index;not null" json:"user_id"`
	Label         string   `gorm:"size:100;not null" json:"label"`
	AccountName   string   `gorm:"size:100" json:"account_name"`
	Exchange      Exchange `gorm:"size:30;not null;index" json:"exchange"`
	APIMode       APIMode  `gorm:"size:20;not null;default:rest" json:"api_mode"`
	APIKey        string   `gorm:"size:500;not null" json:"api_key"`
	SecretKey     string   `gorm:"size:500;not null" json:"secret_key"`
	WSKey         string   `gorm:"size:500" json:"ws_key"`
	WSPrivateKey  string   `gorm:"size:500" json:"ws_private_key"`
	Passphrase    string   `gorm:"size:500" json:"passphrase"`
	WalletAddress string   `gorm:"size:500" json:"wallet_address"`
	Permissions   string   `gorm:"size:200" json:"permissions"`
	IsActive      bool     `gorm:"default:true" json:"is_active"`
	SyncEnabled   bool     `gorm:"default:true" json:"sync_enabled"`
	UseProxy      bool     `gorm:"default:false" json:"use_proxy"`
	ProxyID       *uint    `json:"proxy_id"`
	Notes         string   `gorm:"size:500" json:"notes"`

	SubAccountEmail string `gorm:"size:200" json:"sub_account_email"`

	ParentKeyID *uint `gorm:"index" json:"parent_key_id"`

	AccountUID string `gorm:"size:32" json:"account_uid"`

	AccountUIDAt *time.Time     `json:"account_uid_at"`
	LastUsed     *time.Time     `json:"last_used"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	DeletedAt    gorm.DeletedAt `gorm:"index" json:"-"`
}

type APIKeyDecrypted struct {
	ID              uint       `json:"id"`
	UserID          uint       `json:"user_id"`
	Label           string     `json:"label"`
	AccountName     string     `json:"account_name"`
	Exchange        Exchange   `json:"exchange"`
	APIMode         APIMode    `json:"api_mode"`
	APIKey          string     `json:"api_key"`
	SecretKey       string     `json:"secret_key"`
	WSKey           string     `json:"ws_key"`
	WSPrivateKey    string     `json:"ws_private_key"`
	Passphrase      string     `json:"passphrase"`
	WalletAddress   string     `json:"wallet_address"`
	Permissions     string     `json:"permissions"`
	IsActive        bool       `json:"is_active"`
	SyncEnabled     bool       `json:"sync_enabled"`
	UseProxy        bool       `json:"use_proxy"`
	ProxyID         *uint      `json:"proxy_id"`
	Notes           string     `json:"notes"`
	SubAccountEmail string     `json:"sub_account_email"`
	ParentKeyID     *uint      `json:"parent_key_id"`
	AccountUID      string     `json:"account_uid"`
	AccountUIDAt    *time.Time `json:"account_uid_at"`
	LastUsed        *time.Time `json:"last_used"`
	CreatedAt       time.Time  `json:"created_at"`
}

func MaskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 10 {

		if len(key) <= 4 {
			return "****"
		}
		return "****" + key[len(key)-4:]
	}
	return key[:6] + "****" + key[len(key)-4:]
}
