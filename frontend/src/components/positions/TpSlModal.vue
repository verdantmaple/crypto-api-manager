<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NCheckbox,
  NInput,
  NModal,
  NRadioButton,
  NRadioGroup,
  NSpace,
  NTabPane,
  NTabs,
  NTag,
  NText,
  useMessage,
} from 'naive-ui'
import { ExchangeService } from '@services/index'
import { ConditionalOrderKind, ConditionalOrderRequest, PositionSide as BindingPositionSide } from '@models'
import { useAuthStore } from '@/stores/auth'
import { useLogStore } from '@/stores/log'
import { usePermission } from '@/composables/usePermission'
import { PERMISSIONS } from '@/types'
import type { OpenOrder, Position } from '@/types'
import { isProtectiveOrder, orderClosesPosition, orderCategoryLabel, triggerText } from '@/composables/openOrderFormat'

export type TpSlTab = 'position' | 'partial' | 'trailing'

const props = defineProps<{
  show: boolean
  position: Position | null
  orders: OpenOrder[]
  accountKeyOf: (keyId: number) => string
  accountName: string
  initialTab: TpSlTab
}>()

const emit = defineEmits<{
  (e: 'update:show', value: boolean): void
  (e: 'changed', keyId: number): void
}>()

const message = useMessage()
const authStore = useAuthStore()
const log = useLogStore()
const { can } = usePermission()
const canTrade = computed(() => can(PERMISSIONS.TRADE_EXECUTE))
const canCancel = computed(() => can(PERMISSIONS.ORDER_CANCEL))

function num(value: string | number | undefined | null): number {
  const v = typeof value === 'number' ? value : parseFloat(String(value ?? ''))
  return Number.isFinite(v) ? v : 0
}

const pos = computed(() => props.position)
const isLong = computed(() => pos.value?.side === 'long')
const entry = computed(() => num(pos.value?.entry_price))
const mark = computed(() => num(pos.value?.mark_price))
const liq = computed(() => num(pos.value?.liq_price))
const qtyAbs = computed(() => Math.abs(num(pos.value?.size)))
const leverage = computed(() => Math.max(1, num(pos.value?.leverage)))
const isBinance = computed(() => pos.value?.exchange === 'binance')

const existing = computed<OpenOrder[]>(() => {
  const p = pos.value
  if (!p) return []
  const key = props.accountKeyOf(p.api_key_id)
  return props.orders.filter((o) =>
    o.is_algo && isProtectiveOrder(o) && o.symbol === p.symbol &&
    props.accountKeyOf(o.api_key_id) === key && orderClosesPosition(o, p))
})
const closeAllTp = computed(() => existing.value.find((o) => o.close_position && o.category === 'take_profit') || null)
const closeAllSl = computed(() => existing.value.find((o) => o.close_position && o.category === 'stop_loss') || null)

const tab = ref<TpSlTab>('position')
const triggerBy = ref<'mark' | 'last'>('mark')
const priceProtect = ref(false)
type InputMode = 'price' | 'pct' | 'roe' | 'pnl'
const inputMode = ref<InputMode>('price')

const posTp = ref('')
const posSl = ref('')
const partQty = ref('')
const partTp = ref('')
const partTpType = ref<'market' | 'limit'>('market')
const partTpLimit = ref('')
const partSl = ref('')
const partSlType = ref<'market' | 'limit'>('market')
const partSlLimit = ref('')
const trailRate = ref('')
const trailActivate = ref('')
const trailQty = ref('')

const submitting = ref(false)
const results = ref<{ label: string; status: string; message: string }[]>([])
const justSubmitted = ref(false)
watch(
  [tab, triggerBy, priceProtect, inputMode, posTp, posSl, partQty, partTp, partTpType, partTpLimit, partSl, partSlType, partSlLimit, trailRate, trailActivate, trailQty],
  () => {
    justSubmitted.value = false
  },
)

watch(
  () => props.show,
  (show) => {
    if (!show) return
    tab.value = props.initialTab
    triggerBy.value = 'mark'
    priceProtect.value = false
    if (inputMode.value !== 'price') {
      skipModeConvert = true
      inputMode.value = 'price'
    }
    posTp.value = closeAllTp.value?.trigger_price || ''
    posSl.value = closeAllSl.value?.trigger_price || ''
    partQty.value = trimNum(qtyAbs.value)
    partTp.value = partTpLimit.value = partSl.value = partSlLimit.value = ''
    partTpType.value = partSlType.value = 'market'
    trailRate.value = ''
    trailActivate.value = ''
    trailQty.value = trimNum(qtyAbs.value)
    results.value = []
    justSubmitted.value = false
  },
)

function trimNum(v: number): string {
  if (!Number.isFinite(v)) return ''
  return String(parseFloat(v.toFixed(8)))
}

function dirSign(kind: 'tp' | 'sl'): number {
  const base = isLong.value ? 1 : -1
  return kind === 'tp' ? base : -base
}

function toPrice(raw: string, kind: 'tp' | 'sl', qty: number, mode: InputMode = inputMode.value): number {
  const v = num(raw)
  if (v <= 0) return 0
  const s = dirSign(kind)
  switch (mode) {
    case 'pct':
      return entry.value * (1 + (s * v) / 100)
    case 'roe':
      return entry.value * (1 + (s * v) / leverage.value / 100)
    case 'pnl':
      return qty > 0 ? entry.value + (s * v) / qty : 0
    default:
      return v
  }
}

function fromPrice(price: number, kind: 'tp' | 'sl', qty: number, mode: InputMode): string {
  if (price <= 0 || entry.value <= 0) return ''
  const s = dirSign(kind)
  switch (mode) {
    case 'pct':
      return (s * (price / entry.value - 1) * 100).toFixed(2)
    case 'roe':
      return (s * (price / entry.value - 1) * leverage.value * 100).toFixed(2)
    case 'pnl':
      return (s * (price - entry.value) * qty).toFixed(2)
    default:
      return trimNum(price)
  }
}

let skipModeConvert = false
watch(inputMode, (mode, oldMode) => {
  if (skipModeConvert) {
    skipModeConvert = false
    return
  }
  const convert = (raw: string, kind: 'tp' | 'sl', qty: number) => {
    if (!raw.trim()) return ''
    const price = toPrice(raw, kind, qty, oldMode)
    return fromPrice(price, kind, qty, mode)
  }
  posTp.value = convert(posTp.value, 'tp', qtyAbs.value)
  posSl.value = convert(posSl.value, 'sl', qtyAbs.value)
  partTp.value = convert(partTp.value, 'tp', num(partQty.value))
  partSl.value = convert(partSl.value, 'sl', num(partQty.value))
})

interface PriceCheck {
  price: number
  error: string
  warning: string
  hint: string
}

function checkPrice(raw: string, kind: 'tp' | 'sl', qty: number): PriceCheck {
  const out: PriceCheck = { price: 0, error: '', warning: '', hint: '' }
  if (!raw.trim()) return out
  const price = toPrice(raw, kind, qty)
  if (price <= 0) {
    out.error = '请输入大于 0 的数字'
    return out
  }
  out.price = price
  const ref = mark.value
  const above = price > ref
  const wantAbove = dirSign(kind) > 0
  if (ref > 0 && above !== wantAbove) {
    out.error = `${kind === 'tp' ? '止盈' : '止损'}价必须${wantAbove ? '高于' : '低于'}当前标记价 ${trimNum(ref)}`
  }
  if (kind === 'sl' && liq.value > 0 && (isLong.value ? price <= liq.value : price >= liq.value)) {
    out.warning = `止损价已越过强平价 ${trimNum(liq.value)},可能先被强平`
  }
  const pnl = (price - entry.value) * qty * (isLong.value ? 1 : -1)
  const margin = (entry.value * qty) / leverage.value
  const roe = margin > 0 ? (pnl / margin) * 100 : 0
  const priceText = inputMode.value === 'price' ? '' : `触发价 ${trimNum(price)} · `
  out.hint = `${priceText}预计盈亏 ${pnl >= 0 ? '+' : ''}${pnl.toFixed(2)} U(收益率 ${roe >= 0 ? '+' : ''}${roe.toFixed(1)}%)`
  if (kind === 'sl' && liq.value > 0) {
    const dist = Math.abs(price - liq.value) / price * 100
    out.hint += ` · 距强平价 ${dist.toFixed(1)}%`
  }
  return out
}

const posTpCheck = computed(() => checkPrice(posTp.value, 'tp', qtyAbs.value))
const posSlCheck = computed(() => checkPrice(posSl.value, 'sl', qtyAbs.value))
const partTpCheck = computed(() => checkPrice(partTp.value, 'tp', num(partQty.value)))
const partSlCheck = computed(() => checkPrice(partSl.value, 'sl', num(partQty.value)))

function changed(check: PriceCheck, existingOrder: OpenOrder | null): boolean {
  if (check.price <= 0) return false
  if (!existingOrder) return true
  return Math.abs(check.price - num(existingOrder.trigger_price)) > 1e-12
}

function qtyError(raw: string): string {
  const q = num(raw)
  if (q <= 0) return '请输入数量'
  if (q > qtyAbs.value + 1e-12) return `不能超过仓位数量 ${trimNum(qtyAbs.value)}`
  return ''
}

const trailCheck = computed(() => {
  const rate = num(trailRate.value)
  const out = { error: '', warning: '' }
  if (!trailRate.value.trim()) return out
  if (rate < 0.1 || rate > 10) out.error = '回调比例要在 0.1% ~ 10% 之间'
  const act = num(trailActivate.value)
  if (trailActivate.value.trim() && act > 0 && mark.value > 0) {
    if (isLong.value ? act <= mark.value : act >= mark.value) {
      out.warning = `激活价通常应${isLong.value ? '高于' : '低于'}当前标记价 ${trimNum(mark.value)}`
    }
  }
  return out
})

interface Pending {
  label: string
  req: ConditionalOrderRequest
}

const positionSide = computed(() => (isLong.value ? BindingPositionSide.PositionSideLong : BindingPositionSide.PositionSideShort))

function baseReq(kind: ConditionalOrderKind): ConditionalOrderRequest {
  return new ConditionalOrderRequest({
    api_key_id: pos.value!.api_key_id,
    symbol: pos.value!.symbol,
    position_side: positionSide.value,
    kind,
    trigger_by: triggerBy.value,
    price_protect: priceProtect.value,
  })
}

const pending = computed<{ list: Pending[]; error: string }>(() => {
  const list: Pending[] = []
  if (!pos.value) return { list, error: '' }
  if (tab.value === 'position') {
    const checks: [PriceCheck, OpenOrder | null, ConditionalOrderKind, string][] = [
      [posTpCheck.value, closeAllTp.value, ConditionalOrderKind.ConditionalKindPositionTP, '仓位止盈'],
      [posSlCheck.value, closeAllSl.value, ConditionalOrderKind.ConditionalKindPositionSL, '仓位止损'],
    ]
    for (const [check, old, kind, label] of checks) {
      if (check.error) return { list: [], error: `${label}: ${check.error}` }
      if (!changed(check, old)) continue
      const req = baseReq(kind)
      req.trigger_price = trimNum(check.price)
      if (old) {
        req.replace_order_id = old.order_id
        req.replace_trigger_price = old.trigger_price || ''
        req.replace_trigger_by = old.trigger_by || 'mark'
      }
      list.push({ label: `${old ? '修改' : '新增'}${label} ${req.trigger_price}`, req })
    }
    return { list, error: '' }
  }
  if (tab.value === 'partial') {
    const qErr = qtyError(partQty.value)
    const sides: [PriceCheck, 'market' | 'limit', string, 'tp' | 'sl'][] = [
      [partTpCheck.value, partTpType.value, partTpLimit.value, 'tp'],
      [partSlCheck.value, partSlType.value, partSlLimit.value, 'sl'],
    ]
    for (const [check, type, limit, kind] of sides) {
      if (check.price <= 0 && !check.error) continue
      const label = kind === 'tp' ? '止盈' : '止损'
      if (check.error) return { list: [], error: `${label}: ${check.error}` }
      if (qErr) return { list: [], error: qErr }
      let k: ConditionalOrderKind
      if (kind === 'tp') {
        k = type === 'limit' ? ConditionalOrderKind.ConditionalKindTPLimit : ConditionalOrderKind.ConditionalKindTPMarket
      } else {
        k = type === 'limit' ? ConditionalOrderKind.ConditionalKindSLLimit : ConditionalOrderKind.ConditionalKindSLMarket
      }
      if (type === 'limit' && num(limit) <= 0) return { list: [], error: `${label}: 限价委托请填委托价` }
      const req = baseReq(k)
      req.trigger_price = trimNum(check.price)
      req.quantity = partQty.value.trim()
      if (type === 'limit') req.order_price = limit.trim()
      list.push({ label: `${label}(${type === 'limit' ? '限价' : '市价'}) ${req.trigger_price} × ${req.quantity}`, req })
    }
    return { list, error: '' }
  }
  if (!trailRate.value.trim()) return { list, error: '' }
  if (trailCheck.value.error) return { list: [], error: trailCheck.value.error }
  const qErr = qtyError(trailQty.value)
  if (qErr) return { list: [], error: qErr }
  const req = baseReq(ConditionalOrderKind.ConditionalKindTrailing)
  req.callback_rate = trailRate.value.trim()
  req.activate_price = trailActivate.value.trim()
  req.quantity = trailQty.value.trim()
  list.push({ label: `跟踪委托 回调 ${req.callback_rate}% × ${req.quantity}`, req })
  return { list, error: '' }
})

const isModify = computed(() => pending.value.list.some((p) => p.req.replace_order_id))

const submitDisabledReason = computed(() => {
  if (justSubmitted.value) return '已提交;修改内容后可再次提交'
  if (!isBinance.value) return '止盈止损委托暂只支持币安'
  if (!canTrade.value) return '没有"执行交易"权限'
  if (pending.value.error) return pending.value.error
  if (!pending.value.list.length) return tab.value === 'position' ? '请填写止盈或止损触发价(或与原单相同)' : '请填写委托内容'
  return ''
})

function readableError(e: any): string {
  const text = String(e?.message || e).trim()
  if (text.startsWith('{')) {
    try {
      const parsed = JSON.parse(text)
      if (parsed && typeof parsed.message === 'string' && parsed.message) return parsed.message
    } catch {
    }
  }
  return text
}

async function submit() {
  if (submitDisabledReason.value || submitting.value || !pos.value) return
  const p = pos.value
  const items = pending.value.list
  submitting.value = true
  results.value = []
  try {
    const res = await ExchangeService.PlaceConditionalOrders(authStore.userId!, items.map((i) => i.req))
    results.value = items.map((item, idx) => {
      const r = res?.[idx]
      return { label: item.label, status: r?.status || 'failed', message: r?.message || '没有返回结果' }
    })
    for (const r of results.value) {
      const detail = `账户: ${props.accountName}, 交易对: ${p.symbol} ${isLong.value ? '多' : '空'}, 结果: ${r.message}`
      if (r.status === 'failed') log.error('trade', `止盈止损提交失败: ${r.label}`, detail)
      else if (r.status === 'warning') log.warning('trade', `止盈止损需注意: ${r.label}`, detail)
      else log.success('trade', `止盈止损已提交: ${r.label}`, detail)
    }
    const ok = results.value.filter((r) => r.status === 'success').length
    if (ok === results.value.length) message.success(`已提交 ${ok} 张`)
    else message.warning(`成功 ${ok} 张,其余见弹窗里的结果`)
  } catch (e: any) {
    const err = readableError(e)
    results.value = items.map((i) => ({ label: i.label, status: 'failed', message: err }))
    message.error(`提交失败: ${err}`)
  } finally {
    submitting.value = false
    justSubmitted.value = true
    emit('changed', p.api_key_id)
  }
}

const cancellingId = ref('')
async function cancelExisting(order: OpenOrder) {
  if (!canCancel.value || cancellingId.value) return
  cancellingId.value = order.order_id
  try {
    await ExchangeService.CancelConditionalOrder(authStore.userId!, order.api_key_id, order.symbol, order.order_id)
    message.success(`已撤销 ${orderCategoryLabel(order)} ${triggerText(order)}`)
    log.success('order', `撤单成功: ${order.symbol} ${orderCategoryLabel(order)}`, `账户: ${props.accountName}, 订单号: ${order.order_id}`)
    if (order.order_id === closeAllTp.value?.order_id) posTp.value = ''
    if (order.order_id === closeAllSl.value?.order_id) posSl.value = ''
  } catch (e: any) {
    const err = readableError(e)
    message.error(`撤单失败: ${err}`)
    log.error('order', `撤单失败: ${order.symbol} ${orderCategoryLabel(order)}`, err)
  } finally {
    cancellingId.value = ''
    emit('changed', order.api_key_id)
  }
}

function setPartQty(pct: number) {
  partQty.value = trimNum(qtyAbs.value * pct)
}
function setTrailQty(pct: number) {
  trailQty.value = trimNum(qtyAbs.value * pct)
}

const modeOptions: { value: InputMode; label: string }[] = [
  { value: 'price', label: '价格' },
  { value: 'pct', label: '涨跌%' },
  { value: 'roe', label: '收益率%' },
  { value: 'pnl', label: '盈亏U' },
]
const inputSuffix = computed(() => ({ price: '', pct: '%', roe: '%', pnl: 'U' }[inputMode.value]))
const resultTag: Record<string, 'success' | 'warning' | 'error'> = { success: 'success', warning: 'warning', failed: 'error' }
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: min(640px, 96vw)"
    :content-style="{ maxHeight: '74vh', overflowY: 'auto' }"
    :mask-closable="!submitting"
    :closable="!submitting"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <template #header>
      <span v-if="pos">
        止盈止损 · {{ pos.symbol }}
        <NTag size="small" :bordered="false" :type="isLong ? 'success' : 'error'">{{ isLong ? '多' : '空' }} {{ pos.leverage }}x</NTag>
        <NText depth="3" style="font-size: 13px; margin-left: 6px">{{ accountName }}</NText>
      </span>
    </template>

    <div v-if="pos" class="tpsl">
      <div class="pos-info">
        <span>数量 <b>{{ trimNum(qtyAbs) }}</b></span>
        <span>开仓价 <b>{{ pos.entry_price }}</b></span>
        <span>标记价 <b>{{ pos.mark_price }}</b></span>
        <span>强平价 <b>{{ pos.liq_price || '--' }}</b></span>
      </div>

      <NAlert v-if="!isBinance" type="warning" :show-icon="false" style="margin-bottom: 10px">止盈止损委托暂只支持币安,其它交易所请在交易所网页操作。</NAlert>

      <div v-if="existing.length" class="existing">
        <div class="sub-title">现有</div>
        <div v-for="o in existing" :key="o.order_id" class="existing-row">
          <NTag size="tiny" :bordered="false" :type="o.category === 'stop_loss' ? 'error' : o.category === 'take_profit' ? 'success' : 'info'">
            {{ o.close_position ? '仓位' : '' }}{{ orderCategoryLabel(o) }}
          </NTag>
          <span>{{ triggerText(o) }}</span>
          <NText depth="3">{{ o.close_position ? '全部平仓' : `数量 ${o.quantity}` }}</NText>
          <NButton size="tiny" quaternary type="error" :disabled="!canCancel" :loading="cancellingId === o.order_id" @click="cancelExisting(o)">撤销</NButton>
        </div>
      </div>

      <NTabs v-model:value="tab" type="line" size="small" animated>
        <NTabPane name="position" tab="仓位止盈止损">
          <div class="mode-line">
            <NText depth="3">按</NText>
            <NRadioGroup v-model:value="inputMode" size="small">
              <NRadioButton v-for="m in modeOptions" :key="m.value" :value="m.value">{{ m.label }}</NRadioButton>
            </NRadioGroup>
            <NText depth="3">填写;触发时平掉整个仓位</NText>
          </div>
          <div class="field">
            <label>止盈{{ closeAllTp ? '(修改)' : '' }}</label>
            <div class="field-body">
              <NInput v-model:value="posTp" size="small" clearable :placeholder="isLong ? '高于标记价' : '低于标记价'">
                <template v-if="inputSuffix" #suffix>{{ inputSuffix }}</template>
              </NInput>
              <div v-if="posTpCheck.error" class="err">{{ posTpCheck.error }}</div>
              <div v-else-if="posTpCheck.hint" class="hint">{{ posTpCheck.hint }}</div>
            </div>
          </div>
          <div class="field">
            <label>止损{{ closeAllSl ? '(修改)' : '' }}</label>
            <div class="field-body">
              <NInput v-model:value="posSl" size="small" clearable :placeholder="isLong ? '低于标记价' : '高于标记价'">
                <template v-if="inputSuffix" #suffix>{{ inputSuffix }}</template>
              </NInput>
              <div v-if="posSlCheck.error" class="err">{{ posSlCheck.error }}</div>
              <template v-else>
                <div v-if="posSlCheck.warning" class="warn">{{ posSlCheck.warning }}</div>
                <div v-if="posSlCheck.hint" class="hint">{{ posSlCheck.hint }}</div>
              </template>
            </div>
          </div>
          <NAlert v-if="isModify" type="info" :show-icon="false" class="small-alert">
            修改时先提交新单再撤原单;若币安只允许同方向一张,会先撤原单再下新单(中间不到 1 秒没有保护),新单失败时自动按原触发价恢复。
          </NAlert>
        </NTabPane>

        <NTabPane name="partial" tab="止盈止损">
          <div class="field">
            <label>数量</label>
            <div class="field-body">
              <NSpace :size="6" align="center">
                <NInput v-model:value="partQty" size="small" style="width: 160px" />
                <NButton v-for="p in [0.25, 0.5, 0.75, 1]" :key="p" size="tiny" @click="setPartQty(p)">{{ p * 100 }}%</NButton>
              </NSpace>
              <div v-if="qtyError(partQty)" class="err">{{ qtyError(partQty) }}</div>
            </div>
          </div>
          <div class="mode-line">
            <NText depth="3">触发价按</NText>
            <NRadioGroup v-model:value="inputMode" size="small">
              <NRadioButton v-for="m in modeOptions" :key="m.value" :value="m.value">{{ m.label }}</NRadioButton>
            </NRadioGroup>
            <NText depth="3">填写;可只填一边</NText>
          </div>
          <div class="field">
            <label>止盈</label>
            <div class="field-body">
              <NSpace :size="6" align="center" :wrap="false">
                <NInput v-model:value="partTp" size="small" clearable placeholder="触发价" style="width: 150px">
                  <template v-if="inputSuffix" #suffix>{{ inputSuffix }}</template>
                </NInput>
                <NRadioGroup v-model:value="partTpType" size="small">
                  <NRadioButton value="market">市价</NRadioButton>
                  <NRadioButton value="limit">限价</NRadioButton>
                </NRadioGroup>
                <NInput v-if="partTpType === 'limit'" v-model:value="partTpLimit" size="small" placeholder="委托价" style="width: 120px" />
              </NSpace>
              <div v-if="partTpCheck.error" class="err">{{ partTpCheck.error }}</div>
              <div v-else-if="partTpCheck.hint" class="hint">{{ partTpCheck.hint }}</div>
            </div>
          </div>
          <div class="field">
            <label>止损</label>
            <div class="field-body">
              <NSpace :size="6" align="center" :wrap="false">
                <NInput v-model:value="partSl" size="small" clearable placeholder="触发价" style="width: 150px">
                  <template v-if="inputSuffix" #suffix>{{ inputSuffix }}</template>
                </NInput>
                <NRadioGroup v-model:value="partSlType" size="small">
                  <NRadioButton value="market">市价</NRadioButton>
                  <NRadioButton value="limit">限价</NRadioButton>
                </NRadioGroup>
                <NInput v-if="partSlType === 'limit'" v-model:value="partSlLimit" size="small" placeholder="委托价" style="width: 120px" />
              </NSpace>
              <div v-if="partSlCheck.error" class="err">{{ partSlCheck.error }}</div>
              <template v-else>
                <div v-if="partSlCheck.warning" class="warn">{{ partSlCheck.warning }}</div>
                <div v-if="partSlCheck.hint" class="hint">{{ partSlCheck.hint }}</div>
              </template>
            </div>
          </div>
        </NTabPane>

        <NTabPane name="trailing" tab="跟踪委托">
          <div class="field">
            <label>回调比例</label>
            <div class="field-body">
              <NSpace :size="6" align="center">
                <NInput v-model:value="trailRate" size="small" placeholder="0.1 ~ 10" style="width: 120px">
                  <template #suffix>%</template>
                </NInput>
                <NButton v-for="r in ['0.5', '1', '2', '5']" :key="r" size="tiny" @click="trailRate = r">{{ r }}%</NButton>
              </NSpace>
              <div v-if="trailCheck.error" class="err">{{ trailCheck.error }}</div>
            </div>
          </div>
          <div class="field">
            <label>激活价</label>
            <div class="field-body">
              <NInput v-model:value="trailActivate" size="small" clearable placeholder="可空:空表示从下单时的价格开始跟踪" />
              <div v-if="trailCheck.warning" class="warn">{{ trailCheck.warning }}</div>
            </div>
          </div>
          <div class="field">
            <label>数量</label>
            <div class="field-body">
              <NSpace :size="6" align="center">
                <NInput v-model:value="trailQty" size="small" style="width: 160px" />
                <NButton v-for="p in [0.25, 0.5, 0.75, 1]" :key="p" size="tiny" @click="setTrailQty(p)">{{ p * 100 }}%</NButton>
              </NSpace>
              <div v-if="qtyError(trailQty)" class="err">{{ qtyError(trailQty) }}</div>
            </div>
          </div>
          <NText depth="3" class="small">价格从{{ isLong ? '最高点' : '最低点' }}回撤 {{ trailRate || 'X' }}% 时市价平仓。</NText>
        </NTabPane>
      </NTabs>

      <div class="common">
        <NText depth="3">触发依据</NText>
        <NRadioGroup v-model:value="triggerBy" size="small">
          <NRadioButton value="mark">标记价格</NRadioButton>
          <NRadioButton value="last">最新价格</NRadioButton>
        </NRadioGroup>
        <NCheckbox v-if="tab !== 'trailing'" v-model:checked="priceProtect" size="small">价格保护(只对市价有效)</NCheckbox>
      </div>

      <div v-if="results.length" class="results">
        <div v-for="(r, i) in results" :key="i" class="result-row">
          <NTag size="tiny" :bordered="false" :type="resultTag[r.status] || 'error'">{{ r.status === 'success' ? '成功' : r.status === 'warning' ? '注意' : '失败' }}</NTag>
          <span class="result-label">{{ r.label }}</span>
          <NText depth="3">{{ r.message }}</NText>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="footer">
        <NText v-if="submitDisabledReason && !results.length" depth="3" class="small">{{ submitDisabledReason }}</NText>
        <NSpace :size="8" style="margin-left: auto">
          <NButton :disabled="submitting" @click="emit('update:show', false)">{{ results.length ? '完成' : '取消' }}</NButton>
          <NButton type="primary" :disabled="!!submitDisabledReason" :loading="submitting" @click="submit">
            {{ isModify ? '修改' : '提交' }}{{ pending.list.length > 1 ? ` ${pending.list.length} 张` : '' }}
          </NButton>
        </NSpace>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.pos-info {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 18px;
  font-size: 13px;
  padding: 8px 10px;
  border-radius: 6px;
  background: rgba(128, 128, 128, 0.08);
  margin-bottom: 10px;
}
.existing {
  margin-bottom: 8px;
  font-size: 13px;
}
.sub-title {
  color: #999;
  font-size: 12px;
  margin-bottom: 4px;
}
.existing-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 2px 0;
}
.mode-line,
.common {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin: 8px 0 10px;
  font-size: 13px;
}
.field {
  display: flex;
  gap: 10px;
  margin-bottom: 10px;
}
.field > label {
  width: 72px;
  flex-shrink: 0;
  padding-top: 4px;
  font-size: 13px;
}
.field-body {
  flex: 1;
  min-width: 0;
}
.err {
  color: #d03050;
  font-size: 12px;
  margin-top: 2px;
}
.warn {
  color: #f0a020;
  font-size: 12px;
  margin-top: 2px;
}
.hint,
.small {
  color: #999;
  font-size: 12px;
  margin-top: 2px;
}
.small-alert {
  font-size: 12px;
}
.results {
  margin-top: 10px;
  font-size: 13px;
  border-top: 1px solid rgba(128, 128, 128, 0.2);
  padding-top: 8px;
}
.result-row {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding: 2px 0;
}
.result-label {
  white-space: nowrap;
}
.footer {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
