package models

import (
	"time"

	"gorm.io/gorm"
)

type ProxyType string

const (
	ProxyTypeHTTP   ProxyType = "http"
	ProxyTypeHTTPS  ProxyType = "https"
	ProxyTypeSOCKS5 ProxyType = "socks5"
	ProxyTypeSSR    ProxyType = "ssr"
)

type ProxyConfig struct {
	ID       uint      `gorm:"primarykey" json:"id"`
	UserID   uint      `gorm:"index;not null" json:"user_id"`
	Label    string    `gorm:"size:100;not null" json:"label"`
	Type     ProxyType `gorm:"size:20;not null" json:"type"`
	Host     string    `gorm:"size:255;not null" json:"host"`
	Port     int       `gorm:"not null" json:"port"`
	Username string    `gorm:"size:100" json:"username"`
	Password string    `gorm:"size:255" json:"password"`

	SSRMethod        string         `gorm:"size:50" json:"ssr_method"`
	SSRProtocol      string         `gorm:"size:50" json:"ssr_protocol"`
	SSRObfs          string         `gorm:"size:50" json:"ssr_obfs"`
	SSRObfsParam     string         `gorm:"size:255" json:"ssr_obfs_param"`
	SSRProtocolParam string         `gorm:"size:255" json:"ssr_protocol_param"`
	IsDefault        bool           `gorm:"default:false" json:"is_default"`
	IsActive         bool           `gorm:"default:true" json:"is_active"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `gorm:"index" json:"-"`
}
