<script setup lang="ts">
import { ref, computed, onMounted, onActivated, onDeactivated, watch, h, nextTick } from 'vue'
import {
  NCard,
  NTabs,
  NTabPane,
  NDataTable,
  NButton,
  NIcon,
  NSpace,
  NSelect,
  NInput,
  NDatePicker,
  NEmpty,
  NForm,
  NFormItem,
  NGrid,
  NGi,
  NTag,
  NText,
  NModal,
  NDescriptions,
  NDescriptionsItem,
  NSpin,
  NBadge,
  NDropdown,
  useMessage,
} from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { SearchOutline, RefreshOutline, EyeOutline, ListOutline } from '@vicons/ionicons5'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useAPIStore } from '@/stores/api'
import { trimTrailingZeros } from '@/composables/numberFormat'
import { ExchangeService } from '@services/index'
import type { Order } from '@/types'

const authStore = useAuthStore()
const apiStore = useAPIStore()
defineOptions({ name: 'DataQuery' })

const message = useMessage()
const route = useRoute()

const activeTab = ref('history')
const loading = ref(false)

const searchForm = ref({
  exchange: '' as string,
  apiKeyID: null as number | null,
  market: 'futures' as '' | 'spot' | 'futures',
  symbol: '',
  dateRange: null as [number, number] | null,
  quickRange: '' as '' | '7d' | '90d',
})

const currentPage = ref(1)
const pageSize = ref(20)
const total = ref(0)

const orders = ref<Order[]>([])

const showDetail = ref(false)
const selectedOrder = ref<Order | null>(null)

const exchangeOptions = [
  { label: '全部交易所', value: '' },
  { label: 'Binance', value: 'binance' },
  { label: 'OKX', value: 'okx' },
  { label: 'Bybit', value: 'bybit' },
  { label: 'Gate.io', value: 'gate' },
  { label: 'Bitget', value: 'bitget' },
  { label: 'Hyperliquid', value: 'hyperliquid' },
]

const quickRangeOptions = [
  { label: '自定义', value: '' },
  { label: '7天', value: '7d' },
  { label: '90天', value: '90d' },
]

const marketOptions = [
  { label: '合约', value: 'futures' },
  { label: '现货', value: 'spot' },
]

const filteredAPIOptions = computed(() => {
  const exchange = searchForm.value.exchange
  const keys = apiStore.apiKeys.filter((k) => k.is_active && (!exchange || k.exchange === exchange))
  return keys.map((k) => ({
    label: `${k.label} (${k.exchange.toUpperCase()})`,
    value: k.id,
  }))
})

const pageSizeOptions = [
  { label: '10 条/页', value: 10 },
  { label: '20 条/页', value: 20 },
  { label: '50 条/页', value: 50 },
  { label: '100 条/页', value: 100 },
]

function formatTime(t: any): string {
  if (!t) return '-'
  try {
    const d = new Date(t)
    if (isNaN(d.getTime())) return String(t)
    return d.toLocaleString('zh-CN', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    })
  } catch {
    return String(t)
  }
}

function sideTag(side: string) {
  const isBuy = side === 'buy'
  return h(
    NTag,
    { type: isBuy ? 'success' : 'error', size: 'small', bordered: false },
    { default: () => (isBuy ? '买入' : '卖出') },
  )
}

function typeLabel(type: string): string {
  const map: Record<string, string> = {
    market: '市价',
    limit: '限价',
    stop_limit: '止损限价',
    stop_market: '止损市价',
  }
  return map[type] || type
}

function statusTag(status: string) {
  const colorMap: Record<string, 'success' | 'warning' | 'error' | 'info' | 'default'> = {
    filled: 'success',
    partially_filled: 'warning',
    new: 'info',
    canceled: 'default',
    rejected: 'error',
    expired: 'default',
  }
  const labelMap: Record<string, string> = {
    new: '新建',
    partially_filled: '部分成交',
    filled: '已成交',
    canceled: '已撤销',
    rejected: '已拒绝',
    expired: '已过期',
  }
  return h(
    NTag,
    { type: colorMap[status] || 'default', size: 'small', bordered: false },
    { default: () => labelMap[status] || status },
  )
}

function exchangeLabel(exchange: string): string {
  const map: Record<string, string> = {
    binance: 'Binance',
    okx: 'OKX',
    bybit: 'Bybit',
    gate: 'Gate.io',
    bitget: 'Bitget',
    hyperliquid: 'Hyperliquid',
  }
  return map[exchange] || exchange
}

function positionSideLabel(ps: string): string {
  const map: Record<string, string> = {
    long: '做多',
    short: '做空',
    both: '双向',
  }
  return map[ps] || ps || '-'
}

function pnlRender(pnl: string) {
  if (!pnl || pnl === '0' || pnl === '0.00' || pnl === '') {
    return h(NText, { depth: 3 }, { default: () => pnl || '-' })
  }
  const num = parseFloat(pnl)
  if (isNaN(num)) return h(NText, null, { default: () => pnl })
  return h(
    NText,
    { type: num > 0 ? 'success' : num < 0 ? 'error' : undefined },
    { default: () => (num > 0 ? '+' : '') + pnl },
  )
}

const historyColumns: DataTableColumns<Order> = [
  {
    title: '时间',
    key: 'order_time',
    width: 170,
    render: (row) => formatTime(row.order_time),
  },
  {
    title: '交易所',
    key: 'exchange',
    width: 100,
    render: (row) => exchangeLabel(row.exchange),
  },
  { title: '交易对', key: 'symbol', width: 120, ellipsis: { tooltip: true } },
  {
    title: '方向',
    key: 'side',
    width: 80,
    render: (row) => sideTag(row.side),
  },
  {
    title: '类型',
    key: 'type',
    width: 90,
    render: (row) => typeLabel(row.type),
  },
  { title: '价格', key: 'price', width: 120, ellipsis: { tooltip: true } },
  { title: '数量', key: 'quantity', width: 110, ellipsis: { tooltip: true } },
  { title: '成交均价', key: 'avg_price', width: 120, ellipsis: { tooltip: true } },
  { title: '已成交', key: 'filled_qty', width: 100, ellipsis: { tooltip: true } },
  {
    title: '状态',
    key: 'status',
    width: 110,
    render: (row) => statusTag(row.status),
  },
  {
    title: '盈亏',
    key: 'pnl',
    width: 100,
    render: (row) => pnlRender(row.pnl),
  },
  {
    title: '操作',
    key: 'actions',
    width: 70,
    fixed: 'right',
    render: (row) =>
      h(
        NButton,
        { text: true, type: 'primary', size: 'small', onClick: () => viewDetail(row) },
        {
          default: () =>
            h(NSpace, { align: 'center', size: 4, wrap: false }, () => [
              h(NIcon, { size: 14 }, () => h(EyeOutline)),
              '详情',
            ]),
        },
      ),
  },
]

const tradeLogColumns: DataTableColumns<Order> = [
  {
    title: '时间',
    key: 'order_time',
    width: 170,
    render: (row) => formatTime(row.order_time),
  },
  {
    title: '交易所',
    key: 'exchange',
    width: 100,
    render: (row) => exchangeLabel(row.exchange),
  },
  { title: '交易对', key: 'symbol', width: 120, ellipsis: { tooltip: true } },
  {
    title: '方向',
    key: 'side',
    width: 80,
    render: (row) => sideTag(row.side),
  },
  { title: '成交均价', key: 'avg_price', width: 120, ellipsis: { tooltip: true } },
  { title: '成交量', key: 'filled_qty', width: 120, ellipsis: { tooltip: true } },
  { title: '手续费', key: 'fee', width: 100, ellipsis: { tooltip: true } },
  { title: '手续费币种', key: 'fee_asset', width: 100 },
  {
    title: '盈亏',
    key: 'pnl',
    width: 100,
    render: (row) => pnlRender(row.pnl),
  },
  {
    title: '操作',
    key: 'actions',
    width: 70,
    fixed: 'right',
    render: (row) =>
      h(
        NButton,
        { text: true, type: 'primary', size: 'small', onClick: () => viewDetail(row) },
        {
          default: () =>
            h(NSpace, { align: 'center', size: 4, wrap: false }, () => [
              h(NIcon, { size: 14 }, () => h(EyeOutline)),
              '详情',
            ]),
        },
      ),
  },
]

const filledOrders = computed(() => {
  return orders.value.filter(
    (o) => o.status === 'filled' || o.status === 'partially_filled',
  )
})

const filledCount = computed(() => filledOrders.value.length)

const pageCount = computed(() => Math.ceil(total.value / pageSize.value) || 1)

function resolveQueryTimeRange() {
  if (searchForm.value.quickRange === '7d' || searchForm.value.quickRange === '90d') {
    const days = searchForm.value.quickRange === '7d' ? 7 : 90
    const endTime = Date.now()
    const startTime = endTime - days * 24 * 60 * 60 * 1000
    return { startTime, endTime }
  }

  if (searchForm.value.dateRange) {
    const startTime = Number(searchForm.value.dateRange[0] || 0)
    let endTime = Number(searchForm.value.dateRange[1] || 0)
    if (endTime > 0) {
      endTime += 24 * 60 * 60 * 1000 - 1
    }
    return { startTime, endTime }
  }

  return { startTime: 0, endTime: 0 }
}

function applyRouteQueryPreset() {
  const q = route.query
  if (typeof q.exchange === 'string') {
    searchForm.value.exchange = q.exchange
  }
  if (typeof q.apiKeyId === 'string') {
    const parsed = Number(q.apiKeyId)
    if (Number.isFinite(parsed) && parsed > 0) {
      searchForm.value.apiKeyID = parsed
    }
  }
  if (typeof q.symbol === 'string') {
    searchForm.value.symbol = q.symbol
  }
  if (q.market === 'spot' || q.market === 'futures') {
    searchForm.value.market = q.market
  }
  if (q.quickRange === '7d' || q.quickRange === '90d') {
    searchForm.value.quickRange = q.quickRange
  }
}

watch(
  () => searchForm.value.exchange,
  () => {
    const exists = filteredAPIOptions.value.some((opt) => opt.value === searchForm.value.apiKeyID)
    if (!exists) {
      searchForm.value.apiKeyID = filteredAPIOptions.value[0]?.value ?? null
    }
  },
)

watch(
  () => searchForm.value.dateRange,
  (val) => {
    if (val && searchForm.value.quickRange) {
      searchForm.value.quickRange = ''
    }
  },
)

watch(
  () => searchForm.value.quickRange,
  (val) => {
    if (val && searchForm.value.dateRange) {
      searchForm.value.dateRange = null
    }
  },
)

async function search(resetPage = true) {
  if (!authStore.userId) return
  if (resetPage) currentPage.value = 1
  if (filteredAPIOptions.value.length > 0 && !searchForm.value.apiKeyID) {
    message.warning('请选择要查询的 API')
    return
  }
  if (!searchForm.value.market) {
    message.warning('请选择订单类型（现货或合约）')
    return
  }

  const { startTime, endTime } = resolveQueryTimeRange()
  loading.value = true
  try {
    const [data, count] = await ExchangeService.GetOrderHistory(
      authStore.userId,
      searchForm.value.exchange,
      Number(searchForm.value.apiKeyID || 0),
      searchForm.value.market,
      searchForm.value.symbol.trim(),
      startTime,
      endTime,
      currentPage.value,
      pageSize.value,
    )
    orders.value = (data || []).map((o: any) => ({
      id: o.id,
      user_id: o.user_id,
      api_key_id: o.api_key_id,
      exchange: o.exchange,
      exchange_order_id: o.exchange_order_id,
      symbol: o.symbol,
      side: o.side,
      type: o.type,
      position_side: o.position_side,
      price: trimTrailingZeros(o.price || ''),
      quantity: trimTrailingZeros(o.quantity || ''),
      filled_qty: trimTrailingZeros(o.filled_qty || ''),
      avg_price: trimTrailingZeros(o.avg_price || ''),
      status: o.status,
      stop_price: trimTrailingZeros(o.stop_price || ''),
      pnl: trimTrailingZeros(o.pnl || ''),
      fee: trimTrailingZeros(o.fee || ''),
      fee_asset: o.fee_asset || '',
      leverage: o.leverage ?? 0,
      is_isolated: o.is_isolated ?? false,
      reduce_only: o.reduce_only ?? false,
      order_time: o.order_time,
      update_time: o.update_time,
    })) as Order[]
    total.value = count ?? 0
  } catch (e: any) {
    message.error(`查询失败: ${e?.message || String(e)}`)
    orders.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function resetSearch() {
  searchForm.value = {
    exchange: '',
    apiKeyID: apiStore.apiKeys.find((k) => k.is_active)?.id ?? null,
    market: 'futures',
    symbol: '',
    dateRange: null,
    quickRange: '',
  }
  currentPage.value = 1
  pageSize.value = 20
  orders.value = []
  total.value = 0
}

function viewDetail(order: Order) {
  selectedOrder.value = order
  showDetail.value = true
}

function viewTrades(order: Order) {
  activeTab.value = 'trades'
}

const showContextMenu = ref(false)
const contextMenuX = ref(0)
const contextMenuY = ref(0)
const contextMenuOrder = ref<Order | null>(null)

const contextMenuOptions = computed(() => [
  {
    label: '查看详情',
    key: 'detail',
    icon: () => h(NIcon, { component: EyeOutline, size: 16 }),
  },
  {
    label: '查看成交记录',
    key: 'trades',
    icon: () => h(NIcon, { component: ListOutline, size: 16 }),
  },
])

function handleRowContextMenu(row: Order, e: MouseEvent) {
  e.preventDefault()
  contextMenuOrder.value = row
  showContextMenu.value = false
  nextTick(() => {
    contextMenuX.value = e.clientX
    contextMenuY.value = e.clientY
    showContextMenu.value = true
  })
}

function handleContextMenuSelect(key: string) {
  showContextMenu.value = false
  const order = contextMenuOrder.value
  if (!order) return

  switch (key) {
    case 'detail':
      viewDetail(order)
      break
    case 'trades':
      viewTrades(order)
      break
  }
}

function handleContextMenuClickOutside() {
  showContextMenu.value = false
}

const rowProps = (row: Order) => ({
  onContextmenu: (e: MouseEvent) => handleRowContextMenu(row, e),
})

function handlePageChange(p: number) {
  currentPage.value = p
  search(false)
}

function handlePageSizeChange(ps: number) {
  pageSize.value = ps
  currentPage.value = 1
  search(false)
}

function hasRouteQueryPreset(): boolean {
  const q = route.query
  return ['exchange', 'apiKeyId', 'symbol', 'market', 'quickRange'].some((k) => typeof q[k] === 'string')
}

let firstActivation = true

onActivated(async () => {
  if (firstActivation) {
    firstActivation = false
    return
  }
  if (!authStore.userId) return
  await apiStore.loadAPIKeys(authStore.userId)
  const stillExists = filteredAPIOptions.value.some((opt) => opt.value === searchForm.value.apiKeyID)
  if (!stillExists) {
    searchForm.value.apiKeyID = filteredAPIOptions.value[0]?.value ?? null
  }
  if (hasRouteQueryPreset()) {
    searchForm.value = {
      exchange: '',
      apiKeyID: null,
      market: 'futures',
      symbol: '',
      dateRange: null,
      quickRange: '',
    }
    applyRouteQueryPreset()
    if (!searchForm.value.apiKeyID) {
      searchForm.value.apiKeyID = filteredAPIOptions.value[0]?.value ?? null
    }
    await search()
  }
})

onDeactivated(() => {
  showContextMenu.value = false
})

onMounted(async () => {
  if (authStore.userId) {
    await apiStore.loadAPIKeys(authStore.userId)
    applyRouteQueryPreset()
    if (!searchForm.value.apiKeyID) {
      searchForm.value.apiKeyID = filteredAPIOptions.value[0]?.value ?? null
    }
    await search()
  }
})
</script>

<template>
  <div class="data-query">
    <NCard>
      <template #header>
        <NSpace align="center" :size="8">
          <span>订单查询</span>
          <NTag v-if="total > 0" :bordered="false" size="small" type="info">
            {{ total }} 条记录</NTag>
        </NSpace>
      </template>

      <NForm inline label-placement="left" label-width="auto" style="margin-bottom: 16px">
        <NGrid :cols="24" :x-gap="12">
          <NGi :span="3">
            <NFormItem label="交易所">
              <NSelect
                v-model:value="searchForm.exchange"
                :options="exchangeOptions"
                placeholder="全部交易所"
                style="min-width: 180px"
              />
            </NFormItem>
          </NGi>
          <NGi :span="4">
            <NFormItem label="API">
              <NSelect
                v-model:value="searchForm.apiKeyID"
                :options="filteredAPIOptions"
                :disabled="filteredAPIOptions.length === 0"
                placeholder="请选择 API"
                clearable
              />
            </NFormItem>
          </NGi>
          <NGi :span="3">
            <NFormItem label="类型">
              <NSelect
                v-model:value="searchForm.market"
                :options="marketOptions"
                placeholder="订单类型"
              />
            </NFormItem>
          </NGi>
          <NGi :span="3">
            <NFormItem label="交易对">
              <NInput
                v-model:value="searchForm.symbol"
                placeholder="可选，如 BTCUSDT"
                clearable
                @keyup.enter="search()"
              />
            </NFormItem>
          </NGi>
          <NGi :span="5">
            <NFormItem label="时间范围">
              <NDatePicker
                v-model:value="searchForm.dateRange"
                type="daterange"
                clearable
                style="width: 100%"
              />
            </NFormItem>
          </NGi>
          <NGi :span="3">
            <NFormItem label="快捷时间">
              <NSelect
                v-model:value="searchForm.quickRange"
                :options="quickRangeOptions"
                clearable
                placeholder="7天 / 90天"
              />
            </NFormItem>
          </NGi>
          <NGi :span="3">
            <NSpace justify="end">
              <NButton type="primary" :loading="loading" @click="search()">
                <template #icon>
                  <NIcon :component="SearchOutline" />
                </template>
                查询
              </NButton>
              <NButton @click="resetSearch">
                <template #icon>
                  <NIcon :component="RefreshOutline" />
                </template>
                重置
              </NButton>
            </NSpace>
          </NGi>
        </NGrid>
      </NForm>

      <NTabs v-model:value="activeTab" type="line">
        <NTabPane name="history" tab="历史订单">
          <NSpin :show="loading">
            <NDataTable
              :columns="historyColumns"
              :data="orders"
              :bordered="false"
              :single-line="false"
              size="small"
              :scroll-x="1400"
              :row-key="(row: Order) => row.id"
              :row-props="rowProps"
              :pagination="false"
              max-height="calc(100vh - 380px)"
              striped
            >
              <template #empty>
                <NEmpty description="暂无历史订单数据" style="padding: 40px 0">
                  <template #extra>
                    <NButton size="small" @click="search()">刷新查询</NButton>
                  </template>
                </NEmpty>
              </template>
            </NDataTable>

            <div v-if="total > 0" class="pagination-wrapper">
              <NSpace justify="space-between" align="center">
                <NText depth="3" style="font-size: 13px">
                  共 {{ total }} 条记录，第 {{ currentPage }} / {{ pageCount }} 页</NText>
                <NSpace align="center" :size="12">
                  <NSelect
                    :value="pageSize"
                    :options="pageSizeOptions"
                    size="small"
                    style="width: 120px"
                    @update:value="handlePageSizeChange"
                  />
                  <NSpace :size="4">
                    <NButton
                      size="small"
                      :disabled="currentPage <= 1"
                      @click="handlePageChange(currentPage - 1)"
                    >
                      上一页                    </NButton>
                    <NButton
                      size="small"
                      :disabled="currentPage >= pageCount"
                      @click="handlePageChange(currentPage + 1)"
                    >
                      下一页                    </NButton>
                  </NSpace>
                </NSpace>
              </NSpace>
            </div>
          </NSpin>
        </NTabPane>

        <NTabPane name="trades">
          <template #tab>
            <NSpace align="center" :size="6">
              <span>成交记录</span>
              <NBadge
                v-if="filledCount > 0"
                :value="filledCount"
                :max="99"
                type="success"
                :offset="[-4, 0]"
              />
            </NSpace>
          </template>
          <NSpin :show="loading">
            <NDataTable
              :columns="tradeLogColumns"
              :data="filledOrders"
              :bordered="false"
              :single-line="false"
              size="small"
              :scroll-x="1100"
              :row-key="(row: Order) => row.id"
              :row-props="rowProps"
              :pagination="false"
              max-height="calc(100vh - 380px)"
              striped
            >
              <template #empty>
                <NEmpty description="暂无成交记录" style="padding: 40px 0">
                  <template #extra>
                    <NText depth="3" style="font-size: 13px">
                      成交记录来自当前查询结果中状态为“已成交”或“部分成交”的订单。
                    </NText>
                  </template>
                </NEmpty>
              </template>
            </NDataTable>
          </NSpin>
        </NTabPane>
      </NTabs>
    </NCard>

    <NModal
      v-model:show="showDetail"
      preset="card"
      title="订单详情"
      :style="{ width: '680px' }"
      :bordered="false"
      :segmented="{ content: true }"
    >
      <template v-if="selectedOrder">
        <NDescriptions label-placement="left" bordered :column="2" size="small">
          <NDescriptionsItem label="交易所">
            {{ exchangeLabel(selectedOrder.exchange) }}
          </NDescriptionsItem>
          <NDescriptionsItem label="交易所订单号">
            <NText code style="font-size: 12px">
              {{ selectedOrder.exchange_order_id || '-' }}
            </NText>
          </NDescriptionsItem>
          <NDescriptionsItem label="交易对">
            <NText strong>{{ selectedOrder.symbol }}</NText>
          </NDescriptionsItem>
          <NDescriptionsItem label="方向">
            <NTag
              :type="selectedOrder.side === 'buy' ? 'success' : 'error'"
              size="small"
              :bordered="false"
            >
              {{ selectedOrder.side === 'buy' ? '买入' : '卖出' }}
            </NTag>
          </NDescriptionsItem>
          <NDescriptionsItem label="订单类型">
            {{ typeLabel(selectedOrder.type) }}
          </NDescriptionsItem>
          <NDescriptionsItem label="持仓方向">
            {{ positionSideLabel(selectedOrder.position_side) }}
          </NDescriptionsItem>
        </NDescriptions>

        <NDescriptions
          label-placement="left"
          bordered
          :column="2"
          size="small"
          style="margin-top: 16px"
          title="价格与数量"
        >
          <NDescriptionsItem label="委托价格">
            {{ selectedOrder.price || '-' }}
          </NDescriptionsItem>
          <NDescriptionsItem label="成交均价">
            {{ selectedOrder.avg_price || '-' }}
          </NDescriptionsItem>
          <NDescriptionsItem label="委托数量">
            {{ selectedOrder.quantity || '-' }}
          </NDescriptionsItem>
          <NDescriptionsItem label="已成交数量">
            {{ selectedOrder.filled_qty || '-' }}
          </NDescriptionsItem>
          <NDescriptionsItem v-if="selectedOrder.stop_price" label="止损价">
            {{ selectedOrder.stop_price }}
          </NDescriptionsItem>
        </NDescriptions>

        <NDescriptions
          label-placement="left"
          bordered
          :column="2"
          size="small"
          style="margin-top: 16px"
          title="状态与盈亏"
        >
          <NDescriptionsItem label="订单状态">
            <NTag
              :type="
                selectedOrder.status === 'filled'
                  ? 'success'
                  : selectedOrder.status === 'partially_filled'
                    ? 'warning'
                    : selectedOrder.status === 'rejected'
                      ? 'error'
                      : 'default'
              "
              size="small"
              :bordered="false"
            >
              {{
                {
                  new: '新建',
                  partially_filled: '部分成交',
                  filled: '已成交',
                  canceled: '已撤销',
                  rejected: '已拒绝',
                  expired: '已过期',
                }[selectedOrder.status] || selectedOrder.status
              }}
            </NTag>
          </NDescriptionsItem>
          <NDescriptionsItem label="盈亏 (PnL)">
            <NText
              v-if="selectedOrder.pnl && parseFloat(selectedOrder.pnl) !== 0"
              :type="parseFloat(selectedOrder.pnl) > 0 ? 'success' : 'error'"
              strong
            >
              {{ parseFloat(selectedOrder.pnl) > 0 ? '+' : '' }}{{ selectedOrder.pnl }}
            </NText>
            <NText v-else depth="3">-</NText>
          </NDescriptionsItem>
          <NDescriptionsItem label="手续费">
            {{ selectedOrder.fee || '-' }}
          </NDescriptionsItem>
          <NDescriptionsItem label="手续费币种">
            {{ selectedOrder.fee_asset || '-' }}
          </NDescriptionsItem>
        </NDescriptions>

        <NDescriptions
          label-placement="left"
          bordered
          :column="2"
          size="small"
          style="margin-top: 16px"
          title="高级信息"
        >
          <NDescriptionsItem label="杠杆倍数">
            {{ selectedOrder.leverage ? selectedOrder.leverage + 'x' : '-' }}
          </NDescriptionsItem>
          <NDescriptionsItem label="保证金模式">
            <NTag v-if="selectedOrder.leverage > 0" size="small" :bordered="false">
              {{ selectedOrder.is_isolated ? '逐仓' : '全仓' }}
            </NTag>
            <NText v-else depth="3">-</NText>
          </NDescriptionsItem>
          <NDescriptionsItem label="只减仓">
            {{ selectedOrder.reduce_only ? '是' : '否' }}
          </NDescriptionsItem>
          <NDescriptionsItem label="内部 ID">
            <NText depth="3">{{ selectedOrder.id }}</NText>
          </NDescriptionsItem>
        </NDescriptions>

        <NDescriptions
          label-placement="left"
          bordered
          :column="2"
          size="small"
          style="margin-top: 16px"
          title="时间信息"
        >
          <NDescriptionsItem label="下单时间">
            {{ formatTime(selectedOrder.order_time) }}
          </NDescriptionsItem>
          <NDescriptionsItem label="更新时间">
            {{ formatTime(selectedOrder.update_time) }}
          </NDescriptionsItem>
        </NDescriptions>
      </template>
    </NModal>

    <NDropdown
      placement="bottom-start"
      trigger="manual"
      :x="contextMenuX"
      :y="contextMenuY"
      :options="contextMenuOptions"
      :show="showContextMenu"
      :on-clickoutside="handleContextMenuClickOutside"
      @select="handleContextMenuSelect"
    />
  </div>
</template>

<style scoped>
.data-query {
  max-width: 1400px;
}

.pagination-wrapper {
  margin-top: 16px;
  padding-top: 12px;
  border-top: 1px solid var(--n-border-color, rgba(128, 128, 128, 0.2));
}
</style>

