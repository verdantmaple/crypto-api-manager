package binance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

func newGateTestClient(t *testing.T, apiKey string, handler http.HandlerFunc) (*Client, *int32) {
	t.Helper()
	var count int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count, 1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(models.ExchangeConfig{APIKey: apiKey, SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	c.futuresURL, c.spotURL = srv.URL, srv.URL
	return c, &count
}

func TestBanStopsAllRequests(t *testing.T) {
	until := time.Now().Add(10 * time.Minute)
	ban := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		fmt.Fprintf(w, `{"code":-1003,"msg":"Way too many requests; IP(198.51.100.4) banned until %d. Please use the websocket"}`, until.UnixMilli())
	}
	a, count := newGateTestClient(t, "keyA", ban)
	_, err := a.GetPositions(context.Background())
	var limitErr *RateLimitError
	if !errors.As(err, &limitErr) || !limitErr.Banned {
		t.Fatalf("want banned RateLimitError, got %v", err)
	}
	if diff := limitErr.Until.Sub(until); diff < -2*time.Second || diff > 5*time.Second {
		t.Fatalf("until off by %v", diff)
	}
	if !strings.Contains(err.Error(), "北京时间") || !strings.Contains(err.Error(), "+08:00") {
		t.Fatalf("message should show Beijing time: %v", err)
	}

	b := *a
	b.apiKey = "keyB"
	if _, err := b.GetFuturesBalance(context.Background()); !errors.As(err, &limitErr) {
		t.Fatalf("second account should be blocked, got %v", err)
	}
	if got := atomic.LoadInt32(count); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	if _, _, limited := b.RateLimitedUntil(); !limited {
		t.Fatal("RateLimitedUntil should report limited")
	}

	p := *a
	p.egress = "http://other-proxy"
	_, _ = p.GetPositions(context.Background())
	if got := atomic.LoadInt32(count); got != 2 {
		t.Fatalf("other egress should send a request, requests = %d", got)
	}
}

func TestBanUsesServerDate(t *testing.T) {
	serverNow := time.Now().Add(-1 * time.Hour)
	c, _ := newGateTestClient(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Date", serverNow.UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusTeapot)
		fmt.Fprintf(w, `{"code":-1003,"msg":"IP banned until %d."}`, serverNow.Add(5*time.Minute).UnixMilli())
	})
	_, err := c.GetPositions(context.Background())
	var limitErr *RateLimitError
	if !errors.As(err, &limitErr) {
		t.Fatal(err)
	}
	if left := time.Until(limitErr.Until); left < 4*time.Minute || left > 6*time.Minute {
		t.Fatalf("remaining = %v, want about 5m", left)
	}
}

func TestRateLimit429RetryAfterAndExpiry(t *testing.T) {
	c, count := newGateTestClient(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"code":-1003,"msg":"Too much request weight used"}`)
	})
	_, _ = c.GetPositions(context.Background())
	_, _ = c.GetPositions(context.Background())
	if got := atomic.LoadInt32(count); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	time.Sleep(1*time.Second + rateLimitPadding + 100*time.Millisecond)
	_, _ = c.GetPositions(context.Background())
	if got := atomic.LoadInt32(count); got != 2 {
		t.Fatalf("after expiry requests = %d, want 2", got)
	}
}

func TestOrderCountLimitDoesNotBlock(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{429, `{"code":-1015,"msg":"Too many new orders"}`},
		{400, `{"code":-2019,"msg":"Margin is insufficient."}`},
	} {
		c, count := newGateTestClient(t, "k", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		})
		_, _ = c.GetPositions(context.Background())
		_, _ = c.GetPositions(context.Background())
		if got := atomic.LoadInt32(count); got != 2 {
			t.Fatalf("%s: requests = %d, want 2", tc.body, got)
		}
	}
}

func TestSapi429OnlyBlocksThatKey(t *testing.T) {
	a, count := newGateTestClient(t, "keyA", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/sapi/") {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"code":-1003,"msg":"Too much request weight used; UID"}`)
			return
		}
		fmt.Fprint(w, `[]`)
	})
	get := func(c *Client, path string) error {
		_, err := c.doSignedRequest(context.Background(), http.MethodGet, c.spotURL, path, nil)
		return err
	}
	_ = get(a, "/sapi/v1/x")
	_ = get(a, "/sapi/v1/x")
	if got := atomic.LoadInt32(count); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	if err := get(a, "/fapi/v2/positionRisk"); err != nil {
		t.Fatalf("other endpoints must work: %v", err)
	}
	b := *a
	b.apiKey = "keyB"
	_ = get(&b, "/sapi/v1/x")
	if got := atomic.LoadInt32(count); got != 3 {
		t.Fatalf("requests = %d, want 3", got)
	}
}

func TestGetOpenOrdersFailure(t *testing.T) {
	c, _ := newGateTestClient(t, "k", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	if _, err := c.GetOpenOrders(context.Background(), ""); err == nil {
		t.Fatal("5xx should return error")
	}
	c2, _ := newGateTestClient(t, "k", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/fapi/") {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action."}`)
			return
		}
		fmt.Fprint(w, `[{"orderId":1,"symbol":"BTCUSDT","side":"BUY","type":"LIMIT","status":"NEW"}]`)
	})
	orders, err := c2.GetOpenOrders(context.Background(), "")
	if err != nil || len(orders) != 1 || orders[0].Market != "spot" {
		t.Fatalf("spot orders should remain: %v %v", orders, err)
	}
}

func TestAccountUpdateKeepsZero(t *testing.T) {
	var got models.AccountPush
	ws := &WSClient{}
	ws.OnAccountPush(func(p models.AccountPush) { got = p })
	ws.handleMessage([]byte(`{"e":"ACCOUNT_UPDATE","E":1564745798939,"T":1564745798938,"a":{"m":"ORDER",
		"B":[{"a":"USDT","wb":"0","cw":"0","bc":"0"}],
		"P":[{"s":"BTCUSDT","pa":"0","ep":"0","up":"0","mt":"CROSS","ps":"BOTH"}]}}`))
	if got.Reason != "ORDER" || len(got.Balances) != 1 || len(got.Positions) != 1 {
		t.Fatalf("push = %+v", got)
	}
	if got.Positions[0].Amount != "0" || got.Positions[0].MarginType != "cross" || got.Positions[0].PositionSide != "BOTH" {
		t.Fatalf("position = %+v", got.Positions[0])
	}
}

func TestPushParsingWithFullFields(t *testing.T) {
	var orders []models.OrderInfoData
	ws := &WSClient{}
	ws.OnOrderUpdate(func(o models.OrderInfoData) { orders = append(orders, o) })

	ws.handleMessage([]byte(`{"e":"ORDER_TRADE_UPDATE","E":1568879465651,"T":1568879465650,"o":{
		"s":"BTCUSDT","c":"TEST","S":"SELL","o":"LIMIT","f":"GTC","q":"0.001","p":"9910","ap":"9900","sp":"7103.04",
		"x":"TRADE","X":"PARTIALLY_FILLED","i":8886774,"l":"0.1","z":"0.2","L":"9900","N":"USDT","n":"0.01",
		"T":1568879465650,"t":77,"b":"0","a":"9.91","m":false,"R":false,"wt":"CONTRACT_PRICE","ot":"LIMIT","ps":"LONG",
		"cp":false,"AP":"7476.89","cr":"5.0","pP":false,"si":0,"ss":0,"rp":"0","V":"EXPIRE_TAKER","pm":"OPPONENT","gtd":0}}`))
	ws.handleMessage([]byte(`{"e":"ALGO_UPDATE","E":1750515742297,"T":1750515742303,"o":{
		"caid":"abc","aid":2148719,"at":"CONDITIONAL","o":"TAKE_PROFIT","s":"BNBUSDT","S":"SELL","ps":"BOTH","f":"GTC",
		"q":"0.01","X":"CANCELED","ai":"","ap":"0.00000","aq":"0.00000","act":"0","tp":"750","p":"750","V":"EXPIRE_MAKER",
		"wt":"CONTRACT_PRICE","pm":"NONE","cp":false,"pP":false,"R":false,"tt":0,"gtd":0,"rm":"x"}}`))

	if len(orders) != 2 {
		t.Fatalf("want 2 pushes, got %+v", orders)
	}
	o := orders[0]
	if o.Symbol != "BTCUSDT" || o.Side != models.OrderSideSell || o.Status != models.OrderStatusPartiallyFilled ||
		o.CreatedTime != 1568879465650 || o.AvgPrice != "9900" || o.OrderID != "8886774" {
		t.Fatalf("order push = %+v", o)
	}
	if a := orders[1]; a.Symbol != "BNBUSDT" || !a.IsAlgo || a.OrderID != "2148719" || a.Status != models.OrderStatusCanceled {
		t.Fatalf("algo push = %+v", a)
	}
}
