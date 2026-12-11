<script setup lang="ts">

import { computed, h, ref, watch } from 'vue'
import {
  NAlert,
  NCard,
  NDataTable,
  NDatePicker,
  NEmpty,
  NGrid,
  NGridItem,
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
import { formatBeijing } from '@/composables/beijingTime'
import { useFuturesHistorySync } from '@/composables/useFuturesHistorySync'
import HistorySyncBar from '@/components/positions/HistorySyncBar.vue'
import type { FeeAssetTotal, FeeGroupRow, FeeSummaryResult, FeeTypeRow, HistoryAccount } from '@/types'

const props = defineProps<{
  account: HistoryAccount | null
  active: boolean
  extraSymbols: string[]
}>()

const authStore = useAuthStore()
const historySync = useFuturesHistorySync()

const DAY_MS = 24 * 3600 * 1000
const MAX_LOOKBACK_DAYS = 89

const loading = ref(false)
const result = ref<FeeSummaryResult | null>(null)
const loadError = ref('')

const rangePreset = ref<number | 'custom'>(7)
const rangeOptions = [
  { label: '最近 7 天', value: 7 },
  { label: '最近 30 天', value: 30 },
  { label: '最近 3 个月', value: MAX_LOOKBACK_DAYS },
  { label: '自定义日期', value: 'custom' },
]
const customDates = ref<[string, string] | null>(null)

function isFutureDate(ts: number): boolean {
  const d = new Date(ts)
  const cellDay = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  const beijingToday = formatBeijing(Date.now()).slice(0, 10)
  return cellDay > beijingToday
}

function currentRange(): { fromMs: number; toMs: number } | null {
  if (rangePreset.value === 'custom') {
    const d = customDates.value
    if (!d || !d[0] || !d[1]) return null
    const fromMs = Date.parse(`${d[0]}T00:00:00.000+08:00`)
    const toMs = Date.parse(`${d[1]}T23:59:59.999+08:00`)
    if (!Number.isFinite(fromMs) || !Number.isFinite(toMs)) return null
    return { fromMs, toMs }
  }
  const now = Date.now()
  return { fromMs: now - rangePreset.value * DAY_MS, toMs: now }
}

const lookbackDays = computed<number>(() => {
  if (rangePreset.value !== 'custom') return rangePreset.value
  const r = currentRange()
  if (!r) return 7
  const days = Math.ceil((Date.now() - r.fromMs) / DAY_MS)
  return Math.min(MAX_LOOKBACK_DAYS, Math.max(1, days))
})

const unsupportedReason = computed(() => {
  if (!props.account) return '请先在左侧选择一个账户。费用统计按单个账户查询,避免一次请求太多被交易所限频。'
  if (props.account.exchange.toLowerCase() !== 'binance') return `${props.account.exchange.toUpperCase()} 暂不支持费用统计,目前只支持 Binance U 本位合约。`
  return ''
})
const apiKeyId = computed(() => (props.account && !unsupportedReason.value ? props.account.primaryId : 0))

async function loadSummary(options: { silent?: boolean } = {}) {
  const id = apiKeyId.value
  if (!authStore.userId || !id) return
  const range = currentRange()
  if (!range) {
    result.value = null
    loadError.value = ''
    return
  }
  if (!options.silent) loading.value = true
  try {
    const res = await FuturesHistoryService.GetFeeSummary(authStore.userId, id, range.fromMs, range.toMs)
    if (id !== apiKeyId.value) return
    result.value = (res || null) as unknown as FeeSummaryResult | null
    loadError.value = ''
  } catch (e: any) {
    loadError.value = e?.message || String(e)
  } finally {
    if (!options.silent) loading.value = false
  }
}

watch(() => [props.active, apiKeyId.value], () => {
  result.value = null
  loadError.value = ''
  if (props.active && apiKeyId.value) void loadSummary()
}, { immediate: true })

watch([rangePreset, customDates], () => {
  if (props.active && apiKeyId.value) void loadSummary()
})

watch(() => historySync.doneCountOf(apiKeyId.value), () => {
  if (props.active && apiKeyId.value) void loadSummary({ silent: true })
})

const syncing = computed(() => historySync.isSyncing(apiKeyId.value))

const neverSynced = computed(() => !!result.value && !result.value.state?.synced_until)
const hasCovered = computed(() => !!result.value && result.value.covered_from > 0 && result.value.covered_to > 0)
const hasFees = computed(() => !!result.value && result.value.totals.length > 0)

const END_CUT_NOTICE_MS = 5 * 60 * 1000
const showEndCut = computed(() => {
  const r = result.value
  if (!r || !r.end_cut) return false
  return r.to_ms - r.covered_to > END_CUT_NOTICE_MS
})

const coveredText = computed(() => {
  const r = result.value
  if (!r || !hasCovered.value) return ''
  return `${formatBeijing(r.covered_from)} ~ ${formatBeijing(r.covered_to)}`
})

const emptyText = computed(() => {
  if (syncing.value) return '正在刷新,请稍候'
  if (rangePreset.value === 'custom' && !currentRange()) return '请选择开始和结束日期'
  if (!result.value) return '正在读取本地数据'
  if (neverSynced.value) return '本地还没有数据,点上方「刷新」从币安拉取'
  if (!hasCovered.value) return '所选日期不在本地已有数据的范围内(币安只能查最近 3 个月)'
  return '这段时间没有手续费、返佣或资金费流水'
})

const isEstimate = computed(() => !!result.value && !result.value.estimate.only_usdt)

const estimateTip = computed(() => {
  const r = result.value
  if (!r) return ''
  const lines: string[] = []
  for (const t of r.totals) {
    if (t.asset === 'USDT') continue
    lines.push(t.price_usdt ? `${t.asset} 按 ${t.price_usdt} USDT 折算` : `${t.asset} 查不到价格,没折算进去`)
  }
  const when = r.estimate.price_time ? `(价格查询时间 ${formatBeijing(r.estimate.price_time)})` : ''
  return `含非 USDT 资产,合计按当前价格折算,只是估算${when}:${lines.join(';')}。每种资产的准确数字见下方「按币种」表格。`
})

const cards = computed(() => {
  const e = result.value?.estimate
  if (!e) return []
  return [
    { title: '手续费支出', value: e.commission, type: 'default' as const, tip: '这段时间付出的合约手续费(币安流水类型 COMMISSION)。' },
    { title: '返佣与返还', value: e.rebate, type: 'success' as const, tip: '返进这个账户合约钱包的返佣(COMMISSION_REBATE、REFERRAL_KICKBACK、API_REBATE、FEE_RETURN)。返到别的账户或现货钱包的看不到。' },
    { title: '净手续费', value: e.net_commission, type: 'default' as const, tip: '手续费支出 − 返佣与返还。' },
    { title: '资金费净额', value: e.funding_net, type: signType(e.funding_net), tip: '资金费收到 − 付出(流水类型 FUNDING_FEE)。正数 = 净收到,负数 = 净付出。' },
  ]
})

const detailView = ref<'symbol' | 'day' | 'type'>('symbol')
const symbolKeyword = ref('')

const visibleSymbolRows = computed<FeeGroupRow[]>(() => {
  const rows = result.value?.by_symbol || []
  const kw = symbolKeyword.value.trim().toUpperCase()
  if (!kw) return rows
  return rows.filter((r) => r.key.includes(kw))
})

function toNum(s: string | undefined | null): number {
  const n = Number(s)
  return Number.isFinite(n) ? n : 0
}

function signType(s: string): 'success' | 'error' | 'default' {
  const n = toNum(s)
  if (n > 0) return 'success'
  if (n < 0) return 'error'
  return 'default'
}

function fmtSigned(s: string): string {
  return toNum(s) > 0 ? `+${s}` : s
}

const categoryLabel: Record<string, { text: string; type: 'default' | 'success' | 'warning' | 'info' }> = {
  commission: { text: '手续费', type: 'warning' },
  rebate: { text: '返佣与返还', type: 'success' },
  funding: { text: '资金费', type: 'info' },
  other: { text: '不计入本页', type: 'default' },
}

const incomeTypeLabel: Record<string, string> = {
  COMMISSION: '手续费',
  COMMISSION_REBATE: '手续费返现',
  REFERRAL_KICKBACK: '推荐返佣',
  API_REBATE: 'API 返佣',
  FEE_RETURN: '手续费返还',
  FUNDING_FEE: '资金费',
  REALIZED_PNL: '已实现盈亏',
  TRANSFER: '划转',
  INSURANCE_CLEAR: '强平清算费',
  WELCOME_BONUS: '体验金',
  CONTEST_REWARD: '活动奖励',
  INTERNAL_TRANSFER: '内部划转',
  AUTO_EXCHANGE: '自动兑换',
}

function amountColumns<T extends FeeAssetTotal | FeeGroupRow>(): DataTableColumns<T> {
  return [
    {
      title: '手续费支出',
      key: 'commission',
      width: 130,
      sorter: (a, b) => toNum(a.commission) - toNum(b.commission),
      render: (row) => h('div', {}, [
        h('div', {}, row.commission),
        h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => `${row.commission_count} 笔` }),
      ]),
    },
    {
      title: '返佣与返还',
      key: 'rebate',
      width: 120,
      sorter: (a, b) => toNum(a.rebate) - toNum(b.rebate),
      render: (row) => h(NText, { type: toNum(row.rebate) > 0 ? 'success' : 'default' }, { default: () => row.rebate }),
    },
    {
      title: '净手续费',
      key: 'net_commission',
      width: 120,
      sorter: (a, b) => toNum(a.net_commission) - toNum(b.net_commission),
      render: (row) => h(NText, { strong: true }, { default: () => row.net_commission }),
    },
    {
      title: '资金费 收到 / 付出',
      key: 'funding_received',
      width: 150,
      render: (row) => h('div', {}, [
        h(NText, { type: toNum(row.funding_received) > 0 ? 'success' : 'default' },
          { default: () => (toNum(row.funding_received) > 0 ? `+${row.funding_received}` : row.funding_received) }),
        h(NText, { depth: 3 }, { default: () => ' / ' }),
        h(NText, { type: toNum(row.funding_paid) > 0 ? 'error' : 'default' },
          { default: () => (toNum(row.funding_paid) > 0 ? `-${row.funding_paid}` : row.funding_paid) }),
      ]),
    },
    {
      title: '资金费净额',
      key: 'funding_net',
      width: 130,
      sorter: (a, b) => toNum(a.funding_net) - toNum(b.funding_net),
      render: (row) => h('div', {}, [
        h(NText, { type: signType(row.funding_net), strong: true }, { default: () => fmtSigned(row.funding_net) }),
        h(NText, { depth: 3, style: 'font-size:12px;display:block' }, { default: () => `${row.funding_count} 次` }),
      ]),
    },
  ]
}

const totalColumns = computed<DataTableColumns<FeeAssetTotal>>(() => [
  { title: '资产', key: 'asset', width: 80, render: (row) => h(NText, { strong: true }, { default: () => row.asset }) },
  ...amountColumns<FeeAssetTotal>(),
  {
    title: '折算价(USDT)',
    key: 'price_usdt',
    width: 120,
    render: (row) => {
      if (row.asset === 'USDT') return h(NText, { depth: 3 }, { default: () => '—' })
      if (!row.price_usdt) return h(NText, { type: 'warning' }, { default: () => '查不到' })
      return h(NText, { depth: 3 }, { default: () => row.price_usdt })
    },
  },
])

const symbolColumns = computed<DataTableColumns<FeeGroupRow>>(() => [
  {
    title: '交易对',
    key: 'key',
    width: 150,
    fixed: 'left',
    sorter: (a, b) => a.key.localeCompare(b.key),
    render: (row) => h('div', {}, [
      h(NText, { strong: true }, { default: () => row.key || '(无交易对)' }),
      h(NText, { depth: 3, style: 'font-size:12px;margin-left:6px' }, { default: () => row.asset }),
    ]),
  },
  ...amountColumns<FeeGroupRow>(),
])

const dayColumns = computed<DataTableColumns<FeeGroupRow>>(() => [
  {
    title: '日期(北京)',
    key: 'key',
    width: 150,
    fixed: 'left',
    sorter: (a, b) => a.key.localeCompare(b.key),
    render: (row) => h('div', {}, [
      h(NText, { strong: true }, { default: () => row.key }),
      h(NText, { depth: 3, style: 'font-size:12px;margin-left:6px' }, { default: () => row.asset }),
    ]),
  },
  ...amountColumns<FeeGroupRow>(),
])

const typeColumns = computed<DataTableColumns<FeeTypeRow>>(() => [
  {
    title: '流水类型',
    key: 'income_type',
    width: 220,
    render: (row) => h('div', {}, [
      h(NText, {}, { default: () => incomeTypeLabel[row.income_type] || row.income_type }),
      h(NText, { depth: 3, style: 'font-size:12px;margin-left:6px' }, { default: () => row.income_type }),
    ]),
  },
  {
    title: '归类',
    key: 'category',
    width: 120,
    render: (row) => {
      const c = categoryLabel[row.category] || categoryLabel.other
      return h(NTag, { size: 'small', bordered: false, type: c.type }, { default: () => c.text })
    },
  },
  { title: '资产', key: 'asset', width: 80 },
  { title: '条数', key: 'count', width: 80, sorter: (a, b) => a.count - b.count },
  {
    title: '合计(原始正负号)',
    key: 'total',
    width: 170,
    sorter: (a, b) => toNum(a.total) - toNum(b.total),
    render: (row) => h(NText, { type: signType(row.total) }, { default: () => fmtSigned(row.total) }),
  },
])

const AMOUNT_COLUMNS_WIDTH = 650
</script>

<template>
  <div>
    <NEmpty v-if="unsupportedReason" :description="unsupportedReason" style="padding: 40px 0" />

    <template v-else-if="account">
      <HistorySyncBar :account="account" :lookback-days="lookbackDays" :extra-symbols="extraSymbols">
        <NSelect v-model:value="rangePreset" :options="rangeOptions" size="small" style="width: 130px" />
        <NDatePicker
          v-if="rangePreset === 'custom'"
          v-model:formatted-value="customDates"
          type="daterange"
          value-format="yyyy-MM-dd"
          :is-date-disabled="isFutureDate"
          size="small"
          clearable
          style="width: 240px"
        />
      </HistorySyncBar>

      <NAlert v-if="loadError" type="error" :show-icon="false" style="margin-bottom: 10px">
        读取费用统计失败:{{ loadError }}
      </NAlert>

      <NAlert
        v-if="result && hasCovered && result.start_incomplete"
        type="warning"
        :show-icon="false"
        style="margin-bottom: 10px"
      >
        所选时间从 {{ formatBeijing(result.from_ms) }} 开始,但本地数据只从 {{ formatBeijing(result.state.synced_from) }} 开始,
        之前的流水没有统计。选好时间段后点「刷新」可以补齐(币安只能查最近 3 个月)。
      </NAlert>

      <NSpace v-if="hasCovered" :size="16" style="margin-bottom: 10px; font-size: 13px">
        <NText depth="3">统计时间:{{ coveredText }}(北京时间)</NText>
        <NText v-if="showEndCut" depth="3">上次刷新之后的流水没算进来,点「刷新」更新</NText>
      </NSpace>

      <NSpin :show="loading">
        <template v-if="hasFees && result">
          <NGrid :cols="4" :x-gap="12" style="margin-bottom: 12px">
            <NGridItem v-for="c in cards" :key="c.title">
              <NCard size="small">
                <NTooltip>
                  <template #trigger>
                    <NText depth="3" style="font-size: 13px">
                      {{ c.title }}<template v-if="isEstimate">(估算)</template>
                    </NText>
                  </template>
                  {{ c.tip }}<template v-if="isEstimate"><br />{{ estimateTip }}</template>
                </NTooltip>
                <div style="margin-top: 4px">
                  <NText :type="c.type" strong style="font-size: 20px">{{ c.value }}</NText>
                  <NText depth="3" style="margin-left: 4px">USDT</NText>
                </div>
              </NCard>
            </NGridItem>
          </NGrid>

          <NAlert v-if="!result.estimate.complete" type="warning" :show-icon="false" style="margin-bottom: 10px">
            {{ result.estimate.missing_assets.join('、') }} 查不到当前价格,没有折算进上面的合计;准确数字见下方「按币种」表格。
          </NAlert>

          <NText strong style="display: block; margin-bottom: 6px">按币种(准确值)</NText>
          <NDataTable
            :columns="totalColumns"
            :data="result.totals"
            :row-key="(row: FeeAssetTotal) => row.asset"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="80 + AMOUNT_COLUMNS_WIDTH + 120"
            style="margin-bottom: 14px"
          />

          <NSpace align="center" :size="8" style="margin-bottom: 8px">
            <NRadioGroup v-model:value="detailView" size="small">
              <NRadioButton value="symbol">按交易对</NRadioButton>
              <NRadioButton value="day">按天</NRadioButton>
              <NRadioButton value="type">按流水类型</NRadioButton>
            </NRadioGroup>
            <NInput
              v-if="detailView === 'symbol'"
              v-model:value="symbolKeyword"
              size="small"
              placeholder="搜索交易对"
              clearable
              style="width: 150px"
            />
            <NText v-if="detailView === 'type'" depth="3" style="font-size: 12px">
              这段时间本地全部流水 {{ result.income_count }} 条,可以和币安 App「资金流水」逐类核对
            </NText>
          </NSpace>

          <NDataTable
            v-if="detailView === 'symbol'"
            :columns="symbolColumns"
            :data="visibleSymbolRows"
            :row-key="(row: FeeGroupRow) => `${row.key}|${row.asset}`"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="150 + AMOUNT_COLUMNS_WIDTH"
            :max-height="480"
            :pagination="{ pageSize: 50 }"
          />
          <NDataTable
            v-else-if="detailView === 'day'"
            :columns="dayColumns"
            :data="result.by_day"
            :row-key="(row: FeeGroupRow) => `${row.key}|${row.asset}`"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="150 + AMOUNT_COLUMNS_WIDTH"
            :max-height="480"
            :pagination="{ pageSize: 50 }"
          />
          <NDataTable
            v-else
            :columns="typeColumns"
            :data="result.by_type"
            :row-key="(row: FeeTypeRow) => `${row.income_type}|${row.asset}`"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="670"
            :max-height="480"
          />
        </template>
        <NEmpty v-else :description="emptyText" style="padding: 40px 0" />
      </NSpin>
    </template>
  </div>
</template>
