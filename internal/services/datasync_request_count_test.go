package services

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

type countingClient struct {
	exchanges.WSExchangeClient
	weight    *int64
	limited   *atomic.Bool
	connected atomic.Bool
	push      func(models.AccountPush)
	order     func(models.OrderInfoData)
	count     atomic.Uint64
	deadline  atomic.Int64
	fail      atomic.Bool
}

func (c *countingClient) add(n int64) { atomic.AddInt64(c.weight, n) }
func (c *countingClient) GetPositions(context.Context) ([]models.Position, error) {
	c.add(5)
	return nil, nil
}
func (c *countingClient) GetFuturesBalance(context.Context) ([]models.FuturesAsset, error) {
	c.add(5)
	return nil, nil
}
func (c *countingClient) GetBalance(context.Context) ([]models.SpotAsset, error) { return nil, nil }
func (c *countingClient) GetFundingBalance(context.Context) ([]models.FundingAsset, error) {
	return nil, nil
}
func (c *countingClient) GetOpenOrders(context.Context, string) ([]models.OrderInfoData, error) {
	c.add(40)
	return nil, nil
}
func (c *countingClient) GetFuturesOpenOrders(_ context.Context, symbol string) ([]models.OrderInfoData, error) {
	if symbol == "" {
		c.add(40)
	} else {
		c.add(1)
	}
	return nil, nil
}
func (c *countingClient) GetOpenConditionalOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	return c.GetFuturesOpenOrders(ctx, symbol)
}
func (c *countingClient) CancelConditionalOrder(context.Context, string, string) error { return nil }
func (c *countingClient) RateLimitedUntil() (time.Time, string, bool) {
	if c.limited.Load() {
		return time.Now().Add(10 * time.Minute), "测试限频", true
	}
	return time.Time{}, "", false
}
func (c *countingClient) OnAccountPush(f func(models.AccountPush))           { c.push = f }
func (c *countingClient) OnPositionUpdate(func([]models.Position))           {}
func (c *countingClient) OnBalanceUpdate(func([]models.SpotAsset))           {}
func (c *countingClient) OnFuturesBalanceUpdate(func([]models.FuturesAsset)) {}
func (c *countingClient) OnOrderUpdate(f func(models.OrderInfoData))         { c.order = f }
func (c *countingClient) SubscribeAccount(context.Context) error             { return nil }
func (c *countingClient) IsConnected() bool                                  { return c.connected.Load() }
func (c *countingClient) Connect(ctx context.Context) error {
	if at, ok := ctx.Deadline(); ok {
		c.deadline.Store(time.Until(at).Milliseconds())
	}
	if c.fail.Load() {
		return fmt.Errorf("测试失败")
	}
	c.add(1)
	c.count.Add(1)
	c.connected.Store(true)
	return nil
}
func (c *countingClient) ConnectCount() uint64 { return c.count.Load() }
func (c *countingClient) Close() error         { c.connected.Store(false); return nil }

type countEnv struct {
	dm      *DataSyncManager
	weight  int64
	limited atomic.Bool
	ws      map[uint]*countingClient
}

func newCountEnv(t *testing.T) *countEnv {
	t.Helper()
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	env := &countEnv{ws: make(map[uint]*countingClient)}
	svc := &ExchangeService{clients: make(map[uint]exchanges.ExchangeClient)}
	env.dm = NewDataSyncManager(svc, &SettingsService{}, nil)
	env.dm.currentUserID = 1
	for i := uint(0); i < 12; i++ {
		rest, ws := 2*i+1, 2*i+2
		for _, item := range []struct {
			id   uint
			mode models.APIMode
		}{{rest, models.APIModeREST}, {ws, models.APIModeWebSocket}} {
			env.dm.keyStates[item.id] = &KeySyncState{APIKeyID: item.id, Exchange: models.ExchangeBinance,
				ConfiguredMode: item.mode, SyncEnabled: true, GroupKey: fmt.Sprintf("acc%d", i), Label: "Bin子账户"}
			c := &countingClient{weight: &env.weight, limited: &env.limited}
			svc.clients[item.id] = c
			if item.mode == models.APIModeWebSocket {
				env.ws[item.id] = c
			}
		}
	}
	return env
}

func (e *countEnv) take() int64 { return atomic.SwapInt64(&e.weight, 0) }

func (e *countEnv) connectAll() {
	var wg sync.WaitGroup
	for id := range e.ws {
		wg.Add(1)
		go func(id uint) { defer wg.Done(); e.dm.connectSingleWSClient(1, id) }(id)
	}
	wg.Wait()
	time.Sleep(200 * time.Millisecond)
}

func TestStartupWeight(t *testing.T) {
	e := newCountEnv(t)
	e.dm.syncRESTKeyData(1, true)
	if got := e.take(); got != 0 {
		t.Fatalf("initial REST poll weight = %d, want 0", got)
	}
	e.connectAll()
	if got := e.take(); got != 12*91 {
		t.Fatalf("startup weight = %d, want %d", got, 12*91)
	}
	for i := 0; i < 6; i++ {
		e.dm.syncRESTKeyData(1, true)
	}
	if got := e.take(); got != 0 {
		t.Fatalf("online polling weight = %d, want 0", got)
	}

	e.dm.reconcileWSData(1, false)
	if got := e.take(); got != 120 {
		t.Fatalf("light reconcile = %d, want 120", got)
	}
	e.dm.reconcileWSData(1, true)
	if got := e.take(); got != 1080 {
		t.Fatalf("full reconcile = %d, want 1080", got)
	}
}

func TestPushWeight(t *testing.T) {
	e := newCountEnv(t)
	e.connectAll()
	e.take()
	c := e.ws[2]
	for i := 0; i < 100; i++ {
		c.push(models.AccountPush{Positions: []models.AccountPushPosition{{Symbol: "BTCUSDT", PositionSide: "BOTH", Amount: "1", EntryPrice: "100"}}})
		c.order(models.OrderInfoData{Symbol: "BTCUSDT"})
	}
	if got := e.dm.GetCachedPositions(1); len(got) != 1 || got[0].Size != "1" {
		t.Fatalf("position should show immediately: %+v", got)
	}
	if got := e.take(); got != 0 {
		t.Fatalf("push itself must not use weight, got %d", got)
	}
	time.Sleep(pushRefreshFirstDelay + 700*time.Millisecond)
	if got := e.take(); got != 12 {
		t.Fatalf("after pushes weight = %d, want 12", got)
	}
}

func TestBanWeight(t *testing.T) {
	e := newCountEnv(t)
	e.limited.Store(true)
	e.dm.syncRESTKeyData(1, false)
	e.dm.reconcileWSData(1, true)
	_, _ = e.dm.RefreshPositionsNow()
	_, _ = e.dm.RefreshOrdersNow(nil)
	_, _ = e.dm.RefreshAllNow()
	for id := range e.ws {
		e.dm.connectSingleWSClient(1, id)
	}
	e.dm.superviseWS(1)
	e.dm.refreshSymbolOrders(1, 2, "BTCUSDT")
	time.Sleep(100 * time.Millisecond)
	if got := e.take(); got != 0 {
		t.Fatalf("weight during ban = %d, want 0", got)
	}

	e.limited.Store(false)
	e.dm.superviseWS(1)
	time.Sleep(300 * time.Millisecond)
	e.dm.syncRESTKeyData(1, true)
	if got := e.take(); got != 12*91 {
		t.Fatalf("weight after recovery = %d, want %d", got, 12*91)
	}
}

func TestFallbackWeight(t *testing.T) {
	e := newCountEnv(t)
	start := time.Now()
	ids := e.dm.getRESTKeyIDs()
	polls := 0
	for s := 0; s < 600; s += 10 {
		polls += len(e.dm.filterScheduledPoll(ids, start.Add(time.Duration(s)*time.Second)))
	}

	if polls != 12*10 {
		t.Fatalf("polls in 10 min = %d, want 120", polls)
	}
}

func TestConnectTimeoutAndRetryClock(t *testing.T) {
	e := newCountEnv(t)
	e.ws[2].fail.Store(true)
	before := time.Now()
	e.dm.connectSingleWSClient(1, 2)
	if ms := e.ws[2].deadline.Load(); ms <= 0 || ms > wsConnectTimeout.Milliseconds() {
		t.Fatalf("connect deadline = %d ms", ms)
	}
	e.dm.wsWatchMu.Lock()
	last, count := e.dm.wsLastAttempt[2], e.dm.wsFailCount[2]
	e.dm.wsWatchMu.Unlock()
	if last.Before(before) || count != 1 {
		t.Fatalf("last=%v count=%d", last, count)
	}

	e.dm.wsWatchMu.Lock()
	e.dm.wsLastAttempt[2] = time.Now().Add(-10 * time.Minute)
	e.dm.wsWatchMu.Unlock()
	e.dm.handleWSFailure(2, "测试失败")
	e.dm.wsWatchMu.Lock()
	last = e.dm.wsLastAttempt[2]
	e.dm.wsWatchMu.Unlock()
	if time.Since(last) > time.Second {
		t.Fatal("retry clock must restart on failure")
	}
}

func TestQuickReconnectSnapshot(t *testing.T) {
	e := newCountEnv(t)
	e.connectAll()
	e.take()
	tick := func() int64 {
		e.dm.superviseWS(1)
		time.Sleep(200 * time.Millisecond)
		return e.take()
	}
	if got := tick(); got != 0 {
		t.Fatalf("idle supervise weight = %d", got)
	}

	e.dm.wsWatchMu.Lock()
	e.dm.snapshotLast[2] = time.Now().Add(-snapshotMinInterval)
	e.dm.wsWatchMu.Unlock()
	e.ws[2].count.Add(1)
	if got := tick(); got != 90 {
		t.Fatalf("reconnect snapshot weight = %d, want 90", got)
	}
	if got := tick(); got != 0 {
		t.Fatalf("snapshot repeated, weight = %d", got)
	}

	for i := 0; i < 3; i++ {
		e.ws[2].count.Add(1)
		if got := tick(); got != 0 {
			t.Fatalf("snapshot too soon, weight = %d", got)
		}
	}
	e.dm.wsWatchMu.Lock()
	at, waiting := e.dm.fullRetryAt[2]
	e.dm.fullRetryAt[2] = time.Now()
	e.dm.wsWatchMu.Unlock()
	if !waiting || time.Until(at) > snapshotMinInterval {
		t.Fatalf("delayed snapshot not scheduled: %v %v", waiting, at)
	}
	if got := tick(); got != 90 {
		t.Fatalf("delayed snapshot weight = %d, want 90", got)
	}

	e.dm.wsWatchMu.Lock()
	e.dm.snapshotLast[2] = time.Now().Add(-snapshotMinInterval)
	e.dm.wsWatchMu.Unlock()
	e.ws[2].connected.Store(false)
	tick()
	e.ws[2].count.Add(1)
	e.ws[2].connected.Store(true)
	if got := tick(); got != 90 {
		t.Fatalf("recover snapshot weight = %d, want 90", got)
	}
}
