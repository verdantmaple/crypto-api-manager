package models

import (
	"time"

	"gorm.io/gorm"
)

type User struct {
	ID                  uint           `gorm:"primarykey" json:"id"`
	Username            string         `gorm:"uniqueIndex;size:50;not null" json:"username"`
	Password            string         `gorm:"size:255;not null" json:"-"`
	Nickname            string         `gorm:"size:100" json:"nickname"`
	Role                string         `gorm:"size:20;default:viewer" json:"role"`
	PermissionOverrides string         `gorm:"type:text;default:'{}'" json:"permission_overrides"`
	IsActive            bool           `gorm:"default:true" json:"is_active"`
	LastLogin           *time.Time     `json:"last_login"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
	DeletedAt           gorm.DeletedAt `gorm:"index" json:"-"`
}
