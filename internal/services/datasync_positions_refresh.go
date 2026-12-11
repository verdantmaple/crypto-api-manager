package services

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

var positionsRefreshRunning int32

const positionsRefreshTimeout = 10 * time.Second

func (dm *DataSyncManager) RefreshPositionsNow() (*ManualRefreshResult, error) {
	dm.mu.RLock()
	userID := dm.currentUserID
	dm.mu.RUnlock()
	if userID == 0 {
		return nil, fmt.Errorf("数据同步还没启动(未登录)")
	}

	if !atomic.CompareAndSwapInt32(&positionsRefreshRunning, 0, 1) {
		return nil, fmt.Errorf("正在刷新持仓,请稍候")
	}
	defer atomic.StoreInt32(&positionsRefreshRunning, 0)

	start := time.Now()

	keyIDs := make([]uint, 0)
	seen := make(map[uint]bool)
	for _, id := range append(dm.getRESTKeyIDs(), dm.getActiveWSKeyIDs()...) {
		if !seen[id] {
			seen[id] = true
			keyIDs = append(keyIDs, id)
		}
	}

	result := &ManualRefreshResult{Total: len(keyIDs), FailedNames: []string{}}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, keyID := range keyIDs {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			ok := dm.refreshOneKeyPositions(userID, id)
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
	dm.logRefreshResult("刷新持仓", result)
	slog.Info("Positions refresh completed", "total", result.Total, "succeeded", result.Succeeded,
		"failed", result.Failed, "elapsed_ms", result.ElapsedMs)
	return result, nil
}

func (dm *DataSyncManager) RefreshPositionsAfterClose(apiKeyIDs []uint) (*ManualRefreshResult, error) {

	need := make([]uint, 0, len(apiKeyIDs))
	skipped := 0
	seen := make(map[uint]bool)
	dm.keyMu.RLock()
	for _, id := range apiKeyIDs {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		if hasLiveBinancePush(dm.keyStates, id) {
			skipped++
			continue
		}
		need = append(need, id)
	}
	dm.keyMu.RUnlock()

	if skipped > 0 {
		slog.Info("Skip positions refresh after close, Binance WS will push the change", "skipped", skipped)
	}
	result := &ManualRefreshResult{Total: len(need), FailedNames: []string{}}
	if len(need) == 0 {
		result.RefreshedAt = formatBeijingTime(time.Now())
		return result, nil
	}

	dm.mu.RLock()
	userID := dm.currentUserID
	dm.mu.RUnlock()
	if userID == 0 {
		return nil, fmt.Errorf("数据同步还没启动(未登录)")
	}

	start := time.Now()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, keyID := range need {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			ok := dm.refreshOneKeyPositions(userID, id)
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
	dm.logRefreshResult("平仓后刷新持仓", result)
	return result, nil
}

func (dm *DataSyncManager) refreshOneKeyPositions(userID uint, keyID uint) bool {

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

	ctx, cancel := context.WithTimeout(context.Background(), positionsRefreshTimeout)
	defer cancel()
	positions, err := client.GetPositions(ctx)
	if err != nil {
		dm.addError(string(exchange), label, "positions", err.Error())
		return false
	}
	tagPositions(positions, exchange, keyID, label)

	replaceIDs := dm.accountKeyIDSet(keyID)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	cache.Positions = mergePositionsByKey(cache.Positions, positions, replaceIDs)
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()
	snapshot := snapshotCache(cache)
	dm.cacheMu.Unlock()

	dm.emitDataUpdate(snapshot)
	return true
}
