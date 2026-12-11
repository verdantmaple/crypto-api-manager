package services

import (
	"testing"

	"github.com/crypto-manager/internal/models"
)

func TestApplyMarkPrice(t *testing.T) {
	cache := &CachedAccountData{Positions: []models.Position{
		{Exchange: models.ExchangeBinance, APIKeyID: 1, Symbol: "FIGHTUSDT", Side: models.PositionSideLong, Size: "371", EntryPrice: "0.026994", MarkPrice: "0.026", Leverage: 5},
		{Exchange: models.ExchangeBinance, APIKeyID: 2, Symbol: "FIGHTUSDT", Side: models.PositionSideShort, Size: "-100", EntryPrice: "0.03", MarkPrice: "0.026", Leverage: 10},
		{Exchange: models.ExchangeOKX, APIKeyID: 3, Symbol: "FIGHTUSDT", Side: models.PositionSideLong, Size: "5", EntryPrice: "0.02", MarkPrice: "0.021"},
		{Exchange: models.ExchangeBinance, APIKeyID: 1, Symbol: "BTCUSDT", Side: models.PositionSideLong, Size: "1", EntryPrice: "60000", MarkPrice: "61000"},
	}}
	if !applyMarkPrice(cache, "FIGHTUSDT", "0.028") {
		t.Fatal("want changed")
	}
	long, short, okx, btc := cache.Positions[0], cache.Positions[1], cache.Positions[2], cache.Positions[3]
	if long.MarkPrice != "0.028" || long.UnrealizedPnL != "0.373226" {
		t.Fatalf("long: %+v", long)
	}
	if short.MarkPrice != "0.028" || short.UnrealizedPnL != "0.200000" {
		t.Fatalf("short: %+v", short)
	}
	if okx.MarkPrice != "0.021" || btc.MarkPrice != "61000" {
		t.Fatalf("other positions changed: %+v %+v", okx, btc)
	}
	if applyMarkPrice(cache, "FIGHTUSDT", "0.028") || applyMarkPrice(cache, "XRPUSDT", "1") || applyMarkPrice(nil, "BTCUSDT", "1") || applyMarkPrice(cache, "BTCUSDT", "") {
		t.Fatal("no-op cases must return false")
	}
}

func TestSyncMarkPriceStreamFallback(t *testing.T) {
	dm := NewDataSyncManager(nil, nil, nil)
	stale := dm.syncMarkPriceStream(1, []string{"BTCUSDT", "FIGHTUSDT"}, 7)
	if len(stale) != 2 || !stale["BTCUSDT"] || !stale["FIGHTUSDT"] || dm.markStream != nil {
		t.Fatalf("stale = %v", stale)
	}
	if got := dm.syncMarkPriceStream(1, nil, 0); len(got) != 0 {
		t.Fatalf("no positions: %v", got)
	}
	dm.closeMarkPriceStream()
	dm.closeMarkPriceStream()
}
