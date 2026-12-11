package services

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

func TestLogValidation(t *testing.T) {
	keySvc := newUsageEnv(t)
	rec, err := keySvc.Create(CreateAPIKeyRequest{
		UserID: 1, Label: "demo-account", AccountName: "demo-account", Exchange: models.ExchangeBinance,
		APIMode: models.APIModeREST, APIKey: "validate-log-key-123456", SecretKey: "validate-log-secret-654321",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &ExchangeService{apiKeyService: keySvc}
	runtimelog.ClearView()
	s.logValidation(rec.ID, &APIKeyValidationResult{Valid: true, Message: "验证通过（REST）"}, nil, 1200*time.Millisecond)
	s.logValidation(rec.ID, &APIKeyValidationResult{Valid: false, Message: "网络：TLS handshake timeout", Suggestion: "检查代理"}, nil, 8*time.Second)
	s.logValidation(rec.ID, nil, errors.New("boom"), time.Second)

	list := runtimelog.List()
	if len(list) != 3 {
		t.Fatalf("应写 3 条,实际 %d: %+v", len(list), list)
	}
	if list[0].Level != runtimelog.Success || !strings.Contains(list[0].Message, "验证 HMAC(ID") || !strings.Contains(list[0].Message, "耗时 1.2 秒") {
		t.Fatalf("通过的日志不对: %+v", list[0])
	}
	if list[1].Level != runtimelog.Warning || !strings.Contains(list[1].Message, "TLS handshake timeout") || !strings.Contains(list[1].Message, "建议: 检查代理") {
		t.Fatalf("未通过的日志不对: %+v", list[1])
	}
	if list[2].Level != runtimelog.Warning || !strings.Contains(list[2].Message, "出错: boom") {
		t.Fatalf("出错的日志不对: %+v", list[2])
	}
	for _, e := range list {
		if strings.Contains(e.Message, "validate-log-key") || e.Account != "demo-account" || e.Module != runtimelog.ModuleUI {
			t.Fatalf("日志内容不对: %+v", e)
		}
	}
}
