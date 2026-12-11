<script setup lang="ts">

import { computed, h, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NDataTable,
  NEmpty,
  NRadioButton,
  NRadioGroup,
  NSpace,
  NTag,
  NText,
  NTooltip,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import { ExchangeService } from '@services/index'
import { useAuthStore } from '@/stores/auth'
import { useLogStore } from '@/stores/log'
import { usePermission } from '@/composables/usePermission'
import { PERMISSIONS } from '@/types'
import type { OpenOrder, Position } from '@/types'
import {
  directionText,
  formatBeijingTime,
  isConditionalCategory,
  isProtectiveOrder,
  orderCategoryLabel,
  orderCategoryTagType,
  orderMarket,
  orderRowKey,
  priceText,
  triggerByLabel,
  triggerText,
} from '@/composables/openOrderFormat'

const props = defineProps<{
  orders: OpenOrder[]
  positions: Position[]
  accountKeyOf: (keyId: number) => string
  accountNameOf: (keyId: number) => string
  scopeName: string | null
}>()

const emit = defineEmits<{
  (e: 'cancelled', keyIds: number[]): void
}>()

const dialog = useDialog()
const message = useMessage()
const authStore = useAuthStore()
const log = useLogStore()
const { can } = usePermission()

const canCancel = computed(() => can(PERMISSIONS.ORDER_CANCEL))

type OrderFilter = 'all' | 'normal' | 'conditional'
const filter = ref<OrderFilter>('all')

const normalOrders = computed(() => props.orders.filter((o) => !isConditionalCategory(o)))
const conditionalOrders = computed(() => props.orders.filter((o) => isConditionalCategory(o)))

const visibleOrders = computed(() => {
  if (filter.value === 'normal') return normalOrders.value
  if (filter.value === 'conditional') return conditionalOrders.value
  return props.orders
})

const positionKeys = computed(() => {
  const set = new Set<string>()
  for (const p of props.positions) {
    if (Math.abs(parseFloat(p.size || '0')) > 0) {
      set.add(`${props.accountKeyOf(p.api_key_id)}|${p.symbol}`)
    }
  }
  return set
})

function isOrphan(order: OpenOrder): boolean {
  if (!isProtectiveOrder(order)) return false
  if (orderMarket(order) !== 'futures') return false
  return !positionKeys.value.has(`${props.accountKeyOf(order.api_key_id)}|${order.symbol}`)
}

const checkedKeys = ref<string[]>([])

watch(
  () => props.orders,
  (orders) => {
    const alive = new Set(orders.map(orderRowKey))
    checkedKeys.value = checkedKeys.value.filter((k) => alive.has(k))
  },
)

const checkedOrders = computed(() => {
  const set = new Set(checkedKeys.value)
  return props.orders.filter((o) => set.has(orderRowKey(o)))
})

const cancellingKeys = ref<Set<string>>(new Set())
const batchRunning = ref(false)

function orderLine(order: OpenOrder): string {
  const trigger = isConditionalCategory(order) ? ` · 触发 ${triggerText(order)}` : ` · 价格 ${priceText(order)}`
  return `${props.accountNameOf(order.api_key_id)} · ${order.symbol} · ${orderCategoryLabel(order)} · ${directionText(order)}${trigger}`
}

function readableError(e: any): string {
  const raw = e?.message || String(e)
  const text = String(raw).trim()
  if (text.startsWith('{')) {
    try {
      const parsed = JSON.parse(text)
      if (parsed && typeof parsed.message === 'string' && parsed.message) return parsed.message
    } catch {
    }
  }
  return text
}

async function cancelOne(order: OpenOrder): Promise<string | null> {
  try {
    if (order.is_algo) {
      await ExchangeService.CancelConditionalOrder(authStore.userId!, order.api_key_id, order.symbol, order.order_id)
    } else {
      await ExchangeService.CancelOrder(authStore.userId!, order.api_key_id, order.symbol, order.order_id, orderMarket(order))
    }
    log.success('order', `撤单成功: ${order.symbol} ${orderCategoryLabel(order)}`, `账户: ${props.accountNameOf(order.api_key_id)}, 订单号: ${order.order_id}`)
    return null
  } catch (e: any) {
    const errMsg = readableError(e)
    log.error('order', `撤单失败: ${order.symbol} ${orderCategoryLabel(order)}`, errMsg)
    return errMsg
  }
}

async function runCancel(orders: OpenOrder[]) {
  if (orders.length === 0) return
  batchRunning.value = true
  const keys = orders.map(orderRowKey)
  for (const k of keys) cancellingKeys.value.add(k)

  let success = 0
  const failures: string[] = []
  const touchedKeyIds = new Set<number>()
  try {
    for (const order of orders) {
      const err = await cancelOne(order)
      touchedKeyIds.add(order.api_key_id)
      if (err === null) {
        success++
      } else {
        failures.push(`${order.symbol}: ${err}`)
      }
      cancellingKeys.value.delete(orderRowKey(order))
    }
  } finally {
    for (const k of keys) cancellingKeys.value.delete(k)
    batchRunning.value = false
  }

  if (failures.length === 0) {
    message.success(orders.length === 1 ? '撤单成功' : `已撤销 ${success} 条委托`)
  } else if (success === 0) {
    message.error(`撤单失败: ${failures[0]}${failures.length > 1 ? ` 等 ${failures.length} 条` : ''}`, { duration: 6000 })
  } else {
    message.warning(`撤销完成: ${success} 成功, ${failures.length} 失败(${failures[0]})`, { duration: 6000 })
  }

  if (touchedKeyIds.size > 0) {
    emit('cancelled', Array.from(touchedKeyIds))
  }
}

function confirmCancel(orders: OpenOrder[], title: string) {
  if (orders.length === 0) return
  const hasProtective = orders.some(isProtectiveOrder)
  const shown = orders.slice(0, 10)
  dialog.warning({
    title,
    content: () => h('div', { style: 'line-height: 1.8; max-width: 520px' }, [
      ...shown.map((o) => h('div', { style: 'font-size: 13px; overflow-wrap: anywhere' }, orderLine(o))),
      orders.length > shown.length ? h(NText, { depth: 3 }, { default: () => `… 另有 ${orders.length - shown.length} 条` }) : null,
      h(NAlert, { type: 'warning', showIcon: false, style: 'margin-top: 10px' }, {
        default: () => hasProtective
          ? '包含止盈止损单:撤掉后对应仓位将失去保护,请确认。'
          : '撤单后不可恢复,请确认。',
      }),
    ]),
    positiveText: `确认撤单${orders.length > 1 ? ` (${orders.length})` : ''}`,
    negativeText: '取消',
    onPositiveClick: () => {
      void runCancel(orders)
    },
  })
}

function cancelSingle(order: OpenOrder) {
  confirmCancel([order], '确认撤单')
}

function cancelChecked() {
  confirmCancel(checkedOrders.value, `撤销选中的 ${checkedOrders.value.length} 条委托`)
}

function cancelAllInScope() {
  confirmCancel(props.orders, `撤销 ${props.scopeName || ''} 的全部 ${props.orders.length} 条委托`)
}

const columns = computed<DataTableColumns<OpenOrder>>(() => [
  { type: 'selection', width: 40, disabled: () => !canCancel.value || batchRunning.value },
  ...(props.scopeName ? [] : [{
    title: '账户',
    key: 'account',
    width: 110,
    ellipsis: { tooltip: true },
    render: (row: OpenOrder) => props.accountNameOf(row.api_key_id),
  }]),
  {
    title: '交易对',
    key: 'symbol',
    width: 190,
    sorter: (a, b) => a.symbol.localeCompare(b.symbol),
    render: (row) => h(NSpace, { size: 4, align: 'center', wrap: true }, {
      default: () => [
        h(NText, { strong: true }, { default: () => row.symbol }),
        isOrphan(row)
          ? h(NTooltip, {}, {
            trigger: () => h(NTag, { size: 'tiny', type: 'warning', bordered: true }, { default: () => '无对应仓位' }),
            default: () => '这个交易对已经没有仓位,但止盈止损单还挂着;触发后可能反向开仓,建议撤掉',
          })
          : null,
      ],
    }),
  },
  {
    title: '市场',
    key: 'market',
    width: 60,
    render: (row) => (orderMarket(row) === 'spot' ? '现货' : '合约'),
  },
  {
    title: '类别',
    key: 'category',
    width: 96,
    render: (row) => h(NTag, { size: 'small', bordered: false, type: orderCategoryTagType(row) }, { default: () => orderCategoryLabel(row) }),
  },
  {
    title: '方向',
    key: 'side',
    width: 96,
    render: (row) => h(NText, { type: row.side === 'buy' ? 'success' : 'error', strong: true }, { default: () => directionText(row) }),
  },
  {
    title: '触发价',
    key: 'trigger',
    width: 210,
    render: (row) => {
      const by = triggerByLabel(row)
      return h('span', {}, [
        triggerText(row),
        by ? h(NText, { depth: 3, style: 'font-size: 12px; margin-left: 6px' }, { default: () => by }) : null,
      ])
    },
  },
  { title: '委托价', key: 'price', width: 96, render: (row) => priceText(row) },
  {
    title: '数量 / 已成交',
    key: 'quantity',
    width: 130,
    render: (row) => {
      if (row.close_position && (!row.quantity || Number(row.quantity) === 0)) return '全部仓位'
      return h('span', {}, [
        row.quantity || '--',
        h(NText, { depth: 3 }, { default: () => ` / ${row.filled_qty || '0'}` }),
      ])
    },
  },
  {
    title: '平仓方式',
    key: 'close_mode',
    width: 84,
    render: (row) => (row.close_position ? '全部平仓' : (row.reduce_only ? '只减仓' : '--')),
  },
  {
    title: '创建时间',
    key: 'created_time',
    width: 100,
    sorter: (a, b) => (a.created_time || 0) - (b.created_time || 0),
    render: (row) => formatBeijingTime(row.created_time),
  },
  {
    title: '操作',
    key: 'actions',
    width: 76,
    fixed: 'right',
    render: (row) => h(NButton, {
      size: 'small',
      type: 'error',
      ghost: true,
      disabled: !canCancel.value || (batchRunning.value && !cancellingKeys.value.has(orderRowKey(row))),
      loading: cancellingKeys.value.has(orderRowKey(row)),
      onClick: () => cancelSingle(row),
    }, { default: () => '撤单' }),
  },
])
</script>

<template>
  <div class="orders-panel">
    <div class="toolbar">
      <NRadioGroup v-model:value="filter" size="small" aria-label="委托筛选">
        <NRadioButton value="all">全部 {{ orders.length }}</NRadioButton>
        <NRadioButton value="normal">普通挂单 {{ normalOrders.length }}</NRadioButton>
        <NRadioButton value="conditional">止盈止损 {{ conditionalOrders.length }}</NRadioButton>
      </NRadioGroup>
      <NSpace align="center" :size="8">
        <NText depth="3" style="font-size: 12px">时间为北京时间</NText>
        <NTooltip :disabled="canCancel">
          <template #trigger>
            <NButton
              size="small"
              type="error"
              :disabled="!canCancel || checkedOrders.length === 0 || batchRunning"
              @click="cancelChecked"
            >
              撤销选中 ({{ checkedOrders.length }})
            </NButton>
          </template>
          没有撤单权限
        </NTooltip>
        <NButton
          v-if="scopeName && orders.length > 0"
          size="small"
          type="error"
          ghost
          :disabled="!canCancel || batchRunning"
          @click="cancelAllInScope"
        >
          撤销本账户全部委托
        </NButton>
      </NSpace>
    </div>

    <NDataTable
      v-if="visibleOrders.length > 0"
      v-model:checked-row-keys="checkedKeys"
      :columns="columns"
      :data="visibleOrders"
      :row-key="orderRowKey"
      :bordered="false"
      :single-line="false"
      size="small"
      :scroll-x="scopeName ? 1180 : 1290"
      :max-height="520"
    />
    <NEmpty v-else description="没有符合条件的委托" style="padding: 40px 0" />
  </div>
</template>

<style scoped>
.orders-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
</style>
