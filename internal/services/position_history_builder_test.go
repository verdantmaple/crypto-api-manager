package services

import (
	"testing"

	"github.com/crypto-manager/internal/models"
)

func mkTrade(id int64, ts int64, symbol, side, ps, price, qty, pnl, fee string) models.FuturesTrade {
	return models.FuturesTrade{
		Symbol:          symbol,
		TradeID:         id,
		OrderID:         "o" + itoa64(id),
		Side:            side,
		PositionSide:    ps,
		Price:           price,
		Qty:             qty,
		RealizedPnl:     pnl,
		Commission:      fee,
		CommissionAsset: "USDT",
		TradeTime:       ts,
	}
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	buf := make([]byte, 0, 20)
	for v > 0 {
		buf = append([]byte{byte('0' + v%10)}, buf...)
		v /= 10
	}
	if neg {
		buf = append([]byte{'-'}, buf...)
	}
	return string(buf)
}

func TestBuildCycles_HedgeLongOpenClose(t *testing.T) {
	trades := []models.FuturesTrade{
		mkTrade(1, 1000, "BTCUSDT", "BUY", "LONG", "100", "1", "0", "0.1"),
		mkTrade(2, 2000, "BTCUSDT", "BUY", "LONG", "110", "1", "0", "0.1"),
		mkTrade(3, 3000, "BTCUSDT", "SELL", "LONG", "120", "0.5", "7.5", "0.05"),
		mkTrade(4, 4000, "BTCUSDT", "SELL", "LONG", "130", "1.5", "37.5", "0.15"),
	}
	cycles := buildPositionCycles(trades, []models.HistoryPositionSnapshot{}, nil)
	if len(cycles) != 1 {
		t.Fatalf("want 1 cycle, got %d", len(cycles))
	}
	c := cycleToDTO(cycles[0])
	check := func(name, got, want string) {
		if got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
	check("status", c.Status, "closed")
	check("direction", c.Direction, "long")
	check("avg open", c.AvgOpenPrice, "105")
	check("avg close", c.AvgClosePrice, "127.5")
	check("max qty", c.MaxQty, "2")
	check("realized", c.RealizedPnl, "45")
	check("commission", c.Commission, "0.4")
	check("net", c.NetPnl, "44.6")
	if c.CloseTime != 4000 || c.OpenTime != 1000 {
		t.Errorf("open/close time = %d/%d", c.OpenTime, c.CloseTime)
	}
	if c.Incomplete {
		t.Errorf("should not be incomplete")
	}
}

func TestBuildCycles_OneWayFlip(t *testing.T) {
	trades := []models.FuturesTrade{
		mkTrade(1, 1000, "ETHUSDT", "BUY", "BOTH", "100", "1", "0", "0.3"),
		mkTrade(2, 2000, "ETHUSDT", "SELL", "BOTH", "90", "3", "-10", "0.9"),
		mkTrade(3, 3000, "ETHUSDT", "BUY", "BOTH", "80", "2", "20", "0.6"),
	}
	cycles := buildPositionCycles(trades, []models.HistoryPositionSnapshot{}, nil)
	if len(cycles) != 2 {
		t.Fatalf("want 2 cycles, got %d", len(cycles))
	}
	long := cycleToDTO(cycles[0])
	short := cycleToDTO(cycles[1])
	if long.Direction != "long" || short.Direction != "short" {
		t.Fatalf("directions = %s/%s", long.Direction, short.Direction)
	}
	if long.RealizedPnl != "-10" || long.Commission != "0.6" || long.CloseTime != 2000 {
		t.Errorf("long cycle: pnl=%s fee=%s close=%d", long.RealizedPnl, long.Commission, long.CloseTime)
	}

	if short.Commission != "1.2" || short.RealizedPnl != "20" || short.AvgOpenPrice != "90" || short.AvgClosePrice != "80" {
		t.Errorf("short cycle: fee=%s pnl=%s open=%s close=%s", short.Commission, short.RealizedPnl, short.AvgOpenPrice, short.AvgClosePrice)
	}
	if short.Status != "closed" || short.OpenQty != "2" {
		t.Errorf("short status=%s openQty=%s", short.Status, short.OpenQty)
	}
	if long.ID == short.ID {
		t.Errorf("cycle IDs must differ: %s", long.ID)
	}

	if long.TradeCount != 2 || short.TradeCount != 2 {
		t.Errorf("trade counts = %d/%d", long.TradeCount, short.TradeCount)
	}
}

func TestBuildCycles_IncompleteFromSnapshot(t *testing.T) {
	trades := []models.FuturesTrade{
		mkTrade(1, 1000, "SOLUSDT", "SELL", "LONG", "50", "1", "5", "0.02"),
	}
	snap := []models.HistoryPositionSnapshot{{Symbol: "SOLUSDT", PositionSide: "LONG", PositionAmt: "2"}}
	cycles := buildPositionCycles(trades, snap, nil)
	if len(cycles) != 1 {
		t.Fatalf("want 1 cycle, got %d", len(cycles))
	}
	c := cycleToDTO(cycles[0])
	if !c.Incomplete || c.StartQty != "3" || c.Status != "open" || c.CurrentQty != "2" || c.MaxQty != "3" {
		t.Errorf("got incomplete=%v start=%s status=%s cur=%s max=%s", c.Incomplete, c.StartQty, c.Status, c.CurrentQty, c.MaxQty)
	}
	if c.AvgOpenPrice != "" {
		t.Errorf("avg open should be empty without in-range opens, got %s", c.AvgOpenPrice)
	}
}

func TestBuildCycles_ShortSnapshotAndNilSnapshot(t *testing.T) {
	trades := []models.FuturesTrade{
		mkTrade(1, 1000, "BNBUSDT", "SELL", "SHORT", "600", "2", "0", "0.1"),
	}
	snap := []models.HistoryPositionSnapshot{{Symbol: "BNBUSDT", PositionSide: "SHORT", PositionAmt: "-2"}}
	c := cycleToDTO(buildPositionCycles(trades, snap, nil)[0])
	if c.Incomplete || c.Status != "open" || c.Direction != "short" || c.CurrentQty != "2" {
		t.Errorf("with snapshot: incomplete=%v status=%s dir=%s cur=%s", c.Incomplete, c.Status, c.Direction, c.CurrentQty)
	}
	c2 := cycleToDTO(buildPositionCycles(trades, nil, nil)[0])
	if c2.Incomplete {
		t.Errorf("nil snapshot should treat start as 0")
	}
}

func TestAssignFundingFees(t *testing.T) {
	trades := []models.FuturesTrade{
		mkTrade(1, 1000, "BTCUSDT", "BUY", "BOTH", "100", "1", "0", "0"),
		mkTrade(2, 5000, "BTCUSDT", "SELL", "BOTH", "100", "1", "0", "0"),
		mkTrade(3, 1000, "XRPUSDT", "BUY", "LONG", "1", "10", "0", "0"),
		mkTrade(4, 1000, "XRPUSDT", "SELL", "SHORT", "1", "10", "0", "0"),
	}
	fundings := []models.FuturesIncome{
		{Symbol: "BTCUSDT", IncomeType: "FUNDING_FEE", Income: "-0.5", IncomeTime: 3000},
		{Symbol: "BTCUSDT", IncomeType: "FUNDING_FEE", Income: "-9", IncomeTime: 9000},
		{Symbol: "XRPUSDT", IncomeType: "FUNDING_FEE", Income: "0.2", IncomeTime: 3000},
		{Symbol: "BTCUSDT", IncomeType: "COMMISSION", Income: "-1", IncomeTime: 3000},
	}
	snap := []models.HistoryPositionSnapshot{
		{Symbol: "XRPUSDT", PositionSide: "LONG", PositionAmt: "10"},
		{Symbol: "XRPUSDT", PositionSide: "SHORT", PositionAmt: "-10"},
	}
	cycles := buildPositionCycles(trades, snap, fundings)
	for _, b := range cycles {
		c := cycleToDTO(b)
		switch c.Symbol {
		case "BTCUSDT":
			if c.FundingFee != "-0.5" || c.FundingAmbiguous || c.NetPnl != "-0.5" {
				t.Errorf("BTC funding=%s ambig=%v net=%s", c.FundingFee, c.FundingAmbiguous, c.NetPnl)
			}
		case "XRPUSDT":
			if c.FundingFee != "0" || !c.FundingAmbiguous {
				t.Errorf("XRP %s funding=%s ambig=%v", c.PositionSide, c.FundingFee, c.FundingAmbiguous)
			}
		}
	}
}

func TestOtherCommissionAsset(t *testing.T) {
	tr := mkTrade(1, 1000, "BTCUSDT", "BUY", "BOTH", "100", "1", "0", "0.001")
	tr.CommissionAsset = "BNB"
	c := cycleToDTO(buildPositionCycles([]models.FuturesTrade{tr}, nil, nil)[0])
	if c.Commission != "0" || len(c.OtherCommissions) != 1 || c.OtherCommissions[0].Asset != "BNB" || c.NetPnl != "0" {
		t.Errorf("commission=%s others=%v net=%s", c.Commission, c.OtherCommissions, c.NetPnl)
	}
}

func TestSplitHistoryWindows(t *testing.T) {
	from := int64(0)
	to := historyWindowMs*2 + 10
	w := splitHistoryWindows(from, to)
	if len(w) != 3 {
		t.Fatalf("want 3 windows, got %d", len(w))
	}
	if w[0][1]+1 != w[1][0] || w[2][1] != to {
		t.Errorf("windows not contiguous: %v", w)
	}
	if windowIndexOf(w, historyWindowMs) != 1 || windowIndexOf(w, to+1) != -1 {
		t.Errorf("windowIndexOf wrong")
	}
	if len(splitHistoryWindows(10, 5)) != 0 {
		t.Errorf("from > to should give no windows")
	}
}

func TestFillOrderTradeSummary(t *testing.T) {
	t1 := mkTrade(1, 2000, "BTCUSDT", "SELL", "LONG", "100", "1", "5", "0.04")
	t1.QuoteQty = "100"
	t1.Maker = true
	t2 := mkTrade(2, 1000, "BTCUSDT", "SELL", "LONG", "110", "3", "15", "0.12")
	t2.QuoteQty = ""
	d := &OrderTradeDetail{Trades: []OrderTradeRow{}, Commissions: []AssetAmount{}}
	fillOrderTradeSummary(d, []models.FuturesTrade{t1, t2})
	if d.TotalQty != "4" || d.TotalQuote != "430" || d.AvgPrice != "107.5" || d.RealizedPnl != "20" {
		t.Errorf("qty=%s quote=%s avg=%s pnl=%s", d.TotalQty, d.TotalQuote, d.AvgPrice, d.RealizedPnl)
	}
	if len(d.Commissions) != 1 || d.Commissions[0].Amount != "0.16" || d.Commissions[0].Asset != "USDT" {
		t.Errorf("commissions=%v", d.Commissions)
	}
	if d.MakerCount != 1 || d.TakerCount != 1 || d.FirstTime != 1000 || d.LastTime != 2000 || len(d.Trades) != 2 {
		t.Errorf("maker=%d taker=%d first=%d last=%d n=%d", d.MakerCount, d.TakerCount, d.FirstTime, d.LastTime, len(d.Trades))
	}

	empty := &OrderTradeDetail{}
	fillOrderTradeSummary(empty, nil)
	if empty.TotalQty != "0" || empty.AvgPrice != "" {
		t.Errorf("empty: qty=%s avg=%s", empty.TotalQty, empty.AvgPrice)
	}
}

func TestBuildHistoryOrderStats(t *testing.T) {
	orders := []models.Order{
		{Symbol: "BTCUSDT", ExchangeOrderID: "100", FilledQty: "0.3"},
		{Symbol: "ETHUSDT", ExchangeOrderID: "100", FilledQty: "2"},
		{Symbol: "BTCUSDT", ExchangeOrderID: "200", FilledQty: "0"},
		{Symbol: "BTCUSDT", ExchangeOrderID: "300", FilledQty: "1"},
	}
	t1 := mkTrade(1, 1000, "BTCUSDT", "SELL", "LONG", "50000", "0.1", "10.5", "0.2")
	t1.OrderID = "100"
	t2 := mkTrade(2, 2000, "BTCUSDT", "SELL", "LONG", "50100", "0.2", "-3", "0.01")
	t2.OrderID = "100"
	t2.CommissionAsset = "BNB"
	t3 := mkTrade(3, 3000, "ETHUSDT", "BUY", "LONG", "3000", "1", "0", "0.6")
	t3.OrderID = "100"
	t4 := mkTrade(4, 4000, "BTCUSDT", "BUY", "LONG", "50000", "0.5", "0", "0.1")
	t4.OrderID = "999"
	stats := buildHistoryOrderStats(orders, []models.FuturesTrade{t1, t2, t3, t4})

	if len(stats) != 2 {
		t.Fatalf("应只有 2 个订单有汇总, got %d: %+v", len(stats), stats)
	}
	btc := stats["BTCUSDT|100"]
	if btc.TradeCount != 2 || btc.TradeQty != "0.3" || btc.RealizedPnl != "7.5" || !btc.Complete {
		t.Fatalf("BTCUSDT|100 汇总不对: %+v", btc)
	}
	if len(btc.Commissions) != 2 || btc.Commissions[1].Asset != "BNB" || btc.Commissions[1].Amount != "0.01" {
		t.Fatalf("BTCUSDT|100 手续费分币种不对: %+v", btc.Commissions)
	}
	eth := stats["ETHUSDT|100"]
	if eth.TradeCount != 1 || eth.Complete || eth.RealizedPnl != "0" {
		t.Fatalf("ETHUSDT|100 应为 1 笔且不全: %+v", eth)
	}
	if _, ok := stats["BTCUSDT|300"]; ok {
		t.Fatalf("本地没成交的委托不应出现在结果里")
	}
}
