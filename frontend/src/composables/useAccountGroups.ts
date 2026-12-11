
import { computed } from 'vue'
import { useAPIStore } from '@/stores/api'
import type { APIKey, Exchange } from '@/types'

export interface AccountGroup {
  groupKey: string
  name: string
  exchange: Exchange
  keyIds: number[]
  primaryId: number
  isActive: boolean
  parentGroupKey: string | null
}

export const EXCHANGE_DISPLAY_ORDER = ['binance', 'okx', 'bybit', 'bitget', 'gate']

export const ACCOUNT_LIST_HIDDEN_EXCHANGES = ['hyperliquid']

export function compareExchange(a: string, b: string): number {
  const ia = EXCHANGE_DISPLAY_ORDER.indexOf(a.toLowerCase())
  const ib = EXCHANGE_DISPLAY_ORDER.indexOf(b.toLowerCase())
  const ra = ia < 0 ? EXCHANGE_DISPLAY_ORDER.length : ia
  const rb = ib < 0 ? EXCHANGE_DISPLAY_ORDER.length : ib
  if (ra !== rb) return ra - rb
  return a.localeCompare(b)
}

export function accountGroupKeyOf(key: APIKey): string {
  const accountName = (key.account_name || key.label || String(key.id)).trim().toLowerCase()
  return `${key.exchange}::${accountName}`
}

function pickPrimaryKey(keys: APIKey[]): APIKey {
  return [...keys].sort((a, b) => {
    const modeDiff = (a.api_mode === 'rest' ? 0 : 1) - (b.api_mode === 'rest' ? 0 : 1)
    if (modeDiff !== 0) return modeDiff
    const activeDiff = Number(b.is_active) - Number(a.is_active)
    if (activeDiff !== 0) return activeDiff
    return a.id - b.id
  })[0]
}

export function useAccountGroups() {
  const apiStore = useAPIStore()

  const groups = computed<AccountGroup[]>(() => {
    const map = new Map<string, APIKey[]>()
    for (const key of apiStore.apiKeys) {
      const groupKey = accountGroupKeyOf(key)
      const arr = map.get(groupKey) || []
      arr.push(key)
      map.set(groupKey, arr)
    }

    const groupKeyByKeyId = new Map<number, string>()
    for (const [groupKey, keys] of map.entries()) {
      for (const k of keys) groupKeyByKeyId.set(k.id, groupKey)
    }

    const rawParentKey = (groupKey: string): string | null => {
      const keys = map.get(groupKey) || []
      const parentId = keys.map((k) => k.parent_key_id).find((id) => !!id)
      if (!parentId) return null
      const parentKey = groupKeyByKeyId.get(parentId)
      if (!parentKey || parentKey === groupKey) return null
      return parentKey
    }

    const result: AccountGroup[] = []
    for (const [groupKey, keys] of map.entries()) {
      const primary = pickPrimaryKey(keys)
      const parentKey = rawParentKey(groupKey)
      const parentGroupKey = parentKey && !rawParentKey(parentKey) ? parentKey : null
      result.push({
        groupKey,
        name: (primary.account_name || primary.label || String(primary.id)).trim(),
        exchange: primary.exchange,
        keyIds: keys.map((k) => k.id),
        primaryId: primary.id,
        isActive: keys.some((k) => k.is_active),
        parentGroupKey,
      })
    }
    return result.sort((a, b) => b.primaryId - a.primaryId)
  })

  const groupByKeyId = computed(() => {
    const map = new Map<number, AccountGroup>()
    for (const group of groups.value) {
      for (const id of group.keyIds) {
        map.set(id, group)
      }
    }
    return map
  })

  function accountKeyOfKeyId(keyId: number): string {
    return groupByKeyId.value.get(keyId)?.groupKey || `key:${keyId}`
  }

  return { groups, groupByKeyId, accountKeyOfKeyId }
}
