package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
)

var ErrVaultLocked = errors.New("vault is locked: enter the master password to unlock")

const FieldPrefix = "enc:v1:"

type AESCrypto struct {
	mu  sync.RWMutex
	key []byte
}

func NewLockedAESCrypto() *AESCrypto {
	return &AESCrypto{}
}

func NewAESCrypto(hexKey string) (*AESCrypto, error) {
	key, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, errors.New("invalid encryption key format")
	}
	if len(key) != 32 {
		return nil, errors.New("encryption key must be 32 bytes (64 hex characters)")
	}
	return &AESCrypto{key: key}, nil
}

func (a *AESCrypto) SetKey(key []byte) error {
	if len(key) != 32 {
		return errors.New("encryption key must be 32 bytes")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.key = key
	return nil
}

func (a *AESCrypto) Lock() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.key {
		a.key[i] = 0
	}
	a.key = nil
}

func (a *AESCrypto) IsUnlocked() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.key) == 32
}

func (a *AESCrypto) Encrypt(plaintext string) (string, error) {
	a.mu.RLock()
	key := a.key
	a.mu.RUnlock()
	if len(key) != 32 {
		return "", ErrVaultLocked
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, aesGCM.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := aesGCM.Seal(nonce, nonce, []byte(plaintext), nil)
	return hex.EncodeToString(ciphertext), nil
}

func (a *AESCrypto) Decrypt(hexCiphertext string) (string, error) {
	a.mu.RLock()
	key := a.key
	a.mu.RUnlock()
	if len(key) != 32 {
		return "", ErrVaultLocked
	}

	ciphertext, err := hex.DecodeString(hexCiphertext)
	if err != nil {
		return "", errors.New("invalid ciphertext format")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := aesGCM.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", errors.New("ciphertext too short")
	}

	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := aesGCM.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", errors.New("decryption failed: invalid key or corrupted data")
	}

	return string(plaintext), nil
}

func (a *AESCrypto) EncryptField(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	enc, err := a.Encrypt(plaintext)
	if err != nil {
		return "", err
	}
	return FieldPrefix + enc, nil
}

func (a *AESCrypto) DecryptField(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, FieldPrefix) {
		return stored, nil
	}
	return a.Decrypt(strings.TrimPrefix(stored, FieldPrefix))
}

func IsFieldEncrypted(stored string) bool {
	return strings.HasPrefix(stored, FieldPrefix)
}
