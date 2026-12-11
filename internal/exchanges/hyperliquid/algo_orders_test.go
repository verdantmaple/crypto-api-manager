package hyperliquid

import (
	"context"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

func newCachedTestClient(orders []hlFrontendOrder) *Client {
	c := &Client{walletAddress: "0xtest"}
	c.frontendOrdersCache = orders
	c.frontendOrdersAt = time.Now()
	return c
}

func sampleHLOrders() []hlFrontendOrder {
	return []hlFrontendOrder{
		{Coin: "ETH", Side: "B", LimitPx: "3350.0", Sz: "0.5", OID: 11, Timestamp: 1761800000000, OrderType: "Limit"},
		{Coin: "HYPE", Side: "B", LimitPx: "38.6", Sz: "150", OID: 12, Timestamp: 1761800000001, OrderType: "Take Profit Market",
			ReduceOnly: true, IsTrigger: true, TriggerPx: "38.50", IsPositionTpsl: true},
		{Coin: "HYPE", Side: "B", LimitPx: "44.30", Sz: "150", OID: 13, Timestamp: 1761800000002, OrderType: "Stop Limit",
			ReduceOnly: true, IsTrigger: true, TriggerPx: "44.20"},
	}
}

func TestHLSplitNormalAndTrigger(t *testing.T) {
	c := newCachedTestClient(sampleHLOrders())

	normal, err := c.GetOpenOrders(context.Background(), "")
	if err != nil {
		t.Fatalf("GetOpenOrders: %v", err)
	}
	if len(normal) != 1 || normal[0].OrderID != "11" || normal[0].IsAlgo || normal[0].Category != models.OrderCategoryNormal {
		t.Errorf("normal orders wrong: %+v", normal)
	}

	triggers, err := c.GetOpenConditionalOrders(context.Background(), "")
	if err != nil {
		t.Fatalf("GetOpenConditionalOrders: %v", err)
	}
	if len(triggers) != 2 {
		t.Fatalf("want 2 trigger orders, got %d", len(triggers))
	}

	tp := triggers[0]
	if tp.Category != models.OrderCategoryTakeProfit || tp.TpTriggerPrice != "38.50" || !tp.IsAlgo {
		t.Errorf("take profit wrong: %+v", tp)
	}
	if tp.Price != "" || !tp.ClosePosition || tp.TriggerBy != "mark" || tp.Market != "futures" {
		t.Errorf("take profit price/close/by/market wrong: %+v", tp)
	}

	sl := triggers[1]
	if sl.Category != models.OrderCategoryStopLoss || sl.SlTriggerPrice != "44.20" || sl.Price != "44.30" || sl.ClosePosition {
		t.Errorf("stop loss wrong: %+v", sl)
	}

	ethOnly, _ := c.GetOpenConditionalOrders(context.Background(), "ETH")
	if len(ethOnly) != 0 {
		t.Errorf("ETH has no trigger orders, got %d", len(ethOnly))
	}
}

func TestHLFrontendOrdersCacheIsCopied(t *testing.T) {
	c := newCachedTestClient(sampleHLOrders())
	first, err := c.fetchFrontendOpenOrders(context.Background())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	first[0].Coin = "CHANGED"
	second, _ := c.fetchFrontendOpenOrders(context.Background())
	if second[0].Coin != "ETH" {
		t.Errorf("cache was modified through returned slice: %q", second[0].Coin)
	}
}

func TestHLClassifyAndMarket(t *testing.T) {
	if classifyHLTrigger("Take Profit Limit") != models.OrderCategoryTakeProfit {
		t.Errorf("take profit limit")
	}
	if classifyHLTrigger("Stop Market") != models.OrderCategoryStopLoss {
		t.Errorf("stop market")
	}
	if classifyHLTrigger("Something Else") != models.OrderCategoryTrigger {
		t.Errorf("fallback should be trigger")
	}
	if hlCoinToMarket("@107") != "spot" || hlCoinToMarket("PURR/USDC") != "spot" || hlCoinToMarket("BTC") != "futures" {
		t.Errorf("market detection wrong")
	}
}
