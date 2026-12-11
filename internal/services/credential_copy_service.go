package services

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	credentialClipboardClearAfter = 60 * time.Second

	credentialMaxPasswordFails = 5

	credentialLockDuration = 60 * time.Second
)

type textClipboard interface {
	SetText(text string) bool
	Text() (string, bool)
}

var credentialFieldNames = map[string]string{
	"api_key":        "API Key",
	"secret_key":     "Secret Key",
	"ws_key":         "Ed25519 API Key",
	"ws_private_key": "Ed25519 私钥",
	"passphrase":     "Passphrase",
}

func credentialFieldAllowed(mode models.APIMode, field string) bool {
	switch field {
	case "passphrase":
		return true
	case "api_key", "secret_key":
		return mode != models.APIModeWebSocket
	case "ws_key", "ws_private_key":
		return mode == models.APIModeWebSocket
	}
	return false
}

type CredentialCopyService struct {
	apiKeyService *APIKeyService
	vaultService  *VaultService
	operationLog  *OperationLogService

	clipboard textClipboard

	app *application.App

	savePath func(fileName string) (string, error)

	mu          sync.Mutex
	failCount   int
	lockedUntil time.Time

	now       func() time.Time
	afterFunc func(d time.Duration, f func())
}

func NewCredentialCopyService(apiKeyService *APIKeyService, vaultService *VaultService, operationLog *OperationLogService) *CredentialCopyService {
	return &CredentialCopyService{
		apiKeyService: apiKeyService,
		vaultService:  vaultService,
		operationLog:  operationLog,
		now:           time.Now,
		afterFunc: func(d time.Duration, f func()) {
			time.AfterFunc(d, f)
		},
	}
}

func (s *CredentialCopyService) SetApp(app *application.App) {
	if app == nil {
		return
	}
	s.app = app
	if app.Clipboard == nil {
		return
	}
	s.clipboard = app.Clipboard
}

type CredentialCopyRequest struct {
	KeyID    uint   `json:"key_id"`
	Field    string `json:"field"`
	Password string `json:"password"`
}

type CredentialCopyResult struct {
	FieldName         string `json:"field_name"`
	Masked            string `json:"masked"`
	ClearAfterSeconds int    `json:"clear_after_seconds"`
}

func (s *CredentialCopyService) CopyCredential(req CredentialCopyRequest) (*CredentialCopyResult, error) {

	fieldName, ok := credentialFieldNames[req.Field]
	if !ok {
		return nil, fmt.Errorf("不支持复制这个字段: %s", req.Field)
	}

	if err := s.checkPassword(req.Password); err != nil {
		s.writeLog(0, "warning", fmt.Sprintf("复制完整密钥被拒绝: 记录 %d / %s", req.KeyID, fieldName), err.Error())
		return nil, err
	}

	record, creds, err := s.apiKeyService.getPlainCredentials(req.KeyID)
	if err != nil {
		return nil, fmt.Errorf("读取密钥失败: %w", err)
	}
	if !credentialFieldAllowed(record.APIMode, req.Field) {
		return nil, fmt.Errorf("这条记录是 %s 记录,没有 %s", record.APIMode, fieldName)
	}
	value := pickCredentialField(creds, req.Field)
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("这条记录没有保存 %s", fieldName)
	}

	if s.clipboard == nil {
		return nil, errors.New("剪贴板不可用")
	}
	if !s.clipboard.SetText(value) {
		return nil, errors.New("写入剪贴板失败")
	}

	s.scheduleClear(sha256.Sum256([]byte(value)))

	masked := models.MaskKey(value)
	account := accountDisplayName(record.AccountName, record.Label, record.ID)
	s.writeLog(record.UserID, "info",
		fmt.Sprintf("复制完整密钥: %s / %s / %s", account, fieldName, masked),
		fmt.Sprintf("记录 %d,%d 秒后自动清空剪贴板", record.ID, int(credentialClipboardClearAfter/time.Second)))

	return &CredentialCopyResult{
		FieldName:         fieldName,
		Masked:            masked,
		ClearAfterSeconds: int(credentialClipboardClearAfter / time.Second),
	}, nil
}

func (s *CredentialCopyService) checkPassword(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if now.Before(s.lockedUntil) {
		wait := int(s.lockedUntil.Sub(now).Seconds()) + 1
		return fmt.Errorf("启动密码连续输错 %d 次,请 %d 秒后再试", credentialMaxPasswordFails, wait)
	}

	want := s.vaultService.unlockPassword()
	if want == "" {
		return errors.New("软件已锁定,请重新解锁")
	}
	if password == "" {
		return errors.New("请输入启动密码")
	}

	if subtle.ConstantTimeCompare([]byte(password), []byte(want)) == 1 {
		s.failCount = 0
		return nil
	}

	s.failCount++
	if s.failCount >= credentialMaxPasswordFails {
		s.failCount = 0
		s.lockedUntil = now.Add(credentialLockDuration)
		return fmt.Errorf("启动密码不对,已连续输错 %d 次,%d 秒内不能复制", credentialMaxPasswordFails, int(credentialLockDuration/time.Second))
	}
	return fmt.Errorf("启动密码不对(还可以再试 %d 次)", credentialMaxPasswordFails-s.failCount)
}

func (s *CredentialCopyService) scheduleClear(digest [32]byte) {
	clipboard := s.clipboard
	s.afterFunc(credentialClipboardClearAfter, func() {
		current, ok := clipboard.Text()
		if !ok {
			return
		}
		if sha256.Sum256([]byte(current)) != digest {
			return
		}
		if !clipboard.SetText("") {
			slog.Warn("clear clipboard after credential copy failed")
		}
	})
}

func pickCredentialField(creds *plainCredentials, field string) string {
	switch field {
	case "api_key":
		return creds.APIKey
	case "secret_key":
		return creds.SecretKey
	case "ws_key":
		return creds.WSKey
	case "ws_private_key":
		return creds.WSPrivateKey
	case "passphrase":
		return creds.Passphrase
	}
	return ""
}

func (s *CredentialCopyService) writeLog(userID uint, level, message, detail string) {
	if s.operationLog == nil {
		return
	}
	if _, err := s.operationLog.Add(userID, level, "api", message, detail, "backend"); err != nil {
		slog.Error("write credential copy operation log failed", "error", err)
	}
}
