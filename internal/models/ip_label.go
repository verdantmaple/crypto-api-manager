package models

import (
	"time"

	"gorm.io/gorm"
)

type IPLabel struct {
	ID        uint           `gorm:"primarykey" json:"id"`
	UserID    uint           `gorm:"index;not null" json:"user_id"`
	IP        string         `gorm:"size:64;not null;index" json:"ip"`
	Label     string         `gorm:"size:100;not null" json:"label"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}
