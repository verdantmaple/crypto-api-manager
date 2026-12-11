package models

import "time"

type OperationLog struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	UserID    uint      `gorm:"index" json:"user_id"`
	Level     string    `gorm:"size:16;index;not null" json:"level"`
	Category  string    `gorm:"size:32;index;not null" json:"category"`
	Message   string    `gorm:"size:500;not null" json:"message"`
	Detail    string    `gorm:"type:text" json:"detail"`
	Source    string    `gorm:"size:32;index" json:"source"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}
