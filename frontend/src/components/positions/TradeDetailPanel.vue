<script setup lang="ts">

import { computed, h, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NDataTable,
  NDescriptions,
  NDescriptionsItem,
  NEmpty,
  NIcon,
  NSpace,
  NSpin,
  NTag,
  NText,
  type DataTableColumns,
} from 'naive-ui'
import { ArrowBackOutline, RefreshOutline } from '@vicons/ionicons5'
import { FuturesHistoryService } from '@services/index'
import { useAuthStore } from '@/stores/auth'
import { formatBeijing, formatBeijingMs } from '@/composables/beijingTime'
import type { HistoryAccount, OrderTradeDetail, OrderTradeRow, TradeDetailTarget } from '@/types'

const props = defineProps<{
  account: HistoryAccount | null
  target: TradeDetailTarget | null
}>()
const emit = defineEmits<{ (e: 'back'): void }>()

const authStore = useAuthStore()
const loading = ref(false)
const errorText = ref('')
const detail = ref<OrderTradeDetail | null>(null)

const apiKeyId = computed(() => (props.account ? props.account.primaryId : 0))

async function load() {
  const t = props.target
  const id = apiKeyId.value
  if (!authStore.userId || !id || !t) return
  loading.value = true
  errorText.value = ''
  try {
    const res = await FuturesHistoryService.GetOrderTradeDetail(authStore.userId, id, t.symbol, t.orderId)
    if (props.target !== t || apiKeyId.value !== id) return
    detail.value = (res || null) as unknown as OrderTradeDetail | null
  } catch (e: any) {
    errorText.value = e?.message || String(e)
  } finally {
    loading.value = false
  }
}

watch(() => [props.target, apiKeyId.value], () => {
  detail.value = null
  errorText.value = ''
  if (props.target && apiKeyId.value) void load()
}, { immediate: true })

const order = computed(() => detail.value?.order || null)
const local = computed(() => detail.value?.local_order || null)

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
function zeroDash(s: string | undefined | null): string {
  if (!s || toNum(s) === 0) return '--'
  return s
}
function msTime(ms: number | undefined | null): string {
  return ms ? formatBeijing(ms) : '--'
}

const STATUS_TEXT: Record<string, string> = {
  NEW: '未成交',
  PARTIALLY_FILLED: '部分成交',
  FILLED: '已成交',
  CANCELED: '已撤销',
  EXPIRED: '已过期',
  EXPIRED_IN_MATCH: '撮合中过期(自成交保护)',
  REJECTED: '已拒绝',
}
const TYPE_TEXT: Record<string, string> = {
  LIMIT: '限价',
  MARKET: '市价',
  STOP: '止损限价',
  STOP_MARKET: '止损市价',
  TAKE_PROFIT: '止盈限价',
  TAKE_PROFIT_MARKET: '止盈市价',
  TRAILING_STOP_MARKET: '追踪止损',
  LIQUIDATION: '强平',
}
const TIF_TEXT: Record<string, string> = {
  GTC: 'GTC 一直有效',
  IOC: 'IOC 立即成交,剩余撤销',
  FOK: 'FOK 全部成交,否则撤销',
  GTX: 'GTX 只做挂单',
  GTD: 'GTD 到期撤销',
}
const WORKING_TYPE_TEXT: Record<string, string> = {
  CONTRACT_PRICE: '最新价',
  MARK_PRICE: '标记价',
}
const PRICE_MATCH_TEXT: Record<string, string> = {
  NONE: '不使用',
  OPPONENT: '对手价',
  OPPONENT_5: '对手价 5 档',
  OPPONENT_10: '对手价 10 档',
  OPPONENT_20: '对手价 20 档',
  QUEUE: '排队价',
  QUEUE_5: '排队价 5 档',
  QUEUE_10: '排队价 10 档',
  QUEUE_20: '排队价 20 档',
}
const STP_TEXT: Record<string, string> = {
  NONE: '不启用',
  EXPIRE_TAKER: '撤销吃单方',
  EXPIRE_MAKER: '撤销挂单方',
  EXPIRE_BOTH: '双方都撤销',
}
const LOCAL_STATUS_TEXT: Record<string, string> = {
  new: '未成交',
  partially_filled: '部分成交',
  filled: '已成交',
  canceled: '已撤销',
  rejected: '已拒绝',
  expired: '已过期',
}
const LOCAL_TYPE_TEXT: Record<string, string> = {
  market: '市价',
  limit: '限价',
  stop_limit: '止损限价',
  stop_market: '止损市价',
  take_profit: '止盈限价',
  take_profit_market: '止盈市价',
  trailing_stop_market: '追踪止损',
}
function mapText(map: Record<string, string>, v: string | undefined | null): string {
  if (!v) return '--'
  return map[v] || v
}

function directionText(side: string, positionSide: string, reduceOnly: boolean): string {
  const buy = side.toUpperCase() === 'BUY'
  const ps = positionSide.toUpperCase()
  if (ps === 'LONG') return buy ? '开多' : '平多'
  if (ps === 'SHORT') return buy ? '平空' : '开空'
  if (reduceOnly) return buy ? '平空' : '平多'
  return buy ? '买入' : '卖出'
}

const headerDirection = computed(() => {
  if (order.value) return directionText(order.value.side, order.value.position_side, order.value.reduce_only)
  if (local.value) return directionText(local.value.side, local.value.position_side === 'both' ? 'BOTH' : local.value.position_side, local.value.reduce_only)
  return ''
})

const commissionText = computed(() => {
  const list = detail.value?.commissions || []
  if (list.length === 0) return '0'
  return list.map((c) => `${c.amount} ${c.asset}`).join('、')
})

const tradeColumns: DataTableColumns<OrderTradeRow> = [
  { title: '成交时间', key: 'time', width: 190, render: (row) => (row.time ? formatBeijingMs(row.time) : '--') },
  {
    title: '方向',
    key: 'side',
    width: 70,
    render: (row) => h(NText, { type: row.side === 'BUY' ? 'success' : 'error' }, { default: () => (row.side === 'BUY' ? '买入' : '卖出') }),
  },
  { title: '价格', key: 'price', width: 120 },
  { title: '数量', key: 'qty', width: 110 },
  { title: '成交额', key: 'quote_qty', width: 120, render: (row) => row.quote_qty || '--' },
  {
    title: '已实现盈亏',
    key: 'realized_pnl',
    width: 110,
    render: (row) => h(NText, { type: pnlType(row.realized_pnl) }, { default: () => fmtSigned(row.realized_pnl) }),
  },
  { title: '手续费', key: 'commission', width: 140, render: (row) => `${row.commission} ${row.commission_asset}` },
  {
    title: '挂单/吃单',
    key: 'maker',
    width: 80,
    render: (row) => h(NTag, { size: 'small', bordered: false, type: row.maker ? 'info' : 'default' }, { default: () => (row.maker ? '挂单' : '吃单') }),
  },
  { title: '成交 ID', key: 'trade_id', width: 130 },
]
</script>

<template>
  <div>
    <NEmpty v-if="!account" description="请先在左侧选择一个账户" style="padding: 40px 0" />
    <NEmpty
      v-else-if="!target"
      description="在「历史委托」里双击一个订单,或右键选「查看成交明细」,这里会显示该订单的完整信息和每一笔成交"
      style="padding: 40px 0"
    />

    <template v-else>
      <NSpace align="center" justify="space-between" style="margin-bottom: 10px">
        <NSpace align="center" :size="10">
          <NButton size="small" quaternary @click="emit('back')">
            <template #icon><NIcon :component="ArrowBackOutline" /></template>
            返回历史委托
          </NButton>
          <NText strong>{{ target.symbol }}</NText>
          <NText v-if="headerDirection" :type="headerDirection.includes('多') || headerDirection === '买入' ? 'success' : 'error'">{{ headerDirection }}</NText>
          <NText depth="3" style="font-size: 12px">订单号 {{ target.orderId }}</NText>
        </NSpace>
        <NButton size="small" :loading="loading" @click="load">
          <template #icon><NIcon :component="RefreshOutline" /></template>
          重新查询
        </NButton>
      </NSpace>

      <NSpin :show="loading">
        <NAlert v-if="errorText" type="error" :show-icon="false" style="margin-bottom: 10px">查询失败:{{ errorText }}</NAlert>

        <template v-if="detail">
          <NAlert v-if="detail.order_error" type="warning" :show-icon="false" style="margin-bottom: 10px">
            交易所查不到这个订单的完整信息({{ detail.order_error }})。币安规定超过 90 天、或已撤销 / 已过期且无成交超过 3 天的订单查不到;
            下面显示本地记录。
          </NAlert>

          <NDescriptions v-if="order" :column="6" size="small" label-placement="top" bordered style="margin-bottom: 12px">
            <NDescriptionsItem label="状态">{{ mapText(STATUS_TEXT, order.status) }}</NDescriptionsItem>
            <NDescriptionsItem label="类型">
              {{ mapText(TYPE_TEXT, order.type) }}
              <NText v-if="order.orig_type && order.orig_type !== order.type" depth="3">(原始:{{ mapText(TYPE_TEXT, order.orig_type) }})</NText>
            </NDescriptionsItem>
            <NDescriptionsItem label="持仓方向">{{ order.position_side === 'BOTH' ? '单向持仓' : `双向 ${order.position_side}` }}</NDescriptionsItem>
            <NDescriptionsItem label="只减仓 / 全部平仓">{{ order.reduce_only ? '是' : '否' }} / {{ order.close_position ? '是' : '否' }}</NDescriptionsItem>
            <NDescriptionsItem label="有效方式">{{ mapText(TIF_TEXT, order.time_in_force) }}</NDescriptionsItem>
            <NDescriptionsItem label="下单时间">{{ msTime(order.time) }}</NDescriptionsItem>
            <NDescriptionsItem label="委托价">{{ zeroDash(order.price) === '--' ? '市价' : order.price }}</NDescriptionsItem>
            <NDescriptionsItem label="触发价">{{ zeroDash(order.stop_price) }}</NDescriptionsItem>
            <NDescriptionsItem label="成交均价">{{ zeroDash(order.avg_price) }}</NDescriptionsItem>
            <NDescriptionsItem label="成交额">{{ zeroDash(order.cum_quote) }}</NDescriptionsItem>
            <NDescriptionsItem label="触发价依据">{{ zeroDash(order.stop_price) === '--' ? '--' : mapText(WORKING_TYPE_TEXT, order.working_type) }}{{ order.price_protect ? '(开启触发保护)' : '' }}</NDescriptionsItem>
            <NDescriptionsItem label="最后更新">{{ msTime(order.update_time) }}</NDescriptionsItem>
            <NDescriptionsItem label="委托数量">{{ order.close_position ? '全部仓位' : order.orig_qty }}</NDescriptionsItem>
            <NDescriptionsItem label="已成交数量">{{ order.executed_qty }}</NDescriptionsItem>
            <NDescriptionsItem label="追踪止损">
              <template v-if="order.activate_price || order.price_rate">
                激活 {{ zeroDash(order.activate_price) }},回调 {{ order.price_rate ? `${order.price_rate}%` : '--' }}
              </template>
              <template v-else>--</template>
            </NDescriptionsItem>
            <NDescriptionsItem label="价格匹配">{{ mapText(PRICE_MATCH_TEXT, order.price_match) }}</NDescriptionsItem>
            <NDescriptionsItem label="自成交保护">{{ mapText(STP_TEXT, order.self_trade_prevention_mode) }}</NDescriptionsItem>
            <NDescriptionsItem label="客户端订单号">{{ order.client_order_id || '--' }}</NDescriptionsItem>
          </NDescriptions>

          <NDescriptions v-else-if="local" :column="4" size="small" label-placement="top" bordered style="margin-bottom: 12px">
            <NDescriptionsItem label="状态(本地)">{{ mapText(LOCAL_STATUS_TEXT, local.status) }}</NDescriptionsItem>
            <NDescriptionsItem label="类型(本地)">{{ mapText(LOCAL_TYPE_TEXT, local.type) }}</NDescriptionsItem>
            <NDescriptionsItem label="委托价">{{ zeroDash(local.price) === '--' ? '市价' : local.price }}</NDescriptionsItem>
            <NDescriptionsItem label="成交均价">{{ zeroDash(local.avg_price) }}</NDescriptionsItem>
            <NDescriptionsItem label="委托数量">{{ local.quantity }}</NDescriptionsItem>
            <NDescriptionsItem label="已成交数量">{{ local.filled_qty || '0' }}</NDescriptionsItem>
            <NDescriptionsItem label="触发价">{{ zeroDash(local.stop_price) }}</NDescriptionsItem>
            <NDescriptionsItem label="只减仓">{{ local.reduce_only ? '是' : '否' }}</NDescriptionsItem>
            <NDescriptionsItem label="下单时间">{{ formatBeijing(local.order_time) || '--' }}</NDescriptionsItem>
          </NDescriptions>

          <NSpace :size="18" style="margin-bottom: 8px; font-size: 13px">
            <NText depth="3">{{ detail.trades.length }} 笔成交(挂单 {{ detail.maker_count }} / 吃单 {{ detail.taker_count }})</NText>
            <NText depth="3">总量 {{ detail.total_qty }}</NText>
            <NText depth="3">均价 {{ detail.avg_price || '--' }}</NText>
            <NText depth="3">成交额 {{ detail.total_quote }}</NText>
            <NText depth="3">已实现盈亏 <NText :type="pnlType(detail.realized_pnl)">{{ fmtSigned(detail.realized_pnl) }}</NText></NText>
            <NText depth="3">手续费 {{ commissionText }}</NText>
            <NText v-if="detail.first_time" depth="3">
              {{ formatBeijingMs(detail.first_time) }}{{ detail.last_time !== detail.first_time ? ` ~ ${formatBeijingMs(detail.last_time)}` : '' }}
            </NText>
          </NSpace>

          <NAlert v-if="detail.trade_error" type="warning" :show-icon="false" style="margin-bottom: 10px">
            从交易所补查成交失败:{{ detail.trade_error }}(下面只有本地已有的成交)
          </NAlert>

          <NDataTable
            v-if="detail.trades.length > 0"
            :columns="tradeColumns"
            :data="detail.trades"
            :row-key="(row: OrderTradeRow) => row.trade_id"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="1080"
            :max-height="460"
          />
          <NEmpty v-else description="这个订单没有成交" style="padding: 30px 0" />

          <NText depth="3" style="display: block; margin-top: 8px; font-size: 12px">
            时间为北京时间。订单信息每次打开都向币安查询一次;成交优先用本地数据,本地不全时向币安补查并保存。
          </NText>
        </template>
      </NSpin>
    </template>
  </div>
</template>
