package binance

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/crypto-manager/internal/runtimelog"
)

func TestHeavyRequestWeight(t *testing.T) {
	withSymbol := url.Values{"symbol": {"BTCUSDT"}}
	cases := []struct {
		method, path string
		params       url.Values
		want         int
	}{
		{"GET", "/fapi/v1/openOrders", nil, 40},
		{"GET", "/fapi/v1/openAlgoOrders", url.Values{}, 40},
		{"GET", "/api/v3/openOrders", nil, 80},
		{"GET", "/fapi/v1/openOrders", withSymbol, 0},
		{"GET", "/fapi/v2/positionRisk", nil, 0},
		{"POST", "/fapi/v1/openOrders", nil, 0},
	}
	for _, c := range cases {
		if got := heavyRequestWeight(c.method, c.path, c.params); got != c.want {
			t.Fatalf("%s %s %v = %d, want %d", c.method, c.path, c.params, got, c.want)
		}
	}
}

func TestAcquireGETSlotLimit(t *testing.T) {
	egress, host := "http://slot-test:1", "fapi.binance.com"
	releases := make([]func(), 0, maxConcurrentGET)
	for i := 0; i < maxConcurrentGET; i++ {
		r, err := acquireGETSlot(context.Background(), egress, host)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, r)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := acquireGETSlot(ctx, egress, host); err == nil {
		t.Fatal("名额满时应排队直到超时")
	}

	other, err := acquireGETSlot(context.Background(), egress, "api.binance.com")
	if err != nil {
		t.Fatal(err)
	}
	other()

	releases[0]()
	releases[0]()
	r, err := acquireGETSlot(context.Background(), egress, host)
	if err != nil {
		t.Fatal(err)
	}
	r()
	for _, rel := range releases[1:] {
		rel()
	}
}

func TestWaitWeightBudget(t *testing.T) {
	egress := "http://budget-test:1"
	label := runtimelog.EgressLabel(egress)
	host := "fapi.binance.com"

	runtimelog.SetEgressUsedWeight(label, host, 100)
	if err := waitWeightBudget(context.Background(), egress, host, "/fapi/v1/openOrders", 40); err != nil {
		t.Fatalf("低用量应放行: %v", err)
	}

	runtimelog.SetEgressUsedWeight(label, host, 1790)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := waitWeightBudget(ctx, egress, host, "/fapi/v1/openOrders", 40)
	var be *WeightBudgetError
	if !errors.As(err, &be) || be.Used != 1790 || be.Limit != 1800 {
		t.Fatalf("高用量且来不及等应返回 WeightBudgetError: %v", err)
	}

	if err := waitWeightBudget(ctx, egress, "testnet.binancefuture.com", "/fapi/v1/openOrders", 40); err != nil {
		t.Fatalf("未配置上限的域名应放行: %v", err)
	}
}
