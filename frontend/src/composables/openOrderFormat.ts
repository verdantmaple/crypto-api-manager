
import type { OpenOrder, OrderCategory, Position } from '@/types'
import { ORDER_CATEGORY_LABELS } from '@/types'

export function orderCategory(order: OpenOrder): OrderCategory {
  return (order.category || 'normal') as OrderCategory
}

export function orderCategoryLabel(order: OpenOrder): string {
  return ORDER_CATEGORY_LABELS[orderCategory(order)] || '普通'
}

export function orderCategoryTagType(order: OpenOrder): 'success' | 'error' | 'warning' | 'info' | 'default' {
  switch (orderCategory(order)) {
    case 'take_profit':
      return 'success'
    case 'stop_loss':
      return 'error'
    case 'tp_sl':
      return 'warning'
    case 'trailing_stop':
      return 'info'
    default:
      return 'default'
  }
}

export function isProtectiveOrder(order: OpenOrder): boolean {
  const cat = orderCategory(order)
  return cat === 'take_profit' || cat === 'stop_loss' || cat === 'tp_sl' || cat === 'trailing_stop'
}

export function isConditionalCategory(order: OpenOrder): boolean {
  return orderCategory(order) !== 'normal'
}

export function orderClosesPosition(order: OpenOrder, position: Position): boolean {
  const orderSide = (order.position_side || '').toLowerCase()
  if (orderSide === 'long' || orderSide === 'short') {
    return orderSide === position.side
  }
  if (position.side === 'long') return order.side === 'sell'
  if (position.side === 'short') return order.side === 'buy'
  return true
}

export interface PositionProtection {
  tp: string[]
  sl: string[]
  trailing: string[]
}

export function buildProtectionIndex(
  orders: OpenOrder[],
  accountKeyOf: (keyId: number) => string,
): (position: Position) => PositionProtection {
  const bucket = new Map<string, OpenOrder[]>()
  for (const order of orders) {
    if (!isProtectiveOrder(order)) continue
    const key = `${accountKeyOf(order.api_key_id)}|${order.symbol}`
    const list = bucket.get(key) || []
    list.push(order)
    bucket.set(key, list)
  }

  return (position: Position): PositionProtection => {
    const result: PositionProtection = { tp: [], sl: [], trailing: [] }
    const list = bucket.get(`${accountKeyOf(position.api_key_id)}|${position.symbol}`) || []
    for (const order of list) {
      if (!orderClosesPosition(order, position)) continue
      if (order.tp_trigger_price) result.tp.push(order.tp_trigger_price)
      if (order.sl_trigger_price) result.sl.push(order.sl_trigger_price)
      if (orderCategory(order) === 'trailing_stop') result.trailing.push(trailingText(order))
    }
    return result
  }
}

export function trailingText(order: OpenOrder): string {
  if (order.callback_rate) return `回调 ${order.callback_rate}%`
  if (order.callback_spread) return `回调 ${order.callback_spread}`
  return '追踪止损'
}

export function triggerByLabel(order: OpenOrder): string {
  switch ((order.trigger_by || '').toLowerCase()) {
    case 'mark':
      return '标记价'
    case 'last':
      return '最新价'
    case 'index':
      return '指数价'
    default:
      return ''
  }
}

export function triggerText(order: OpenOrder): string {
  const cat = orderCategory(order)
  if (cat === 'normal') return '--'
  if (cat === 'tp_sl') {
    const parts: string[] = []
    if (order.tp_trigger_price) parts.push(`止盈 ${order.tp_trigger_price}`)
    if (order.sl_trigger_price) parts.push(`止损 ${order.sl_trigger_price}`)
    return parts.join(' / ') || '--'
  }
  if (cat === 'trailing_stop') {
    const parts = [trailingText(order)]
    if (order.activate_price) parts.push(`激活 ${order.activate_price}`)
    if (order.trigger_price) parts.push(`当前触发 ${order.trigger_price}`)
    return parts.join(' · ')
  }
  return order.trigger_price || order.stop_price || '--'
}

export function priceText(order: OpenOrder): string {
  const price = order.price || ''
  const isZero = price === '' || Number(price) === 0
  if (order.is_algo && isZero) return '市价'
  if (order.type === 'market') return '市价'
  return isZero ? '--' : price
}

export function directionText(order: OpenOrder): string {
  const buy = order.side === 'buy'
  const sideText = buy ? '买' : '卖'
  const ps = (order.position_side || '').toLowerCase()
  if (ps === 'long') return `${sideText} · ${buy ? '开多' : '平多'}`
  if (ps === 'short') return `${sideText} · ${buy ? '平空' : '开空'}`
  if (order.reduce_only || order.close_position) return `${sideText} · 平${buy ? '空' : '多'}`
  return buy ? '买入' : '卖出'
}

export function formatBeijingTime(ms: number): string {
  if (!ms || !Number.isFinite(ms)) return '--'
  const parts = new Intl.DateTimeFormat('zh-CN', {
    timeZone: 'Asia/Shanghai',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).formatToParts(new Date(ms))
  const get = (type: string) => parts.find((p) => p.type === type)?.value || ''
  return `${get('month')}-${get('day')} ${get('hour')}:${get('minute')}`
}

export function orderMarket(order: OpenOrder): 'spot' | 'futures' {
  if (order.market === 'spot' || order.market === 'futures') return order.market
  const ps = (order.position_side || '').toLowerCase()
  if (ps === '' && !(order.leverage > 0) && !order.reduce_only) return 'spot'
  return 'futures'
}

export function orderRowKey(order: OpenOrder): string {
  return `${order.api_key_id}-${order.is_algo ? 'algo' : 'normal'}-${order.order_id}`
}
