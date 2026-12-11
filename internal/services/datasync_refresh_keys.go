package services

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

type keyRecordInfo struct {
	connSig     string
	identity    string
	label       string
	accountName string
	group       string
	eligible    bool
	syncEnabled bool
}

func (a keyRecordInfo) sameForSync(b keyRecordInfo) bool {
	return a.connSig == b.connSig && a.identity == b.identity && a.label == b.label &&
		a.accountName == b.accountName && a.eligible == b.eligible && a.syncEnabled == b.syncEnabled
}

type keySnapshot struct {
	recs map[uint]keyRecordInfo
}

func hashText(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func buildKeyRecordInfo(key *models.APIKey) keyRecordInfo {
	proxyID := "nil"
	if key.ProxyID != nil {
		proxyID = fmt.Sprintf("%d", *key.ProxyID)
	}
	return keyRecordInfo{
		connSig: hashText(string(key.Exchange), string(key.APIMode),
			"k="+key.APIKey, "s="+key.SecretKey, "wk="+key.WSKey, "wp="+key.WSPrivateKey, "p="+key.Passphrase,
			fmt.Sprintf("proxy=%t/%s", key.UseProxy, proxyID)),
		identity:    hashText("k="+key.APIKey, "wk="+key.WSKey),
		label:       key.Label,
		accountName: key.AccountName,
		group:       accountGroupKey(key.Exchange, key.AccountName, key.Label, key.ID),
		eligible:    keySyncEligible(key.IsActive),
		syncEnabled: key.SyncEnabled,
	}
}

func keySyncEligible(isActive bool) bool {
	return isActive
}

func newKeySyncState(id uint, label, accountName string, exchange models.Exchange, mode models.APIMode, syncEnabled bool) *KeySyncState {
	activeMode := SyncModeREST
	if mode == models.APIModeWebSocket {
		activeMode = SyncModeWebSocket
	}
	return &KeySyncState{
		APIKeyID:       id,
		Label:          label,
		Exchange:       exchange,
		ConfiguredMode: mode,
		ActiveMode:     activeMode,
		SyncEnabled:    syncEnabled,
		IsConnected:    false,
		GroupKey:       accountGroupKey(exchange, accountName, label, id),
		AccountName:    accountDisplayName(accountName, label, id),

		PushCapable: exchange == models.ExchangeBinance && mode == models.APIModeREST,
	}
}

func loadKeySignatures(userID uint) (records []models.APIKey, snap keySnapshot, err error) {
	if err = database.GetDB().Where("user_id = ?", userID).Find(&records).Error; err != nil {
		return nil, keySnapshot{}, fmt.Errorf("读取 API 记录失败: %w", err)
	}
	snap = keySnapshot{recs: make(map[uint]keyRecordInfo, len(records))}
	for i := range records {
		snap.recs[records[i].ID] = buildKeyRecordInfo(&records[i])
	}
	return records, snap, nil
}

type keyRefreshPlan struct {
	changed       bool
	newStates     map[uint]*KeySyncState
	reused        map[uint]bool
	toConnect     []uint
	snapshot      map[uint]bool
	closeNow      []uint
	closeLater    map[uint]uint
	removeClients []uint
	cacheMoves    map[uint]uint
	cacheDrops    map[uint]bool
	cacheLabels   map[uint]string
	summary       []string
	touchedGroups map[string]bool
}

func planKeyRefresh(oldStates map[uint]*KeySyncState, oldSnap, newSnap keySnapshot, records []models.APIKey, liveWS map[uint]bool) keyRefreshPlan {
	plan := keyRefreshPlan{
		newStates:     make(map[uint]*KeySyncState),
		reused:        make(map[uint]bool),
		snapshot:      make(map[uint]bool),
		closeLater:    make(map[uint]uint),
		cacheMoves:    make(map[uint]uint),
		cacheDrops:    make(map[uint]bool),
		cacheLabels:   make(map[uint]string),
		touchedGroups: make(map[string]bool),
	}

	for id, info := range newSnap.recs {
		if old, ok := oldSnap.recs[id]; !ok || !old.sameForSync(info) {
			plan.changed = true
			break
		}
	}
	for id := range oldSnap.recs {
		if _, ok := newSnap.recs[id]; !ok {
			plan.changed = true
			break
		}
	}
	if !plan.changed {
		return plan
	}

	for i := range records {
		r := &records[i]
		info := newSnap.recs[r.ID]
		if !info.eligible {
			continue
		}
		oldInfo, had := oldSnap.recs[r.ID]
		if st, ok := oldStates[r.ID]; ok && had && oldInfo.connSig == info.connSig {
			if st.Label != r.Label {
				plan.cacheLabels[r.ID] = r.Label
			}
			st.Label = r.Label
			st.AccountName = accountDisplayName(r.AccountName, r.Label, r.ID)
			st.GroupKey = info.group
			st.SyncEnabled = r.SyncEnabled
			plan.newStates[r.ID] = st
			plan.reused[r.ID] = true
			continue
		}
		plan.newStates[r.ID] = newKeySyncState(r.ID, r.Label, r.AccountName, r.Exchange, r.APIMode, r.SyncEnabled)
	}

	primaryOf := make(map[string]uint)
	isPrimary := make(map[uint]bool)
	for _, id := range wsPrimaryKeyIDs(plan.newStates) {
		primaryOf[plan.newStates[id].GroupKey] = id
		isPrimary[id] = true
	}

	keep := make(map[uint]bool)
	liveIDs := make([]uint, 0, len(liveWS))
	for id := range liveWS {
		liveIDs = append(liveIDs, id)
	}
	sort.Slice(liveIDs, func(i, j int) bool { return liveIDs[i] < liveIDs[j] })
	for _, id := range liveIDs {
		if plan.reused[id] && isPrimary[id] {
			keep[id] = true
			continue
		}
		group := groupOfRecord(id, newSnap, oldSnap)
		successor, has := primaryOf[group]
		switch {
		case !has || successor == id:

			plan.closeNow = append(plan.closeNow, id)
		case keep[successor] || (plan.reused[successor] && liveWS[successor]):
			plan.closeNow = append(plan.closeNow, id)
		default:
			plan.closeLater[id] = successor
		}
		plan.touchedGroups[group] = true
	}

	primaries := make([]uint, 0, len(isPrimary))
	for id := range isPrimary {
		primaries = append(primaries, id)
	}
	sort.Slice(primaries, func(i, j int) bool { return primaries[i] < primaries[j] })
	for _, p := range primaries {
		if keep[p] || (plan.reused[p] && liveWS[p]) {
			continue
		}
		plan.toConnect = append(plan.toConnect, p)
		group := plan.newStates[p].GroupKey
		plan.touchedGroups[group] = true
		plan.snapshot[p] = needConnectSnapshot(p, group, oldStates, oldSnap, newSnap, liveWS)
	}

	closing := make(map[uint]bool)
	for _, id := range plan.closeNow {
		closing[id] = true
	}
	for id := range plan.closeLater {
		closing[id] = true
	}
	for id, oldInfo := range oldSnap.recs {
		if closing[id] {
			continue
		}
		newInfo, ok := newSnap.recs[id]
		if !ok || newInfo.connSig != oldInfo.connSig || newInfo.eligible != oldInfo.eligible {
			plan.removeClients = append(plan.removeClients, id)
		}
	}
	sort.Slice(plan.removeClients, func(i, j int) bool { return plan.removeClients[i] < plan.removeClients[j] })

	for id := range oldStates {
		if _, still := plan.newStates[id]; still {
			continue
		}
		group := groupOfRecord(id, newSnap, oldSnap)
		if target, ok := primaryOf[group]; ok {
			plan.cacheMoves[id] = target
			continue
		}
		if target, ok := anyStateInGroup(plan.newStates, group); ok {
			plan.cacheMoves[id] = target
			continue
		}
		plan.cacheDrops[id] = true
	}

	plan.summary = describeKeyChanges(oldSnap, newSnap)
	return plan
}

func needConnectSnapshot(p uint, group string, oldStates map[uint]*KeySyncState, oldSnap, newSnap keySnapshot, liveWS map[uint]bool) bool {
	oldInfo, had := oldSnap.recs[p]
	if !had || oldInfo.identity != newSnap.recs[p].identity {
		return true
	}
	for id := range liveWS {
		st := oldStates[id]
		if !isWSLive(st) {
			continue
		}
		newInfo, ok := newSnap.recs[id]
		oldLive, okOld := oldSnap.recs[id]
		if !ok || !okOld || newInfo.group != group || newInfo.identity != oldLive.identity {
			continue
		}
		return false
	}
	return true
}

func groupOfRecord(id uint, newSnap, oldSnap keySnapshot) string {
	if info, ok := newSnap.recs[id]; ok {
		return info.group
	}
	return oldSnap.recs[id].group
}

func anyStateInGroup(states map[uint]*KeySyncState, group string) (uint, bool) {
	var best uint
	found := false
	for id, st := range states {
		if st.GroupKey == group && (!found || id < best) {
			best, found = id, true
		}
	}
	return best, found
}

func describeKeyChanges(oldSnap, newSnap keySnapshot) []string {
	ids := make([]uint, 0)
	for id := range newSnap.recs {
		ids = append(ids, id)
	}
	for id := range oldSnap.recs {
		if _, ok := newSnap.recs[id]; !ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]string, 0)
	for _, id := range ids {
		o, hadOld := oldSnap.recs[id]
		n, hasNew := newSnap.recs[id]
		var what []string
		switch {
		case !hadOld:
			what = append(what, "新增")
		case !hasNew:
			what = append(what, "删除")
		default:
			if o.identity != n.identity {
				what = append(what, "换了 Key")
			} else if o.connSig != n.connSig {
				what = append(what, "改了代理或密钥")
			}
			if o.eligible != n.eligible {
				if n.eligible {
					what = append(what, "加入同步")
				} else {
					what = append(what, "移出同步(禁用)")
				}
			}
			if o.syncEnabled != n.syncEnabled {
				what = append(what, "改了同步开关")
			}
			if o.label != n.label || o.accountName != n.accountName {
				what = append(what, "改了显示名或账号")
			}
		}
		if len(what) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("记录 %d %s", id, strings.Join(what, "、")))
		if len(out) >= 10 {
			break
		}
	}
	return out
}

func (dm *DataSyncManager) refreshKeyStatesIncremental(userID uint) (handled bool, err error) {

	records, newSnap, err := loadKeySignatures(userID)
	if err != nil {
		return true, err
	}

	liveWS := make(map[uint]bool)
	dm.wsMu.RLock()
	for id := range dm.wsClients {
		liveWS[id] = true
	}
	dm.wsMu.RUnlock()

	dm.keyMu.Lock()
	oldSnap := dm.keySnap
	if oldSnap.recs == nil {
		dm.keyMu.Unlock()
		return false, nil
	}
	plan := planKeyRefresh(dm.keyStates, oldSnap, newSnap, records, liveWS)
	if !plan.changed {
		dm.keyMu.Unlock()
		dm.emitSyncStatus()
		return true, nil
	}
	dm.keyStates = plan.newStates
	dm.keySnap = newSnap
	applyStandbyModes(dm.keyStates)
	dm.keyMu.Unlock()

	resetIDs := make([]uint, 0)
	for id := range plan.newStates {
		if !plan.reused[id] {
			resetIDs = append(resetIDs, id)
		}
	}
	dm.clearWatchStateFor(resetIDs, plan.touchedGroups)
	dm.wsWatchMu.Lock()
	for oldID, successor := range plan.closeLater {
		dm.wsSuccessor[oldID] = successor
	}
	for _, p := range plan.toConnect {
		if !plan.snapshot[p] {
			dm.skipConnectSnapshot[p] = true
		} else {
			delete(dm.skipConnectSnapshot, p)
		}
	}
	dm.wsWatchMu.Unlock()

	dm.retagCache(userID, plan.cacheMoves, plan.cacheDrops, plan.cacheLabels)

	if dm.exchangeService != nil {
		for _, id := range plan.removeClients {
			dm.exchangeService.RemoveClient(id)
		}
	}
	for _, id := range plan.closeNow {
		dm.closeWSRecord(id)
	}

	dm.logKeyRefreshPlan(plan)

	closeLater := plan.closeLater
	dm.connectWSKeyIDs(userID, plan.toConnect, func() {
		for oldID := range closeLater {
			dm.closeWSRecord(oldID)
			dm.wsWatchMu.Lock()
			delete(dm.wsSuccessor, oldID)
			dm.wsWatchMu.Unlock()
		}
		dm.emitSyncStatus()
		if keyRefreshDoneHook != nil {
			keyRefreshDoneHook()
		}
	})
	dm.emitSyncStatus()
	return true, nil
}

var keyRefreshDoneHook func()

func (dm *DataSyncManager) closeWSRecord(id uint) {
	dm.disconnectWSClient(id)
	if dm.exchangeService != nil {
		dm.exchangeService.RemoveClient(id)
	}
}

func (dm *DataSyncManager) logKeyRefreshPlan(plan keyRefreshPlan) {
	snapshots := 0
	for _, p := range plan.toConnect {
		if plan.snapshot[p] {
			snapshots++
		}
	}
	closing := len(plan.closeNow) + len(plan.closeLater)
	action := "不断开、不重连、不查询"
	if len(plan.toConnect) > 0 || closing > 0 {
		action = fmt.Sprintf("新建 %d 条推送连接(其中 %d 条连上后查询一次数据)、关闭 %d 条,其它连接不动",
			len(plan.toConnect), snapshots, closing)
	}
	detail := strings.Join(plan.summary, ";")
	if detail == "" {
		detail = "记录有变化"
	}
	runtimelog.Addf(runtimelog.Info, runtimelog.ModuleSystem, "", "", "API 记录变更:%s。处理:%s", detail, action)
}

func (dm *DataSyncManager) retagCache(userID uint, moves map[uint]uint, drops map[uint]bool, labels map[uint]string) {
	if len(moves) == 0 && len(drops) == 0 && len(labels) == 0 {
		return
	}

	targetLabel := make(map[uint]string)
	dm.keyMu.RLock()
	for _, to := range moves {
		if st, ok := dm.keyStates[to]; ok {
			targetLabel[to] = st.Label
		}
	}
	dm.keyMu.RUnlock()

	retag := func(id uint, label string) (uint, string, bool) {
		if drops[id] {
			return 0, "", false
		}
		if to, ok := moves[id]; ok {
			return to, targetLabel[to], true
		}
		if l, ok := labels[id]; ok {
			return id, l, true
		}
		return id, label, true
	}

	dm.cacheMu.Lock()
	cache, ok := dm.userDataCache[userID]
	if !ok {
		dm.cacheMu.Unlock()
		return
	}
	positions := cache.Positions[:0]
	for _, p := range cache.Positions {
		if id, l, keep := retag(p.APIKeyID, p.APIKeyLabel); keep {
			p.APIKeyID, p.APIKeyLabel = id, l
			positions = append(positions, p)
		}
	}
	cache.Positions = positions
	spots := cache.SpotAssets[:0]
	for _, a := range cache.SpotAssets {
		if id, l, keep := retag(a.APIKeyID, a.APIKeyLabel); keep {
			a.APIKeyID, a.APIKeyLabel = id, l
			spots = append(spots, a)
		}
	}
	cache.SpotAssets = spots
	futures := cache.FuturesAssets[:0]
	for _, a := range cache.FuturesAssets {
		if id, l, keep := retag(a.APIKeyID, a.APIKeyLabel); keep {
			a.APIKeyID, a.APIKeyLabel = id, l
			futures = append(futures, a)
		}
	}
	cache.FuturesAssets = futures
	funding := cache.FundingAssets[:0]
	for _, a := range cache.FundingAssets {
		if id, l, keep := retag(a.APIKeyID, a.APIKeyLabel); keep {
			a.APIKeyID, a.APIKeyLabel = id, l
			funding = append(funding, a)
		}
	}
	cache.FundingAssets = funding
	orders := cache.OpenOrders[:0]
	for _, o := range cache.OpenOrders {
		if id, l, keep := retag(o.APIKeyID, o.APIKeyLabel); keep {
			o.APIKeyID, o.APIKeyLabel = id, l
			orders = append(orders, o)
		}
	}
	cache.OpenOrders = orders
	cache.AssetSummaries = dm.computeAssetSummaries(cache)
	cache.LastUpdated = time.Now()
	snapshot := snapshotCache(cache)
	dm.cacheMu.Unlock()

	dm.emitDataUpdate(snapshot)
}

func (dm *DataSyncManager) pushTarget(keyID uint) (uint, string, bool) {
	dm.wsWatchMu.Lock()
	if successor, retiring := dm.wsSuccessor[keyID]; retiring {
		keyID = successor
	}
	dm.wsWatchMu.Unlock()

	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()
	st, ok := dm.keyStates[keyID]
	if !ok {
		return 0, "", false
	}
	return keyID, st.Label, true
}

func (dm *DataSyncManager) takeSkipConnectSnapshot(keyID uint) bool {
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	skip := dm.skipConnectSnapshot[keyID]
	delete(dm.skipConnectSnapshot, keyID)
	return skip
}

func (dm *DataSyncManager) clearWatchStateFor(ids []uint, groups map[string]bool) {
	dm.wsWatchMu.Lock()
	defer dm.wsWatchMu.Unlock()
	for _, id := range ids {
		delete(dm.wsLastAttempt, id)
		delete(dm.wsFailCount, id)
		delete(dm.wsDownSince, id)

		delete(dm.wsRefreshPending, id)
		delete(dm.pushRefreshPending, id)
		delete(dm.pushRefreshLast, id)
		delete(dm.orderPushSymbols, id)
		delete(dm.fullRetryAt, id)
		delete(dm.wsConnectSeen, id)
		delete(dm.snapshotLast, id)
		delete(dm.wsRateLimited, id)
	}
	for g := range groups {
		delete(dm.fallbackSince, g)
		delete(dm.fallbackLast, g)
	}
}

func (dm *DataSyncManager) connectWSKeyIDs(userID uint, wsKeyIDs []uint, after func()) {
	if len(wsKeyIDs) == 0 {
		if after != nil {
			go after()
		}
		return
	}
	started := time.Now()
	var wg sync.WaitGroup
	for i, keyID := range wsKeyIDs {
		wg.Add(1)
		go func(id uint, delay time.Duration) {
			defer wg.Done()
			if delay > 0 {
				time.Sleep(delay)
			}
			dm.connectSingleWSClient(userID, id)
		}(keyID, time.Duration(i)*wsConnectStagger)
	}
	go func() {
		wg.Wait()
		dm.logWSConnectSummary(wsKeyIDs, time.Since(started))
		if after != nil {
			after()
		}
	}()
}

var wsConnectStagger = 200 * time.Millisecond
