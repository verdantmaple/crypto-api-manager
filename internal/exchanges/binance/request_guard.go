package binance

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/crypto-manager/internal/runtimelog"
)

const (
	maxConcurrentGET = 6
)

var weightSoftLimit = map[string]int{
	"fapi.binance.com": 1800,
	"api.binance.com":  4800,
}

type WeightBudgetError struct {
	Host   string
	Path   string
	Used   int
	Weight int
	Limit  int
}

func (e *WeightBudgetError) Error() string {
	return fmt.Sprintf("本分钟 %s 已用权重 %d,再发 %s(权重 %d)会超过软上限 %d,为避免被币安限频,这次没有发出,稍后自动补查",
		e.Host, e.Used, e.Path, e.Weight, e.Limit)
}

func heavyRequestWeight(method, path string, params url.Values) int {
	if method != http.MethodGet {
		return 0
	}
	hasSymbol := params != nil && params.Get("symbol") != ""
	if hasSymbol {
		return 0
	}
	switch path {
	case "/fapi/v1/openOrders", "/fapi/v1/openAlgoOrders":
		return 40
	case "/api/v3/openOrders":
		return 80
	}
	return 0
}

func waitWeightBudget(ctx context.Context, egress, host, path string, weight int) error {
	limit, ok := weightSoftLimit[host]
	if !ok || weight <= 0 {
		return nil
	}
	used := runtimelog.EgressUsedWeightNow(runtimelog.EgressLabel(egress), host)
	if used+weight <= limit {
		return nil
	}

	now := time.Now()
	wait := now.Truncate(time.Minute).Add(time.Minute + 2*time.Second).Sub(now)
	if deadline, has := ctx.Deadline(); has && time.Until(deadline) < wait+3*time.Second {
		return &WeightBudgetError{Host: host, Path: path, Used: used, Weight: weight, Limit: limit}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var getSlots = struct {
	mu sync.Mutex
	m  map[string]chan struct{}
}{m: make(map[string]chan struct{})}

func acquireGETSlot(ctx context.Context, egress, host string) (func(), error) {
	key := egress + "|" + host
	getSlots.mu.Lock()
	ch, ok := getSlots.m[key]
	if !ok {
		ch = make(chan struct{}, maxConcurrentGET)
		getSlots.m[key] = ch
	}
	getSlots.mu.Unlock()

	select {
	case ch <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-ch }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func hostOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return baseURL
	}
	return u.Host
}
