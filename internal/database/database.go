package database

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/crypto-manager/internal/models"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

func Initialize(dbPath string) error {

	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create database directory: %w", err)
	}

	gormLogger := logger.Default.LogMode(logger.Warn)

	var err error
	DB, err = gorm.Open(sqlite.Open(dbPath+"?_journal_mode=WAL&_busy_timeout=5000"), &gorm.Config{
		Logger: gormLogger,
	})
	if err != nil {
		return fmt.Errorf("failed to connect to database: %w", err)
	}

	DB.Exec("PRAGMA journal_mode=WAL")
	DB.Exec("PRAGMA foreign_keys=ON")

	slog.Info("Database connected", "path", dbPath)

	if err := autoMigrate(); err != nil {
		return fmt.Errorf("failed to migrate database: %w", err)
	}

	slog.Info("Database migration completed")
	return nil
}

func autoMigrate() error {
	return DB.AutoMigrate(
		&models.VaultMeta{},
		&models.User{},
		&models.Role{},
		&models.APIKey{},
		&models.ProxyConfig{},
		&models.AppSettings{},
		&models.Order{},
		&models.LocalWithdrawRecord{},
		&models.LocalTransferRecord{},
		&models.OperationLog{},
		&models.IPLabel{},

		&models.FuturesTrade{},
		&models.FuturesIncome{},
		&models.FuturesHistorySyncState{},
	)
}

func GetDB() *gorm.DB {
	return DB
}

func Close() error {
	if DB != nil {
		sqlDB, err := DB.DB()
		if err != nil {
			return err
		}
		return sqlDB.Close()
	}
	return nil
}
