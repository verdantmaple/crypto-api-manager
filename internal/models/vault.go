package models

import "time"

type VaultMeta struct {
	ID uint `gorm:"primarykey" json:"id"`

	SaltHex string `gorm:"size:64;not null" json:"-"`

	KDFTime    uint32 `gorm:"not null" json:"-"`
	KDFMemory  uint32 `gorm:"not null" json:"-"`
	KDFThreads uint8  `gorm:"not null" json:"-"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
