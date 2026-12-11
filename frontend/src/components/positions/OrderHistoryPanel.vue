<script setup lang="ts">

import { computed, h, nextTick, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NDataTable,
  NDropdown,
  NEmpty,
  NInput,
  NPagination,
  NRadioButton,
  NRadioGroup,
  NSelect,
  NSpin,
  NTag,
  NText,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import { FuturesHistoryService } from '@services/index'
import { useAuthStore } from '@/stores/auth'
import { formatBeijing } from '@/composables/beijingTime'
import { useFuturesHistorySync } from '@/composables/useFuturesHistorySync'
import HistorySyncBar from '@/components/positions/HistorySyncBar.vue'
import {
  TYPE_LABEL,
  buildOrderExportText,
  directionText,
  isFilled,
  statKeyOf,
  statusText,
} from '@/components/positions/orderHistoryText'
import type { HistoryAccount, HistoryOrderStat, Order, TradeDetailTarget } from '@/types'

const props = defineProps<{
  account: HistoryAccount | null
  active: boolean
  extraSymbols: string[]
}>()
const emit = defineEmits<{ (e: 'open-detail', target: TradeDetailTarget): void }>()

const message = useMessage()
const authStore = useAuthStore()
const historySync = useFuturesHistorySync()

const loading = ref(false)
const orders = ref<Order[]>([])
const stats = ref<Record<string, HistoryOrderStat | undefined>>({})
const truncated = ref(false)
const loadedSinceMs = ref(0)
const loadError = ref('')
const loadedOnce = ref(false)

const lookbackDays = ref<number>(7)
const lookbackOptions = [
  { label: '最近 7 天', value: 7 },
  { label: '最近 30 天', value: 30 },
  { label: '最近 3 个月', value: 89 },
]
const symbolKeyword = ref('')
const fillFilter = ref<'all' | 'filled' | 'unfilled'>('all')

const unsupportedReason = computed(() => {
  if (!props.account) return '请先在左侧选择一个账户。历史委托按单个账户查询,避免一次请求太多被交易所限频。'
  if (props.account.exchange.toLowerCase() !== 'binance') return `${props.account.exchange.toUpperCase()} 暂不支持历史委托,目前只支持 Binance U 本位合约。`
  return ''
})
const apiKeyId = computed(() => (props.account && !unsupportedReason.value ? props.account.primaryId : 0))
const syncing = computed(() => historySync.isSyncing(apiKeyId.value))

async function loadLocal(options: { silent?: boolean } = {}) {
  const id = apiKeyId.value
  if (!authStore.userId || !id) return
  if (!options.silent) loading.value = true
  try {
    const since = Date.now() - lookbackDays.value * 24 * 3600 * 1000
    const res = await FuturesHistoryService.ListHistoryOrders(authStore.userId, id, since)
    if (id !== apiKeyId.value) return
    orders.value = (res?.orders || []) as unknown as Order[]
    stats.value = (res?.stats || {}) as Record<string, HistoryOrderStat | undefined>
    loadedSinceMs.value = since
    truncated.value = !!res?.truncated
    loadError.value = ''
    loadedOnce.value = true
  } catch (e: any) {
    loadError.value = e?.message || String(e)
  } finally {
    if (!options.silent) loading.value = false
  }
}

watch(() => [props.active, apiKeyId.value, lookbackDays.value], () => {
  if (!props.active || !apiKeyId.value) {
    orders.value = []
    stats.value = {}
    loadedOnce.value = false
    return
  }
  void loadLocal()
}, { immediate: true })
watch(apiKeyId, () => {
  orders.value = []
  stats.value = {}
  loadedOnce.value = false
  loadError.value = ''
})
watch(() => historySync.doneCountOf(apiKeyId.value), () => {
  if (props.active && apiKeyId.value) void loadLocal({ silent: true })
})

const visibleOrders = computed(() => {
  const kw = symbolKeyword.value.trim().toUpperCase()
  return orders.value.filter((o) => {
    if (kw && !o.symbol.toUpperCase().includes(kw)) return false
    const filled = isFilled(o)
    if (fillFilter.value === 'filled' && !filled) return false
    if (fillFilter.value === 'unfilled' && filled) return false
    return true
  })
})
const filledCount = computed(() => orders.value.filter(isFilled).length)

const emptyText = computed(() => {
  if (syncing.value) return '正在刷新,请稍候'
  if (!loadedOnce.value) return '正在读取本地数据'
  if (orders.value.length === 0) return '本地还没有这段时间的委托,点上方「刷新」从币安拉取'
  return '没有符合条件的委托'
})

const STATUS_TAG: Record<string, 'default' | 'success' | 'warning' | 'error' | 'info'> = {
  new: 'info',
  partially_filled: 'warning',
  filled: 'success',
  canceled: 'default',
  rejected: 'error',
  expired: 'default',
}
function priceText(p: string): string {
  const n = Number(p)
  if (!p || !Number.isFinite(n) || n === 0) return '市价'
  return p
}

function avgText(p: string): string {
  const n = Number(p)
  if (!p || !Number.isFinite(n) || n === 0) return '--'
  return p
}

function statOf(o: Order): HistoryOrderStat | undefined {
  if (!isFilled(o)) return undefined
  return stats.value[statKeyOf(o)]
}

const INCOMPLETE_TITLE = '本地成交记录没覆盖这笔委托的全部成交(可能成交发生在刷新范围之外),数字偏小;刷新更长的回看天数可以补全'
function incompleteHint() {
  return h(NText, { depth: 3, style: 'font-size:12px', title: INCOMPLETE_TITLE }, { default: () => '不全' })
}

function renderPnl(row: Order) {
  if (!isFilled(row)) return ''
  const stat = statOf(row)
  if (!stat) return h(NText, { depth: 3, title: '本地没有这笔委托的成交记录,刷新后再看' }, { default: () => '--' })
  const n = Number(stat.realized_pnl)
  let type: 'success' | 'error' | 'default' = 'default'
  if (n > 0) type = 'success'
  if (n < 0) type = 'error'
  const value = h(NText, { type }, { default: () => stat.realized_pnl })
  if (stat.complete) return value
  return h('div', {}, [h('div', {}, [value]), incompleteHint()])
}

function renderFee(row: Order) {
  if (!isFilled(row)) return ''
  const stat = statOf(row)
  if (!stat) return h(NText, { depth: 3 }, { default: () => '--' })
  const lines = stat.commissions.map((c) => h('div', {}, c.asset === 'USDT' || c.asset === '' ? c.amount : `${c.amount} ${c.asset}`))
  if (!stat.complete) lines.push(incompleteHint())
  return h('div', {}, lines)
}

const columns: DataTableColumns<Order> = [
  { title: '下单时间', key: 'order_time', width: 155, render: (row) => formatBeijing(row.order_time) || '--' },
  { title: '交易对', key: 'symbol', width: 120, render: (row) => h(NText, { strong: true }, { default: () => row.symbol }) },
  {
    title: '方向',
    key: 'side',
    width: 60,
    render: (row) => h(NText, { type: row.side === 'buy' ? 'success' : 'error' }, { default: () => directionText(row) }),
  },
  { title: '类型', key: 'type', width: 80, render: (row) => TYPE_LABEL[row.type] || row.type },
  {
    title: '委托价',
    key: 'price',
    width: 120,
    render: (row) => {
      const trigger = Number(row.stop_price)
      if (!row.stop_price || !Number.isFinite(trigger) || trigger === 0) return priceText(row.price)
      return h('div', {}, [
        h('div', {}, priceText(row.price)),
        h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => `触发 ${row.stop_price}` }),
      ])
    },
  },
  { title: '成交均价', key: 'avg_price', width: 110, render: (row) => avgText(row.avg_price) },
  {
    title: '已成交 / 委托数量',
    key: 'filled_qty',
    width: 130,
    render: (row) => `${row.filled_qty || '0'} / ${row.quantity}`,
  },
  {
    title: '状态',
    key: 'status',
    width: 120,
    render: (row) => h(NTag, { size: 'small', bordered: false, type: STATUS_TAG[row.status] || 'default' },
      { default: () => statusText(row) }),
  },
  { title: '已实现盈亏', key: 'realized_pnl', width: 105, render: renderPnl },
  { title: '手续费', key: 'fee', width: 100, render: renderFee },
  { title: '只减仓', key: 'reduce_only', width: 60, render: (row) => (row.reduce_only ? '是' : '') },
  { title: '订单号', key: 'exchange_order_id', width: 140 },
]

const PAGE_SIZE = 50
const page = ref(1)
const pageCount = computed(() => Math.max(1, Math.ceil(visibleOrders.value.length / PAGE_SIZE)))
const pagedOrders = computed(() => {
  const start = (page.value - 1) * PAGE_SIZE
  return visibleOrders.value.slice(start, start + PAGE_SIZE)
})
watch([fillFilter, symbolKeyword, orders], () => {
  page.value = 1
})

const copyOptions = computed(() => [
  { label: `复制全部筛选结果(${visibleOrders.value.length} 条)`, key: 'all' },
  { label: `复制当前页(${pagedOrders.value.length} 条)`, key: 'page' },
])

async function onCopySelect(scope: string) {
  const list = scope === 'page' ? pagedOrders.value : visibleOrders.value
  if (list.length === 0) {
    message.warning('没有可复制的委托')
    return
  }
  const lookbackLabel = lookbackOptions.find((o) => o.value === lookbackDays.value)?.label || `最近 ${lookbackDays.value} 天`
  const text = buildOrderExportText(list, stats.value, {
    accountName: props.account?.name || '',
    lookbackLabel,
    sinceMs: loadedSinceMs.value,
    fillFilter: fillFilter.value,
    symbolKeyword: symbolKeyword.value,
    scopeLabel: scope === 'page' ? `第 ${page.value}/${pageCount.value} 页` : '全部筛选结果',
    truncated: truncated.value,
  })
  try {
    await navigator.clipboard.writeText(text)
    message.success(`已复制 ${list.length} 条委托,可以直接粘贴到 Excel 或发给 AI`)
  } catch {
    message.error('复制失败,请重试')
  }
}

const menuShow = ref(false)
const menuX = ref(0)
const menuY = ref(0)
const menuRow = ref<Order | null>(null)
const menuOptions = [
  { label: '查看成交明细', key: 'detail' },
  { label: '复制订单号', key: 'copy' },
]

function openDetail(row: Order) {
  emit('open-detail', { symbol: row.symbol, orderId: row.exchange_order_id })
}

function rowProps(row: Order) {
  return {
    style: 'cursor: pointer',
    onDblclick: () => openDetail(row),
    onContextmenu: (e: MouseEvent) => {
      e.preventDefault()
      menuShow.value = false
      menuRow.value = row
      void nextTick(() => {
        menuX.value = e.clientX
        menuY.value = e.clientY
        menuShow.value = true
      })
    },
  }
}

async function onMenuSelect(key: string) {
  menuShow.value = false
  const row = menuRow.value
  if (!row) return
  if (key === 'detail') {
    openDetail(row)
    return
  }
  if (key === 'copy') {
    try {
      await navigator.clipboard.writeText(row.exchange_order_id)
      message.success('订单号已复制')
    } catch {
      message.error('复制失败,请手动选中复制')
    }
  }
}
</script>

<template>
  <div>
    <NEmpty v-if="unsupportedReason" :description="unsupportedReason" style="padding: 40px 0" />

    <template v-else-if="account">
      <HistorySyncBar :account="account" :lookback-days="lookbackDays" :extra-symbols="extraSymbols">
        <NSelect v-model:value="lookbackDays" :options="lookbackOptions" size="small" style="width: 130px" />
        <NInput v-model:value="symbolKeyword" size="small" placeholder="搜索交易对" clearable style="width: 150px" />
        <NRadioGroup v-model:value="fillFilter" size="small">
          <NRadioButton value="all">全部</NRadioButton>
          <NRadioButton value="filled">已成交</NRadioButton>
          <NRadioButton value="unfilled">未成交</NRadioButton>
        </NRadioGroup>
      </HistorySyncBar>

      <NAlert v-if="loadError" type="error" :show-icon="false" style="margin-bottom: 10px">
        读取历史委托失败:{{ loadError }}
      </NAlert>
      <NAlert v-if="truncated" type="info" :show-icon="false" style="margin-bottom: 10px">
        委托太多,只显示最近 5000 条;可以缩短回看天数或按交易对搜索。
      </NAlert>

      <NText v-if="orders.length > 0" depth="3" style="display: block; margin-bottom: 8px; font-size: 13px">
        共 {{ orders.length }} 条委托(已成交 {{ filledCount }},未成交 {{ orders.length - filledCount }});
        双击一行或右键"查看成交明细"看这个订单的每一笔成交。时间为北京时间。
      </NText>

      <NSpin :show="loading">
        <NDataTable
          v-if="visibleOrders.length > 0"
          :columns="columns"
          :data="pagedOrders"
          :row-key="(row: Order) => row.exchange_order_id"
          :row-props="rowProps"
          :bordered="false"
          :single-line="false"
          size="small"
          :scroll-x="1300"
          :max-height="520"
        />
        <NEmpty v-else :description="emptyText" style="padding: 40px 0" />

        <div v-if="visibleOrders.length > 0" class="order-footer">
          <NDropdown trigger="click" placement="top-start" :options="copyOptions" @select="onCopySelect">
            <NButton size="small">复制委托</NButton>
          </NDropdown>
          <NPagination v-model:page="page" :page-count="pageCount" size="small" />
        </div>
      </NSpin>

      <NDropdown
        placement="bottom-start"
        trigger="manual"
        :x="menuX"
        :y="menuY"
        :options="menuOptions"
        :show="menuShow"
        @select="onMenuSelect"
        @clickoutside="menuShow = false"
      />
    </template>
  </div>
</template>

<style scoped>
.order-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-top: 10px;
}
</style>
