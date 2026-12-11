package services

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

type closeCountingClient struct {
	exchanges.ExchangeClient
	closed atomic.Int32
}

func (c *closeCountingClient) Close() error {
	c.closed.Add(1)
	return nil
}

func TestValidateBinanceKeepsLiveClient(t *testing.T) {
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	aes, err := crypto.NewAESCrypto(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}

	rec := models.APIKey{UserID: 1, Exchange: models.ExchangeBinance, APIMode: models.APIModeWebSocket,
		AccountName: "子账户", Label: "子", APIKey: "not-encrypted", SecretKey: "not-encrypted", IsActive: true}
	if err := database.GetDB().Create(&rec).Error; err != nil {
		t.Fatal(err)
	}

	live := &closeCountingClient{}
	svc := &ExchangeService{apiKeyService: NewAPIKeyService(aes), clients: map[uint]exchanges.ExchangeClient{rec.ID: live}}

	result, err := svc.ValidateAPIKey(rec.ID)
	if err != nil || result == nil || result.Valid {
		t.Fatalf("result=%+v err=%v(解密失败应返回不通过)", result, err)
	}
	if live.closed.Load() != 0 {
		t.Fatal("验证币安记录时不能关闭缓存里的客户端(它就是后台推送连接)")
	}
	svc.mu.RLock()
	_, still := svc.clients[rec.ID]
	svc.mu.RUnlock()
	if !still {
		t.Fatal("验证币安记录时不能把客户端移出缓存")
	}
}
