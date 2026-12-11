package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

type fakeLimitServer struct {
	server        *httptest.Server
	mu            sync.Mutex
	paths         []string
	queries       map[string]string
	exchangeInfos atomic.Int32
	sapiReject    bool
}

func newFakeLimitServer(t *testing.T) *fakeLimitServer {
	t.Helper()
	f := &fakeLimitServer{queries: make(map[string]string)}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path)
		f.queries[r.URL.Path] = r.URL.RawQuery
		sapiReject := f.sapiReject
		f.mu.Unlock()
		switch r.URL.Path {
		case "/fapi/v1/ping":
			w.Header().Set("X-MBX-USED-WEIGHT-1M", "120")
			_, _ = w.Write([]byte(`{}`))
		case "/api/v3/ping":
			w.Header().Set("X-MBX-USED-WEIGHT", "33")
			w.Header().Set("X-MBX-USED-WEIGHT-1M", "34")
			_, _ = w.Write([]byte(`{}`))
		case "/fapi/v1/rateLimit/order":
			w.Header().Set("X-MBX-USED-WEIGHT-1M", "121")
			_, _ = w.Write([]byte(`[{"rateLimitType":"ORDERS","interval":"SECOND","intervalNum":10,"limit":300},{"rateLimitType":"ORDERS","interval":"MINUTE","intervalNum":1,"limit":1200}]`))
		case "/sapi/v1/account/apiRestrictions":
			if sapiReject {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action."}`))
				return
			}
			w.Header().Set("X-SAPI-USED-IP-WEIGHT-1M", "7")
			w.Header().Set("X-SAPI-USED-UID-WEIGHT-1M", "3001")
			_, _ = w.Write([]byte(`{"ipRestrict":true}`))
		case "/fapi/v1/exchangeInfo":
			f.exchangeInfos.Add(1)
			_, _ = w.Write([]byte(`{"rateLimits":[{"rateLimitType":"REQUEST_WEIGHT","interval":"MINUTE","intervalNum":1,"limit":2400},{"rateLimitType":"ORDERS","interval":"MINUTE","intervalNum":1,"limit":1200}],"symbols":[]}`))
		case "/api/v3/exchangeInfo":
			f.exchangeInfos.Add(1)
			_, _ = w.Write([]byte(`{"rateLimits":[{"rateLimitType":"REQUEST_WEIGHT","interval":"MINUTE","intervalNum":1,"limit":6000},{"rateLimitType":"RAW_REQUESTS","interval":"MINUTE","intervalNum":5,"limit":61000}]}`))
		case "/api/v3/rateLimit/order":
			_, _ = w.Write([]byte(`[{"rateLimitType":"ORDERS","interval":"SECOND","intervalNum":10,"limit":100,"count":2},{"rateLimitType":"ORDERS","interval":"DAY","intervalNum":1,"limit":200000,"count":12}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func newLimitClient(t *testing.T, f *fakeLimitServer) *Client {
	t.Helper()
	c, err := NewClient(models.ExchangeConfig{APIKey: "test-key", SecretKey: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	c.futuresURL = f.server.URL
	c.spotURL = f.server.URL
	exchangeInfoRulesMu.Lock()
	delete(exchangeInfoRulesCache, f.server.URL+"/fapi/v1/exchangeInfo")
	delete(exchangeInfoRulesCache, f.server.URL+"/api/v3/exchangeInfo")
	exchangeInfoRulesMu.Unlock()
	return c
}

func queryLimit(t *testing.T, c *Client, includeSpot bool) *models.BinanceRateLimitStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := c.QueryRateLimitStatus(ctx, includeSpot)
	if err != nil || st == nil {
		t.Fatalf("st=%v err=%v", st, err)
	}
	return st
}

func TestQueryRateLimitStatusSummary(t *testing.T) {
	f := newFakeLimitServer(t)
	c := newLimitClient(t, f)
	st := queryLimit(t, c, false)

	if st.GateBlocked {
		t.Fatal("没有限频时不应显示闸门封锁")
	}
	if !st.FuturesIPWeight.Known || st.FuturesIPWeight.Used != 120 || !st.FuturesIPWeight.LimitKnown || st.FuturesIPWeight.Limit != 2400 || st.FuturesIPWeight.Window != "1 分钟" {
		t.Fatalf("futures ip weight = %+v", st.FuturesIPWeight)
	}

	if st.SpotIPWeight.Used != 34 || !strings.EqualFold(st.SpotIPWeight.Header, "X-Mbx-Used-Weight-1m") || st.SpotIPWeight.Limit != 6000 {
		t.Fatalf("spot ip weight = %+v", st.SpotIPWeight)
	}
	if !st.SapiIPWeight.Known || st.SapiIPWeight.Used != 7 || st.SapiIPWeight.LimitKnown {
		t.Fatalf("sapi ip weight = %+v", st.SapiIPWeight)
	}
	if !st.SapiUIDWeight.Known || st.SapiUIDWeight.Used != 3001 {
		t.Fatalf("sapi uid weight = %+v", st.SapiUIDWeight)
	}
	if len(st.FuturesOrderLimits) != 2 || st.FuturesOrderLimits[0].Limit != 300 || st.FuturesOrderLimits[0].HasCount {
		t.Fatalf("futures order limits = %+v", st.FuturesOrderLimits)
	}
	if len(st.SpotOrderCounts) != 0 {
		t.Fatalf("没勾选时不应查现货下单计数: %+v", st.SpotOrderCounts)
	}
	var spotOrder models.RateLimitProbe
	for _, p := range st.Probes {
		if p.Key == "spot_order_count" {
			spotOrder = p
		}
	}
	if !spotOrder.Skipped || !strings.Contains(spotOrder.Error, "未勾选") {
		t.Fatalf("spot_order_count probe = %+v", spotOrder)
	}

	f.mu.Lock()
	for _, p := range f.paths {
		if p == "/api/v3/rateLimit/order" {
			t.Fatal("没勾选时不能发现货下单计数请求")
		}
	}
	if q := f.queries["/fapi/v1/rateLimit/order"]; !strings.Contains(q, "signature=") {
		t.Fatalf("rateLimit/order 应签名: %q", q)
	}
	if q := f.queries["/fapi/v1/ping"]; strings.Contains(q, "signature=") {
		t.Fatalf("ping 不应签名: %q", q)
	}
	if q, _ := url.ParseQuery(f.queries["/api/v3/exchangeInfo"]); q.Get("symbol") != "BTCUSDT" {
		t.Fatalf("现货 exchangeInfo 应带 symbol=BTCUSDT: %v", q)
	}
	f.mu.Unlock()

	host := strings.TrimPrefix(f.server.URL, "http://")
	found := false
	for _, w := range runtimelog.UsedWeightsByEgress() {
		if w.Egress == runtimelog.EgressDirect && w.Host == host {
			found = true
		}
	}
	if !found {
		t.Fatalf("运行日志没有按出口记下权重: %+v", runtimelog.UsedWeightsByEgress())
	}
}

func TestQueryRateLimitStatusExchangeInfoCached(t *testing.T) {
	f := newFakeLimitServer(t)
	c := newLimitClient(t, f)
	_ = queryLimit(t, c, false)
	if n := f.exchangeInfos.Load(); n != 2 {
		t.Fatalf("第一次应查合约、现货 exchangeInfo 各一次，实际 %d", n)
	}
	st := queryLimit(t, c, false)
	if n := f.exchangeInfos.Load(); n != 2 {
		t.Fatalf("第二次不应再查 exchangeInfo，实际累计 %d", n)
	}
	for _, p := range st.Probes {
		if (p.Key == "futures_exchange_info" || p.Key == "spot_exchange_info") && !p.Cached {
			t.Fatalf("%s 应标记为缓存: %+v", p.Key, p)
		}
	}
	if st.FuturesIPWeight.Limit != 2400 || st.SpotIPWeight.Limit != 6000 {
		t.Fatalf("缓存的上限没用上: %+v %+v", st.FuturesIPWeight, st.SpotIPWeight)
	}
}

func TestQueryRateLimitStatusSpotOrders(t *testing.T) {
	f := newFakeLimitServer(t)
	c := newLimitClient(t, f)
	st := queryLimit(t, c, true)
	if len(st.SpotOrderCounts) != 2 || !st.SpotOrderCounts[0].HasCount || st.SpotOrderCounts[0].Count != 2 || st.SpotOrderCounts[1].Count != 12 {
		t.Fatalf("spot order counts = %+v", st.SpotOrderCounts)
	}
}

func TestQueryRateLimitStatusOneFails(t *testing.T) {
	f := newFakeLimitServer(t)
	f.sapiReject = true
	c := newLimitClient(t, f)
	st := queryLimit(t, c, false)
	if !st.FuturesIPWeight.Known || st.SapiUIDWeight.Known {
		t.Fatalf("futures=%+v sapiUID=%+v", st.FuturesIPWeight, st.SapiUIDWeight)
	}
	for _, p := range st.Probes {
		if p.Key != "sapi" {
			continue
		}
		if p.OK || !strings.Contains(p.Error, "-2015") || strings.Contains(p.Error, "signature") {
			t.Fatalf("sapi probe = %+v", p)
		}
	}
}

func TestQueryRateLimitStatusGateBlocked(t *testing.T) {
	f := newFakeLimitServer(t)
	c := newLimitClient(t, f)
	host := strings.TrimPrefix(f.server.URL, "http://")
	scope := rateLimitHostScope(c.egress, host)
	sharedRateLimitGate.block(scope, RateLimitError{Host: host, Until: time.Now().Add(time.Minute), Original: "[-1003] test"})
	t.Cleanup(func() {
		sharedRateLimitGate.mu.Lock()
		delete(sharedRateLimitGate.blocked, scope)
		sharedRateLimitGate.mu.Unlock()
	})

	st := queryLimit(t, c, true)
	if !st.GateBlocked || st.GateUntil == 0 || !strings.Contains(st.GateReason, "恢复") {
		t.Fatalf("gate = %v %q %d", st.GateBlocked, st.GateReason, st.GateUntil)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.paths) != 0 {
		t.Fatalf("限频期间不能发请求，实际发了 %v", f.paths)
	}
}

func TestExtractRateLimitHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-MBX-USED-WEIGHT-1M", "10")
	h.Set("X-MBX-ORDER-COUNT-10S", "3")
	h.Set("X-SAPI-USED-UID-WEIGHT-1M", "6000")
	h.Set("X-Other", "1")
	h.Set("X-MBX-USED-WEIGHT-1D", "abc")
	got := extractRateLimitHeaders(h)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
}
