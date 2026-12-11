import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { APIKeyService, ExchangeService, DataSyncManager } from '@services/index'
import { CreateAPIKeyRequest } from '@services/models'
import { useLogStore } from '@/stores/log'
import type { APIKey, ExchangeInfo, Exchange, CreateAPIKeyRequest as CreateAPIKeyReqType } from '@/types'

const VALIDATION_STATUS_STORAGE_KEY = 'crypto_api_validation_status_v1'

type ValidationState = {
  valid: boolean | null
  message: string
  suggestion: string
  loading: boolean
}

function loadPersistedValidationStatus(): Record<number, ValidationState> {
  try {
    const raw = localStorage.getItem(VALIDATION_STATUS_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return {}
    const result: Record<number, ValidationState> = {}
    for (const [key, value] of Object.entries(parsed)) {
      const id = Number(key)
      if (!Number.isFinite(id)) continue
      const v = value as any
      result[id] = {
        valid: typeof v?.valid === 'boolean' || v?.valid === null ? v.valid : null,
        message: typeof v?.message === 'string' ? v.message : '',
        suggestion: typeof v?.suggestion === 'string' ? v.suggestion : '',
        loading: false,
      }
    }
    return result
  } catch {
    return {}
  }
}

export const useAPIStore = defineStore('api', () => {
  const apiKeys = ref<APIKey[]>([])
  const exchanges = ref<ExchangeInfo[]>([])
  const loading = ref(false)
  const log = useLogStore()

  const validationStatus = ref<Record<number, ValidationState>>(loadPersistedValidationStatus())

  function persistValidationStatus() {
    try {
      localStorage.setItem(VALIDATION_STATUS_STORAGE_KEY, JSON.stringify(validationStatus.value))
    } catch {
    }
  }

  function setValidationStatus(id: number, status: ValidationState) {
    validationStatus.value[id] = status
    persistValidationStatus()
  }

  function clearValidationStatus(id: number) {
    delete validationStatus.value[id]
    persistValidationStatus()
  }

  async function refreshDataSyncKeyStates() {
    try {
      await DataSyncManager.RefreshKeyStates()
    } catch {
    }
  }

  const activeKeys = computed(() => apiKeys.value.filter(k => k.is_active))
  const usableKeys = computed(() => apiKeys.value.filter(k => k.is_active))

  const keysByExchange = computed(() => {
    const map: Record<string, APIKey[]> = {}
    for (const key of apiKeys.value) {
      if (!map[key.exchange]) map[key.exchange] = []
      map[key.exchange].push(key)
    }
    return map
  })

  const exchangesWithKeys = computed(() => {
    return new Set(apiKeys.value.map(k => k.exchange))
  })

  async function loadExchanges() {
    try {
      const data = await ExchangeService.GetSupportedExchanges()
      exchanges.value = (data || []).map((e: any) => ({
        name: e.name,
        display_name: e.display_name,
        icon: e.icon,
        support_rest: e.support_rest,
        support_ws: e.support_ws,
        need_passphrase: e.need_passphrase,
        need_wallet: e.need_wallet,
        description: e.description,
      }))
    } catch (e) {
      console.error('Failed to load exchanges:', e)
    }
  }

  async function loadAPIKeys(userId: number) {
    loading.value = true
    try {
      const data = await APIKeyService.List(userId)
      apiKeys.value = (data || []).map((k: any) => ({
        id: k.id,
        user_id: k.user_id,
        label: k.label,
        account_name: k.account_name || '',
        exchange: k.exchange,
        api_mode: k.api_mode,
        account_uid: k.account_uid || '',
        account_uid_at: k.account_uid_at || '',
        api_key: k.api_key,
        secret_key: k.secret_key,
        ws_key: k.ws_key,
        ws_private_key: k.ws_private_key,
        passphrase: k.passphrase,
        wallet_address: k.wallet_address,
        permissions: k.permissions,
        is_active: k.is_active,
        sync_enabled: k.sync_enabled,
        use_proxy: k.use_proxy,
        proxy_id: k.proxy_id,
        notes: k.notes,
        sub_account_email: k.sub_account_email || '',
        parent_key_id: k.parent_key_id ?? null,
        last_used: k.last_used,
        created_at: k.created_at,
      }))

      const existingIds = new Set(apiKeys.value.map(k => k.id))
      for (const id of Object.keys(validationStatus.value)) {
        if (!existingIds.has(Number(id))) {
          delete validationStatus.value[Number(id)]
        }
      }
      persistValidationStatus()
    } finally {
      loading.value = false
    }
  }

  async function createAPIKey(req: CreateAPIKeyReqType) {
    loading.value = true
    try {
      const bindingReq = new CreateAPIKeyRequest({
        user_id: req.user_id,
        label: req.label,
        account_name: req.account_name || '',
        exchange: req.exchange as any,
        api_mode: req.api_mode as any,
        api_key: req.api_key,
        secret_key: req.secret_key,
        ws_key: req.ws_key,
        ws_private_key: req.ws_private_key,
        passphrase: req.passphrase,
        wallet_address: req.wallet_address,
        permissions: req.permissions,
        sync_enabled: req.sync_enabled,
        use_proxy: req.use_proxy,
        proxy_id: req.proxy_id,
        notes: req.notes,
        sub_account_email: req.sub_account_email || '',
        parent_key_id: req.parent_key_id ?? null,
      })
      const key = await APIKeyService.Create(bindingReq)
      if (key) {
        apiKeys.value.unshift(key as any)
        await refreshDataSyncKeyStates()
      }
      log.success('api', `API 密钥添加成功: ${req.label} (${req.exchange}/${req.api_mode})`)
      return key
    } catch (e: any) {
      log.error('api', `API 密钥添加失败: ${req.label}`, e?.message)
      throw e
    } finally {
      loading.value = false
    }
  }

  async function updateAPIKey(id: number, req: CreateAPIKeyReqType, refreshSync = true) {
    loading.value = true
    try {
      const bindingReq = new CreateAPIKeyRequest({
        user_id: req.user_id,
        label: req.label,
        account_name: req.account_name || '',
        exchange: req.exchange as any,
        api_mode: req.api_mode as any,
        api_key: req.api_key,
        secret_key: req.secret_key,
        ws_key: req.ws_key,
        ws_private_key: req.ws_private_key,
        passphrase: req.passphrase,
        wallet_address: req.wallet_address,
        permissions: req.permissions,
        sync_enabled: req.sync_enabled,
        use_proxy: req.use_proxy,
        proxy_id: req.proxy_id,
        notes: req.notes,
        sub_account_email: req.sub_account_email || '',
        parent_key_id: req.parent_key_id ?? null,
      })
      const key = await APIKeyService.Update(id, bindingReq)
      if (key) {
        const idx = apiKeys.value.findIndex(k => k.id === id)
        if (idx !== -1) apiKeys.value[idx] = key as any
        if (refreshSync) await refreshDataSyncKeyStates()
      }
      log.success('api', `API 密钥更新成功: ${req.label} (${req.exchange})`)
      return key
    } catch (e: any) {
      log.error('api', `API 密钥更新失败: ${req.label}`, e?.message)
      throw e
    } finally {
      loading.value = false
    }
  }

  async function deleteAPIKey(id: number, refreshSync = true) {
    loading.value = true
    try {
      const keyLabel = apiKeys.value.find(k => k.id === id)?.label || `ID:${id}`
      await APIKeyService.Delete(id)
      apiKeys.value = apiKeys.value.filter(k => k.id !== id)
      clearValidationStatus(id)
      if (refreshSync) await refreshDataSyncKeyStates()
      log.success('api', `API 密钥已删除: ${keyLabel}`)
    } catch (e: any) {
      log.error('api', `API 密钥删除失败: ID ${id}`, e?.message)
      throw e
    } finally {
      loading.value = false
    }
  }

  async function toggleAPIKey(id: number, refreshSync = true) {
    try {
      const key = await APIKeyService.ToggleActive(id)
      if (key) {
        const idx = apiKeys.value.findIndex(k => k.id === id)
        if (idx !== -1) apiKeys.value[idx] = key as any
        if (refreshSync) await refreshDataSyncKeyStates()
        const label = (key as any).label || `ID:${id}`
        const status = (key as any).is_active ? '启用' : '禁用'
        log.info('api', `API 密钥 ${label} 已${status}`)
      }
    } catch (e: any) {
      log.error('api', `切换 API 密钥状态失败: ID ${id}`, e?.message)
    }
  }

  function getExchangeInfo(name: Exchange): ExchangeInfo | undefined {
    return exchanges.value.find(e => e.name === name)
  }

  return {
    apiKeys,
    exchanges,
    loading,
    activeKeys,
    usableKeys,
    keysByExchange,
    exchangesWithKeys,
    validationStatus,
    loadExchanges,
    loadAPIKeys,
    createAPIKey,
    updateAPIKey,
    deleteAPIKey,
    toggleAPIKey,
    refreshSyncStates: refreshDataSyncKeyStates,
    getExchangeInfo,
    setValidationStatus,
    clearValidationStatus,
  }
})

