<script setup lang="ts">
import { ref, computed, watch, onMounted, onActivated, h } from 'vue'
import {
  NCard,
  NGrid,
  NGi,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSelect,
  NButton,
  NRadioGroup,
  NRadioButton,
  NSpace,
  NTag,
  NDivider,
  NSwitch,
  NDataTable,
  NEmpty,
  NText,
  NIcon,
  NModal,
  NDescriptions,
  NDescriptionsItem,
  NSpin,
  NAlert,
  NCheckbox,
  useMessage,
  useDialog,
  type DataTableColumns,
} from 'naive-ui'
import { useAuthStore } from '@/stores/auth'
import { useAPIStore } from '@/stores/api'
import { usePositionStore } from '@/stores/position'
import { useLogStore } from '@/stores/log'
import { ExchangeService } from '@services/index'
import { PlaceOrderRequest as BindingPlaceOrderRequest } from '@models/models'
import type { APIKey, OrderSide, OrderType, PositionSide, OpenOrder } from '@/types'
import { ORDER_CATEGORY_LABELS } from '@/types'

defineOptions({ name: 'Trading' })

const message = useMessage()
const dialog = useDialog()
const authStore = useAuthStore()
const apiStore = useAPIStore()
const positionStore = usePositionStore()
const log = useLogStore()

const selectedApiKeyId = ref<number | null>(null)
const market = ref<'spot' | 'futures'>('futures')
const submitting = ref(false)
const fetchingPrice = ref(false)
const currentPrice = ref('')
const hideSubAccounts = ref(true)

const orderForm = ref({
  symbol: 'BTCUSDT',
  side: 'buy' as OrderSide,
  type: 'limit' as OrderType,
  position_side: 'long' as PositionSide,
  price: '',
  quantity: '',
  stop_price: '',
  leverage: 10,
  reduce_only: false,
  time_in_force: 'GTC',
})

const selectedKey = computed<APIKey | undefined>(() => {
  if (!selectedApiKeyId.value) return undefined
  return apiStore.apiKeys.find(k => k.id === selectedApiKeyId.value)
})

function isSubAccountKey(k: APIKey): boolean {
  return !!k.parent_key_id || !!(k.sub_account_email && k.sub_account_email.trim())
}

const apiKeyOptions = computed(() => {
  let keys = apiStore.usableKeys
  if (hideSubAccounts.value) {
    keys = keys.filter(k => !isSubAccountKey(k))
  }
  return keys.map(k => ({
    label: `${k.label} (${k.exchange.toUpperCase()})`,
    value: k.id,
  }))
})

const orderTypeOptions = computed(() => {
  const base = [
    { label: '限价单', value: 'limit' },
    { label: '市价单', value: 'market' },
  ]
  if (market.value === 'futures') {
    base.push(
      { label: '止损限价', value: 'stop_limit' },
      { label: '止损市价', value: 'stop_market' },
    )
  }
  return base
})

const tifOptions = [
  { label: 'GTC (一直有效)', value: 'GTC' },
  { label: 'IOC (立即成交或取消)', value: 'IOC' },
  { label: 'FOK (全部成交或取消)', value: 'FOK' },
]

const showPrice = computed(() => {
  return orderForm.value.type === 'limit' || orderForm.value.type === 'stop_limit'
})
const showStopPrice = computed(() => {
  return orderForm.value.type === 'stop_limit' || orderForm.value.type === 'stop_market'
})

const filteredOpenOrders = computed(() => {
  if (!selectedApiKeyId.value) return positionStore.openOrders
  return positionStore.openOrders.filter(o => o.api_key_id === selectedApiKeyId.value)
})

const openOrderColumns: DataTableColumns<OpenOrder> = [
  { title: '交易所', key: 'exchange', width: 80,
    render: (row) => h(NTag, { size: 'small', bordered: false }, { default: () => row.exchange.toUpperCase() }),
  },
  { title: '交易对', key: 'symbol', width: 110 },
  {
    title: '方向', key: 'side', width: 60,
    render: (row) => h(NText, { type: row.side === 'buy' ? 'success' : 'error' },
      { default: () => row.side === 'buy' ? '买入' : '卖出' }),
  },
  {
    title: '类型', key: 'type', width: 80,
    render: (row) => {
      if (row.category && row.category !== 'normal') {
        return ORDER_CATEGORY_LABELS[row.category] || row.category
      }
      const map: Record<string, string> = { market: '市价', limit: '限价', stop_limit: '止损限价', stop_market: '止损市价' }
      return map[row.type] || row.type
    },
  },
  {
    title: '价格', key: 'price', width: 100,
    render: (row) => {
      if (row.is_algo) {
        const trigger = row.trigger_price || [row.tp_trigger_price, row.sl_trigger_price].filter(Boolean).join(' / ')
        return trigger ? `触发 ${trigger}` : (row.price || '--')
      }
      return row.price
    },
  },
  { title: '数量', key: 'quantity', width: 100 },
  { title: '已成交', key: 'filled_qty', width: 100 },
  {
    title: '状态', key: 'status', width: 90,
    render: (row) => {
      const map: Record<string, { text: string; type: 'success' | 'warning' | 'info' | 'error' }> = {
        new: { text: '待成交', type: 'info' },
        partially_filled: { text: '部分成交', type: 'warning' },
      }
      const conf = map[row.status] || { text: row.status, type: 'info' as const }
      return h(NTag, { type: conf.type, size: 'small', bordered: false }, { default: () => conf.text })
    },
  },
  {
    title: '操作', key: 'actions', width: 80,
    render: (row) => h(
      NButton,
      {
        size: 'small', type: 'error', ghost: true,
        onClick: () => cancelOrder(row),
      },
      { default: () => '撤单' },
    ),
  },
]

async function fetchPrice() {
  if (!selectedApiKeyId.value || !orderForm.value.symbol) {
    message.warning('请先选择 API 并输入交易对')
    return
  }
  fetchingPrice.value = true
  try {
    const price = await ExchangeService.GetPrice(selectedApiKeyId.value, orderForm.value.symbol)
    currentPrice.value = price
    message.success(`当前价格: ${price}`)
  } catch (e: any) {
    message.error(`获取价格失败: ${e?.message || e}`)
  } finally {
    fetchingPrice.value = false
  }
}

function confirmOrder() {
  if (!selectedApiKeyId.value) { message.warning('请选择 API 密钥'); return }
  if (!orderForm.value.symbol) { message.warning('请输入交易对'); return }
  if (!orderForm.value.quantity) { message.warning('请输入数量'); return }
  if (showPrice.value && !orderForm.value.price) { message.warning('限价单必须输入价格'); return }
  if (showStopPrice.value && !orderForm.value.stop_price) { message.warning('止损单必须输入触发价格'); return }

  const key = selectedKey.value
  const form = orderForm.value
  const sideText = form.side === 'buy' ? '买入' : '卖出'
  const typeMap: Record<string, string> = {
    market: '市价', limit: '限价', stop_limit: '止损限价', stop_market: '止损市价',
  }

  dialog.warning({
    title: '下单确认',
    content: () => h('div', { style: 'line-height: 2' }, [
      h('p', {}, [
        h('strong', {}, '交易所: '), `${key?.exchange.toUpperCase()} (${key?.label})`,
      ]),
      h('p', {}, [
        h('strong', {}, '市场: '), market.value === 'spot' ? '现货' : '合约',
      ]),
      h('p', {}, [
        h('strong', {}, '交易对: '), form.symbol,
      ]),
      h('p', {}, [
        h('strong', {}, '方向: '),
        h('span', { style: `color: ${form.side === 'buy' ? '#18a058' : '#d03050'}; font-weight: bold` }, sideText),
      ]),
      h('p', {}, [
        h('strong', {}, '类型: '), typeMap[form.type] || form.type,
      ]),
      showPrice.value ? h('p', {}, [
        h('strong', {}, '价格: '), form.price,
      ]) : null,
      showStopPrice.value ? h('p', {}, [
        h('strong', {}, '触发价: '), form.stop_price,
      ]) : null,
      h('p', {}, [
        h('strong', {}, '数量: '), form.quantity,
      ]),
      market.value === 'futures' ? h('p', {}, [
        h('strong', {}, '杠杆: '), `${form.leverage}x`,
      ]) : null,
      form.reduce_only ? h('p', {}, [
        h('strong', { style: 'color: #f0a020' }, '⚠ 只减仓模式'),
      ]) : null,
      h(NAlert, { type: 'warning', title: '风险提示', style: 'margin-top: 12px' }, {
        default: () => '交易加密货币具有极高风险，请确认订单参数无误后再提交。',
      }),
    ]),
    positiveText: '确认下单',
    negativeText: '取消',
    onPositiveClick: () => submitOrder(),
  })
}

async function submitOrder() {
  submitting.value = true
  try {
    const form = orderForm.value
    const req = new BindingPlaceOrderRequest({
      api_key_id: selectedApiKeyId.value!,
      market: market.value,
      symbol: form.symbol,
      side: form.side as any,
      type: form.type as any,
      position_side: (market.value === 'futures' ? form.position_side : 'both') as any,
      price: form.price,
      quantity: form.quantity,
      stop_price: form.stop_price,
      leverage: market.value === 'futures' ? form.leverage : 0,
      reduce_only: form.reduce_only,
      time_in_force: form.type === 'limit' || form.type === 'stop_limit' ? form.time_in_force : '',
    })
    const resp = await ExchangeService.PlaceOrder(authStore.userId!, req)
    if (resp) {
      message.success(`下单成功 — 订单号: ${resp.order_id}`)
      log.success('trade', `下单成功: ${form.symbol} ${form.side === 'buy' ? '买入' : '卖出'} ${form.quantity}`, `订单号: ${resp.order_id}`)
    } else {
      message.error('下单响应为空，请检查交易所返回')
      log.error('trade', `下单响应为空: ${form.symbol}`, '交易所返回 null')
    }
  } catch (e: any) {
    const errMsg = e?.message || String(e)
    message.error(`下单失败: ${errMsg}`)
    log.error('trade', `下单失败: ${orderForm.value.symbol}`, errMsg)
  } finally {
    submitting.value = false
  }
}

async function cancelOrder(order: OpenOrder) {
  dialog.warning({
    title: '确认撤单',
    content: `确定要撤销 ${order.symbol} 的挂单吗？(订单号: ${order.order_id})`,
    positiveText: '确认撤单',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        if (order.is_algo) {
          await ExchangeService.CancelConditionalOrder(
            authStore.userId!,
            order.api_key_id,
            order.symbol,
            order.order_id,
          )
        } else {
          const orderMarket = order.market === 'spot' || order.market === 'futures' ? order.market : market.value
          await ExchangeService.CancelOrder(
            authStore.userId!,
            order.api_key_id,
            order.symbol,
            order.order_id,
            orderMarket,
          )
        }
        message.success('撤单成功')
        log.success('order', `撤单成功: ${order.symbol}`, `订单号: ${order.order_id}`)
      } catch (e: any) {
        message.error(`撤单失败: ${e?.message || e}`)
        log.error('order', `撤单失败: ${order.symbol}`, e?.message || String(e))
      }
    },
  })
}

function usePriceAsCurrent() {
  if (currentPrice.value) {
    orderForm.value.price = currentPrice.value
  }
}

watch(market, () => {
  if (market.value === 'spot' && (orderForm.value.type === 'stop_limit' || orderForm.value.type === 'stop_market')) {
    orderForm.value.type = 'limit'
  }
})

watch(hideSubAccounts, (hide) => {
  if (!hide) return
  if (selectedKey.value && isSubAccountKey(selectedKey.value)) {
    selectedApiKeyId.value = null
  }
})

onMounted(async () => {
  if (authStore.userId) {
    await apiStore.loadAPIKeys(authStore.userId)
    await apiStore.loadExchanges()
  }
})

let firstActivation = true

onActivated(async () => {
  if (firstActivation) {
    firstActivation = false
    return
  }
  currentPrice.value = ''
  if (!authStore.userId) return
  await apiStore.loadAPIKeys(authStore.userId)
  if (selectedApiKeyId.value && !apiStore.usableKeys.some((k) => k.id === selectedApiKeyId.value)) {
    selectedApiKeyId.value = null
  }
})
</script>

<template>
  <div class="trading">
    <NGrid :cols="24" :x-gap="16" :y-gap="16">
      <NGi :span="7">
        <NCard>
          <template #header>
            <div class="order-card-header">
              <span>下单</span>
              <NCheckbox v-model:checked="hideSubAccounts" size="small">隐藏子账户</NCheckbox>
            </div>
          </template>
          <NForm label-placement="left" label-width="80">
            <NFormItem label="选择 API">
              <NSelect
                v-model:value="selectedApiKeyId"
                :options="apiKeyOptions"
                placeholder="选择交易所 API"
                filterable
              />
            </NFormItem>

            <NFormItem label="市场">
              <NRadioGroup v-model:value="market" size="medium">
                <NRadioButton value="futures">合约</NRadioButton>
                <NRadioButton value="spot">现货</NRadioButton>
              </NRadioGroup>
            </NFormItem>

            <NFormItem label="交易对">
              <NSpace :wrap="false" style="width: 100%">
                <NInput v-model:value="orderForm.symbol" placeholder="BTCUSDT" style="flex: 1" />
                <NButton :loading="fetchingPrice" @click="fetchPrice" size="small">
                  查价
                </NButton>
              </NSpace>
            </NFormItem>

            <NFormItem v-if="currentPrice" label="当前价格">
              <NSpace align="center">
                <NText strong>{{ currentPrice }}</NText>
                <NButton size="tiny" text @click="usePriceAsCurrent">
                  用作委托价
                </NButton>
              </NSpace>
            </NFormItem>

            <NFormItem label="方向">
              <NRadioGroup v-model:value="orderForm.side" size="medium">
                <NRadioButton value="buy" class="buy-btn">买入/做多</NRadioButton>
                <NRadioButton value="sell" class="sell-btn">卖出/做空</NRadioButton>
              </NRadioGroup>
            </NFormItem>

            <NFormItem label="订单类型">
              <NSelect v-model:value="orderForm.type" :options="orderTypeOptions" />
            </NFormItem>

            <NFormItem v-if="showPrice" label="价格">
              <NInput v-model:value="orderForm.price" placeholder="输入委托价格" />
            </NFormItem>

            <NFormItem v-if="showStopPrice" label="触发价">
              <NInput v-model:value="orderForm.stop_price" placeholder="输入止损触发价格" />
            </NFormItem>

            <NFormItem label="数量">
              <NInput v-model:value="orderForm.quantity" placeholder="输入数量" />
            </NFormItem>

            <NFormItem v-if="orderForm.type === 'limit' || orderForm.type === 'stop_limit'" label="有效期">
              <NSelect v-model:value="orderForm.time_in_force" :options="tifOptions" />
            </NFormItem>

            <template v-if="market === 'futures'">
              <NFormItem label="杠杆">
                <NInputNumber
                  v-model:value="orderForm.leverage"
                  :min="1"
                  :max="125"
                  style="width: 100%"
                />
              </NFormItem>

              <NFormItem label="持仓方向">
                <NRadioGroup v-model:value="orderForm.position_side" size="small">
                  <NRadioButton value="long">多仓</NRadioButton>
                  <NRadioButton value="short">空仓</NRadioButton>
                  <NRadioButton value="both">双向</NRadioButton>
                </NRadioGroup>
              </NFormItem>

              <NFormItem label="只减仓">
                <NSwitch v-model:value="orderForm.reduce_only" />
              </NFormItem>
            </template>

            <NDivider />

            <NSpace justify="center" :size="16">
              <NButton
                type="success"
                size="large"
                strong
                :loading="submitting && orderForm.side === 'buy'"
                :disabled="submitting"
                style="width: 150px"
                @click="orderForm.side = 'buy'; confirmOrder()"
              >
                买入 / 做多
              </NButton>
              <NButton
                type="error"
                size="large"
                strong
                :loading="submitting && orderForm.side === 'sell'"
                :disabled="submitting"
                style="width: 150px"
                @click="orderForm.side = 'sell'; confirmOrder()"
              >
                卖出 / 做空
              </NButton>
            </NSpace>
          </NForm>
        </NCard>
      </NGi>

      <NGi :span="17">
        <NCard title="当前挂单">
          <template #header-extra>
            <NTag :bordered="false" size="small" type="info">
              {{ filteredOpenOrders.length }} 条
            </NTag>
          </template>
          <NDataTable
            v-if="filteredOpenOrders.length > 0"
            :columns="openOrderColumns"
            :data="filteredOpenOrders"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="1100"
            :max-height="600"
          />
          <NEmpty v-else description="暂无挂单" style="padding: 60px 0" />
        </NCard>
      </NGi>
    </NGrid>
  </div>
</template>

<style scoped>
.trading {
  max-width: 1400px;
}

.order-card-header {
  display: flex;
  align-items: center;
  gap: 12px;
}

:deep(.buy-btn.n-radio-button--checked) {
  --n-button-text-color-active: #fff;
  background-color: #18a058;
  border-color: #18a058;
}

:deep(.sell-btn.n-radio-button--checked) {
  --n-button-text-color-active: #fff;
  background-color: #d03050;
  border-color: #d03050;
}
</style>
