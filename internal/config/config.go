package config

import (
	"os"
	"path/filepath"
	"sync"

	"gopkg.in/yaml.v3"
)

type Config struct {
	App          AppConfig          `yaml:"app"`
	Database     DatabaseConfig     `yaml:"database"`
	Security     SecurityConfig     `yaml:"security"`
	Defaults     DefaultsConfig     `yaml:"defaults"`
	Proxy        ProxyConfig        `yaml:"proxy"`
	Notification NotificationConfig `yaml:"notification"`
	Logging      LoggingConfig      `yaml:"logging"`
}

type AppConfig struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
	Debug   bool   `yaml:"debug"`
}

type DatabaseConfig struct {
	Path string `yaml:"path"`
}

type SecurityConfig struct {
	EncryptionKey  string `yaml:"encryption_key"`
	JWTSecret      string `yaml:"jwt_secret"`
	JWTExpiryHours int    `yaml:"jwt_expiry_hours"`
}

type DefaultsConfig struct {
	RefreshInterval     int      `yaml:"refresh_interval"`
	Theme               string   `yaml:"theme"`
	Language            string   `yaml:"language"`
	HideEmptyExchanges  bool     `yaml:"hide_empty_exchanges"`
	ExcludedStablecoins []string `yaml:"excluded_stablecoins"`
}

type ProxyConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Type     string `yaml:"type"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type NotificationConfig struct {
	SoundEnabled   bool `yaml:"sound_enabled"`
	DesktopEnabled bool `yaml:"desktop_enabled"`
}

type LoggingConfig struct {
	Level      string `yaml:"level"`
	File       string `yaml:"file"`
	MaxSizeMB  int    `yaml:"max_size_mb"`
	MaxBackups int    `yaml:"max_backups"`

	MaxAgeDays int `yaml:"max_age_days"`
}

var (
	instance *Config
	once     sync.Once
	mu       sync.RWMutex
)

func Load(path string) (*Config, error) {
	var cfg Config

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	dbDir := filepath.Dir(cfg.Database.Path)
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return nil, err
	}

	if cfg.Logging.File != "" {
		logDir := filepath.Dir(cfg.Logging.File)
		if err := os.MkdirAll(logDir, 0755); err != nil {
			return nil, err
		}
	}

	mu.Lock()
	instance = &cfg
	mu.Unlock()

	return &cfg, nil
}

func Get() *Config {
	mu.RLock()
	defer mu.RUnlock()
	return instance
}

func Save(path string) error {
	mu.RLock()
	cfg := instance
	mu.RUnlock()

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0644)
}

func Update(fn func(*Config)) {
	mu.Lock()
	defer mu.Unlock()
	if instance != nil {
		fn(instance)
	}
}
