<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch, h, nextTick } from 'vue'
import {
  NCard,
  NButton,
  NIcon,
  NSpace,
  NTag,
  NDataTable,
  NModal,
  NForm,
  NFormItem,
  NInput,
  NAutoComplete,
  NSelect,
  NSwitch,
  NCheckboxGroup,
  NCheckbox,
  NEmpty,
  NPopconfirm,
  NTabs,
  NTabPane,
  NTooltip,
  NDropdown,
  useMessage,
  useDialog,
} from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import {
  AddOutline,
  CreateOutline,
  TrashOutline,
  WalletOutline,
  SwapHorizontalOutline,
  CheckmarkCircleOutline,
  CloseCircleOutline,
  RefreshOutline,
  SearchOutline,
  HelpCircleOutline,
  BarChartOutline,
  GitNetworkOutline,
  KeyOutline,
} from '@vicons/ionicons5'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useAPIStore } from '@/stores/api'
import { useLogStore } from '@/stores/log'
import { useSettingsStore } from '@/stores/settings'
import { usePositionStore } from '@/stores/position'
import { DataSyncManager, ExchangeService, ProxyService } from '@services/index'
import {
  TestCredentialsRequest,
  CreateAPIKeyRequest as BindingCreateAPIKeyRequest,
} from '@services/models'
import CopyCredentialModal from '@/components/CopyCredentialModal.vue'
import RateLimitModal from '@/components/ratelimit/RateLimitModal.vue'
import { formatBeijing } from '@/composables/beijingTime'
import { useVaultStore } from '@/stores/vault'
import WithdrawModal from '@/components/WithdrawModal.vue'
import TransferModal from '@/components/TransferModal.vue'
import type {
  APIKey,
  CreateAPIKeyRequest,
  Exchange,
  APIMode,
  ExchangeInfo,
  AccountAssetSummary,
  OpenOrder,
  Position,
  SubMasterTransferPair,
  SubMasterTransferSkipped,
} from '@/types'

const message = useMessage()
const dialog = useDialog()
const router = useRouter()
const authStore = useAuthStore()
const apiStore = useAPIStore()
const logStore = useLogStore()
const settingsStore = useSettingsStore()
const positionStore = usePositionStore()

const showModal = ref(false)
const editingKey = ref<APIKey | null>(null)
const editingGroupKeys = ref<APIKey[]>([])
const activeTab = ref<string>('all')
const createModes = ref<APIMode[]>(['rest'])

const editingRow = ref<APIAccountRow | null>(null)

function modeText(mode: APIMode, exchange: string, short = false): string {
  if (exchange === 'binance') return mode === 'rest' ? 'HMAC' : 'Ed25519'
  if (short) return mode === 'rest' ? 'REST' : 'WS'
  return mode === 'rest' ? 'REST API' : 'WebSocket API'
}

function rowSyncOff(row: APIAccountRow): boolean {
  if (!row.is_active) return false
  const usable = row.keys.filter((k) => k.is_active)
  if (!usable.length) return false
  return !usable.some((k) => k.sync_enabled)
}

const showWithdrawModal = ref(false)
const showTransferModal = ref(false)
const selectedKeysForAction = ref<APIKey[]>([])
const transferAccountKeyIds = ref<Record<number, number[]>>({})

function buildAccountKeyIdMap(rows: APIAccountRow[]): Record<number, number[]> {
  const map: Record<number, number[]> = {}
  for (const row of rows) {
    map[row.primary_key.id] = [...row.key_ids]
  }
  return map
}
const subMasterPairs = ref<SubMasterTransferPair[]>([])
const subMasterSkipped = ref<SubMasterTransferSkipped[]>([])

const checkedRowKeys = ref<number[]>([])

const refreshingAll = ref(false)
const lastManualRefresh = ref('')

const REFRESH_COOLDOWN_MS = 30 * 1000
const refreshCooldownUntil = ref(0)
const nowTick = ref(Date.now())
const nowTimer = setInterval(() => { nowTick.value = Date.now() }, 1000)
onBeforeUnmount(() => clearInterval(nowTimer))
const refreshCooldownLeft = computed(() => Math.min(REFRESH_COOLDOWN_MS / 1000,
  Math.max(0, Math.ceil((refreshCooldownUntil.value - nowTick.value) / 1000))))

const refreshMenuOptions = [{ label: '完整刷新(含全部挂单、条件单)', key: 'full' }]

function onRefreshMenuSelect(key: string) {
  if (key !== 'full') return
  const binanceAccounts = new Set(apiStore.apiKeys
    .filter((k) => k.exchange === 'binance' && k.is_active)
    .map((k) => accountGroupKeyFromKey(k))).size
  dialog.warning({
    title: '完整刷新',
    content: `会查询所有账户的全部挂单和条件单。币安每个账户约用合约权重 90,共 ${binanceAccounts} 个币安账户,约 ${binanceAccounts * 90}(同一出口 IP 每分钟上限 2400,含本机其它程序)。平时用「刷新数据」即可(推送在线的账户只刷余额,约 ${binanceAccounts * 10})。确定完整刷新?`,
    positiveText: '完整刷新',
    negativeText: '取消',
    onPositiveClick: () => {
      void refreshAllData(false, true)
    },
  })
}

async function refreshAllData(silent = false, full = false) {
  if (refreshingAll.value) return
  refreshingAll.value = true
  try {
    const r = full ? await DataSyncManager.RefreshAllNowFull() : await DataSyncManager.RefreshAllNow()
    if (r) {
      if (!silent) {
        const detail = r.failed > 0 ? `失败: ${r.failed_names.join('、')}` : ''
        const mode = full ? '完整刷新' : `刷新数据(${r.light_count} 个只刷余额,${r.full_count} 个全量)`
        logStore.addLog(r.failed > 0 ? 'warning' : 'success', 'sync', `${mode}: ${r.succeeded}/${r.total} 个账户成功`, detail)
      }
      lastManualRefresh.value = (r.refreshed_at || '').split(' ')[1] || ''
      if (!silent) {
        const seconds = (r.elapsed_ms / 1000).toFixed(1)
        if (r.failed > 0) {
          message.warning(`已刷新 ${r.succeeded}/${r.total} 个账户,失败 ${r.failed} 个:${r.failed_names.join('、')}(用时 ${seconds} 秒)`, {
            duration: 8000,
          })
        } else {
          message.success(`已刷新 ${r.total} 个账户(用时 ${seconds} 秒)`)
        }
      }
    }
  } catch (e: any) {
    const msg = e?.message || String(e)
    if (silent) {
      console.warn('auto refresh after transfer failed:', msg)
    } else {
      message.error(`刷新失败: ${msg}`)
    }
  } finally {
    refreshingAll.value = false
    refreshCooldownUntil.value = Date.now() + REFRESH_COOLDOWN_MS
  }
}

function refreshAfterAssetChange() {
  setTimeout(() => {
    void refreshAllData(true)
  }, 1500)
}

type APIAccountRow = APIKey & {
  group_key: string
  key_ids: number[]
  keys: APIKey[]
  modes: APIMode[]
  primary_key: APIKey
  children?: APIAccountRow[]
}

const showCopyCredential = ref(false)
const copyCredentialKeys = ref<APIKey[]>([])
const copyCredentialAccount = ref('')

const showContextMenu = ref(false)
const contextMenuX = ref(0)
const contextMenuY = ref(0)
const contextMenuKey = ref<APIAccountRow | null>(null)

const contextMenuOptions = computed(() => [
  {
    label: '提币',
    key: 'withdraw',
    icon: () => h(NIcon, { component: WalletOutline, size: 16 }),
  },
  {
    label: '划转',
    key: 'transfer',
    icon: () => h(NIcon, { component: SwapHorizontalOutline, size: 16 }),
  },
  {
    label: '查看持仓与委托',
    key: 'view-positions',
    icon: () => h(NIcon, { component: BarChartOutline, size: 16 }),
  },
  {
    label: '查询订单',
    key: 'query-orders',
    icon: () => h(NIcon, { component: SearchOutline, size: 16 }),
  },
  ...(contextMenuKey.value?.exchange === 'binance'
    ? [
        {
          label: '管理子账户 API',
          key: 'sub-account-api',
          icon: () => h(NIcon, { component: GitNetworkOutline, size: 16 }),
        },
      ]
    : []),
  { type: 'divider', key: 'd1' },
  {
    label: '编辑',
    key: 'edit',
    icon: () => h(NIcon, { component: CreateOutline, size: 16 }),
  },
  {
    label: '复制完整密钥',
    key: 'copy-credential',
    icon: () => h(NIcon, { component: KeyOutline, size: 16 }),
  },
  {
    label: '删除',
    key: 'delete',
    icon: () => h(NIcon, { component: TrashOutline, size: 16 }),
  },
])

function handleContextMenu(row: APIAccountRow, e: MouseEvent) {
  e.preventDefault()
  contextMenuKey.value = row
  showContextMenu.value = false
  nextTick(() => {
    contextMenuX.value = e.clientX
    contextMenuY.value = e.clientY
    showContextMenu.value = true
  })
}

function handleContextMenuSelect(key: string) {
  showContextMenu.value = false
  const row = contextMenuKey.value
  if (!row) return

  switch (key) {
    case 'withdraw':
      selectedKeysForAction.value = [row.primary_key]
      showWithdrawModal.value = true
      break
    case 'transfer':
      selectedKeysForAction.value = [row.primary_key]
      transferAccountKeyIds.value = buildAccountKeyIdMap([row])
      prepareSubMasterCandidates([row])
      showTransferModal.value = true
      break
    case 'view-positions':
      void router.push({
        path: '/positions',
        query: { account: String(row.primary_key.id) },
      })
      break
    case 'query-orders':
      void router.push({
        path: '/orders',
        query: {
          exchange: row.exchange,
          apiKeyId: String(row.primary_key.id),
          quickRange: '90d',
          autoSearch: '1',
        },
      })
      break
    case 'sub-account-api':
      void router.push({
        path: '/sub-account-api',
        query: { account: String(row.primary_key.id) },
      })
      break
    case 'edit':
      openEdit(row)
      break
    case 'copy-credential':
      copyCredentialKeys.value = row.keys
      copyCredentialAccount.value = row.account_name || row.label || String(row.id)
      showCopyCredential.value = true
      break
    case 'delete':
      handleDelete(row)
      break
  }
}

function handleContextMenuClickOutside() {
  showContextMenu.value = false
}

function batchWithdraw() {
  const keys = getSelectedKeys()
  if (keys.length === 0) {
    message.warning('请先选择至少一个 API Key')
    return
  }
  selectedKeysForAction.value = keys
  showWithdrawModal.value = true
}

function batchTransfer() {
  const keys = getSelectedKeys()
  if (keys.length === 0) {
    message.warning('请先选择至少一个 API Key')
    return
  }
  selectedKeysForAction.value = keys
  transferAccountKeyIds.value = buildAccountKeyIdMap(getSelectedRows())
  prepareSubMasterCandidates(getSelectedRows())
  showTransferModal.value = true
}

function prepareSubMasterCandidates(rows: APIAccountRow[]) {
  const pairs: SubMasterTransferPair[] = []
  const skipped: SubMasterTransferSkipped[] = []
  const usedSubIDs = new Set<number>()
  const selectedIDs = new Set(rows.map((r) => r.id))

  function addPair(subRow: APIAccountRow, masterRow: APIAccountRow) {
    if (usedSubIDs.has(subRow.id)) return
    usedSubIDs.add(subRow.id)
    pairs.push({
      sub: subRow.primary_key,
      master: masterRow.primary_key,
      sub_email: subRow.keys.find((k) => k.sub_account_email)?.sub_account_email || '',
    })
  }

  for (const row of rows) {
    if (row.exchange !== 'binance') {
      skipped.push({ label: row.label, reason: '子母划转目前只支持 Binance' })
      continue
    }

    const parent = parentRowOf(row)
    if (parent) {
      addPair(row, parent)
      continue
    }

    const children = groupedRows.value.filter((r) => parentRowOf(r)?.id === row.id)
    if (children.length === 0) {
      skipped.push({ label: row.label, reason: '未关联主账户,也没有子账户' })
      continue
    }
    const anyChildSelected = children.some((c) => selectedIDs.has(c.id))
    if (!anyChildSelected) {
      for (const child of children) {
        addPair(child, row)
      }
    }
  }

  subMasterPairs.value = pairs
  subMasterSkipped.value = skipped
}

function accountGroupKeyFromKey(key: APIKey): string {
  const accountName = (key.account_name || key.label || String(key.id)).trim().toLowerCase()
  return `${key.exchange}::${accountName}`
}

function modeRank(mode: APIMode): number {
  return mode === 'rest' ? 0 : 1
}

function sortModes(modes: Iterable<APIMode>): APIMode[] {
  return Array.from(new Set(modes)).sort((a, b) => modeRank(a) - modeRank(b))
}

function pickPrimaryKey(keys: APIKey[]): APIKey {
  return [...keys].sort((a, b) => {
    const modeDiff = modeRank(a.api_mode) - modeRank(b.api_mode)
    if (modeDiff !== 0) return modeDiff
    const activeDiff = Number(b.is_active) - Number(a.is_active)
    if (activeDiff !== 0) return activeDiff
    return a.id - b.id
  })[0]
}

const groupedRows = computed<APIAccountRow[]>(() => {
  const groups = new Map<string, APIKey[]>()
  for (const key of apiStore.apiKeys) {
    const groupKey = accountGroupKeyFromKey(key)
    const arr = groups.get(groupKey) || []
    arr.push(key)
    groups.set(groupKey, arr)
  }

  const rows: APIAccountRow[] = []
  for (const [groupKey, keys] of groups.entries()) {
    const primary = pickPrimaryKey(keys)
    const modes = sortModes(keys.map((item) => item.api_mode))
    rows.push({
      ...primary,
      group_key: groupKey,
      key_ids: keys.map((item) => item.id),
      keys,
      modes,
      primary_key: primary,
      is_active: keys.some((item) => item.is_active),
      sync_enabled: keys.some((item) => item.sync_enabled),
    })
  }

  return rows.sort((a, b) => b.id - a.id)
})

const groupedRowMap = computed(() => {
  const map = new Map<number, APIAccountRow>()
  for (const row of groupedRows.value) {
    map.set(row.id, row)
  }
  return map
})

const rowByAnyKeyID = computed(() => {
  const map = new Map<number, APIAccountRow>()
  for (const row of groupedRows.value) {
    for (const key of row.keys) {
      map.set(key.id, row)
    }
  }
  return map
})

function rawParentRow(row: APIAccountRow): APIAccountRow | undefined {
  const parentID = row.keys.map((k) => k.parent_key_id).find((id) => !!id)
  if (!parentID) return undefined
  const parent = rowByAnyKeyID.value.get(parentID)
  if (!parent || parent.group_key === row.group_key) return undefined
  return parent
}

function parentRowOf(row: APIAccountRow): APIAccountRow | undefined {
  const parent = rawParentRow(row)
  if (!parent) return undefined
  if (rawParentRow(parent)) return undefined
  return parent
}

const treeRows = computed<APIAccountRow[]>(() => {
  const childrenByParentID = new Map<number, APIAccountRow[]>()
  const topRows: APIAccountRow[] = []
  for (const row of groupedRows.value) {
    const parent = parentRowOf(row)
    if (parent) {
      const list = childrenByParentID.get(parent.id) || []
      list.push(row)
      childrenByParentID.set(parent.id, list)
    } else {
      topRows.push(row)
    }
  }
  return topRows.map((row) => {
    const children = childrenByParentID.get(row.id)
    if (!children || !children.length) return row
    return { ...row, children: [...children].sort((a, b) => b.id - a.id) }
  })
})

function getTableRows(exchange?: string): APIAccountRow[] {
  if (!exchange || exchange === 'all') return treeRows.value
  return treeRows.value
    .filter((row) => row.exchange === exchange)
    .map((row) => {
      if (!row.children) return row
      const children = row.children.filter((c) => c.exchange === exchange)
      return children.length ? { ...row, children } : { ...row, children: undefined }
    })
}

function getFilteredRows(exchange?: string): APIAccountRow[] {
  if (!exchange || exchange === 'all') return groupedRows.value
  return groupedRows.value.filter((row) => row.exchange === exchange)
}

function getSelectedRows(): APIAccountRow[] {
  return checkedRowKeys.value
    .map((id) => groupedRowMap.value.get(id))
    .filter((row): row is APIAccountRow => !!row)
}

function getSelectedKeys(): APIKey[] {
  return getSelectedRows().map((row) => row.primary_key)
}

async function validateAPIKey(id: number) {
  apiStore.setValidationStatus(id, { valid: null, message: '验证中...', suggestion: '', loading: true })
  try {
    const result = await ExchangeService.ValidateAPIKey(id)
    if (result) {
      apiStore.setValidationStatus(id, {
        valid: (result as any).valid,
        message: (result as any).message || '',
        suggestion: (result as any).suggestion || '',
        loading: false,
      })
    } else {
      apiStore.setValidationStatus(id, {
        valid: false,
        message: '验证返回空结果',
        suggestion: '',
        loading: false,
      })
    }
  } catch (e: any) {
    apiStore.setValidationStatus(id, {
      valid: false,
      message: e?.message || '验证请求失败',
      suggestion: '请检查网络连接',
      loading: false,
    })
  }
}

async function validateAfterCreate(id: number) {
  setTimeout(() => validateAPIKey(id), 500)
}

const rowProps = (row: APIAccountRow) => ({
  onContextmenu: (e: MouseEvent) => handleContextMenu(row, e),
})

const formData = ref<CreateAPIKeyRequest>({
  user_id: authStore.userId,
  label: '',
  account_name: '',
  exchange: 'binance' as Exchange,
  api_mode: 'rest' as APIMode,
  api_key: '',
  secret_key: '',
  ws_key: '',
  ws_private_key: '',
  passphrase: '',
  wallet_address: '',
  permissions: 'read,trade',
  sync_enabled: true,
  use_proxy: false,
  proxy_id: null,
  notes: '',
  sub_account_email: '',
  parent_key_id: null,
})

const vaultStore = useVaultStore()
const keyMismatch = computed(() => vaultStore.keyMismatch)

interface CredCheckItem {
  key: string
  name: string
  status: string
  reason: string
  fix: string
}
interface CredCheckSection {
  mode: APIMode
  title: string
  passed: boolean
  items: CredCheckItem[]
}
interface CredTestReport {
  exchange: string
  supported: boolean
  notice: string
  network: string
  exit_ip: string
  sections: CredCheckSection[]
  push_compare: string
}

const credTesting = ref(false)
const credTestReport = ref<CredTestReport | null>(null)
const credTestedAt = ref('')

const credStatusMeta: Record<string, { label: string; type: 'success' | 'error' | 'warning' | 'default' }> = {
  pass: { label: '通过', type: 'success' },
  fail: { label: '失败', type: 'error' },
  warn: { label: '提醒', type: 'warning' },
  alert: { label: '重要提醒', type: 'error' },
  info: { label: '信息', type: 'default' },
}

function credMeta(status: string) {
  return credStatusMeta[status] || credStatusMeta.info
}

function resetCredTest() {
  credTestReport.value = null
  credTestedAt.value = ''
}

function savedKeyIDForMode(mode: APIMode): number {
  if (!editingKey.value) return 0
  const keys = editingGroupKeys.value.length ? editingGroupKeys.value : [editingKey.value]
  return keys.find((k) => k.api_mode === mode)?.id ?? 0
}

async function handleTestCredentials() {
  const modes = currentFormModes.value
  if (!modes.length) {
    message.warning('请至少勾选一个 API 模式再测试')
    return
  }
  credTesting.value = true
  try {
    const req = new TestCredentialsRequest({
      form: new BindingCreateAPIKeyRequest({
        ...(formData.value as any),
        user_id: authStore.userId,
        exchange: formData.value.exchange as any,
        api_mode: modes[0] as any,
      }),
      modes: modes as any,
      saved_rest_id: savedKeyIDForMode('rest'),
      saved_ws_id: savedKeyIDForMode('websocket'),
    })
    const report = await ExchangeService.TestCredentials(req)
    credTestReport.value = (report as any) || null
    credTestedAt.value = new Date().toLocaleTimeString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
  } catch (e: any) {
    message.error(e?.message || '测试请求失败')
  } finally {
    credTesting.value = false
  }
}

const editingOwnKeyIDs = computed(() => {
  const keys = editingGroupKeys.value.length ? editingGroupKeys.value : (editingKey.value ? [editingKey.value] : [])
  return new Set(keys.map((k) => k.id))
})

const editingHasChildren = computed(() => {
  if (!editingOwnKeyIDs.value.size) return false
  return groupedRows.value.some((row) => {
    const parent = rawParentRow(row)
    return !!parent && parent.keys.some((k) => editingOwnKeyIDs.value.has(k.id))
  })
})

const parentAccountOptions = computed(() => {
  return groupedRows.value
    .filter((row) => row.exchange === formData.value.exchange)
    .filter((row) => !row.keys.some((k) => editingOwnKeyIDs.value.has(k.id)))
    .filter((row) => !rawParentRow(row))
    .map((row) => ({
      label: row.account_name ? `${row.account_name}(${row.label})` : row.label,
      value: row.primary_key.id,
    }))
})

watch(
  () => formData.value.exchange,
  () => {
    const current = formData.value.parent_key_id
    if (current && !parentAccountOptions.value.some((o) => o.value === current)) {
      formData.value.parent_key_id = null
    }
  },
)

const joinTargetRow = computed<APIAccountRow | null>(() => {
  if (editingKey.value) return null
  const name = (formData.value.account_name || '').trim()
  if (!name) return null
  const groupKey = `${formData.value.exchange}::${name.toLowerCase()}`
  return groupedRows.value.find((row) => row.group_key === groupKey) || null
})

const joinTargetKeysText = computed(() => {
  const row = joinTargetRow.value
  if (!row) return ''
  return row.keys
    .map((k) => modeText(k.api_mode, k.exchange, true))
    .join('、')
})

const accountAutoOptions = computed(() => {
  if (editingKey.value) return []
  const input = (formData.value.account_name || '').trim().toLowerCase()
  const seen = new Set<string>()
  const list: { label: string; value: string }[] = []
  for (const row of groupedRows.value) {
    if (row.exchange !== formData.value.exchange) continue
    const value = (row.account_name || row.label || '').trim()
    if (!value || seen.has(value.toLowerCase())) continue
    if (input && !value.toLowerCase().includes(input) && !(row.label || '').toLowerCase().includes(input)) continue
    seen.add(value.toLowerCase())
    const shown = row.label && row.label !== value ? `${value}(${row.label})` : value
    list.push({ label: shown, value })
  }
  return list
})

let joinedGroupKey = ''
let joinSnapshot: {
  label: string
  sub_account_email: string
  parent_key_id: number | null
  use_proxy: boolean
  proxy_id: number | null
} | null = null

function resetJoinState() {
  joinedGroupKey = ''
  joinSnapshot = null
}

function applyJoinState() {
  const row = joinTargetRow.value
  const newKey = row ? row.group_key : ''
  if (newKey === joinedGroupKey) return

  if (joinedGroupKey && joinSnapshot) {
    formData.value.label = joinSnapshot.label
    formData.value.sub_account_email = joinSnapshot.sub_account_email
    formData.value.parent_key_id = joinSnapshot.parent_key_id
    formData.value.use_proxy = joinSnapshot.use_proxy
    formData.value.proxy_id = joinSnapshot.proxy_id
  }
  joinSnapshot = null
  joinedGroupKey = newKey
  if (!row) return

  joinSnapshot = {
    label: formData.value.label,
    sub_account_email: formData.value.sub_account_email || '',
    parent_key_id: formData.value.parent_key_id ?? null,
    use_proxy: formData.value.use_proxy,
    proxy_id: formData.value.proxy_id ?? null,
  }
  formData.value.label = row.label
  formData.value.sub_account_email = row.keys.find((k) => k.sub_account_email)?.sub_account_email || ''
  formData.value.parent_key_id = parentRowOf(row)?.primary_key.id ?? null
  formData.value.use_proxy = row.primary_key.use_proxy
  formData.value.proxy_id = row.primary_key.proxy_id
}

watch(() => joinTargetRow.value?.group_key || '', () => applyJoinState())

function maskedKeyOf(k: APIKey): string {
  return (k.api_mode === 'websocket' ? k.ws_key : k.api_key) || ''
}

const editingDuplicateModes = computed<APIMode[]>(() => {
  if (!editingKey.value) return []
  const count: Record<string, number> = {}
  for (const k of editingGroupKeys.value) count[k.api_mode] = (count[k.api_mode] || 0) + 1
  return (Object.keys(count) as APIMode[]).filter((m) => count[m] > 1)
})

const joinDuplicateText = computed(() => {
  const row = joinTargetRow.value
  if (!row || row.exchange !== 'binance') return ''
  const dup = getSelectedCreateModes().filter((m) => row.keys.some((k) => k.api_mode === m))
  return dup.map((m) => modeText(m, row.exchange, true)).join('、')
})

const editingRESTKey = computed(() => (editingKey.value ? editingGroupKeys.value.find((k) => k.api_mode === 'rest') : undefined))
const editingWSKey = computed(() => (editingKey.value ? editingGroupKeys.value.find((k) => k.api_mode === 'websocket') : undefined))

const proxyOptions = ref<{ label: string; value: number; disabled: boolean; isDefault: boolean }[]>([])

async function loadProxyOptions() {
  try {
    const list = (await ProxyService.List(authStore.userId)) || []
    proxyOptions.value = (list as any[]).map((p) => ({
      label: `${p.label} (${p.host}:${p.port})${p.is_active ? '' : ' [已停用]'}`,
      value: p.id,
      disabled: !p.is_active,
      isDefault: !!p.is_default && !!p.is_active,
    }))
  } catch (e) {
    console.error('加载代理列表失败:', e)
    proxyOptions.value = []
  }
}

watch(
  () => formData.value.use_proxy,
  (on, wasOn) => {
    if (!on || wasOn || formData.value.proxy_id) return
    const preferred = proxyOptions.value.find((o) => o.isDefault) || proxyOptions.value.find((o) => !o.disabled)
    if (preferred) formData.value.proxy_id = preferred.value
  },
)

function getSelectedCreateModes(): APIMode[] {
  const modes = createModes.value.length ? createModes.value : ['rest']
  return Array.from(new Set(modes)) as APIMode[]
}

const currentFormModes = computed<APIMode[]>(() => {
  if (!editingKey.value) {
    return getSelectedCreateModes()
  }
  const modes = editingGroupKeys.value.length
    ? sortModes(editingGroupKeys.value.map((item) => item.api_mode))
    : [formData.value.api_mode]
  return modes
})

const showRESTCredentialFields = computed(() => currentFormModes.value.includes('rest'))
const showWSCredentialFields = computed(() => currentFormModes.value.includes('websocket'))

function hasText(value: string | null | undefined): boolean {
  return !!value && value.trim().length > 0
}

function isPEMPrivateKey(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) return false
  return /^-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+-----END [A-Z ]*PRIVATE KEY-----$/m.test(trimmed)
}

function buildPayloadForMode(mode: APIMode): CreateAPIKeyRequest {
  const payload: CreateAPIKeyRequest = {
    ...formData.value,
    api_mode: mode,
  }

  if (mode === 'rest') {
    payload.ws_key = ''
    payload.ws_private_key = ''
    return payload
  }

  payload.api_key = ''
  payload.secret_key = ''
  return payload
}

const wsPrivateKeyPEMPlaceholder = `-----BEGIN PRIVATE KEY-----
MC4CAQAwBQYDK2VwBCIE...
-----END PRIVATE KEY-----`

function credPlaceholder(saved: string | undefined, addText: string): string {
  if (!editingKey.value) return addText
  if (saved) return `已保存 ${saved},留空则不修改`
  return '留空则不修改'
}

function credAutosize(maxRows: number): false | { minRows: number; maxRows: number } {
  if (!editingKey.value) return false
  return { minRows: 1, maxRows }
}

function validateCredentialInputs(modes: APIMode[], isEdit: boolean): boolean {
  if (modes.includes('rest')) {
    if (!isEdit && !hasText(formData.value.api_key)) {
      message.warning('REST API 请输入 API Key')
      return false
    }
    if (!isEdit && !hasText(formData.value.secret_key) && !hasText(formData.value.wallet_address)) {
      message.warning('REST API 请填写 Secret Key（或钱包地址）')
      return false
    }
  }

  if (modes.includes('websocket')) {
    if (!isEdit && !hasText(formData.value.ws_key)) {
      message.warning('WebSocket API 请输入密钥 Key')
      return false
    }
    if (!isEdit && !hasText(formData.value.ws_private_key) && !hasText(formData.value.wallet_address)) {
      message.warning('WebSocket API 请填写 Private Key（PEM 格式，或钱包地址）')
      return false
    }
    if (hasText(formData.value.ws_private_key) && !isPEMPrivateKey(formData.value.ws_private_key)) {
      message.warning('Private Key 格式错误，请使用 PEM（BEGIN/END PRIVATE KEY）')
      return false
    }
  }

  return true
}

const exchangeOptions = computed(() => {
  return apiStore.exchanges.map(e => ({
    label: e.display_name,
    value: e.name,
    disabled: !e.support_rest && !e.support_ws,
  }))
})

const visibleExchanges = computed(() => {
  const hideEmpty = settingsStore.settings?.hide_empty_exchanges ?? true
  if (!hideEmpty) return apiStore.exchanges
  return apiStore.exchanges.filter(e =>
    apiStore.exchangesWithKeys.has(e.name) ||
    ['binance', 'okx', 'hyperliquid'].includes(e.name)
  )
})

const currentExchangeInfo = computed<ExchangeInfo | undefined>(() => {
  return apiStore.getExchangeInfo(formData.value.exchange)
})

function formatUSD(value: number): string {
  if (!value || value === 0) return '-'
  return value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}

function formatUSDT(value: number): string {
  if (!value || value <= 0) return '-'
  return value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}

function normalizeExchangeDisplay(displayName?: string, fallback?: string): string {
  const source = (displayName || fallback || '').trim()
  if (!source) return '-'
  return source.replace(/\s*[（(].*?[）)]\s*/g, '').trim()
}

function safeNum(value: string | number | null | undefined): number {
  if (typeof value === 'number') return Number.isFinite(value) ? value : 0
  if (!value) return 0
  const parsed = parseFloat(value)
  return Number.isFinite(parsed) ? parsed : 0
}

function getSummaryByRow(row: APIAccountRow): AccountAssetSummary | undefined {
  const preferred = row.primary_key
  const summary = positionStore.getAssetSummary(preferred.id)
  if (summary) return summary

  for (const key of row.keys) {
    const fallbackSummary = positionStore.getAssetSummary(key.id)
    if (fallbackSummary) return fallbackSummary
  }
  return undefined
}

function renderMoneyValue(value: number) {
  if (!value || value <= 0) return '-'
  return h('span', formatUSDT(value))
}

function isLikelyFutures(order: OpenOrder): boolean {
  return (order.leverage || 0) > 0 || !!order.reduce_only || order.position_side !== 'both'
}

function estimateOrderLockedUSDT(order: OpenOrder): number {
  const price = safeNum(order.price) || safeNum(order.avg_price)
  const quantity = safeNum(order.quantity)
  const filled = safeNum(order.filled_qty)
  const remaining = Math.max(quantity - filled, 0)
  if (price > 0 && remaining > 0) {
    return remaining * price
  }
  return 0
}

function buildLockedTooltip(row: APIAccountRow, scope: 'spot' | 'futures' | 'trading') {
  const primaryID = row.primary_key.id
  const lockingOrders = positionStore.openOrders.filter((order) => !order.is_algo)
  let allOrders = lockingOrders.filter((order) => order.api_key_id === primaryID)
  if (!allOrders.length) {
    for (const key of row.keys) {
      allOrders = lockingOrders.filter((order) => order.api_key_id === key.id)
      if (allOrders.length) break
    }
  }
  let orders = allOrders

  if (scope === 'spot') {
    orders = allOrders.filter((order) => !isLikelyFutures(order))
  } else if (scope === 'futures') {
    orders = allOrders.filter((order) => isLikelyFutures(order))
  }

  if (!orders.length) {
    return h('div', { style: 'font-size: 12px' }, '暂无挂单占用明细')
  }

  const estimateTotal = orders.reduce((sum, order) => sum + estimateOrderLockedUSDT(order), 0)
  return h('div', { style: 'font-size: 12px; line-height: 1.7; max-width: 320px' }, [
    h('div', `挂单数量: ${orders.length}`),
    h('div', `估算占用: ${formatUSDT(estimateTotal)}`),
    ...orders.slice(0, 5).map((order) => {
      const remaining = Math.max(safeNum(order.quantity) - safeNum(order.filled_qty), 0)
      return h('div', `${order.symbol} · ${order.side.toUpperCase()} · 剩余 ${remaining.toFixed(4)}`)
    }),
    orders.length > 5 ? h('div', { style: 'opacity: 0.85' }, `... 另有 ${orders.length - 5} 条`) : null,
  ])
}

function rowPositions(row: APIAccountRow): Position[] {
  const ids = new Set(row.keys.map((k) => k.id))
  return positionStore.positions.filter((p) => ids.has(p.api_key_id) && safeNum(p.size) !== 0)
}

function buildPositionTooltip(row: APIAccountRow) {
  const list = rowPositions(row)
  if (!list.length) {
    return h('div', { style: 'font-size: 12px' }, '暂无持仓明细')
  }
  return h('div', { style: 'font-size: 12px; line-height: 1.7; max-width: 380px' }, [
    h('div', `持仓 ${list.length} 个 · 名义价值 = |数量 × 标记价格|,不计入总资产`),
    ...list.slice(0, 8).map((p) => {
      const notional = Math.abs(safeNum(p.notional)) || Math.abs(safeNum(p.size)) * safeNum(p.mark_price)
      const pnl = safeNum(p.unrealized_pnl)
      const leverage = p.leverage > 0 ? p.leverage : 0
      const marginText = leverage > 0 ? ` · 保证金≈${formatUSDT(notional / leverage)}` : ''
      const sideText = String(p.side).toUpperCase()
      return h(
        'div',
        `${p.symbol} · ${sideText} · ${Math.abs(safeNum(p.size))} · 名义 ${formatUSDT(notional)} · 盈亏 ${pnl >= 0 ? '+' : ''}${formatUSDT(pnl)}` +
          (leverage > 0 ? ` · ${leverage}x` : '') +
          marginText,
      )
    }),
    list.length > 8 ? h('div', { style: 'opacity: 0.85' }, `... 另有 ${list.length - 8} 个`) : null,
  ])
}

function renderPositionValue(row: APIAccountRow, value: number) {
  if (!value || value <= 0) {
    return renderMoneyValue(0)
  }
  return h(NTooltip, { trigger: 'hover', style: 'max-width: 400px' }, {
    trigger: () => renderMoneyValue(value),
    default: () => buildPositionTooltip(row),
  })
}

function renderLockedValue(row: APIAccountRow, value: number, scope: 'spot' | 'futures' | 'trading') {
  if (!value || value <= 0) {
    return renderMoneyValue(0)
  }
  return h(NTooltip, { trigger: 'hover', style: 'max-width: 340px' }, {
    trigger: () => renderMoneyValue(value),
    default: () => buildLockedTooltip(row, scope),
  })
}

function getRowModes(row: APIAccountRow): APIMode[] {
  if (row.modes?.length) return row.modes
  return [row.api_mode]
}

function getValidationState(row: APIAccountRow) {
  const states = row.key_ids
    .map((id) => apiStore.validationStatus[id])
    .filter((state) => !!state)

  if (!states.length) return null
  if (states.some((state) => state?.loading)) {
    return { valid: null as boolean | null, loading: true, message: '验证中...', suggestion: '' }
  }
  if (states.some((state) => state?.valid === false)) {
    const failed = states.find((state) => state?.valid === false)!
    return { valid: false, loading: false, message: failed.message, suggestion: failed.suggestion }
  }
  const ok = states.find((state) => state?.valid === true)
  if (ok) {
    return { valid: true, loading: false, message: ok.message, suggestion: ok.suggestion }
  }
  return null
}

async function validateGroup(row: APIAccountRow) {
  for (const id of row.key_ids) {
    await validateAPIKey(id)
  }
  const name = row.account_name || row.label
  const state = getValidationState(row)
  if (state?.valid === true) {
    message.success(`${name}:验证通过`)
  } else if (state?.valid === false) {
    const tip = state.suggestion ? `(${state.suggestion})` : ''
    message.error(`${name}:验证未通过 —— ${state.message}${tip}。详细结果见「日志 → 运行日志」`, { duration: 10000, closable: true })
  }
}

const showRateLimit = ref(false)
const rateLimitKeyID = ref(0)
const rateLimitAccount = ref('')

function openRateLimit(row: APIAccountRow) {
  const activeKeys = row.keys.filter((k) => k.is_active)
  if (!activeKeys.length) {
    message.warning('这个账户没有启用中的 Key')
    return
  }
  const key = [...activeKeys].sort((a, b) => modeRank(a.api_mode) - modeRank(b.api_mode) || a.id - b.id)[0]
  rateLimitKeyID.value = key.id
  rateLimitAccount.value = row.account_name || row.label
  showRateLimit.value = true
}

const uidLoading = ref<Record<string, boolean>>({})

function supportsUIDQuery(row: APIAccountRow): boolean {
  return row.exchange === 'binance'
}

function rowAccountUID(row: APIAccountRow): { uid: string; at: string } {
  for (const k of row.keys) {
    if (k.account_uid) return { uid: k.account_uid, at: k.account_uid_at || '' }
  }
  return { uid: '', at: '' }
}

async function queryAccountUID(row: APIAccountRow) {
  if (uidLoading.value[row.group_key]) return
  const accountName = row.account_name || row.label
  uidLoading.value = { ...uidLoading.value, [row.group_key]: true }
  try {
    const r = await ExchangeService.QueryAccountUID(authStore.userId, row.primary_key.id)
    if (!r) {
      message.error('查询 UID 没有返回结果')
      return
    }
    if (!r.supported) {
      message.info(r.message || '这个交易所暂不支持查询 UID')
      return
    }
    if (!r.ok) {
      const text = r.suggestion ? `${r.message}；${r.suggestion}` : r.message
      message.error(text || '查询 UID 失败', { duration: 8000, closable: true })
      logStore.addLog('error', 'api', `查询 UID 失败: ${accountName}`, text)
      return
    }
    const updated = new Set(r.updated_key_ids || [])
    const nowText = new Date().toISOString()
    for (const k of apiStore.apiKeys) {
      if (updated.has(k.id)) {
        k.account_uid = r.uid
        k.account_uid_at = nowText
      }
    }
    if (r.message) {
      message.warning(`${accountName} 的 UID:${r.uid}。${r.message}`, { duration: 8000, closable: true })
    } else {
      message.success(`${accountName} 的 UID:${r.uid}`)
    }
    logStore.addLog(r.message ? 'warning' : 'success', 'api', `查询 UID: ${accountName} → ${r.uid}`, r.message || undefined)
  } catch (e: any) {
    const text = e?.message || '查询 UID 请求失败'
    message.error(text)
    logStore.addLog('error', 'api', `查询 UID 失败: ${accountName}`, text)
  } finally {
    const next = { ...uidLoading.value }
    delete next[row.group_key]
    uidLoading.value = next
  }
}

function renderAccountNameCell(row: APIAccountRow) {
  const name = h('div', { class: 'account-name-text', title: row.account_name || '' }, row.account_name || '-')
  if (!supportsUIDQuery(row)) return name

  const { uid, at } = rowAccountUID(row)
  const loading = !!uidLoading.value[row.group_key]
  const button = h(NTooltip, { trigger: 'hover' }, {
    trigger: () => h(NButton, {
      text: true,
      size: 'tiny',
      type: 'primary',
      loading,
      onClick: (e: MouseEvent) => {
        e.stopPropagation()
        queryAccountUID(row)
      },
    }, { default: () => (uid ? '刷新' : '查询 UID') }),
    default: () => '用这个账户的 Key 向币安查询账号 UID(只需"允许读取"权限)',
  })
  if (!uid) return h('div', [name, h('div', { class: 'account-uid-line' }, [button])])

  const atText = at ? formatBeijing(at) : ''
  const uidText = h(NTooltip, { trigger: 'hover' }, {
    trigger: () => h('span', { class: 'account-uid-text' }, `UID ${uid}`),
    default: () => (atText ? `币安 UID,上次查询:北京时间 ${atText}` : '币安 UID'),
  })
  return h('div', [name, h('div', { class: 'account-uid-line' }, [uidText, button])])
}

function validationColumn(): DataTableColumns<APIAccountRow>[number] {
  return {
    title: '验',
    key: 'validation',
    width: 30,
    align: 'center',
    render: (row: APIAccountRow) => {
      const status = getValidationState(row)
      if (!status) {
        return h(NTooltip, { trigger: 'hover' }, {
          trigger: () => h(NIcon, {
            component: HelpCircleOutline,
            size: 16,
            style: 'color: #999; cursor: pointer',
            onClick: () => validateGroup(row),
          }),
          default: () => '点击验证 API Key 有效性',
        })
      }
      if (status.loading) {
        return h(NIcon, {
          component: RefreshOutline,
          size: 16,
          style: 'color: #2080f0; animation: spin 1s linear infinite',
        })
      }
      if (status.valid) {
        return h(NTooltip, { trigger: 'hover' }, {
          trigger: () => h(NIcon, {
            component: CheckmarkCircleOutline,
            size: 16,
            style: 'color: #18a058; cursor: pointer',
            onClick: () => validateGroup(row),
          }),
          default: () => status.message,
        })
      }
      return h(NTooltip, { trigger: 'hover', style: 'max-width: 320px' }, {
        trigger: () => h(NIcon, {
          component: CloseCircleOutline,
          size: 16,
          style: 'color: #d03050; cursor: pointer',
          onClick: () => validateGroup(row),
        }),
        default: () => h('div', [
          h('div', { style: 'font-weight: 600; margin-bottom: 4px' }, status.message),
          status.suggestion ? h('div', { style: 'font-size: 12px; color: #aaa' }, status.suggestion) : null,
        ]),
      })
    },
  }
}

function statusColumn(): DataTableColumns<APIAccountRow>[number] {
  return {
    title: '状态',
    key: 'is_active',
    width: 90,
    align: 'center',
    render: (row: APIAccountRow) => h('div', { style: 'display:flex;flex-direction:column;align-items:center;gap:2px' }, [
      statusSwitch(row),
      rowSyncOff(row)
        ? h(NTag, {
          size: 'tiny',
          type: 'warning',
          bordered: false,
          style: 'cursor:pointer',
          title: '这个账户的 Key 都关了后台同步,本软件不查它的余额、持仓、委托。点这里打开编辑,把「后台同步」打开后点「更新」',
          onClick: () => openEdit(row),
        }, { default: () => '同步关闭' })
        : null,
    ]),
  }
}

function statusSwitch(row: APIAccountRow) {
  return h(NPopconfirm, {
      onPositiveClick: () => handleToggle(row),
      positiveText: row.is_active ? '禁用' : '启用',
      negativeText: '取消',
    }, {
      trigger: () => h('span', { style: 'display:inline-flex;align-items:center;gap:4px;cursor:pointer;font-size:12px' }, [
        h(NSwitch, {
          size: 'small',
          value: row.is_active,
          loading: togglingRowKey.value === row.group_key,
          disabled: !!togglingRowKey.value && togglingRowKey.value !== row.group_key,
        }),
        h('span', { style: row.is_active ? 'color:#18a058' : 'color:#999' }, row.is_active ? '启用' : '禁用'),
      ]),
      default: () => row.is_active
        ? '禁用后,这个账户不再同步余额 / 持仓 / 委托,断开推送连接,交易等页面不再显示它。确定禁用?'
        : '启用后恢复同步和推送连接。确定启用?',
    })
}

const ACTION_BTN_STYLE = 'padding: 0 6px'

function actionColumn(): DataTableColumns<APIAccountRow>[number] {
  return {
    title: '操作',
    key: 'actions',
    width: 260,
    align: 'center',
    fixed: 'right',
    render: (row: APIAccountRow) => {
      const status = getValidationState(row)
      const validating = status?.loading
      return h(NSpace, { size: 2, align: 'center', justify: 'center', wrap: false }, {
        default: () => [
          h(NTooltip, { trigger: 'hover' }, {
            trigger: () => h(NButton, {
              size: 'small',
              style: ACTION_BTN_STYLE,
              type: 'info',
              quaternary: true,
              loading: validating,
              onClick: () => validateGroup(row),
            }, { default: () => '验证' }),
            default: () => '测试 API Key 是否有效',
          }),
          h(NButton, {
            size: 'small',
              style: ACTION_BTN_STYLE,
            quaternary: true,
            onClick: () => openEdit(row),
          }, { default: () => '编辑' }),
          h(NTooltip, { trigger: 'hover' }, {
            trigger: () => h(NButton, {
              size: 'small',
              style: ACTION_BTN_STYLE,
              quaternary: true,
              type: 'primary',
              onClick: () => openCreateForAccount(row),
            }, { default: () => '加 Key' }),
            default: () => '给这个账号再添加一把 Key(如再加一把 Ed25519 Key)',
          }),
          row.exchange === 'binance'
            ? h(NTooltip, { trigger: 'hover' }, {
                trigger: () => h(NButton, {
                  size: 'small',
              style: ACTION_BTN_STYLE,
                  quaternary: true,
                  onClick: () => openRateLimit(row),
                }, { default: () => '限频' }),
                default: () => '查这个账户当前的接口权重和下单上限',
              })
            : null,
          h(NPopconfirm, {
            onPositiveClick: () => handleDelete(row),
          }, {
            trigger: () => h(NButton, {
              size: 'small',
              style: ACTION_BTN_STYLE,
              quaternary: true,
              type: 'error',
            }, { default: () => '删除' }),
            default: () => `确定删除「${row.label}」？`,
          }),
        ],
      })
    },
  }
}

function metaColumns(showExchange: boolean): DataTableColumns<APIAccountRow> {
  const meta: DataTableColumns<APIAccountRow> = [
    {
      type: 'selection',
      width: 40,
      align: 'center',
    },
    {
      title: '显示名',
      key: 'label',
      width: 130,
      ellipsis: { tooltip: true },
      align: 'center',
      render: (row: APIAccountRow) => {
        if (!row.children || !row.children.length) return row.label
        return h('span', [row.label, h('span', { class: 'sub-count' }, ` (${row.children.length} 子)`)])
      },
    },
    {
      title: '账号',
      key: 'account_name',
      width: 150,
      align: 'center',
      render: (row: APIAccountRow) => renderAccountNameCell(row),
    },
  ]

  if (showExchange) {
    meta.push({
      title: '交易所',
      key: 'exchange',
      width: 90,
      align: 'center',
      render: (row: APIAccountRow) => {
        const exchangeInfo = apiStore.getExchangeInfo(row.exchange)
        return normalizeExchangeDisplay(exchangeInfo?.display_name, row.exchange)
      },
    })
  }

  meta.push(
    {
      title: '模式',
      key: 'api_mode',
      width: 150,
      align: 'center',
      render: (row: APIAccountRow) => {
        const sortedKeys = [...row.keys].sort((a, b) => modeRank(a.api_mode) - modeRank(b.api_mode))
        return h(NSpace, { size: 4, wrap: true, justify: 'center' }, {
          default: () => sortedKeys.map((k) => {
            const text = modeText(k.api_mode, k.exchange, true)
            const tagType: 'success' | 'info' = k.api_mode === 'rest' ? 'success' : 'info'
            return h(NTag, {
              size: 'small',
              type: tagType,
              bordered: false,
              title: `ID ${k.id} · Key ${maskedKeyOf(k) || '未保存'}`,
            }, { default: () => text })
          }),
        })
      },
    },
  )

  return meta
}

function allAssetColumns(): DataTableColumns<APIAccountRow> {
  return [
    {
      title: '交易账户',
      key: 'trading_usd',
      width: 120,
      align: 'center',
      render: (row: APIAccountRow) => {
        const summary = getSummaryByRow(row)
        if (!summary || summary.trading_usd <= 0) {
          return renderMoneyValue(0)
        }
        return h(NTooltip, { trigger: 'hover', style: 'max-width: 260px' }, {
          trigger: () => renderMoneyValue(summary.trading_usd),
          default: () => h('div', { style: 'font-size: 12px; line-height: 1.7' }, [
            h('div', `可用: ${formatUSDT(summary.trading_available_usd)}`),
            h('div', `占用: ${formatUSDT(summary.trading_locked_usd)}`),
            h('div', `持有: ${formatUSDT(summary.trading_holding_usd)}`),
          ]),
        })
      },
    },
    {
      title: '资金账户',
      key: 'funding_usd',
      width: 112,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.funding_usd || 0),
    },
    {
      title: '账号总资产',
      key: 'total_usd',
      width: 124,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.total_usd || 0),
    },
  ]
}

function binanceAssetColumns(): DataTableColumns<APIAccountRow> {
  return [
    {
      title: '合约可用',
      key: 'futures_available_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.futures_available_usd || 0),
    },
    {
      title: '合约占用',
      key: 'futures_locked_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderLockedValue(row, getSummaryByRow(row)?.futures_locked_usd || 0, 'futures'),
    },
    {
      title: '合约持仓',
      key: 'futures_notional_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderPositionValue(row, getSummaryByRow(row)?.futures_notional_usd || 0),
    },
    {
      title: '现货可用',
      key: 'spot_available_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.spot_available_usd || 0),
    },
    {
      title: '现货占用',
      key: 'spot_locked_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderLockedValue(row, getSummaryByRow(row)?.spot_locked_usd || 0, 'spot'),
    },
    {
      title: '现货持有',
      key: 'spot_holding_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.spot_holding_usd || 0),
    },
    {
      title: '资金账户',
      key: 'funding_usd',
      width: 112,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.funding_usd || 0),
    },
    {
      title: '账号总资产',
      key: 'total_usd',
      width: 124,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.total_usd || 0),
    },
  ]
}

function okxAssetColumns(): DataTableColumns<APIAccountRow> {
  return [
    {
      title: '交易可用',
      key: 'trading_available_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.trading_available_usd || 0),
    },
    {
      title: '交易占用',
      key: 'trading_locked_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderLockedValue(row, getSummaryByRow(row)?.trading_locked_usd || 0, 'trading'),
    },
    {
      title: '交易持有',
      key: 'trading_holding_usd',
      width: 108,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.trading_holding_usd || 0),
    },
    {
      title: '资金账户',
      key: 'funding_usd',
      width: 112,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.funding_usd || 0),
    },
    {
      title: '账号总资产',
      key: 'total_usd',
      width: 124,
      align: 'center',
      render: (row: APIAccountRow) => renderMoneyValue(getSummaryByRow(row)?.total_usd || 0),
    },
  ]
}

type AssetTabMode = 'all' | 'binance' | 'okx'

function resolveAssetTabMode(tabName: string): AssetTabMode {
  if (tabName === 'binance') return 'binance'
  if (tabName === 'okx') return 'okx'
  return 'all'
}

function columnsForTab(tabName: string): DataTableColumns<APIAccountRow> {
  const mode = resolveAssetTabMode(tabName)
  const result: DataTableColumns<APIAccountRow> = [...metaColumns(tabName === 'all')]

  if (mode === 'binance') {
    result.push(...binanceAssetColumns())
  } else if (mode === 'okx') {
    result.push(...okxAssetColumns())
  } else {
    result.push(...allAssetColumns())
  }

  result.push(validationColumn(), statusColumn(), actionColumn())
  return result
}

function scrollXForTab(tabName: string): number {
  const mode = resolveAssetTabMode(tabName)
  if (mode === 'binance') return 1813
  if (mode === 'okx') return 1463
  return 1243
}

function openCreate() {
  if (keyMismatch.value) {
    message.error('当前密码与已有 API 密钥不匹配,不能新增 Key;请重新打开软件输入正确密码')
    return
  }
  editingKey.value = null
  editingGroupKeys.value = []
  editingRow.value = null
  createModes.value = ['rest']
  formData.value = {
    user_id: authStore.userId,
    label: '',
    account_name: '',
    exchange: 'binance',
    api_mode: 'rest',
    api_key: '',
    secret_key: '',
    ws_key: '',
    ws_private_key: '',
    passphrase: '',
    wallet_address: '',
    permissions: 'read,trade',
    sync_enabled: true,
    use_proxy: false,
    proxy_id: null,
    notes: '',
    sub_account_email: '',
    parent_key_id: null,
  }
  resetJoinState()
  resetCredTest()
  loadProxyOptions()
  showModal.value = true
}

function openCreateForAccount(row: APIAccountRow) {
  openCreate()
  if (!showModal.value) return
  formData.value.exchange = row.exchange
  formData.value.account_name = row.account_name || row.label
  applyJoinState()
}

function canDeleteSingleRecord(k: APIKey): boolean {
  if (!k.is_active) return true
  return editingDuplicateModes.value.includes(k.api_mode)
}

function confirmDeleteDisabledRecord(k: APIKey) {
  if (!canDeleteSingleRecord(k)) return
  dialog.warning({
    title: '删除这条记录',
    content: `删除本软件里的记录 ID ${k.id}(${modeText(k.api_mode, k.exchange)} · Key ${maskedKeyOf(k) || '未保存'})?只删本软件里的这条记录,不会去币安删除 Key;同一账户的其它记录不受影响。弹窗里没保存的修改会丢弃。删除后不能撤销。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      void deleteDisabledRecord(k)
    },
  })
}

async function deleteDisabledRecord(k: APIKey) {
  const remainingIds = (editingRow.value?.keys || []).filter((x) => x.id !== k.id).map((x) => x.id)
  try {
    await apiStore.deleteAPIKey(k.id)
    message.success(`已删除记录 ID ${k.id}`)
  } catch (e: any) {
    message.error(e?.message || '删除失败')
    return
  }
  showModal.value = false
  const row = groupedRows.value.find((r) => remainingIds.some((id) => r.key_ids.includes(id)))
  if (!row) return
  await nextTick()
  openEdit(row)
}

function openEdit(row: APIAccountRow) {
  if (keyMismatch.value) {
    message.error('当前密码与已有 API 密钥不匹配,不能编辑 Key;请重新打开软件输入正确密码')
    return
  }
  const editKeys = row.keys
  const preferred = [...editKeys].sort((a, b) => modeRank(a.api_mode) - modeRank(b.api_mode))[0] || row.primary_key
  resetJoinState()
  editingRow.value = row
  editingKey.value = preferred
  editingGroupKeys.value = editKeys
  createModes.value = [preferred.api_mode]
  formData.value = {
    user_id: authStore.userId,
    label: preferred.label,
    account_name: preferred.account_name || '',
    exchange: preferred.exchange,
    api_mode: preferred.api_mode,
    api_key: '',
    secret_key: '',
    ws_key: '',
    ws_private_key: '',
    passphrase: '',
    wallet_address: preferred.wallet_address,
    permissions: preferred.permissions,
    sync_enabled: preferred.sync_enabled ?? true,
    use_proxy: preferred.use_proxy,
    proxy_id: preferred.proxy_id,
    notes: preferred.notes,
    sub_account_email: row.keys.find((k) => k.sub_account_email)?.sub_account_email || preferred.sub_account_email || '',
    parent_key_id: parentRowOf(row)?.primary_key.id ?? null,
  }
  resetCredTest()
  loadProxyOptions()
  showModal.value = true
}

async function handleSubmit() {
  const accountName = (formData.value.account_name || '').trim()
  if (!editingKey.value && formData.value.exchange === 'binance' && !accountName) {
    message.warning('请填写账号(同一账号的多把 Key 填一样,建议填币安登录邮箱)')
    return
  }
  if (!(formData.value.label || '').trim()) {
    if (!accountName) {
      message.warning('请填写显示名或账号')
      return
    }
    formData.value.label = accountName
  }

  try {
    if (editingKey.value) {
      const targetKeys = editingGroupKeys.value.length ? editingGroupKeys.value : (editingKey.value ? [editingKey.value] : [])
      const targetModes = sortModes(targetKeys.map((item) => item.api_mode))
      if (!validateCredentialInputs(targetModes, true)) {
        return
      }
      const credentialChangedIDs: number[] = []
      for (const key of targetKeys) {
        const payload = buildPayloadForMode(key.api_mode)
        if (payloadChangesCredentials(payload)) credentialChangedIDs.push(key.id)
        await apiStore.updateAPIKey(key.id, payload, false)
      }
      await apiStore.refreshSyncStates()
      for (const id of credentialChangedIDs) {
        apiStore.clearValidationStatus(id)
      }
      message.success(credentialChangedIDs.length
        ? '更新成功。换了密钥的记录未自动验证,需要时请点「验证」'
        : '更新成功')
    } else {
      const modes = getSelectedCreateModes()
      if (!modes.length) {
        message.warning('请至少选择一个 API 模式')
        return
      }
      if (!validateCredentialInputs(modes, false)) {
        return
      }

      if (joinTargetRow.value) {
        formData.value.account_name = joinTargetRow.value.account_name || joinTargetRow.value.label
      }

      const createdIDs: number[] = []
      for (const mode of modes) {
        const payload = buildPayloadForMode(mode)
        const result = await apiStore.createAPIKey(payload)
        if (result && (result as any).id) {
          createdIDs.push((result as any).id)
        }
      }

      message.success(`添加成功（${modes.map(m => m === 'rest' ? 'REST' : 'WS').join(' + ')}），正在验证 API Key...`)
      for (const id of createdIDs) {
        validateAfterCreate(id)
      }
    }
    showModal.value = false
    editingGroupKeys.value = []
  } catch (e: any) {
    message.error(e?.message || '操作失败')
  }
}

function payloadChangesCredentials(payload: CreateAPIKeyRequest): boolean {
  return hasText(payload.api_key) || hasText(payload.secret_key) || hasText(payload.ws_key)
    || hasText(payload.ws_private_key) || hasText(payload.passphrase)
}

async function handleDelete(row: APIAccountRow) {
  try {
    for (const key of row.keys) {
      await apiStore.deleteAPIKey(key.id, false)
    }
    message.success('删除成功')
  } catch (e: any) {
    message.error(e?.message || '删除失败')
  } finally {
    await apiStore.refreshSyncStates()
  }
}

const togglingRowKey = ref('')

async function handleToggle(row: APIAccountRow) {
  if (togglingRowKey.value) return
  togglingRowKey.value = row.group_key
  try {
    for (const key of row.keys) {
      if (key.is_active === row.is_active) {
        await apiStore.toggleAPIKey(key.id, false)
      }
    }
    await apiStore.refreshSyncStates()
  } finally {
    togglingRowKey.value = ''
  }
}

function getFilteredKeys(exchange?: string) {
  return getFilteredRows(exchange)
}

function getFilteredTotal(exchange?: string): number {
  const rows = getFilteredRows(exchange)
  let total = 0
  for (const row of rows) {
    const summary = getSummaryByRow(row)
    if (summary) total += summary.total_usd
  }
  return total
}

type SummaryMetric =
  | 'trading_usd'
  | 'funding_usd'
  | 'total_usd'
  | 'futures_available_usd'
  | 'futures_locked_usd'
  | 'futures_position_usd'
  | 'futures_notional_usd'
  | 'spot_available_usd'
  | 'spot_locked_usd'
  | 'spot_holding_usd'
  | 'trading_available_usd'
  | 'trading_locked_usd'
  | 'trading_holding_usd'

function sumSummaryMetric(rows: APIAccountRow[], metric: SummaryMetric): number {
  return rows.reduce((sum, row) => {
    const summary = getSummaryByRow(row)
    if (!summary) return sum
    const value = summary[metric]
    return sum + (typeof value === 'number' ? value : 0)
  }, 0)
}

type SummaryItem = { key: SummaryMetric; label: string }

function getSummaryItemsByTab(tabName: string): SummaryItem[] {
  const mode = resolveAssetTabMode(tabName)
  if (mode === 'binance') {
    return [
      { key: 'futures_available_usd', label: '合约可用' },
      { key: 'futures_locked_usd', label: '合约占用' },
      { key: 'futures_notional_usd', label: '合约持仓(名义)' },
      { key: 'spot_available_usd', label: '现货可用' },
      { key: 'spot_locked_usd', label: '现货占用' },
      { key: 'spot_holding_usd', label: '现货持有' },
      { key: 'funding_usd', label: '资金账户' },
      { key: 'total_usd', label: '账号总资产' },
    ]
  }
  if (mode === 'okx') {
    return [
      { key: 'trading_available_usd', label: '交易可用' },
      { key: 'trading_locked_usd', label: '交易占用' },
      { key: 'trading_holding_usd', label: '交易持有' },
      { key: 'funding_usd', label: '资金账户' },
      { key: 'total_usd', label: '账号总资产' },
    ]
  }
  return [
    { key: 'trading_usd', label: '交易账户' },
    { key: 'funding_usd', label: '资金账户' },
    { key: 'total_usd', label: '账号总资产' },
  ]
}

function getSummaryItemsByExchange(exchange?: string): SummaryItem[] {
  if (!exchange || exchange === 'all') {
    return getSummaryItemsByTab('all')
  }
  return getSummaryItemsByTab(exchange)
}

onMounted(async () => {
  await apiStore.loadExchanges()
  if (authStore.userId) {
    positionStore.registerEventListeners()
    await positionStore.loadCachedAssetData(authStore.userId)
    await apiStore.loadAPIKeys(authStore.userId)
    await settingsStore.loadSettings(authStore.userId)
  }
})

watch(groupedRows, () => {
  const valid = new Set(groupedRows.value.map((row) => row.id))
  checkedRowKeys.value = checkedRowKeys.value.filter((id) => valid.has(id))
})
</script>

<template>
  <div class="api-management">
    <NCard>
      <template #header>
        <NSpace align="center" justify="space-between" style="width: 100%">
          <span>API 密钥管理</span>
          <NSpace>
            <NButton
              v-if="checkedRowKeys.length > 0"
              type="warning"
              size="small"
              @click="batchWithdraw"
            >
              <template #icon>
                <NIcon :component="WalletOutline" />
              </template>
              批量提币 ({{ checkedRowKeys.length }})
            </NButton>
            <NButton
              v-if="checkedRowKeys.length > 0"
              type="info"
              size="small"
              @click="batchTransfer"
            >
              <template #icon>
                <NIcon :component="SwapHorizontalOutline" />
              </template>
              批量划转 ({{ checkedRowKeys.length }})
            </NButton>
            <NTooltip>
              <template #trigger>
                <NButton size="small" :loading="refreshingAll" :disabled="refreshCooldownLeft > 0" @click="refreshAllData(false)">
                  <template #icon>
                    <NIcon :component="RefreshOutline" />
                  </template>
                  刷新数据<template v-if="refreshCooldownLeft > 0"> ({{ refreshCooldownLeft }}s)</template><template v-else-if="lastManualRefresh"> · {{ lastManualRefresh }}</template>
                </NButton>
              </template>
              <div>立即刷新所有 API 的余额和持仓;推送在线的账户不再重查挂单(挂单随推送实时更新),推送不在线的账户全量刷新。</div>
              <div>要连挂单一起重查,用右边下拉里的「完整刷新」。刷完 30 秒内不能再刷。</div>
              <div>平时:只有 REST 的账户按设置的间隔自动刷新;</div>
              <div>WS 在线的账户合约数据随推送更新,现货 / 资金余额约每 5 分钟对账刷新一次。</div>
              <div>划转、提币成功后会自动刷新一次。</div>
            </NTooltip>
            <NDropdown trigger="click" :options="refreshMenuOptions" :disabled="refreshingAll || refreshCooldownLeft > 0" @select="onRefreshMenuSelect">
              <NButton size="small" :disabled="refreshingAll || refreshCooldownLeft > 0" style="padding: 0 6px">▾</NButton>
            </NDropdown>
            <NButton type="primary" @click="openCreate">
              <template #icon>
                <NIcon :component="AddOutline" />
              </template>
              添加 API Key
            </NButton>
          </NSpace>
        </NSpace>
      </template>

      <NTabs v-model:value="activeTab" type="line">
        <NTabPane name="all" tab="全部">
          <NDataTable
            :columns="columnsForTab('all')"
            :data="getTableRows()"
            :cascade="false"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="scrollXForTab('all')"
            :row-key="(row: APIAccountRow) => row.id"
            v-model:checked-row-keys="checkedRowKeys"
            :row-props="rowProps"
          >
            <template #empty>
              <NEmpty description="还没有添加 API Key">
                <template #extra>
                  <NButton size="small" type="primary" @click="openCreate">立即添加</NButton>
                </template>
              </NEmpty>
            </template>
          </NDataTable>
          <div v-if="getFilteredTotal() > 0" class="asset-summary-bar">
            <span v-for="item in getSummaryItemsByExchange()" :key="`all-${item.key}`">
              {{ item.label }}合计: <strong>{{ formatUSD(sumSummaryMetric(getFilteredKeys(), item.key)) }}</strong>
            </span>
            <span v-if="positionStore.totalUnrealizedPnl !== 0" :class="positionStore.totalUnrealizedPnl >= 0 ? 'pnl-positive' : 'pnl-negative'">
              未实现盈亏 {{ positionStore.totalUnrealizedPnl >= 0 ? '+' : '' }}{{ formatUSD(positionStore.totalUnrealizedPnl) }}
            </span>
          </div>
        </NTabPane>

        <NTabPane
          v-for="ex in visibleExchanges"
          :key="ex.name"
          :name="ex.name"
          :tab="normalizeExchangeDisplay(ex.display_name, ex.name)"
        >
          <NDataTable
            :columns="columnsForTab(ex.name)"
            :data="getTableRows(ex.name)"
            :cascade="false"
            :bordered="false"
            :single-line="false"
            size="small"
            :scroll-x="scrollXForTab(ex.name)"
            :row-key="(row: APIAccountRow) => row.id"
            v-model:checked-row-keys="checkedRowKeys"
            :row-props="rowProps"
          >
            <template #empty>
              <NEmpty :description="`暂无 ${normalizeExchangeDisplay(ex.display_name, ex.name)} 的 API Key`">
                <template #extra>
                  <NButton size="small" type="primary" @click="openCreate">添加</NButton>
                </template>
              </NEmpty>
            </template>
          </NDataTable>
          <div v-if="getFilteredTotal(ex.name) > 0" class="asset-summary-bar">
            <span>{{ normalizeExchangeDisplay(ex.display_name, ex.name) }}</span>
            <span v-for="item in getSummaryItemsByExchange(ex.name)" :key="`${ex.name}-${item.key}`">
              {{ item.label }}合计: <strong>{{ formatUSD(sumSummaryMetric(getFilteredKeys(ex.name), item.key)) }}</strong>
            </span>
          </div>
        </NTabPane>
      </NTabs>
    </NCard>

    <NModal
      v-model:show="showModal"
      :title="editingKey ? '编辑 API Key' : '添加 API Key'"
      preset="card"
      style="width: min(760px, 96vw)"
      :content-style="{ maxHeight: '72vh', overflowY: 'auto' }"
      :mask-closable="false"
    >
      <NForm class="api-edit-form" label-placement="left" label-width="96" :show-feedback="false">
        <div class="form-grid-2">
          <NFormItem label="显示名">
            <NInput
              v-model:value="formData.label"
              :disabled="!!joinTargetRow"
              :placeholder="joinTargetRow ? '跟随已有账号' : '例如:谁的号;不填 = 用账号'"
            />
          </NFormItem>

          <NFormItem label="账号" :required="!editingKey && formData.exchange === 'binance'">
            <NInput
              v-if="editingKey"
              v-model:value="formData.account_name"
              placeholder="同一账号的多把 Key 填一样"
            />
            <NAutoComplete
              v-else
              v-model:value="formData.account_name"
              :options="accountAutoOptions"
              :get-show="() => accountAutoOptions.length > 0 && !joinTargetRow"
              placeholder="选已有账号,或输入新账号(建议填登录邮箱)"
            />
          </NFormItem>

          <NFormItem label="交易所" required>
            <NSelect
              v-model:value="formData.exchange"
              :options="exchangeOptions"
              :disabled="!!editingKey"
            />
          </NFormItem>

          <NFormItem v-if="editingKey" label="API 模式" class="edit-modes-item">
            <NSpace vertical :size="4">
              <NSpace v-for="k in editingGroupKeys" :key="`edit-key-${k.id}`" :size="6" align="center" :wrap="false">
                <NTag :type="k.api_mode === 'rest' ? 'success' : 'info'" size="small" bordered>
                  {{ modeText(k.api_mode, k.exchange) }}
                </NTag>
                <span class="edit-key-ident">ID {{ k.id }} · Key {{ maskedKeyOf(k) || '未保存' }}<template v-if="!k.is_active"> · 已禁用</template></span>
                <NButton v-if="canDeleteSingleRecord(k)" size="tiny" type="error" tertiary @click="confirmDeleteDisabledRecord(k)">删除这条</NButton>
              </NSpace>
            </NSpace>
          </NFormItem>

          <NFormItem v-else label="API 模式" required>
            <NCheckboxGroup v-model:value="createModes">
              <NSpace :size="12">
                <NCheckbox value="rest">{{ modeText('rest', formData.exchange) }}</NCheckbox>
                <NCheckbox value="websocket">{{ modeText('websocket', formData.exchange) }}</NCheckbox>
              </NSpace>
            </NCheckboxGroup>
          </NFormItem>
        </div>
        <div v-if="editingDuplicateModes.length" class="form-hint dup-hint">
          这个账号有{{ editingDuplicateModes.length > 1 ? '多' : '两' }}条「{{ editingDuplicateModes.map((m) => modeText(m, formData.exchange)).join(' / ') }}」记录,对照上面的 Key 掩码(和币安 API 管理页一致)找到多余的那条,点它右边的「删除这条」。两条记录用的是同一组密钥输入框,为免把同一把 Key 写进两条记录,这里先锁住密钥;只剩一条后再编辑就能改密钥。「测试」只测 ID {{ editingGroupKeys.find((k) => editingDuplicateModes.includes(k.api_mode))?.id }} 那条。
        </div>
        <div v-if="joinDuplicateText" class="form-hint dup-hint">
          这个账号已经有「{{ joinDuplicateText }}」,再加会有两条同样的记录,编辑时容易混。
        </div>
        <div v-if="joinTargetRow" class="form-hint join-hint">
          将加入已有账号「{{ joinTargetRow.account_name || joinTargetRow.label }}」(已有:{{ joinTargetKeysText || '无' }})。
          显示名、子账号邮箱、附属主账户跟随这个账号,不能在这里改,要改请用该账号的「编辑」;代理已按这个账号带出,可以改。
        </div>
        <div v-else-if="!editingKey && (formData.account_name || '').trim()" class="form-hint">
          新账号:保存后列表里会多出一行。如果是给已有账号加 Key,请从下拉里选,或用该账号的「加 Key」。
        </div>

        <div class="form-section-title">密钥</div>

        <NFormItem
          v-if="showRESTCredentialFields"
          label="API Key"
          :required="!editingKey && getSelectedCreateModes().includes('rest')"
        >
          <NInput
            v-model:value="formData.api_key"
            :disabled="editingDuplicateModes.includes('rest')"
            :placeholder="editingDuplicateModes.includes('rest') ? '同类型有两条记录,先删除多余的那条,再改密钥' : credPlaceholder(editingRESTKey?.api_key, '请输入 API Key')"
            type="textarea"
            :rows="2"
            :autosize="credAutosize(3)"
          />
        </NFormItem>

        <NFormItem
          v-if="showRESTCredentialFields"
          label="Secret Key"
          :required="!editingKey && getSelectedCreateModes().includes('rest')"
        >
          <NInput
            v-model:value="formData.secret_key"
            :disabled="editingDuplicateModes.includes('rest')"
            :placeholder="editingDuplicateModes.includes('rest') ? '同类型有两条记录,先删除多余的那条,再改密钥' : credPlaceholder(editingRESTKey?.secret_key, '请输入 Secret Key')"
            type="textarea"
            :rows="2"
            :autosize="credAutosize(3)"
          />
        </NFormItem>

        <NFormItem
          v-if="showWSCredentialFields"
          label="Key"
          :required="!editingKey && getSelectedCreateModes().includes('websocket')"
        >
          <NInput
            v-model:value="formData.ws_key"
            :disabled="editingDuplicateModes.includes('websocket')"
            :placeholder="editingDuplicateModes.includes('websocket') ? '同类型有两条记录,先删除多余的那条,再改密钥' : credPlaceholder(editingWSKey?.ws_key, '请输入 Key')"
            type="textarea"
            :rows="2"
            :autosize="credAutosize(3)"
          />
        </NFormItem>

        <NFormItem
          v-if="showWSCredentialFields"
          label="Private Key"
          :required="!editingKey && getSelectedCreateModes().includes('websocket')"
        >
          <NInput
            v-model:value="formData.ws_private_key"
            :disabled="editingDuplicateModes.includes('websocket')"
            :placeholder="editingDuplicateModes.includes('websocket') ? '同类型有两条记录,先删除多余的那条,再改密钥' : credPlaceholder(editingWSKey?.ws_private_key ? 'PEM 私钥(不显示内容)' : '', wsPrivateKeyPEMPlaceholder)"
            type="textarea"
            :rows="4"
            :autosize="credAutosize(6)"
          />
        </NFormItem>

        <div
          v-if="currentExchangeInfo?.need_passphrase || currentExchangeInfo?.need_wallet"
          class="form-grid-2"
        >
          <NFormItem v-if="currentExchangeInfo?.need_passphrase" label="Passphrase">
            <NInput
              v-model:value="formData.passphrase"
              :placeholder="editingKey ? '留空则不修改' : '请输入 Passphrase'"
              type="password"
              show-password-on="click"
            />
          </NFormItem>

          <NFormItem v-if="currentExchangeInfo?.need_wallet" label="钱包地址">
            <NInput
              v-model:value="formData.wallet_address"
              placeholder="请输入钱包地址"
            />
          </NFormItem>
        </div>

        <div class="form-section-title">归属与网络</div>

        <div class="form-grid-2">
          <NFormItem label="权限">
            <NInput v-model:value="formData.permissions" placeholder="read,trade,withdraw" />
          </NFormItem>

          <NFormItem label="附属主账户">
            <NSelect
              v-model:value="formData.parent_key_id"
              :options="parentAccountOptions"
              :disabled="editingHasChildren || !!joinTargetRow"
              clearable
              :placeholder="joinTargetRow ? '跟随已有账号' : editingHasChildren ? '已有子账户,不能再附属' : '子账户可选所属主账户'"
            />
          </NFormItem>
        </div>
        <div v-if="formData.parent_key_id" class="form-hint">
          选了附属主账户(或填了子账号邮箱)即按子账号判定:测试时不要求"允许内部划转"。
        </div>

        <NFormItem v-if="formData.exchange === 'binance'" label="子账号邮箱">
          <NInput
            v-model:value="formData.sub_account_email"
            :disabled="!!joinTargetRow"
            :placeholder="joinTargetRow ? '跟随已有账号' : '币安子账号邮箱;主账号留空'"
          />
        </NFormItem>

        <NFormItem label="代理">
          <div class="proxy-line">
            <NSwitch v-model:value="formData.use_proxy" />
            <NSelect
              v-model:value="formData.proxy_id"
              :options="proxyOptions"
              :disabled="!formData.use_proxy"
              clearable
              :placeholder="formData.use_proxy ? '选择代理(出口 IP 需在此 Key 的白名单里);不选则自动用默认代理' : '不使用代理'"
            />
          </div>
        </NFormItem>
        <div v-if="formData.use_proxy && !proxyOptions.length" class="cred-test-notice proxy-empty-hint">
          还没有代理配置:请先到 设置-代理设置 添加,否则测试和请求都会报错(不会悄悄直连)
        </div>

        <NFormItem label="后台同步">
          <div class="proxy-line">
            <NSwitch
              :value="formData.sync_enabled"
              @update:value="(v: boolean) => { formData.sync_enabled = v }"
            />
            <span class="sync-switch-hint">
              <template v-if="formData.sync_enabled">本软件定时查询并接收推送:余额、持仓、委托</template>
              <template v-else>已关闭:本软件不查这个账户的余额、持仓、委托(手动点「验证」「测试」仍会请求)</template>
            </span>
          </div>
        </NFormItem>

        <NFormItem label="Key 备注">
          <NInput
            v-model:value="formData.notes"
            type="textarea"
            :autosize="{ minRows: 1, maxRows: 4 }"
            placeholder="备注,只在本软件里显示"
          />
        </NFormItem>
      </NForm>

      <div v-if="credTestReport" class="cred-test-result">
        <div class="cred-test-head">
          测试结果(北京时间 {{ credTestedAt }}<span v-if="credTestReport.network">,出口:{{ credTestReport.network }}</span><span v-if="credTestReport.exit_ip">,出口 IP:{{ credTestReport.exit_ip }}</span><span v-else-if="credTestReport.network">,出口 IP:查询失败</span>)· 未保存
        </div>
        <div v-if="credTestReport.notice" class="cred-test-notice">{{ credTestReport.notice }}</div>
        <div v-for="sec in credTestReport.sections || []" :key="sec.mode" class="cred-test-section">
          <div class="cred-test-title">
            {{ sec.title }}
            <NTag size="small" :type="sec.passed ? 'success' : 'error'" :bordered="false">
              {{ sec.passed ? '通过' : '未通过' }}
            </NTag>
          </div>
          <div v-for="it in sec.items || []" :key="`${sec.mode}-${it.key}`" class="cred-test-row">
            <NTag size="small" :type="credMeta(it.status).type" :bordered="false" class="cred-test-tag">
              {{ credMeta(it.status).label }}
            </NTag>
            <span class="cred-test-name">{{ it.name }}</span>
            <span :class="['cred-test-reason', `cred-${it.status}`]">{{ it.reason }}</span>
            <div v-if="it.fix" class="cred-test-fix">改法:{{ it.fix }}</div>
          </div>
        </div>
        <div v-if="credTestReport.push_compare" class="cred-test-notice">{{ credTestReport.push_compare }}</div>
      </div>

      <template #footer>
        <NSpace justify="end">
          <NButton @click="showModal = false">取消</NButton>
          <NButton v-if="formData.exchange === 'binance'" @click="handleTestCredentials" :loading="credTesting">
            测试
          </NButton>
          <NButton type="primary" @click="handleSubmit" :loading="apiStore.loading">
            {{ editingKey ? '更新' : '添加' }}
          </NButton>
        </NSpace>
      </template>
    </NModal>
    <CopyCredentialModal v-model:show="showCopyCredential" :keys="copyCredentialKeys" :account-name="copyCredentialAccount" />

    <RateLimitModal v-model:show="showRateLimit" :key-id="rateLimitKeyID" :account-name="rateLimitAccount" />

    <NDropdown
      placement="bottom-start"
      trigger="manual"
      :x="contextMenuX"
      :y="contextMenuY"
      :options="contextMenuOptions"
      :show="showContextMenu"
      :on-clickoutside="handleContextMenuClickOutside"
      @select="handleContextMenuSelect"
    />

    <WithdrawModal
      v-model:show="showWithdrawModal"
      :api-keys="selectedKeysForAction"
      @success="refreshAfterAssetChange"
    />

    <TransferModal
      v-model:show="showTransferModal"
      :api-keys="selectedKeysForAction"
      :sub-master-pairs="subMasterPairs"
      :sub-master-skipped="subMasterSkipped"
      :account-key-ids="transferAccountKeyIds"
      @success="refreshAfterAssetChange"
    />
  </div>
</template>

<style scoped>
.api-management {
  max-width: none;
}

.asset-summary-bar {
  display: flex;
  align-items: center;
  gap: 24px;
  padding: 8px 16px;
  margin-top: 8px;
  border-radius: 4px;
  background: var(--n-color-hover, rgba(255, 255, 255, 0.04));
  font-size: 13px;
  color: var(--n-text-color, #ccc);
}

.asset-summary-bar strong {
  font-family: monospace;
  color: inherit;
  font-weight: 600;
}

.sub-count {
  color: #999;
  font-size: 12px;
}

:deep(.account-name-text) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

:deep(.account-uid-line) {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  font-size: 12px;
  line-height: 1.4;
}

:deep(.account-uid-text) {
  opacity: 0.7;
  font-variant-numeric: tabular-nums;
}

.input-with-hint {
  width: 100%;
}

.masked-current {
  margin-top: 2px;
  color: #999;
  font-size: 12px;
  font-family: monospace;
}

.form-hint {
  margin: -6px 0 10px 96px;
  color: #999;
  font-size: 12px;
}

.form-hint.dup-hint {
  color: #d97706;
}

.edit-modes-item {
  grid-column: 1 / -1;
}

.edit-key-ident {
  color: #888;
  font-size: 12px;
  font-family: monospace;
}

.api-edit-form :deep(.n-form-item) {
  margin-bottom: 10px;
}

.form-grid-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  column-gap: 16px;
}

@media (max-width: 640px) {
  .form-grid-2 {
    grid-template-columns: 1fr;
  }
}

.form-section-title {
  margin: 4px 0 8px;
  padding-bottom: 4px;
  border-bottom: 1px solid rgba(128, 128, 128, 0.2);
  color: #999;
  font-size: 12px;
}

.sync-switch-hint {
  font-size: 12px;
  color: #999;
}

.proxy-line {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
}

.pnl-positive {
  color: #18a058;
  font-family: monospace;
}

.pnl-negative {
  color: #d03050;
  font-family: monospace;
}

.api-management :deep(.n-data-table-th) {
  text-align: center;
}

.api-management :deep(.n-data-table-td) {
  text-align: center;
  font-size: 14px;
}

.cred-test-result {
  margin-top: 8px;
  padding: 10px 12px;
  border-radius: 4px;
  background: rgba(128, 128, 128, 0.08);
  font-size: 13px;
  max-height: 320px;
  overflow-y: auto;
}

.cred-test-head {
  color: #999;
  margin-bottom: 6px;
}

.cred-test-notice {
  color: #f0a020;
  margin-bottom: 6px;
}

.proxy-empty-hint {
  margin: -6px 0 10px 96px;
  font-size: 12px;
}

.cred-test-section + .cred-test-section {
  margin-top: 10px;
}

.cred-test-title {
  font-weight: 600;
  margin-bottom: 4px;
}

.cred-test-row {
  padding: 3px 0;
  line-height: 1.6;
}

.cred-test-tag {
  margin-right: 6px;
}

.cred-test-name {
  margin-right: 8px;
  font-weight: 500;
}

.cred-pass {
  color: #18a058;
}

.cred-fail,
.cred-alert {
  color: #d03050;
}

.cred-warn {
  color: #f0a020;
}

.cred-info {
  color: #999;
}

.cred-test-fix {
  margin-left: 4px;
  color: #999;
  font-size: 12px;
}
</style>
