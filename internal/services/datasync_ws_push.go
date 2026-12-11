package services

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	pushRefreshFirstDelay = 2 * time.Second

	pushRefreshMinInterval = 30 * time.Second

	pushEmitDelay = 300 * time.Millisecond

	wsFallbackGrace = 30 * time.Second

	wsFallbackInterval = 60 * time.Second

	fullRetryDelay = 60 * time.Second

	snapshotMinInterval = 60 * time.Second

	reconcileFullEvery = 6

	reconcileFullEnabled = false

	orderRefreshTimeout = 10 * time.Second
)

type fetchScope struct {
	Spot    bool
	Funding bool
	Orders  bool
}

var (
	fetchScopeAll = fetchScope{Spot: true, Funding: true, Orders: true}

	fetchScopeBalances = fetchScope{Spot: true, Funding: true}

	fetchScopeFuturesWithOrders = fetchScope{Orders: true}

	fetchScopeFutures = fetchScope{}
)

func pushRefreshDelay(now, last time.Time) time.Duration {
	if last.IsZero() {
		return pushRefreshFirstDelay
	}
	wait := last.Add(pushRefreshMinInterval).Sub(now)
	if wait < pushRefreshFirstDelay {
		return pushRefreshFirstDelay
	}
	return wait
}

func fallbackPollDue(now, since, last time.Time) bool {
	if now.Sub(since) < wsFallbackGrace {
		return false
	}
	return last.IsZero() || now.Sub(last) >= wsFallbackInterval
}

func applyPushPositions(existing []models.Position, pushed []models.AccountPushPosition, accountIDs map[uint]bool,
	exchange models.Exchange, keyID uint, label string) []models.Position {

	hedgeSymbols := make(map[string]bool)
	for _, p := range pushed {
		if p.PositionSide == "LONG" || p.PositionSide == "SHORT" {
			hedgeSymbols[p.Symbol] = true
		}
	}

	result := make([]models.Position, len(existing))
	copy(result, existing)

	for _, p := range pushed {
		if p.PositionSide != "LONG" && p.PositionSide != "SHORT" && hedgeSymbols[p.Symbol] {
			continue
		}
		amount := safeParseFloat(p.Amount)

		oneWay := p.PositionSide != "LONG" && p.PositionSide != "SHORT"
		side := models.PositionSideLong
		if p.PositionSide == "SHORT" || (oneWay && amount < 0) {
			side = models.PositionSideShort
		}

		kept := make([]models.Position, 0, len(result)+1)
		var old *models.Position
		for i := range result {
			item := result[i]
			same := accountIDs[item.APIKeyID] && item.Symbol == p.Symbol && (oneWay || item.Side == side)
			if same {
				old = &item
				continue
			}
			kept = append(kept, item)
		}
		result = kept

		if amount == 0 {
			continue
		}

		updated := models.Position{Exchange: exchange, APIKeyID: keyID, APIKeyLabel: label, Symbol: p.Symbol}
		if old != nil {
			updated = *old
			if old.Side != side {
				updated.LiqPrice = ""
			}
		}
		updated.Side = side
		updated.Size = p.Amount
		updated.EntryPrice = p.EntryPrice
		updated.UnrealizedPnL = p.UnrealizedPnL
		updated.MarginType = p.MarginType
		if updated.MarkPrice != "" {
			recalculatePositionPnl(&updated)
		}
		result = append(result, updated)
	}
	return result
}

func applyPushBalances(existing []models.FuturesAsset, pushed []models.AccountPushBalance, accountIDs map[uint]bool,
	exchange models.Exchange, keyID uint, label string) []models.FuturesAsset {

	result := make([]models.FuturesAsset, len(existing))
	copy(result, existing)

	for _, b := range pushed {
		kept := make([]models.FuturesAsset, 0, len(result)+1)
		var old *models.FuturesAsset
		for i := range result {
			item := result[i]
			if accountIDs[item.APIKeyID] && strings.EqualFold(item.Asset, b.Asset) {
				old = &item
				continue
			}
			kept = append(kept, item)
		}
		result = kept

		wallet := safeParseFloat(b.WalletBalance)
		if wallet == 0 {
			continue
		}

		updated := models.FuturesAsset{Exchange: exchange, APIKeyID: keyID, APIKeyLabel: label, Asset: b.Asset}
		oldWallet, oldAvailable := 0.0, 0.0
		if old != nil {
			updated = *old
			oldWallet = safeParseFloat(old.WalletBalance)
			oldAvailable = safeParseFloat(old.AvailableBalance)
		}
		available := oldAvailable + wallet - oldWallet
		if available < 0 {
			available = 0
		}
		equity := wallet + safeParseFloat(updated.UnrealizedProfit)
		updated.WalletBalance = b.WalletBalance
		updated.MarginBalance = formatPushFloat(equity)
		updated.TotalEquity = formatPushFloat(equity)
		updated.AvailableBalance = formatPushFloat(available)
		updated.UsedMargin = formatPushFloat(wallet - available)
		result = append(result, updated)
	}
	return result
}

func mergeSymbolOrders(existing, incoming []models.OrderInfoData, accountIDs map[uint]bool, symbol string, isAlgo bool) []models.OrderInfoData {
	result := make([]models.OrderInfoData, 0, len(existing)+len(incoming))
	for _, o := range existing {
		if accountIDs[o.APIKeyID] && o.Symbol == symbol && o.IsAlgo == isAlgo && (isAlgo || o.Market == "futures") {
			continue
		}
		result = append(result, o)
	}
	return append(result, incoming...)
}

func (dm *DataSyncManager) handleAccountPush(userID, keyID uint, exchange models.Exchange, label string, push models.AccountPush) {
	accountIDs := dm.accountKeyIDSet(keyID)

	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	logLines := describePush(cache, push, accountIDs)
	cache.Positions = applyPushPositions(cache.Positions, push.Positions, accountIDs, exchange, keyID, label)
	cache.FuturesAssets = applyPushBalances(cache.FuturesAssets, push.Balances, accountIDs, exchange, keyID, label)
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()
	dm.cacheMu.Unlock()

	account := dm.accountName(keyID)
	for _, line := range logLines {
		runtimelog.Add(runtimelog.Info, runtimelog.ModulePush, string(exchange), account, line)
	}

	dm.scheduleEmit(userID)
	dm.schedulePushRefresh(userID, keyID)
}

func (dm *DataSyncManager) scheduleEmit(userID uint) {
	dm.wsWatchMu.Lock()
	if dm.pushEmitPending {
		dm.wsWatchMu.Unlock()
		return
	}
	dm.pushEmitPending = true
	dm.wsWatchMu.Unlock()

	time.AfterFunc(pushEmitDelay, func() {
		dm.wsWatchMu.Lock()
		dm.pushEmitPending = false
		dm.wsWatchMu.Unlock()
		dm.emitCachedData(userID)
	})
}

func (dm *DataSyncManager) schedulePushRefresh(userID, keyID uint) {
	dm.wsWatchMu.Lock()
	if dm.pushRefreshPending[keyID] {
		dm.wsWatchMu.Unlock()
		return
	}
	dm.pushRefreshPending[keyID] = true
	delay := pushRefreshDelay(time.Now(), dm.pushRefreshLast[keyID])
	dm.wsWatchMu.Unlock()

	time.AfterFunc(delay, func() {
		dm.wsWatchMu.Lock()
		delete(dm.pushRefreshPending, keyID)
		dm.pushRefreshLast[keyID] = time.Now()
		dm.wsWatchMu.Unlock()
		dm.refreshKeyData(userID, keyID, fetchScopeFutures, "推送后补查")
	})
}

func (dm *DataSyncManager) handleOrderPush(userID, keyID uint, exchange models.Exchange, label string, push models.OrderPush) {
	order := push.Order
	order.Exchange = exchange
	order.APIKeyID = keyID
	order.APIKeyLabel = label
	dm.logOrderPush(keyID, order)

	if !push.Complete {
		dm.scheduleOrderRefresh(userID, keyID, order.Symbol)
		return
	}

	accountIDs := dm.accountKeyIDSet(keyID)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	cache.OpenOrders = applyOrderPush(cache.OpenOrders, order, push.Open, accountIDs)
	cache.LastUpdated = time.Now()
	dm.cacheMu.Unlock()

	dm.scheduleEmit(userID)
}

func applyOrderPush(existing []models.OrderInfoData, order models.OrderInfoData, open bool, accountIDs map[uint]bool) []models.OrderInfoData {
	result := make([]models.OrderInfoData, 0, len(existing)+1)
	var old *models.OrderInfoData
	for i := range existing {
		item := existing[i]
		same := accountIDs[item.APIKeyID] && item.Market == order.Market && item.IsAlgo == order.IsAlgo && item.OrderID == order.OrderID
		if same {
			if old == nil {
				kept := item
				old = &kept
			}
			continue
		}
		result = append(result, item)
	}

	if !open {
		return result
	}
	if old != nil {
		if order.UpdatedTime > 0 && old.UpdatedTime > order.UpdatedTime {
			return append(result, *old)
		}
		if old.CreatedTime > 0 {
			order.CreatedTime = old.CreatedTime
		}
		if order.Leverage == 0 {
			order.Leverage = old.Leverage
		}
	}
	return append(result, order)
}

func (dm *DataSyncManager) scheduleOrderRefresh(userID, keyID uint, symbol string) {
	if symbol == "" {
		dm.markFullRetry(keyID)
		return
	}
	dm.wsWatchMu.Lock()
	symbols := dm.orderPushSymbols[keyID]
	if symbols != nil {
		symbols[symbol] = true
		dm.wsWatchMu.Unlock()
		return
	}
	dm.orderPushSymbols[keyID] = map[string]bool{symbol: true}
	dm.wsWatchMu.Unlock()

	time.AfterFunc(wsRefreshDebounce, func() {
		dm.wsWatchMu.Lock()
		pending := dm.orderPushSymbols[keyID]
		delete(dm.orderPushSymbols, keyID)
		dm.wsWatchMu.Unlock()
		for s := range pending {
			dm.refreshSymbolOrders(userID, keyID, s)
		}
	})
}

func (dm *DataSyncManager) refreshSymbolOrders(userID, keyID uint, symbol string) {
	dm.keyMu.RLock()
	state, exists := dm.keyStates[keyID]
	if !exists || !state.SyncEnabled {
		dm.keyMu.RUnlock()
		return
	}
	exchange, label := state.Exchange, state.Label
	dm.keyMu.RUnlock()

	client, err := dm.exchangeService.GetClient(keyID)
	if err != nil {
		dm.addError(string(exchange), label, "connect", err.Error())
		dm.markFullRetry(keyID)
		return
	}
	if dm.skipIfRateLimited(client, exchange, label) {
		dm.markFullRetry(keyID)
		return
	}
	futuresClient, okFutures := client.(exchanges.FuturesOpenOrdersClient)
	condClient, okCond := client.(exchanges.ConditionalOrderClient)
	if !okFutures || !okCond {
		dm.markFullRetry(keyID)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), orderRefreshTimeout)
	defer cancel()
	started := time.Now()
	ctx, stats := runtimelog.WithStats(ctx)

	var (
		normal, algo       []models.OrderInfoData
		normalErr, algoErr error
		wg                 sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		normal, normalErr = futuresClient.GetFuturesOpenOrders(ctx, symbol)
	}()
	go func() {
		defer wg.Done()
		algo, algoErr = condClient.GetOpenConditionalOrders(ctx, symbol)
	}()
	wg.Wait()

	requests, failures := stats.Counts()
	logFetchLine("委托补查 "+symbol, exchange, dm.accountName(keyID), requests, failures, time.Since(started))

	if normalErr != nil {
		dm.addError(string(exchange), label, "open_orders", normalErr.Error())
	}
	if algoErr != nil {
		dm.addError(string(exchange), label, "conditional_orders", algoErr.Error())
	}
	if normalErr != nil || algoErr != nil {
		dm.markFullRetry(keyID)
	}

	tagOrders(normal, exchange, keyID, label)
	tagOrders(algo, exchange, keyID, label)
	for i := range algo {
		algo[i].IsAlgo = true
	}

	accountIDs := dm.accountKeyIDSet(keyID)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	if normalErr == nil {
		cache.OpenOrders = mergeSymbolOrders(cache.OpenOrders, normal, accountIDs, symbol, false)
	}
	if algoErr == nil {
		cache.OpenOrders = mergeSymbolOrders(cache.OpenOrders, algo, accountIDs, symbol, true)
	}
	cache.LastUpdated = time.Now()
	dm.cacheMu.Unlock()

	dm.scheduleEmit(userID)
}

func (dm *DataSyncManager) skipIfRateLimited(client exchanges.ExchangeClient, exchange models.Exchange, label string) bool {
	aware, ok := client.(exchanges.RateLimitAware)
	if !ok {
		return false
	}
	until, reason, limited := aware.RateLimitedUntil()
	if !limited {
		return false
	}
	dm.wsWatchMu.Lock()
	notify := until.Sub(dm.rateLimitNotified) > 5*time.Second
	if notify {
		dm.rateLimitNotified = until
	}
	dm.wsWatchMu.Unlock()
	if notify {
		slog.Warn("Data sync paused by exchange rate limit", "exchange", exchange, "until", until)
		dm.addError(string(exchange), label, "rate_limited", reason)
	}
	return true
}

func (dm *DataSyncManager) markFullRetry(keyID uint) {
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	if _, ok := dm.fullRetryAt[keyID]; !ok {
		dm.fullRetryAt[keyID] = time.Now().Add(fullRetryDelay)
	}
}

func (dm *DataSyncManager) takeFullRetry(keyID uint, now time.Time) bool {
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	at, ok := dm.fullRetryAt[keyID]
	if !ok || now.Before(at) {
		return false
	}
	delete(dm.fullRetryAt, keyID)
	dm.snapshotLast[keyID] = now
	return true
}

func (dm *DataSyncManager) noteConnected(keyID uint, client exchanges.WSExchangeClient, now time.Time) {
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	dm.snapshotLast[keyID] = now
	if counter, ok := client.(exchanges.ConnectionCounter); ok {
		dm.wsConnectSeen[keyID] = counter.ConnectCount()
	}
}

func (dm *DataSyncManager) takeReconnected(keyID uint, client exchanges.WSExchangeClient) bool {
	counter, ok := client.(exchanges.ConnectionCounter)
	if !ok {
		return false
	}
	count := counter.ConnectCount()
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	seen, known := dm.wsConnectSeen[keyID]
	dm.wsConnectSeen[keyID] = count
	return known && count != seen
}

func (dm *DataSyncManager) takeSnapshotSlot(keyID uint, now time.Time) bool {
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	last, ok := dm.snapshotLast[keyID]
	if !ok || now.Sub(last) >= snapshotMinInterval {
		dm.snapshotLast[keyID] = now
		return true
	}
	if _, waiting := dm.fullRetryAt[keyID]; !waiting {
		dm.fullRetryAt[keyID] = last.Add(snapshotMinInterval)
	}
	return false
}

func (dm *DataSyncManager) filterScheduledPoll(keyIDs []uint, now time.Time) []uint {

	groups := make(map[uint]string)
	dm.keyMu.RLock()
	for _, id := range keyIDs {
		state, ok := dm.keyStates[id]
		if !ok {
			continue
		}
		if _, hasWS := groupWSPrimary(dm.keyStates, state.GroupKey); hasWS {
			groups[id] = state.GroupKey
		}
	}
	dm.keyMu.RUnlock()

	result := make([]uint, 0, len(keyIDs))
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	for _, id := range keyIDs {
		group, hasWS := groups[id]
		if !hasWS {
			result = append(result, id)
			continue
		}
		since, known := dm.fallbackSince[group]
		if !known {
			dm.fallbackSince[group] = now
			continue
		}
		if !fallbackPollDue(now, since, dm.fallbackLast[group]) {
			continue
		}
		dm.fallbackLast[group] = now
		result = append(result, id)
	}
	return result
}

func (dm *DataSyncManager) checkSupervisedRateLimit(keyID uint) (limitedNow, limitLifted bool) {
	client, err := dm.exchangeService.GetClient(keyID)
	if err == nil {
		if aware, ok := client.(exchanges.RateLimitAware); ok {
			_, _, limitedNow = aware.RateLimitedUntil()
		}
	}
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	limitLifted = dm.wsRateLimited[keyID] && !limitedNow
	if limitedNow {
		dm.wsRateLimited[keyID] = true
	} else {
		delete(dm.wsRateLimited, keyID)
	}
	if limitLifted {
		delete(dm.wsFailCount, keyID)
	}
	return limitedNow, limitLifted
}

func (dm *DataSyncManager) updateFallbackClock(keyID uint, connected, limitLifted bool, now time.Time) {
	dm.keyMu.RLock()
	state, ok := dm.keyStates[keyID]
	group := ""
	if ok {
		group = state.GroupKey
	}
	dm.keyMu.RUnlock()
	if !ok {
		return
	}
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	if connected {
		delete(dm.fallbackSince, group)
		delete(dm.fallbackLast, group)
	} else if limitLifted {
		dm.fallbackSince[group] = now
	}
}

func formatPushFloat(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e8)/1e8, 'f', -1, 64)
}
