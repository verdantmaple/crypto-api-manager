package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

type fakeMarginClient struct {
	mu        sync.Mutex
	symbols   []string
	maxLev    map[string]int
	configs   map[string]binance.FuturesSymbolConfig
	marginErr map[string]error
	levErr    map[string]error
	queryErr  error
	multiErr  error
	egress    string
	levCap    int

	hold        time.Duration
	inflight    *int32
	maxInflight *int32
	calls       []string
	block       chan struct{}
}

func (f *fakeMarginClient) GetUSDTPerpetualSymbols(ctx context.Context) ([]string, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	return f.symbols, nil
}

func (f *fakeMarginClient) GetMaxLeverages(ctx context.Context) (map[string]int, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	return f.maxLev, nil
}

func (f *fakeMarginClient) GetSymbolConfigs(ctx context.Context) (map[string]binance.FuturesSymbolConfig, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	return f.configs, nil
}

func (f *fakeMarginClient) ChangeMarginType(ctx context.Context, symbol string, marginType string) error {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if f.inflight != nil {
		now := atomic.AddInt32(f.inflight, 1)
		for {
			old := atomic.LoadInt32(f.maxInflight)
			if now <= old || atomic.CompareAndSwapInt32(f.maxInflight, old, now) {
				break
			}
		}
		time.Sleep(f.hold)
		atomic.AddInt32(f.inflight, -1)
	}
	f.mu.Lock()
	f.calls = append(f.calls, fmt.Sprintf("margin %s %s", symbol, marginType))
	f.mu.Unlock()
	return f.marginErr[symbol]
}

func (f *fakeMarginClient) ChangeLeverage(ctx context.Context, symbol string, leverage int) (int, error) {
	f.mu.Lock()
	f.calls = append(f.calls, fmt.Sprintf("lev %s %d", symbol, leverage))
	f.mu.Unlock()
	if f.levCap > 0 && leverage > f.levCap {
		return 0, binance.NewAPIError(-4421, fmt.Sprintf("Subaccounts are restricted from using leverage greater than %dx.", f.levCap))
	}
	if err := f.levErr[symbol]; err != nil {
		return 0, err
	}
	return leverage, nil
}

func (f *fakeMarginClient) DisableMultiAssetsMode(ctx context.Context) error {
	f.mu.Lock()
	f.calls = append(f.calls, "multi off")
	f.mu.Unlock()
	return f.multiErr
}

func (f *fakeMarginClient) EgressLabel() string { return f.egress }

func (f *fakeMarginClient) getCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func newTestMarginService(clients map[uint]*fakeMarginClient) *MarginModeService {
	s := &MarginModeService{interval: time.Millisecond}
	s.loadKey = func(id uint) (*models.APIKey, error) {
		if _, ok := clients[id]; !ok {
			return nil, errors.New("not found")
		}
		return &models.APIKey{UserID: 1, Exchange: models.ExchangeBinance, AccountName: fmt.Sprintf("账户%d", id)}, nil
	}
	s.clientFor = func(id uint) (futuresMarginClient, error) {
		c, ok := clients[id]
		if !ok {
			return nil, errors.New("no client")
		}
		return c, nil
	}
	s.emitFn = func(MarginModeJobState) {}
	return s
}

func waitMarginJob(t *testing.T, s *MarginModeService) MarginModeJobState {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := s.GetMarginModeState()
		if st != nil && !st.Running {
			return *st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("任务 3 秒内没有结束")
	return MarginModeJobState{}
}

func cfg(symbol, marginType string, lev int) binance.FuturesSymbolConfig {
	return binance.FuturesSymbolConfig{Symbol: symbol, MarginType: marginType, Leverage: lev}
}

func TestBuildMarginPlans(t *testing.T) {
	configs := map[string]binance.FuturesSymbolConfig{
		"AUSDT": cfg("AUSDT", "ISOLATED", 10),
		"BUSDT": cfg("BUSDT", "CROSSED", 10),
		"CUSDT": cfg("CUSDT", "ISOLATED", 20),
		"DUSDT": cfg("DUSDT", "ISOLATED", 5),
		"EUSDT": cfg("EUSDT", "ISOLATED", 3),
	}
	maxLev := map[string]int{"AUSDT": 125, "BUSDT": 50, "CUSDT": 50, "DUSDT": 5, "EUSDT": 5}
	symbols := []string{"AUSDT", "BUSDT", "CUSDT", "DUSDT", "EUSDT", "FUSDT"}
	plans := buildMarginPlans(symbols, configs, maxLev, MarginModeRequest{MarginType: "ISOLATED", Leverage: 10})

	got := map[string]marginPlan{}
	for _, p := range plans {
		got[p.symbol] = p
	}
	if _, ok := got["AUSDT"]; ok {
		t.Errorf("AUSDT 已符合,不应出现")
	}
	if _, ok := got["DUSDT"]; ok {
		t.Errorf("DUSDT 最高 5x 且已是 5x,不应出现")
	}
	if p := got["BUSDT"]; !p.changeMargin || p.changeLeverage {
		t.Errorf("BUSDT = %+v,应只改模式", p)
	}
	if p := got["CUSDT"]; p.changeMargin || !p.changeLeverage || p.targetLeverage != 10 {
		t.Errorf("CUSDT = %+v,应只改倍数到 10", p)
	}
	if p := got["EUSDT"]; !p.changeLeverage || p.targetLeverage != 5 {
		t.Errorf("EUSDT = %+v,应降到 5x", p)
	}
	if p := got["FUSDT"]; !p.changeMargin || !p.changeLeverage || p.targetLeverage != 10 {
		t.Errorf("FUSDT = %+v,查不到当前设置应都改,倍数按目标", p)
	}

	plans = buildMarginPlans([]string{"BUSDT"}, configs, maxLev, MarginModeRequest{Leverage: 10})
	if len(plans) != 0 {
		t.Errorf("只改倍数时 BUSDT(已 10x)不应出现: %+v", plans)
	}
}

func TestNormalizeMarginSymbols(t *testing.T) {
	got := normalizeMarginSymbols([]string{"btc, ETHUSDT\nsol", "BTCUSDT", "doge，xrp"})
	want := []string{"BTCUSDT", "ETHUSDT", "SOLUSDT", "DOGEUSDT", "XRPUSDT"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMarginModeDryRun(t *testing.T) {
	fc := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT"},
		maxLev:  map[string]int{"AUSDT": 20, "BUSDT": 20},
		configs: map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "CROSSED", 20), "BUSDT": cfg("BUSDT", "ISOLATED", 10)},
	}
	s := newTestMarginService(map[uint]*fakeMarginClient{7: fc})
	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{7}, MarginType: "ISOLATED", Leverage: 10}, true); err != nil {
		t.Fatal(err)
	}
	st := waitMarginJob(t, s)
	if len(fc.getCalls()) != 0 {
		t.Fatalf("预览不应发修改请求: %v", fc.getCalls())
	}
	a := st.Accounts[0]
	if a.Status != marginAccountDone || a.SymbolCount != 2 || a.MarginToChange != 1 || a.LeverageToChange != 1 {
		t.Fatalf("预览结果 = %+v", a)
	}
	if st.RequestCount != 3 {
		t.Fatalf("请求数 = %d, want 3", st.RequestCount)
	}
}

func TestMarginModeExecuteErrors(t *testing.T) {
	fc := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT", "CUSDT"},
		maxLev:  map[string]int{"AUSDT": 20, "BUSDT": 20, "CUSDT": 5},
		configs: map[string]binance.FuturesSymbolConfig{
			"AUSDT": cfg("AUSDT", "CROSSED", 20),
			"BUSDT": cfg("BUSDT", "CROSSED", 20),
			"CUSDT": cfg("CUSDT", "CROSSED", 20),
		},
		marginErr: map[string]error{
			"AUSDT": binance.NewAPIError(-4046, "No need to change margin type."),
			"BUSDT": binance.NewAPIError(-4048, "Margin type cannot be changed if there exists position."),
		},
	}
	s := newTestMarginService(map[uint]*fakeMarginClient{7: fc})
	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{7}, MarginType: "ISOLATED", Leverage: 10}, false); err != nil {
		t.Fatal(err)
	}
	st := waitMarginJob(t, s)
	wantCalls := []string{"margin AUSDT ISOLATED", "lev AUSDT 10", "margin BUSDT ISOLATED", "lev BUSDT 10", "margin CUSDT ISOLATED", "lev CUSDT 5"}
	if fmt.Sprint(fc.getCalls()) != fmt.Sprint(wantCalls) {
		t.Fatalf("calls = %v\nwant %v", fc.getCalls(), wantCalls)
	}
	a := st.Accounts[0]
	if a.MarginChanged != 2 || a.MarginFailed != 1 || a.LeverageChanged != 3 || a.LeverageFailed != 0 || a.Status != marginAccountDone {
		t.Fatalf("account = %+v", a)
	}
	if len(st.Failures) != 1 || st.Failures[0].Symbol != "BUSDT" || st.Failures[0].Code != -4048 {
		t.Fatalf("failures = %+v", st.Failures)
	}

	fc2 := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "CROSSED", 20), "BUSDT": cfg("BUSDT", "CROSSED", 20)},
		marginErr: map[string]error{
			"AUSDT": binance.NewAPIError(-4168, "Unable to adjust to isolated-margin mode under the Multi-Assets mode."),
		},
	}
	s2 := newTestMarginService(map[uint]*fakeMarginClient{8: fc2})
	if _, err := s2.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{8}, MarginType: "ISOLATED", Leverage: 10}, false); err != nil {
		t.Fatal(err)
	}
	st2 := waitMarginJob(t, s2)
	wantCalls2 := []string{"margin AUSDT ISOLATED", "lev AUSDT 10", "lev BUSDT 10"}
	if fmt.Sprint(fc2.getCalls()) != fmt.Sprint(wantCalls2) {
		t.Fatalf("calls = %v\nwant %v", fc2.getCalls(), wantCalls2)
	}
	if a := st2.Accounts[0]; a.MarginFailed != 2 || a.LeverageChanged != 2 || len(st2.Failures) != 1 {
		t.Fatalf("account = %+v failures = %+v", a, st2.Failures)
	}
}

func TestMarginModeAuthErrorAndRateLimit(t *testing.T) {
	bad := &fakeMarginClient{queryErr: binance.NewAPIError(-2015, "Invalid API-key, IP, or permissions for action.")}
	good := &fakeMarginClient{
		symbols: []string{"AUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "CROSSED", 20)},
	}
	s := newTestMarginService(map[uint]*fakeMarginClient{1: bad, 2: good})
	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1, 2}, Leverage: 10}, false); err != nil {
		t.Fatal(err)
	}
	st := waitMarginJob(t, s)
	if st.Accounts[0].Status != marginAccountFailed || st.Accounts[1].Status != marginAccountDone {
		t.Fatalf("accounts = %+v", st.Accounts)
	}
	if fmt.Sprint(good.getCalls()) != "[lev AUSDT 10]" {
		t.Fatalf("第二个账户应照常执行: %v", good.getCalls())
	}

	limited := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "CROSSED", 20), "BUSDT": cfg("BUSDT", "CROSSED", 20)},
		levErr:  map[string]error{"AUSDT": &binance.RateLimitError{Host: "fapi.binance.com", Until: time.Now().Add(time.Minute)}},
	}
	next := &fakeMarginClient{symbols: []string{"AUSDT"}, configs: map[string]binance.FuturesSymbolConfig{}}
	s2 := newTestMarginService(map[uint]*fakeMarginClient{1: limited, 2: next})
	if _, err := s2.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1, 2}, Leverage: 10}, false); err != nil {
		t.Fatal(err)
	}
	st2 := waitMarginJob(t, s2)
	if st2.StopReason == "" {
		t.Fatal("被限频应写 StopReason")
	}
	if fmt.Sprint(limited.getCalls()) != "[lev AUSDT 10]" {
		t.Fatalf("限频后不应再发: %v", limited.getCalls())
	}
	if len(next.getCalls()) != 0 || st2.Accounts[1].Status != marginAccountCancelled {
		t.Fatalf("第二个账户不应执行: calls=%v status=%s", next.getCalls(), st2.Accounts[1].Status)
	}
}

func TestMarginModeCustomSymbols(t *testing.T) {
	fc := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT", "CUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{},
	}
	s := newTestMarginService(map[uint]*fakeMarginClient{1: fc})
	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1}, Leverage: 3, Symbols: []string{"b", "ZZZ"}}, false); err != nil {
		t.Fatal(err)
	}
	st := waitMarginJob(t, s)
	if fmt.Sprint(fc.getCalls()) != "[lev BUSDT 3]" {
		t.Fatalf("calls = %v", fc.getCalls())
	}
	if fmt.Sprint(st.InvalidSymbols) != "[ZZZUSDT]" || st.SymbolScope != "custom" {
		t.Fatalf("invalid = %v scope = %s", st.InvalidSymbols, st.SymbolScope)
	}
}

func TestMarginModeValidationAndCancel(t *testing.T) {
	fc := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{},
		block:   make(chan struct{}),
	}
	s := newTestMarginService(map[uint]*fakeMarginClient{1: fc})

	bad := []MarginModeRequest{
		{APIKeyIDs: []uint{1}},
		{APIKeyIDs: []uint{1}, Leverage: 126},
		{APIKeyIDs: []uint{1}, MarginType: "FOO"},
		{Leverage: 10},
		{APIKeyIDs: []uint{1}, Leverage: 10, Symbols: []string{" "}},
	}
	for i, req := range bad {
		if _, err := s.StartMarginMode(1, req, false); err == nil {
			t.Errorf("第 %d 个非法参数应报错", i)
		}
	}

	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1}, MarginType: "ISOLATED"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1}, MarginType: "ISOLATED"}, false); err == nil {
		t.Fatal("已有任务在跑时应拒绝")
	}
	time.Sleep(20 * time.Millisecond)
	if !s.CancelMarginMode() {
		t.Fatal("CancelMarginMode 应返回 true")
	}
	st := waitMarginJob(t, s)
	if !st.Cancelled || st.Accounts[0].Status != marginAccountCancelled {
		t.Fatalf("取消后状态 = %+v", st)
	}
	if len(fc.getCalls()) != 0 {
		t.Fatalf("取消时被中断的请求不应算发出: %v", fc.getCalls())
	}
	if s.CancelMarginMode() {
		t.Fatal("任务结束后 CancelMarginMode 应返回 false")
	}
}

func TestMarginModeDisableMultiAssets(t *testing.T) {
	newClient := func(multiErr error) *fakeMarginClient {
		return &fakeMarginClient{
			symbols:  []string{"AUSDT"},
			configs:  map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "CROSSED", 10)},
			multiErr: multiErr,
		}
	}
	run := func(fc *fakeMarginClient, req MarginModeRequest, dryRun bool) MarginModeJobState {
		s := newTestMarginService(map[uint]*fakeMarginClient{1: fc})
		req.APIKeyIDs = []uint{1}
		if _, err := s.StartMarginMode(1, req, dryRun); err != nil {
			t.Fatal(err)
		}
		return waitMarginJob(t, s)
	}

	fc := newClient(nil)
	st := run(fc, MarginModeRequest{MarginType: "ISOLATED", Leverage: 10, DisableMultiAssets: true}, false)
	if fmt.Sprint(fc.getCalls()) != "[multi off margin AUSDT ISOLATED]" {
		t.Fatalf("calls = %v", fc.getCalls())
	}
	if st.Accounts[0].MultiAssetsResult != "已关闭联合保证金" || !st.DisableMultiAssets || len(st.Failures) != 0 {
		t.Fatalf("state = %+v", st)
	}

	fc = newClient(binance.NewAPIError(-4171, "Adjusted asset mode is currently set and does not need to be adjusted repeatedly."))
	st = run(fc, MarginModeRequest{MarginType: "ISOLATED", DisableMultiAssets: true}, false)
	if st.Accounts[0].MultiAssetsResult != "本来就是单币种保证金模式" || len(st.Failures) != 0 || st.Accounts[0].MarginChanged != 1 {
		t.Fatalf("state = %+v", st)
	}

	fc = newClient(binance.NewAPIError(-4170, "Unable to adjust Multi-Assets Mode with open orders in USDⓈ-M Futures."))
	st = run(fc, MarginModeRequest{MarginType: "ISOLATED", DisableMultiAssets: true}, false)
	if fmt.Sprint(fc.getCalls()) != "[multi off margin AUSDT ISOLATED]" {
		t.Fatalf("calls = %v", fc.getCalls())
	}
	if len(st.Failures) != 1 || st.Failures[0].Action != marginActionMultiAssets || st.Failures[0].Code != -4170 {
		t.Fatalf("failures = %+v", st.Failures)
	}

	fc = newClient(nil)
	run(fc, MarginModeRequest{MarginType: "ISOLATED", DisableMultiAssets: true}, true)
	if len(fc.getCalls()) != 0 {
		t.Fatalf("预览不应发请求: %v", fc.getCalls())
	}

	fc = newClient(nil)
	fc.configs = map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "ISOLATED", 10)}
	st = run(fc, MarginModeRequest{MarginType: "CROSSED", DisableMultiAssets: true}, false)
	if fmt.Sprint(fc.getCalls()) != "[margin AUSDT CROSSED]" || st.DisableMultiAssets {
		t.Fatalf("全仓时不应关闭联合保证金: calls=%v flag=%v", fc.getCalls(), st.DisableMultiAssets)
	}

	fc = newClient(nil)
	fc.configs = map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "ISOLATED", 10)}
	run(fc, MarginModeRequest{MarginType: "ISOLATED", Leverage: 20, DisableMultiAssets: true}, false)
	if fmt.Sprint(fc.getCalls()) != "[lev AUSDT 20]" {
		t.Fatalf("没有币要改模式时不应关闭联合保证金: %v", fc.getCalls())
	}
}

func TestMarginModeConcurrency(t *testing.T) {
	run := func(concurrency int) (int32, MarginModeJobState) {
		var inflight, maxInflight int32
		clients := map[uint]*fakeMarginClient{}
		for i := uint(1); i <= 3; i++ {
			clients[i] = &fakeMarginClient{
				symbols:     []string{"AUSDT", "BUSDT"},
				configs:     map[string]binance.FuturesSymbolConfig{},
				egress:      fmt.Sprintf("http://10.0.0.%d:8080", i),
				hold:        30 * time.Millisecond,
				inflight:    &inflight,
				maxInflight: &maxInflight,
			}
		}
		s := newTestMarginService(clients)
		if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1, 2, 3}, MarginType: "ISOLATED", Concurrency: concurrency}, false); err != nil {
			t.Fatal(err)
		}
		first := s.GetMarginModeState()
		for _, a := range first.Accounts {
			if a.AccountName == "" || a.AccountName == fmt.Sprintf("记录 %d", a.APIKeyID) {
				t.Errorf("开始时就应有账户名: %+v", a)
			}
		}
		st := waitMarginJob(t, s)
		for _, a := range st.Accounts {
			if a.Status != marginAccountDone || a.MarginChanged != 2 || a.Egress == "" {
				t.Errorf("account = %+v", a)
			}
		}
		return atomic.LoadInt32(&maxInflight), st
	}

	if got, st := run(1); got != 1 || st.Concurrency != 1 {
		t.Fatalf("并发 1:最大同时在改 = %d, Concurrency = %d", got, st.Concurrency)
	}
	if got, st := run(3); got != 3 || st.Concurrency != 3 || st.RatePerSecond != marginDefaultRate {
		t.Fatalf("并发 3、不同出口:最大同时在改 = %d, state = %+v", got, st)
	}
}

func TestMarginPacerSharedByEgress(t *testing.T) {
	ps := &marginPacerSet{interval: 50 * time.Millisecond, byEgress: map[string]*marginPacer{}}
	if ps.get("直连") != ps.get("直连") || ps.get("直连") == ps.get("http://198.51.100.4:80") {
		t.Fatal("同一出口应共用一个限速器,不同出口应各自一个")
	}

	ctx := context.Background()
	p := ps.get("直连")
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.wait(ctx)
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed < 95*time.Millisecond {
		t.Fatalf("同一出口 3 个请求只用了 %v,应至少约 100ms", elapsed)
	}

	start = time.Now()
	ps.get("http://198.51.100.8:80").wait(ctx)
	ps.get("http://192.0.2.9:80").wait(ctx)
	if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
		t.Fatalf("不同出口不应互相等待,用了 %v", elapsed)
	}

	cctx, cancel := context.WithCancel(ctx)
	p.wait(ctx)
	cancel()
	if err := p.wait(cctx); err == nil {
		t.Fatal("ctx 已取消应返回错误")
	}
}

func TestMarginModeSubAccountLeverageCap(t *testing.T) {
	fc := &fakeMarginClient{
		symbols: []string{"AUSDT", "BUSDT", "CUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{
			"AUSDT": cfg("AUSDT", "ISOLATED", 20),
			"BUSDT": cfg("BUSDT", "ISOLATED", 5),
			"CUSDT": cfg("CUSDT", "ISOLATED", 20),
		},
		levCap: 5,
	}
	s := newTestMarginService(map[uint]*fakeMarginClient{1: fc})
	if _, err := s.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1}, Leverage: 10}, false); err != nil {
		t.Fatal(err)
	}
	st := waitMarginJob(t, s)
	if fmt.Sprint(fc.getCalls()) != "[lev AUSDT 10 lev AUSDT 5 lev CUSDT 5]" {
		t.Fatalf("calls = %v", fc.getCalls())
	}
	a := st.Accounts[0]
	if a.LeverageToChange != 3 || a.LeverageChanged != 3 || a.LeverageFailed != 0 || len(st.Failures) != 0 {
		t.Fatalf("account = %+v failures = %+v", a, st.Failures)
	}
	if !strings.Contains(a.Message, "子账户杠杆最高 5x") || a.Status != marginAccountDone {
		t.Fatalf("说明 = %q 状态 = %s", a.Message, a.Status)
	}
	if st.RequestCount != 6 {
		t.Fatalf("请求数 = %d, want 6", st.RequestCount)
	}

	fc2 := &fakeMarginClient{
		symbols: []string{"AUSDT"},
		configs: map[string]binance.FuturesSymbolConfig{"AUSDT": cfg("AUSDT", "ISOLATED", 20)},
		levCap:  5,
	}
	s2 := newTestMarginService(map[uint]*fakeMarginClient{1: fc2})
	if _, err := s2.StartMarginMode(1, MarginModeRequest{APIKeyIDs: []uint{1}, Leverage: 3}, false); err != nil {
		t.Fatal(err)
	}
	st2 := waitMarginJob(t, s2)
	if fmt.Sprint(fc2.getCalls()) != "[lev AUSDT 3]" || st2.Accounts[0].Message != "" {
		t.Fatalf("calls = %v msg = %q", fc2.getCalls(), st2.Accounts[0].Message)
	}
}

func TestSubAccountLeverageLimit(t *testing.T) {
	if n, ok := subAccountLeverageLimit(binance.NewAPIError(-4421, "Subaccounts are restricted from using leverage greater than 5x.")); !ok || n != 5 {
		t.Fatalf("got %d %v", n, ok)
	}
	if n, ok := subAccountLeverageLimit(binance.NewAPIError(-4421, "Subaccounts are restricted from using leverage greater than 20x.")); !ok || n != 20 {
		t.Fatalf("got %d %v", n, ok)
	}
	if n, ok := subAccountLeverageLimit(binance.NewAPIError(-4421, "restricted")); !ok || n != 5 {
		t.Fatalf("取不到数字应按 5: %d %v", n, ok)
	}
	if _, ok := subAccountLeverageLimit(binance.NewAPIError(-4028, "Leverage 200 is not valid")); ok {
		t.Fatal("-4028 不是子账户上限")
	}
	if _, ok := subAccountLeverageLimit(errors.New("timeout")); ok {
		t.Fatal("网络错误不是子账户上限")
	}
}
