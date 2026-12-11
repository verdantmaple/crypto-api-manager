package services

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
)

const (
	feeCategoryCommission = "commission"

	feeCategoryRebate = "rebate"

	feeCategoryFunding = "funding"

	feeCategoryOther = "other"

	feePriceCacheTTL = time.Minute

	feeSummaryMaxRows = 2000000
)

func feeCategoryOf(incomeType string) string {
	switch strings.ToUpper(strings.TrimSpace(incomeType)) {
	case "COMMISSION":
		return feeCategoryCommission
	case "COMMISSION_REBATE", "REFERRAL_KICKBACK", "API_REBATE", "FEE_RETURN":
		return feeCategoryRebate
	case "FUNDING_FEE":
		return feeCategoryFunding
	default:
		return feeCategoryOther
	}
}

type FeeAmounts struct {
	Commission      string `json:"commission"`
	Rebate          string `json:"rebate"`
	NetCommission   string `json:"net_commission"`
	FundingReceived string `json:"funding_received"`
	FundingPaid     string `json:"funding_paid"`
	FundingNet      string `json:"funding_net"`

	CommissionCount int `json:"commission_count"`

	FundingCount int `json:"funding_count"`

	RebateCount int `json:"rebate_count"`
}

type FeeAssetTotal struct {
	Asset string `json:"asset"`
	FeeAmounts

	PriceUsdt string `json:"price_usdt"`
}

type FeeGroupRow struct {
	Key   string `json:"key"`
	Asset string `json:"asset"`
	FeeAmounts
}

type FeeTypeRow struct {
	IncomeType string `json:"income_type"`

	Category string `json:"category"`
	Asset    string `json:"asset"`
	Count    int    `json:"count"`
	Total    string `json:"total"`
}

type FeeUsdtEstimate struct {
	Commission    string `json:"commission"`
	Rebate        string `json:"rebate"`
	NetCommission string `json:"net_commission"`
	FundingNet    string `json:"funding_net"`

	Complete      bool     `json:"complete"`
	MissingAssets []string `json:"missing_assets"`

	OnlyUsdt bool `json:"only_usdt"`

	PriceTime int64 `json:"price_time"`
}

type FeeSummaryResult struct {
	State FuturesHistoryState `json:"state"`

	FromMs int64 `json:"from_ms"`
	ToMs   int64 `json:"to_ms"`

	CoveredFrom int64 `json:"covered_from"`
	CoveredTo   int64 `json:"covered_to"`

	StartIncomplete bool `json:"start_incomplete"`

	EndCut bool `json:"end_cut"`

	IncomeCount int             `json:"income_count"`
	Totals      []FeeAssetTotal `json:"totals"`
	Estimate    FeeUsdtEstimate `json:"estimate"`
	BySymbol    []FeeGroupRow   `json:"by_symbol"`
	ByDay       []FeeGroupRow   `json:"by_day"`
	ByType      []FeeTypeRow    `json:"by_type"`
}

func (s *FuturesHistoryService) GetFeeSummary(userID uint, apiKeyID uint, fromMs int64, toMs int64) (*FeeSummaryResult, error) {

	if fromMs <= 0 || toMs <= 0 {
		return nil, fmt.Errorf("请选择要统计的时间段")
	}
	if fromMs > toMs {
		return nil, fmt.Errorf("开始时间不能晚于结束时间")
	}
	if err := s.checkOwnership(userID, apiKeyID); err != nil {
		return nil, err
	}
	state, err := s.loadState(userID, apiKeyID)
	if err != nil {
		return nil, err
	}

	result := &FeeSummaryResult{
		State:    s.stateDTO(apiKeyID, state),
		FromMs:   fromMs,
		ToMs:     toMs,
		Totals:   []FeeAssetTotal{},
		BySymbol: []FeeGroupRow{},
		ByDay:    []FeeGroupRow{},
		ByType:   []FeeTypeRow{},
		Estimate: FeeUsdtEstimate{Complete: true, OnlyUsdt: true, MissingAssets: []string{}},
	}

	if state == nil || state.SyncedUntil == 0 {
		return result, nil
	}

	coveredFrom := fromMs
	if coveredFrom < state.SyncedFrom {
		coveredFrom = state.SyncedFrom
		result.StartIncomplete = true
	}
	coveredTo := toMs
	if coveredTo > state.SyncedUntil {
		coveredTo = state.SyncedUntil
		result.EndCut = true
	}
	if coveredFrom > coveredTo {

		return result, nil
	}
	result.CoveredFrom = coveredFrom
	result.CoveredTo = coveredTo

	db := database.GetDB()
	query := db.Model(&models.FuturesIncome{}).
		Where("user_id = ? AND api_key_id = ? AND income_time >= ? AND income_time <= ?", userID, apiKeyID, coveredFrom, coveredTo)
	var rowCount int64
	if err := query.Count(&rowCount).Error; err != nil {
		return nil, fmt.Errorf("读取本地资金流水失败: %w", err)
	}
	if rowCount > feeSummaryMaxRows {
		return nil, fmt.Errorf("这段时间的流水有 %d 条,超过一次能统计的上限 %d 条,请把时间段选短一些", rowCount, feeSummaryMaxRows)
	}
	var incomes []models.FuturesIncome
	if err := db.Where("user_id = ? AND api_key_id = ? AND income_time >= ? AND income_time <= ?", userID, apiKeyID, coveredFrom, coveredTo).
		Order("income_time ASC, id ASC").Find(&incomes).Error; err != nil {
		return nil, fmt.Errorf("读取本地资金流水失败: %w", err)
	}
	result.IncomeCount = len(incomes)

	agg := buildFeeSummary(incomes)
	result.BySymbol = agg.bySymbol
	result.ByDay = agg.byDay
	result.ByType = agg.byType

	prices := make(map[string]*big.Rat)
	var priceTime int64
	for _, asset := range agg.assetOrder {
		if asset == "USDT" {
			prices[asset] = big.NewRat(1, 1)
			continue
		}
		price, fetchedAt, ok := s.feeAssetPriceUsdt(apiKeyID, asset)
		if !ok {
			continue
		}
		prices[asset] = price
		if priceTime == 0 || fetchedAt < priceTime {
			priceTime = fetchedAt
		}
	}
	result.Totals, result.Estimate = buildFeeTotalsAndEstimate(agg, prices)
	result.Estimate.PriceTime = priceTime
	return result, nil
}

type feeAccumulator struct {
	commission      ratSum
	rebate          ratSum
	fundingReceived ratSum
	fundingPaid     ratSum
	commissionCount int
	fundingCount    int
	rebateCount     int
}

func (a *feeAccumulator) add(category string, amount *big.Rat) {
	switch category {
	case feeCategoryCommission:
		a.commission.add(amount)
		a.commissionCount++
	case feeCategoryRebate:
		a.rebate.add(amount)
		a.rebateCount++
	case feeCategoryFunding:

		if amount.Sign() >= 0 {
			a.fundingReceived.add(amount)
		} else {
			a.fundingPaid.add(amount)
		}
		a.fundingCount++
	}
}

func (a *feeAccumulator) isEmpty() bool {
	return a.commissionCount == 0 && a.fundingCount == 0 && a.rebateCount == 0
}

func (a *feeAccumulator) commissionPaid() *big.Rat {
	return new(big.Rat).Neg(a.commission.value())
}

func (a *feeAccumulator) netCommission() *big.Rat {
	return new(big.Rat).Sub(a.commissionPaid(), a.rebate.value())
}

func (a *feeAccumulator) fundingNet() *big.Rat {
	return new(big.Rat).Add(a.fundingReceived.value(), a.fundingPaid.value())
}

func (a *feeAccumulator) amounts() FeeAmounts {
	return FeeAmounts{
		Commission:      formatHistoryRat(a.commissionPaid(), 8),
		Rebate:          formatHistoryRat(a.rebate.value(), 8),
		NetCommission:   formatHistoryRat(a.netCommission(), 8),
		FundingReceived: formatHistoryRat(a.fundingReceived.value(), 8),
		FundingPaid:     formatHistoryRat(new(big.Rat).Neg(a.fundingPaid.value()), 8),
		FundingNet:      formatHistoryRat(a.fundingNet(), 8),
		CommissionCount: a.commissionCount,
		FundingCount:    a.fundingCount,
		RebateCount:     a.rebateCount,
	}
}

type feeSummaryAgg struct {
	assetOrder []string
	byAsset    map[string]*feeAccumulator
	bySymbol   []FeeGroupRow
	byDay      []FeeGroupRow
	byType     []FeeTypeRow
}

func buildFeeSummary(incomes []models.FuturesIncome) feeSummaryAgg {
	byAsset := make(map[string]*feeAccumulator)
	bySymbol := make(map[[2]string]*feeAccumulator)
	byDay := make(map[[2]string]*feeAccumulator)
	type typeAcc struct {
		count int
		total ratSum
	}
	byType := make(map[[2]string]*typeAcc)

	for i := range incomes {
		inc := &incomes[i]
		incomeType := strings.ToUpper(strings.TrimSpace(inc.IncomeType))
		asset := strings.ToUpper(strings.TrimSpace(inc.Asset))
		category := feeCategoryOf(incomeType)
		amount := parseHistoryRat(inc.Income)

		tk := [2]string{incomeType, asset}
		ta := byType[tk]
		if ta == nil {
			ta = &typeAcc{}
			byType[tk] = ta
		}
		ta.count++
		ta.total.add(amount)

		if category == feeCategoryOther {
			continue
		}

		acc := byAsset[asset]
		if acc == nil {
			acc = &feeAccumulator{}
			byAsset[asset] = acc
		}
		acc.add(category, amount)

		sk := [2]string{strings.ToUpper(strings.TrimSpace(inc.Symbol)), asset}
		sa := bySymbol[sk]
		if sa == nil {
			sa = &feeAccumulator{}
			bySymbol[sk] = sa
		}
		sa.add(category, amount)

		dk := [2]string{formatBeijingDay(inc.IncomeTime), asset}
		da := byDay[dk]
		if da == nil {
			da = &feeAccumulator{}
			byDay[dk] = da
		}
		da.add(category, amount)
	}

	agg := feeSummaryAgg{byAsset: byAsset}

	for asset := range byAsset {
		agg.assetOrder = append(agg.assetOrder, asset)
	}
	sort.Slice(agg.assetOrder, func(i, j int) bool {
		return feeAssetLess(agg.assetOrder[i], agg.assetOrder[j])
	})

	for k, a := range bySymbol {
		agg.bySymbol = append(agg.bySymbol, FeeGroupRow{Key: k[0], Asset: k[1], FeeAmounts: a.amounts()})
	}
	sort.Slice(agg.bySymbol, func(i, j int) bool {
		a, b := agg.bySymbol[i], agg.bySymbol[j]
		if a.Key != b.Key {
			if a.Key == "" || b.Key == "" {
				return b.Key == ""
			}
			return a.Key < b.Key
		}
		return feeAssetLess(a.Asset, b.Asset)
	})

	for k, a := range byDay {
		agg.byDay = append(agg.byDay, FeeGroupRow{Key: k[0], Asset: k[1], FeeAmounts: a.amounts()})
	}
	sort.Slice(agg.byDay, func(i, j int) bool {
		a, b := agg.byDay[i], agg.byDay[j]
		if a.Key != b.Key {
			return a.Key > b.Key
		}
		return feeAssetLess(a.Asset, b.Asset)
	})

	for k, a := range byType {
		agg.byType = append(agg.byType, FeeTypeRow{
			IncomeType: k[0],
			Category:   feeCategoryOf(k[0]),
			Asset:      k[1],
			Count:      a.count,
			Total:      formatHistoryRat(a.total.value(), 8),
		})
	}
	sort.Slice(agg.byType, func(i, j int) bool {
		a, b := agg.byType[i], agg.byType[j]
		ra, rb := feeCategoryRank(a.Category), feeCategoryRank(b.Category)
		if ra != rb {
			return ra < rb
		}
		if a.IncomeType != b.IncomeType {
			return a.IncomeType < b.IncomeType
		}
		return feeAssetLess(a.Asset, b.Asset)
	})
	return agg
}

func buildFeeTotalsAndEstimate(agg feeSummaryAgg, prices map[string]*big.Rat) ([]FeeAssetTotal, FeeUsdtEstimate) {
	totals := make([]FeeAssetTotal, 0, len(agg.assetOrder))
	estimate := FeeUsdtEstimate{Complete: true, OnlyUsdt: true, MissingAssets: []string{}}
	var estCommission, estRebate, estFunding ratSum

	for _, asset := range agg.assetOrder {
		acc := agg.byAsset[asset]
		row := FeeAssetTotal{Asset: asset, FeeAmounts: acc.amounts()}
		if asset != "USDT" {
			estimate.OnlyUsdt = false
		}
		price, ok := prices[asset]
		if !ok || price == nil {
			estimate.Complete = false
			estimate.MissingAssets = append(estimate.MissingAssets, asset)
		} else {
			row.PriceUsdt = formatHistoryRat(price, 8)
			estCommission.addProduct(acc.commissionPaid(), price)
			estRebate.addProduct(acc.rebate.value(), price)
			estFunding.addProduct(acc.fundingNet(), price)
		}
		totals = append(totals, row)
	}

	estimate.Commission = formatHistoryRat(estCommission.value(), 8)
	estimate.Rebate = formatHistoryRat(estRebate.value(), 8)
	estimate.NetCommission = formatHistoryRat(new(big.Rat).Sub(estCommission.value(), estRebate.value()), 8)
	estimate.FundingNet = formatHistoryRat(estFunding.value(), 8)
	return totals, estimate
}

func feeAssetLess(a, b string) bool {
	rank := func(s string) int {
		switch s {
		case "USDT":
			return 0
		case "USDC":
			return 1
		default:
			return 2
		}
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra < rb
	}
	return a < b
}

func feeCategoryRank(category string) int {
	switch category {
	case feeCategoryCommission:
		return 0
	case feeCategoryRebate:
		return 1
	case feeCategoryFunding:
		return 2
	default:
		return 3
	}
}

func formatBeijingDay(ms int64) string {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("UTC+8", 8*3600)
	}
	return time.UnixMilli(ms).In(loc).Format("2006-01-02")
}

type feePriceEntry struct {
	price     *big.Rat
	fetchedAt int64
}

var (
	feePriceMu sync.Mutex

	feePriceCache = make(map[string]feePriceEntry)
)

func (s *FuturesHistoryService) feeAssetPriceUsdt(apiKeyID uint, asset string) (*big.Rat, int64, bool) {
	now := time.Now().UnixMilli()

	feePriceMu.Lock()
	cached, hit := feePriceCache[asset]
	feePriceMu.Unlock()
	if hit && now-cached.fetchedAt < int64(feePriceCacheTTL/time.Millisecond) {
		return new(big.Rat).Set(cached.price), cached.fetchedAt, true
	}

	if s.exchangeService == nil {
		return nil, 0, false
	}
	text, err := s.exchangeService.GetPrice(apiKeyID, asset+"USDT")
	if err != nil {
		return nil, 0, false
	}
	price := parseHistoryRat(text)
	if price.Sign() <= 0 {

		return nil, 0, false
	}

	feePriceMu.Lock()
	feePriceCache[asset] = feePriceEntry{price: new(big.Rat).Set(price), fetchedAt: now}
	feePriceMu.Unlock()
	return price, now, true
}
