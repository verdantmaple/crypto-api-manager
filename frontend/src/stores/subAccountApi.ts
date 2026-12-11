
import { defineStore } from 'pinia'
import { computed, reactive, ref } from 'vue'
import { DataSyncManager, SubAccountAPIService } from '@services/index'
import { useAPIStore } from '@/stores/api'
import { useAuthStore } from '@/stores/auth'
import { formatBeijing } from '@/composables/beijingTime'
import type {
  IPLabel,
  SubAccountInfo,
  SubAccountKeyInfo,
  SubAccountKeyIPInfo,
  SubAccountMaster,
  SubAccountMasterCheck,
  SubAccountWriteResult,
} from '@models'
import {
  SubKeyCreateRequest,
  SubKeyDeleteRequest,
  SubKeyIPUpdateRequest,
  SubKeyPermUpdateRequest,
} from '@models'

export interface LoadState<T> {
  loading: boolean
  error: string
  data: T | null
  loadedAt: string
}

function emptyState<T>(): LoadState<T> {
  return { loading: false, error: '', data: null, loadedAt: '' }
}

function errorText(e: any): string {
  return e?.message || String(e)
}

function isRateLimited(text: string): boolean {
  return text.includes('限频') || text.includes('临时封禁')
}

export const useSubAccountApiStore = defineStore('subAccountApi', () => {
  const masters = ref<SubAccountMaster[]>([])
  const mastersError = ref('')
  const masterId = ref<number | null>(null)
  const labels = ref<IPLabel[]>([])

  const checks = reactive<Record<string, LoadState<SubAccountMasterCheck>>>({})
  const subs = reactive<Record<string, LoadState<SubAccountInfo[]>>>({})
  const keys = reactive<Record<string, LoadState<SubAccountKeyInfo[]>>>({})
  const ips = reactive<Record<string, LoadState<SubAccountKeyIPInfo>>>({})
  const selectedEmail = reactive<Record<string, string>>({})

  const scan = reactive({ running: false, masterId: 0, done: 0, total: 0, failed: 0, cancel: false })

  function stateOf<T>(table: Record<string, LoadState<T>>, key: string): LoadState<T> {
    if (!table[key]) table[key] = emptyState<T>()
    return table[key]
  }

  function keysKey(master: number, email: string): string {
    return `${master}|${email}`
  }

  function ipKey(master: number, email: string, ref_: string): string {
    return `${master}|${email}|${ref_}`
  }

  const inflight = new WeakMap<object, Promise<boolean>>()
  const inflightKeys = new Map<string, Promise<{ ok: boolean; limited: boolean }>>()

  function run<T>(state: LoadState<T>, call: () => Promise<T | null>): Promise<boolean> {
    const running = inflight.get(state)
    if (running) return running
    const task = runOnce(state, call).finally(() => inflight.delete(state))
    inflight.set(state, task)
    return task
  }

  async function runOnce<T>(state: LoadState<T>, call: () => Promise<T | null>): Promise<boolean> {
    state.loading = true
    state.error = ''
    try {
      state.data = await call()
      state.loadedAt = formatBeijing(new Date())
      return true
    } catch (e: any) {
      state.error = errorText(e)
      return false
    } finally {
      state.loading = false
    }
  }

  async function loadMasters(userId: number) {
    mastersError.value = ''
    try {
      masters.value = (await SubAccountAPIService.ListMasters(userId)) || []
    } catch (e: any) {
      mastersError.value = errorText(e)
      return
    }
    if (!masters.value.some((m) => m.key_id === masterId.value)) masterId.value = null
  }

  async function loadCheck(master: number) {
    await run(stateOf(checks, String(master)), () => SubAccountAPIService.CheckMaster(master))
  }

  async function loadSubs(master: number): Promise<boolean> {
    return run(stateOf(subs, String(master)), () => SubAccountAPIService.ListSubAccounts(master))
  }

  async function loadIP(master: number, email: string, keyRef: string): Promise<boolean> {
    return run(stateOf(ips, ipKey(master, email, keyRef)), () =>
      SubAccountAPIService.GetSubAccountKeyIP(master, email, keyRef),
    )
  }

  function loadKeys(master: number, email: string): Promise<{ ok: boolean; limited: boolean }> {
    const key = keysKey(master, email)
    const running = inflightKeys.get(key)
    if (running) return running
    const task = loadKeysOnce(master, email).finally(() => inflightKeys.delete(key))
    inflightKeys.set(key, task)
    return task
  }

  async function loadKeysOnce(master: number, email: string): Promise<{ ok: boolean; limited: boolean }> {
    const state = stateOf(keys, keysKey(master, email))
    if (!(await run(state, () => SubAccountAPIService.ListSubAccountKeys(master, email)))) {
      return { ok: false, limited: isRateLimited(state.error) }
    }
    let ok = true
    for (const key of state.data || []) {
      if (!key.complete) continue
      if (await loadIP(master, email, key.ref)) continue
      ok = false
      if (isRateLimited(stateOf(ips, ipKey(master, email, key.ref)).error)) return { ok, limited: true }
    }
    return { ok, limited: false }
  }

  async function scanAll(master: number): Promise<{ level: 'success' | 'warning'; text: string }> {
    const list = subs[String(master)]?.data || []
    Object.assign(scan, { running: true, masterId: master, done: 0, total: list.length, failed: 0, cancel: false })
    try {
      for (const sub of list) {
        if (scan.cancel) return { level: 'warning', text: `已取消,查完 ${scan.done}/${scan.total} 个子账户` }
        const r = await loadKeys(master, sub.email)
        if (!r.ok) scan.failed++
        scan.done++
        if (r.limited) return { level: 'warning', text: `被币安限频,已停止,查完 ${scan.done}/${scan.total} 个子账户` }
      }
      if (scan.failed > 0) return { level: 'warning', text: `扫描完成,${scan.failed} 个子账户有查询失败` }
      return { level: 'success', text: `扫描完成,共 ${scan.total} 个子账户` }
    } finally {
      scan.running = false
    }
  }

  async function afterWrite(master: number, email: string, keyRef: string, r: SubAccountWriteResult) {
    if (r.ip && keyRef) {
      const state = stateOf(ips, ipKey(master, email, keyRef))
      state.data = r.ip
      state.error = ''
      state.loadedAt = formatBeijing(new Date())
    }
    try {
      if (r.local_changed) await useAPIStore().loadAPIKeys(useAuthStore().userId)
      if (r.sync_changed) await DataSyncManager.RefreshKeyStates()
    } catch (e) {
      console.warn('reload after sub-account write failed:', e)
    }
  }

  function mustResult(r: SubAccountWriteResult | null): SubAccountWriteResult {
    if (!r) throw new Error('后端没有返回结果')
    return r
  }

  async function updateIP(
    master: number,
    email: string,
    keyRef: string,
    restrict: boolean,
    list: string[],
    password = '',
  ): Promise<SubAccountWriteResult> {
    const now = ips[ipKey(master, email, keyRef)]?.data
    if (!now) throw new Error('还没有读取这个 Key 的 IP')
    const r = mustResult(
      await SubAccountAPIService.UpdateSubAccountKeyIP(
        new SubKeyIPUpdateRequest({
          master_key_id: master,
          email,
          ref: keyRef,
          expected_restrict: now.restrict,
          expected_ips: now.ip_list,
          restrict,
          ips: list,
          password,
        }),
      ),
    )
    await afterWrite(master, email, keyRef, r)
    return r
  }

  async function updatePermissions(master: number, email: string, key: SubAccountKeyInfo, permissions: string[]) {
    const r = mustResult(
      await SubAccountAPIService.UpdateSubAccountKeyPermissions(
        new SubKeyPermUpdateRequest({
          master_key_id: master,
          email,
          ref: key.ref,
          expected_perms: key.permissions,
          permissions,
        }),
      ),
    )
    await reloadKeyList(master, email)
    return r
  }

  async function deleteKey(master: number, email: string, keyRef: string, tail: string, password: string) {
    const r = mustResult(
      await SubAccountAPIService.DeleteSubAccountKey(
        new SubKeyDeleteRequest({ master_key_id: master, email, ref: keyRef, tail, password }),
      ),
    )
    await afterWrite(master, email, '', r)
    await reloadKeyList(master, email)
    return r
  }

  async function createKey(req: Partial<SubKeyCreateRequest>) {
    const full = new SubKeyCreateRequest(req)
    const r = mustResult(await SubAccountAPIService.CreateSubAccountKey(full))
    await afterWrite(full.master_key_id, full.email, '', r)
    await loadKeys(full.master_key_id, full.email)
    if (r.local_changed) await loadSubs(full.master_key_id)
    return r
  }

  async function retrySave(master: number, email: string, pendingId: string) {
    const r = mustResult(await SubAccountAPIService.RetrySaveCreatedKey(pendingId))
    await afterWrite(master, email, '', r)
    if (r.local_changed) await loadSubs(master)
    return r
  }

  async function reloadKeyList(master: number, email: string) {
    await run(stateOf(keys, keysKey(master, email)), () => SubAccountAPIService.ListSubAccountKeys(master, email))
  }

  async function loadLabels(userId: number) {
    labels.value = (await SubAccountAPIService.ListIPLabels(userId)) || []
  }

  async function saveLabel(userId: number, id: number, ip: string, label: string) {
    await SubAccountAPIService.SaveIPLabel(userId, id, ip, label)
    await loadLabels(userId)
  }

  async function deleteLabel(userId: number, id: number) {
    await SubAccountAPIService.DeleteIPLabel(userId, id)
    await loadLabels(userId)
  }

  const labelByIP = computed(() => {
    const map = new Map<string, string>()
    for (const item of labels.value) map.set(item.ip, item.label)
    return map
  })

  const keyCountByIP = computed(() => {
    const map = new Map<string, number>()
    const master = masterId.value
    if (master === null) return map
    for (const sub of subs[String(master)]?.data || []) {
      for (const key of keys[keysKey(master, sub.email)]?.data || []) {
        const info = ips[ipKey(master, sub.email, key.ref)]?.data
        if (!info || !info.restrict) continue
        for (const ip of info.ip_list) map.set(ip, (map.get(ip) || 0) + 1)
      }
    }
    return map
  })

  return {
    masters,
    mastersError,
    masterId,
    labels,
    checks,
    subs,
    keys,
    ips,
    selectedEmail,
    scan,
    labelByIP,
    keyCountByIP,
    keysKey,
    ipKey,
    loadMasters,
    loadCheck,
    loadSubs,
    loadKeys,
    loadIP,
    scanAll,
    loadLabels,
    saveLabel,
    deleteLabel,
    updateIP,
    updatePermissions,
    deleteKey,
    createKey,
    retrySave,
  }
})
