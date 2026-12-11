package services

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
)

func newUsageEnv(t *testing.T) *APIKeyService {
	t.Helper()
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	aes, err := crypto.NewAESCrypto(strings.Repeat("cd", 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewAPIKeyService(aes)
}
