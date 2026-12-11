package services

import (
	"math/big"
	"testing"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
)

func mkIncome(tran string, ts int64, symbol, incomeType, income, asset string) models.FuturesIncome {
	return models.FuturesIncome{
		UserID:     1,
		APIKeyID:   1,
		Exchange:   models.ExchangeBinance,
		Symbol:     symbol,
		IncomeType: incomeType,
		TranID:     tran,
		Income:     income,
		Asset:      asset,
		IncomeTime: ts,
	}
}

func bjMs(t *testing.T, text string) int64 {
	t.Helper()
	loc := time.FixedZone("UTC+8", 8*3600)
	tm, err := time.ParseInLocation("2006-01-02 15:04:05", text, loc)
	if err != nil {
		t.Fatal(err)
	}
	return tm.UnixMilli()
}

func findAssetTotal(t *testing.T, totals []FeeAssetTotal, asset string) FeeAssetTotal {
	t.Helper()
	for _, r := range totals {
		if r.Asset == asset {
			return r
		}
	}
	t.Fatalf("asset %s not found in totals %+v", asset, totals)
	return FeeAssetTotal{}
}

func TestBuildFeeSummaryCategoriesAndSigns(t *testing.T) {
	ts := bjMs(t, "2026-12-05 10:00:00")
	incomes := []models.FuturesIncome{
		mkIncome("1", ts, "BTCUSDT", "COMMISSION", "-0.1", "USDT"),
		mkIncome("2", ts, "BTCUSDT", "COMMISSION", "-0.2", "USDT"),
		mkIncome("3", ts, "ETHUSDT", "COMMISSION", "-0.001", "BNB"),
		mkIncome("4", ts, "BTCUSDT", "COMMISSION_REBATE", "0.05", "USDT"),
		mkIncome("5", ts, "", "REFERRAL_KICKBACK", "0.01", "USDT"),
		mkIncome("6", ts, "BTCUSDT", "FUNDING_FEE", "1.5", "USDT"),
		mkIncome("7", ts, "ETHUSDT", "FUNDING_FEE", "-0.7", "USDT"),
		mkIncome("8", ts, "BTCUSDT", "REALIZED_PNL", "100", "USDT"),
		mkIncome("9", ts, "", "TRANSFER", "500", "USDT"),
	}
	agg := buildFeeSummary(incomes)
	totals, est := buildFeeTotalsAndEstimate(agg, map[string]*big.Rat{"USDT": big.NewRat(1, 1), "BNB": big.NewRat(600, 1)})

	if len(totals) != 2 || totals[0].Asset != "USDT" || totals[1].Asset != "BNB" {
		t.Fatalf("asset order wrong: %+v", totals)
	}
	usdt := findAssetTotal(t, totals, "USDT")
	if usdt.Commission != "0.3" || usdt.CommissionCount != 2 {
		t.Fatalf("usdt commission = %s count=%d, want 0.3 / 2", usdt.Commission, usdt.CommissionCount)
	}
	if usdt.Rebate != "0.06" || usdt.RebateCount != 2 {
		t.Fatalf("usdt rebate = %s count=%d, want 0.06 / 2", usdt.Rebate, usdt.RebateCount)
	}
	if usdt.NetCommission != "0.24" {
		t.Fatalf("usdt net commission = %s, want 0.24", usdt.NetCommission)
	}
	if usdt.FundingReceived != "1.5" || usdt.FundingPaid != "0.7" || usdt.FundingNet != "0.8" || usdt.FundingCount != 2 {
		t.Fatalf("usdt funding wrong: %+v", usdt.FeeAmounts)
	}
	bnb := findAssetTotal(t, totals, "BNB")
	if bnb.Commission != "0.001" || bnb.FundingNet != "0" || bnb.PriceUsdt != "600" {
		t.Fatalf("bnb wrong: %+v", bnb)
	}

	if !est.Complete || est.OnlyUsdt {
		t.Fatalf("estimate flags wrong: %+v", est)
	}
	if est.Commission != "0.9" || est.Rebate != "0.06" || est.NetCommission != "0.84" || est.FundingNet != "0.8" {
		t.Fatalf("estimate wrong: %+v", est)
	}

	if len(agg.byType) != 7 {
		t.Fatalf("by type rows = %d, want 7: %+v", len(agg.byType), agg.byType)
	}
	if agg.byType[0].Category != feeCategoryCommission || agg.byType[len(agg.byType)-1].Category != feeCategoryOther {
		t.Fatalf("by type order wrong: %+v", agg.byType)
	}

	if len(agg.bySymbol) != 4 || agg.bySymbol[len(agg.bySymbol)-1].Key != "" {
		t.Fatalf("by symbol wrong: %+v", agg.bySymbol)
	}
	if agg.bySymbol[0].Key != "BTCUSDT" || agg.bySymbol[0].Commission != "0.3" || agg.bySymbol[0].FundingNet != "1.5" {
		t.Fatalf("BTCUSDT row wrong: %+v", agg.bySymbol[0])
	}
}

func TestBuildFeeSummaryEstimateMissingPrice(t *testing.T) {
	ts := bjMs(t, "2026-12-05 10:00:00")
	agg := buildFeeSummary([]models.FuturesIncome{
		mkIncome("1", ts, "BTCUSDT", "COMMISSION", "-1", "USDT"),
		mkIncome("2", ts, "BTCUSDT", "COMMISSION", "-0.01", "BNB"),
	})
	totals, est := buildFeeTotalsAndEstimate(agg, map[string]*big.Rat{"USDT": big.NewRat(1, 1)})
	if est.Complete || len(est.MissingAssets) != 1 || est.MissingAssets[0] != "BNB" {
		t.Fatalf("estimate should be incomplete with BNB missing: %+v", est)
	}
	if est.Commission != "1" {
		t.Fatalf("estimate commission = %s, want 1 (BNB not added)", est.Commission)
	}
	if findAssetTotal(t, totals, "BNB").PriceUsdt != "" {
		t.Fatalf("BNB price should be empty")
	}
}

func TestBuildFeeSummaryOnlyUsdt(t *testing.T) {
	ts := bjMs(t, "2026-12-05 10:00:00")
	agg := buildFeeSummary([]models.FuturesIncome{mkIncome("1", ts, "BTCUSDT", "COMMISSION", "-1", "USDT")})
	_, est := buildFeeTotalsAndEstimate(agg, map[string]*big.Rat{"USDT": big.NewRat(1, 1)})
	if !est.OnlyUsdt || !est.Complete {
		t.Fatalf("estimate flags wrong: %+v", est)
	}
}

func TestBuildFeeSummaryBeijingDayBoundary(t *testing.T) {
	before := bjMs(t, "2026-12-06 23:59:59") + 999
	after := bjMs(t, "2026-12-07 00:00:00")
	agg := buildFeeSummary([]models.FuturesIncome{
		mkIncome("1", before, "BTCUSDT", "COMMISSION", "-1", "USDT"),
		mkIncome("2", after, "BTCUSDT", "COMMISSION", "-2", "USDT"),
	})
	if len(agg.byDay) != 2 {
		t.Fatalf("by day rows = %d, want 2", len(agg.byDay))
	}

	if agg.byDay[0].Key != "2026-12-07" || agg.byDay[0].Commission != "2" {
		t.Fatalf("day 0 wrong: %+v", agg.byDay[0])
	}
	if agg.byDay[1].Key != "2026-12-06" || agg.byDay[1].Commission != "1" {
		t.Fatalf("day 1 wrong: %+v", agg.byDay[1])
	}
}

func TestGetFeeSummaryCoveredRange(t *testing.T) {
	apiKeyService := newUsageEnv(t)
	db := database.GetDB()
	if err := db.Create(&models.APIKey{UserID: 1, Label: "A", AccountName: "A", Exchange: models.ExchangeBinance}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewFuturesHistoryService(nil, apiKeyService)

	syncedFrom := bjMs(t, "2026-12-01 00:00:00")
	syncedUntil := bjMs(t, "2026-12-05 00:00:00")

	res, err := svc.GetFeeSummary(1, 1, syncedFrom, syncedUntil)
	if err != nil {
		t.Fatal(err)
	}
	if res.CoveredFrom != 0 || len(res.Totals) != 0 {
		t.Fatalf("never synced should be empty: %+v", res)
	}

	if err := db.Create(&models.FuturesHistorySyncState{UserID: 1, APIKeyID: 1, SyncedFrom: syncedFrom, SyncedUntil: syncedUntil, LastSyncAt: syncedUntil}).Error; err != nil {
		t.Fatal(err)
	}
	incomes := []models.FuturesIncome{
		mkIncome("1", syncedFrom-1, "BTCUSDT", "COMMISSION", "-100", "USDT"),
		mkIncome("2", syncedFrom, "BTCUSDT", "COMMISSION", "-1", "USDT"),
		mkIncome("3", syncedUntil, "BTCUSDT", "COMMISSION", "-2", "USDT"),
		mkIncome("4", syncedUntil+1, "BTCUSDT", "COMMISSION", "-200", "USDT"),
	}
	if err := db.Create(&incomes).Error; err != nil {
		t.Fatal(err)
	}

	other := mkIncome("x", syncedFrom+10, "BTCUSDT", "COMMISSION", "-999", "USDT")
	other.UserID, other.APIKeyID = 2, 2
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	res, err = svc.GetFeeSummary(1, 1, syncedFrom-10*24*3600*1000, syncedUntil+3600*1000)
	if err != nil {
		t.Fatal(err)
	}
	if !res.StartIncomplete || !res.EndCut {
		t.Fatalf("flags wrong: start=%v end=%v", res.StartIncomplete, res.EndCut)
	}
	if res.CoveredFrom != syncedFrom || res.CoveredTo != syncedUntil {
		t.Fatalf("covered range wrong: %d ~ %d", res.CoveredFrom, res.CoveredTo)
	}
	usdt := findAssetTotal(t, res.Totals, "USDT")
	if usdt.Commission != "3" || res.IncomeCount != 2 {
		t.Fatalf("commission = %s count=%d, want 3 / 2", usdt.Commission, res.IncomeCount)
	}
	if !res.Estimate.OnlyUsdt || res.Estimate.Commission != "3" {
		t.Fatalf("estimate wrong: %+v", res.Estimate)
	}

	res, err = svc.GetFeeSummary(1, 1, syncedFrom, syncedFrom+1000)
	if err != nil {
		t.Fatal(err)
	}
	if res.StartIncomplete || res.EndCut || findAssetTotal(t, res.Totals, "USDT").Commission != "1" {
		t.Fatalf("inside range wrong: %+v", res)
	}

	if _, err := svc.GetFeeSummary(1, 1, syncedUntil, syncedFrom); err == nil {
		t.Fatalf("from > to should fail")
	}

	if _, err := svc.GetFeeSummary(2, 1, syncedFrom, syncedUntil); err == nil {
		t.Fatalf("other user should be rejected")
	}
}
