package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

const sampleOpenAlgoOrders = `[
 {"algoId":1001,"algoType":"CONDITIONAL","orderType":"STOP_MARKET","symbol":"BTCUSDT","side":"SELL","positionSide":"LONG",
  "quantity":"0","algoStatus":"NEW","triggerPrice":"65500.00","price":"0","workingType":"MARK_PRICE",
  "closePosition":true,"reduceOnly":false,"createTime":1761800000000,"updateTime":1761800000001},
 {"algoId":1002,"algoType":"CONDITIONAL","orderType":"TAKE_PROFIT","symbol":"ETHUSDT","side":"BUY","positionSide":"SHORT",
  "quantity":"2.40","algoStatus":"NEW","triggerPrice":"3300.00","price":"3299.50","workingType":"CONTRACT_PRICE",
  "closePosition":false,"reduceOnly":true,"createTime":1761800000002,"updateTime":1761800000003},
 {"algoId":1003,"algoType":"CONDITIONAL","orderType":"TRAILING_STOP_MARKET","symbol":"SOLUSDT","side":"SELL","positionSide":"BOTH",
  "quantity":"10","algoStatus":"NEW","triggerPrice":"0","price":"0","workingType":"CONTRACT_PRICE",
  "activatePrice":190.5,"callbackRate":"1.5","closePosition":false,"reduceOnly":true,"createTime":1761800000004,"updateTime":1761800000005}
]`

func fakeAlgoServer(t *testing.T, gotCancelID *string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/fapi/v1/openAlgoOrders":
			_, _ = w.Write([]byte(sampleOpenAlgoOrders))
		case r.Method == http.MethodDelete && r.URL.Path == "/fapi/v1/algoOrder":
			_ = r.ParseForm()
			*gotCancelID = r.Form.Get("algoId")
			_, _ = w.Write([]byte(`{"algoId":1001,"code":"200","msg":"success"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestGetOpenConditionalOrders(t *testing.T) {
	var cancelID string
	server := fakeAlgoServer(t, &cancelID)
	defer server.Close()

	orders, err := newTestClient(server.URL).GetOpenConditionalOrders(context.Background(), "")
	if err != nil {
		t.Fatalf("query should succeed, got %v", err)
	}
	if len(orders) != 3 {
		t.Fatalf("want 3 orders, got %d", len(orders))
	}

	stop := orders[0]
	if stop.OrderID != "1001" || !stop.IsAlgo || stop.Market != "futures" {
		t.Errorf("stop basic fields wrong: %+v", stop)
	}
	if stop.Category != models.OrderCategoryStopLoss {
		t.Errorf("stop category = %q, want stop_loss", stop.Category)
	}
	if stop.SlTriggerPrice != "65500.00" || stop.TpTriggerPrice != "" || stop.TriggerPrice != "65500.00" {
		t.Errorf("stop trigger prices wrong: %+v", stop)
	}
	if stop.Price != "" {
		t.Errorf("market-type stop should have empty price, got %q", stop.Price)
	}
	if !stop.ClosePosition || stop.TriggerBy != "mark" {
		t.Errorf("stop close/triggerBy wrong: close=%v by=%q", stop.ClosePosition, stop.TriggerBy)
	}

	tp := orders[1]
	if tp.Category != models.OrderCategoryTakeProfit || tp.TpTriggerPrice != "3300.00" || tp.SlTriggerPrice != "" {
		t.Errorf("take profit fields wrong: %+v", tp)
	}
	if tp.Price != "3299.50" || tp.TriggerBy != "last" || !tp.ReduceOnly {
		t.Errorf("take profit price/by/reduceOnly wrong: %+v", tp)
	}

	trail := orders[2]
	if trail.Category != models.OrderCategoryTrailingStop {
		t.Errorf("trailing category = %q", trail.Category)
	}
	if trail.ActivatePrice != "190.5" || trail.CallbackRate != "1.5" {
		t.Errorf("trailing params wrong: activate=%q callback=%q", trail.ActivatePrice, trail.CallbackRate)
	}
	if trail.TpTriggerPrice != "" || trail.SlTriggerPrice != "" {
		t.Errorf("trailing should not fill tp/sl prices: %+v", trail)
	}
}

func TestGetOpenConditionalOrdersError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action."}`))
	}))
	defer server.Close()

	orders, err := newTestClient(server.URL).GetOpenConditionalOrders(context.Background(), "")
	if err == nil {
		t.Fatalf("want error, got orders %+v", orders)
	}
}

func TestCancelConditionalOrder(t *testing.T) {
	var cancelID string
	server := fakeAlgoServer(t, &cancelID)
	defer server.Close()
	client := newTestClient(server.URL)

	if err := client.CancelConditionalOrder(context.Background(), "BTCUSDT", "1001"); err != nil {
		t.Fatalf("cancel should succeed, got %v", err)
	}
	if cancelID != "1001" {
		t.Errorf("server got algoId %q, want 1001", cancelID)
	}

	if err := client.CancelConditionalOrder(context.Background(), "BTCUSDT", "abc"); err == nil {
		t.Errorf("non-numeric id should fail")
	}
}

func TestClassifyBinanceOrder(t *testing.T) {
	cases := []struct {
		name          string
		orderType     string
		side          string
		positionSide  string
		reduceOnly    bool
		closePosition bool
		want          models.OrderCategory
	}{
		{"普通限价", "LIMIT", "BUY", "LONG", false, false, models.OrderCategoryNormal},
		{"多仓止损", "STOP_MARKET", "SELL", "LONG", false, true, models.OrderCategoryStopLoss},
		{"空仓止盈", "TAKE_PROFIT_MARKET", "BUY", "SHORT", true, false, models.OrderCategoryTakeProfit},
		{"双向持仓开多突破单", "STOP_MARKET", "BUY", "LONG", false, false, models.OrderCategoryTrigger},
		{"单向持仓无法判断开平按类型", "STOP_MARKET", "BUY", "BOTH", false, false, models.OrderCategoryStopLoss},
		{"追踪止损", "TRAILING_STOP_MARKET", "SELL", "LONG", false, false, models.OrderCategoryTrailingStop},
		{"现货止损限价", "STOP_LOSS_LIMIT", "SELL", "", false, false, models.OrderCategoryStopLoss},
		{"现货止盈限价", "TAKE_PROFIT_LIMIT", "SELL", "", false, false, models.OrderCategoryTakeProfit},
		{"现货只做挂单", "LIMIT_MAKER", "BUY", "", false, false, models.OrderCategoryNormal},
	}
	for _, c := range cases {
		got := classifyBinanceOrder(c.orderType, c.side, c.positionSide, c.reduceOnly, c.closePosition)
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMarkOpenOrderCategory(t *testing.T) {
	stopOrder := binanceOrderDetailResp{OrderID: 1, Symbol: "BNBUSDT", Side: "SELL", Type: "STOP_LOSS_LIMIT", Price: "580", StopPrice: "585.00000000"}
	info := models.OrderInfoData{}
	markOpenOrderCategory(&info, stopOrder, "spot")
	if info.Market != "spot" || info.Category != models.OrderCategoryStopLoss || info.IsAlgo {
		t.Errorf("spot stop wrong: %+v", info)
	}
	if info.SlTriggerPrice != "585.00000000" || info.TriggerPrice != "585.00000000" {
		t.Errorf("spot stop trigger wrong: %+v", info)
	}

	limitOrder := binanceOrderDetailResp{OrderID: 2, Symbol: "BNBUSDT", Side: "BUY", Type: "LIMIT", Price: "560", StopPrice: "0.00000000"}
	info2 := models.OrderInfoData{}
	markOpenOrderCategory(&info2, limitOrder, "futures")
	if info2.Category != models.OrderCategoryNormal || info2.TriggerPrice != "" || info2.Market != "futures" {
		t.Errorf("limit order wrong: %+v", info2)
	}
}

func TestCancelConditionalOrderFallback(t *testing.T) {

	run := func(listed bool, clientCancelFails bool) (error, []string) {
		var calls []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			switch {
			case r.Method == http.MethodDelete && r.URL.Path == "/fapi/v1/algoOrder":
				if id := r.Form.Get("algoId"); id != "" {
					calls = append(calls, "cancel-algoId="+id)
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"code":-2011,"msg":"Unknown order sent."}`))
					return
				}
				cid := r.Form.Get("clientAlgoId")
				calls = append(calls, "cancel-clientAlgoId="+cid)
				if clientCancelFails {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"code":-2011,"msg":"Unknown order sent."}`))
					return
				}
				_, _ = w.Write([]byte(`{"algoId":3001,"clientAlgoId":"abc","code":"200","msg":"success"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/fapi/v1/openAlgoOrders":
				calls = append(calls, "list-symbol="+r.Form.Get("symbol"))
				if listed {
					_, _ = w.Write([]byte(`[{"algoId":3001,"clientAlgoId":"abc","orderType":"TAKE_PROFIT_MARKET","symbol":"ARKUSDT","side":"SELL","positionSide":"LONG","algoStatus":"NEW","triggerPrice":"0.2466"}]`))
				} else {
					_, _ = w.Write([]byte(`[]`))
				}
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
		}))
		defer server.Close()
		err := newTestClient(server.URL).CancelConditionalOrder(context.Background(), "ARKUSDT", "3001")
		return err, calls
	}

	err, calls := run(true, false)
	if err != nil {
		t.Errorf("listed + client retry ok: want nil, got %v", err)
	}
	want := "cancel-algoId=3001|list-symbol=ARKUSDT|cancel-clientAlgoId=abc"
	if got := strings.Join(calls, "|"); got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}

	err, calls = run(false, false)
	if err != nil {
		t.Errorf("not listed: want nil, got %v", err)
	}
	if got := strings.Join(calls, "|"); got != "cancel-algoId=3001|list-symbol=ARKUSDT" {
		t.Errorf("calls = %s", got)
	}

	err, _ = run(true, true)
	if err == nil || !strings.Contains(err.Error(), "clientAlgoId") {
		t.Errorf("both fail: want error mentioning clientAlgoId, got %v", err)
	}
}
