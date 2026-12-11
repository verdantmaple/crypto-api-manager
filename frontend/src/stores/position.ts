import { defineStore } from 'pinia'
import { ref, computed, onUnmounted } from 'vue'
import { ExchangeService, DataSyncManager } from '@services/index'
import { Events as WailsEvents } from '@wailsio/runtime'
import { trimNumericList } from '@/composables/numberFormat'
import type { Position, SpotAsset, FuturesAsset, FundingAsset, AccountAssetSummary, SyncStatus, OpenOrder } from '@/types'

const EVENT_POSITIONS_UPDATED = 'data:positions_updated'
const EVENT_SPOT_BALANCES_UPDATED = 'data:spot_balances_updated'
const EVENT_FUTURES_BALANCES_UPDATED = 'data:futures_balances_updated'
const EVENT_FUNDING_BALANCES_UPDATED = 'data:funding_balances_updated'
const EVENT_ASSET_SUMMARIES_UPDATED = 'data:asset_summaries_updated'
const EVENT_OPEN_ORDERS_UPDATED = 'data:open_orders_updated'
const EVENT_SYNC_STATUS = 'data:sync_status'

const POSITION_NUMERIC_KEYS = [
  'size',
  'entry_price',
  'mark_price',
  'liq_price',
  'unrealized_pnl',
  'realized_pnl',
  'notional',
  'roe',
] as const

const SPOT_ASSET_NUMERIC_KEYS = ['free', 'locked', 'total', 'usd_value'] as const
const FUTURES_ASSET_NUMERIC_KEYS = [
  'wallet_balance',
  'unrealized_profit',
  'margin_balance',
  'available_balance',
  'used_margin',
  'total_equity',
] as const
const FUNDING_ASSET_NUMERIC_KEYS = ['balance', 'frozen', 'total', 'usd_value'] as const
const OPEN_ORDER_NUMERIC_KEYS = [
  'price',
  'quantity',
  'filled_qty',
  'avg_price',
  'stop_price',
  'pnl',
  'fee',
  'trigger_price',
  'tp_trigger_price',
  'sl_trigger_price',
  'activate_price',
  'callback_spread',
] as const

export const usePositionStore = defineStore('position', () => {
  const positions = ref<Position[]>([])
  const spotAssets = ref<SpotAsset[]>([])
  const futuresAssets = ref<FuturesAsset[]>([])
  const fundingAssets = ref<FundingAsset[]>([])
  const assetSummaries = ref<AccountAssetSummary[]>([])
  const openOrders = ref<OpenOrder[]>([])
  const loading = ref(false)
  const lastUpdated = ref<Date | null>(null)
  const syncStatus = ref<SyncStatus | null>(null)

  const cleanupFunctions: (() => void)[] = []
  let isListening = false

  function normalizePositions(data: any[]): Position[] {
    return trimNumericList(data || [], POSITION_NUMERIC_KEYS) as Position[]
  }

  function normalizeSpotAssets(data: any[]): SpotAsset[] {
    return trimNumericList(data || [], SPOT_ASSET_NUMERIC_KEYS) as SpotAsset[]
  }

  function normalizeFuturesAssets(data: any[]): FuturesAsset[] {
    return trimNumericList(data || [], FUTURES_ASSET_NUMERIC_KEYS) as FuturesAsset[]
  }

  function normalizeFundingAssets(data: any[]): FundingAsset[] {
    return trimNumericList(data || [], FUNDING_ASSET_NUMERIC_KEYS) as FundingAsset[]
  }

  function normalizeOpenOrders(data: any[]): OpenOrder[] {
    return trimNumericList(data || [], OPEN_ORDER_NUMERIC_KEYS) as OpenOrder[]
  }

  const totalUnrealizedPnl = computed(() => {
    return positions.value.reduce((sum, p) => sum + parseFloat(p.unrealized_pnl || '0'), 0)
  })

  const totalNotional = computed(() => {
    return positions.value.reduce((sum, p) => sum + Math.abs(parseFloat(p.notional || '0')), 0)
  })

  const totalFuturesBalance = computed(() => {
    return futuresAssets.value.reduce((sum, a) => sum + parseFloat(a.margin_balance || '0'), 0)
  })

  const totalAssetUSD = computed(() => {
    return assetSummaries.value.reduce((sum, s) => sum + (s.total_usd || 0), 0)
  })

  function getAssetSummary(apiKeyId: number): AccountAssetSummary | undefined {
    return assetSummaries.value.find(s => s.api_key_id === apiKeyId)
  }

  function registerEventListeners() {
    if (isListening) return
    isListening = true
    try {
      const cancelPositions = WailsEvents.On(EVENT_POSITIONS_UPDATED, (event: any) => {
        const data = event?.data || []
        positions.value = normalizePositions(data)
        lastUpdated.value = new Date()
      })
      cleanupFunctions.push(cancelPositions)

      const cancelSpot = WailsEvents.On(EVENT_SPOT_BALANCES_UPDATED, (event: any) => {
        const data = event?.data || []
        spotAssets.value = normalizeSpotAssets(data)
        lastUpdated.value = new Date()
      })
      cleanupFunctions.push(cancelSpot)

      const cancelFutures = WailsEvents.On(EVENT_FUTURES_BALANCES_UPDATED, (event: any) => {
        const data = event?.data || []
        futuresAssets.value = normalizeFuturesAssets(data)
        lastUpdated.value = new Date()
      })
      cleanupFunctions.push(cancelFutures)

      const cancelFunding = WailsEvents.On(EVENT_FUNDING_BALANCES_UPDATED, (event: any) => {
        const data = event?.data || []
        fundingAssets.value = normalizeFundingAssets(data)
        lastUpdated.value = new Date()
      })
      cleanupFunctions.push(cancelFunding)

      const cancelSummaries = WailsEvents.On(EVENT_ASSET_SUMMARIES_UPDATED, (event: any) => {
        const data = event?.data || []
        assetSummaries.value = data as AccountAssetSummary[]
      })
      cleanupFunctions.push(cancelSummaries)

      const cancelOrders = WailsEvents.On(EVENT_OPEN_ORDERS_UPDATED, (event: any) => {
        const data = event?.data || []
        openOrders.value = normalizeOpenOrders(data)
        lastUpdated.value = new Date()
      })
      cleanupFunctions.push(cancelOrders)

      const cancelStatus = WailsEvents.On(EVENT_SYNC_STATUS, (event: any) => {
        syncStatus.value = event?.data as SyncStatus
      })
      cleanupFunctions.push(cancelStatus)

    } catch (e) {
      console.warn('Wails runtime events not available, falling back to polling', e)
    }
  }

  function unregisterEventListeners() {
    cleanupFunctions.forEach(fn => fn())
    cleanupFunctions.length = 0
    isListening = false
  }

  async function loadPositions(userId: number) {
    loading.value = true
    try {
      const data = await ExchangeService.GetAllPositions(userId)
      positions.value = normalizePositions((data || []) as any[])
      lastUpdated.value = new Date()
    } catch (e) {
      console.error('Failed to load positions:', e)
    } finally {
      loading.value = false
    }
  }

  async function loadSpotAssets(userId: number) {
    loading.value = true
    try {
      const data = await ExchangeService.GetAllBalances(userId)
      spotAssets.value = normalizeSpotAssets((data || []) as any[])
      lastUpdated.value = new Date()
    } catch (e) {
      console.error('Failed to load balances:', e)
    } finally {
      loading.value = false
    }
  }

  async function loadCachedSpotAssets(userId: number) {
    try {
      const data = await DataSyncManager.GetCachedSpotAssets(userId)
      if (data && data.length) {
        spotAssets.value = normalizeSpotAssets(data as any[])
        lastUpdated.value = new Date()
        return
      }
    } catch {
    }
    await loadSpotAssets(userId)
  }

  function applyCachedData(data: any) {
    if (!data) return
    positions.value = normalizePositions(data.positions || [])
    spotAssets.value = normalizeSpotAssets(data.spot_assets || [])
    futuresAssets.value = normalizeFuturesAssets(data.futures_assets || [])
    fundingAssets.value = normalizeFundingAssets(data.funding_assets || [])
    assetSummaries.value = (data.asset_summaries || []) as AccountAssetSummary[]
    openOrders.value = normalizeOpenOrders(data.open_orders || [])
    const updated = data.last_updated ? new Date(data.last_updated) : null
    if (updated && !Number.isNaN(updated.getTime()) && updated.getFullYear() > 2000) {
      lastUpdated.value = updated
    }
  }

  async function loadCachedAssetData(userId: number) {
    try {
      const [summaries, orders] = await Promise.all([
        DataSyncManager.GetCachedAssetSummaries(userId),
        DataSyncManager.GetCachedOpenOrders(userId),
      ])
      assetSummaries.value = (summaries || []) as any[]
      openOrders.value = normalizeOpenOrders((orders || []) as any[])
      if (assetSummaries.value.length || openOrders.value.length) {
        lastUpdated.value = new Date()
      }
    } catch {
    }
  }

  function getFilteredAssets(excludedCoins: string[]): SpotAsset[] {
    if (!excludedCoins.length) return spotAssets.value
    const excluded = new Set(excludedCoins.map(c => c.toUpperCase()))
    return spotAssets.value.filter(a => !excluded.has(a.asset.toUpperCase()))
  }

  return {
    applyCachedData,
    positions,
    spotAssets,
    futuresAssets,
    fundingAssets,
    assetSummaries,
    openOrders,
    loading,
    lastUpdated,
    syncStatus,
    totalUnrealizedPnl,
    totalNotional,
    totalFuturesBalance,
    totalAssetUSD,
    registerEventListeners,
    unregisterEventListeners,
    loadPositions,
    loadSpotAssets,
    loadCachedAssetData,
    loadCachedSpotAssets,
    getFilteredAssets,
    getAssetSummary,
  }
})
