package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFuturesHistoryEndpoints(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/fapi/v1/userTrades":
			if q.Get("symbol") != "BTCUSDT" || q.Get("limit") != "1000" {
				t.Errorf("userTrades params: %v", q)
			}
			if q.Get("fromId") != "" && (q.Get("startTime") != "" || q.Get("endTime") != "") {
				t.Errorf("fromId must not be sent with time params: %v", q)
			}
			_, _ = w.Write([]byte(`[{"buyer":true,"commission":"0.01","commissionAsset":"USDT","id":42,"maker":false,
				"orderId":7,"price":"100.5","qty":"0.2","quoteQty":"20.1","realizedPnl":"0","side":"BUY",
				"positionSide":"LONG","symbol":"BTCUSDT","time":1764800000000}]`))
		case "/fapi/v1/income":
			_, _ = w.Write([]byte(`[{"symbol":"BTCUSDT","incomeType":"FUNDING_FEE","income":"-0.12","asset":"USDT",
				"info":"","time":1764800000001,"tranId":9689322392,"tradeId":""}]`))
		case "/fapi/v1/order":
			if q.Get("symbol") != "BTCUSDT" || q.Get("orderId") != "7" {
				t.Errorf("order params: %v", q)
			}
			_, _ = w.Write([]byte(`{"avgPrice":"100.5","clientOrderId":"cm-1","cumQuote":"20.1","executedQty":"0.2",
				"orderId":7,"origQty":"0.2","origType":"LIMIT","price":"100.5","reduceOnly":false,"side":"BUY",
				"positionSide":"LONG","status":"FILLED","stopPrice":"0","closePosition":false,"symbol":"BTCUSDT",
				"time":1764800000000,"timeInForce":"GTC","type":"LIMIT","updateTime":1764800000100,
				"workingType":"CONTRACT_PRICE","priceProtect":false,"priceMatch":"NONE",
				"selfTradePreventionMode":"EXPIRE_MAKER","goodTillDate":0}`))
		case "/fapi/v2/positionRisk":
			_, _ = w.Write([]byte(`[{"symbol":"BTCUSDT","positionAmt":"0.2","positionSide":"LONG"},
				{"symbol":"ETHUSDT","positionAmt":"0.000","positionSide":"BOTH"}]`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c := newTestClient(server.URL)
	ctx := context.Background()

	trades, err := c.GetFuturesUserTrades(ctx, "btcusdt", 1, 2, 0)
	if err != nil || len(trades) != 1 {
		t.Fatalf("GetFuturesUserTrades err=%v len=%d", err, len(trades))
	}
	tr := trades[0]
	if tr.TradeID != 42 || tr.OrderID != "7" || tr.PositionSide != "LONG" || tr.Side != "BUY" || tr.Price != "100.5" {
		t.Errorf("trade parsed wrong: %+v", tr)
	}
	if _, err := c.GetFuturesUserTradesFromID(ctx, "BTCUSDT", 43, 1000); err != nil {
		t.Errorf("GetFuturesUserTradesFromID err=%v", err)
	}

	incomes, err := c.GetFuturesIncomeHistory(ctx, 1, 2, 1000)
	if err != nil || len(incomes) != 1 {
		t.Fatalf("GetFuturesIncomeHistory err=%v len=%d", err, len(incomes))
	}
	if incomes[0].TranID != "9689322392" || incomes[0].IncomeType != "FUNDING_FEE" || incomes[0].Income != "-0.12" {
		t.Errorf("income parsed wrong: %+v", incomes[0])
	}

	order, err := c.GetFuturesOrderDetail(ctx, "BTCUSDT", "7")
	if err != nil || order.OrderID != "7" || order.ClientOrderID != "cm-1" || order.TimeInForce != "GTC" ||
		order.Status != "FILLED" || order.ExecutedQty != "0.2" || order.SelfTradePreventionMode != "EXPIRE_MAKER" {
		t.Errorf("order detail err=%v got=%+v", err, order)
	}

	if trs, err := c.GetFuturesOrderTrades(ctx, "BTCUSDT", "7"); err != nil || len(trs) != 1 {
		t.Errorf("order trades err=%v len=%d", err, len(trs))
	}

	snaps, err := c.GetFuturesPositionSnapshots(ctx)
	if err != nil || len(snaps) != 1 || snaps[0].PositionSide != "LONG" || snaps[0].PositionAmt != "0.2" {
		t.Errorf("snapshots err=%v got=%+v", err, snaps)
	}
}
