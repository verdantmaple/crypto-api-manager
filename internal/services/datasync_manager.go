package services

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	EventPositionsUpdated       = "data:positions_updated"
	EventSpotBalancesUpdated    = "data:spot_balances_updated"
	EventFuturesBalancesUpdated = "data:futures_balances_updated"
	EventFundingBalancesUpdated = "data:funding_balances_updated"
	EventAssetSummariesUpdated  = "data:asset_summaries_updated"
	EventOpenOrdersUpdated      = "data:open_orders_updated"
	EventSyncError              = "data:sync_error"
	EventSyncStatus             = "data:sync_status"
	EventKeySyncStates          = "data:key_sync_states"
)

type SyncMode string

const (
	SyncModeREST      SyncMode = "rest"
	SyncModeWebSocket SyncMode = "websocket"
	SyncModeFallback  SyncMode = "fallback"
)

type KeySyncState struct {
	APIKeyID       uint            `json:"api_key_id"`
	Label          string          `json:"label"`
	Exchange       models.Exchange `json:"exchange"`
	ConfiguredMode models.APIMode  `json:"configured_mode"`
	ActiveMode     SyncMode        `json:"active_mode"`
	SyncEnabled    bool            `json:"sync_enabled"`
	IsConnected    bool            `json:"is_connected"`
	LastSyncTime   string          `json:"last_sync_time"`
	FallbackCount  int             `json:"fallback_count"`
	ErrorMsg       string          `json:"error_msg"`

	GroupKey string `json:"group_key"`

	AccountName string `json:"account_name"`

	PushCapable bool `json:"push_capable"`
}

type SyncStatus struct {
	IsRunning       bool           `json:"is_running"`
	LastSyncTime    string         `json:"last_sync_time"`
	RestAPICount    int            `json:"rest_api_count"`
	WebSocketCount  int            `json:"ws_api_count"`
	FallbackCount   int            `json:"fallback_count"`
	ErrorCount      int            `json:"error_count"`
	IntervalSeconds int            `json:"interval_seconds"`
	KeyStates       []KeySyncState `json:"key_states"`
}

type SyncError struct {
	Exchange    string `json:"exchange"`
	APIKeyLabel string `json:"api_key_label"`
	Operation   string `json:"operation"`
	Error       string `json:"error"`
	Timestamp   string `json:"timestamp"`
}

type CachedAccountData struct {
	Positions      []models.Position            `json:"positions"`
	SpotAssets     []models.SpotAsset           `json:"spot_assets"`
	FuturesAssets  []models.FuturesAsset        `json:"futures_assets"`
	FundingAssets  []models.FundingAsset        `json:"funding_assets"`
	AssetSummaries []models.AccountAssetSummary `json:"asset_summaries"`
	OpenOrders     []models.OrderInfoData       `json:"open_orders"`
	LastUpdated    time.Time                    `json:"last_updated"`
}

type perKeyData struct {
	keyID       uint
	exchange    models.Exchange
	label       string
	positions   []models.Position
	positionsOK bool
	spots       []models.SpotAsset
	spotsOK     bool
	futures     []models.FuturesAsset
	futuresOK   bool
	funding     []models.FundingAsset
	fundingOK   bool
	orders      []models.OrderInfoData
	ordersOK    bool

	algoOrders   []models.OrderInfoData
	algoOrdersOK bool

	requests, failures int
	elapsed            time.Duration
}

type DataSyncManager struct {
	app *application.App

	timeSync        *TimeSyncService
	exchangeService *ExchangeService
	settingsService *SettingsService
	apiKeyService   *APIKeyService

	keyStates map[uint]*KeySyncState

	keySnap keySnapshot
	keyMu   sync.RWMutex

	userDataCache map[uint]*CachedAccountData
	cacheMu       sync.RWMutex

	restTicker   *time.Ticker
	restStopChan chan struct{}
	restRunning  bool

	reconTicker   *time.Ticker
	reconStopChan chan struct{}

	markPriceTicker   *time.Ticker
	markPriceStopChan chan struct{}

	markStreamMu    sync.Mutex
	markStream      *binance.MarkPriceStream
	markEmitPending bool

	wsClients map[uint]exchanges.WSExchangeClient
	wsMu      sync.RWMutex

	currentUserID uint

	recentErrors []SyncError
	errorMu      sync.RWMutex

	superviseTicker   *time.Ticker
	superviseStopChan chan struct{}

	wsWatchMu        sync.Mutex
	wsLastAttempt    map[uint]time.Time
	wsFailCount      map[uint]int
	wsDownSince      map[uint]time.Time
	wsConnecting     map[uint]bool
	wsRefreshPending map[uint]bool

	pushEmitPending    bool
	pushRefreshPending map[uint]bool
	pushRefreshLast    map[uint]time.Time
	orderPushSymbols   map[uint]map[string]bool
	fullRetryAt        map[uint]time.Time
	wsConnectSeen      map[uint]uint64
	snapshotLast       map[uint]time.Time
	wsRateLimited      map[uint]bool
	rateLimitNotified  time.Time
	fallbackSince      map[string]time.Time
	fallbackLast       map[string]time.Time

	wsSuccessor map[uint]uint

	skipConnectSnapshot map[uint]bool

	ordersFullAt map[string]time.Time

	syncStarting bool
	startGen     uint64

	mu sync.RWMutex
}

func NewDataSyncManager(
	exchangeService *ExchangeService,
	settingsService *SettingsService,
	apiKeyService *APIKeyService,
) *DataSyncManager {
	return &DataSyncManager{
		exchangeService:  exchangeService,
		settingsService:  settingsService,
		apiKeyService:    apiKeyService,
		keyStates:        make(map[uint]*KeySyncState),
		userDataCache:    make(map[uint]*CachedAccountData),
		wsClients:        make(map[uint]exchanges.WSExchangeClient),
		restStopChan:     make(chan struct{}),
		recentErrors:     make([]SyncError, 0, 50),
		wsLastAttempt:    make(map[uint]time.Time),
		wsFailCount:      make(map[uint]int),
		wsDownSince:      make(map[uint]time.Time),
		wsConnecting:     make(map[uint]bool),
		wsRefreshPending: make(map[uint]bool),

		pushRefreshPending:  make(map[uint]bool),
		pushRefreshLast:     make(map[uint]time.Time),
		orderPushSymbols:    make(map[uint]map[string]bool),
		fullRetryAt:         make(map[uint]time.Time),
		wsConnectSeen:       make(map[uint]uint64),
		snapshotLast:        make(map[uint]time.Time),
		wsRateLimited:       make(map[uint]bool),
		fallbackSince:       make(map[string]time.Time),
		fallbackLast:        make(map[string]time.Time),
		wsSuccessor:         make(map[uint]uint),
		skipConnectSnapshot: make(map[uint]bool),
		ordersFullAt:        make(map[string]time.Time),
	}
}

func (dm *DataSyncManager) SetApp(app *application.App) {
	dm.app = app
}

func (dm *DataSyncManager) StartSync(userID uint) error {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if dm.currentUserID == userID && (dm.restRunning || dm.syncStarting) {

		go dm.emitCachedData(userID)
		return nil
	}

	if dm.restRunning || dm.syncStarting {
		dm.stopAllLocked()
	}
	dm.startGen++
	gen := dm.startGen
	dm.syncStarting = false

	dm.currentUserID = userID

	settings, err := dm.settingsService.GetSettings(userID)
	if err != nil {
		return fmt.Errorf("failed to get settings: %w", err)
	}

	if dm.timeSync != nil {
		go dm.timeSync.applyAutoSyncFromSettings(userID)
	}

	restInterval := settings.RestAPIRefreshInterval
	if restInterval < 3 {
		restInterval = 3
	}

	reconInterval := settings.ReconciliationInterval
	if reconInterval < 60 {
		reconInterval = 300
	}

	slog.Info("Starting data sync",
		"userID", userID,
		"rest_interval_sec", restInterval,
		"reconciliation_interval_sec", reconInterval,
	)

	dm.cacheMu.Lock()
	if _, ok := dm.userDataCache[userID]; !ok {
		dm.userDataCache[userID] = &CachedAccountData{}
	}
	dm.cacheMu.Unlock()

	if err := dm.initKeyStates(userID); err != nil {
		return fmt.Errorf("failed to init key states: %w", err)
	}

	dm.logSyncStart(restInterval, reconInterval, settings.ProxyEnabled)

	dm.syncStarting = true
	go func() {
		time.Sleep(3 * time.Second)

		dm.mu.Lock()

		if dm.startGen != gen {
			dm.mu.Unlock()
			return
		}
		dm.syncStarting = false
		dm.startRestPolling(userID, time.Duration(restInterval)*time.Second)
		dm.startReconciliation(userID, time.Duration(reconInterval)*time.Second)
		dm.startMarkPriceTicker(userID, 5*time.Second)
		dm.mu.Unlock()

		dm.connectWebSocketClients(userID)

		dm.mu.Lock()
		if dm.startGen == gen {
			dm.startWSSupervisor(userID)
		}
		dm.mu.Unlock()
	}()

	return nil
}

func (dm *DataSyncManager) StopSync() {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	dm.startGen++
	dm.syncStarting = false
	dm.stopAllLocked()
	dm.currentUserID = 0
	slog.Info("Data sync stopped")
	runtimelog.Add(runtimelog.Info, runtimelog.ModuleSystem, "", "", "数据同步已停止")
}

func (dm *DataSyncManager) UpdateRestInterval(intervalSeconds int) {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if !dm.restRunning || dm.currentUserID == 0 {
		return
	}

	if intervalSeconds < 3 {
		intervalSeconds = 3
	}

	slog.Info("Updating REST polling interval", "seconds", intervalSeconds)
	dm.stopRestPollingLocked()
	dm.startRestPolling(dm.currentUserID, time.Duration(intervalSeconds)*time.Second)
}

func (dm *DataSyncManager) ToggleKeySync(apiKeyID uint) (*KeySyncState, error) {

	updated, err := dm.apiKeyService.ToggleSyncEnabled(apiKeyID)
	if err != nil {
		return nil, err
	}

	dm.keyMu.Lock()
	state, exists := dm.keyStates[apiKeyID]
	if !exists {
		dm.keyMu.Unlock()
		return nil, fmt.Errorf("API Key %d 不在同步列表中", apiKeyID)
	}

	state.SyncEnabled = updated.SyncEnabled
	userID := dm.currentUserID
	result := *state
	dm.keyMu.Unlock()

	if !updated.SyncEnabled {

		go dm.disconnectWSClient(apiKeyID)
		go dm.removeCachedKeyData(apiKeyID, userID)
	} else {

		dm.keyMu.RLock()
		primary, hasPrimary := groupWSPrimary(dm.keyStates, state.GroupKey)
		dm.keyMu.RUnlock()
		if hasPrimary && primary == apiKeyID {
			go dm.connectSingleWSClient(userID, apiKeyID)
		}
	}

	dm.keyMu.Lock()
	applyStandbyModes(dm.keyStates)
	dm.keyMu.Unlock()

	dm.emitSyncStatus()
	return &result, nil
}

func (dm *DataSyncManager) RefreshKeyStates() error {
	dm.mu.RLock()
	userID := dm.currentUserID
	dm.mu.RUnlock()

	if userID == 0 {
		return fmt.Errorf("no active user")
	}

	if handled, err := dm.refreshKeyStatesIncremental(userID); handled {
		return err
	}

	dm.disconnectAllWebSocketClients()

	if dm.exchangeService != nil {
		dm.exchangeService.RemoveAllClients()
	}

	if err := dm.initKeyStates(userID); err != nil {
		return err
	}

	dm.connectWebSocketClients(userID)

	dm.emitSyncStatus()
	return nil
}

func (dm *DataSyncManager) GetKeySyncStates() []KeySyncState {
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()

	result := make([]KeySyncState, 0, len(dm.keyStates))
	for _, state := range dm.keyStates {
		result = append(result, *state)
	}
	return result
}

func (dm *DataSyncManager) ForceRefresh() error {
	dm.mu.RLock()
	userID := dm.currentUserID
	dm.mu.RUnlock()

	if userID == 0 {
		return fmt.Errorf("no active user")
	}
	go dm.syncRESTKeyData(userID, false)

	go dm.reconcileWSData(userID, true)
	return nil
}

func (dm *DataSyncManager) GetCachedData(userID uint) *CachedAccountData {
	dm.cacheMu.RLock()
	defer dm.cacheMu.RUnlock()
	if data, ok := dm.userDataCache[userID]; ok {
		snapshot := snapshotCache(data)
		return &snapshot
	}
	return &CachedAccountData{}
}

func (dm *DataSyncManager) GetCachedPositions(userID uint) []models.Position {
	return dm.GetCachedData(userID).Positions
}

func (dm *DataSyncManager) GetCachedSpotAssets(userID uint) []models.SpotAsset {
	return dm.GetCachedData(userID).SpotAssets
}

func (dm *DataSyncManager) GetCachedFuturesAssets(userID uint) []models.FuturesAsset {
	return dm.GetCachedData(userID).FuturesAssets
}

func (dm *DataSyncManager) GetCachedFundingAssets(userID uint) []models.FundingAsset {
	return dm.GetCachedData(userID).FundingAssets
}

func (dm *DataSyncManager) GetCachedAssetSummaries(userID uint) []models.AccountAssetSummary {
	return dm.GetCachedData(userID).AssetSummaries
}

func (dm *DataSyncManager) GetCachedOpenOrders(userID uint) []models.OrderInfoData {
	return dm.GetCachedData(userID).OpenOrders
}

func (dm *DataSyncManager) GetSyncStatus() SyncStatus {
	dm.mu.RLock()
	running := dm.restRunning
	userID := dm.currentUserID
	dm.mu.RUnlock()

	dm.cacheMu.RLock()
	lastSync := ""
	if data, ok := dm.userDataCache[userID]; ok && !data.LastUpdated.IsZero() {
		lastSync = data.LastUpdated.Format("2006-01-02 15:04:05")
	}
	dm.cacheMu.RUnlock()

	dm.errorMu.RLock()
	errCount := len(dm.recentErrors)
	dm.errorMu.RUnlock()

	dm.keyMu.RLock()
	restCount, wsCount, fallbackCount := 0, 0, 0
	states := make([]KeySyncState, 0, len(dm.keyStates))
	for _, s := range dm.keyStates {
		states = append(states, *s)
		if !s.SyncEnabled {
			continue
		}
		switch s.ActiveMode {
		case SyncModeREST:
			restCount++
		case SyncModeWebSocket:
			wsCount++
		case SyncModeFallback:
			fallbackCount++
		}
	}
	dm.keyMu.RUnlock()

	interval := 10
	settings, _ := dm.settingsService.GetSettings(userID)
	if settings != nil {
		interval = settings.RestAPIRefreshInterval
	}

	return SyncStatus{
		IsRunning:       running,
		LastSyncTime:    lastSync,
		RestAPICount:    restCount,
		WebSocketCount:  wsCount,
		FallbackCount:   fallbackCount,
		ErrorCount:      errCount,
		IntervalSeconds: interval,
		KeyStates:       states,
	}
}

func (dm *DataSyncManager) GetRecentErrors() []SyncError {
	dm.errorMu.RLock()
	defer dm.errorMu.RUnlock()
	result := make([]SyncError, len(dm.recentErrors))
	copy(result, dm.recentErrors)
	return result
}

func (dm *DataSyncManager) initKeyStates(userID uint) error {
	apiKeys, err := dm.apiKeyService.List(userID)
	if err != nil {
		return err
	}

	_, keySnap, sigErr := loadKeySignatures(userID)
	if sigErr != nil {
		slog.Warn("load key signatures failed", "error", sigErr)
		keySnap = keySnapshot{}
	}

	dm.keyMu.Lock()
	defer dm.keyMu.Unlock()

	dm.keyStates = make(map[uint]*KeySyncState, len(apiKeys))
	dm.keySnap = keySnap

	for _, key := range apiKeys {
		if !key.IsActive {
			continue
		}

		dm.keyStates[key.ID] = newKeySyncState(key.ID, key.Label, key.AccountName, key.Exchange, key.APIMode, key.SyncEnabled)
	}

	applyStandbyModes(dm.keyStates)

	dm.wsWatchMu.Lock()
	dm.wsLastAttempt = make(map[uint]time.Time)
	dm.wsFailCount = make(map[uint]int)
	dm.wsDownSince = make(map[uint]time.Time)
	dm.wsConnecting = make(map[uint]bool)
	dm.wsRefreshPending = make(map[uint]bool)
	dm.pushRefreshPending = make(map[uint]bool)
	dm.pushRefreshLast = make(map[uint]time.Time)
	dm.orderPushSymbols = make(map[uint]map[string]bool)
	dm.fullRetryAt = make(map[uint]time.Time)
	dm.wsConnectSeen = make(map[uint]uint64)
	dm.snapshotLast = make(map[uint]time.Time)
	dm.wsRateLimited = make(map[uint]bool)
	dm.fallbackSince = make(map[string]time.Time)
	dm.fallbackLast = make(map[string]time.Time)
	dm.wsSuccessor = make(map[uint]uint)
	dm.skipConnectSnapshot = make(map[uint]bool)
	dm.ordersFullAt = make(map[string]time.Time)
	dm.wsWatchMu.Unlock()

	slog.Info("Initialized key sync states", "count", len(dm.keyStates))
	return nil
}

func (dm *DataSyncManager) getRESTKeyIDs() []uint {
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()
	return restPollKeyIDs(dm.keyStates)
}

func (dm *DataSyncManager) getActiveWSKeyIDs() []uint {
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()

	var ids []uint
	for id, state := range dm.keyStates {
		if !state.SyncEnabled {
			continue
		}
		if state.ActiveMode == SyncModeWebSocket && state.IsConnected {
			ids = append(ids, id)
		}
	}
	return ids
}

func (dm *DataSyncManager) startRestPolling(userID uint, interval time.Duration) {
	ticker := time.NewTicker(interval)
	stopChan := make(chan struct{})
	dm.restTicker = ticker
	dm.restRunning = true
	dm.restStopChan = stopChan

	go func() {

		dm.syncRESTKeyData(userID, true)

		for {
			select {
			case <-ticker.C:
				dm.syncRESTKeyData(userID, true)
			case <-stopChan:
				return
			}
		}
	}()
}

func (dm *DataSyncManager) stopRestPollingLocked() {
	if dm.restTicker != nil {
		dm.restTicker.Stop()
		dm.restTicker = nil
	}
	if dm.restRunning {
		close(dm.restStopChan)
		dm.restRunning = false
	}
}

func (dm *DataSyncManager) syncRESTKeyData(userID uint, scheduled bool) {
	restKeyIDs := dm.getRESTKeyIDs()
	if scheduled {
		restKeyIDs = dm.filterScheduledPoll(restKeyIDs, time.Now())
	}
	if len(restKeyIDs) == 0 {
		return
	}

	results := make([]perKeyData, 0, len(restKeyIDs))
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, keyID := range restKeyIDs {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			data := dm.fetchKeyData(id, fetchScopeAll)
			if data != nil {
				dm.logFetch("REST 轮询", data)
				mu.Lock()
				results = append(results, *data)
				mu.Unlock()
			}
		}(keyID)
	}

	wg.Wait()

	replaceIDs := dm.accountKeyIDSets(results)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	for _, r := range results {
		if r.positionsOK {
			cache.Positions = mergePositionsByKey(cache.Positions, r.positions, replaceIDs[r.keyID])
		}
		if r.spotsOK {
			cache.SpotAssets = mergeSpotsByKey(cache.SpotAssets, r.spots, replaceIDs[r.keyID])
		}
		if r.futuresOK {
			cache.FuturesAssets = mergeFuturesByKey(cache.FuturesAssets, r.futures, replaceIDs[r.keyID])
		}
		if r.fundingOK {
			cache.FundingAssets = mergeFundingByKey(cache.FundingAssets, r.funding, replaceIDs[r.keyID])
		}
		if r.ordersOK {
			cache.OpenOrders = mergeOrdersByKey(cache.OpenOrders, r.orders, replaceIDs[r.keyID])
		}
		if r.algoOrdersOK {
			cache.OpenOrders = mergeAlgoOrdersByKey(cache.OpenOrders, r.algoOrders, replaceIDs[r.keyID])
		}
	}
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()

	snapshot := snapshotCache(cache)
	dm.cacheMu.Unlock()

	dm.emitDataUpdate(snapshot)
}

func (dm *DataSyncManager) fetchKeyData(keyID uint, scope fetchScope) *perKeyData {
	dm.keyMu.RLock()
	state, exists := dm.keyStates[keyID]
	if !exists || !state.SyncEnabled {
		dm.keyMu.RUnlock()
		return nil
	}
	exchange := state.Exchange
	label := state.Label
	dm.keyMu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), fetchKeyDataTimeout)
	defer cancel()
	started := time.Now()
	ctx, stats := runtimelog.WithStats(ctx)

	client, err := dm.exchangeService.GetClient(keyID)
	if err != nil {
		dm.addError(string(exchange), label, "connect", err.Error())
		dm.setKeyError(keyID, fmt.Sprintf("[connect] %s", err.Error()))
		return nil
	}
	if dm.skipIfRateLimited(client, exchange, label) {
		return nil
	}

	data := &perKeyData{
		keyID:    keyID,
		exchange: exchange,
		label:    label,
	}

	var fetchWg sync.WaitGroup

	fetchWg.Add(1)
	go func() {
		defer fetchWg.Done()
		if positions, err := client.GetPositions(ctx); err != nil {
			dm.addError(string(exchange), label, "positions", err.Error())
		} else {
			tagPositions(positions, exchange, keyID, label)
			data.positions = positions
			data.positionsOK = true
		}
	}()

	if scope.Spot {
		fetchWg.Add(1)
		go func() {
			defer fetchWg.Done()
			if spots, err := client.GetBalance(ctx); err != nil {
				dm.addError(string(exchange), label, "spot_balance", err.Error())
			} else {
				tagSpotAssets(spots, exchange, keyID, label)
				data.spots = spots
				data.spotsOK = true
			}
		}()
	}

	fetchWg.Add(1)
	go func() {
		defer fetchWg.Done()
		if futures, err := client.GetFuturesBalance(ctx); err != nil {
			dm.addError(string(exchange), label, "futures_balance", err.Error())
		} else {
			tagFuturesAssets(futures, exchange, keyID, label)
			data.futures = futures
			data.futuresOK = true
		}
	}()

	if scope.Funding {
		fetchWg.Add(1)
		go func() {
			defer fetchWg.Done()
			if funding, err := client.GetFundingBalance(ctx); err != nil {
				dm.addError(string(exchange), label, "funding_balance", err.Error())
			} else {
				tagFundingAssets(funding, exchange, keyID, label)
				data.funding = funding
				data.fundingOK = true
			}
		}()
	}

	if scope.Orders {
		fetchWg.Add(1)
		go func() {
			defer fetchWg.Done()
			if orders, err := client.GetOpenOrders(ctx, ""); err != nil {
				dm.addError(string(exchange), label, "open_orders", err.Error())
			} else {
				tagOrders(orders, exchange, keyID, label)
				data.orders = orders
				data.ordersOK = true
			}
		}()
	}

	if condClient, ok := client.(exchanges.ConditionalOrderClient); ok && scope.Orders {
		fetchWg.Add(1)
		go func() {
			defer fetchWg.Done()
			if algoOrders, err := condClient.GetOpenConditionalOrders(ctx, ""); err != nil {
				dm.addError(string(exchange), label, "conditional_orders", err.Error())
			} else {
				tagOrders(algoOrders, exchange, keyID, label)

				for i := range algoOrders {
					algoOrders[i].IsAlgo = true
				}
				data.algoOrders = algoOrders
				data.algoOrdersOK = true
			}
		}()
	}

	fetchWg.Wait()
	data.requests, data.failures = stats.Counts()
	data.elapsed = time.Since(started)

	if scope.Orders && data.ordersOK {
		_, hasCond := client.(exchanges.ConditionalOrderClient)
		if !hasCond || data.algoOrdersOK {
			dm.markOrdersFull(keyID)
		}
	}

	dm.keyMu.Lock()
	if s, ok := dm.keyStates[keyID]; ok {
		s.LastSyncTime = time.Now().Format("2006-01-02 15:04:05")
		s.ErrorMsg = ""
	}
	dm.keyMu.Unlock()

	return data
}

const fetchKeyDataTimeout = 30 * time.Second

func (dm *DataSyncManager) connectWebSocketClients(userID uint) {

	dm.keyMu.RLock()
	wsKeyIDs := wsPrimaryKeyIDs(dm.keyStates)
	dm.keyMu.RUnlock()

	dm.connectWSKeyIDs(userID, wsKeyIDs, nil)
}

func (dm *DataSyncManager) connectSingleWSClient(userID uint, keyID uint) {
	dm.keyMu.RLock()
	state, exists := dm.keyStates[keyID]
	if !exists || !state.SyncEnabled {
		dm.keyMu.RUnlock()
		return
	}
	exchange := state.Exchange
	label := state.Label
	dm.keyMu.RUnlock()

	dm.wsWatchMu.Lock()
	if dm.wsConnecting[keyID] {
		dm.wsWatchMu.Unlock()
		return
	}
	dm.wsConnecting[keyID] = true
	dm.wsLastAttempt[keyID] = time.Now()
	dm.wsWatchMu.Unlock()
	defer func() {
		dm.wsWatchMu.Lock()
		delete(dm.wsConnecting, keyID)
		dm.wsWatchMu.Unlock()
	}()

	started := time.Now()
	client, err := dm.exchangeService.GetClient(keyID)
	if err != nil {
		dm.handleWSFailure(keyID, fmt.Sprintf("创建客户端失败: %s", err.Error()))
		return
	}

	wsClient, ok := client.(exchanges.WSExchangeClient)
	if !ok {
		dm.handleWSFailure(keyID, "交易所客户端不支持 WebSocket 模式")
		return
	}

	if dm.skipIfRateLimited(client, exchange, label) {
		dm.handleWSFailure(keyID, "交易所限频中,恢复后自动重连 WebSocket")
		return
	}

	if pushClient, ok := client.(exchanges.AccountPushClient); ok {
		pushClient.OnAccountPush(func(push models.AccountPush) {

			id, lbl, ok := dm.pushTarget(keyID)
			if !ok {
				return
			}
			dm.handleAccountPush(userID, id, exchange, lbl, push)
		})
	}

	if orderPushClient, ok := client.(exchanges.OrderPushClient); ok {
		orderPushClient.OnOrderPush(func(push models.OrderPush) {
			id, lbl, ok := dm.pushTarget(keyID)
			if !ok {
				return
			}
			dm.handleOrderPush(userID, id, exchange, lbl, push)
		})
	}

	isBinance := exchange == models.ExchangeBinance

	wsClient.OnPositionUpdate(func(positions []models.Position) {
		if isBinance {
			return
		}
		keyID, label, ok := dm.pushTarget(keyID)
		if !ok {
			return
		}
		tagPositions(positions, exchange, keyID, label)
		accountIDs := dm.accountKeyIDSet(keyID)
		dm.cacheMu.Lock()
		if cache, ok := dm.userDataCache[userID]; ok {
			cache.Positions = mergePositionsByKey(cache.Positions, positions, accountIDs)
			cache.LastUpdated = time.Now()
		}
		dm.cacheMu.Unlock()
		dm.emitCachedData(userID)
	})

	wsClient.OnBalanceUpdate(func(assets []models.SpotAsset) {
		keyID, label, ok := dm.pushTarget(keyID)
		if !ok {
			return
		}
		tagSpotAssets(assets, exchange, keyID, label)
		accountIDs := dm.accountKeyIDSet(keyID)
		dm.cacheMu.Lock()
		if cache, ok := dm.userDataCache[userID]; ok {
			cache.SpotAssets = mergeSpotsByKey(cache.SpotAssets, assets, accountIDs)
			cache.LastUpdated = time.Now()
		}
		dm.cacheMu.Unlock()
		dm.emitCachedData(userID)
	})

	wsClient.OnFuturesBalanceUpdate(func(assets []models.FuturesAsset) {
		if isBinance {
			return
		}
		keyID, label, ok := dm.pushTarget(keyID)
		if !ok {
			return
		}
		tagFuturesAssets(assets, exchange, keyID, label)
		accountIDs := dm.accountKeyIDSet(keyID)
		dm.cacheMu.Lock()
		if cache, ok := dm.userDataCache[userID]; ok {
			cache.FuturesAssets = mergeFuturesByKey(cache.FuturesAssets, assets, accountIDs)
			cache.LastUpdated = time.Now()
		}
		dm.cacheMu.Unlock()
		dm.emitCachedData(userID)
	})

	wsClient.OnOrderUpdate(func(order models.OrderInfoData) {
		keyID, label, ok := dm.pushTarget(keyID)
		if !ok {
			return
		}
		order.Exchange = exchange
		order.APIKeyID = keyID
		order.APIKeyLabel = label
		dm.logOrderPush(keyID, order)
		slog.Info("WS order update", "exchange", exchange, "order_id", order.OrderID, "status", order.Status, "is_algo", order.IsAlgo)

		if isBinance {
			dm.scheduleOrderRefresh(userID, keyID, order.Symbol)
			return
		}
		dm.scheduleWSRefresh(userID, keyID)
	})

	ctx, cancel := context.WithTimeout(context.Background(), wsConnectTimeout)
	defer cancel()
	if err := wsClient.Connect(ctx); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			dm.handleWSFailure(keyID, fmt.Sprintf("WebSocket 连接超时(%d 秒): %s", int(wsConnectTimeout.Seconds()), err.Error()))
		} else {
			dm.handleWSFailure(keyID, fmt.Sprintf("WebSocket 连接失败: %s", err.Error()))
		}
		return
	}

	if err := wsClient.SubscribeAccount(ctx); err != nil {
		wsClient.Close()
		dm.handleWSFailure(keyID, fmt.Sprintf("订阅账户数据失败: %s", err.Error()))
		return
	}

	dm.noteConnected(keyID, wsClient, time.Now())
	dm.wsMu.Lock()
	dm.wsClients[keyID] = wsClient
	dm.wsMu.Unlock()

	dm.keyMu.Lock()
	if s, ok := dm.keyStates[keyID]; ok {
		s.IsConnected = true
		s.ActiveMode = SyncModeWebSocket
		s.ErrorMsg = ""
	}

	applyStandbyModes(dm.keyStates)
	dm.keyMu.Unlock()

	dm.wsWatchMu.Lock()
	delete(dm.wsFailCount, keyID)
	delete(dm.wsDownSince, keyID)
	dm.wsWatchMu.Unlock()

	if dm.takeSkipConnectSnapshot(keyID) {
		runtimelog.Addf(runtimelog.Info, runtimelog.ModuleWS, string(exchange), dm.accountName(keyID),
			"只更换了推送连接,账户数据沿用缓存,不重新查询")
	} else {
		go dm.refreshKeyData(userID, keyID, fetchScopeAll, "连接后快照")
	}

	slog.Info("WebSocket connected", "exchange", exchange, "label", label)
	runtimelog.Addf(runtimelog.Success, runtimelog.ModuleWS, string(exchange), dm.accountName(keyID),
		"连接成功,耗时 %.1f 秒", time.Since(started).Seconds())
	dm.emitSyncStatus()
}

func (dm *DataSyncManager) handleWSFailure(keyID uint, errMsg string) {
	dm.keyMu.Lock()
	state, exists := dm.keyStates[keyID]
	if !exists {
		dm.keyMu.Unlock()
		return
	}

	state.ActiveMode = SyncModeFallback
	state.IsConnected = false
	state.FallbackCount++
	state.ErrorMsg = errMsg
	exchange := state.Exchange
	label := state.Label
	group := state.GroupKey

	applyStandbyModes(dm.keyStates)
	dm.keyMu.Unlock()

	dm.wsWatchMu.Lock()
	dm.wsFailCount[keyID]++
	failCount := dm.wsFailCount[keyID]

	dm.wsLastAttempt[keyID] = time.Now()
	dm.fallbackSince[group] = time.Now().Add(-wsFallbackGrace)
	dm.wsWatchMu.Unlock()

	dm.addError(string(exchange), label, "ws_fallback", errMsg)
	runtimelog.Addf(runtimelog.Error, runtimelog.ModuleWS, string(exchange), dm.accountName(keyID),
		"连接失败(第 %d 次): %s;约 %d 分钟后重试,期间改用 REST", failCount, errMsg, int(wsRetryDelay(failCount).Minutes()))
	slog.Warn("WebSocket failed, falling back to REST polling",
		"exchange", exchange, "label", label, "error", errMsg,
	)
	dm.emitSyncStatus()
}

func (dm *DataSyncManager) disconnectWSClient(keyID uint) {
	dm.wsMu.Lock()
	if client, ok := dm.wsClients[keyID]; ok {
		client.Close()
		delete(dm.wsClients, keyID)
	}
	dm.wsMu.Unlock()

	dm.keyMu.Lock()
	if state, ok := dm.keyStates[keyID]; ok {
		state.IsConnected = false
	}
	dm.keyMu.Unlock()
}

func (dm *DataSyncManager) disconnectAllWebSocketClients() {
	dm.wsMu.Lock()
	defer dm.wsMu.Unlock()
	for id, client := range dm.wsClients {
		client.Close()
		delete(dm.wsClients, id)
	}
}

func (dm *DataSyncManager) startWSSupervisor(userID uint) {
	dm.stopWSSupervisorLocked()
	ticker := time.NewTicker(wsSuperviseInterval)
	stopChan := make(chan struct{})
	dm.superviseTicker = ticker
	dm.superviseStopChan = stopChan

	go func() {
		for {
			select {
			case <-ticker.C:
				dm.superviseWS(userID)
			case <-stopChan:
				return
			}
		}
	}()
}

func (dm *DataSyncManager) stopWSSupervisorLocked() {
	if dm.superviseTicker != nil {
		dm.superviseTicker.Stop()
		dm.superviseTicker = nil
	}
	if dm.superviseStopChan != nil {
		close(dm.superviseStopChan)
		dm.superviseStopChan = nil
	}
}

func (dm *DataSyncManager) superviseWS(userID uint) {
	dm.keyMu.RLock()
	primaries := wsPrimaryKeyIDs(dm.keyStates)
	dm.keyMu.RUnlock()

	changed := false
	now := time.Now()
	for _, keyID := range primaries {
		dm.wsMu.RLock()
		client := dm.wsClients[keyID]
		dm.wsMu.RUnlock()
		connected := client != nil && client.IsConnected()

		reconnected := connected && dm.takeReconnected(keyID, client)
		limitedNow, limitLifted := dm.checkSupervisedRateLimit(keyID)

		dm.keyMu.Lock()
		state, ok := dm.keyStates[keyID]
		if !ok {
			dm.keyMu.Unlock()
			continue
		}
		wasLive := isWSLive(state)
		exchange, label := state.Exchange, state.Label
		if connected && !wasLive {
			state.ActiveMode = SyncModeWebSocket
			state.IsConnected = true
			state.ErrorMsg = ""
		} else if !connected && wasLive {
			state.ActiveMode = SyncModeFallback
			state.IsConnected = false
			state.FallbackCount++
			state.ErrorMsg = "WebSocket 已断开,改用 REST 轮询"
		}
		if connected != wasLive {
			applyStandbyModes(dm.keyStates)
			changed = true
		}
		dm.keyMu.Unlock()

		if connected && !wasLive {
			slog.Info("WebSocket recovered, REST polling paused for this account", "exchange", exchange, "label", label)
			runtimelog.Add(runtimelog.Success, runtimelog.ModuleWS, string(exchange), dm.accountName(keyID), "已恢复,停止 REST 轮询")
			dm.wsWatchMu.Lock()
			delete(dm.wsDownSince, keyID)
			delete(dm.wsFailCount, keyID)
			dm.wsWatchMu.Unlock()
		}

		if connected && (!wasLive || reconnected) && dm.takeSnapshotSlot(keyID, now) {
			reason := "恢复后快照"
			if wasLive {
				reason = "重连后快照"
			}
			go dm.refreshKeyData(userID, keyID, fetchScopeAll, reason)
		}
		if !connected && wasLive {
			runtimelog.Add(runtimelog.Warning, runtimelog.ModuleWS, string(exchange), dm.accountName(keyID),
				"已断开,等待重连;30 秒内未恢复则改用 REST")
			dm.addError(string(exchange), label, "ws_disconnected", "WebSocket 已断开,改用 REST 轮询,后台继续重连")
			go dm.syncRESTKeyData(userID, true)
		}

		dm.updateFallbackClock(keyID, connected, limitLifted, now)
		if limitedNow {
			continue
		}
		if connected {

			if dm.takeFullRetry(keyID, now) {
				go dm.refreshKeyData(userID, keyID, fetchScopeAll, "补查重试")
			}
			continue
		}

		dm.wsWatchMu.Lock()
		connecting := dm.wsConnecting[keyID]
		lastAttempt := dm.wsLastAttempt[keyID]
		failCount := dm.wsFailCount[keyID]
		downSince, hasDown := dm.wsDownSince[keyID]
		if client != nil && !hasDown {
			dm.wsDownSince[keyID] = now
			downSince = now
		}
		dm.wsWatchMu.Unlock()
		if connecting {
			continue
		}

		if client == nil {

			if limitLifted || now.Sub(lastAttempt) >= wsRetryDelay(failCount) {
				go dm.connectSingleWSClient(userID, keyID)
			}
			continue
		}
		if now.Sub(downSince) >= wsGiveUpAfter {

			go dm.restartWSClient(userID, keyID)
		}
	}

	if changed {
		dm.emitSyncStatus()
	}
}

func (dm *DataSyncManager) restartWSClient(userID uint, keyID uint) {
	dm.disconnectWSClient(keyID)
	dm.exchangeService.RemoveClient(keyID)
	dm.wsWatchMu.Lock()
	delete(dm.wsDownSince, keyID)
	dm.wsWatchMu.Unlock()
	dm.connectSingleWSClient(userID, keyID)
}

func (dm *DataSyncManager) scheduleWSRefresh(userID uint, keyID uint) {
	dm.wsWatchMu.Lock()
	if dm.wsRefreshPending[keyID] {
		dm.wsWatchMu.Unlock()
		return
	}
	dm.wsRefreshPending[keyID] = true
	dm.wsWatchMu.Unlock()

	time.AfterFunc(wsRefreshDebounce, func() {
		dm.wsWatchMu.Lock()
		delete(dm.wsRefreshPending, keyID)
		dm.wsWatchMu.Unlock()
		dm.refreshKeyData(userID, keyID, fetchScopeFuturesWithOrders, "推送后补拉")
	})
}

func (dm *DataSyncManager) refreshKeyData(userID uint, keyID uint, scope fetchScope, reason string) {
	data := dm.fetchKeyData(keyID, scope)
	if data == nil {
		dm.markFullRetry(keyID)
		return
	}
	dm.logFetch(reason, data)
	if !data.positionsOK || !data.futuresOK || (scope.Orders && !data.ordersOK) {
		dm.markFullRetry(keyID)
	}

	dataIDs := dm.accountKeyIDSet(data.keyID)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	if data.positionsOK {
		cache.Positions = mergePositionsByKey(cache.Positions, data.positions, dataIDs)
	}
	if data.spotsOK {
		cache.SpotAssets = mergeSpotsByKey(cache.SpotAssets, data.spots, dataIDs)
	}
	if data.futuresOK {
		cache.FuturesAssets = mergeFuturesByKey(cache.FuturesAssets, data.futures, dataIDs)
	}
	if data.fundingOK {
		cache.FundingAssets = mergeFundingByKey(cache.FundingAssets, data.funding, dataIDs)
	}
	if data.ordersOK {
		cache.OpenOrders = mergeOrdersByKey(cache.OpenOrders, data.orders, dataIDs)
	}
	if data.algoOrdersOK {
		cache.OpenOrders = mergeAlgoOrdersByKey(cache.OpenOrders, data.algoOrders, dataIDs)
	}
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()
	snapshot := snapshotCache(cache)
	dm.cacheMu.Unlock()

	dm.emitDataUpdate(snapshot)
}

func (dm *DataSyncManager) startReconciliation(userID uint, interval time.Duration) {
	ticker := time.NewTicker(interval)
	stopChan := make(chan struct{})
	dm.reconTicker = ticker
	dm.reconStopChan = stopChan

	go func() {
		count := 0
		for {
			select {
			case <-ticker.C:

				count++
				full := reconcileFullEnabled && count%reconcileFullEvery == 0
				dm.reconcileWSData(userID, full)
			case <-stopChan:
				return
			}
		}
	}()
}

func (dm *DataSyncManager) stopReconciliationLocked() {
	if dm.reconTicker != nil {
		dm.reconTicker.Stop()
		dm.reconTicker = nil
	}
	if dm.reconStopChan != nil {
		select {
		case <-dm.reconStopChan:

		default:
			close(dm.reconStopChan)
		}
	}
}

func (dm *DataSyncManager) startMarkPriceTicker(userID uint, interval time.Duration) {
	ticker := time.NewTicker(interval)
	stopChan := make(chan struct{})
	dm.markPriceTicker = ticker
	dm.markPriceStopChan = stopChan

	go func() {
		for {
			select {
			case <-ticker.C:
				dm.updateMarkPrices(userID)
			case <-stopChan:
				return
			}
		}
	}()
	slog.Info("Mark price ticker started", "interval", interval.String())
}

func (dm *DataSyncManager) stopMarkPriceTickerLocked() {

	dm.closeMarkPriceStream()
	if dm.markPriceTicker != nil {
		dm.markPriceTicker.Stop()
		dm.markPriceTicker = nil
	}
	if dm.markPriceStopChan != nil {
		select {
		case <-dm.markPriceStopChan:

		default:
			close(dm.markPriceStopChan)
		}
	}
}

func (dm *DataSyncManager) updateMarkPrices(userID uint) {

	dm.cacheMu.RLock()
	cache, ok := dm.userDataCache[userID]
	exchangeKeys := make(map[models.Exchange]uint)
	binanceSymbols := make([]string, 0)
	seenBinanceSymbol := make(map[string]bool)
	var binanceKeyID uint
	hasPositions := ok && len(cache.Positions) > 0
	if ok {
		for _, p := range cache.Positions {
			if _, exists := exchangeKeys[p.Exchange]; !exists {
				exchangeKeys[p.Exchange] = p.APIKeyID
			}
			if p.Exchange == models.ExchangeBinance {
				if binanceKeyID == 0 {
					binanceKeyID = p.APIKeyID
				}
				if !seenBinanceSymbol[p.Symbol] {
					seenBinanceSymbol[p.Symbol] = true
					binanceSymbols = append(binanceSymbols, p.Symbol)
				}
			}
		}
	}
	dm.cacheMu.RUnlock()

	staleBinance := dm.syncMarkPriceStream(userID, binanceSymbols, binanceKeyID)
	if len(staleBinance) == 0 {
		delete(exchangeKeys, models.ExchangeBinance)
	}
	if !hasPositions || len(exchangeKeys) == 0 {
		return
	}

	allPrices := make(map[string]string)
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, keyID := range exchangeKeys {
		wg.Add(1)
		go func(kid uint) {
			defer wg.Done()
			client, err := dm.exchangeService.GetClient(kid)
			if err != nil {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			prices, err := client.GetPrices(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			for k, v := range prices {
				allPrices[k] = v
			}
			mu.Unlock()
		}(keyID)
	}
	wg.Wait()

	if len(allPrices) == 0 {
		return
	}

	dm.cacheMu.Lock()
	cache, ok = dm.userDataCache[userID]
	if !ok {
		dm.cacheMu.Unlock()
		return
	}

	updated := false
	for i := range cache.Positions {
		symbol := cache.Positions[i].Symbol

		if cache.Positions[i].Exchange == models.ExchangeBinance && !staleBinance[symbol] {
			continue
		}
		if newPrice, exists := allPrices[symbol]; exists && newPrice != "" {
			if cache.Positions[i].MarkPrice != newPrice {
				cache.Positions[i].MarkPrice = newPrice
				recalculatePositionPnl(&cache.Positions[i])
				updated = true
			}
		}
	}

	var positionsSnapshot []models.Position
	if updated {
		positionsSnapshot = make([]models.Position, len(cache.Positions))
		copy(positionsSnapshot, cache.Positions)
	}
	dm.cacheMu.Unlock()

	if updated {
		dm.safeEmit(EventPositionsUpdated, positionsSnapshot)
	}
}

func recalculatePositionPnl(p *models.Position) {
	markPrice, err1 := strconv.ParseFloat(p.MarkPrice, 64)
	entryPrice, err2 := strconv.ParseFloat(p.EntryPrice, 64)
	size, err3 := strconv.ParseFloat(p.Size, 64)

	if err1 != nil || err2 != nil || err3 != nil || entryPrice == 0 || size == 0 {
		return
	}

	var pnl float64
	if p.Side == models.PositionSideLong {
		pnl = (markPrice - entryPrice) * math.Abs(size)
	} else {
		pnl = (entryPrice - markPrice) * math.Abs(size)
	}

	leverage := float64(p.Leverage)
	if leverage < 1 {
		leverage = 1
	}
	initialMargin := entryPrice * math.Abs(size) / leverage
	roe := 0.0
	if initialMargin > 0 {
		roe = (pnl / initialMargin) * 100
	}

	p.UnrealizedPnL = strconv.FormatFloat(pnl, 'f', 6, 64)
	p.ROE = strconv.FormatFloat(roe, 'f', 2, 64)
	p.Notional = strconv.FormatFloat(markPrice*math.Abs(size), 'f', 6, 64)
}

func (dm *DataSyncManager) reconcileWSData(userID uint, full bool) {
	scope := fetchScopeBalances
	if full {
		scope = fetchScopeAll
	}
	wsKeyIDs := dm.getActiveWSKeyIDs()
	if len(wsKeyIDs) == 0 {
		return
	}

	slog.Debug("Starting WS data reconciliation", "ws_key_count", len(wsKeyIDs))

	results := make([]perKeyData, 0, len(wsKeyIDs))
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, keyID := range wsKeyIDs {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			data := dm.fetchKeyData(id, scope)
			if data != nil {
				mu.Lock()
				results = append(results, *data)
				mu.Unlock()
			}
		}(keyID)
	}

	wg.Wait()

	if len(results) == 0 {
		return
	}
	title := "对账(持仓、余额)"
	if full {
		title = "对账(含委托)"
	}
	dm.logFetchSummary(title, results, len(wsKeyIDs))

	replaceIDs := dm.accountKeyIDSets(results)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)
	for _, r := range results {
		if r.positionsOK {
			cache.Positions = mergePositionsByKey(cache.Positions, r.positions, replaceIDs[r.keyID])
		}
		if r.spotsOK {
			cache.SpotAssets = mergeSpotsByKey(cache.SpotAssets, r.spots, replaceIDs[r.keyID])
		}
		if r.futuresOK {
			cache.FuturesAssets = mergeFuturesByKey(cache.FuturesAssets, r.futures, replaceIDs[r.keyID])
		}
		if r.fundingOK {
			cache.FundingAssets = mergeFundingByKey(cache.FundingAssets, r.funding, replaceIDs[r.keyID])
		}
		if r.ordersOK {
			cache.OpenOrders = mergeOrdersByKey(cache.OpenOrders, r.orders, replaceIDs[r.keyID])
		}
		if r.algoOrdersOK {
			cache.OpenOrders = mergeAlgoOrdersByKey(cache.OpenOrders, r.algoOrders, replaceIDs[r.keyID])
		}
	}
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()
	dm.cacheMu.Unlock()

	dm.emitCachedData(userID)
	slog.Debug("WS data reconciliation completed", "reconciled_keys", len(results))
}

func (dm *DataSyncManager) getOrCreateCache(userID uint) *CachedAccountData {
	if _, ok := dm.userDataCache[userID]; !ok {
		dm.userDataCache[userID] = &CachedAccountData{}
	}
	return dm.userDataCache[userID]
}

func (dm *DataSyncManager) removeCachedKeyData(keyID uint, userID uint) {
	dm.keyMu.RLock()
	_, exists := dm.keyStates[keyID]
	if !exists {
		dm.keyMu.RUnlock()
		return
	}
	dm.keyMu.RUnlock()

	accountIDs := dm.accountKeyIDSet(keyID)
	dm.cacheMu.Lock()
	cache := dm.getOrCreateCache(userID)

	cache.Positions = mergePositionsByKey(cache.Positions, nil, accountIDs)
	cache.SpotAssets = mergeSpotsByKey(cache.SpotAssets, nil, accountIDs)
	cache.FuturesAssets = mergeFuturesByKey(cache.FuturesAssets, nil, accountIDs)
	cache.FundingAssets = mergeFundingByKey(cache.FundingAssets, nil, accountIDs)
	cache.OpenOrders = mergeOrdersByKey(cache.OpenOrders, nil, accountIDs)
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	dm.cacheMu.Unlock()

	dm.emitCachedData(userID)
}

func snapshotCache(cache *CachedAccountData) CachedAccountData {
	snap := CachedAccountData{
		Positions:      make([]models.Position, len(cache.Positions)),
		SpotAssets:     make([]models.SpotAsset, len(cache.SpotAssets)),
		FuturesAssets:  make([]models.FuturesAsset, len(cache.FuturesAssets)),
		FundingAssets:  make([]models.FundingAsset, len(cache.FundingAssets)),
		AssetSummaries: make([]models.AccountAssetSummary, len(cache.AssetSummaries)),
		OpenOrders:     make([]models.OrderInfoData, len(cache.OpenOrders)),
		LastUpdated:    cache.LastUpdated,
	}
	copy(snap.Positions, cache.Positions)
	copy(snap.SpotAssets, cache.SpotAssets)
	copy(snap.FuturesAssets, cache.FuturesAssets)
	copy(snap.FundingAssets, cache.FundingAssets)
	copy(snap.AssetSummaries, cache.AssetSummaries)
	copy(snap.OpenOrders, cache.OpenOrders)
	return snap
}

func (dm *DataSyncManager) safeEmit(name string, data any) {
	if dm.app == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Error("Event emission panic recovered", "event", name, "error", r)
		}
	}()
	dm.app.Event.Emit(name, data)
}

func (dm *DataSyncManager) emitDataUpdate(snapshot CachedAccountData) {
	if dm.app == nil {
		return
	}
	dm.safeEmit(EventPositionsUpdated, snapshot.Positions)
	dm.safeEmit(EventSpotBalancesUpdated, snapshot.SpotAssets)
	dm.safeEmit(EventFuturesBalancesUpdated, snapshot.FuturesAssets)
	dm.safeEmit(EventFundingBalancesUpdated, snapshot.FundingAssets)
	dm.safeEmit(EventAssetSummariesUpdated, snapshot.AssetSummaries)
	dm.safeEmit(EventOpenOrdersUpdated, snapshot.OpenOrders)
	dm.safeEmit(EventSyncStatus, dm.GetSyncStatus())
}

func (dm *DataSyncManager) emitCachedData(userID uint) {
	dm.cacheMu.RLock()
	cache, ok := dm.userDataCache[userID]
	if !ok {
		dm.cacheMu.RUnlock()
		return
	}
	snapshot := snapshotCache(cache)
	dm.cacheMu.RUnlock()
	dm.emitDataUpdate(snapshot)
}

func (dm *DataSyncManager) emitSyncStatus() {
	dm.safeEmit(EventSyncStatus, dm.GetSyncStatus())
}

func (dm *DataSyncManager) addError(exchange, label, operation, errMsg string) {
	entry := SyncError{
		Exchange:    exchange,
		APIKeyLabel: label,
		Operation:   operation,
		Error:       errMsg,
		Timestamp:   time.Now().Format("2006-01-02 15:04:05"),
	}

	dm.errorMu.Lock()
	dm.recentErrors = append([]SyncError{entry}, dm.recentErrors...)
	if len(dm.recentErrors) > 50 {
		dm.recentErrors = dm.recentErrors[:50]
	}
	dm.errorMu.Unlock()

	dm.safeEmit(EventSyncError, entry)
	logSyncError(entry)
}

func (dm *DataSyncManager) setKeyError(keyID uint, errMsg string) {
	dm.keyMu.Lock()
	if state, ok := dm.keyStates[keyID]; ok {
		state.ErrorMsg = errMsg
	}
	dm.keyMu.Unlock()
}

func (dm *DataSyncManager) stopAllLocked() {
	dm.stopRestPollingLocked()
	dm.stopWSSupervisorLocked()
	dm.stopReconciliationLocked()
	dm.stopMarkPriceTickerLocked()
	dm.disconnectAllWebSocketClients()
}

func (dm *DataSyncManager) accountKeyIDSet(keyID uint) map[uint]bool {
	ids := map[uint]bool{keyID: true}
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()
	state, ok := dm.keyStates[keyID]
	if !ok || state.GroupKey == "" {
		return ids
	}
	for id, s := range dm.keyStates {
		if s.GroupKey == state.GroupKey {
			ids[id] = true
		}
	}
	return ids
}

func (dm *DataSyncManager) accountKeyIDSets(results []perKeyData) map[uint]map[uint]bool {
	sets := make(map[uint]map[uint]bool, len(results))
	for _, r := range results {
		sets[r.keyID] = dm.accountKeyIDSet(r.keyID)
	}
	return sets
}

func mergePositionsByKey(existing, incoming []models.Position, replaceIDs map[uint]bool) []models.Position {
	result := make([]models.Position, 0, len(existing))
	for _, p := range existing {
		if !replaceIDs[p.APIKeyID] {
			result = append(result, p)
		}
	}
	return append(result, incoming...)
}

func mergeSpotsByKey(existing, incoming []models.SpotAsset, replaceIDs map[uint]bool) []models.SpotAsset {
	result := make([]models.SpotAsset, 0, len(existing))
	for _, a := range existing {
		if !replaceIDs[a.APIKeyID] {
			result = append(result, a)
		}
	}
	return append(result, incoming...)
}

func mergeFuturesByKey(existing, incoming []models.FuturesAsset, replaceIDs map[uint]bool) []models.FuturesAsset {
	result := make([]models.FuturesAsset, 0, len(existing))
	for _, a := range existing {
		if !replaceIDs[a.APIKeyID] {
			result = append(result, a)
		}
	}
	return append(result, incoming...)
}

func mergeFundingByKey(existing, incoming []models.FundingAsset, replaceIDs map[uint]bool) []models.FundingAsset {
	result := make([]models.FundingAsset, 0, len(existing))
	for _, a := range existing {
		if !replaceIDs[a.APIKeyID] {
			result = append(result, a)
		}
	}
	return append(result, incoming...)
}

func mergeOrdersByKey(existing, incoming []models.OrderInfoData, replaceIDs map[uint]bool) []models.OrderInfoData {
	result := make([]models.OrderInfoData, 0, len(existing))
	for _, o := range existing {
		if replaceIDs[o.APIKeyID] && !o.IsAlgo {
			continue
		}
		result = append(result, o)
	}
	return append(result, incoming...)
}

func mergeAlgoOrdersByKey(existing, incoming []models.OrderInfoData, replaceIDs map[uint]bool) []models.OrderInfoData {
	result := make([]models.OrderInfoData, 0, len(existing))
	for _, o := range existing {
		if replaceIDs[o.APIKeyID] && o.IsAlgo {
			continue
		}
		result = append(result, o)
	}
	return append(result, incoming...)
}

func tagPositions(items []models.Position, exchange models.Exchange, keyID uint, label string) {
	for i := range items {
		items[i].Exchange = exchange
		items[i].APIKeyID = keyID
		items[i].APIKeyLabel = label
	}
}

func tagSpotAssets(items []models.SpotAsset, exchange models.Exchange, keyID uint, label string) {
	for i := range items {
		items[i].Exchange = exchange
		items[i].APIKeyID = keyID
		items[i].APIKeyLabel = label
	}
}

func tagFuturesAssets(items []models.FuturesAsset, exchange models.Exchange, keyID uint, label string) {
	for i := range items {
		items[i].Exchange = exchange
		items[i].APIKeyID = keyID
		items[i].APIKeyLabel = label
	}
}

func tagFundingAssets(items []models.FundingAsset, exchange models.Exchange, keyID uint, label string) {
	for i := range items {
		items[i].Exchange = exchange
		items[i].APIKeyID = keyID
		items[i].APIKeyLabel = label
	}
}

func tagOrders(items []models.OrderInfoData, exchange models.Exchange, keyID uint, label string) {
	for i := range items {
		items[i].Exchange = exchange
		items[i].APIKeyID = keyID
		items[i].APIKeyLabel = label
	}
}

func (dm *DataSyncManager) computeAssetSummaries(cache *CachedAccountData) []models.AccountAssetSummary {

	summaryMap := make(map[uint]*models.AccountAssetSummary)

	ensureSummary := func(keyID uint, exchange models.Exchange, label string) *models.AccountAssetSummary {
		if s, ok := summaryMap[keyID]; ok {
			return s
		}
		s := &models.AccountAssetSummary{
			APIKeyID:    keyID,
			APIKeyLabel: label,
			Exchange:    exchange,
		}
		summaryMap[keyID] = s
		return s
	}

	for _, a := range cache.SpotAssets {
		s := ensureSummary(a.APIKeyID, a.Exchange, a.APIKeyLabel)
		free := safeParseFloat(a.Free)
		locked := safeParseFloat(a.Locked)

		usdVal := safeParseFloat(a.USDValue)
		if usdVal > 0 {
			s.SpotUSD += usdVal
			total := free + locked
			if total > 0 {
				rate := usdVal / total
				s.SpotAvailableUSD += free * rate
				s.SpotLockedUSD += locked * rate
			}
		} else {

			total := safeParseFloat(a.Total)
			asset := a.Asset
			if isStablecoin(asset) {
				s.SpotUSD += total
				s.SpotAvailableUSD += free
				s.SpotLockedUSD += locked
			}

		}

		holding := s.SpotUSD - s.SpotAvailableUSD - s.SpotLockedUSD
		if holding > 0 {
			s.SpotHoldingUSD = holding
		} else {
			s.SpotHoldingUSD = 0
		}
	}

	for _, a := range cache.FuturesAssets {
		s := ensureSummary(a.APIKeyID, a.Exchange, a.APIKeyLabel)
		equity := safeParseFloat(a.TotalEquity)
		if equity > 0 {
			s.FuturesUSD += equity
		}
		avail := safeParseFloat(a.AvailableBalance)
		used := safeParseFloat(a.UsedMargin)
		s.FuturesAvailableUSD += avail
		s.FuturesLockedUSD += used
		pos := equity - avail - used
		if pos > 0 {
			s.FuturesPositionUSD += pos
		}
		unrealized := safeParseFloat(a.UnrealizedProfit)
		s.UnrealizedPnL += unrealized
	}

	for _, p := range cache.Positions {
		size := math.Abs(safeParseFloat(p.Size))
		if size == 0 {
			continue
		}
		s := ensureSummary(p.APIKeyID, p.Exchange, p.APIKeyLabel)
		notional := math.Abs(safeParseFloat(p.Notional))
		if notional == 0 {
			notional = size * safeParseFloat(p.MarkPrice)
		}
		s.FuturesNotionalUSD += notional
		s.FuturesPositionCount++
	}

	for _, a := range cache.FundingAssets {
		s := ensureSummary(a.APIKeyID, a.Exchange, a.APIKeyLabel)
		usdVal := safeParseFloat(a.USDValue)
		if usdVal > 0 {
			s.FundingUSD += usdVal
		} else {
			total := safeParseFloat(a.Total)
			if isStablecoin(a.Asset) {
				s.FundingUSD += total
			}
		}
	}

	result := make([]models.AccountAssetSummary, 0, len(summaryMap))
	for _, s := range summaryMap {

		if s.Exchange == models.ExchangeOKX {
			s.TradingUSD = s.SpotUSD
			s.TradingAvailableUSD = s.SpotAvailableUSD
			s.TradingLockedUSD = s.SpotLockedUSD
			s.TradingHoldingUSD = s.SpotHoldingUSD
			s.TotalUSD = s.TradingUSD + s.FundingUSD
		} else {
			s.TradingUSD = s.SpotUSD + s.FuturesUSD
			s.TradingAvailableUSD = s.SpotAvailableUSD + s.FuturesAvailableUSD
			s.TradingLockedUSD = s.SpotLockedUSD + s.FuturesLockedUSD
			s.TradingHoldingUSD = s.SpotHoldingUSD + s.FuturesPositionUSD
			s.TotalUSD = s.SpotUSD + s.FuturesUSD + s.FundingUSD
		}
		result = append(result, *s)
	}

	return result
}

func safeParseFloat(s string) float64 {
	if s == "" {
		return 0
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func isStablecoin(asset string) bool {
	switch asset {
	case "USDT", "USDC", "BUSD", "DAI", "TUSD", "USDP", "FDUSD", "USD":
		return true
	}
	return false
}
