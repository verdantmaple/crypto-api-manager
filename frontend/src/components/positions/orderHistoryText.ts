
import { formatBeijing } from '@/composables/beijingTime'
import type { HistoryOrderStat, Order } from '@/types'

export const STATUS_LABEL: Record<string, string> = {
  new: '未成交',
  partially_filled: '部分成交',
  filled: '已成交',
  canceled: '已撤销',
  rejected: '已拒绝',
  expired: '已过期',
}

export const TYPE_LABEL: Record<string, string> = {
  market: '市价',
  limit: '限价',
  stop_limit: '止损限价',
  stop_market: '止损市价',
  take_profit: '止盈限价',
  take_profit_market: '止盈市价',
  trailing_stop_market: '追踪止损',
}

export function isFilled(o: Order): boolean {
  const n = Number(o.filled_qty)
  return Number.isFinite(n) && n > 0
}

export function statusText(o: Order): string {
  const base = STATUS_LABEL[o.status] || o.status
  if (o.status === 'canceled' && isFilled(o)) return '部分成交后撤销'
  if (o.status === 'expired' && isFilled(o)) return '部分成交后过期'
  return base
}

export function directionText(o: Order): string {
  const buy = o.side === 'buy'
  if (o.position_side === 'long') return buy ? '开多' : '平多'
  if (o.position_side === 'short') return buy ? '平空' : '开空'
  if (o.reduce_only) return buy ? '平空' : '平多'
  return buy ? '买入' : '卖出'
}

export function statKeyOf(o: Order): string {
  return `${o.symbol.trim().toUpperCase()}|${o.exchange_order_id.trim()}`
}

export interface OrderExportMeta {
  accountName: string
  lookbackLabel: string
  sinceMs: number
  fillFilter: 'all' | 'filled' | 'unfilled'
  symbolKeyword: string
  scopeLabel: string
  truncated: boolean
}

const FILL_FILTER_TEXT: Record<OrderExportMeta['fillFilter'], string> = {
  all: '全部',
  filled: '已成交(含部分成交)',
  unfilled: '未成交',
}

function cell(v: string | number | null | undefined): string {
  if (v === null || v === undefined) return ''
  return String(v).replace(/[\t\r\n]+/g, ' ').trim()
}

function nonZero(p: string): string {
  const n = Number(p)
  if (!p || !Number.isFinite(n) || n === 0) return ''
  return p
}

function quoteText(o: Order): string {
  const avg = Number(o.avg_price)
  const qty = Number(o.filled_qty)
  if (!Number.isFinite(avg) || !Number.isFinite(qty) || avg === 0 || qty === 0) return ''
  return String(Number((avg * qty).toFixed(8)))
}

export function buildOrderExportText(
  orders: Order[],
  stats: Record<string, HistoryOrderStat | undefined>,
  meta: OrderExportMeta,
): string {
  const lines: string[] = []

  lines.push(`# 币安 U 本位合约 · 历史委托 · 账户:${meta.accountName} · 复制于北京时间 ${formatBeijing(Date.now())}`)
  lines.push(
    `# 范围:${meta.lookbackLabel}(${formatBeijing(meta.sinceMs)} 起) · 筛选:${FILL_FILTER_TEXT[meta.fillFilter]}`
    + ` · 交易对:${meta.symbolKeyword.trim() || '全部'} · 复制范围:${meta.scopeLabel} · 共 ${orders.length} 条`,
  )
  lines.push(
    '# 字段说明:时间为北京时间(UTC+8),按下单时间倒序;方向为开多 / 平多 / 开空 / 平空(单向持仓且不是只减仓时写买入 / 卖出);'
    + '委托价为空 = 市价单;已实现盈亏、手续费由本地成交记录按订单加总,开仓单盈亏为 0、盈亏记在平仓单上;'
    + '"成交记录完整"为"否"时这两个数偏小,为空表示本地没有这笔委托的成交记录。',
  )
  let limits = '# 数据限制:币安不返回"已撤销 / 已过期、没有成交且超过 3 天"和"超过 90 天"的委托;未触发的条件单不在其中。'
  if (meta.truncated) limits += '委托超过 5000 条,只包含最近 5000 条。'
  lines.push(limits)

  lines.push([
    '下单时间', '交易对', '方向', '类型', '委托价', '触发价', '成交均价', '已成交数量', '委托数量', '成交额',
    '状态', '只减仓', '已实现盈亏', '手续费', '手续费币种', '成交记录完整', '最后更新', '订单号',
  ].join('\t'))

  for (const o of orders) {
    const stat = isFilled(o) ? stats[statKeyOf(o)] : undefined
    const feeAmount = stat ? stat.commissions.map((c) => c.amount).join('+') : ''
    const feeAsset = stat ? stat.commissions.map((c) => c.asset).join('+') : ''
    let complete = ''
    if (stat) complete = stat.complete ? '是' : '否'
    lines.push([
      cell(formatBeijing(o.order_time)),
      cell(o.symbol),
      cell(directionText(o)),
      cell(TYPE_LABEL[o.type] || o.type),
      cell(nonZero(o.price)),
      cell(nonZero(o.stop_price)),
      cell(nonZero(o.avg_price)),
      cell(o.filled_qty || '0'),
      cell(o.quantity),
      cell(quoteText(o)),
      cell(statusText(o)),
      cell(o.reduce_only ? '是' : '否'),
      cell(stat ? stat.realized_pnl : ''),
      cell(feeAmount),
      cell(feeAsset),
      cell(complete),
      cell(formatBeijing(o.update_time)),
      cell(o.exchange_order_id),
    ].join('\t'))
  }
  return lines.join('\n') + '\n'
}
