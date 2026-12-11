
import type { SubAccountWriteResult } from '@models'

export const EDITABLE_PERMS = [
  { value: 'spot_margin', label: '现货、杠杆和股票交易' },
  { value: 'margin_loan', label: '杠杆质押借币、还款和划转' },
  { value: 'futures', label: '合约' },
  { value: 'universal_transfer', label: '万向划转' },
  { value: 'options', label: '欧式期权' },
]

export const WEB_ONLY_PERMS_NOTE =
  '「读取」币安自动开启。「预测交易权限」「交易币对白名单」币安子账户接口不提供,需要时到币安网页的 API 管理里编辑这个 Key。'

export const PERM_LABELS: Record<string, string> = {
  ...Object.fromEntries(EDITABLE_PERMS.map((p) => [p.value, p.label])),
  fix_trading: 'FIX 交易',
  fix_reading: 'FIX 读取',
}

export function parseIPs(text: string): { valid: string[]; invalid: string[] } {
  const valid: string[] = []
  const invalid: string[] = []
  for (const part of text.split(/[\s,;，；、]+/)) {
    if (!part) continue
    if (!isIP(part)) invalid.push(part)
    else if (!valid.includes(part)) valid.push(part)
  }
  return { valid, invalid }
}

export function isIP(text: string): boolean {
  if (text.includes(':')) return /^[0-9a-fA-F:.]+$/.test(text)
  const parts = text.split('.')
  return parts.length === 4 && parts.every((p) => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255)
}

export const RESULT_META: Record<string, { label: string; type: 'success' | 'warning' | 'error' }> = {
  success: { label: '成功', type: 'success' },
  partial: { label: '部分完成', type: 'warning' },
  failed: { label: '失败', type: 'error' },
  unknown: { label: '结果未知', type: 'warning' },
}

export function resultMeta(r: SubAccountWriteResult) {
  return RESULT_META[r.status] || RESULT_META.unknown
}

export function errText(e: any): string {
  return e?.message || String(e)
}
