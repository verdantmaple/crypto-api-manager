package services

import (
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"gorm.io/gorm"
)

type PermissionService struct{}

func NewPermissionService() *PermissionService {
	return &PermissionService{}
}

func (s *PermissionService) SeedRoles() error {
	roleDefinitions := []struct {
		Name        string
		DisplayName string
		Description string
		Permissions []string
	}{
		{
			Name:        models.RoleAdmin,
			DisplayName: "超级管理员",
			Description: "拥有系统全部权限，可管理用户和所有设置",
			Permissions: models.DefaultRolePermissions[models.RoleAdmin],
		},
		{
			Name:        models.RoleOperator,
			DisplayName: "操作员",
			Description: "可执行交易、管理 API 密钥，但无法管理用户",
			Permissions: models.DefaultRolePermissions[models.RoleOperator],
		},
		{
			Name:        models.RoleViewer,
			DisplayName: "观察者",
			Description: "只读权限，仅可查看数据，不可执行交易或修改设置",
			Permissions: models.DefaultRolePermissions[models.RoleViewer],
		},
	}

	for _, rd := range roleDefinitions {
		var existing models.Role
		err := database.GetDB().Where("name = ?", rd.Name).First(&existing).Error
		if err == nil {

			permsJSON, _ := json.Marshal(rd.Permissions)
			database.GetDB().Model(&existing).Updates(map[string]interface{}{
				"display_name": rd.DisplayName,
				"description":  rd.Description,
				"permissions":  string(permsJSON),
			})
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		permsJSON, _ := json.Marshal(rd.Permissions)
		role := models.Role{
			Name:        rd.Name,
			DisplayName: rd.DisplayName,
			Description: rd.Description,
			Permissions: string(permsJSON),
			IsSystem:    true,
		}
		if err := database.GetDB().Create(&role).Error; err != nil {
			return err
		}
		slog.Info("Seeded role", "name", rd.Name)
	}
	return nil
}

func (s *PermissionService) GetRolePermissions(roleName string) ([]string, error) {
	var role models.Role
	if err := database.GetDB().Where("name = ?", roleName).First(&role).Error; err != nil {
		return nil, errors.New("角色不存在")
	}

	var perms []string
	if err := json.Unmarshal([]byte(role.Permissions), &perms); err != nil {
		return nil, errors.New("角色权限数据解析失败")
	}
	return perms, nil
}

func (s *PermissionService) GetEffectivePermissions(user *models.User) ([]string, error) {

	rolePerms, err := s.GetRolePermissions(user.Role)
	if err != nil {

		if defaults, ok := models.DefaultRolePermissions[user.Role]; ok {
			rolePerms = defaults
		} else {
			return nil, err
		}
	}

	var overrides models.PermissionOverrides
	if user.PermissionOverrides != "" && user.PermissionOverrides != "{}" {
		if err := json.Unmarshal([]byte(user.PermissionOverrides), &overrides); err != nil {
			slog.Warn("Failed to parse permission overrides, using role defaults",
				"user_id", user.ID, "error", err)
			return rolePerms, nil
		}
	}

	permSet := make(map[string]bool, len(rolePerms))
	for _, p := range rolePerms {
		permSet[p] = true
	}

	for _, p := range overrides.Granted {
		permSet[p] = true
	}

	for _, p := range overrides.Revoked {
		delete(permSet, p)
	}

	result := make([]string, 0, len(permSet))
	for p := range permSet {
		result = append(result, p)
	}
	return result, nil
}

func (s *PermissionService) GetAllRoles() ([]models.Role, error) {
	var roles []models.Role
	if err := database.GetDB().Order("id ASC").Find(&roles).Error; err != nil {
		return nil, errors.New("获取角色列表失败")
	}
	return roles, nil
}

func (s *PermissionService) GetAllPermissions() []string {
	return models.AllPermissions
}

func (s *PermissionService) GetAllUsers() ([]models.User, error) {
	var users []models.User
	if err := database.GetDB().Order("id ASC").Find(&users).Error; err != nil {
		return nil, errors.New("获取用户列表失败")
	}
	return users, nil
}

func (s *PermissionService) UpdateUserRole(adminUserID, targetUserID uint, newRole string) error {

	var admin models.User
	if err := database.GetDB().First(&admin, adminUserID).Error; err != nil {
		return errors.New("管理员用户不存在")
	}
	if admin.Role != models.RoleAdmin {
		return errors.New("仅管理员可修改用户角色")
	}

	if adminUserID == targetUserID {
		return errors.New("不能修改自己的角色")
	}

	validRoles := map[string]bool{
		models.RoleAdmin:    true,
		models.RoleOperator: true,
		models.RoleViewer:   true,
	}
	if !validRoles[newRole] {
		return errors.New("无效的角色名称")
	}

	result := database.GetDB().Model(&models.User{}).Where("id = ?", targetUserID).Update("role", newRole)
	if result.Error != nil {
		return errors.New("更新用户角色失败")
	}
	if result.RowsAffected == 0 {
		return errors.New("用户不存在")
	}

	slog.Info("User role updated", "admin_id", adminUserID, "target_id", targetUserID, "new_role", newRole)
	return nil
}

func (s *PermissionService) UpdateUserPermissionOverrides(adminUserID, targetUserID uint, overrides models.PermissionOverrides) error {

	var admin models.User
	if err := database.GetDB().First(&admin, adminUserID).Error; err != nil {
		return errors.New("管理员用户不存在")
	}
	if admin.Role != models.RoleAdmin {
		return errors.New("仅管理员可修改用户权限")
	}

	validPerms := make(map[string]bool, len(models.AllPermissions))
	for _, p := range models.AllPermissions {
		validPerms[p] = true
	}
	for _, p := range overrides.Granted {
		if !validPerms[p] {
			return errors.New("无效的权限: " + p)
		}
	}
	for _, p := range overrides.Revoked {
		if !validPerms[p] {
			return errors.New("无效的权限: " + p)
		}
	}

	overridesJSON, err := json.Marshal(overrides)
	if err != nil {
		return errors.New("权限数据序列化失败")
	}

	result := database.GetDB().Model(&models.User{}).Where("id = ?", targetUserID).
		Update("permission_overrides", string(overridesJSON))
	if result.Error != nil {
		return errors.New("更新权限覆盖失败")
	}
	if result.RowsAffected == 0 {
		return errors.New("用户不存在")
	}

	slog.Info("User permission overrides updated", "admin_id", adminUserID, "target_id", targetUserID)
	return nil
}

func (s *PermissionService) ToggleUserActive(adminUserID, targetUserID uint, isActive bool) error {

	var admin models.User
	if err := database.GetDB().First(&admin, adminUserID).Error; err != nil {
		return errors.New("管理员用户不存在")
	}
	if admin.Role != models.RoleAdmin {
		return errors.New("仅管理员可管理用户状态")
	}

	if adminUserID == targetUserID {
		return errors.New("不能禁用自己的账户")
	}

	result := database.GetDB().Model(&models.User{}).Where("id = ?", targetUserID).Update("is_active", isActive)
	if result.Error != nil {
		return errors.New("更新用户状态失败")
	}
	if result.RowsAffected == 0 {
		return errors.New("用户不存在")
	}

	status := "启用"
	if !isActive {
		status = "禁用"
	}
	slog.Info("User active status changed", "admin_id", adminUserID, "target_id", targetUserID, "status", status)
	return nil
}
