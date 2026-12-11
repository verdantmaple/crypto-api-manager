package services

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

func accountDisplayName(accountName, label string, id uint) string {
	if name := strings.TrimSpace(accountName); name != "" {
		return name
	}
	if name := strings.TrimSpace(label); name != "" {
		return name
	}
	return fmt.Sprintf("Key#%d", id)
}

func (dm *DataSyncManager) accountName(keyID uint) string {
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()
	if state, ok := dm.keyStates[keyID]; ok {
		return accountDisplayName(state.AccountName, state.Label, keyID)
	}
	return fmt.Sprintf("Key#%d", keyID)
}

func (dm *DataSyncManager) logSyncStart(restInterval, reconInterval int, proxyEnabled bool) {

	type accountInfo struct {
		exchange models.Exchange
		name     string
		rest, ws bool
		enabled  bool
	}
	accounts := make(map[string]*accountInfo)
	order := make([]string, 0)
	dm.keyMu.RLock()
	total := len(dm.keyStates)
	for id, s := range dm.keyStates {
		info, ok := accounts[s.GroupKey]
		if !ok {
			info = &accountInfo{exchange: s.Exchange, name: accountDisplayName(s.AccountName, s.Label, id)}
			accounts[s.GroupKey] = info
			order = append(order, s.GroupKey)
		}

		if primary, ok := groupWSPrimary(dm.keyStates, s.GroupKey); ok && primary == id {
			info.ws = true
		}
		if s.ConfiguredMode != models.APIModeWebSocket {
			info.rest = true
		}
		info.enabled = info.enabled || s.SyncEnabled
	}
	dm.keyMu.RUnlock()

	proxy := "未开启"
	if proxyEnabled {
		proxy = "已开启"
	}
	runtimelog.Addf(runtimelog.Info, runtimelog.ModuleSystem, "", "",
		"开始数据同步:加载 %d 条 API(%d 个账户),REST 轮询 %d 秒,对账 %d 秒,全局代理%s",
		total, len(accounts), restInterval, reconInterval, proxy)
	sort.Strings(order)
	for _, key := range order {
		info := accounts[key]
		mode := "REST"
		if info.ws && info.rest {
			mode = "REST + WS"
		} else if info.ws {
			mode = "WS"
		}
		sync := "同步开启"
		if !info.enabled {
			sync = "同步关闭"
		}
		runtimelog.Addf(runtimelog.Info, runtimelog.ModuleSystem, string(info.exchange), info.name, "已加载,模式 %s,%s", mode, sync)
	}
}

func (dm *DataSyncManager) logWSConnectSummary(keyIDs []uint, elapsed time.Duration) {
	online := 0
	dm.keyMu.RLock()
	for _, id := range keyIDs {
		if isWSLive(dm.keyStates[id]) {
			online++
		}
	}
	dm.keyMu.RUnlock()
	level := runtimelog.Success
	if online < len(keyIDs) {
		level = runtimelog.Warning
	}
	runtimelog.Addf(level, runtimelog.ModuleSystem, "", "", "WS 连接完成:成功 %d、失败 %d,耗时 %.1f 秒",
		online, len(keyIDs)-online, elapsed.Seconds())
}

func binanceWeightText(exchange models.Exchange) string {
	if exchange != models.ExchangeBinance {
		return ""
	}
	weight, ok := runtimelog.UsedWeight(binanceFuturesHost)
	if !ok {
		return ""
	}
	return fmt.Sprintf(",本分钟合约权重 %d/%d", weight, binanceFuturesWeightLimit)
}

func logFetchLine(title string, exchange models.Exchange, account string, requests, failures int, elapsed time.Duration) {
	if requests == 0 {
		return
	}
	level := runtimelog.Success
	if failures > 0 {
		level = runtimelog.Warning
	}
	runtimelog.Addf(level, runtimelog.ModuleREST, string(exchange), account, "%s:%d 次请求,成功 %d、失败 %d,耗时 %.1f 秒%s",
		title, requests, requests-failures, failures, elapsed.Seconds(), binanceWeightText(exchange))
}

func (dm *DataSyncManager) logFetch(title string, data *perKeyData) {
	logFetchLine(title, data.exchange, dm.accountName(data.keyID), data.requests, data.failures, data.elapsed)
}

func (dm *DataSyncManager) logFetchSummary(title string, results []perKeyData, total int) {
	requests, failures, okAccounts := 0, 0, 0
	var slowest time.Duration
	weight := ""
	for _, r := range results {
		requests += r.requests
		failures += r.failures
		if r.failures == 0 {
			okAccounts++
		}
		if r.elapsed > slowest {
			slowest = r.elapsed
		}
		if text := binanceWeightText(r.exchange); text != "" {
			weight = text
		}
	}
	level := runtimelog.Success
	if okAccounts < total {
		level = runtimelog.Warning
	}
	runtimelog.Addf(level, runtimelog.ModuleREST, "", "", "%s:%d 个账户,成功 %d、失败 %d,共 %d 次请求(失败 %d),耗时 %.1f 秒%s",
		title, total, okAccounts, total-okAccounts, requests, failures, slowest.Seconds(), weight)
}

func (dm *DataSyncManager) logRefreshResult(title string, r *ManualRefreshResult) {
	level := runtimelog.Success
	if r.Failed > 0 {
		level = runtimelog.Warning
	}
	runtimelog.Addf(level, runtimelog.ModuleREST, "", "", "%s:%d 个账户,成功 %d、失败 %d,耗时 %.1f 秒",
		title, r.Total, r.Succeeded, r.Failed, float64(r.ElapsedMs)/1000)
}

func logSyncError(e SyncError) {
	switch e.Operation {
	case "ws_fallback", "ws_disconnected", "rate_limited":
		return
	case "connect":
		runtimelog.Addf(runtimelog.Error, runtimelog.ModuleSystem, e.Exchange, e.APIKeyLabel, "创建客户端失败: %s", e.Error)
	default:
		if strings.Contains(e.Error, "解析") {
			runtimelog.Addf(runtimelog.Error, runtimelog.ModuleREST, e.Exchange, e.APIKeyLabel, "%s 数据异常: %s", e.Operation, e.Error)
		}
	}
}

var pushReasonNames = map[string]string{
	"ORDER": "成交", "DEPOSIT": "转入", "WITHDRAW": "转出", "FUNDING_FEE": "资金费",
	"ADMIN_DEPOSIT": "系统转入", "ADMIN_WITHDRAW": "系统转出", "MARGIN_TRANSFER": "保证金划转",
	"ASSET_TRANSFER": "资产划转", "WITHDRAW_REJECT": "转出被拒",
}

func describePush(cache *CachedAccountData, push models.AccountPush, accountIDs map[uint]bool) []string {
	reason := pushReasonNames[push.Reason]
	if reason == "" {
		reason = push.Reason
	}
	lines := make([]string, 0)

	hedgeSymbols := make(map[string]bool)
	for _, p := range push.Positions {
		if p.PositionSide == "LONG" || p.PositionSide == "SHORT" {
			hedgeSymbols[p.Symbol] = true
		}
	}
	for _, p := range push.Positions {
		oneWay := p.PositionSide != "LONG" && p.PositionSide != "SHORT"
		if oneWay && hedgeSymbols[p.Symbol] {
			continue
		}
		old := "0"
		for _, item := range cache.Positions {
			if !accountIDs[item.APIKeyID] || item.Symbol != p.Symbol {
				continue
			}
			if oneWay || strings.EqualFold(string(item.Side), p.PositionSide) {
				old = item.Size
			}
		}
		if safeParseFloat(old) == safeParseFloat(p.Amount) {
			continue
		}
		text := fmt.Sprintf("持仓 %s %s → %s", p.Symbol, trimNumber(old), trimNumber(p.Amount))
		if !oneWay {
			text = fmt.Sprintf("持仓 %s(%s)%s → %s", p.Symbol, p.PositionSide, trimNumber(old), trimNumber(p.Amount))
		}
		if safeParseFloat(p.Amount) == 0 {
			text += "(已平仓)"
		}
		lines = append(lines, text+",原因 "+reason)
	}

	for _, b := range push.Balances {
		old := "0"
		for _, item := range cache.FuturesAssets {
			if accountIDs[item.APIKeyID] && strings.EqualFold(item.Asset, b.Asset) {
				old = item.WalletBalance
			}
		}
		if safeParseFloat(old) == safeParseFloat(b.WalletBalance) {
			continue
		}
		lines = append(lines, fmt.Sprintf("合约余额 %s %s → %s,原因 %s", b.Asset, trimNumber(old), trimNumber(b.WalletBalance), reason))
	}
	return lines
}

func trimNumber(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-" {
		return "0"
	}
	return s
}

var orderStatusNames = map[models.OrderStatus]string{
	models.OrderStatusNew: "新建", models.OrderStatusPartiallyFilled: "部分成交", models.OrderStatusFilled: "全部成交",
	models.OrderStatusCanceled: "已撤销", models.OrderStatusRejected: "被拒绝", models.OrderStatusExpired: "已过期",
}

func (dm *DataSyncManager) logOrderPush(keyID uint, order models.OrderInfoData) {
	status := orderStatusNames[order.Status]
	if status == "" {
		status = string(order.Status)
	}
	text := "条件单 " + order.Symbol
	if !order.IsAlgo {
		side := string(order.Side)
		if order.Side == models.OrderSideBuy {
			side = "买"
		} else if order.Side == models.OrderSideSell {
			side = "卖"
		}
		text = fmt.Sprintf("委托 %s %s %s@%s", order.Symbol, side, trimNumber(order.Quantity), trimNumber(order.Price))
	}
	runtimelog.Addf(runtimelog.Info, runtimelog.ModulePush, string(order.Exchange), dm.accountName(keyID), "%s:%s(单号 %s)", text, status, order.OrderID)
}
