package services

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

type fakeLimitClient struct {
	exchanges.ExchangeClient
	closed  atomic.Int32
	queried atomic.Int32
	spot    atomic.Bool
}

func (f *fakeLimitClient) Close() error { f.closed.Add(1); return nil }

func (f *fakeLimitClient) QueryRateLimitStatus(_ context.Context, includeSpotOrders bool) (*models.BinanceRateLimitStatus, error) {
	f.queried.Add(1)
	f.spot.Store(includeSpotOrders)
	return &models.BinanceRateLimitStatus{FuturesIPWeight: models.WeightUsage{Known: true, Used: 42}}, nil
}

func TestQueryRateLimitStatusService(t *testing.T) {
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	aes, err := crypto.NewAESCrypto(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}

	proxy := models.ProxyConfig{UserID: 1, Label: "本地代理", Type: models.ProxyTypeHTTP, Host: "127.0.0.1", Port: 7890,
		Username: "user", Password: "proxy-secret", IsActive: true}
	if err := database.GetDB().Create(&proxy).Error; err != nil {
		t.Fatal(err)
	}
	add := func(rec models.APIKey) uint {
		rec.UserID = 1
		rec.APIKey = "x"
		rec.SecretKey = "x"
		active := rec.IsActive
		if err := database.GetDB().Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		if !active {
			database.GetDB().Model(&rec).Update("is_active", false)
		}
		return rec.ID
	}
	pid := proxy.ID
	bn := models.ExchangeBinance
	self := add(models.APIKey{Exchange: bn, AccountName: "子账户A", UseProxy: true, ProxyID: &pid, IsActive: true})
	add(models.APIKey{Exchange: bn, AccountName: "子账户A", UseProxy: true, ProxyID: &pid, IsActive: true, APIMode: models.APIModeWebSocket})
	add(models.APIKey{Exchange: bn, AccountName: "子账户B", UseProxy: true, ProxyID: &pid, IsActive: true})
	add(models.APIKey{Exchange: bn, AccountName: "子账户C", IsActive: true})
	add(models.APIKey{Exchange: bn, AccountName: "子账户D", UseProxy: true, ProxyID: &pid, IsActive: false})
	okx := add(models.APIKey{Exchange: models.ExchangeOKX, AccountName: "OKX", UseProxy: true, ProxyID: &pid, IsActive: true})

	live := &fakeLimitClient{}
	svc := &ExchangeService{apiKeyService: NewAPIKeyService(aes), proxyService: NewProxyService(),
		clients: map[uint]exchanges.ExchangeClient{self: live}}
	old := rateLimitExitIPFetcher
	rateLimitExitIPFetcher = func(string) string { return "203.0.113.5" }
	t.Cleanup(func() { rateLimitExitIPFetcher = old })

	rep, err := svc.QueryRateLimitStatus(self, true)
	if err != nil || rep == nil || !rep.Supported || rep.Status == nil || rep.Status.FuturesIPWeight.Used != 42 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if live.queried.Load() != 1 || !live.spot.Load() {
		t.Fatal("应调用缓存客户端查询一次，并把现货选项传下去")
	}
	if live.closed.Load() != 0 {
		t.Fatal("不能关闭缓存客户端（它可能是后台推送连接）")
	}
	if rep.AccountName != "子账户A" || rep.ExitIP != "203.0.113.5" {
		t.Fatalf("account=%q exitIP=%q", rep.AccountName, rep.ExitIP)
	}
	if rep.EgressLabel != "http://127.0.0.1:7890" || rep.EgressName != "本地代理" {
		t.Fatalf("egress label=%q name=%q", rep.EgressLabel, rep.EgressName)
	}
	if len(rep.SameEgressAccounts) != 1 || rep.SameEgressAccounts[0] != "子账户B" {
		t.Fatalf("same egress = %v", rep.SameEgressAccounts)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "proxy-secret") || strings.Contains(string(raw), "user:") {
		t.Fatalf("报告里带了代理密码: %s", raw)
	}

	rep2, err := svc.QueryRateLimitStatus(okx, false)
	if err != nil || rep2.Supported || !strings.Contains(rep2.Notice, "只支持") {
		t.Fatalf("okx rep=%+v err=%v", rep2, err)
	}

	if _, err := svc.QueryRateLimitStatus(99999, false); err == nil {
		t.Fatal("记录不存在应返回 error")
	}
}
