<script setup lang="ts">

import { computed, h, ref, watch } from 'vue'
import {
  NAlert,
  NDataTable,
  NEmpty,
  NInput,
  NRadioButton,
  NRadioGroup,
  NSelect,
  NSpace,
  NSpin,
  NTag,
  NText,
  NTooltip,
  type DataTableColumns,
} from 'naive-ui'
import { FuturesHistoryService } from '@services/index'
import { useAuthStore } from '@/stores/auth'
import { formatBeijingTime } from '@/composables/openOrderFormat'
import { useFuturesHistorySync } from '@/composables/useFuturesHistorySync'
import HistorySyncBar from '@/components/positions/HistorySyncBar.vue'
import type { HistoryAccount, PositionHistoryCycle } from '@/types'

const props = defineProps<{
  account: HistoryAccount | null
  active: boolean
  extraSymbols: string[]
}>()

const authStore = useAuthStore()
const historySync = useFuturesHistorySync()

const loading = ref(false)
const cycles = ref<PositionHistoryCycle[]>([])
const loadError = ref('')
const loadedOnce = ref(false)

const lookbackDays = ref<number>(7)
const lookbackOptions = [
  { label: '最近 7 天', value: 7 },
  { label: '最近 30 天', value: 30 },
  { label: '最近 3 个月', value: 89 },
]
const symbolKeyword = ref('')
const statusFilter = ref<'all' | 'closed' | 'open'>('all')

const unsupportedReason = computed(() => {
  if (!props.account) return '请先在左侧选择一个账户。历史仓位按单个账户查询,避免一次请求太多被交易所限频。'
  if (props.account.exchange.toLowerCase() !== 'binance') return `${props.account.exchange.toUpperCase()} 暂不支持历史仓位,目前只支持 Binance U 本位合约。`
  return ''
})
const apiKeyId = computed(() => (props.account && !unsupportedReason.value ? props.account.primaryId : 0))

async function loadLocal(options: { silent?: boolean } = {}) {
  const id = apiKeyId.value
  if (!authStore.userId || !id) return
  if (!options.silent) loading.value = true
  try {
    const res = await FuturesHistoryService.GetPositionHistory(authStore.userId, id)
    if (id !== apiKeyId.value) return
    cycles.value = (res?.cycles || []) as unknown as PositionHistoryCycle[]
    loadError.value = ''
    loadedOnce.value = true
  } catch (e: any) {
    loadError.value = e?.message || String(e)
  } finally {
    if (!options.silent) loading.value = false
  }
}

watch(() => [props.active, apiKeyId.value], () => {
  cycles.value = []
  loadError.value = ''
  loadedOnce.value = false
  if (props.active && apiKeyId.value) void loadLocal()
}, { immediate: true })

watch(() => historySync.doneCountOf(apiKeyId.value), () => {
  if (props.active && apiKeyId.value) void loadLocal({ silent: true })
})

const syncing = computed(() => historySync.isSyncing(apiKeyId.value))

const visibleCycles = computed(() => {
  const since = Date.now() - lookbackDays.value * 24 * 3600 * 1000
  const kw = symbolKeyword.value.trim().toUpperCase()
  return cycles.value.filter((c) => {
    if (c.status !== 'open' && c.last_trade_time < since) return false
    if (kw && !c.symbol.includes(kw)) return false
    if (statusFilter.value !== 'all' && c.status !== statusFilter.value) return false
    return true
  })
})

const summary = computed(() => {
  let realized = 0
  let fee = 0
  let funding = 0
  let net = 0
  let closed = 0
  for (const c of visibleCycles.value) {
    if (c.status === 'closed') closed++
    if (c.settle_asset !== 'USDT' && c.settle_asset !== 'USDC') continue
    realized += toNum(c.realized_pnl)
    fee += toNum(c.commission)
    funding += toNum(c.funding_fee)
    net += toNum(c.net_pnl)
  }
  return { count: visibleCycles.value.length, closed, realized, fee, funding, net }
})

const emptyText = computed(() => {
  if (syncing.value) return '正在刷新,请稍候'
  if (!loadedOnce.value) return '正在读取本地数据'
  if (cycles.value.length === 0) return '本地还没有数据,点上方「刷新」从币安拉取'
  return '这段时间没有历史仓位(可以把回看天数改大后点「刷新」)'
})

function toNum(s: string | undefined | null): number {
  const n = Number(s)
  return Number.isFinite(n) ? n : 0
}

function fmtSigned(s: string): string {
  const n = toNum(s)
  return `${n > 0 ? '+' : ''}${n.toFixed(4)}`
}

function pnlType(s: string): 'success' | 'error' | 'default' {
  const n = toNum(s)
  if (n > 0) return 'success'
  if (n < 0) return 'error'
  return 'default'
}

function fmtPrice(s: string): string {
  return s ? s : '--'
}

const columns = computed<DataTableColumns<PositionHistoryCycle>>(() => [
  {
    title: '仓位',
    key: 'symbol',
    width: 160,
    fixed: 'left',
    render: (row) => h('div', {}, [
      h('div', { style: 'display:flex;align-items:center;gap:6px' }, [
        h(NText, { strong: true }, { default: () => row.symbol }),
        h(NTag, { size: 'small', bordered: false, type: row.direction === 'long' ? 'success' : 'error' },
          { default: () => (row.direction === 'long' ? '多' : '空') }),
      ]),
      h(NText, { depth: 3, style: 'font-size:12px' },
        { default: () => `${row.position_side === 'BOTH' ? '单向' : '双向'} · ${row.order_count} 单 / ${row.trade_count} 笔` }),
    ]),
  },
  {
    title: '开仓 / 平仓时间',
    key: 'open_time',
    width: 140,
    sorter: (a, b) => a.open_time - b.open_time,
    render: (row) => h('div', {}, [
      h('div', {}, row.incomplete ? `${formatBeijingTime(row.open_time)} 前` : formatBeijingTime(row.open_time)),
      h(NText, { depth: 3, style: 'font-size:12px' },
        { default: () => (row.close_time ? formatBeijingTime(row.close_time) : '持仓中') }),
    ]),
  },
  {
    title: '开仓 / 平仓均价',
    key: 'avg_open_price',
    width: 135,
    render: (row) => h('div', {}, [
      h('div', {}, fmtPrice(row.avg_open_price)),
      h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => fmtPrice(row.avg_close_price) }),
    ]),
  },
  {
    title: '最大数量',
    key: 'max_qty',
    width: 95,
    render: (row) => h('div', {}, [
      h('div', {}, row.max_qty),
      row.status === 'open'
        ? h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => `当前 ${row.current_qty}` })
        : null,
    ]),
  },
  {
    title: '已实现盈亏',
    key: 'realized_pnl',
    width: 115,
    sorter: (a, b) => toNum(a.realized_pnl) - toNum(b.realized_pnl),
    render: (row) => h(NText, { type: pnlType(row.realized_pnl) }, { default: () => fmtSigned(row.realized_pnl) }),
  },
  {
    title: '手续费',
    key: 'commission',
    width: 105,
    render: (row) => {
      const main = h('div', {}, `-${toNum(row.commission).toFixed(4)}`)
      if (!row.other_commissions || row.other_commissions.length === 0) return main
      const others = row.other_commissions.map((o) => `${o.amount} ${o.asset}`).join('、')
      return h('div', {}, [
        main,
        h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => `另 ${others}` }),
      ])
    },
  },
  {
    title: '资金费',
    key: 'funding_fee',
    width: 85,
    render: (row) => {
      if (row.funding_ambiguous) {
        return h(NTooltip, {}, {
          trigger: () => h(NText, { depth: 3 }, { default: () => '无法拆分' }),
          default: () => '双向持仓多空同时持有期间,交易所的资金费流水不区分多空,无法拆到单个仓位,未计入净盈亏。',
        })
      }
      return h(NText, { type: pnlType(row.funding_fee) }, { default: () => fmtSigned(row.funding_fee) })
    },
  },
  {
    title: '净盈亏',
    key: 'net_pnl',
    width: 120,
    sorter: (a, b) => toNum(a.net_pnl) - toNum(b.net_pnl),
    render: (row) => h('div', {}, [
      h(NText, { type: pnlType(row.net_pnl), strong: true }, { default: () => fmtSigned(row.net_pnl) }),
      h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => ` ${row.settle_asset || ''}` }),
    ]),
  },
  {
    title: '状态',
    key: 'status',
    width: 110,
    render: (row) => {
      const tags = [
        h(NTag, { size: 'small', bordered: false, type: row.status === 'open' ? 'warning' : 'default' },
          { default: () => (row.status === 'open' ? '持仓中' : '已平仓') }),
      ]
      if (row.incomplete) {
        tags.push(h(NTooltip, {}, {
          trigger: () => h(NTag, { size: 'small', bordered: false, type: 'info', style: 'margin-left:4px' },
            { default: () => '数据不全' }),
          default: () => `数据范围开始时已经持有 ${row.start_qty},更早的开仓成交不在本地数据里,开仓均价和盈亏只统计范围内的部分。`,
        }))
      }
      return h('div', {}, tags)
    },
  },
])
</script>

<template>
  <div>
    <NEmpty v-if="unsupportedReason" :description="unsupportedReason" style="padding: 40px 0" />

    <template v-else-if="account">
      <HistorySyncBar :account="account" :lookback-days="lookbackDays" :extra-symbols="extraSymbols">
        <NSelect v-model:value="lookbackDays" :options="lookbackOptions" size="small" style="width: 130px" />
        <NInput v-model:value="symbolKeyword" size="small" placeholder="搜索交易对" clearable style="width: 150px" />
        <NRadioGroup v-model:value="statusFilter" size="small">
          <NRadioButton value="all">全部</NRadioButton>
          <NRadioButton value="closed">已平仓</NRadioButton>
          <NRadioButton value="open">持仓中</NRadioButton>
        </NRadioGroup>
      </HistorySyncBar>

      <NAlert v-if="loadError" type="error" :show-icon="false" style="margin-bottom: 10px">
        读取历史仓位失败:{{ loadError }}
      </NAlert>

      <NSpace v-if="visibleCycles.length > 0" :size="18" style="margin-bottom: 8px; font-size: 13px">
        <NText depth="3">{{ summary.count }} 个仓位(已平 {{ summary.closed }})</NText>
        <NText depth="3">已实现 <NText :type="summary.realized >= 0 ? 'success' : 'error'">{{ summary.realized.toFixed(2) }}</NText></NText>
        <NText depth="3">手续费 -{{ summary.fee.toFixed(2) }}</NText>
        <NText depth="3">资金费 <NText :type="summary.funding >= 0 ? 'success' : 'error'">{{ summary.funding.toFixed(2) }}</NText></NText>
        <NTooltip>
          <template #trigger>
            <NText depth="3">净盈亏 <NText strong :type="summary.net >= 0 ? 'success' : 'error'">{{ summary.net.toFixed(2) }}</NText> U</NText>
          </template>
          只统计 USDT / USDC 结算的仓位(两者按 1:1 相加,仅供参考);BNB 等其它币付的手续费不计入。
        </NTooltip>
      </NSpace>

      <NSpin :show="loading">
        <NDataTable
          v-if="visibleCycles.length > 0"
          :columns="columns"
          :data="visibleCycles"
          :row-key="(row: PositionHistoryCycle) => row.id"
          :bordered="false"
          :single-line="false"
          size="small"
          :scroll-x="1065"
          :max-height="520"
          :pagination="{ pageSize: 50 }"
        />
        <NEmpty v-else :description="emptyText" style="padding: 40px 0" />
      </NSpin>
    </template>
  </div>
</template>
