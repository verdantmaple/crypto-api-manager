package services

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
)

func TestDescribePush(t *testing.T) {
	cache := &CachedAccountData{
		Positions: []models.Position{
			{APIKeyID: 11, Symbol: "BTCUSDT", Side: models.PositionSideLong, Size: "0.010"},
			{APIKeyID: 11, Symbol: "ETHUSDT", Side: models.PositionSideLong, Size: "1"},
			{APIKeyID: 11, Symbol: "ETHUSDT", Side: models.PositionSideShort, Size: "-2"},
		},
		FuturesAssets: []models.FuturesAsset{{APIKeyID: 11, Asset: "USDT", WalletBalance: "100.00"}},
	}
	got := describePush(cache, models.AccountPush{
		Reason:   "ORDER",
		Balances: []models.AccountPushBalance{{Asset: "USDT", WalletBalance: "99.50"}, {Asset: "BNB", WalletBalance: "0"}},
		Positions: []models.AccountPushPosition{
			{Symbol: "BTCUSDT", PositionSide: "BOTH", Amount: "0"},
			{Symbol: "ETHUSDT", PositionSide: "BOTH", Amount: "0"},
			{Symbol: "ETHUSDT", PositionSide: "SHORT", Amount: "-3"},
			{Symbol: "ETHUSDT", PositionSide: "LONG", Amount: "1.0"},
		},
	}, pushIDs)
	want := "持仓 BTCUSDT 0.01 → 0(已平仓),原因 成交|持仓 ETHUSDT(SHORT)-2 → -3,原因 成交|合约余额 USDT 100 → 99.5,原因 成交"
	if s := strings.Join(got, "|"); s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
}

func TestOperationLogSplit(t *testing.T) {
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	s := NewOperationLogService()
	_, _ = s.Add(1, "error", "system", "数据同步错误", "", "frontend")
	_, _ = s.Add(1, "error", "wallet", "划转失败", `Post "https://api.binance.com/sapi/v1/x?signature=abc": eof`, "frontend")
	ops, err := s.ListOperations(0)
	if err != nil || len(ops) != 1 || ops[0].Category != "wallet" || strings.Contains(ops[0].Detail, "abc") {
		t.Fatalf("ops = %+v %v", ops, err)
	}
	hist, err := s.ListSystemHistory(0)
	if err != nil || len(hist) != 1 || hist[0].Category != "system" {
		t.Fatalf("hist = %+v %v", hist, err)
	}
}
