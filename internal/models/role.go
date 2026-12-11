package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	PermDashboardView = "dashboard:view"

	PermAPIKeyView   = "api_key:view"
	PermAPIKeyCreate = "api_key:create"
	PermAPIKeyEdit   = "api_key:edit"
	PermAPIKeyDelete = "api_key:delete"

	PermPositionView  = "position:view"
	PermPositionClose = "position:close"

	PermTradeView    = "trade:view"
	PermTradeExecute = "trade:execute"

	PermOrderView   = "order:view"
	PermOrderCancel = "order:cancel"

	PermSettingsView   = "settings:view"
	PermSettingsManage = "settings:manage"

	PermUserManage = "user:manage"

	PermProxyManage = "proxy:manage"

	PermLogView = "log:view"

	PermWeb3View = "web3:view"
)

var AllPermissions = []string{
	PermDashboardView,
	PermAPIKeyView,
	PermAPIKeyCreate,
	PermAPIKeyEdit,
	PermAPIKeyDelete,
	PermPositionView,
	PermPositionClose,
	PermTradeView,
	PermTradeExecute,
	PermOrderView,
	PermOrderCancel,
	PermSettingsView,
	PermSettingsManage,
	PermUserManage,
	PermProxyManage,
	PermLogView,
	PermWeb3View,
}

const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

var DefaultRolePermissions = map[string][]string{
	RoleAdmin: AllPermissions,
	RoleOperator: {
		PermDashboardView,
		PermAPIKeyView,
		PermAPIKeyCreate,
		PermAPIKeyEdit,
		PermPositionView,
		PermPositionClose,
		PermTradeView,
		PermTradeExecute,
		PermOrderView,
		PermOrderCancel,
		PermSettingsView,
		PermProxyManage,
		PermLogView,
	},
	RoleViewer: {
		PermDashboardView,
		PermAPIKeyView,
		PermPositionView,
		PermTradeView,
		PermOrderView,
		PermSettingsView,
		PermLogView,
	},
}

type Role struct {
	ID          uint           `gorm:"primarykey" json:"id"`
	Name        string         `gorm:"uniqueIndex;size:50;not null" json:"name"`
	DisplayName string         `gorm:"size:100;not null" json:"display_name"`
	Description string         `gorm:"size:500" json:"description"`
	Permissions string         `gorm:"type:text;not null" json:"permissions"`
	IsSystem    bool           `gorm:"default:false" json:"is_system"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `gorm:"index" json:"-"`
}

type PermissionOverrides struct {
	Granted []string `json:"granted"`
	Revoked []string `json:"revoked"`
}
