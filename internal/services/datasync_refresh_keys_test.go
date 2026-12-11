package services

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

func planFixture() (map[uint]*KeySyncState, []models.APIKey, map[uint]bool) {
	records := []models.APIKey{
		{ID: 1, Label: "acc", AccountName: "acc", Exchange: models.ExchangeBinance, APIMode: models.APIModeREST,
			IsActive: true, SyncEnabled: true, APIKey: "k1", SecretKey: "s1"},
		{ID: 2, Label: "acc", AccountName: "acc", Exchange: models.ExchangeBinance, APIMode: models.APIModeWebSocket,
			IsActive: true, SyncEnabled: true, WSKey: "wk2", WSPrivateKey: "wp2"},
	}
	states := make(map[uint]*KeySyncState)
	for i := range records {
		r := &records[i]
		states[r.ID] = newKeySyncState(r.ID, r.Label, r.AccountName, r.Exchange, r.APIMode, r.SyncEnabled)
	}
	states[2].IsConnected = true
	states[2].ActiveMode = SyncModeWebSocket
	return states, records, map[uint]bool{2: true}
}

func snapOf(records []models.APIKey) keySnapshot {
	s := keySnapshot{recs: make(map[uint]keyRecordInfo)}
	for i := range records {
		s.recs[records[i].ID] = buildKeyRecordInfo(&records[i])
	}
	return s
}

func cloneRecords(in []models.APIKey) []models.APIKey {
	out := make([]models.APIKey, len(in))
	copy(out, in)
	return out
}

func TestPlanNoChange(t *testing.T) {
	states, records, live := planFixture()
	newRecs := cloneRecords(records)
	newRecs[0].Notes, newRecs[0].Permissions = "备注", "read"
	plan := planKeyRefresh(states, snapOf(records), snapOf(newRecs), newRecs, live)
	if plan.changed {
		t.Fatal("只改备注 / 权限不应算变化")
	}
}

func TestPlanLocalOnly(t *testing.T) {
	states, records, live := planFixture()
	before := states[2]
	newRecs := cloneRecords(records)
	newRecs[0].Label, newRecs[1].Label = "新名字", "新名字"
	plan := planKeyRefresh(states, snapOf(records), snapOf(newRecs), newRecs, live)
	if !plan.changed || len(plan.toConnect) != 0 || len(plan.closeNow) != 0 || len(plan.closeLater) != 0 || len(plan.removeClients) != 0 {
		t.Fatalf("改显示名不应动连接: %+v", plan)
	}
	if plan.newStates[2] != before || plan.newStates[2].Label != "新名字" || plan.cacheLabels[2] != "新名字" {
		t.Fatal("应沿用状态对象并更新标签")
	}
}

func TestPlanDisableSwitchesPrimary(t *testing.T) {
	states, records, live := planFixture()
	newRecs := cloneRecords(records)
	newRecs[1].IsActive = false
	plan := planKeyRefresh(states, snapOf(records), snapOf(newRecs), newRecs, live)
	if fmt.Sprint(plan.toConnect) != "[1]" || plan.snapshot[1] {
		t.Fatalf("应新建 HMAC 连接且不快照: toConnect=%v snapshot=%v", plan.toConnect, plan.snapshot)
	}
	if plan.closeLater[2] != 1 || len(plan.closeNow) != 0 {
		t.Fatalf("Ed25519 连接应在 HMAC 连上后再关: later=%v now=%v", plan.closeLater, plan.closeNow)
	}
	if plan.cacheMoves[2] != 1 {
		t.Fatalf("Ed25519 名下的缓存应改挂到 HMAC: %v", plan.cacheMoves)
	}
	if _, ok := plan.newStates[2]; ok {
		t.Fatal("停用的记录应移出同步名单")
	}
}

func TestPlanProxyChangeSameRecord(t *testing.T) {
	states, records, live := planFixture()
	newRecs := cloneRecords(records)
	newRecs[1].UseProxy = true
	plan := planKeyRefresh(states, snapOf(records), snapOf(newRecs), newRecs, live)
	if fmt.Sprint(plan.closeNow) != "[2]" || fmt.Sprint(plan.toConnect) != "[2]" || plan.snapshot[2] {
		t.Fatalf("应关掉并重连记录 2、不快照: now=%v connect=%v snap=%v", plan.closeNow, plan.toConnect, plan.snapshot)
	}
}

func TestPlanNewKeyNeedsSnapshot(t *testing.T) {
	states, records, live := planFixture()
	newRecs := cloneRecords(records)
	newRecs[1].WSKey = "wk2-new"
	plan := planKeyRefresh(states, snapOf(records), snapOf(newRecs), newRecs, live)
	if fmt.Sprint(plan.toConnect) != "[2]" || !plan.snapshot[2] {
		t.Fatalf("换 Key 应重连并快照: connect=%v snap=%v", plan.toConnect, plan.snapshot)
	}

	newRecs2 := cloneRecords(records)
	newRecs2[1].WSPrivateKey = "wp2-new"
	plan2 := planKeyRefresh(func() map[uint]*KeySyncState { s, _, _ := planFixture(); return s }(), snapOf(records), snapOf(newRecs2), newRecs2, live)
	if fmt.Sprint(plan2.toConnect) != "[2]" || plan2.snapshot[2] {
		t.Fatalf("只换私钥应重连、不快照: connect=%v snap=%v", plan2.toConnect, plan2.snapshot)
	}
}

func TestPlanDisableAccount(t *testing.T) {
	states, records, live := planFixture()
	newRecs := cloneRecords(records)
	newRecs[0].IsActive, newRecs[1].IsActive = false, false
	plan := planKeyRefresh(states, snapOf(records), snapOf(newRecs), newRecs, live)
	if fmt.Sprint(plan.closeNow) != "[2]" || len(plan.toConnect) != 0 {
		t.Fatalf("应立即关闭、不新建: now=%v connect=%v", plan.closeNow, plan.toConnect)
	}
	if !plan.cacheDrops[1] || !plan.cacheDrops[2] {
		t.Fatalf("账户不再同步,缓存应删除: %v", plan.cacheDrops)
	}
}

func TestPushTargetSuccessor(t *testing.T) {
	dm := NewDataSyncManager(&ExchangeService{}, &SettingsService{}, nil)
	dm.keyStates[1] = &KeySyncState{APIKeyID: 1, Label: "最新名字"}
	if id, lbl, ok := dm.pushTarget(1); !ok || id != 1 || lbl != "最新名字" {
		t.Fatalf("got %d %q %v", id, lbl, ok)
	}
	if _, _, ok := dm.pushTarget(2); ok {
		t.Fatal("不在名单的记录推送应丢弃")
	}
	dm.wsSuccessor[2] = 1
	if id, _, ok := dm.pushTarget(2); !ok || id != 1 {
		t.Fatalf("退役连接应记到接替者: %d %v", id, ok)
	}
}

type refreshEnv struct {
	dm      *DataSyncManager
	weight  int64
	limited atomic.Bool
	ws      map[uint]*countingClient
	okxID   uint
}

func (e *refreshEnv) weightNow() int64 { return atomic.LoadInt64(&e.weight) }
func (e *refreshEnv) resetWeight()     { atomic.StoreInt64(&e.weight, 0) }

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待超时")
}

func newRefreshEnv(t *testing.T) *refreshEnv {
	t.Helper()
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	oldStagger := wsConnectStagger
	wsConnectStagger = 0
	t.Cleanup(func() { wsConnectStagger = oldStagger })

	env := &refreshEnv{ws: make(map[uint]*countingClient)}
	svc := &ExchangeService{clients: make(map[uint]exchanges.ExchangeClient)}
	env.dm = NewDataSyncManager(svc, &SettingsService{}, nil)
	env.dm.currentUserID = 1

	add := func(rec models.APIKey) uint {
		rec.UserID = 1
		if err := database.GetDB().Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		return rec.ID
	}

	for i := 0; i < 12; i++ {
		acc := fmt.Sprintf("acc%d", i)
		for _, mode := range []models.APIMode{models.APIModeREST, models.APIModeWebSocket} {
			id := add(models.APIKey{Label: acc, AccountName: acc, Exchange: models.ExchangeBinance, APIMode: mode,
				APIKey: "k" + acc + string(mode), SecretKey: "s"})
			c := &countingClient{weight: &env.weight, limited: &env.limited}
			svc.clients[id] = c
			env.ws[id] = c
		}
	}
	env.okxID = add(models.APIKey{Label: "okx1", AccountName: "okx1", Exchange: models.ExchangeOKX, APIMode: models.APIModeREST,
		APIKey: "ko", SecretKey: "so"})

	records, snap, err := loadKeySignatures(1)
	if err != nil {
		t.Fatal(err)
	}
	for i := range records {
		r := &records[i]
		env.dm.keyStates[r.ID] = newKeySyncState(r.ID, r.Label, r.AccountName, r.Exchange, r.APIMode, r.SyncEnabled)
	}
	env.dm.keySnap = snap
	applyStandbyModes(env.dm.keyStates)

	done := make(chan struct{})
	env.dm.connectWSKeyIDs(1, wsPrimaryKeyIDs(env.dm.keyStates), func() { close(done) })
	<-done
	waitFor(t, func() bool { return env.onlineCount() == 12 && env.weightNow() >= 12*91 })
	env.resetWeight()
	return env
}

func (e *refreshEnv) onlineCount() int {
	n := 0
	for _, c := range e.ws {
		if c.IsConnected() {
			n++
		}
	}
	return n
}

func TestRefreshLocalAndNonSyncChanges(t *testing.T) {
	e := newRefreshEnv(t)
	stateBefore := e.dm.keyStates[2]

	extra := models.APIKey{UserID: 1, Label: "acc0", AccountName: "acc0", Exchange: models.ExchangeBinance,
		APIMode: models.APIModeREST, APIKey: "kt", SecretKey: "st"}
	if err := database.GetDB().Create(&extra).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Model(&models.APIKey{}).Where("id = ?", extra.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.dm.RefreshKeyStates(); err != nil {
		t.Fatal(err)
	}

	database.GetDB().Model(&models.APIKey{}).Where("id = ?", 3).Update("notes", "x")
	if err := e.dm.RefreshKeyStates(); err != nil {
		t.Fatal(err)
	}

	database.GetDB().Model(&models.APIKey{}).Where("id IN ?", []uint{1, 2}).Update("label", "acc0-新名字")
	if err := e.dm.RefreshKeyStates(); err != nil {
		t.Fatal(err)
	}
	if e.dm.keyStates[2] != stateBefore || e.dm.keyStates[2].Label != "acc0-新名字" {
		t.Fatal("改显示名应沿用状态对象并更新名字")
	}

	database.GetDB().Model(&models.APIKey{}).Where("id = ?", e.okxID).Update("use_proxy", true)
	if err := e.dm.RefreshKeyStates(); err != nil {
		t.Fatal(err)
	}

	time.Sleep(100 * time.Millisecond)
	if got := e.onlineCount(); got != 12 {
		t.Fatalf("币安 12 条连接应保持,现在 %d", got)
	}
	if got := e.weightNow(); got != 0 {
		t.Fatalf("以上操作不应请求交易所,权重 %d", got)
	}
}

func TestRefreshDisableSwitchesConnection(t *testing.T) {
	e := newRefreshEnv(t)

	e.dm.cacheMu.Lock()
	cache := e.dm.getOrCreateCache(1)
	cache.Positions = append(cache.Positions, models.Position{Exchange: models.ExchangeBinance, APIKeyID: 12, APIKeyLabel: "acc5", Symbol: "BTCUSDT"})
	e.dm.cacheMu.Unlock()

	refreshDone := make(chan struct{})
	keyRefreshDoneHook = func() { close(refreshDone) }
	t.Cleanup(func() { keyRefreshDoneHook = nil })

	database.GetDB().Model(&models.APIKey{}).Where("id = ?", 12).Update("is_active", false)
	if err := e.dm.RefreshKeyStates(); err != nil {
		t.Fatal(err)
	}
	<-refreshDone
	waitFor(t, func() bool { return e.ws[11].IsConnected() && !e.ws[12].IsConnected() })
	time.Sleep(100 * time.Millisecond)

	if got := e.weightNow(); got != 1 {
		t.Fatalf("应只申请一次 listenKey(权重 1),不快照,实际 %d", got)
	}
	if got := e.onlineCount(); got != 12 {
		t.Fatalf("应仍有 12 条连接(acc5 换成 HMAC),现在 %d", got)
	}
	e.dm.cacheMu.RLock()
	moved := false
	for _, p := range e.dm.userDataCache[1].Positions {
		if p.Symbol == "BTCUSDT" {
			moved = p.APIKeyID == 11
		}
	}
	e.dm.cacheMu.RUnlock()
	if !moved {
		t.Fatal("记录 12 名下的持仓应改挂到记录 11")
	}
	e.dm.wsWatchMu.Lock()
	_, stillRetiring := e.dm.wsSuccessor[12]
	e.dm.wsWatchMu.Unlock()
	if stillRetiring {
		t.Fatal("旧连接关闭后应清掉接替登记")
	}
}

func TestManualRefreshLightFullAndCooldown(t *testing.T) {
	e := newRefreshEnv(t)

	e.dm.keyMu.Lock()
	delete(e.dm.keyStates, e.okxID)
	e.dm.keyMu.Unlock()
	oldStagger := manualRefreshStagger
	manualRefreshStagger = 0
	t.Cleanup(func() { manualRefreshStagger = oldStagger })
	resetCooldown := func() {
		manualRefreshMu.Lock()
		lastManualRefreshEnd = time.Time{}
		manualRefreshMu.Unlock()
	}
	resetCooldown()
	t.Cleanup(resetCooldown)

	r, err := e.dm.RefreshAllNow()
	if err != nil {
		t.Fatal(err)
	}
	if r.LightCount != 12 || r.FullCount != 0 {
		t.Fatalf("12 个在线账户应都只刷余额: light=%d full=%d", r.LightCount, r.FullCount)
	}
	if got := e.weightNow(); got != 12*10 {
		t.Fatalf("轻量刷新权重应为 120,实际 %d", got)
	}

	if _, err := e.dm.RefreshAllNow(); err == nil {
		t.Fatal("30 秒内再次刷新应提示")
	}

	resetCooldown()
	e.resetWeight()
	r, err = e.dm.RefreshAllNowFull()
	if err != nil {
		t.Fatal(err)
	}
	if r.FullCount != 12 || e.weightNow() != 12*90 {
		t.Fatalf("完整刷新应全量: full=%d weight=%d", r.FullCount, e.weightNow())
	}
}
