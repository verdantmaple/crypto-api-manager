
import { ref } from 'vue'
import { Events as WailsEvents } from '@wailsio/runtime'
import { FuturesHistoryService } from '@services/index'
import type { FuturesHistorySyncProgress } from '@/types'

const EVENT_SYNC_PROGRESS = 'data:futures_history_sync_updated'

const syncingIds = ref<Set<number>>(new Set())
const progressMap = ref<Map<number, FuturesHistorySyncProgress>>(new Map())
const doneTick = ref<Map<number, number>>(new Map())
let listening = false

function ensureListener() {
  if (listening) return
  listening = true
  WailsEvents.On(EVENT_SYNC_PROGRESS, (event: any) => {
    const p = (event?.data || null) as FuturesHistorySyncProgress | null
    if (!p || !p.api_key_id) return
    const next = new Map(progressMap.value)
    next.set(p.api_key_id, p)
    progressMap.value = next
  })
}

export interface HistorySyncOutcome {
  ok: boolean
  detail: string
  error: string
}

export function useFuturesHistorySync() {
  ensureListener()

  function isSyncing(apiKeyId: number): boolean {
    return syncingIds.value.has(apiKeyId)
  }

  function progressOf(apiKeyId: number): FuturesHistorySyncProgress | null {
    if (!isSyncing(apiKeyId)) return null
    return progressMap.value.get(apiKeyId) || null
  }

  function doneCountOf(apiKeyId: number): number {
    return doneTick.value.get(apiKeyId) || 0
  }

  async function runSync(userId: number, apiKeyId: number, lookbackDays: number, extraSymbols: string[]): Promise<HistorySyncOutcome> {
    if (isSyncing(apiKeyId)) return { ok: false, detail: '', error: '这个账户正在同步,请稍候' }
    syncingIds.value = new Set([...syncingIds.value, apiKeyId])
    try {
      const res = await FuturesHistoryService.SyncFuturesHistory(userId, apiKeyId, lookbackDays, 0, extraSymbols)
      const detail = res
        ? `${res.symbols?.length || 0} 个交易对,${res.new_trades} 条成交,${res.new_orders} 条委托,${res.request_count} 次请求,耗时 ${(res.elapsed_ms / 1000).toFixed(1)} 秒`
        : ''
      return { ok: true, detail, error: '' }
    } catch (e: any) {
      return { ok: false, detail: '', error: e?.message || String(e) }
    } finally {
      const nextIds = new Set(syncingIds.value)
      nextIds.delete(apiKeyId)
      syncingIds.value = nextIds
      const nextProgress = new Map(progressMap.value)
      nextProgress.delete(apiKeyId)
      progressMap.value = nextProgress
      const nextTick = new Map(doneTick.value)
      nextTick.set(apiKeyId, (nextTick.get(apiKeyId) || 0) + 1)
      doneTick.value = nextTick
    }
  }

  return { isSyncing, progressOf, doneCountOf, runSync }
}
