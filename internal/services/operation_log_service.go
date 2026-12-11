package services

import (
	"strings"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
	"gorm.io/gorm"
)

type OperationLogService struct{}

func NewOperationLogService() *OperationLogService {
	return &OperationLogService{}
}

func (s *OperationLogService) Add(userID uint, level string, category string, message string, detail string, source string) (*models.OperationLog, error) {
	entry := models.OperationLog{
		UserID:   userID,
		Level:    normalizeLogValue(level, "info"),
		Category: normalizeLogValue(category, "system"),

		Message: strings.TrimSpace(runtimelog.Redact(message)),
		Detail:  strings.TrimSpace(runtimelog.Redact(detail)),
		Source:  normalizeLogValue(source, "frontend"),
	}
	if entry.Message == "" {
		entry.Message = "(empty message)"
	}
	if err := database.GetDB().Create(&entry).Error; err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *OperationLogService) List(limit int, category string, level string, keyword string) ([]models.OperationLog, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}

	query := database.GetDB().Model(&models.OperationLog{})
	if c := strings.TrimSpace(category); c != "" {
		query = query.Where("category = ?", c)
	}
	if l := strings.TrimSpace(level); l != "" {
		query = query.Where("level = ?", l)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		query = query.Where("message LIKE ? OR detail LIKE ?", like, like)
	}

	var logs []models.OperationLog
	if err := query.Order("created_at DESC").Limit(limit).Find(&logs).Error; err != nil {
		return nil, err
	}
	return logs, nil
}

const OperationLogSystemCategory = "system"

func (s *OperationLogService) ListOperations(limit int) ([]models.OperationLog, error) {
	return listOperationLogs(limit, "category <> ?")
}

func (s *OperationLogService) ListSystemHistory(limit int) ([]models.OperationLog, error) {
	return listOperationLogs(limit, "category = ?")
}

func listOperationLogs(limit int, condition string) ([]models.OperationLog, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	var logs []models.OperationLog
	err := database.GetDB().Where(condition, OperationLogSystemCategory).Order("created_at DESC, id DESC").Limit(limit).Find(&logs).Error
	if err != nil {
		return nil, err
	}
	return logs, nil
}

func (s *OperationLogService) ClearByCategories(categories []string) error {
	if len(categories) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(categories))
	for _, c := range categories {
		if v := strings.TrimSpace(c); v != "" {
			normalized = append(normalized, v)
		}
	}
	if len(normalized) == 0 {
		return nil
	}
	return database.GetDB().Where("category IN ?", normalized).Delete(&models.OperationLog{}).Error
}

func (s *OperationLogService) ClearAll() error {
	return database.GetDB().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&models.OperationLog{}).Error
}

func normalizeLogValue(value string, fallback string) string {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return fallback
	}
	return trimmed
}
