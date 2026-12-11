package okx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func newTestOKXClient(serverURL string) *Client {
	return &Client{
		apiKey:     "test-key",
		secretKey:  "test-secret",
		passphrase: "test-pass",
		baseURL:    serverURL,
		httpClient: http.DefaultClient,
	}
}

var okxAlgoSamples = map[string]string{

	"conditional,oco": `{"code":"0","msg":"","data":[
	  {"algoId":"a1","instType":"SWAP","instId":"BTC-USDT-SWAP","ordType":"conditional","side":"sell","posSide":"long","sz":"1","closeFraction":"",
	   "state":"live","lever":"5","reduceOnly":"true","tpTriggerPx":"72000","tpTriggerPxType":"mark","tpOrdPx":"-1","slTriggerPx":"","slTriggerPxType":"","slOrdPx":"",
	   "cTime":"1761800000000","uTime":"1761800000001"},
	  {"algoId":"a2","instType":"SWAP","instId":"ETH-USDT-SWAP","ordType":"conditional","side":"sell","posSide":"long","sz":"","closeFraction":"1",
	   "state":"live","lever":"3","reduceOnly":"false","tpTriggerPx":"","slTriggerPx":"3380","slTriggerPxType":"last","slOrdPx":"3370",
	   "cTime":"1761800000002","uTime":"1761800000003"},
	  {"algoId":"a3","instType":"SPOT","instId":"BTC-USDT","ordType":"oco","side":"sell","posSide":"net","sz":"0.01",
	   "state":"live","tpTriggerPx":"71500","tpTriggerPxType":"last","tpOrdPx":"-1","slTriggerPx":"66000","slTriggerPxType":"last","slOrdPx":"-1",
	   "cTime":"1761800000004","uTime":"1761800000005"}
	]}`,
	"trigger": `{"code":"0","msg":"","data":[
	  {"algoId":"t1","instType":"SWAP","instId":"SOL-USDT-SWAP","ordType":"trigger","side":"buy","posSide":"long","sz":"10",
	   "state":"live","triggerPx":"190","triggerPxType":"last","ordPx":"-1","cTime":"1761800000006","uTime":"1761800000007"}
	]}`,
	"move_order_stop": `{"code":"0","msg":"","data":[
	  {"algoId":"m1","instType":"SWAP","instId":"SOL-USDT-SWAP","ordType":"move_order_stop","side":"sell","posSide":"long","sz":"10",
	   "state":"live","callbackRatio":"0.07","callbackSpread":"","activePx":"200","moveTriggerPx":"","cTime":"1761800000008","uTime":"1761800000009"}
	]}`,
}

func TestOKXGetOpenConditionalOrders(t *testing.T) {
	var mu sync.Mutex
	var gotTypes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v5/trade/orders-algo-pending" {
			t.Errorf("unexpected path %s", r.URL.Path)
			return
		}
		ordType := r.URL.Query().Get("ordType")
		mu.Lock()
		gotTypes = append(gotTypes, ordType)
		mu.Unlock()
		_, _ = w.Write([]byte(okxAlgoSamples[ordType]))
	}))
	defer server.Close()

	orders, err := newTestOKXClient(server.URL).GetOpenConditionalOrders(context.Background(), "")
	if err != nil {
		t.Fatalf("query should succeed, got %v", err)
	}
	if strings.Join(gotTypes, "|") != "conditional,oco|trigger|move_order_stop" {
		t.Errorf("requested ordTypes = %v", gotTypes)
	}
	if len(orders) != 5 {
		t.Fatalf("want 5 orders, got %d", len(orders))
	}
	byID := map[string]models.OrderInfoData{}
	for _, o := range orders {
		if !o.IsAlgo {
			t.Errorf("order %s should be IsAlgo", o.OrderID)
		}
		byID[o.OrderID] = o
	}

	if o := byID["a1"]; o.Category != models.OrderCategoryTakeProfit || o.TriggerPrice != "72000" || o.TriggerBy != "mark" || o.Price != "" || o.Market != "futures" || !o.ReduceOnly {
		t.Errorf("a1 (take profit) wrong: %+v", o)
	}
	if o := byID["a2"]; o.Category != models.OrderCategoryStopLoss || o.SlTriggerPrice != "3380" || o.Price != "3370" || !o.ClosePosition || o.TriggerBy != "last" {
		t.Errorf("a2 (stop loss, close all) wrong: %+v", o)
	}
	if o := byID["a3"]; o.Category != models.OrderCategoryTpSl || o.TpTriggerPrice != "71500" || o.SlTriggerPrice != "66000" || o.TriggerPrice != "" || o.Market != "spot" {
		t.Errorf("a3 (oco) wrong: %+v", o)
	}
	if o := byID["t1"]; o.Category != models.OrderCategoryTrigger || o.TriggerPrice != "190" || o.Price != "" {
		t.Errorf("t1 (trigger) wrong: %+v", o)
	}
	if o := byID["m1"]; o.Category != models.OrderCategoryTrailingStop || o.CallbackRate != "7" || o.ActivatePrice != "200" {
		t.Errorf("m1 (trailing) wrong: %+v", o)
	}
}

func TestOKXGetOpenConditionalOrdersPartialFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ordType") == "trigger" {
			_, _ = w.Write([]byte(`{"code":"50011","msg":"Rate limit reached","data":[]}`))
			return
		}
		_, _ = w.Write([]byte(okxAlgoSamples[r.URL.Query().Get("ordType")]))
	}))
	defer server.Close()

	orders, err := newTestOKXClient(server.URL).GetOpenConditionalOrders(context.Background(), "")
	if err == nil {
		t.Fatalf("want error, got %d orders", len(orders))
	}
}

func TestOKXCancelConditionalOrder(t *testing.T) {
	var gotBody string
	failNext := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v5/trade/cancel-algos" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			return
		}
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if failNext {
			_, _ = w.Write([]byte(`{"code":"1","msg":"","data":[{"algoId":"a1","sCode":"51400","sMsg":"Cancellation failed as the order has been filled"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":"0","msg":"","data":[{"algoId":"a1","sCode":"0","sMsg":""}]}`))
	}))
	defer server.Close()
	client := newTestOKXClient(server.URL)

	if err := client.CancelConditionalOrder(context.Background(), "BTC-USDT-SWAP", "a1"); err != nil {
		t.Fatalf("cancel should succeed, got %v", err)
	}
	if gotBody != `[{"algoId":"a1","instId":"BTC-USDT-SWAP"}]` {
		t.Errorf("body = %s", gotBody)
	}

	failNext = true
	err := client.CancelConditionalOrder(context.Background(), "BTC-USDT-SWAP", "a1")
	if err == nil || !strings.Contains(err.Error(), "51400") {
		t.Errorf("want error with sCode 51400, got %v", err)
	}

	if err := client.CancelConditionalOrder(context.Background(), "", "a1"); err == nil {
		t.Errorf("empty symbol should fail")
	}
}

func TestOKXRatioToPercent(t *testing.T) {
	cases := map[string]string{"0.07": "7", "0.015": "1.5", "": "", "abc": "", "0.333": "33.3"}
	for in, want := range cases {
		if got := okxRatioToPercent(in); got != want {
			t.Errorf("okxRatioToPercent(%q) = %q, want %q", in, got, want)
		}
	}
}
