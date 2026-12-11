package services

import (
	"encoding/hex"
	"errors"
	"strings"
	"sync"

	"github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"gorm.io/gorm"
)

type VaultService struct {
	aes          *crypto.AESCrypto
	legacyKeyHex string

	mu sync.RWMutex

	password string
}

func NewVaultService(aes *crypto.AESCrypto, legacyKeyHex string) *VaultService {
	return &VaultService{aes: aes, legacyKeyHex: legacyKeyHex}
}

type VaultStatus struct {
	Initialized bool `json:"initialized"`
	Unlocked    bool `json:"unlocked"`
}

type KeyCheckResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

func (s *VaultService) KeyCheck() KeyCheckResult {
	if !s.aes.IsUnlocked() {
		return KeyCheckResult{Status: "locked", Message: "尚未解锁"}
	}
	var keys []models.APIKey
	database.GetDB().Where("api_key <> '' OR ws_key <> ''").Order("id ASC").Limit(5).Find(&keys)
	if len(keys) == 0 {
		return KeyCheckResult{Status: "no_keys", Message: "还没有已加密的 API 密钥"}
	}

	for _, k := range keys {
		field := k.APIKey
		if field == "" {
			field = k.WSKey
		}
		if _, err := s.aes.Decrypt(field); err == nil {
			return KeyCheckResult{Status: "ok", Message: "密码与已有 API 密钥匹配"}
		}
	}
	return KeyCheckResult{Status: "mismatch", Message: "密码可能输错:已加密的 API 密钥解不开。此时请不要新增或编辑 API Key,重新打开软件输入正确密码即可"}
}

func (s *VaultService) unlockPassword() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.password
}

func (s *VaultService) rememberPassword(pw string) {
	s.mu.Lock()
	s.password = pw
	s.mu.Unlock()
}

func (s *VaultService) Status() VaultStatus {
	return VaultStatus{
		Initialized: s.isInitialized(),
		Unlocked:    s.aes.IsUnlocked(),
	}
}

func (s *VaultService) IsInitialized() bool {
	return s.isInitialized()
}

func (s *VaultService) IsUnlocked() bool {
	return s.aes.IsUnlocked()
}

func (s *VaultService) isInitialized() bool {
	var count int64
	database.GetDB().Model(&models.VaultMeta{}).Count(&count)
	return count > 0
}

func (s *VaultService) loadMeta() (*models.VaultMeta, error) {
	var meta models.VaultMeta
	if err := database.GetDB().First(&meta).Error; err != nil {
		return nil, errors.New("保险库尚未初始化")
	}
	return &meta, nil
}

func kdfParams(meta *models.VaultMeta) crypto.KDFParams {
	return crypto.KDFParams{Time: meta.KDFTime, Memory: meta.KDFMemory, Threads: meta.KDFThreads}
}

func (s *VaultService) enter(password string) error {

	if strings.TrimSpace(password) == "" {
		return errors.New("主密码不能为空")
	}

	meta, err := s.loadMeta()
	if err != nil {

		if err := s.initialize(password); err != nil {
			return err
		}
		s.rememberPassword(password)
		return nil
	}

	salt, err := hex.DecodeString(meta.SaltHex)
	if err != nil {
		return errors.New("保险库盐损坏")
	}
	key := crypto.DeriveKey(password, salt, kdfParams(meta))

	if err := s.aes.SetKey(key); err != nil {
		return err
	}
	s.rememberPassword(password)
	return nil
}

func (s *VaultService) initialize(password string) error {
	params := crypto.DefaultKDFParams()
	salt, err := crypto.GenerateSalt()
	if err != nil {
		return errors.New("生成保险库盐失败")
	}
	key := crypto.DeriveKey(password, salt, params)

	migCrypto := crypto.NewLockedAESCrypto()
	if err := migCrypto.SetKey(key); err != nil {
		return errors.New("初始化加密失败")
	}

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		meta := models.VaultMeta{
			ID:         1,
			SaltHex:    hex.EncodeToString(salt),
			KDFTime:    params.Time,
			KDFMemory:  params.Memory,
			KDFThreads: params.Threads,
		}
		if err := tx.Create(&meta).Error; err != nil {
			return errors.New("保存保险库元数据失败")
		}
		if err := s.migrateAPIKeys(tx, migCrypto); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	return s.aes.SetKey(key)
}

func (s *VaultService) SetupMasterPassword(password string) error {
	return s.enter(password)
}

func (s *VaultService) Unlock(password string) error {
	return s.enter(password)
}

func (s *VaultService) Lock() {
	s.aes.Lock()
	s.rememberPassword("")
}

func (s *VaultService) ChangeMasterPassword(oldPassword, newPassword string) error {
	if strings.TrimSpace(newPassword) == "" {
		return errors.New("新主密码不能为空")
	}
	if !s.aes.IsUnlocked() {
		return errors.New("请先解锁后再修改主密码")
	}

	meta, err := s.loadMeta()
	if err != nil {
		return err
	}

	params := crypto.DefaultKDFParams()
	newSalt, err := crypto.GenerateSalt()
	if err != nil {
		return errors.New("生成保险库盐失败")
	}
	newKey := crypto.DeriveKey(newPassword, newSalt, params)
	newCrypto := crypto.NewLockedAESCrypto()
	if err := newCrypto.SetKey(newKey); err != nil {
		return errors.New("初始化新密钥失败")
	}

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := s.reencryptAPIKeys(tx, s.aes, newCrypto); err != nil {
			return err
		}
		meta.SaltHex = hex.EncodeToString(newSalt)
		meta.KDFTime = params.Time
		meta.KDFMemory = params.Memory
		meta.KDFThreads = params.Threads
		if err := tx.Save(meta).Error; err != nil {
			return errors.New("保存保险库失败")
		}
		return nil
	})
	if err != nil {
		return err
	}

	if err := s.aes.SetKey(newKey); err != nil {
		return err
	}
	s.rememberPassword(newPassword)
	return nil
}

func (s *VaultService) migrateAPIKeys(tx *gorm.DB, newCrypto *crypto.AESCrypto) error {
	var keys []models.APIKey
	if err := tx.Find(&keys).Error; err != nil {
		return errors.New("读取已有 API 密钥失败")
	}
	if len(keys) == 0 {
		return nil
	}

	legacyKey := s.legacyKeyHex
	if legacyKey == "" {
		legacyKey = legacyDefaultEncryptionKey
	}
	legacyCrypto, err := crypto.NewAESCrypto(legacyKey)
	if err != nil {
		return errors.New("旧加密密钥无效，无法迁移已有数据")
	}

	reencrypt := func(field string) (string, error) {
		if field == "" {
			return "", nil
		}
		plain, err := legacyCrypto.Decrypt(field)
		if err != nil {
			return "", err
		}
		return newCrypto.Encrypt(plain)
	}

	for i := range keys {
		k := &keys[i]
		fields := []*string{&k.APIKey, &k.SecretKey, &k.WSKey, &k.WSPrivateKey, &k.Passphrase}
		for _, f := range fields {
			nv, err := reencrypt(*f)
			if err != nil {
				return errors.New("无法用旧密钥迁移已有数据；请在 config.yaml 的 security.encryption_key 填回原密钥后重试")
			}
			*f = nv
		}
		if err := tx.Model(&models.APIKey{}).Where("id = ?", k.ID).Updates(map[string]interface{}{
			"api_key":        k.APIKey,
			"secret_key":     k.SecretKey,
			"ws_key":         k.WSKey,
			"ws_private_key": k.WSPrivateKey,
			"passphrase":     k.Passphrase,
		}).Error; err != nil {
			return errors.New("保存迁移后的 API 密钥失败")
		}
	}
	return nil
}

func (s *VaultService) reencryptAPIKeys(tx *gorm.DB, oldCrypto, newCrypto *crypto.AESCrypto) error {
	var keys []models.APIKey
	if err := tx.Find(&keys).Error; err != nil {
		return errors.New("读取 API 密钥失败")
	}
	move := func(field string) (string, error) {
		if field == "" {
			return "", nil
		}
		plain, err := oldCrypto.Decrypt(field)
		if err != nil {
			return "", err
		}
		return newCrypto.Encrypt(plain)
	}
	for i := range keys {
		k := &keys[i]
		fields := []*string{&k.APIKey, &k.SecretKey, &k.WSKey, &k.WSPrivateKey, &k.Passphrase}
		for _, f := range fields {
			nv, err := move(*f)
			if err != nil {
				return errors.New("用旧密钥解密失败，改密码中止（数据未改动）")
			}
			*f = nv
		}
		if err := tx.Model(&models.APIKey{}).Where("id = ?", k.ID).Updates(map[string]interface{}{
			"api_key":        k.APIKey,
			"secret_key":     k.SecretKey,
			"ws_key":         k.WSKey,
			"ws_private_key": k.WSPrivateKey,
			"passphrase":     k.Passphrase,
		}).Error; err != nil {
			return errors.New("保存重新加密后的 API 密钥失败")
		}
	}
	return nil
}

const legacyDefaultEncryptionKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
