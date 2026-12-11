package services

import (
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

var manualRefreshRunning int32

const (
	manualRefreshCooldown = 30 * time.Second
)

var manualRefreshStagger = 300 * time.Millisecond

var (
	manualRefreshMu      sync.Mutex
	lastManualRefreshEnd time.Time
)

func (dm *DataSyncManager) markOrdersFull(keyID uint) {
	dm.keyMu.RLock()
	st, ok := dm.keyStates[keyID]
	group := ""
	if ok {
		group = st.GroupKey
	}
	dm.keyMu.RUnlock()
	if group == "" {
		return
	}
	dm.wsWatchMu.Lock()
	dm.ordersFullAt[group] = time.Now()
	dm.wsWatchMu.Unlock()
}

func (dm *DataSyncManager) ordersFullKnown(keyID uint) bool {
	dm.keyMu.RLock()
	st, ok := dm.keyStates[keyID]
	group := ""
	if ok {
		group = st.GroupKey
	}
	dm.keyMu.RUnlock()
	if group == "" {
		return false
	}
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	_, known := dm.ordersFullAt[group]
	return known
}

type ManualRefreshResult struct {
	Total       int      `json:"total"`
	Succeeded   int      `json:"succeeded"`
	Failed      int      `json:"failed"`
	FailedNames []string `json:"failed_names"`
	RefreshedAt string   `json:"refreshed_at"`
	ElapsedMs   int64    `json:"elapsed_ms"`

	LightCount int `json:"light_count"`
	FullCount  int `json:"full_count"`
}

func (dm *DataSyncManager) RefreshAllNow() (*ManualRefreshResult, error) {
	return dm.refreshAllNow(false)
}

func (dm *DataSyncManager) RefreshAllNowFull() (*ManualRefreshResult, error) {
	return dm.refreshAllNow(true)
}

func (dm *DataSyncManager) refreshAllNow(full bool) (*ManualRefreshResult, error) {
	dm.mu.RLock()
	userID := dm.currentUserID
	dm.mu.RUnlock()
	if userID == 0 {
		return nil, fmt.Errorf("数据同步还没启动(未登录)")
	}

	if !atomic.CompareAndSwapInt32(&manualRefreshRunning, 0, 1) {
		return nil, fmt.Errorf("正在刷新,请稍候")
	}
	defer atomic.StoreInt32(&manualRefreshRunning, 0)

	manualRefreshMu.Lock()
	sinceLast := time.Since(lastManualRefreshEnd)
	manualRefreshMu.Unlock()
	if sinceLast < manualRefreshCooldown {
		wait := int((manualRefreshCooldown - sinceLast).Seconds()) + 1
		return nil, fmt.Errorf("刚刷新过,请 %d 秒后再试(避免频繁查询被币安限频)", wait)
	}
	defer func() {
		manualRefreshMu.Lock()
		lastManualRefreshEnd = time.Now()
		manualRefreshMu.Unlock()
	}()

	start := time.Now()

	keyIDs := make([]uint, 0)
	seen := make(map[uint]bool)
	wsLive := make(map[uint]bool)
	for _, id := range dm.getActiveWSKeyIDs() {
		wsLive[id] = true
	}
	for _, id := range append(dm.getRESTKeyIDs(), dm.getActiveWSKeyIDs()...) {
		if !seen[id] {
			seen[id] = true
			keyIDs = append(keyIDs, id)
		}
	}
	sort.Slice(keyIDs, func(i, j int) bool { return keyIDs[i] < keyIDs[j] })

	scopes := make(map[uint]fetchScope, len(keyIDs))
	for _, id := range keyIDs {
		if !full && wsLive[id] && dm.ordersFullKnown(id) {
			scopes[id] = fetchScopeBalances
		} else {
			scopes[id] = fetchScopeAll
		}
	}

	result := &ManualRefreshResult{Total: len(keyIDs), FailedNames: []string{}}
	for _, id := range keyIDs {
		if scopes[id].Orders {
			result.FullCount++
		} else {
			result.LightCount++
		}
	}
	if len(keyIDs) == 0 {
		result.RefreshedAt = formatBeijingTime(time.Now())
		return result, nil
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, keyID := range keyIDs {
		wg.Add(1)
		go func(id uint, delay time.Duration) {
			defer wg.Done()
			if delay > 0 {
				time.Sleep(delay)
			}
			data := dm.fetchKeyData(id, scopes[id])

			if data == nil || !(data.positionsOK || data.spotsOK || data.futuresOK || data.fundingOK || data.ordersOK || data.algoOrdersOK) {
				mu.Lock()
				result.Failed++
				result.FailedNames = append(result.FailedNames, dm.keyLabelForLog(id))
				mu.Unlock()
				return
			}

			if scopes[id].Orders {
				dm.logFetch("手动刷新(全量)", data)
			} else {
				dm.logFetch("手动刷新(余额)", data)
			}

			dm.mergeOneKeyResultAndEmit(userID, *data)

			mu.Lock()
			result.Succeeded++
			mu.Unlock()
		}(keyID, time.Duration(i)*manualRefreshStagger)
	}
	wg.Wait()
	sort.Strings(result.FailedNames)

	result.RefreshedAt = formatBeijingTime(time.Now())
	result.ElapsedMs = time.Since(start).Milliseconds()
	slog.Info("Manual refresh completed", "total", result.Total, "succeeded", result.Succeeded,
		"failed", result.Failed, "elapsed_ms", result.ElapsedMs)
	return result, nil
}

func (dm *DataSyncManager) mergeOneKeyResultAndEmit(userID uint, r perKeyData) {
	replaceIDs := dm.accountKeyIDSet(r.keyID)

	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	if r.positionsOK {
		cache.Positions = mergePositionsByKey(cache.Positions, r.positions, replaceIDs)
	}
	if r.spotsOK {
		cache.SpotAssets = mergeSpotsByKey(cache.SpotAssets, r.spots, replaceIDs)
	}
	if r.futuresOK {
		cache.FuturesAssets = mergeFuturesByKey(cache.FuturesAssets, r.futures, replaceIDs)
	}
	if r.fundingOK {
		cache.FundingAssets = mergeFundingByKey(cache.FundingAssets, r.funding, replaceIDs)
	}
	if r.ordersOK {
		cache.OpenOrders = mergeOrdersByKey(cache.OpenOrders, r.orders, replaceIDs)
	}
	if r.algoOrdersOK {

		cache.OpenOrders = mergeAlgoOrdersByKey(cache.OpenOrders, r.algoOrders, replaceIDs)
	}
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()
	snapshot := snapshotCache(cache)
	dm.cacheMu.Unlock()

	dm.emitDataUpdate(snapshot)
}

func (dm *DataSyncManager) keyLabelForLog(keyID uint) string {
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()
	if state, ok := dm.keyStates[keyID]; ok && state.Label != "" {
		return state.Label
	}
	return fmt.Sprintf("Key#%d", keyID)
}

func formatBeijingTime(t time.Time) string {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("UTC+8", 8*3600)
	}
	return t.In(loc).Format("2006-01-02 15:04:05 -07:00")
}
