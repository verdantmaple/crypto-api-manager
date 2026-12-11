package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
	"github.com/wailsapp/wails/v3/pkg/application"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	EventFuturesHistorySyncProgress = "data:futures_history_sync_updated"

	historyMaxLookbackDays = 89

	historyDefaultLookbackDays = 7

	historySyncVersion = 2

	historyOrdersMaxRows = 5000

	historyRequestGap = 250 * time.Millisecond

	historyPageLimit = 1000

	historyMaxPagesPerWindow = 1000
)

type FuturesHistoryService struct {
	exchangeService *ExchangeService
	apiKeyService   *APIKeyService
	app             *application.App

	runningMu sync.Mutex
	running   map[uint]bool
}

func NewFuturesHistoryService(exchangeService *ExchangeService, apiKeyService *APIKeyService) *FuturesHistoryService {
	return &FuturesHistoryService{
		exchangeService: exchangeService,
		apiKeyService:   apiKeyService,
		running:         make(map[uint]bool),
	}
}

func (s *FuturesHistoryService) SetApp(app *application.App) { s.app = app }

type FuturesHistorySyncProgress struct {
	APIKeyID uint   `json:"api_key_id"`
	Stage    string `json:"stage"`
	Message  string `json:"message"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
}

type FuturesHistorySyncResult struct {
	APIKeyID      uint     `json:"api_key_id"`
	SyncedFrom    int64    `json:"synced_from"`
	SyncedUntil   int64    `json:"synced_until"`
	NewIncomes    int      `json:"new_incomes"`
	NewTrades     int      `json:"new_trades"`
	NewOrders     int      `json:"new_orders"`
	Symbols       []string `json:"symbols"`
	RequestCount  int      `json:"request_count"`
	ElapsedMs     int64    `json:"elapsed_ms"`
	SkippedReason string   `json:"skipped_reason"`
}

type FuturesHistoryState struct {
	APIKeyID         uint   `json:"api_key_id"`
	SyncedFrom       int64  `json:"synced_from"`
	SyncedUntil      int64  `json:"synced_until"`
	LastSyncAt       int64  `json:"last_sync_at"`
	LastSyncError    string `json:"last_sync_error"`
	PositionModeHint string `json:"position_mode_hint"`
	Syncing          bool   `json:"syncing"`
}

type PositionHistoryResult struct {
	State  FuturesHistoryState    `json:"state"`
	Cycles []PositionHistoryCycle `json:"cycles"`
}

type HistoryOrderListResult struct {
	State FuturesHistoryState `json:"state"`

	Orders []models.Order `json:"orders"`

	Truncated bool `json:"truncated"`

	Stats map[string]HistoryOrderStat `json:"stats"`
}

func (s *FuturesHistoryService) SyncFuturesHistory(userID uint, apiKeyID uint, lookbackDays int, minIntervalSec int, extraSymbols []string) (*FuturesHistorySyncResult, error) {
	started := time.Now()
	result := &FuturesHistorySyncResult{APIKeyID: apiKeyID, Symbols: []string{}}

	apiKey, client, hc, err := s.resolveHistoryClient(userID, apiKeyID)
	if err != nil {
		return nil, err
	}

	s.runningMu.Lock()
	if s.running[apiKeyID] {
		s.runningMu.Unlock()
		return nil, fmt.Errorf("这个账户正在同步历史数据,请稍候")
	}
	s.running[apiKeyID] = true
	s.runningMu.Unlock()
	defer func() {
		s.runningMu.Lock()
		delete(s.running, apiKeyID)
		s.runningMu.Unlock()
	}()

	state, err := s.loadOrCreateState(userID, apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("读取同步进度失败: %w", err)
	}
	if lookbackDays <= 0 {
		lookbackDays = historyDefaultLookbackDays
	}
	if lookbackDays > historyMaxLookbackDays {
		lookbackDays = historyMaxLookbackDays
	}
	nowMs := time.Now().UnixMilli()
	earliest := nowMs - int64(lookbackDays)*int64(24*time.Hour/time.Millisecond)

	coveredFrom := state.SyncedFrom
	coveredUntil := state.SyncedUntil
	if state.SyncVersion < historySyncVersion {
		coveredFrom = 0
		coveredUntil = 0
	}

	needBackfill := coveredFrom == 0 || earliest < coveredFrom
	if minIntervalSec > 0 && state.LastSyncAt > 0 && !needBackfill &&
		nowMs-state.LastSyncAt < int64(minIntervalSec)*1000 {
		result.SyncedFrom = state.SyncedFrom
		result.SyncedUntil = state.SyncedUntil
		result.SkippedReason = "刚同步过,本次跳过"
		return result, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	pacer := &historyPacer{}

	syncErr := func(e error) (*FuturesHistorySyncResult, error) {
		msg := e.Error()
		if len(msg) > 480 {
			msg = msg[:480]
		}
		_ = database.GetDB().Model(state).Update("last_sync_error", msg).Error
		s.emit(FuturesHistorySyncProgress{APIKeyID: apiKeyID, Stage: "error", Message: msg})
		runtimelog.Add(runtimelog.Error, runtimelog.ModuleREST, string(apiKey.Exchange), apiKeyDisplayName(apiKey), "历史仓位 / 历史委托同步失败: "+msg)
		return nil, e
	}

	s.emit(FuturesHistorySyncProgress{APIKeyID: apiKeyID, Stage: "positions", Message: "查询当前持仓"})
	pacer.wait(ctx)
	snapshots, err := hc.GetFuturesPositionSnapshots(ctx)
	result.RequestCount++
	if err != nil {
		return syncErr(fmt.Errorf("查询当前持仓失败: %w", err))
	}

	nowMs = time.Now().UnixMilli()

	ranges := make([][2]int64, 0, 2)
	if coveredFrom == 0 || coveredUntil == 0 {

		ranges = append(ranges, [2]int64{earliest, nowMs})
	} else {
		if earliest < coveredFrom {
			ranges = append(ranges, [2]int64{earliest, coveredFrom - 1})
		}
		if coveredUntil < nowMs {
			ranges = append(ranges, [2]int64{coveredUntil + 1, nowMs})
		}
	}

	symbolSet := make(map[string]struct{})
	for _, r := range ranges {
		incomeCount, err := s.syncIncomeRange(ctx, pacer, hc, apiKey, userID, r[0], r[1], result)
		if err != nil {
			return syncErr(err)
		}
		result.NewIncomes += incomeCount

		tradeCount, symbols, err := s.syncTradesRange(ctx, pacer, hc, apiKey, userID, r[0], r[1], result)
		if err != nil {
			return syncErr(err)
		}
		result.NewTrades += tradeCount
		for _, sym := range symbols {
			symbolSet[sym] = struct{}{}
		}

		orderSymbols, err := s.collectOrderSymbols(apiKey.ID, r[0], r[1], snapshots, extraSymbols)
		if err != nil {
			return syncErr(err)
		}
		orderCount, err := s.syncOrdersRange(ctx, pacer, client, apiKey, userID, orderSymbols, r[0], r[1], result)
		if err != nil {
			return syncErr(err)
		}
		result.NewOrders += orderCount
	}
	for sym := range symbolSet {
		result.Symbols = append(result.Symbols, sym)
	}
	sort.Strings(result.Symbols)

	newFrom := coveredFrom
	if newFrom == 0 || earliest < newFrom {
		newFrom = earliest
	}
	snapshotJSON, _ := json.Marshal(snapshots)
	updates := map[string]interface{}{
		"synced_from":        newFrom,
		"synced_until":       nowMs,
		"positions_json":     string(snapshotJSON),
		"last_sync_at":       time.Now().UnixMilli(),
		"last_sync_error":    "",
		"position_mode_hint": guessPositionMode(apiKeyID, snapshots),
		"sync_version":       historySyncVersion,
	}
	if err := database.GetDB().Model(state).Updates(updates).Error; err != nil {
		return syncErr(fmt.Errorf("保存同步进度失败: %w", err))
	}

	result.SyncedFrom = newFrom
	result.SyncedUntil = nowMs
	result.ElapsedMs = time.Since(started).Milliseconds()
	s.emit(FuturesHistorySyncProgress{
		APIKeyID: apiKeyID,
		Stage:    "done",
		Message:  fmt.Sprintf("同步完成:%d 个交易对,%d 条成交,%d 条委托,%d 次请求", len(result.Symbols), result.NewTrades, result.NewOrders, result.RequestCount),
	})
	slog.Info("futures history synced",
		"apiKeyID", apiKeyID,
		"symbols", len(result.Symbols),
		"trades", result.NewTrades,
		"incomes", result.NewIncomes,
		"requests", result.RequestCount,
		"elapsedMs", result.ElapsedMs)
	return result, nil
}

func (s *FuturesHistoryService) syncIncomeRange(ctx context.Context, pacer *historyPacer, hc exchanges.FuturesHistoryClient,
	apiKey *models.APIKey, userID uint, from, to int64, result *FuturesHistorySyncResult) (int, error) {
	total := 0
	windows := splitHistoryWindows(from, to)
	for i, w := range windows {
		s.emit(FuturesHistorySyncProgress{
			APIKeyID: apiKey.ID,
			Stage:    "income",
			Message:  fmt.Sprintf("同步资金流水 %s ~ %s", formatBeijingDate(w[0]), formatBeijingDate(w[1])),
			Done:     i,
			Total:    len(windows),
		})
		start := w[0]
		for page := 0; page < historyMaxPagesPerWindow; page++ {
			pacer.wait(ctx)
			list, err := hc.GetFuturesIncomeHistory(ctx, start, w[1], historyPageLimit)
			result.RequestCount++
			if err != nil {
				return total, wrapHistoryErr("查询资金流水失败", err)
			}
			if err := s.persistIncomes(apiKey, userID, list); err != nil {
				return total, fmt.Errorf("保存资金流水失败: %w", err)
			}
			total += len(list)
			if len(list) < historyPageLimit {
				break
			}

			lastTime := list[len(list)-1].Time
			if lastTime <= start {
				lastTime = start + 1
			}
			start = lastTime
			if start > w[1] {
				break
			}
		}
	}
	return total, nil
}

func (s *FuturesHistoryService) syncTradesRange(ctx context.Context, pacer *historyPacer, hc exchanges.FuturesHistoryClient,
	apiKey *models.APIKey, userID uint, from, to int64, result *FuturesHistorySyncResult) (int, []string, error) {

	type incomeHint struct {
		Symbol     string
		IncomeTime int64
	}
	var hints []incomeHint
	err := database.GetDB().Model(&models.FuturesIncome{}).
		Select("symbol, income_time").
		Where("api_key_id = ? AND income_time >= ? AND income_time <= ?", apiKey.ID, from, to).
		Where("income_type IN ?", []string{"COMMISSION", "REALIZED_PNL", "INSURANCE_CLEAR"}).
		Where("symbol <> ''").
		Find(&hints).Error
	if err != nil {
		return 0, nil, fmt.Errorf("读取本地资金流水失败: %w", err)
	}

	windows := splitHistoryWindows(from, to)
	firstIdx := make(map[string]int)
	lastIdx := make(map[string]int)
	for _, h := range hints {
		sym := strings.ToUpper(h.Symbol)
		idx := windowIndexOf(windows, h.IncomeTime)
		if idx < 0 {
			continue
		}
		if cur, ok := firstIdx[sym]; !ok || idx < cur {
			firstIdx[sym] = idx
		}
		if cur, ok := lastIdx[sym]; !ok || idx > cur {
			lastIdx[sym] = idx
		}
	}
	symbols := make([]string, 0, len(firstIdx))
	totalWindows := 0
	for sym := range firstIdx {
		symbols = append(symbols, sym)
		totalWindows += lastIdx[sym] - firstIdx[sym] + 1
	}
	sort.Strings(symbols)

	total := 0
	doneWindows := 0
	for _, sym := range symbols {
		for idx := firstIdx[sym]; idx <= lastIdx[sym]; idx++ {
			w := windows[idx]
			s.emit(FuturesHistorySyncProgress{
				APIKeyID: apiKey.ID,
				Stage:    "trades",
				Message:  fmt.Sprintf("同步成交 %s %s ~ %s", sym, formatBeijingDate(w[0]), formatBeijingDate(w[1])),
				Done:     doneWindows,
				Total:    totalWindows,
			})
			count, err := s.syncTradesWindow(ctx, pacer, hc, apiKey, userID, sym, w[0], w[1], result)
			if err != nil {
				return total, symbols, fmt.Errorf("%s: %w", sym, err)
			}
			total += count
			doneWindows++
		}
	}
	return total, symbols, nil
}

func (s *FuturesHistoryService) syncTradesWindow(ctx context.Context, pacer *historyPacer, hc exchanges.FuturesHistoryClient,
	apiKey *models.APIKey, userID uint, symbol string, from, to int64, result *FuturesHistorySyncResult) (int, error) {
	pacer.wait(ctx)
	list, err := hc.GetFuturesUserTrades(ctx, symbol, from, to, historyPageLimit)
	result.RequestCount++
	if err != nil {
		return 0, wrapHistoryErr("查询成交失败", err)
	}
	total := 0
	for page := 0; page < historyMaxPagesPerWindow; page++ {

		inWindow := make([]models.FuturesUserTradeData, 0, len(list))
		reachedEnd := false
		for _, t := range list {
			if t.Time > to {
				reachedEnd = true
				continue
			}
			if t.Time < from {
				continue
			}
			inWindow = append(inWindow, t)
		}
		if err := s.persistTrades(apiKey, userID, inWindow); err != nil {
			return total, fmt.Errorf("保存成交失败: %w", err)
		}
		total += len(inWindow)

		if len(list) < historyPageLimit || reachedEnd {
			break
		}

		maxID := list[0].TradeID
		for _, t := range list {
			if t.TradeID > maxID {
				maxID = t.TradeID
			}
		}
		pacer.wait(ctx)
		list, err = hc.GetFuturesUserTradesFromID(ctx, symbol, maxID+1, historyPageLimit)
		result.RequestCount++
		if err != nil {
			return total, wrapHistoryErr("查询成交失败", err)
		}
		if len(list) == 0 {
			break
		}
	}
	return total, nil
}

func (s *FuturesHistoryService) collectOrderSymbols(apiKeyID uint, from, to int64, snapshots []models.HistoryPositionSnapshot, extra []string) ([]string, error) {
	set := make(map[string]struct{})
	add := func(raw string) {
		sym := strings.ToUpper(strings.TrimSpace(raw))
		if sym != "" {
			set[sym] = struct{}{}
		}
	}

	var incomeSymbols []string
	if err := database.GetDB().Model(&models.FuturesIncome{}).
		Where("api_key_id = ? AND income_time >= ? AND income_time <= ? AND symbol <> ''", apiKeyID, from, to).
		Distinct().Pluck("symbol", &incomeSymbols).Error; err != nil {
		return nil, fmt.Errorf("读取本地资金流水失败: %w", err)
	}
	for _, sym := range incomeSymbols {
		add(sym)
	}
	for _, sn := range snapshots {
		add(sn.Symbol)
	}
	for _, sym := range extra {
		add(sym)
	}

	var openSymbols []string
	if err := database.GetDB().Model(&models.Order{}).
		Where("api_key_id = ? AND market = ? AND status IN ?", apiKeyID, "futures",
			[]string{string(models.OrderStatusNew), string(models.OrderStatusPartiallyFilled)}).
		Distinct().Pluck("symbol", &openSymbols).Error; err != nil {
		return nil, fmt.Errorf("读取本地委托失败: %w", err)
	}
	for _, sym := range openSymbols {
		add(sym)
	}

	result := make([]string, 0, len(set))
	for sym := range set {
		result = append(result, sym)
	}
	sort.Strings(result)
	return result, nil
}

func (s *FuturesHistoryService) syncOrdersRange(ctx context.Context, pacer *historyPacer, client exchanges.ExchangeClient,
	apiKey *models.APIKey, userID uint, symbols []string, from, to int64, result *FuturesHistorySyncResult) (int, error) {
	windows := splitHistoryWindows(from, to)
	total := 0
	done := 0
	totalWindows := len(symbols) * len(windows)
	for _, sym := range symbols {
		for _, w := range windows {
			s.emit(FuturesHistorySyncProgress{
				APIKeyID: apiKey.ID,
				Stage:    "orders",
				Message:  fmt.Sprintf("同步委托 %s %s ~ %s", sym, formatBeijingDate(w[0]), formatBeijingDate(w[1])),
				Done:     done,
				Total:    totalWindows,
			})
			count, err := s.syncOrdersWindow(ctx, pacer, client, apiKey, userID, sym, w[0], w[1], result, 0)
			if err != nil {
				return total, fmt.Errorf("%s: %w", sym, err)
			}
			total += count
			done++
		}
	}
	return total, nil
}

func (s *FuturesHistoryService) syncOrdersWindow(ctx context.Context, pacer *historyPacer, client exchanges.ExchangeClient,
	apiKey *models.APIKey, userID uint, symbol string, from, to int64, result *FuturesHistorySyncResult, depth int) (int, error) {
	pacer.wait(ctx)
	list, err := client.GetOrderHistory(ctx, "futures", symbol, from, to, historyPageLimit)
	result.RequestCount++
	if err != nil {
		return 0, wrapHistoryErr("查询历史委托失败", err)
	}
	if len(list) >= historyPageLimit && depth < 10 && to-from > 1 {
		mid := from + (to-from)/2
		left, err := s.syncOrdersWindow(ctx, pacer, client, apiKey, userID, symbol, from, mid, result, depth+1)
		if err != nil {
			return left, err
		}
		right, err := s.syncOrdersWindow(ctx, pacer, client, apiKey, userID, symbol, mid+1, to, result, depth+1)
		return left + right, err
	}
	if len(list) >= historyPageLimit {
		slog.Warn("history orders window still full after splitting", "apiKeyID", apiKey.ID, "symbol", symbol, "from", from, "to", to)
	}
	if len(list) == 0 {
		return 0, nil
	}
	if err := s.exchangeService.persistOrderHistoryBatch(apiKey, userID, apiKey.ID, "futures", symbol, from, to, list); err != nil {
		return 0, fmt.Errorf("保存历史委托失败: %w", err)
	}
	return len(list), nil
}

func (s *FuturesHistoryService) persistIncomes(apiKey *models.APIKey, userID uint, list []models.FuturesIncomeData) error {
	if len(list) == 0 {
		return nil
	}
	rows := make([]models.FuturesIncome, 0, len(list))
	for _, r := range list {
		tranID := strings.TrimSpace(r.TranID)
		if tranID == "" {
			continue
		}
		rows = append(rows, models.FuturesIncome{
			UserID:     userID,
			APIKeyID:   apiKey.ID,
			Exchange:   apiKey.Exchange,
			Symbol:     strings.ToUpper(r.Symbol),
			IncomeType: r.IncomeType,
			TranID:     tranID,
			Income:     r.Income,
			Asset:      r.Asset,
			Info:       truncateText(r.Info, 100),
			TradeID:    r.TradeID,
			IncomeTime: r.Time,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return database.GetDB().Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "api_key_id"}, {Name: "income_type"}, {Name: "tran_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"symbol", "income", "asset", "info", "trade_id", "income_time", "updated_at"}),
	}).CreateInBatches(rows, 200).Error
}

func (s *FuturesHistoryService) persistTrades(apiKey *models.APIKey, userID uint, list []models.FuturesUserTradeData) error {
	if len(list) == 0 {
		return nil
	}
	rows := make([]models.FuturesTrade, 0, len(list))
	for _, t := range list {
		rows = append(rows, models.FuturesTrade{
			UserID:          userID,
			APIKeyID:        apiKey.ID,
			Exchange:        apiKey.Exchange,
			Symbol:          strings.ToUpper(t.Symbol),
			TradeID:         t.TradeID,
			OrderID:         t.OrderID,
			Side:            t.Side,
			PositionSide:    t.PositionSide,
			Price:           t.Price,
			Qty:             t.Qty,
			QuoteQty:        t.QuoteQty,
			RealizedPnl:     t.RealizedPnl,
			Commission:      t.Commission,
			CommissionAsset: t.CommissionAsset,
			Maker:           t.Maker,
			TradeTime:       t.Time,
		})
	}
	return database.GetDB().Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "api_key_id"}, {Name: "symbol"}, {Name: "trade_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"order_id", "side", "position_side", "price", "qty", "quote_qty",
			"realized_pnl", "commission", "commission_asset", "maker", "trade_time", "updated_at"}),
	}).CreateInBatches(rows, 200).Error
}

func (s *FuturesHistoryService) GetPositionHistory(userID uint, apiKeyID uint) (*PositionHistoryResult, error) {
	if err := s.checkOwnership(userID, apiKeyID); err != nil {
		return nil, err
	}
	state, err := s.loadState(userID, apiKeyID)
	if err != nil {
		return nil, err
	}
	result := &PositionHistoryResult{State: s.stateDTO(apiKeyID, state), Cycles: []PositionHistoryCycle{}}
	if state == nil {
		return result, nil
	}

	builders, err := s.buildCyclesFromDB(apiKeyID, state, "")
	if err != nil {
		return nil, err
	}
	for _, b := range builders {
		result.Cycles = append(result.Cycles, cycleToDTO(b))
	}
	sort.SliceStable(result.Cycles, func(i, j int) bool {
		return result.Cycles[i].LastTradeTime > result.Cycles[j].LastTradeTime
	})
	return result, nil
}

func (s *FuturesHistoryService) GetFuturesHistoryState(userID uint, apiKeyID uint) (*FuturesHistoryState, error) {
	if err := s.checkOwnership(userID, apiKeyID); err != nil {
		return nil, err
	}
	state, err := s.loadState(userID, apiKeyID)
	if err != nil {
		return nil, err
	}
	dto := s.stateDTO(apiKeyID, state)
	return &dto, nil
}

func (s *FuturesHistoryService) buildCyclesFromDB(apiKeyID uint, state *models.FuturesHistorySyncState, symbol string) ([]*cycleBuilder, error) {
	if state.SyncedUntil == 0 {
		return []*cycleBuilder{}, nil
	}
	db := database.GetDB()

	tradeQuery := db.Where("api_key_id = ? AND trade_time <= ?", apiKeyID, state.SyncedUntil)
	fundingQuery := db.Where("api_key_id = ? AND income_type = ? AND income_time <= ?", apiKeyID, "FUNDING_FEE", state.SyncedUntil)
	if symbol != "" {
		tradeQuery = tradeQuery.Where("symbol = ?", strings.ToUpper(symbol))
		fundingQuery = fundingQuery.Where("symbol = ?", strings.ToUpper(symbol))
	}
	var trades []models.FuturesTrade
	if err := tradeQuery.Order("trade_time ASC, trade_id ASC").Find(&trades).Error; err != nil {
		return nil, fmt.Errorf("读取本地成交失败: %w", err)
	}
	var fundings []models.FuturesIncome
	if err := fundingQuery.Find(&fundings).Error; err != nil {
		return nil, fmt.Errorf("读取本地资金费失败: %w", err)
	}

	var snapshots []models.HistoryPositionSnapshot
	if strings.TrimSpace(state.PositionsJSON) != "" {
		if err := json.Unmarshal([]byte(state.PositionsJSON), &snapshots); err != nil {
			slog.Warn("parse futures history snapshot failed", "apiKeyID", apiKeyID, "err", err)
			snapshots = nil
		} else if snapshots == nil {

			snapshots = []models.HistoryPositionSnapshot{}
		}
	}
	return buildPositionCycles(trades, snapshots, fundings), nil
}

func (s *FuturesHistoryService) ListHistoryOrders(userID uint, apiKeyID uint, sinceMs int64) (*HistoryOrderListResult, error) {
	if err := s.checkOwnership(userID, apiKeyID); err != nil {
		return nil, err
	}
	state, err := s.loadState(userID, apiKeyID)
	if err != nil {
		return nil, err
	}
	query := database.GetDB().Where("user_id = ? AND api_key_id = ?", userID, apiKeyID).
		Where(
			"(market = ? OR (COALESCE(market, '') = '' AND (leverage > 0 OR reduce_only = ? OR COALESCE(position_side, '') IN ?)))",
			"futures",
			true,
			[]string{string(models.PositionSideLong), string(models.PositionSideShort)},
		)
	if sinceMs > 0 {
		query = query.Where("order_time >= ?", time.UnixMilli(sinceMs))
	}
	var orders []models.Order

	if err := query.Order("order_time DESC").Limit(historyOrdersMaxRows + 1).Find(&orders).Error; err != nil {
		return nil, fmt.Errorf("读取本地委托失败: %w", err)
	}
	result := &HistoryOrderListResult{State: s.stateDTO(apiKeyID, state), Orders: orders}
	if len(orders) > historyOrdersMaxRows {
		result.Orders = orders[:historyOrdersMaxRows]
		result.Truncated = true
	}
	if result.Orders == nil {
		result.Orders = []models.Order{}
	}

	stats, err := s.loadHistoryOrderStats(userID, apiKeyID, result.Orders)
	if err != nil {
		slog.Warn("load history order stats failed", "apiKeyID", apiKeyID, "err", err)
		stats = map[string]HistoryOrderStat{}
	}
	result.Stats = stats
	return result, nil
}

func (s *FuturesHistoryService) loadHistoryOrderStats(userID uint, apiKeyID uint, orders []models.Order) (map[string]HistoryOrderStat, error) {

	orderIDs := make([]string, 0)
	seen := make(map[string]bool)
	for _, o := range orders {
		if parseHistoryRat(o.FilledQty).Sign() <= 0 {
			continue
		}
		id := strings.TrimSpace(o.ExchangeOrderID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		orderIDs = append(orderIDs, id)
	}
	if len(orderIDs) == 0 {
		return map[string]HistoryOrderStat{}, nil
	}

	const batchSize = 500
	trades := make([]models.FuturesTrade, 0)
	for start := 0; start < len(orderIDs); start += batchSize {
		end := start + batchSize
		if end > len(orderIDs) {
			end = len(orderIDs)
		}
		var batch []models.FuturesTrade
		if err := database.GetDB().
			Where("user_id = ? AND api_key_id = ? AND order_id IN ?", userID, apiKeyID, orderIDs[start:end]).
			Find(&batch).Error; err != nil {
			return nil, err
		}
		trades = append(trades, batch...)
	}

	return buildHistoryOrderStats(orders, trades), nil
}

func (s *FuturesHistoryService) GetOrderTradeDetail(userID uint, apiKeyID uint, symbol string, orderID string) (*OrderTradeDetail, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	orderID = strings.TrimSpace(orderID)
	if symbol == "" || orderID == "" {
		return nil, fmt.Errorf("缺少交易对或订单号")
	}
	apiKey, _, hc, err := s.resolveHistoryClient(userID, apiKeyID)
	if err != nil {
		return nil, err
	}
	detail := &OrderTradeDetail{APIKeyID: apiKeyID, Symbol: symbol, OrderID: orderID, Trades: []OrderTradeRow{}, Commissions: []AssetAmount{}}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var local models.Order
	if err := database.GetDB().Where("user_id = ? AND api_key_id = ? AND exchange_order_id = ?", userID, apiKeyID, orderID).
		First(&local).Error; err == nil {
		detail.LocalOrder = &local
	}

	order, err := hc.GetFuturesOrderDetail(ctx, symbol, orderID)
	if err != nil {
		detail.OrderError = err.Error()
	} else {
		detail.Order = order
	}

	executed := new(big.Rat)
	if detail.Order != nil {
		executed = parseHistoryRat(detail.Order.ExecutedQty)
	} else if detail.LocalOrder != nil {
		executed = parseHistoryRat(detail.LocalOrder.FilledQty)
	}
	localTrades, err := loadOrderTrades(apiKeyID, symbol, orderID)
	if err != nil {
		return nil, err
	}
	localQty := new(big.Rat)
	for _, t := range localTrades {
		localQty.Add(localQty, parseHistoryRat(t.Qty))
	}

	needFetch := localQty.Cmp(executed) < 0 || (detail.Order == nil && len(localTrades) == 0)
	if needFetch {
		fetched, err := hc.GetFuturesOrderTrades(ctx, symbol, orderID)
		if err != nil {
			detail.TradeError = err.Error()
		} else {
			if err := s.persistTrades(apiKey, userID, fetched); err != nil {
				slog.Warn("persist order trades failed", "apiKeyID", apiKeyID, "orderID", orderID, "err", err)
			}
			localTrades, err = loadOrderTrades(apiKeyID, symbol, orderID)
			if err != nil {
				return nil, err
			}
			if len(localTrades) > 0 {
				detail.TradeSource = "exchange"
			}
		}
	} else if len(localTrades) > 0 {
		detail.TradeSource = "local"
	}

	fillOrderTradeSummary(detail, localTrades)
	return detail, nil
}

func loadOrderTrades(apiKeyID uint, symbol string, orderID string) ([]models.FuturesTrade, error) {
	var trades []models.FuturesTrade
	if err := database.GetDB().Where("api_key_id = ? AND symbol = ? AND order_id = ?", apiKeyID, symbol, orderID).
		Order("trade_time ASC, trade_id ASC").Find(&trades).Error; err != nil {
		return nil, fmt.Errorf("读取本地成交失败: %w", err)
	}
	return trades, nil
}

func (s *FuturesHistoryService) resolveHistoryClient(userID uint, apiKeyID uint) (*models.APIKey, exchanges.ExchangeClient, exchanges.FuturesHistoryClient, error) {
	if apiKeyID == 0 {
		return nil, nil, nil, fmt.Errorf("请先选择一个账户")
	}
	apiKey, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("API 记录不存在: %w", err)
	}
	if apiKey.UserID != userID {
		return nil, nil, nil, fmt.Errorf("没有权限使用这个 API 记录")
	}
	client, err := s.exchangeService.GetClient(apiKeyID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("创建交易所客户端失败: %w", err)
	}
	hc, ok := client.(exchanges.FuturesHistoryClient)
	if !ok {
		return nil, nil, nil, fmt.Errorf("%s 暂不支持历史仓位 / 历史委托查询(目前只支持 Binance U 本位合约)", apiKey.Exchange)
	}
	return apiKey, client, hc, nil
}

func (s *FuturesHistoryService) checkOwnership(userID uint, apiKeyID uint) error {
	if apiKeyID == 0 {
		return fmt.Errorf("请先选择一个账户")
	}
	apiKey, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return fmt.Errorf("API 记录不存在: %w", err)
	}
	if apiKey.UserID != userID {
		return fmt.Errorf("没有权限使用这个 API 记录")
	}
	return nil
}

func (s *FuturesHistoryService) loadState(userID uint, apiKeyID uint) (*models.FuturesHistorySyncState, error) {
	var state models.FuturesHistorySyncState
	err := database.GetDB().Where("user_id = ? AND api_key_id = ?", userID, apiKeyID).First(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取同步进度失败: %w", err)
	}
	return &state, nil
}

func (s *FuturesHistoryService) loadOrCreateState(userID uint, apiKeyID uint) (*models.FuturesHistorySyncState, error) {
	state, err := s.loadState(userID, apiKeyID)
	if err != nil {
		return nil, err
	}
	if state != nil {
		return state, nil
	}
	state = &models.FuturesHistorySyncState{UserID: userID, APIKeyID: apiKeyID}
	if err := database.GetDB().Create(state).Error; err != nil {
		return nil, err
	}
	return state, nil
}

func (s *FuturesHistoryService) stateDTO(apiKeyID uint, state *models.FuturesHistorySyncState) FuturesHistoryState {
	s.runningMu.Lock()
	syncing := s.running[apiKeyID]
	s.runningMu.Unlock()
	dto := FuturesHistoryState{APIKeyID: apiKeyID, Syncing: syncing}
	if state == nil {
		return dto
	}
	dto.SyncedFrom = state.SyncedFrom
	dto.SyncedUntil = state.SyncedUntil
	dto.LastSyncAt = state.LastSyncAt
	dto.LastSyncError = state.LastSyncError
	dto.PositionModeHint = state.PositionModeHint
	return dto
}

func (s *FuturesHistoryService) emit(p FuturesHistorySyncProgress) {
	if s.app == nil {
		return
	}
	s.app.Event.Emit(EventFuturesHistorySyncProgress, p)
}

func guessPositionMode(apiKeyID uint, snapshots []models.HistoryPositionSnapshot) string {
	for _, sn := range snapshots {
		if sn.PositionSide == "LONG" || sn.PositionSide == "SHORT" {
			return "hedge"
		}
		if sn.PositionSide == "BOTH" {
			return "oneway"
		}
	}
	var last models.FuturesTrade
	if err := database.GetDB().Select("position_side").Where("api_key_id = ?", apiKeyID).
		Order("trade_time DESC").First(&last).Error; err == nil {
		if last.PositionSide == "BOTH" {
			return "oneway"
		}
		if last.PositionSide == "LONG" || last.PositionSide == "SHORT" {
			return "hedge"
		}
	}
	return ""
}

func wrapHistoryErr(prefix string, err error) error {
	var rl *binance.RateLimitError
	if errors.As(err, &rl) {
		return fmt.Errorf("币安限频,已停止同步: %w", err)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func formatBeijingDate(ms int64) string {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("UTC+8", 8*3600)
	}
	return time.UnixMilli(ms).In(loc).Format("01-02")
}

func truncateText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	runes := []rune(s)
	out := ""
	for _, r := range runes {
		if len(out)+len(string(r)) > n {
			break
		}
		out += string(r)
	}
	return out
}

func apiKeyDisplayName(k *models.APIKey) string {
	if strings.TrimSpace(k.AccountName) != "" {
		return k.AccountName
	}
	return k.Label
}

type historyPacer struct {
	last time.Time
}

func (p *historyPacer) wait(ctx context.Context) {
	if !p.last.IsZero() {
		gap := time.Since(p.last)
		if gap < historyRequestGap {
			select {
			case <-time.After(historyRequestGap - gap):
			case <-ctx.Done():
			}
		}
	}
	p.last = time.Now()
}
