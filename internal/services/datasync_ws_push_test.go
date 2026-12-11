package services

import (
	"strings"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

const pushEx = models.ExchangeBinance

var pushIDs = map[uint]bool{11: true, 12: true}

func pos(keyID uint, symbol string, side models.PositionSide, size string) models.Position {
	return models.Position{Exchange: pushEx, APIKeyID: keyID, Symbol: symbol, Side: side, Size: size,
		Leverage: 5, LiqPrice: "90", MarkPrice: "110", EntryPrice: "100"}
}

func applyPos(existing []models.Position, pushed ...models.AccountPushPosition) []models.Position {
	return applyPushPositions(existing, pushed, pushIDs, pushEx, 12, "子")
}

func TestPushPositionUpdateKeepsOthers(t *testing.T) {
	in := []models.Position{
		pos(11, "BTCUSDT", models.PositionSideLong, "1"),
		pos(11, "ETHUSDT", models.PositionSideLong, "2"),
		pos(99, "BTCUSDT", models.PositionSideLong, "7"),
	}
	out := applyPos(in, models.AccountPushPosition{Symbol: "BTCUSDT", PositionSide: "BOTH", Amount: "3", EntryPrice: "100"})
	if len(out) != 3 || len(in) != 3 || in[0].Size != "1" {
		t.Fatalf("unexpected result %+v / input changed %+v", out, in)
	}
	for _, p := range out {
		switch {
		case p.APIKeyID == 99 && p.Size != "7", p.Symbol == "ETHUSDT" && p.Size != "2":
			t.Fatalf("unrelated position changed: %+v", p)
		case p.APIKeyID != 99 && p.Symbol == "BTCUSDT" && (p.Size != "3" || p.Leverage != 5 || p.LiqPrice != "90"):
			t.Fatalf("BTC = %+v", p)
		}
	}
}

func TestPushPositionCloseFlipAndNew(t *testing.T) {
	in := []models.Position{pos(11, "BTCUSDT", models.PositionSideLong, "1")}
	if out := applyPos(in, models.AccountPushPosition{Symbol: "BTCUSDT", PositionSide: "BOTH", Amount: "0"}); len(out) != 0 {
		t.Fatalf("closed position should be removed: %+v", out)
	}
	out := applyPos(in, models.AccountPushPosition{Symbol: "BTCUSDT", PositionSide: "BOTH", Amount: "-2", EntryPrice: "100"})
	if len(out) != 1 || out[0].Side != models.PositionSideShort || out[0].LiqPrice != "" || out[0].Leverage != 5 {
		t.Fatalf("flip = %+v", out)
	}
	out = applyPos(nil, models.AccountPushPosition{Symbol: "SOLUSDT", PositionSide: "BOTH", Amount: "4", EntryPrice: "10"})
	if len(out) != 1 || out[0].APIKeyID != 12 || out[0].APIKeyLabel != "子" || out[0].Exchange != pushEx {
		t.Fatalf("new = %+v", out)
	}
}

func TestPushPositionHedge(t *testing.T) {
	in := []models.Position{
		pos(11, "BTCUSDT", models.PositionSideLong, "1"),
		pos(11, "BTCUSDT", models.PositionSideShort, "-2"),
	}
	out := applyPos(in,
		models.AccountPushPosition{Symbol: "BTCUSDT", PositionSide: "BOTH", Amount: "0"},
		models.AccountPushPosition{Symbol: "BTCUSDT", PositionSide: "LONG", Amount: "0"})
	if len(out) != 1 || out[0].Side != models.PositionSideShort || out[0].Size != "-2" {
		t.Fatalf("hedge = %+v", out)
	}
}

func TestPushBalances(t *testing.T) {
	in := []models.FuturesAsset{
		{APIKeyID: 11, Asset: "USDT", WalletBalance: "100", UnrealizedProfit: "-5", AvailableBalance: "80", UsedMargin: "20"},
		{APIKeyID: 11, Asset: "BNB", WalletBalance: "1"},
		{APIKeyID: 99, Asset: "USDT", WalletBalance: "7"},
	}
	out := applyPushBalances(in, []models.AccountPushBalance{{Asset: "USDT", WalletBalance: "150"}}, pushIDs, pushEx, 12, "子")
	if len(out) != 3 || in[0].WalletBalance != "100" {
		t.Fatalf("out=%+v in=%+v", out, in)
	}
	u := out[2]
	if u.WalletBalance != "150" || u.TotalEquity != "145" || u.AvailableBalance != "130" || u.UsedMargin != "20" {
		t.Fatalf("USDT = %+v", u)
	}
	out = applyPushBalances(in, []models.AccountPushBalance{{Asset: "USDT", WalletBalance: "0"}}, pushIDs, pushEx, 12, "子")
	if len(out) != 2 || out[1].APIKeyID != 99 {
		t.Fatalf("cleared = %+v", out)
	}
}

func TestMergeSymbolOrders(t *testing.T) {
	o := func(key uint, id, symbol, market string, algo bool) models.OrderInfoData {
		return models.OrderInfoData{APIKeyID: key, OrderID: id, Symbol: symbol, Market: market, IsAlgo: algo}
	}
	in := []models.OrderInfoData{
		o(11, "旧合约单", "BTCUSDT", "futures", false),
		o(11, "条件单", "BTCUSDT", "futures", true),
		o(11, "现货单", "BTCUSDT", "spot", false),
		o(11, "别的币", "ETHUSDT", "futures", false),
		o(99, "别的账户", "BTCUSDT", "futures", false),
	}
	out := mergeSymbolOrders(in, []models.OrderInfoData{o(12, "新", "BTCUSDT", "futures", false)}, pushIDs, "BTCUSDT", false)
	if len(out) != 5 || out[0].OrderID != "条件单" || out[4].OrderID != "新" {
		t.Fatalf("out = %+v", out)
	}
	if out = mergeSymbolOrders(in, nil, pushIDs, "BTCUSDT", true); len(out) != 4 {
		t.Fatalf("algo removal = %+v", out)
	}
}

func TestPushAndFallbackTiming(t *testing.T) {
	now := time.Now()
	if d := pushRefreshDelay(now, time.Time{}); d != pushRefreshFirstDelay {
		t.Fatal(d)
	}
	if d := pushRefreshDelay(now, now.Add(-10*time.Second)); d != 20*time.Second {
		t.Fatal(d)
	}
	if d := pushRefreshDelay(now, now.Add(-time.Hour)); d != pushRefreshFirstDelay {
		t.Fatal(d)
	}
	if fallbackPollDue(now, now.Add(-10*time.Second), time.Time{}) {
		t.Fatal("grace period")
	}
	if !fallbackPollDue(now, now.Add(-31*time.Second), time.Time{}) {
		t.Fatal("should poll after grace")
	}
	if fallbackPollDue(now, now.Add(-time.Hour), now.Add(-50*time.Second)) {
		t.Fatal("interval not reached")
	}
}

func TestFilterScheduledPoll(t *testing.T) {
	dm := NewDataSyncManager(nil, nil, nil)
	mk := func(id uint, mode models.APIMode, group string) *KeySyncState {
		return &KeySyncState{APIKeyID: id, SyncEnabled: true, ConfiguredMode: mode, GroupKey: group, Exchange: pushEx}
	}
	dm.keyStates = map[uint]*KeySyncState{
		1: mk(1, models.APIModeREST, "g1"),
		2: mk(2, models.APIModeREST, "g2"), 3: mk(3, models.APIModeWebSocket, "g2"),
	}
	now := time.Now()
	ids := []uint{1, 2}
	want := func(step string, at time.Time, n int) {
		if got := dm.filterScheduledPoll(ids, at); len(got) != n || got[0] != 1 {
			t.Fatalf("%s: got %v want %d ids", step, got, n)
		}
	}
	want("启动时等 WS", now, 1)
	want("30 秒内", now.Add(20*time.Second), 1)
	want("30 秒后", now.Add(30*time.Second), 2)
	want("刚轮询过", now.Add(40*time.Second), 1)
	want("又过 60 秒", now.Add(90*time.Second), 2)
	dm.updateFallbackClock(3, true, false, now)
	want("再次断开重新等", now.Add(100*time.Second), 1)
}

func TestStartSyncSameUserIsNoop(t *testing.T) {
	dm := NewDataSyncManager(nil, nil, nil)
	dm.currentUserID = 7
	for _, state := range []struct{ running, starting bool }{{true, false}, {false, true}} {
		dm.restRunning, dm.syncStarting, dm.startGen = state.running, state.starting, 5
		if err := dm.StartSync(7); err != nil {
			t.Fatal(err)
		}
		if dm.startGen != 5 {
			t.Fatalf("startGen changed: %+v", state)
		}
	}

	dm.restRunning, dm.syncStarting = false, true
	dm.StopSync()
	if dm.syncStarting || dm.startGen != 6 {
		t.Fatal("StopSync should cancel pending start")
	}
}

func TestFullRetry(t *testing.T) {
	dm := NewDataSyncManager(nil, nil, nil)
	dm.markFullRetry(1)
	first := dm.fullRetryAt[1]
	dm.markFullRetry(1)
	if dm.fullRetryAt[1] != first {
		t.Fatal("retry time must not be postponed")
	}
	if dm.takeFullRetry(1, first.Add(-time.Second)) || !dm.takeFullRetry(1, first) || dm.takeFullRetry(1, first) {
		t.Fatal("takeFullRetry timing wrong")
	}
}

func ord(keyID uint, id string, isAlgo bool, market string, updated int64) models.OrderInfoData {
	return models.OrderInfoData{Exchange: pushEx, APIKeyID: keyID, OrderID: id, Symbol: "BTCUSDT", IsAlgo: isAlgo,
		Market: market, Status: models.OrderStatusNew, Quantity: "1", CreatedTime: 1000, UpdatedTime: updated, Leverage: 5}
}

func TestApplyOrderPush(t *testing.T) {
	base := []models.OrderInfoData{
		ord(11, "1", false, "futures", 2000),
		ord(11, "1", true, "futures", 2000),
		ord(11, "1", false, "spot", 2000),
		ord(99, "1", false, "futures", 2000),
	}
	count := func(list []models.OrderInfoData, keyID uint, id string, algo bool, market string) int {
		n := 0
		for _, o := range list {
			if o.APIKeyID == keyID && o.OrderID == id && o.IsAlgo == algo && o.Market == market {
				n++
			}
		}
		return n
	}

	pushed := models.OrderInfoData{APIKeyID: 12, OrderID: "2", Market: "futures", Quantity: "3", CreatedTime: 5000, UpdatedTime: 5000}
	out := applyOrderPush(base, pushed, true, pushIDs)
	if len(out) != 5 || count(out, 12, "2", false, "futures") != 1 || len(base) != 4 {
		t.Fatalf("add: %+v", out)
	}

	pushed = models.OrderInfoData{APIKeyID: 12, OrderID: "1", Market: "futures", FilledQty: "0.5", Status: models.OrderStatusPartiallyFilled, CreatedTime: 3000, UpdatedTime: 3000}
	out = applyOrderPush(base, pushed, true, pushIDs)
	if len(out) != 4 || count(out, 11, "1", false, "futures") != 0 || count(out, 12, "1", false, "futures") != 1 {
		t.Fatalf("update count: %+v", out)
	}
	got := out[len(out)-1]
	if got.FilledQty != "0.5" || got.CreatedTime != 1000 || got.Leverage != 5 {
		t.Fatalf("update fields: %+v", got)
	}

	pushed = models.OrderInfoData{APIKeyID: 12, OrderID: "1", Market: "futures", FilledQty: "0.1", UpdatedTime: 1500}
	out = applyOrderPush(base, pushed, true, pushIDs)
	if len(out) != 4 || out[len(out)-1].UpdatedTime != 2000 || out[len(out)-1].FilledQty != "" {
		t.Fatalf("stale: %+v", out[len(out)-1])
	}

	dup := append(append([]models.OrderInfoData{}, base...), ord(12, "1", false, "futures", 2100))
	out = applyOrderPush(dup, models.OrderInfoData{APIKeyID: 12, OrderID: "1", Market: "futures"}, false, pushIDs)
	if len(out) != 3 || count(out, 11, "1", false, "futures")+count(out, 12, "1", false, "futures") != 0 {
		t.Fatalf("remove: %+v", out)
	}
	if count(out, 11, "1", true, "futures") != 1 || count(out, 11, "1", false, "spot") != 1 || count(out, 99, "1", false, "futures") != 1 {
		t.Fatalf("unrelated orders changed: %+v", out)
	}

	out = applyOrderPush(base, models.OrderInfoData{APIKeyID: 12, OrderID: "404", Market: "futures"}, false, pushIDs)
	if len(out) != 4 {
		t.Fatalf("remove missing: %+v", out)
	}
}

func TestRefreshOrdersAfterCancel(t *testing.T) {
	states := map[uint]*KeySyncState{

		1: {Exchange: models.ExchangeBinance, GroupKey: "binance|A", ActiveMode: SyncModeStandby, SyncEnabled: true},
		2: {Exchange: models.ExchangeBinance, GroupKey: "binance|A", ActiveMode: SyncModeWebSocket, IsConnected: true, SyncEnabled: true},

		3: {Exchange: models.ExchangeBinance, GroupKey: "binance|B", ActiveMode: SyncModeREST, SyncEnabled: true},

		4: {Exchange: models.ExchangeBinance, GroupKey: "binance|C", ActiveMode: SyncModeWebSocket, IsConnected: false, SyncEnabled: true},

		5: {Exchange: models.ExchangeOKX, GroupKey: "okx|D", ActiveMode: SyncModeWebSocket, IsConnected: true, SyncEnabled: true},

		6: {Exchange: models.ExchangeBinance, GroupKey: "binance|E", ActiveMode: SyncModeWebSocket, IsConnected: true, SyncEnabled: false},
	}
	want := map[uint]bool{1: true, 2: true, 3: false, 4: false, 5: false, 6: false, 404: false}
	for id, live := range want {
		if got := hasLiveBinancePush(states, id); got != live {
			t.Fatalf("key %d: got %v want %v", id, got, live)
		}
	}

	dm := NewDataSyncManager(nil, nil, nil)
	dm.keyStates = states
	r, err := dm.RefreshOrdersAfterCancel([]uint{1, 2, 0})
	if err != nil || r == nil || r.Total != 0 {
		t.Fatalf("all skipped: %+v %v", r, err)
	}
	r, err = dm.RefreshOrdersAfterCancel(nil)
	if err != nil || r.Total != 0 {
		t.Fatalf("empty: %+v %v", r, err)
	}

	if _, err := dm.RefreshOrdersAfterCancel([]uint{1, 3}); err == nil || !strings.Contains(err.Error(), "未登录") {
		t.Fatalf("need refresh: %v", err)
	}
}

func TestRefreshPositionsAfterClose(t *testing.T) {
	dm := NewDataSyncManager(nil, nil, nil)
	dm.keyStates = map[uint]*KeySyncState{
		1: {Exchange: models.ExchangeBinance, GroupKey: "binance|A", ActiveMode: SyncModeStandby, SyncEnabled: true},
		2: {Exchange: models.ExchangeBinance, GroupKey: "binance|A", ActiveMode: SyncModeWebSocket, IsConnected: true, SyncEnabled: true},
		5: {Exchange: models.ExchangeOKX, GroupKey: "okx|D", ActiveMode: SyncModeWebSocket, IsConnected: true, SyncEnabled: true},
	}

	r, err := dm.RefreshPositionsAfterClose([]uint{1, 2, 2, 0})
	if err != nil || r == nil || r.Total != 0 {
		t.Fatalf("all skipped: %+v %v", r, err)
	}
	if r, err := dm.RefreshPositionsAfterClose(nil); err != nil || r.Total != 0 {
		t.Fatalf("empty: %+v %v", r, err)
	}

	if _, err := dm.RefreshPositionsAfterClose([]uint{2, 5}); err == nil || !strings.Contains(err.Error(), "未登录") {
		t.Fatalf("okx must refresh: %v", err)
	}
}
