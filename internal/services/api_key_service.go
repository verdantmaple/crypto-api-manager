package services

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"time"

	"github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

type APIKeyService struct {
	aesCrypto *crypto.AESCrypto
}

func NewAPIKeyService(aesCrypto *crypto.AESCrypto) *APIKeyService {
	return &APIKeyService{aesCrypto: aesCrypto}
}

type CreateAPIKeyRequest struct {
	UserID          uint            `json:"user_id"`
	Label           string          `json:"label"`
	AccountName     string          `json:"account_name"`
	Exchange        models.Exchange `json:"exchange"`
	APIMode         models.APIMode  `json:"api_mode"`
	APIKey          string          `json:"api_key"`
	SecretKey       string          `json:"secret_key"`
	WSKey           string          `json:"ws_key"`
	WSPrivateKey    string          `json:"ws_private_key"`
	Passphrase      string          `json:"passphrase"`
	WalletAddress   string          `json:"wallet_address"`
	Permissions     string          `json:"permissions"`
	SyncEnabled     bool            `json:"sync_enabled"`
	UseProxy        bool            `json:"use_proxy"`
	ProxyID         *uint           `json:"proxy_id"`
	Notes           string          `json:"notes"`
	SubAccountEmail string          `json:"sub_account_email"`

	ParentKeyID *uint `json:"parent_key_id"`
}

func (s *APIKeyService) Create(req CreateAPIKeyRequest) (*models.APIKeyDecrypted, error) {
	if strings.TrimSpace(req.Label) == "" {
		return nil, errors.New("label is required")
	}
	if req.Exchange == "" {
		return nil, errors.New("exchange is required")
	}

	apiMode := req.APIMode
	if apiMode == "" {
		apiMode = models.APIModeREST
	}

	restAPIKeyInput := strings.TrimSpace(req.APIKey)
	restSecretInput := strings.TrimSpace(req.SecretKey)
	wsKeyInput := strings.TrimSpace(req.WSKey)
	wsPrivateKeyInput := strings.TrimSpace(req.WSPrivateKey)
	walletAddress := strings.TrimSpace(req.WalletAddress)

	if wsKeyInput == "" {
		wsKeyInput = restAPIKeyInput
	}
	if wsPrivateKeyInput == "" {
		wsPrivateKeyInput = restSecretInput
	}
	if restAPIKeyInput == "" {
		restAPIKeyInput = wsKeyInput
	}
	if restSecretInput == "" {
		restSecretInput = wsPrivateKeyInput
	}

	if apiMode == models.APIModeWebSocket {
		if wsKeyInput == "" {
			return nil, errors.New("websocket key is required")
		}
		if wsPrivateKeyInput == "" && walletAddress == "" {
			return nil, errors.New("websocket private key is required")
		}
		if wsPrivateKeyInput != "" && !isValidWebSocketPrivateKey(wsPrivateKeyInput) {
			return nil, errors.New("invalid websocket private key format, expected PEM PRIVATE KEY")
		}

		if err := checkBinanceWSPrivateKey(req.Exchange, wsPrivateKeyInput); err != nil {
			return nil, err
		}
	} else {
		if restAPIKeyInput == "" {
			return nil, errors.New("api key is required")
		}
		if restSecretInput == "" && walletAddress == "" {
			return nil, errors.New("secret key is required")
		}
	}

	parentID, err := validateParentKeyID(req.ParentKeyID, req.UserID, req.Exchange, 0)
	if err != nil {
		return nil, err
	}

	encryptedAPIKey, err := s.encryptOptional(restAPIKeyInput)
	if err != nil {
		return nil, errors.New("failed to encrypt API key")
	}
	encryptedSecret, err := s.encryptOptional(restSecretInput)
	if err != nil {
		return nil, errors.New("failed to encrypt secret key")
	}
	encryptedWSKey, err := s.encryptOptional(wsKeyInput)
	if err != nil {
		return nil, errors.New("failed to encrypt websocket key")
	}
	encryptedWSPrivateKey, err := s.encryptOptional(wsPrivateKeyInput)
	if err != nil {
		return nil, errors.New("failed to encrypt websocket private key")
	}
	encryptedPassphrase, err := s.encryptOptional(strings.TrimSpace(req.Passphrase))
	if err != nil {
		return nil, errors.New("failed to encrypt passphrase")
	}

	syncEnabled := req.SyncEnabled

	apiKey := models.APIKey{
		UserID:          req.UserID,
		Label:           strings.TrimSpace(req.Label),
		AccountName:     strings.TrimSpace(req.AccountName),
		Exchange:        req.Exchange,
		APIMode:         apiMode,
		APIKey:          encryptedAPIKey,
		SecretKey:       encryptedSecret,
		WSKey:           encryptedWSKey,
		WSPrivateKey:    encryptedWSPrivateKey,
		Passphrase:      encryptedPassphrase,
		WalletAddress:   walletAddress,
		Permissions:     req.Permissions,
		IsActive:        true,
		SyncEnabled:     syncEnabled,
		UseProxy:        req.UseProxy,
		ProxyID:         req.ProxyID,
		Notes:           req.Notes,
		SubAccountEmail: strings.TrimSpace(req.SubAccountEmail),
		ParentKeyID:     parentID,
	}

	result := database.GetDB().Create(&apiKey)
	if result.Error != nil {
		return nil, errors.New("failed to save API key")
	}

	if !syncEnabled {
		if err := database.GetDB().Model(&models.APIKey{}).Where("id = ?", apiKey.ID).Update("sync_enabled", false).Error; err != nil {
			return nil, errors.New("failed to save API key")
		}
		apiKey.SyncEnabled = false
	}

	return s.toDecrypted(&apiKey), nil
}

func (s *APIKeyService) List(userID uint) ([]models.APIKeyDecrypted, error) {
	var apiKeys []models.APIKey
	result := database.GetDB().Where("user_id = ?", userID).Order("created_at DESC").Find(&apiKeys)
	if result.Error != nil {
		return nil, result.Error
	}

	decrypted := make([]models.APIKeyDecrypted, len(apiKeys))
	for i, key := range apiKeys {
		decrypted[i] = *s.toDecrypted(&key)
	}
	return decrypted, nil
}

func (s *APIKeyService) ListByExchange(userID uint, exchange models.Exchange) ([]models.APIKeyDecrypted, error) {
	var apiKeys []models.APIKey
	result := database.GetDB().Where("user_id = ? AND exchange = ?", userID, exchange).Order("created_at DESC").Find(&apiKeys)
	if result.Error != nil {
		return nil, result.Error
	}

	decrypted := make([]models.APIKeyDecrypted, len(apiKeys))
	for i, key := range apiKeys {
		decrypted[i] = *s.toDecrypted(&key)
	}
	return decrypted, nil
}

func (s *APIKeyService) getDecryptedKey(id uint) (*models.APIKey, string, string, string, string, string, error) {
	var apiKey models.APIKey
	result := database.GetDB().First(&apiKey, id)
	if result.Error != nil {
		return nil, "", "", "", "", "", errors.New("API key not found")
	}

	plainAPIKey, err := s.decryptOptional(apiKey.APIKey)
	if err != nil {
		return nil, "", "", "", "", "", errors.New("failed to decrypt API key")
	}
	plainSecret, err := s.decryptOptional(apiKey.SecretKey)
	if err != nil {
		return nil, "", "", "", "", "", errors.New("failed to decrypt secret key")
	}
	plainPassphrase, err := s.decryptOptional(apiKey.Passphrase)
	if err != nil {
		return nil, "", "", "", "", "", errors.New("failed to decrypt passphrase")
	}
	plainWSKey, err := s.decryptOptional(apiKey.WSKey)
	if err != nil {
		return nil, "", "", "", "", "", errors.New("failed to decrypt websocket key")
	}
	plainWSPrivateKey, err := s.decryptOptional(apiKey.WSPrivateKey)
	if err != nil {
		return nil, "", "", "", "", "", errors.New("failed to decrypt websocket private key")
	}

	return &apiKey, plainAPIKey, plainSecret, plainPassphrase, plainWSKey, plainWSPrivateKey, nil
}

func (s *APIKeyService) Update(id uint, req CreateAPIKeyRequest) (*models.APIKeyDecrypted, error) {
	var apiKey models.APIKey
	result := database.GetDB().First(&apiKey, id)
	if result.Error != nil {
		return nil, errors.New("API key not found")
	}

	apiKey.Label = req.Label
	apiKey.AccountName = req.AccountName
	apiKey.Exchange = req.Exchange
	if req.APIMode != "" {
		apiKey.APIMode = req.APIMode
	}
	apiKey.WalletAddress = req.WalletAddress
	apiKey.Permissions = req.Permissions
	apiKey.SyncEnabled = req.SyncEnabled
	apiKey.UseProxy = req.UseProxy
	apiKey.ProxyID = req.ProxyID
	apiKey.Notes = req.Notes

	apiKey.SubAccountEmail = strings.TrimSpace(req.SubAccountEmail)

	parentID, err := validateParentKeyID(req.ParentKeyID, apiKey.UserID, apiKey.Exchange, apiKey.ID)
	if err != nil {
		return nil, err
	}
	apiKey.ParentKeyID = parentID

	if (req.APIKey != "" && !strings.HasPrefix(req.APIKey, "****")) ||
		(req.WSKey != "" && !strings.HasPrefix(req.WSKey, "****")) {
		apiKey.AccountUID = ""
		apiKey.AccountUIDAt = nil
	}

	if req.APIKey != "" && !strings.HasPrefix(req.APIKey, "****") {
		encrypted, err := s.aesCrypto.Encrypt(req.APIKey)
		if err != nil {
			return nil, errors.New("failed to encrypt API key")
		}
		apiKey.APIKey = encrypted
	}

	if req.SecretKey != "" && !strings.HasPrefix(req.SecretKey, "****") {
		encrypted, err := s.aesCrypto.Encrypt(req.SecretKey)
		if err != nil {
			return nil, errors.New("failed to encrypt secret key")
		}
		apiKey.SecretKey = encrypted
	}

	if req.WSKey != "" && !strings.HasPrefix(req.WSKey, "****") {
		encrypted, err := s.aesCrypto.Encrypt(req.WSKey)
		if err != nil {
			return nil, errors.New("failed to encrypt websocket key")
		}
		apiKey.WSKey = encrypted
	}

	if req.WSPrivateKey != "" && !strings.HasPrefix(req.WSPrivateKey, "****") {
		if !isValidWebSocketPrivateKey(req.WSPrivateKey) {
			return nil, errors.New("invalid websocket private key format, expected PEM PRIVATE KEY")
		}

		if err := checkBinanceWSPrivateKey(apiKey.Exchange, req.WSPrivateKey); err != nil {
			return nil, err
		}
		encrypted, err := s.aesCrypto.Encrypt(req.WSPrivateKey)
		if err != nil {
			return nil, errors.New("failed to encrypt websocket private key")
		}
		apiKey.WSPrivateKey = encrypted
	}

	if req.Passphrase != "" && !strings.HasPrefix(req.Passphrase, "****") {
		encrypted, err := s.aesCrypto.Encrypt(req.Passphrase)
		if err != nil {
			return nil, errors.New("failed to encrypt passphrase")
		}
		apiKey.Passphrase = encrypted
	}

	database.GetDB().Save(&apiKey)
	return s.toDecrypted(&apiKey), nil
}

func (s *APIKeyService) Delete(id uint) error {
	result := database.GetDB().Delete(&models.APIKey{}, id)
	if result.Error != nil {
		return errors.New("failed to delete API key")
	}

	database.GetDB().Model(&models.APIKey{}).Where("parent_key_id = ?", id).Update("parent_key_id", nil)
	return nil
}

func (s *APIKeyService) ToggleActive(id uint) (*models.APIKeyDecrypted, error) {
	var apiKey models.APIKey
	result := database.GetDB().First(&apiKey, id)
	if result.Error != nil {
		return nil, errors.New("API key not found")
	}

	apiKey.IsActive = !apiKey.IsActive
	database.GetDB().Save(&apiKey)
	return s.toDecrypted(&apiKey), nil
}

func (s *APIKeyService) ToggleSyncEnabled(id uint) (*models.APIKeyDecrypted, error) {
	var apiKey models.APIKey
	result := database.GetDB().First(&apiKey, id)
	if result.Error != nil {
		return nil, errors.New("API key not found")
	}

	apiKey.SyncEnabled = !apiKey.SyncEnabled
	database.GetDB().Save(&apiKey)
	return s.toDecrypted(&apiKey), nil
}

func (s *APIKeyService) UpdateLastUsed(id uint) {
	now := time.Now()
	database.GetDB().Model(&models.APIKey{}).Where("id = ?", id).Update("last_used", &now)
}

func (s *APIKeyService) GetByID(id uint) (*models.APIKey, error) {
	var key models.APIKey
	if err := database.GetDB().First(&key, id).Error; err != nil {
		return nil, errors.New("API key not found")
	}
	return &key, nil
}

func (s *APIKeyService) GetExchangesWithKeys(userID uint) ([]string, error) {
	var exchanges []string
	result := database.GetDB().Model(&models.APIKey{}).
		Where("user_id = ?", userID).
		Distinct("exchange").
		Pluck("exchange", &exchanges)
	if result.Error != nil {
		return nil, result.Error
	}
	return exchanges, nil
}

func (s *APIKeyService) encryptOptional(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	return s.aesCrypto.Encrypt(value)
}

func (s *APIKeyService) decryptOptional(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	return s.aesCrypto.Decrypt(value)
}

func isValidWebSocketPrivateKey(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}

	block, _ := pem.Decode([]byte(trimmed))
	if block == nil {
		return false
	}
	if !strings.Contains(block.Type, "PRIVATE KEY") {
		return false
	}

	if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return true
	}
	if _, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return true
	}
	if _, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return true
	}

	return false
}

func validateParentKeyID(parentID *uint, userID uint, exchange models.Exchange, selfID uint) (*uint, error) {
	if parentID == nil || *parentID == 0 {
		return nil, nil
	}
	if selfID != 0 && *parentID == selfID {
		return nil, errors.New("不能把账户附属到它自己")
	}
	var parent models.APIKey
	if err := database.GetDB().First(&parent, *parentID).Error; err != nil {
		return nil, errors.New("选择的主账户不存在(可能已被删除),请重新选择")
	}
	if parent.UserID != userID {
		return nil, errors.New("选择的主账户不属于当前用户")
	}
	if parent.Exchange != exchange {
		return nil, errors.New("主账户必须与本账户是同一个交易所")
	}
	if parent.ParentKeyID != nil {
		return nil, errors.New("选择的账户本身附属于其它主账户;只支持一层(主账户 → 子账户)")
	}
	id := *parentID
	return &id, nil
}

func checkBinanceWSPrivateKey(exchange models.Exchange, pemText string) error {
	if exchange != models.ExchangeBinance || strings.TrimSpace(pemText) == "" {
		return nil
	}
	if _, err := binance.ParseEd25519PrivateKeyPEM(pemText); err != nil {
		return errors.New("币安 WebSocket 私钥必须是未加密的 PKCS#8 Ed25519 PEM(-----BEGIN PRIVATE KEY-----):" + err.Error() + ";可先点'测试'查看改法")
	}
	return nil
}

func (s *APIKeyService) toDecrypted(key *models.APIKey) *models.APIKeyDecrypted {
	plainAPIKey, _ := s.decryptOptional(key.APIKey)
	plainSecret, _ := s.decryptOptional(key.SecretKey)
	plainWSKey, _ := s.decryptOptional(key.WSKey)
	plainWSPrivateKey, _ := s.decryptOptional(key.WSPrivateKey)
	plainPassphrase, _ := s.decryptOptional(key.Passphrase)

	return &models.APIKeyDecrypted{
		ID:              key.ID,
		UserID:          key.UserID,
		Label:           key.Label,
		AccountName:     key.AccountName,
		Exchange:        key.Exchange,
		APIMode:         key.APIMode,
		APIKey:          models.MaskKey(plainAPIKey),
		SecretKey:       models.MaskKey(plainSecret),
		WSKey:           models.MaskKey(plainWSKey),
		WSPrivateKey:    models.MaskKey(plainWSPrivateKey),
		Passphrase:      models.MaskKey(plainPassphrase),
		WalletAddress:   key.WalletAddress,
		Permissions:     key.Permissions,
		IsActive:        key.IsActive,
		SyncEnabled:     key.SyncEnabled,
		UseProxy:        key.UseProxy,
		ProxyID:         key.ProxyID,
		Notes:           key.Notes,
		SubAccountEmail: key.SubAccountEmail,
		ParentKeyID:     key.ParentKeyID,
		AccountUID:      key.AccountUID,
		AccountUIDAt:    key.AccountUIDAt,
		LastUsed:        key.LastUsed,
		CreatedAt:       key.CreatedAt,
	}
}

func (s *APIKeyService) getPlainCredentials(id uint) (*models.APIKey, *plainCredentials, error) {
	key, apiKey, secret, passphrase, wsKey, wsPriv, err := s.getDecryptedKey(id)
	if err != nil {
		return nil, nil, err
	}
	return key, &plainCredentials{
		APIKey:       apiKey,
		SecretKey:    secret,
		Passphrase:   passphrase,
		WSKey:        wsKey,
		WSPrivateKey: wsPriv,
	}, nil
}

type plainCredentials struct {
	APIKey       string
	SecretKey    string
	Passphrase   string
	WSKey        string
	WSPrivateKey string
}
