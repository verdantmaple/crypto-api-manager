<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch, h } from 'vue'
import {
  NCard,
  NTabs,
  NTabPane,
  NDataTable,
  NButton,
  NIcon,
  NSpace,
  NTag,
  NEmpty,
  NSpin,
  NText,
  NTooltip,
  NAlert,
  NGrid,
  NGi,
  NSelect,
  NInput,
  NRadioGroup,
  NRadioButton,
  NSlider,
  useMessage,
  useDialog,
  type DataTableColumns,
} from 'naive-ui'
import {
  RefreshOutline,
  TimeOutline,
  WalletOutline,
  TrendingUpOutline,
  TrendingDownOutline,
} from '@vicons/ionicons5'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { usePositionStore } from '@/stores/position'
import { useSettingsStore } from '@/stores/settings'
import { useLogStore } from '@/stores/log'
import { useAPIStore } from '@/stores/api'
import { formatBeijing } from '@/composables/beijingTime'
import { useAccountGroups, compareExchange, ACCOUNT_LIST_HIDDEN_EXCHANGES } from '@/composables/useAccountGroups'
import { buildProtectionIndex } from '@/composables/openOrderFormat'
import AccountListPanel, { type AccountListItem, type AccountListSummary } from '@/components/positions/AccountListPanel.vue'
import OpenOrdersPanel from '@/components/positions/OpenOrdersPanel.vue'
import TpSlModal, { type TpSlTab } from '@/components/positions/TpSlModal.vue'
import PositionHistoryPanel from '@/components/positions/PositionHistoryPanel.vue'
import OrderHistoryPanel from '@/components/positions/OrderHistoryPanel.vue'
import TradeDetailPanel from '@/components/positions/TradeDetailPanel.vue'
import FeeSummaryPanel from '@/components/positions/FeeSummaryPanel.vue'
import MarginModePanel from '@/components/positions/MarginModePanel.vue'
import { DataSyncManager, ExchangeService } from '@services/index'
import type { HistoryAccount, Position, SpotAsset, TradeDetailTarget } from '@/types'
import {
  PositionSide as BindingPositionSide,
  PlaceOrderRequest as BindingPlaceOrderRequest,
  OrderSide as BindingOrderSide,
  OrderType as BindingOrderType,
} from '@models'
import { BatchCloseRequest as BindingBatchCloseRequest } from '@services/models'

const message = useMessage()
const dialogApi = useDialog()
const authStore = useAuthStore()
const positionStore = usePositionStore()
const settingsStore = useSettingsStore()
const log = useLogStore()

const route = useRoute()
const apiStore = useAPIStore()
const { groups: accountGroups, groupByKeyId, accountKeyOfKeyId } = useAccountGroups()

const loading = ref(false)
const STAT_CARD_CONTENT_STYLE = { padding: '10px 14px' }
const closingIds = ref<Set<string>>(new Set())
const sellingAssetIds = ref<Set<string>>(new Set())
const groupBy = ref<'flat' | 'exchange'>('flat')
const checkedPositionKeys = ref<string[]>([])
const batchClosing = ref(false)

const prevPnlMap = ref<Map<string, number>>(new Map())
const flashMap = ref<Map<string, 'up' | 'down'>>(new Map())
let flashTimer: ReturnType<typeof setTimeout> | null = null

function posKey(p: Position) {
  return `${p.api_key_id}-${p.symbol}-${p.side}`
}

function spotAssetKey(row: SpotAsset) {
  return `${row.api_key_id}-${row.asset}`
}

watch(() => positionStore.positions, (newPositions) => {
  const newFlashMap = new Map<string, 'up' | 'down'>()
  for (const p of newPositions) {
    const key = posKey(p)
    const prev = prevPnlMap.value.get(key)
    const curr = parseFloat(p.unrealized_pnl || '0')
    if (prev !== undefined) {
      if (curr > prev + 0.001) newFlashMap.set(key, 'up')
      else if (curr < prev - 0.001) newFlashMap.set(key, 'down')
    }
    prevPnlMap.value.set(key, curr)
  }
  flashMap.value = newFlashMap
  if (flashTimer) clearTimeout(flashTimer)
  if (newFlashMap.size > 0) {
    flashTimer = setTimeout(() => {
      flashMap.value = new Map()
    }, 800)
  }
}, { deep: true })

async function loadData(options: { showLoading?: boolean } = {}) {
  if (!authStore.userId) return
  const showLoading = options.showLoading ?? true
  if (showLoading) loading.value = true
  try {
    const tasks: Promise<unknown>[] = [
      refreshPositionsViaSync(),
      positionStore.loadCachedSpotAssets(authStore.userId),
    ]
    if (showLoading) {
      tasks.push(refreshOrdersViaSync([]))
    }
    await Promise.all(tasks)
  } finally {
    if (showLoading) loading.value = false
  }
}

async function refreshOrdersViaSync(keyIds: number[]) {
  try {
    await DataSyncManager.RefreshOrdersNow(keyIds)
  } catch (e: any) {
    const msg = e?.message || String(e)
    if (msg.includes('正在刷新委托')) return
    console.warn('RefreshOrdersNow failed:', msg)
  }
}

async function refreshAfterClose(keyIds: number[]) {
  const ids = Array.from(new Set(keyIds.filter((id) => id > 0)))
  if (!ids.length) return
  try {
    await DataSyncManager.RefreshPositionsAfterClose(ids)
  } catch (e: any) {
    console.warn('RefreshPositionsAfterClose failed:', e?.message || String(e))
  }
}

function onOrdersCancelled(keyIds: number[]) {
  if (!keyIds.length) return
  setTimeout(async () => {
    try {
      await DataSyncManager.RefreshOrdersAfterCancel(keyIds)
    } catch (e: any) {
      console.warn('RefreshOrdersAfterCancel failed:', e?.message || String(e))
    }
  }, 800)
}

async function refreshPositionsViaSync() {
  if (!authStore.userId) return
  try {
    await DataSyncManager.RefreshPositionsNow()
  } catch (e: any) {
    const msg = e?.message || String(e)
    if (msg.includes('正在刷新持仓')) {
      return
    }
    console.warn('RefreshPositionsNow failed, fall back to direct query:', msg)
    await positionStore.loadPositions(authStore.userId)
  }
}

async function ensureSyncStarted() {
  if (!authStore.userId) return
  try {
    const status = await DataSyncManager.GetSyncStatus()
    if (!status?.is_running) {
      await DataSyncManager.StartSync(authStore.userId)
    }
  } catch {
  }
}

async function loadFromCache() {
  if (!authStore.userId) return
  try {
    const data = await DataSyncManager.GetCachedData(authStore.userId)
    positionStore.applyCachedData(data)
  } catch (e: any) {
    console.warn('GetCachedData failed:', e?.message || String(e))
  }
}

const lastUpdatedText = computed(() => {
  const t = positionStore.lastUpdated
  if (!t) return '--'
  return formatBeijing(t).slice(11)
})

async function refreshData() {
  await loadData({ showLoading: true })
}

const selectedAccount = ref<string>('all')
type DetailTab = 'futures' | 'orders' | 'spot' | 'history' | 'history_orders' | 'trade_detail' | 'fee_summary' | 'margin_mode'
const HISTORY_TABS: DetailTab[] = ['history', 'history_orders', 'trade_detail', 'fee_summary', 'margin_mode']
const activeTab = ref<DetailTab>('futures')

const listExchanges = computed<string[]>(() => {
  const set = new Set<string>()
  for (const g of accountGroups.value) {
    const ex = String(g.exchange).toLowerCase()
    if (!ACCOUNT_LIST_HIDDEN_EXCHANGES.includes(ex)) set.add(ex)
  }
  return Array.from(set).sort(compareExchange)
})

const selectedExchanges = ref<string[]>([])

watch(listExchanges, (list, oldList) => {
  const old = new Set(oldList || [])
  const kept = selectedExchanges.value.filter((ex) => list.includes(ex))
  const added = list.filter((ex) => !old.has(ex))
  const next = list.filter((ex) => kept.includes(ex) || added.includes(ex))
  selectedExchanges.value = next.length > 0 ? next : [...list]
}, { immediate: true })

function inScope(exchange: string, keyId: number): boolean {
  if (!selectedExchanges.value.includes(String(exchange).toLowerCase())) return false
  return selectedAccount.value === 'all' || accountKeyOfKeyId(keyId) === selectedAccount.value
}

const selectedGroup = computed(() => accountGroups.value.find((g) => g.groupKey === selectedAccount.value))

watch(accountGroups, (list) => {
  if (selectedAccount.value !== 'all' && list.length > 0 && !list.some((g) => g.groupKey === selectedAccount.value)) {
    selectedAccount.value = 'all'
  }
})

watch(selectedExchanges, (list) => {
  const group = selectedGroup.value
  if (group && !list.includes(String(group.exchange).toLowerCase())) {
    selectedAccount.value = 'all'
  }
})

watch([selectedAccount, selectedExchanges], () => {
  checkedPositionKeys.value = []
})

function applyRouteQuery() {
  const rawAccount = route.query.account
  const accountId = Number(Array.isArray(rawAccount) ? rawAccount[0] : rawAccount)
  if (Number.isFinite(accountId) && accountId > 0) {
    const group = groupByKeyId.value.get(accountId)
    const ex = group ? String(group.exchange).toLowerCase() : ''
    if (group && listExchanges.value.includes(ex)) {
      if (!selectedExchanges.value.includes(ex)) {
        selectedExchanges.value = listExchanges.value.filter((e) => e === ex || selectedExchanges.value.includes(e))
      }
      selectedAccount.value = group.groupKey
    }
  }
  const rawTab = route.query.tab
  const tab = String(Array.isArray(rawTab) ? rawTab[0] : rawTab || '')
  if (tab === 'futures' || tab === 'orders' || tab === 'spot' || tab === 'history' || tab === 'history_orders' || tab === 'fee_summary') {
    activeTab.value = tab
  }
}
watch(() => route.query, applyRouteQuery)

const historyAccount = computed<HistoryAccount | null>(() => {
  const g = selectedGroup.value
  if (!g) return null
  return { name: g.name, exchange: String(g.exchange), primaryId: g.primaryId }
})

const historyExtraSymbols = computed<string[]>(() => {
  const g = selectedGroup.value
  if (!g) return []
  const ids = new Set(g.keyIds)
  const set = new Set<string>()
  for (const o of positionStore.openOrders) {
    if (ids.has(o.api_key_id) && o.symbol) set.add(o.symbol.toUpperCase())
  }
  return Array.from(set).sort()
})

const tradeDetailTarget = ref<TradeDetailTarget | null>(null)
watch(selectedAccount, () => { tradeDetailTarget.value = null })

function onOpenTradeDetail(target: TradeDetailTarget) {
  tradeDetailTarget.value = target
  activeTab.value = 'trade_detail'
}

const visiblePositions = computed(() => positionStore.positions.filter((p) => inScope(p.exchange, p.api_key_id)))
const visibleOrders = computed(() => positionStore.openOrders.filter((o) => inScope(o.exchange, o.api_key_id)))

const filteredAssets = computed(() => {
  const excluded = settingsStore.getExcludedStablecoins()
  return positionStore.getFilteredAssets(excluded).filter((a) => inScope(a.exchange, a.api_key_id))
})

const protectionOf = computed(() => buildProtectionIndex(positionStore.openOrders, accountKeyOfKeyId))

function hasNoStopLoss(p: Position): boolean {
  const prot = protectionOf.value(p)
  return prot.sl.length === 0 && prot.trailing.length === 0
}
const unprotectedPositions = computed(() => visiblePositions.value.filter(hasNoStopLoss))

const totalPnl = computed(() => visiblePositions.value.reduce((sum, p) => sum + parseFloat(p.unrealized_pnl || '0'), 0))
const totalNotional = computed(() => visiblePositions.value.reduce((sum, p) => sum + Math.abs(parseFloat(p.notional || '0')), 0))
const avgRoe = computed(() => {
  const pos = visiblePositions.value
  if (pos.length === 0) return 0
  const sum = pos.reduce((acc, p) => acc + parseFloat(p.roe || '0'), 0)
  return sum / pos.length
})
const conditionalOrderCount = computed(() => visibleOrders.value.filter((o) => o.category && o.category !== 'normal').length)

const accountItems = computed<AccountListItem[]>(() => {
  const stats = new Map<string, { pos: number; orders: number; pnl: number }>()
  const statOf = (key: string) => {
    let s = stats.get(key)
    if (!s) {
      s = { pos: 0, orders: 0, pnl: 0 }
      stats.set(key, s)
    }
    return s
  }
  for (const p of positionStore.positions) {
    const s = statOf(accountKeyOfKeyId(p.api_key_id))
    s.pos++
    s.pnl += parseFloat(p.unrealized_pnl || '0')
  }
  for (const o of positionStore.openOrders) {
    statOf(accountKeyOfKeyId(o.api_key_id)).orders++
  }

  const items: AccountListItem[] = []
  for (const g of accountGroups.value) {
    const ex = String(g.exchange).toLowerCase()
    if (!listExchanges.value.includes(ex)) continue
    const s = stats.get(g.groupKey)
    if (!g.isActive && !s) continue
    items.push({
      key: g.groupKey,
      name: g.name,
      exchange: ex,
      parentKey: g.parentGroupKey,
      posCount: s?.pos || 0,
      orderCount: s?.orders || 0,
      pnl: s && s.pos > 0 ? s.pnl : null,
    })
  }
  return items
})

const allAccountSummary = computed<AccountListSummary>(() => {
  const positions = positionStore.positions.filter((p) => selectedExchanges.value.includes(String(p.exchange).toLowerCase()))
  const orders = positionStore.openOrders.filter((o) => selectedExchanges.value.includes(String(o.exchange).toLowerCase()))
  const pnl = positions.reduce((sum, p) => sum + parseFloat(p.unrealized_pnl || '0'), 0)
  return { posCount: positions.length, orderCount: orders.length, pnl: positions.length > 0 ? pnl : null }
})

function accountNameOf(keyId: number): string {
  const group = accountGroups.value.find((g) => g.keyIds.includes(keyId))
  return group?.name || `#${keyId}`
}

const detailTitle = computed(() => (selectedGroup.value ? selectedGroup.value.name : '全部账户'))
const detailSubtitle = computed(() => (selectedGroup.value
  ? selectedGroup.value.exchange.toUpperCase()
  : `范围:${selectedExchanges.value.map((ex) => ex.toUpperCase()).join('、')}`))

interface PositionGroup {
  exchange: string
  positions: Position[]
  totalPnl: number
  totalNotional: number
}

const groupedPositions = computed<PositionGroup[]>(() => {
  const groups = new Map<string, PositionGroup>()
  for (const p of visiblePositions.value) {
    const ex = p.exchange
    if (!groups.has(ex)) {
      groups.set(ex, { exchange: ex, positions: [], totalPnl: 0, totalNotional: 0 })
    }
    const g = groups.get(ex)!
    g.positions.push(p)
    g.totalPnl += parseFloat(p.unrealized_pnl || '0')
    g.totalNotional += Math.abs(parseFloat(p.notional || '0'))
  }
  return Array.from(groups.values())
})

function liqDistancePct(row: Position): number {
  const mark = parseFloat(row.mark_price || '0')
  const liq = parseFloat(row.liq_price || '0')
  if (mark <= 0 || liq <= 0) return -1
  return Math.abs(mark - liq) / mark * 100
}

function riskType(pct: number): 'success' | 'warning' | 'error' | 'default' {
  if (pct < 0) return 'default'
  if (pct > 20) return 'success'
  if (pct > 5) return 'warning'
  return 'error'
}

function riskLabel(pct: number): string {
  if (pct < 0) return '无数据'
  if (pct > 50) return '安全'
  if (pct > 20) return '低风险'
  if (pct > 5) return '中风险'
  return '高风险'
}

const closePercentMarks = {
  25: '25%',
  50: '50%',
  75: '75%',
  100: '100%',
}

type CloseOrderType = 'market' | 'limit'

function toBindingPositionSide(side: Position['side']): BindingPositionSide {
  if (side === 'long') return BindingPositionSide.PositionSideLong
  if (side === 'short') return BindingPositionSide.PositionSideShort
  return BindingPositionSide.PositionSideBoth
}

function toCloseOrderSide(side: Position['side']): BindingOrderSide {
  if (side === 'long') return BindingOrderSide.OrderSideSell
  return BindingOrderSide.OrderSideBuy
}

function clampClosePercent(value: number): number {
  if (!Number.isFinite(value)) return 100
  return Math.max(1, Math.min(100, Math.round(value)))
}

function calculateCloseQuantity(rawSize: string, percent: number): string {
  const size = Math.abs(parseFloat(rawSize || '0'))
  if (!Number.isFinite(size) || size <= 0) return ''
  const qty = size * clampClosePercent(percent) / 100
  if (!Number.isFinite(qty) || qty <= 0) return ''
  return qty.toFixed(12).replace(/\.?0+$/, '')
}

function isValidPositiveNumber(value: string): boolean {
  if (!value) return false
  const n = parseFloat(value)
  return Number.isFinite(n) && n > 0
}

function quickClose(row: Position) {
  if (!row.api_key_id || !authStore.userId) {
    message.error('缺少 API Key 或用户信息，无法平仓')
    return
  }
  const sideText = row.side === 'long' ? '多仓' : '空仓'
  const closePercent = ref<number>(100)
  const closeOrderType = ref<CloseOrderType>('market')
  const limitPrice = ref((row.mark_price || '').trim())
  const loadingPrice = ref(false)
  const closeQuantity = computed(() => calculateCloseQuantity(row.size, closePercent.value))

  const fetchLatestPrice = async (silent = false) => {
    if (!row.api_key_id) return
    loadingPrice.value = true
    try {
      const price = await ExchangeService.GetPrice(row.api_key_id, row.symbol)
      if (price) {
        limitPrice.value = price
        if (!silent) message.success(`已更新最新价格: ${price}`)
      }
    } catch (e: any) {
      if (!silent) message.error(`获取最新价格失败: ${e?.message || String(e)}`)
    } finally {
      loadingPrice.value = false
    }
  }

  if (!limitPrice.value) {
    void fetchLatestPrice(true)
  }

  dialogApi.warning({
    title: '快速平仓确认',
    content: () => h('div', { style: 'line-height: 1.9; width: 420px; max-width: calc(88vw - 12px); box-sizing: border-box; padding-right: 16px; overflow-x: hidden;' }, [
      h('p', {}, [h('strong', {}, '交易所: '), `${row.exchange.toUpperCase()} (${row.api_key_label})`]),
      h('p', {}, [h('strong', {}, '交易对: '), row.symbol]),
      h('p', {}, [h('strong', {}, '方向: '), sideText]),
      h('p', {}, [h('strong', {}, '当前持仓: '), row.size]),
      h('p', {}, [h('strong', {}, '平仓比例: '), `${closePercent.value}%`]),
      h(NSlider, {
        value: closePercent.value,
        min: 1,
        max: 100,
        step: 1,
        marks: closePercentMarks,
        style: 'width: calc(100% - 22px); margin-right: 22px; box-sizing: border-box;',
        'onUpdate:value': (val: number | [number, number]) => {
          const next = Array.isArray(val) ? val[0] : val
          closePercent.value = clampClosePercent(next)
        },
      }),
      h('p', { style: 'margin-top: 10px;' }, [h('strong', {}, '预计平仓数量: '), closeQuantity.value || '--']),
      h('div', { style: 'margin-top: 10px;' }, [
        h('strong', {}, '委托类型: '),
        h(NRadioGroup, {
          value: closeOrderType.value,
          size: 'small',
          'onUpdate:value': (val: CloseOrderType) => {
            closeOrderType.value = val
            if (val === 'limit' && !limitPrice.value) {
              void fetchLatestPrice(true)
            }
          },
        }, {
          default: () => [
            h(NRadioButton, { value: 'market' }, { default: () => '市价' }),
            h(NRadioButton, { value: 'limit' }, { default: () => '限价' }),
          ],
        }),
      ]),
      closeOrderType.value === 'limit'
        ? h('div', { style: 'margin-top: 8px;' }, [
          h(NSpace, { align: 'center', size: 8 }, {
            default: () => [
              h(NInput, {
                value: limitPrice.value,
                clearable: true,
                placeholder: '请输入限价',
                style: 'width: 200px;',
                'onUpdate:value': (val: string) => {
                  limitPrice.value = (val || '').trim()
                },
              }),
              h(NButton, {
                size: 'small',
                loading: loadingPrice.value,
                onClick: () => {
                  void fetchLatestPrice(false)
                },
              }, { default: () => '最新价' }),
            ],
          }),
          h('div', { style: 'margin-top: 4px; font-size: 12px; color: var(--n-text-color-3);' }, `参考标记价: ${row.mark_price || '--'}`),
        ])
        : null,
      h(NAlert, {
        type: 'warning',
        showIcon: false,
        style: 'margin-top: 12px; max-width: 100%; width: calc(100% - 8px); box-sizing: border-box; overflow: hidden;',
      }, {
        default: () => h('div', { style: 'line-height: 1.6; white-space: normal; overflow-wrap: anywhere; word-break: break-all;' }, closeOrderType.value === 'market'
          ? '市价：按所选比例立即平仓。'
          : '限价：按所选比例提交平仓单，请确认价格和数量。'),
      }),
    ]),
    positiveText: '确认平仓',
    negativeText: '取消',
    onPositiveClick: async () => {
      const qty = closeQuantity.value
      if (!isValidPositiveNumber(qty)) {
        message.error('请调整平仓比例，当前平仓数量无效')
        return false
      }
      const orderType = closeOrderType.value === 'market'
        ? BindingOrderType.OrderTypeMarket
        : BindingOrderType.OrderTypeLimit
      const price = closeOrderType.value === 'limit' ? limitPrice.value.trim() : ''
      if (closeOrderType.value === 'limit' && !isValidPositiveNumber(price)) {
        message.error('请输入有效的限价价格')
        return false
      }

      const key = posKey(row)
      closingIds.value.add(key)
      try {
        const req = new BindingPlaceOrderRequest({
          api_key_id: row.api_key_id,
          market: 'futures',
          symbol: row.symbol,
          side: toCloseOrderSide(row.side),
          type: orderType,
          position_side: toBindingPositionSide(row.side),
          price,
          quantity: qty,
          stop_price: '',
          leverage: 0,
          reduce_only: true,
          time_in_force: closeOrderType.value === 'limit' ? 'GTC' : '',
        })
        const resp = await ExchangeService.PlaceOrder(authStore.userId!, req)
        if (!resp) {
          throw new Error('交易所返回为空')
        }
        message.success(`平仓成功: ${row.symbol} ${sideText}`)
        log.success(
          'trade',
          `快速平仓成功: ${row.symbol} ${sideText}`,
          `比例: ${closePercent.value}%, 数量: ${qty}, 类型: ${closeOrderType.value === 'market' ? '市价' : '限价'}`,
        )
        await refreshAfterClose([row.api_key_id])
      } catch (e: any) {
        const errMsg = e?.message || String(e)
        message.error(`平仓失败: ${errMsg}`)
        log.error('trade', `快速平仓失败: ${row.symbol}`, errMsg)
      } finally {
        closingIds.value.delete(key)
      }
    },
  })
}

function getSelectedPositions(): Position[] {
  return positionStore.positions.filter(p => checkedPositionKeys.value.includes(posKey(p)))
}

function batchClose() {
  if (!authStore.userId) {
    message.error('用户未登录')
    return
  }

  const selected = getSelectedPositions()
  if (selected.length === 0) {
    message.warning('请先选择要平仓的持仓')
    return
  }

  dialogApi.warning({
    title: `批量平仓确认 (${selected.length} 个持仓)`,
    content: () => h('div', { style: 'line-height: 2' }, [
      ...selected.map(row => h('p', {}, `${row.exchange.toUpperCase()} ${row.symbol} ${row.side === 'long' ? '多' : '空'} ${row.size}`)),
      h(NAlert, { type: 'warning', style: 'margin-top: 12px' }, {
        default: () => `将以市价单全部平仓 ${selected.length} 个持仓，此操作不可撤销。`,
      }),
    ]),
    positiveText: `确认全部平仓 (${selected.length})`,
    negativeText: '取消',
    onPositiveClick: async () => {
      batchClosing.value = true
      try {
        const reqs: BindingBatchCloseRequest[] = selected.map((row) => new BindingBatchCloseRequest({
          api_key_id: row.api_key_id,
          symbol: row.symbol,
          side: toBindingPositionSide(row.side),
          quantity: row.size,
          market: 'futures',
        }))

        const results = await ExchangeService.BatchClosePositions(authStore.userId!, reqs)
        const successCount = results.filter((r: any) => r.success).length
        const failCount = results.length - successCount
        if (failCount === 0) {
          message.success(`全部平仓成功 (${successCount}/${results.length})`)
        } else {
          message.warning(`平仓完成: ${successCount} 成功, ${failCount} 失败`)
        }
        log.success('trade', `批量平仓: ${successCount}/${results.length} 成功`)
        checkedPositionKeys.value = []
        await refreshAfterClose(selected.map((row) => row.api_key_id))
      } catch (e: any) {
        message.error(`批量平仓失败: ${e?.message || '未知错误'}`)
      } finally {
        batchClosing.value = false
      }
    },
  })
}

const tpslShow = ref(false)
const tpslPosition = ref<Position | null>(null)
const tpslTab = ref<TpSlTab>('position')

function openTpSl(row: Position, tab: TpSlTab) {
  tpslPosition.value = row
  tpslTab.value = tab
  tpslShow.value = true
}

const tpslPositionLive = computed<Position | null>(() => {
  const opened = tpslPosition.value
  if (!opened) return null
  const key = posKey(opened)
  return positionStore.positions.find((p) => posKey(p) === key) || opened
})

function onTpSlChanged(keyId: number) {
  setTimeout(async () => {
    try {
      await DataSyncManager.RefreshOrdersAfterCancel([keyId])
    } catch (e: any) {
      console.warn('RefreshOrdersAfterCancel after TP/SL failed:', e?.message || String(e))
    }
  }, 800)
}

function cellTwoLines(first: ReturnType<typeof h> | string, second: ReturnType<typeof h> | string) {
  return h('div', { class: 'cell-2l' }, [
    h('div', { class: 'cell-l1' }, [first]),
    h('div', { class: 'cell-l2' }, [second]),
  ])
}

function absText(value: string): string {
  return (value || '').replace(/^-/, '')
}

const positionColumns: DataTableColumns<Position> = [
  { type: 'selection', width: 40 },
  {
    title: '仓位',
    key: 'symbol',
    width: 200,
    sorter: 'default',
    render: (row) => {
      const sideTag = h(NTag, { size: 'tiny', bordered: false, type: row.side === 'long' ? 'success' : 'error', style: 'margin-left: 6px' },
        { default: () => `${row.side === 'long' ? '多' : '空'} ${row.leverage}x` })
      const margin = row.margin_type === 'cross' ? '全仓' : '逐仓'
      const second = selectedAccount.value === 'all'
        ? `${row.exchange.toUpperCase()} · ${accountNameOf(row.api_key_id)} · ${margin}`
        : margin
      return cellTwoLines(h('span', {}, [h('b', {}, row.symbol), sideTag]), second)
    },
  },
  {
    title: '未实现盈亏',
    key: 'unrealized_pnl',
    width: 120,
    sorter: (a: Position, b: Position) => parseFloat(a.unrealized_pnl || '0') - parseFloat(b.unrealized_pnl || '0'),
    render: (row) => {
      const val = parseFloat(row.unrealized_pnl || '0')
      const roe = parseFloat(row.roe || '0')
      const flash = flashMap.value.get(posKey(row))
      const pnl = h('span', { class: ['pnl-value', flash && `flash-${flash}`].filter(Boolean) }, [
        h(NText, { type: val >= 0 ? 'success' : 'error', strong: true }, { default: () => val >= 0 ? `+${val.toFixed(2)}` : val.toFixed(2) }),
      ])
      return cellTwoLines(pnl, `ROE ${roe >= 0 ? '+' : ''}${roe.toFixed(2)}%`)
    },
  },
  {
    title: '开仓 / 标记',
    key: 'entry_price',
    width: 130,
    render: (row) => cellTwoLines(
      row.entry_price,
      h('span', { class: 'mark-price-cell' }, [row.mark_price, h('span', { class: 'live-dot' })]),
    ),
  },
  {
    title: '数量 / 价值',
    key: 'size',
    width: 120,
    render: (row) => {
      const notional = Math.abs(parseFloat(row.notional || '0'))
      return cellTwoLines(absText(row.size), notional > 0 ? `${notional.toFixed(2)} U` : '--')
    },
  },
  {
    title: '止盈 / 止损',
    key: 'tpsl',
    width: 200,
    render: (row) => {
      const prot = protectionOf.value(row)
      const tags: ReturnType<typeof h>[] = []
      const clickable = (type: 'success' | 'error' | 'warning' | 'info' | 'default', text: string, tab: TpSlTab, bordered = false) =>
        h(NTag, {
          size: 'tiny',
          bordered,
          type,
          class: 'tpsl-tag',
          onClick: () => openTpSl(row, tab),
        }, { default: () => text })
      const pushPrices = (prices: string[], label: string, type: 'success' | 'error') => {
        prices.slice(0, 2).forEach((px) => tags.push(clickable(type, `${label} ${px}`, 'position')))
        if (prices.length > 2) tags.push(clickable(type, `+${prices.length - 2}`, 'position'))
      }
      pushPrices(prot.tp, '止盈', 'success')
      pushPrices(prot.sl, '止损', 'error')
      prot.trailing.slice(0, 1).forEach((text) => tags.push(clickable('info', `追踪 ${text}`, 'trailing')))
      if (prot.tp.length === 0) tags.push(clickable('default', '无止盈', 'position'))
      if (prot.sl.length === 0 && prot.trailing.length === 0) tags.push(clickable('warning', '无止损', 'position', true))
      return h(NSpace, { size: 4, wrap: true }, { default: () => tags })
    },
  },
  {
    title: '强平',
    key: 'liq_distance',
    width: 100,
    sorter: (a: Position, b: Position) => liqDistancePct(a) - liqDistancePct(b),
    render: (row) => {
      const pct = liqDistancePct(row)
      const tag = h(NTooltip, {}, {
        trigger: () => h(NTag, { size: 'tiny', type: riskType(pct), bordered: false }, { default: () => pct < 0 ? '--' : `${pct.toFixed(1)}%` }),
        default: () => h('div', { style: 'line-height: 1.6' }, [
          h('div', {}, `风险等级: ${riskLabel(pct)}`),
          h('div', {}, `强平价格: ${row.liq_price || '--'}`),
          h('div', {}, `标记价格: ${row.mark_price || '--'}`),
        ]),
      })
      return cellTwoLines(tag, row.liq_price || '--')
    },
  },
  {
    title: '操作',
    key: 'actions',
    width: 150,
    fixed: 'right',
    render: (row) => h(NSpace, { size: 6, wrap: false }, {
      default: () => [
        h(
          NButton,
          {
            size: 'small',
            type: 'error',
            ghost: true,
            loading: closingIds.value.has(posKey(row)),
            onClick: () => quickClose(row),
          },
          { default: () => '平仓' },
        ),
        h(NButton, { size: 'small', onClick: () => openTpSl(row, 'position') }, { default: () => '止盈止损' }),
      ],
    }),
  },
]

const flatColumns = computed<DataTableColumns<Position>>(() => positionColumns)
const flatScrollX = computed(() => 1060)

const groupedColumns = computed<DataTableColumns<Position>>(() =>
  positionColumns.filter((column) => {
    if ('key' in column) {
      return column.key !== 'exchange' && column.key !== 'actions' && column.key !== 'selection'
    }
    return false
  }),
)

const nonSellableSpotAssets = new Set(['USDT', 'USDC', 'BUSD', 'FDUSD', 'TUSD', 'USDP', 'USD'])

function canQuickSellSpot(row: SpotAsset): boolean {
  const free = parseFloat(row.free || '0')
  if (!row.api_key_id || free <= 0) return false
  return !nonSellableSpotAssets.has(row.asset.toUpperCase())
}

function spotSellSymbol(row: SpotAsset): string {
  return `${row.asset.toUpperCase()}USDT`
}

type SpotSellOrderType = 'market' | 'limit'

const spotSellPercentMarks = {
  25: '25%',
  50: '50%',
  75: '75%',
  100: '100%',
}

function calculateSellQuantity(freeBalance: string, percent: number): string {
  const bal = parseFloat(freeBalance || '0')
  if (!Number.isFinite(bal) || bal <= 0) return ''
  const clamped = Math.max(1, Math.min(100, Math.round(percent)))
  const qty = bal * clamped / 100
  if (!Number.isFinite(qty) || qty <= 0) return ''
  return qty.toFixed(12).replace(/\.?0+$/, '')
}

function quickSellSpot(row: SpotAsset) {
  if (!authStore.userId) {
    message.error('用户未登录，无法卖出')
    return
  }
  if (!canQuickSellSpot(row)) {
    message.warning('该资产当前不可执行一键卖出')
    return
  }

  const symbol = spotSellSymbol(row)
  const sellOrderType = ref<SpotSellOrderType>('market')
  const sellPercent = ref<number>(100)
  const limitPrice = ref('')
  const loadingPrice = ref(false)
  const sellQuantity = computed(() => calculateSellQuantity(row.free, sellPercent.value))

  const fetchLatestPrice = async (silent = false) => {
    if (!row.api_key_id) return
    loadingPrice.value = true
    try {
      const price = await ExchangeService.GetPrice(row.api_key_id, symbol)
      if (price) {
        limitPrice.value = price
        if (!silent) message.success(`已更新最新价格: ${price}`)
      }
    } catch (e: any) {
      if (!silent) message.error(`获取最新价格失败: ${e?.message || String(e)}`)
    } finally {
      loadingPrice.value = false
    }
  }

  void fetchLatestPrice(true)

  dialogApi.warning({
    title: '现货卖出确认',
    content: () => h('div', { style: 'line-height: 1.9; width: 420px; max-width: calc(88vw - 12px); box-sizing: border-box; padding-right: 16px; overflow-x: hidden;' }, [
      h('p', {}, [h('strong', {}, '交易所: '), `${row.exchange.toUpperCase()} (${row.api_key_label})`]),
      h('p', {}, [h('strong', {}, '币种: '), row.asset.toUpperCase()]),
      h('p', {}, [h('strong', {}, '交易对: '), symbol]),
      h('p', {}, [h('strong', {}, '可用余额: '), row.free]),
      h('p', {}, [h('strong', {}, '卖出比例: '), `${sellPercent.value}%`]),
      h(NSlider, {
        value: sellPercent.value,
        min: 1,
        max: 100,
        step: 1,
        marks: spotSellPercentMarks,
        style: 'width: calc(100% - 22px); margin-right: 22px; box-sizing: border-box;',
        'onUpdate:value': (val: number | [number, number]) => {
          const next = Array.isArray(val) ? val[0] : val
          sellPercent.value = Math.max(1, Math.min(100, Math.round(next)))
        },
      }),
      h('p', { style: 'margin-top: 10px;' }, [h('strong', {}, '卖出数量: '), sellQuantity.value || '--']),
      h('div', { style: 'margin-top: 10px;' }, [
        h('strong', {}, '委托类型: '),
        h(NRadioGroup, {
          value: sellOrderType.value,
          size: 'small',
          'onUpdate:value': (val: SpotSellOrderType) => {
            sellOrderType.value = val
            if (val === 'limit' && !limitPrice.value) {
              void fetchLatestPrice(true)
            }
          },
        }, {
          default: () => [
            h(NRadioButton, { value: 'market' }, { default: () => '市价' }),
            h(NRadioButton, { value: 'limit' }, { default: () => '限价' }),
          ],
        }),
      ]),
      sellOrderType.value === 'limit'
        ? h('div', { style: 'margin-top: 8px;' }, [
          h(NSpace, { align: 'center', size: 8 }, {
            default: () => [
              h(NInput, {
                value: limitPrice.value,
                clearable: true,
                placeholder: '请输入限价',
                style: 'width: 200px;',
                'onUpdate:value': (val: string) => {
                  limitPrice.value = (val || '').trim()
                },
              }),
              h(NButton, {
                size: 'small',
                loading: loadingPrice.value,
                onClick: () => {
                  void fetchLatestPrice(false)
                },
              }, { default: () => '最新价' }),
            ],
          }),
          limitPrice.value
            ? h('div', { style: 'margin-top: 4px; font-size: 12px; color: var(--n-text-color-3);' }, `当前最新价: ${limitPrice.value}`)
            : null,
        ])
        : null,
      h(NAlert, {
        type: 'warning',
        showIcon: false,
        style: 'margin-top: 12px; max-width: 100%; width: calc(100% - 8px); box-sizing: border-box; overflow: hidden;',
      }, {
        default: () => h('div', { style: 'line-height: 1.6; white-space: normal; overflow-wrap: anywhere; word-break: break-all;' }, sellOrderType.value === 'market'
          ? '市价：按所选比例立即卖出。'
          : '限价：按所选比例和指定价格挂单卖出，成交前可撤单。'),
      }),
    ]),
    positiveText: '确认卖出',
    negativeText: '取消',
    onPositiveClick: async () => {
      const qty = sellQuantity.value
      if (!isValidPositiveNumber(qty)) {
        message.error('请调整卖出比例，当前卖出数量无效')
        return false
      }
      const orderType = sellOrderType.value === 'market'
        ? BindingOrderType.OrderTypeMarket
        : BindingOrderType.OrderTypeLimit
      const price = sellOrderType.value === 'limit' ? limitPrice.value.trim() : ''
      if (sellOrderType.value === 'limit' && !isValidPositiveNumber(price)) {
        message.error('请输入有效的限价价格')
        return false
      }

      const key = spotAssetKey(row)
      sellingAssetIds.value.add(key)
      try {
        const req = new BindingPlaceOrderRequest({
          api_key_id: row.api_key_id,
          market: 'spot',
          symbol,
          side: BindingOrderSide.OrderSideSell,
          type: orderType,
          position_side: BindingPositionSide.PositionSideBoth,
          price,
          quantity: qty,
          stop_price: '',
          leverage: 0,
          reduce_only: false,
          time_in_force: sellOrderType.value === 'limit' ? 'GTC' : '',
        })
        const resp = await ExchangeService.PlaceOrder(authStore.userId!, req)
        if (!resp) {
          throw new Error('交易所返回为空')
        }
        const typeLabel = sellOrderType.value === 'market' ? '市价' : '限价'
        message.success(`${typeLabel}卖出成功: ${symbol} (${qty})`)
        log.success('trade', `现货${typeLabel}卖出成功: ${symbol}`, `数量: ${qty}, 类型: ${typeLabel}, 订单号: ${resp.order_id}`)
        await loadData({ showLoading: false })
      } catch (e: any) {
        const errMsg = e?.message || String(e)
        message.error(`卖出失败: ${errMsg}`)
        log.error('trade', `现货卖出失败: ${symbol}`, errMsg)
      } finally {
        sellingAssetIds.value.delete(key)
      }
    },
  })
}

const assetColumns: DataTableColumns<SpotAsset> = [
  { title: '交易所', key: 'exchange', width: 100 },
  { title: 'API', key: 'api_key_label', width: 100 },
  { title: '币种', key: 'asset', width: 100 },
  { title: '可用', key: 'free', width: 130 },
  { title: '冻结', key: 'locked', width: 130 },
  { title: '总计', key: 'total', width: 130 },
  { title: '估值(USD)', key: 'usd_value', width: 130 },
  {
    title: '操作',
    key: 'actions',
    width: 100,
    fixed: 'right',
    render: (row) => h(
      NButton,
      {
        size: 'small',
        type: 'warning',
        ghost: true,
        disabled: !canQuickSellSpot(row),
        loading: sellingAssetIds.value.has(spotAssetKey(row)),
        onClick: () => quickSellSpot(row),
      },
      { default: () => '卖出' },
    ),
  },
]

const groupOptions = [
  { label: '不分组', value: 'flat' },
  { label: '按交易所', value: 'exchange' },
]

onMounted(async () => {
  if (authStore.userId) {
    await settingsStore.loadSettings(authStore.userId)
    await apiStore.loadAPIKeys(authStore.userId)
    applyRouteQuery()
    positionStore.registerEventListeners()
    await ensureSyncStarted()
    await loadFromCache()
  }
})

onUnmounted(() => {
  if (flashTimer) clearTimeout(flashTimer)
})
</script>

<template>
  <div class="positions">
    <NGrid :cols="4" :x-gap="12" :y-gap="12" style="margin-bottom: 12px" responsive="screen" :item-responsive="true">
      <NGi span="4 m:1">
        <NCard size="small" class="stat-card" :content-style="STAT_CARD_CONTENT_STYLE">
          <div class="stat-head">
            <NText depth="3" class="stat-label">合约持仓</NText>
            <NText depth="3" class="stat-sub">持仓价值 {{ totalNotional.toFixed(2) }} USDT</NText>
          </div>
          <div class="stat-value">
            <NIcon :component="WalletOutline" class="stat-icon" />
            <span>{{ visiblePositions.length }}</span>
            <span class="stat-unit">个</span>
          </div>
        </NCard>
      </NGi>
      <NGi span="4 m:1">
        <NCard size="small" class="stat-card" :content-style="STAT_CARD_CONTENT_STYLE">
          <div class="stat-head">
            <NText depth="3" class="stat-label">未实现盈亏</NText>
            <NText depth="3" class="stat-sub">
              平均 ROE
              <NText :type="avgRoe >= 0 ? 'success' : 'error'">{{ avgRoe >= 0 ? '+' : '' }}{{ avgRoe.toFixed(2) }}%</NText>
            </NText>
          </div>
          <div class="stat-value">
            <NIcon
              :component="totalPnl >= 0 ? TrendingUpOutline : TrendingDownOutline"
              class="stat-icon"
              :style="{ color: totalPnl >= 0 ? 'var(--n-success-color, #18a058)' : 'var(--n-error-color, #d03050)' }"
            />
            <NText :type="totalPnl >= 0 ? 'success' : 'error'" strong>
              {{ totalPnl >= 0 ? '+' : '' }}{{ totalPnl.toFixed(2) }}
            </NText>
            <span class="stat-unit">USDT</span>
          </div>
        </NCard>
      </NGi>
      <NGi span="4 m:1">
        <NCard size="small" class="stat-card" :content-style="STAT_CARD_CONTENT_STYLE">
          <div class="stat-head">
            <NText depth="3" class="stat-label">当前委托</NText>
            <NText depth="3" class="stat-sub">其中止盈止损 {{ conditionalOrderCount }} 条</NText>
          </div>
          <div class="stat-value">
            <span>{{ visibleOrders.length }}</span>
            <span class="stat-unit">条</span>
          </div>
        </NCard>
      </NGi>
      <NGi span="4 m:1">
        <NCard size="small" class="stat-card" :content-style="STAT_CARD_CONTENT_STYLE">
          <div class="stat-head">
            <NTooltip>
              <template #trigger>
                <NText depth="3" class="stat-label" style="cursor: help">没有止损的仓位</NText>
              </template>
              没有止损单,也没有追踪止损
            </NTooltip>
          </div>
          <div class="stat-value">
            <NText :type="unprotectedPositions.length > 0 ? 'warning' : undefined" strong>
              {{ unprotectedPositions.length }}
            </NText>
            <span class="stat-unit">个</span>
          </div>
        </NCard>
      </NGi>
    </NGrid>

    <div class="main-layout">
      <NCard size="small" class="account-card">
        <AccountListPanel
          v-model="selectedAccount"
          v-model:selected-exchanges="selectedExchanges"
          :items="accountItems"
          :exchanges="listExchanges"
          :all-summary="allAccountSummary"
        />
      </NCard>

      <NCard class="detail-card">
        <template #header>
          <NSpace align="center" justify="space-between" style="width: 100%">
            <NSpace align="baseline" :size="10">
              <span>{{ detailTitle }}</span>
              <NText depth="3" style="font-size: 13px; font-weight: normal">{{ detailSubtitle }}</NText>
            </NSpace>
            <NSpace align="center" :size="8">
              <NSelect
                v-if="activeTab === 'futures'"
                v-model:value="groupBy"
                :options="groupOptions"
                size="small"
                style="width: 120px"
              />
              <NTooltip v-if="!HISTORY_TABS.includes(activeTab)">
                <template #trigger>
                  <NTag :bordered="false" size="small" type="info">
                    <NIcon :component="TimeOutline" style="margin-right: 4px" />
                    更新于 {{ lastUpdatedText }}
                  </NTag>
                </template>
                持仓和委托由后台 WS 推送实时更新,进入本页不请求交易所;标记价格每 5 秒更新。
                需要和交易所核对时点"刷新"(查一遍全部账户的持仓和委托)。
              </NTooltip>
              <NButton
                v-if="activeTab === 'futures' && checkedPositionKeys.length > 0"
                size="small"
                type="error"
                :loading="batchClosing"
                @click="batchClose"
              >
                批量平仓 ({{ checkedPositionKeys.length }})
              </NButton>
              <NButton v-if="!HISTORY_TABS.includes(activeTab)" size="small" :loading="loading" @click="refreshData">
                <template #icon>
                  <NIcon :component="RefreshOutline" />
                </template>
                刷新
              </NButton>
            </NSpace>
          </NSpace>
        </template>

        <NTabs v-model:value="activeTab" type="line">
          <NTabPane name="futures" :tab="`合约持仓 ${visiblePositions.length}`">
            <NSpin :show="loading">
              <NAlert
                v-if="unprotectedPositions.length > 0"
                type="warning"
                :show-icon="false"
                style="margin-bottom: 10px"
              >
                有 {{ unprotectedPositions.length }} 个仓位没有止损单:
                {{ unprotectedPositions.slice(0, 6).map((p) => `${p.symbol}(${accountNameOf(p.api_key_id)})`).join('、') }}{{ unprotectedPositions.length > 6 ? ' 等' : '' }}
              </NAlert>

              <template v-if="groupBy === 'flat'">
                <NDataTable
                  v-if="visiblePositions.length > 0"
                  :columns="flatColumns"
                  :data="visiblePositions"
                  :bordered="false"
                  :single-line="false"
                  :row-key="(row: Position) => posKey(row)"
                  v-model:checked-row-keys="checkedPositionKeys"
                  size="small"
                  :scroll-x="flatScrollX"
                  :max-height="520"
                />
                <NEmpty v-else description="暂无合约持仓" style="padding: 40px 0" />
              </template>

              <template v-else>
                <div v-if="groupedPositions.length > 0">
                  <div v-for="group in groupedPositions" :key="group.exchange" class="exchange-group">
                    <div class="exchange-group-header">
                      <NSpace align="center" :size="12">
                        <NTag :bordered="false" type="info">{{ group.exchange.toUpperCase() }}</NTag>
                        <NText depth="3" style="font-size: 13px">
                          {{ group.positions.length }} 个持仓
                        </NText>
                        <NText :type="group.totalPnl >= 0 ? 'success' : 'error'" strong style="font-size: 13px">
                          PnL: {{ group.totalPnl >= 0 ? '+' : '' }}{{ group.totalPnl.toFixed(2) }} USDT
                        </NText>
                        <NText depth="3" style="font-size: 13px">
                          价值: {{ group.totalNotional.toFixed(2) }} USDT
                        </NText>
                      </NSpace>
                    </div>
                    <NDataTable
                      :columns="groupedColumns"
                      :data="group.positions"
                      :bordered="false"
                      :single-line="false"
                      size="small"
                      :scroll-x="870"
                    />
                  </div>
                </div>
                <NEmpty v-else description="暂无合约持仓" style="padding: 40px 0" />
              </template>
            </NSpin>
          </NTabPane>

          <NTabPane name="orders" :tab="`当前委托 ${visibleOrders.length}`">
            <NSpin :show="loading">
              <OpenOrdersPanel
                :orders="visibleOrders"
                :positions="positionStore.positions"
                :account-key-of="accountKeyOfKeyId"
                :account-name-of="accountNameOf"
                :scope-name="selectedGroup ? selectedGroup.name : null"
                @cancelled="onOrdersCancelled"
              />
            </NSpin>
          </NTabPane>

          <NTabPane name="spot" tab="现货资产">
            <NSpin :show="loading">
              <NDataTable
                v-if="filteredAssets.length > 0"
                :columns="assetColumns"
                :data="filteredAssets"
                :bordered="false"
                :single-line="false"
                size="small"
                :scroll-x="980"
                :max-height="520"
              />
              <NEmpty v-else description="暂无现货资产（已排除稳定币）" style="padding: 40px 0" />
            </NSpin>
          </NTabPane>

          <NTabPane name="history" display-directive="show:lazy" tab="历史仓位">
            <PositionHistoryPanel :account="historyAccount" :active="activeTab === 'history'" :extra-symbols="historyExtraSymbols" />
          </NTabPane>
          <NTabPane name="history_orders" display-directive="show:lazy" tab="历史委托">
            <OrderHistoryPanel
              :account="historyAccount"
              :active="activeTab === 'history_orders'"
              :extra-symbols="historyExtraSymbols"
              @open-detail="onOpenTradeDetail"
            />
          </NTabPane>
          <NTabPane name="trade_detail" display-directive="show:lazy" tab="成交明细">
            <TradeDetailPanel :account="historyAccount" :target="tradeDetailTarget" @back="activeTab = 'history_orders'" />
          </NTabPane>
          <NTabPane name="fee_summary" display-directive="show:lazy" tab="费用统计">
            <FeeSummaryPanel :account="historyAccount" :active="activeTab === 'fee_summary'" :extra-symbols="historyExtraSymbols" />
          </NTabPane>
          <NTabPane name="margin_mode" display-directive="show:lazy" tab="保证金模式">
            <MarginModePanel :selected-account="selectedAccount" :active="activeTab === 'margin_mode'" />
          </NTabPane>
        </NTabs>
      </NCard>
    </div>

    <TpSlModal
      v-model:show="tpslShow"
      :position="tpslPositionLive"
      :orders="positionStore.openOrders"
      :account-key-of="accountKeyOfKeyId"
      :account-name="tpslPositionLive ? accountNameOf(tpslPositionLive.api_key_id) : ''"
      :initial-tab="tpslTab"
      @changed="onTpSlChanged"
    />
  </div>
</template>

<style scoped>
.positions {
  width: 100%;
}

.stat-card {
  height: 100%;
}

.stat-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}
.stat-label {
  font-size: 13px;
  white-space: nowrap;
}
.stat-value {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
  font-size: 20px;
  line-height: 28px;
}
.stat-icon {
  font-size: 18px;
}
.stat-unit {
  font-size: 14px;
}

.positions :deep(.cell-2l) {
  line-height: 1.45;
}
.positions :deep(.cell-l2) {
  color: #999;
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.positions :deep(.tpsl-tag) {
  cursor: pointer;
}

.stat-sub {
  font-size: 13px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.main-layout {
  display: flex;
  gap: 12px;
  align-items: flex-start;
}

.account-card {
  flex: 0 0 260px;
  width: 260px;
}

.detail-card {
  flex: 1 1 auto;
  min-width: 0;
}

@media (max-width: 900px) {
  .main-layout {
    flex-direction: column;
    align-items: stretch;
  }

  .account-card {
    flex: none;
    width: 100%;
  }
}

.exchange-group {
  margin-bottom: 20px;
}

.exchange-group:last-child {
  margin-bottom: 0;
}

.exchange-group-header {
  padding: 8px 4px;
  margin-bottom: 4px;
  border-bottom: 1px solid var(--n-border-color, #e0e0e6);
}

.pnl-value {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 4px;
  transition: background-color 0.3s ease;
}

.flash-up {
  animation: pnl-flash-up 0.8s ease;
}

.flash-down {
  animation: pnl-flash-down 0.8s ease;
}

@keyframes pnl-flash-up {
  0%, 100% { background-color: transparent; }
  30% { background-color: rgba(24, 160, 88, 0.2); }
}

@keyframes pnl-flash-down {
  0%, 100% { background-color: transparent; }
  30% { background-color: rgba(208, 48, 80, 0.2); }
}

.mark-price-cell {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.live-dot {
  display: inline-block;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background-color: #18a058;
  animation: live-pulse 2s infinite;
}

@keyframes live-pulse {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.3; transform: scale(0.8); }
}
</style>
