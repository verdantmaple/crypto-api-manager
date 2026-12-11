package services

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

var ordersRefreshRunning int32

const ordersRefreshTimeout = 10 * time.Second

func (dm *DataSyncManager) RefreshOrdersNow(apiKeyIDs []uint) (*ManualRefreshResult, error) {
	dm.mu.RLock()
	userID := dm.currentUserID
	dm.mu.RUnlock()
	if userID == 0 {
		return nil, fmt.Errorf("数据同步还没启动(未登录)")
	}

	keyIDs := make([]uint, 0)
	seen := make(map[uint]bool)
	if len(apiKeyIDs) > 0 {

		for _, id := range apiKeyIDs {
			if id != 0 && !seen[id] {
				seen[id] = true
				keyIDs = append(keyIDs, id)
			}
		}
	} else {

		if !atomic.CompareAndSwapInt32(&ordersRefreshRunning, 0, 1) {
			return nil, fmt.Errorf("正在刷新委托,请稍候")
		}
		defer atomic.StoreInt32(&ordersRefreshRunning, 0)

		for _, id := range append(dm.getRESTKeyIDs(), dm.getActiveWSKeyIDs()...) {
			if !seen[id] {
				seen[id] = true
				keyIDs = append(keyIDs, id)
			}
		}
	}

	start := time.Now()
	result := &ManualRefreshResult{Total: len(keyIDs), FailedNames: []string{}}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, keyID := range keyIDs {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			ok := dm.refreshOneKeyOrders(userID, id)
			mu.Lock()
			defer mu.Unlock()
			if ok {
				result.Succeeded++
			} else {
				result.Failed++
				result.FailedNames = append(result.FailedNames, dm.keyLabelForLog(id))
			}
		}(keyID)
	}
	wg.Wait()
	sort.Strings(result.FailedNames)

	result.RefreshedAt = formatBeijingTime(time.Now())
	result.ElapsedMs = time.Since(start).Milliseconds()
	dm.logRefreshResult("刷新委托", result)
	slog.Info("Orders refresh completed", "total", result.Total, "succeeded", result.Succeeded,
		"failed", result.Failed, "elapsed_ms", result.ElapsedMs)
	return result, nil
}

func (dm *DataSyncManager) RefreshOrdersAfterCancel(apiKeyIDs []uint) (*ManualRefreshResult, error) {
	need := make([]uint, 0, len(apiKeyIDs))
	skipped := 0
	dm.keyMu.RLock()
	for _, id := range apiKeyIDs {
		if id == 0 {
			continue
		}
		if hasLiveBinancePush(dm.keyStates, id) {
			skipped++
			continue
		}
		need = append(need, id)
	}
	dm.keyMu.RUnlock()

	if skipped > 0 {
		slog.Info("Skip order refresh after cancel, Binance WS will push the change", "skipped", skipped)
	}
	if len(need) == 0 {

		return &ManualRefreshResult{FailedNames: []string{}, RefreshedAt: formatBeijingTime(time.Now())}, nil
	}
	return dm.RefreshOrdersNow(need)
}

func hasLiveBinancePush(states map[uint]*KeySyncState, keyID uint) bool {
	state, ok := states[keyID]
	if !ok || state.Exchange != models.ExchangeBinance {
		return false
	}
	for id, s := range states {
		sameAccount := id == keyID || (state.GroupKey != "" && s.GroupKey == state.GroupKey)
		if !sameAccount || s.Exchange != models.ExchangeBinance || !s.SyncEnabled {
			continue
		}
		if s.ActiveMode == SyncModeWebSocket && s.IsConnected {
			return true
		}
	}
	return false
}

func (dm *DataSyncManager) refreshOneKeyOrders(userID uint, keyID uint) bool {

	dm.keyMu.RLock()
	state, exists := dm.keyStates[keyID]
	if !exists || !state.SyncEnabled {
		dm.keyMu.RUnlock()
		return false
	}
	exchange := state.Exchange
	label := state.Label
	dm.keyMu.RUnlock()

	client, err := dm.exchangeService.GetClient(keyID)
	if err != nil {
		dm.addError(string(exchange), label, "connect", err.Error())
		return false
	}

	if dm.skipIfRateLimited(client, exchange, label) {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), ordersRefreshTimeout)
	defer cancel()

	var (
		normalOrders []models.OrderInfoData
		normalOK     bool
		algoOrders   []models.OrderInfoData
		algoOK       bool
		fetchWg      sync.WaitGroup
	)

	fetchWg.Add(1)
	go func() {
		defer fetchWg.Done()
		orders, err := client.GetOpenOrders(ctx, "")
		if err != nil {
			dm.addError(string(exchange), label, "open_orders", err.Error())
			return
		}
		tagOrders(orders, exchange, keyID, label)
		normalOrders = orders
		normalOK = true
	}()

	if condClient, ok := client.(exchanges.ConditionalOrderClient); ok {
		fetchWg.Add(1)
		go func() {
			defer fetchWg.Done()
			orders, err := condClient.GetOpenConditionalOrders(ctx, "")
			if err != nil {
				dm.addError(string(exchange), label, "conditional_orders", err.Error())
				return
			}
			tagOrders(orders, exchange, keyID, label)
			for i := range orders {
				orders[i].IsAlgo = true
			}
			algoOrders = orders
			algoOK = true
		}()
	}
	fetchWg.Wait()

	if !normalOK && !algoOK {
		return false
	}

	replaceIDs := dm.accountKeyIDSet(keyID)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	if normalOK {
		cache.OpenOrders = mergeOrdersByKey(cache.OpenOrders, normalOrders, replaceIDs)
	}
	if algoOK {
		cache.OpenOrders = mergeAlgoOrdersByKey(cache.OpenOrders, algoOrders, replaceIDs)
	}
	cache.LastUpdated = time.Now()
	snapshot := snapshotCache(cache)
	dm.cacheMu.Unlock()

	dm.emitDataUpdate(snapshot)
	return true
}
