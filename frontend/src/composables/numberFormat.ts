const DECIMAL_PATTERN = /^[-+]?\d+(?:\.\d+)?$/

export function trimTrailingZeros(value: string | number | null | undefined): string {
  if (value === null || value === undefined) return ''

  const raw = typeof value === 'number' ? String(value) : String(value).trim()
  if (!raw) return ''
  if (!DECIMAL_PATTERN.test(raw)) return raw

  let normalized = raw
  if (normalized.includes('.')) {
    normalized = normalized
      .replace(/(\.\d*?[1-9])0+$/, '$1')
      .replace(/\.0+$/, '')
      .replace(/\.$/, '')
  }

  if (normalized === '-0') return '0'
  return normalized
}

export function trimNumericFields<T extends Record<string, any>>(
  item: T,
  numericKeys: readonly string[],
): T {
  const next: Record<string, any> = { ...item }
  for (const key of numericKeys) {
    const val = next[key]
    if (typeof val === 'string' || typeof val === 'number') {
      next[key] = trimTrailingZeros(val)
    }
  }
  return next as T
}

export function trimNumericList<T extends Record<string, any>>(
  list: T[],
  numericKeys: readonly string[],
): T[] {
  return (list || []).map((item) => trimNumericFields(item, numericKeys))
}
