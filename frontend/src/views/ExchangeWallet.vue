<script setup lang="ts">
import { computed, h, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NCheckbox,
  NDataTable,
  NDivider,
  NForm,
  NFormItem,
  NIcon,
  NInput,
  NSelect,
  NSpace,
  NTabPane,
  NTabs,
  NTag,
  NText,
  NTooltip,
  useDialog,
  useMessage,
} from 'naive-ui'
import type { DataTableColumns, SelectOption } from 'naive-ui'
import { RefreshOutline } from '@vicons/ionicons5'
import { AssetService, ExchangeService } from '@services/index'
import { AccountType as BindingAccountType, TransferOrderRequest as BindingTransferOrderRequest } from '@models'
import { useAPIStore } from '@/stores/api'
import { useAuthStore } from '@/stores/auth'
import { useLogStore } from '@/stores/log'
import type { APIKey, FundingAsset, SpotAsset, WithdrawFeeInfo, WithdrawRecord } from '@/types'

defineOptions({ name: 'ExchangeWallet' })

type WithdrawType = 'onchain' | 'internal'
type UIAccountType = 'spot' | 'futures' | 'funding' | 'margin' | 'coin_futures'
type LocalWithdrawRecord = {
  id: number
  api_key_label: string
  exchange: string
  withdraw_type: string
  coin: string
  network: string
  amount: string
  local_status: string
  exchange_status: string
  exchange_withdraw_id: string
  tx_id: string
  submitted_at: string
}
type TransferRecord = {
  transfer_id: string
  coin: string
  amount: string
  from: string
  to: string
  transfer_type: string
  status: string
  created_at: number
}
type AddressBookEntry = {
  name: string
  coin: string
  network: string
  address: string
  address_tag: string
  origin_type: string
  whitelisted: boolean
}

const message = useMessage()
const dialog = useDialog()
const apiStore = useAPIStore()
const authStore = useAuthStore()
const logStore = useLogStore()

const activeTab = ref('account-withdraw')
const selectedExchange = ref<'all' | string>('all')
const selectedAPIKeyID = ref<number | null>(null)

const withdrawType = ref<WithdrawType>('onchain')
const coin = ref('USDT')
const network = ref('')
const amount = ref('')
const address = ref('')
const addressTag = ref('')
const walletType = ref(1)

const transferCoin = ref('USDT')
const transferAmount = ref('')
const transferFrom = ref<UIAccountType>('spot')
const transferTo = ref<UIAccountType>('funding')
const transferAccountTypes = ref<UIAccountType[]>(['spot', 'funding'])
const okxTransferType = ref('0')
const okxSubAccount = ref('')
const addressBookCoin = ref<string | null>(null)
const whitelistOnly = ref(false)

const loading = ref(false)
const transferLoading = ref(false)
const feeLoading = ref(false)
const transferRecordLoading = ref(false)
const addressLoading = ref(false)
const cancelWithdrawID = ref('')
const POLL_MS = 12000
let pollTimer: ReturnType<typeof setInterval> | null = null

const feeInfo = ref<WithdrawFeeInfo[]>([])
const accountWithdrawRecords = ref<WithdrawRecord[]>([])
const localWithdrawRecords = ref<LocalWithdrawRecord[]>([])
const transferRecords = ref<TransferRecord[]>([])
const addressBookEntries = ref<AddressBookEntry[]>([])
const spotBalances = ref<SpotAsset[]>([])
const fundingBalances = ref<FundingAsset[]>([])
const balanceLoading = ref(false)
const showSubAccounts = ref(false)

const filteredAddressBookEntries = computed(() => whitelistOnly.value ? addressBookEntries.value.filter(e => e.whitelisted) : addressBookEntries.value)

const walletSupportedExchanges = new Set(['binance', 'okx'])
const accountTypeLabels: Record<UIAccountType, string> = { spot: '现货账户', futures: '合约账户', funding: '资金账户', margin: '杠杆账户', coin_futures: '币本位合约' }
const okxTransferTypeLabels: Record<string, string> = { '0': '账户内划转', '1': '母账户 -> 子账户', '2': '子账户 -> 母账户', '3': '子账户 -> 子账户', '4': '类型 4' }

const exchangeOptions = computed(() => [{ label: '全部', value: 'all' }].concat(Array.from(new Set(apiStore.apiKeys.map(k => k.exchange))).map(k => ({ label: String(k).toUpperCase(), value: String(k) }))))
function isSubAccountKey(k: APIKey): boolean {
  return !!k.parent_key_id || !!(k.sub_account_email && k.sub_account_email.trim())
}
function apiOptionLabel(k: APIKey): string {
  const mode = k.api_mode === 'websocket' ? 'WS' : 'REST'
  const name = (k.account_name || '').trim()
  const namePart = name && name !== k.label ? ` · ${name}` : ''
  return `${k.label}${namePart} (${mode} #${k.id})`
}
const apiOptions = computed(() => {
  let keys = selectedExchange.value === 'all' ? apiStore.apiKeys : apiStore.apiKeys.filter(k => k.exchange === selectedExchange.value)
  if (!showSubAccounts.value) keys = keys.filter(k => !isSubAccountKey(k))
  return keys.map(k => ({ label: apiOptionLabel(k), value: k.id }))
})
const selectedAPIKey = computed<APIKey | null>(() => selectedAPIKeyID.value ? apiStore.apiKeys.find(k => k.id === selectedAPIKeyID.value) || null : null)
const isOKXSelected = computed(() => selectedAPIKey.value?.exchange === 'okx')
const isWalletSupported = computed(() => !!selectedAPIKey.value && walletSupportedExchanges.has(selectedAPIKey.value.exchange))
const supportAlert = computed(() => !selectedAPIKey.value || isWalletSupported.value ? '' : `${selectedAPIKey.value.exchange.toUpperCase()} DEX钱包功能将于后续版本支持（当前仅 Binance / OKX）`)

const defaultCoins = ['USDT', 'USDC', 'BTC', 'ETH', 'BNB']

type CoinBalance = { asset: string; free: string }
const spotCoinBalances = computed<CoinBalance[]>(() => spotBalances.value.map(b => ({ asset: b.asset, free: b.free })))
const fundingCoinBalances = computed<CoinBalance[]>(() => fundingBalances.value.map(b => ({ asset: b.asset, free: b.balance })))

function buildCoinOptions(balances: CoinBalance[] | null): SelectOption[] {
  if (!balances || balances.length === 0) {
    return defaultCoins.map(c => ({ label: c, value: c }))
  }
  const seen = new Set<string>()
  const opts: SelectOption[] = []
  for (const b of balances) {
    const upper = b.asset.toUpperCase()
    if (seen.has(upper)) continue
    seen.add(upper)
    const free = parseFloat(b.free || '0')
    opts.push({ label: free > 0 ? `${upper}  (${b.free})` : `${upper}  (0)`, value: upper, free })
  }
  opts.sort((a, b) => (b as any).free - (a as any).free)
  for (const dc of defaultCoins) {
    if (!seen.has(dc)) opts.push({ label: dc, value: dc })
  }
  return opts
}
const withdrawCoinOptions = computed<SelectOption[]>(() => buildCoinOptions(walletType.value === 0 ? spotCoinBalances.value : fundingCoinBalances.value))
const transferCoinOptions = computed<SelectOption[]>(() => {
  if (transferFrom.value === 'spot') return buildCoinOptions(spotCoinBalances.value)
  if (transferFrom.value === 'funding') return buildCoinOptions(fundingCoinBalances.value)
  return buildCoinOptions(null)
})

const networkOptions = computed(() => feeInfo.value.filter(i => i.withdraw_allow).map(i => ({ label: `${i.network_name || i.network} (手续费 ${i.fee}, 最小 ${i.min_amount})`, value: i.network })))
const selectedFee = computed(() => feeInfo.value.find(i => i.network === network.value))
const withdrawTypeOptions = computed(() => {
  if (isOKXSelected.value) return [{ label: '链上提币', value: 'onchain' }, { label: '内部转账', value: 'internal' }]
  return [{ label: '链上提币', value: 'onchain' }]
})
const showNetwork = computed(() => !(isOKXSelected.value && withdrawType.value === 'internal'))

const binanceInternal = ref(false)
const submitWithdrawType = computed<WithdrawType>(() => {
  if (selectedAPIKey.value?.exchange === 'binance') return binanceInternal.value ? 'internal' : 'onchain'
  return withdrawType.value
})
const withdrawTypeText = computed(() => {
  if (selectedAPIKey.value?.exchange === 'binance') return binanceInternal.value ? '链上提币(站内转账,手续费归转入方)' : '链上提币'
  return withdrawType.value === 'internal' ? '内部转账' : '链上提币'
})
const withdrawHint = computed(() => {
  if (isOKXSelected.value && withdrawType.value === 'internal') return 'OKX 内部转账：填对方的邮箱 / 手机号 / 账户名（账户名仅限子账户），不需要选网络'
  if (isOKXSelected.value) return '链上：钱包地址（部分币种需 地址:Tag/Memo）'
  return '币安：填对方的链上充值地址，网络要和地址一致；地址属于币安用户时币安自动按站内转账处理。币安 API 不支持按 UID / 邮箱 / 手机号转账'
})
const withdrawWalletOptions = computed(() => selectedAPIKey.value?.exchange === 'binance' ? [{ label: '资金账户', value: 1 }, { label: '现货账户', value: 0 }] : [{ label: '资金账户', value: 1 }])
const withdrawWalletHint = computed(() => selectedAPIKey.value?.exchange === 'binance' ? '提币账户可选现货或资金账户（默认资金账户），币种后面括号里是该账户的可用余额' : 'OKX 提币账户：API 仅支持资金账户')
const withdrawWalletLabel = computed(() => withdrawWalletOptions.value.find(i => i.value === walletType.value)?.label || '资金账户')

const transferFromOptions = computed(() => transferAccountTypes.value.filter(i => i !== transferTo.value).map(i => ({ label: accountTypeLabels[i], value: i })))
const transferToOptions = computed(() => transferAccountTypes.value.filter(i => i !== transferFrom.value).map(i => ({ label: accountTypeLabels[i], value: i })))
const okxTransferTypeOptions = computed(() => Object.keys(okxTransferTypeLabels).map(value => ({ label: `${value} - ${okxTransferTypeLabels[value]}`, value })))
const showSubAccountInput = computed(() => isOKXSelected.value && ['1', '2', '3'].includes(okxTransferType.value))

const accountColumns: DataTableColumns<WithdrawRecord> = [
  { title: '申请时间', key: 'created_at', minWidth: 170, render: row => formatUTCPlus8(row.created_at) },
  { title: '币种', key: 'coin', width: 90 },
  { title: '链', key: 'network', minWidth: 120 },
  { title: '数量', key: 'amount', width: 110 },
  { title: '手续费', key: 'fee', width: 110 },
  { title: '目标地址', key: 'address', minWidth: 200, render: row => row.address || '-' },
  { title: '状态', key: 'status', minWidth: 120, render: row => h(NTag, { size: 'small', type: statusTagType(row.status) }, { default: () => statusText(row.status) }) },
  { title: '交易哈希 / 提币ID', key: 'ref', minWidth: 200, render: row => row.tx_id || row.withdraw_id || '-' },
  {
    title: '操作', key: 'actions', width: 110,
    render: row => canCancelWithdraw(row) ? h(NButton, { size: 'small', type: 'warning', tertiary: true, loading: cancelWithdrawID.value === row.withdraw_id, onClick: () => void cancelWithdraw(row) }, { default: () => '撤销' }) : '-',
  },
]
const transferColumns: DataTableColumns<TransferRecord> = [
  { title: '申请时间', key: 'created_at', minWidth: 170, render: row => formatUTCPlus8(row.created_at) },
  { title: '币种', key: 'coin', width: 90 },
  { title: '数量', key: 'amount', width: 120 },
  { title: '划转方向', key: 'route', minWidth: 220, render: row => `${transferAccountLabel(row.from)} -> ${transferAccountLabel(row.to)}` },
  { title: '划转类型', key: 'transfer_type', minWidth: 150, render: row => okxTransferTypeLabels[row.transfer_type] || row.transfer_type || '-' },
  { title: '状态', key: 'status', width: 120, render: row => h(NTag, { size: 'small', type: statusTagType(row.status) }, { default: () => statusText(row.status) }) },
  { title: '划转ID', key: 'transfer_id', minWidth: 180, render: row => row.transfer_id || '-' },
]
const addressColumns: DataTableColumns<AddressBookEntry> = [
  { title: '名称', key: 'name', minWidth: 150, render: row => row.name || '-' },
  { title: '币种', key: 'coin', width: 90 },
  { title: '网络', key: 'network', minWidth: 130 },
  { title: '地址', key: 'address', minWidth: 320 },
  { title: 'Tag/Memo', key: 'address_tag', minWidth: 150, render: row => row.address_tag || '-' },
  { title: '来源', key: 'origin_type', minWidth: 140, render: row => row.origin_type || '-' },
  { title: '白名单', key: 'whitelisted', width: 100, render: row => h(NTag, { size: 'small', type: row.whitelisted ? 'success' : 'default' }, { default: () => row.whitelisted ? '是' : '否' }) },
]
const localColumns: DataTableColumns<LocalWithdrawRecord> = [
  { title: '提交时间', key: 'submitted_at', minWidth: 170, render: row => formatUTCPlus8(row.submitted_at) },
  { title: '交易所', key: 'exchange', width: 90 },
  { title: '账号', key: 'api_key_label', minWidth: 130 },
  { title: '方式', key: 'withdraw_type', width: 90, render: row => row.withdraw_type === 'internal' ? '内部' : '链上' },
  { title: '币种', key: 'coin', width: 80 },
  { title: '网络', key: 'network', minWidth: 130 },
  { title: '数量', key: 'amount', width: 110 },
  { title: '本地状态', key: 'local_status', width: 110, render: row => h(NTag, { size: 'small', type: statusTagType(row.local_status) }, { default: () => statusText(row.local_status) }) },
  { title: '交易所状态', key: 'exchange_status', minWidth: 140, render: row => h(NTag, { size: 'small', type: statusTagType(row.exchange_status) }, { default: () => statusText(row.exchange_status) }) },
  { title: '交易哈希 / 提币ID', key: 'exchange_ref', minWidth: 180, render: row => row.tx_id || row.exchange_withdraw_id || '-' },
  { title: '操作', key: 'actions', width: 90, render: row => h(NButton, { size: 'small', type: 'error', tertiary: true, onClick: () => void deleteLocalRecord(row) }, { default: () => '删除' }) },
]

watch(apiOptions, (options) => {
  if (!options.length) return void (selectedAPIKeyID.value = null)
  if (!options.some(i => i.value === selectedAPIKeyID.value)) selectedAPIKeyID.value = options[0].value
})
watch([selectedAPIKeyID, coin], async ([id, c]) => {
  if (!id || !c || !isWalletSupported.value) { feeInfo.value = []; network.value = ''; return }
  await loadFeeInfo(id, c)
})
watch(selectedAPIKeyID, async (id) => {
  if (id && isWalletSupported.value) void loadBalances(id, true)
  else { spotBalances.value = []; fundingBalances.value = []; balanceLoading.value = false }
  await Promise.all([refreshRecords(), loadTransferAccountTypes()])
  startPolling()
})
watch(activeTab, async tab => { if (tab === 'address') await fetchAddressBook() })
watch([selectedAPIKeyID, addressBookCoin], async () => { if (activeTab.value === 'address') await fetchAddressBook(true) })
watch(withdrawType, v => { if (v === 'internal') network.value = '' })
watch(withdrawTypeOptions, opts => { if (!opts.some(o => o.value === withdrawType.value)) withdrawType.value = 'onchain' })
watch(() => selectedAPIKey.value?.exchange, e => { walletType.value = e === 'binance' && walletType.value === 0 ? 0 : 1 }, { immediate: true })
watch(isOKXSelected, okx => { if (!okx) { okxTransferType.value = '0'; okxSubAccount.value = '' } })

async function loadInitialData() {
  if (!apiStore.exchanges.length) await apiStore.loadExchanges()
  if (!apiStore.apiKeys.length && authStore.userId) await apiStore.loadAPIKeys(authStore.userId)
  if (apiOptions.value.length > 0 && !selectedAPIKeyID.value) selectedAPIKeyID.value = apiOptions.value[0].value
  if (!selectedAPIKeyID.value) await refreshRecords()
}
async function refreshRecords() {
  if (!selectedAPIKeyID.value) { accountWithdrawRecords.value = []; localWithdrawRecords.value = []; transferRecords.value = []; addressBookEntries.value = []; return }
  await Promise.all([fetchAccountRecords(), fetchLocalRecords(), fetchTransferRecords()])
  if (activeTab.value === 'address') await fetchAddressBook()
}
async function refreshStatusOnly() {
  if (!selectedAPIKeyID.value || !isWalletSupported.value) return
  await Promise.all([fetchAccountRecords(true), fetchTransferRecords(true)])
}
function startPolling() { stopPolling(); if (selectedAPIKeyID.value && isWalletSupported.value) pollTimer = setInterval(() => void refreshStatusOnly(), POLL_MS) }
function stopPolling() { if (pollTimer) clearInterval(pollTimer); pollTimer = null }

async function loadBalances(apiKeyID: number, silent = false) {
  balanceLoading.value = true
  const [spotResult, fundingResult] = await Promise.all([
    ExchangeService.GetBalanceByAPIKey(apiKeyID).then(r => ({ data: r || [], error: '' }), (err: any) => ({ data: null, error: err?.message || '未知错误' })),
    ExchangeService.GetFundingBalanceByAPIKey(apiKeyID).then(r => ({ data: r || [], error: '' }), (err: any) => ({ data: null, error: err?.message || '未知错误' })),
  ])
  if (selectedAPIKeyID.value !== apiKeyID) return

  if (spotResult.data) {
    spotBalances.value = spotResult.data.map(a => ({
      exchange: a.exchange as SpotAsset['exchange'],
      api_key_id: a.api_key_id,
      api_key_label: a.api_key_label,
      asset: a.asset,
      free: a.free,
      locked: a.locked,
      total: a.total,
      usd_value: a.usd_value,
    }))
  } else {
    spotBalances.value = []
    if (!silent) message.warning(`获取现货余额失败: ${spotResult.error}`)
  }

  if (fundingResult.data) {
    fundingBalances.value = fundingResult.data.map(a => ({
      exchange: a.exchange as FundingAsset['exchange'],
      api_key_id: a.api_key_id,
      api_key_label: a.api_key_label,
      asset: a.asset,
      balance: a.balance,
      frozen: a.frozen,
      total: a.total,
      usd_value: a.usd_value,
    }))
  } else {
    fundingBalances.value = []
    if (!silent) message.warning(`获取资金账户余额失败: ${fundingResult.error}`)
  }
  balanceLoading.value = false
}

async function refreshBalances() {
  if (!selectedAPIKeyID.value || !isWalletSupported.value) return
  await loadBalances(selectedAPIKeyID.value, false)
  message.success('现货 / 资金账户余额已刷新')
}

async function loadFeeInfo(apiKeyID: number, coinVal: string) {
  feeLoading.value = true
  try {
    feeInfo.value = await AssetService.GetWithdrawFees(apiKeyID, coinVal)
    if (showNetwork.value && !network.value && networkOptions.value.length) network.value = String(networkOptions.value[0].value)
  } catch (err: any) { feeInfo.value = []; message.warning(`获取手续费信息失败: ${err?.message || '未知错误'}`) } finally { feeLoading.value = false }
}
async function fetchAccountRecords(silent = false) {
  if (!selectedAPIKeyID.value || !isWalletSupported.value) return void (accountWithdrawRecords.value = [])
  try { accountWithdrawRecords.value = await AssetService.GetWithdrawHistory(selectedAPIKeyID.value, '', 100) }
  catch (err: any) { accountWithdrawRecords.value = []; if (!silent) message.warning(`获取账户提币记录失败: ${err?.message || '未知错误'}`) }
}
async function fetchLocalRecords() {
  try { localWithdrawRecords.value = await AssetService.GetLocalWithdrawRecords(selectedAPIKeyID.value || 0, 200) }
  catch (err: any) { localWithdrawRecords.value = []; message.warning(`获取本地提币记录失败: ${err?.message || '未知错误'}`) }
}
async function fetchTransferRecords(silent = false) {
  if (!selectedAPIKeyID.value || !isWalletSupported.value) return void (transferRecords.value = [])
  transferRecordLoading.value = true
  try { transferRecords.value = await AssetService.GetTransferHistory(selectedAPIKeyID.value, '', 100) }
  catch (err: any) { transferRecords.value = []; if (!silent) message.warning(`获取划转记录失败: ${err?.message || '未知错误'}`) }
  finally { transferRecordLoading.value = false }
}
async function fetchAddressBook(silent = false) {
  if (!selectedAPIKeyID.value || !isWalletSupported.value) return void (addressBookEntries.value = [])
  addressLoading.value = true
  try { addressBookEntries.value = await AssetService.GetAddressBook(selectedAPIKeyID.value, addressBookCoin.value || '') }
  catch (err: any) { addressBookEntries.value = []; if (!silent) message.warning(`获取地址簿失败: ${err?.message || '未知错误'}`) }
  finally { addressLoading.value = false }
}

type DepositAddressView = { coin: string; chain: string; address: string; tag: string }
const depositCoin = ref('USDT')
const depositNetwork = ref('')
const depositNetworkInfo = ref<WithdrawFeeInfo[]>([])
const depositNetworkLoading = ref(false)
const depositAddressLoading = ref(false)
const depositAddresses = ref<DepositAddressView[]>([])
const depositQueriedFor = ref('')

const depositNetworkOptions = computed(() => depositNetworkInfo.value
  .filter(i => i.deposit_allow && i.network.toUpperCase() !== 'LIGHTNING')
  .map(i => ({ label: i.network_name && i.network_name !== i.network ? `${i.network_name} (${i.network})` : i.network, value: i.network })))
const depositNeedTag = computed(() => !!depositNetworkInfo.value.find(i => i.network === depositNetwork.value)?.need_tag)

async function loadDepositNetworks() {
  depositNetworkInfo.value = []
  depositNetwork.value = ''
  if (!selectedAPIKeyID.value || !isWalletSupported.value || !depositCoin.value) return
  const queryID = selectedAPIKeyID.value
  const queryCoin = depositCoin.value
  depositNetworkLoading.value = true
  try {
    const info = await AssetService.GetWithdrawFees(queryID, queryCoin)
    if (selectedAPIKeyID.value !== queryID || depositCoin.value !== queryCoin) return
    depositNetworkInfo.value = info || []
    if (depositNetworkOptions.value.length) depositNetwork.value = String(depositNetworkOptions.value[0].value)
  } catch (err: any) {
    message.warning(`获取 ${queryCoin} 的网络列表失败: ${err?.message || '未知错误'}`)
  } finally {
    depositNetworkLoading.value = false
  }
}

async function queryDepositAddress() {
  if (!selectedAPIKey.value) return message.warning('请先选择 API 账号')
  if (!depositCoin.value) return message.warning('请选择币种')
  if (!depositNetwork.value) return message.warning('请选择网络')
  const queryID = selectedAPIKey.value.id
  const queryLabel = apiOptionLabel(selectedAPIKey.value)
  const queryCoin = depositCoin.value
  const queryNetwork = depositNetwork.value
  depositAddressLoading.value = true
  try {
    const rows = await AssetService.GetDepositAddress(queryID, queryCoin, queryNetwork)
    if (selectedAPIKeyID.value !== queryID || depositCoin.value !== queryCoin || depositNetwork.value !== queryNetwork) return
    depositAddresses.value = (rows || []).map(r => ({ coin: r.coin || queryCoin, chain: r.chain || queryNetwork, address: r.address, tag: r.tag || r.memo || '' }))
    depositQueriedFor.value = queryLabel
    if (!depositAddresses.value.length) message.warning('交易所没有返回充值地址')
  } catch (err: any) {
    depositAddresses.value = []
    message.error(`查询充值地址失败: ${err?.message || '未知错误'}`)
  } finally {
    depositAddressLoading.value = false
  }
}

async function copyText(text: string, what: string) {
  try {
    await navigator.clipboard.writeText(text)
    message.success(`${what}已复制`)
  } catch {
    message.error('复制失败,请手动选中复制')
  }
}

watch([selectedAPIKeyID, depositCoin, depositNetwork], () => { depositAddresses.value = []; depositQueriedFor.value = '' })
watch([activeTab, selectedAPIKeyID, depositCoin], async ([tab], [oldTab]) => {
  if (tab !== 'deposit') return
  if (tab !== oldTab && depositNetworkInfo.value.length) return
  await loadDepositNetworks()
})

function toUIAccountType(v: BindingAccountType | string): UIAccountType | null { return ['spot', 'futures', 'funding', 'margin', 'coin_futures'].includes(String(v)) ? (String(v) as UIAccountType) : null }
function toBindingAccountType(v: UIAccountType): BindingAccountType { return ({ spot: BindingAccountType.AccountSpot, futures: BindingAccountType.AccountFutures, funding: BindingAccountType.AccountFunding, margin: BindingAccountType.AccountMargin, coin_futures: BindingAccountType.AccountCoin })[v] }
async function loadTransferAccountTypes() {
  if (!selectedAPIKey.value || !isWalletSupported.value) { transferAccountTypes.value = ['spot', 'funding']; transferFrom.value = 'spot'; transferTo.value = 'funding'; return }
  try {
    const types = await AssetService.GetSupportedAccountTypes(selectedAPIKey.value.exchange)
    const normalized = (types || []).map(t => toUIAccountType(t as BindingAccountType | string)).filter((i): i is UIAccountType => !!i)
    transferAccountTypes.value = normalized.length ? normalized : ['spot', 'funding']
  } catch { transferAccountTypes.value = ['spot', 'funding'] }
  if (!transferAccountTypes.value.includes(transferFrom.value)) transferFrom.value = transferAccountTypes.value[0]
  if (!transferAccountTypes.value.includes(transferTo.value) || transferTo.value === transferFrom.value) transferTo.value = transferAccountTypes.value.find(i => i !== transferFrom.value) || transferFrom.value
}

type WhitelistCheck = { level: 'yes' | 'no' | 'unknown' | 'skip'; text: string }

function sameAddress(a: string, b: string): boolean {
  const x = (a || '').trim()
  const y = (b || '').trim()
  if (x.toLowerCase().startsWith('0x') && y.toLowerCase().startsWith('0x')) return x.toLowerCase() === y.toLowerCase()
  return x === y
}

async function checkWithdrawWhitelist(apiKeyID: number, addr: string, net: string): Promise<WhitelistCheck> {
  if (selectedAPIKey.value?.exchange !== 'binance') return { level: 'skip', text: '' }
  let entries: AddressBookEntry[] = []
  try {
    entries = (await AssetService.GetAddressBook(apiKeyID, '')) || []
  } catch (err: any) {
    return { level: 'unknown', text: `白名单：查询失败（${err?.message || '未知错误'}），无法确认这个地址是否在白名单里` }
  }
  const sameAddr = entries.filter(e => sameAddress(e.address, addr))
  const whitelistedSameNet = sameAddr.find(e => e.whitelisted && (!e.network || !net || e.network.toUpperCase() === net.toUpperCase()))
  if (whitelistedSameNet) {
    return { level: 'yes', text: `白名单：是（地址簿名称「${whitelistedSameNet.name || '-'}」）` }
  }
  const whitelistedOtherNet = sameAddr.find(e => e.whitelisted)
  if (whitelistedOtherNet) {
    return { level: 'no', text: `白名单：否 —— 这个地址的白名单网络是 ${whitelistedOtherNet.network}，本次选的是 ${net}。如果开了提现白名单，这笔会被币安拒绝` }
  }
  if (sameAddr.length > 0) {
    return { level: 'no', text: '白名单：否 —— 地址在地址簿里，但没有加入白名单。如果开了提现白名单，这笔会被币安拒绝；没开则这个地址不受白名单保护' }
  }
  return { level: 'no', text: '白名单：否 —— 地址不在地址簿里。如果开了提现白名单，这笔会被币安拒绝；没开则这个地址不受白名单保护' }
}

function whitelistLineStyle(level: WhitelistCheck['level']): string {
  if (level === 'yes') return 'margin-top: 8px; color: #18a058;'
  if (level === 'no') return 'margin-top: 8px; color: #d03050; font-weight: 600;'
  return 'margin-top: 8px; color: #999;'
}

async function submitWithdraw() {
  if (!selectedAPIKey.value) return message.warning('请先选择 API 账号')
  if (!coin.value) return message.warning('请选择币种')
  if (!address.value) return message.warning('请输入收款地址')
  if (!amount.value || parseFloat(amount.value) <= 0) return message.warning('请输入有效的提币数量')
  if (showNetwork.value && !network.value) return message.warning('请选择网络（要和收款地址所在的链一致）')

  const checkKeyID = selectedAPIKey.value.id
  const checkAddress = address.value
  const checkNetwork = network.value
  loading.value = true
  const wl = await checkWithdrawWhitelist(checkKeyID, checkAddress, checkNetwork)
  loading.value = false
  if (!selectedAPIKey.value || selectedAPIKey.value.id !== checkKeyID || address.value !== checkAddress || network.value !== checkNetwork) {
    return message.warning('检查白名单期间账户、地址或网络变了，请确认后重新提交')
  }

  const confirmText = [
    `交易所: ${selectedAPIKey.value.exchange.toUpperCase()}`,
    `账号: ${selectedAPIKey.value.label} (#${selectedAPIKey.value.id})`,
    `方式: ${withdrawTypeText.value}`,
    `提币账户: ${withdrawWalletLabel.value}`,
    `币种: ${coin.value}`,
    `网络: ${network.value || '-'}`,
    `数量: ${amount.value}`,
    `地址: ${address.value}`,
    `Tag/Memo: ${addressTag.value || '-'}`,
  ].join('\n')
  const confirmed = await new Promise<boolean>(resolve => dialog.warning({ title: '确认提币信息', content: () => h('div', [
    h('pre', { style: 'white-space: pre-wrap; margin:0; font-family: inherit;' }, confirmText),
    wl.level === 'skip' ? null : h('div', { style: whitelistLineStyle(wl.level) }, wl.text),
  ]), positiveText: '确认提币', negativeText: '取消', onPositiveClick: () => resolve(true), onNegativeClick: () => resolve(false), onClose: () => resolve(false) }))
  if (!confirmed) return

  loading.value = true
  try {
    const result = await AssetService.Withdraw({ api_key_id: selectedAPIKey.value.id, coin: coin.value, address: address.value, amount: amount.value, network: network.value, address_tag: addressTag.value, wallet_type: walletType.value, withdraw_type: submitWithdrawType.value })
    message.success(`提币提交成功，ID: ${result?.withdraw_id || '-'}`)
    logStore.success('wallet', `提交提币申请: ${coin.value} ${amount.value}`, result?.withdraw_id || '')
    await refreshRecords()
  } catch (err: any) { message.error(`提币提交失败: ${err?.message || '未知错误'}`) } finally { loading.value = false }
}
async function submitTransfer() {
  if (!selectedAPIKey.value) return message.warning('请先选择 API 账号')
  if (!transferCoin.value) return message.warning('请选择划转币种')
  if (!transferAmount.value || parseFloat(transferAmount.value) <= 0) return message.warning('请输入有效的划转数量')
  if (transferFrom.value === transferTo.value) return message.warning('源账户和目标账户不能相同')
  if (showSubAccountInput.value && !okxSubAccount.value.trim()) return message.warning('该划转类型必须填写子账户')

  transferLoading.value = true
  try {
    const req = new BindingTransferOrderRequest({ api_key_id: selectedAPIKey.value.id, coin: transferCoin.value, amount: transferAmount.value, from: toBindingAccountType(transferFrom.value), to: toBindingAccountType(transferTo.value), transfer_type: isOKXSelected.value ? okxTransferType.value : '', sub_account: isOKXSelected.value ? okxSubAccount.value.trim() : '' })
    const result = await AssetService.Transfer(req)
    message.success(`划转提交成功，ID: ${result?.transfer_id || '-'}`)
    await fetchTransferRecords()
  } catch (err: any) { message.error(`划转提交失败: ${err?.message || '未知错误'}`) } finally { transferLoading.value = false }
}

function canCancelWithdraw(row: WithdrawRecord): boolean { return !!isOKXSelected.value && !!row.withdraw_id && ['pending', 'submitted'].includes(String(row.status || '').toLowerCase()) }
async function cancelWithdraw(row: WithdrawRecord) {
  if (!selectedAPIKey.value || selectedAPIKey.value.exchange !== 'okx') return message.warning('仅 OKX 支持撤销提币')
  const confirmed = await new Promise<boolean>(resolve => dialog.warning({ title: '确认撤销提币', content: `确认撤销提币单 ${row.withdraw_id}？`, positiveText: '确认撤销', negativeText: '取消', onPositiveClick: () => resolve(true), onNegativeClick: () => resolve(false), onClose: () => resolve(false) }))
  if (!confirmed) return
  cancelWithdrawID.value = row.withdraw_id
  try { await AssetService.CancelWithdraw(selectedAPIKey.value.id, row.withdraw_id); message.success(`已提交撤销请求: ${row.withdraw_id}`); await refreshRecords() }
  catch (err: any) { message.error(`撤销失败: ${err?.message || '未知错误'}`) }
  finally { cancelWithdrawID.value = '' }
}
async function deleteLocalRecord(row: LocalWithdrawRecord) {
  try { await AssetService.DeleteLocalWithdrawRecord(row.id); message.success('本地记录已删除'); await fetchLocalRecords() }
  catch (err: any) { message.error(`删除失败: ${err?.message || '未知错误'}`) }
}

function transferAccountLabel(v: string) { return accountTypeLabels[v as UIAccountType] || ({ '18': '交易账户', '6': '资金账户', '5': '保证金账户', '1': '交易账户' } as Record<string, string>)[String(v)] || String(v) || '-' }
function statusTagType(s: string) { const v = String(s || '').toLowerCase(); if (['completed', 'success'].includes(v)) return 'success'; if (['pending', 'submitted'].includes(v)) return 'warning'; if (v === 'failed') return 'error'; if (v === 'cancelled') return 'default'; return 'info' }
function statusText(s: string) { const v = String(s || '').toLowerCase(); if (v === 'completed') return '已完成'; if (v === 'success') return '成功'; if (v === 'pending') return '待处理'; if (v === 'submitted') return '已提交'; if (v === 'failed') return '失败'; if (v === 'cancelled') return '已撤销'; return s || '未知' }
function formatUTCPlus8(v: any) { if (v === null || v === undefined || v === '') return '-'; const d = typeof v === 'number' ? new Date(v < 1e12 ? v * 1000 : v) : (typeof v === 'string' && /^\\d+$/.test(v.trim()) ? new Date((Number(v) < 1e12 ? Number(v) * 1000 : Number(v))) : new Date(v)); if (Number.isNaN(d.getTime())) return '-'; const t = new Date(d.getTime() + 8 * 60 * 60 * 1000); return `${t.getUTCFullYear()}-${String(t.getUTCMonth() + 1).padStart(2, '0')}-${String(t.getUTCDate()).padStart(2, '0')} ${String(t.getUTCHours()).padStart(2, '0')}:${String(t.getUTCMinutes()).padStart(2, '0')}:${String(t.getUTCSeconds()).padStart(2, '0')}` }

onMounted(async () => { await loadInitialData() })
onUnmounted(() => stopPolling())

let activatedOnce = false
onActivated(() => {
  if (!activatedOnce) { activatedOnce = true; return }
  startPolling()
})
onDeactivated(() => stopPolling())
</script>

<template>
  <div class="exchange-wallet-page">
    <NCard>
      <template #header>
        <NSpace align="center" justify="space-between" style="width: 100%">
          <div>
            <div style="font-size: 18px; font-weight: 600">DEX钱包</div>
            <NText depth="3">提币、账户划转、地址簿和本地提币日志统一入口</NText>
          </div>
          <NButton @click="refreshRecords">刷新记录</NButton>
        </NSpace>
      </template>
      <NSpace vertical :size="16">
        <NSpace :size="12" wrap>
          <NSelect v-model:value="selectedExchange" :options="exchangeOptions" style="width: 180px" placeholder="交易所" />
          <NSelect v-model:value="selectedAPIKeyID" :options="apiOptions" style="width: 360px" placeholder="API 账号" />
          <NCheckbox v-model:checked="showSubAccounts" style="line-height: 34px">显示子账户</NCheckbox>
          <NText depth="3" style="line-height: 34px">状态自动刷新间隔: 12 秒</NText>
        </NSpace>
        <NAlert v-if="supportAlert" type="warning" :bordered="false">{{ supportAlert }}</NAlert>

        <NCard size="small" title="提币申请">
          <NForm label-placement="left" :show-feedback="false">
            <div class="form-row">
              <NFormItem label="提币方式" required><NSelect v-model:value="withdrawType" :options="withdrawTypeOptions" style="width: 120px" /></NFormItem>
              <NFormItem label="提币账户" required><NSelect v-model:value="walletType" :options="withdrawWalletOptions" style="width: 120px" /></NFormItem>
              <NFormItem label="币种" required>
                <NSpace :size="4" align="center" :wrap="false">
                  <NSelect v-model:value="coin" style="width: 210px" :options="withdrawCoinOptions" :loading="balanceLoading" filterable placeholder="选择币种" />
                  <NTooltip>
                    <template #trigger>
                      <NButton quaternary circle size="small" :loading="balanceLoading" @click="refreshBalances">
                        <template #icon><NIcon :component="RefreshOutline" /></template>
                      </NButton>
                    </template>
                    刷新现货和资金账户余额
                  </NTooltip>
                </NSpace>
              </NFormItem>
              <NFormItem v-if="showNetwork" label="网络" required><NSelect v-model:value="network" style="width: 300px" :options="networkOptions" :loading="feeLoading" placeholder="选择网络" /></NFormItem>
              <NTooltip v-if="selectedAPIKey?.exchange === 'binance'">
                <template #trigger>
                  <NCheckbox v-model:checked="binanceInternal">站内转账</NCheckbox>
                </template>
                <div>收款地址是另一个币安账号的充值地址时勾选（如币安 A 号转 B 号）。</div>
                <div>勾选后请求带 transactionFeeFlag=true：站内转账免手续费，按官方说明手续费归资金转入方；不勾按币安默认，归转出方。</div>
                <div>地址仍要填对方的链上充值地址、网络仍要选对；地址不属于币安用户时此项不起作用，照常扣手续费。</div>
              </NTooltip>
            </div>
            <div class="form-row">
              <NFormItem label="数量" required><NInput v-model:value="amount" style="width: 150px" placeholder="如 200" /></NFormItem>
              <NFormItem label="收款地址" required><NInput v-model:value="address" style="width: 460px" :placeholder="isOKXSelected && withdrawType === 'internal' ? '邮箱 / 手机号 / 账户名' : '链上充值地址'" /></NFormItem>
              <NFormItem label="Tag/Memo"><NInput v-model:value="addressTag" style="width: 240px" placeholder="需要时填写" /></NFormItem>
            </div>
            <div class="form-hints">
              <div>{{ withdrawWalletHint }}</div>
              <div>{{ withdrawHint }}</div>
            </div>
            <NSpace align="center" :size="12">
              <NButton type="warning" :loading="loading" :disabled="!!supportAlert" @click="submitWithdraw">提交提币申请</NButton>
              <NText v-if="selectedFee" depth="3">手续费 {{ selectedFee.fee }} {{ coin }}，最小提币 {{ selectedFee.min_amount }} {{ coin }}</NText>
            </NSpace>
          </NForm>
        </NCard>

        <NCard size="small" title="账户划转">
          <NForm label-placement="left" :show-feedback="false">
            <div class="form-row">
              <NFormItem label="币种" required><NSelect v-model:value="transferCoin" style="width: 210px" :options="transferCoinOptions" :loading="balanceLoading" filterable placeholder="选择币种" /></NFormItem>
              <NFormItem label="从账户" required><NSelect v-model:value="transferFrom" style="width: 200px" :options="transferFromOptions" /></NFormItem>
              <NFormItem label="到账户" required><NSelect v-model:value="transferTo" style="width: 200px" :options="transferToOptions" /></NFormItem>
              <NFormItem label="数量" required><NInput v-model:value="transferAmount" style="width: 150px" placeholder="如 200" /></NFormItem>
            </div>
            <div v-if="isOKXSelected" class="form-row">
              <NFormItem label="划转类型"><NSelect v-model:value="okxTransferType" style="width: 240px" :options="okxTransferTypeOptions" /></NFormItem>
              <NFormItem v-if="showSubAccountInput" label="子账户" required><NInput v-model:value="okxSubAccount" style="width: 280px" placeholder="请输入子账户名称/邮箱" /></NFormItem>
            </div>
            <NSpace><NButton type="primary" :loading="transferLoading" :disabled="!!supportAlert" @click="submitTransfer">提交划转申请</NButton></NSpace>
          </NForm>
        </NCard>

        <NDivider style="margin: 0" />
        <NTabs v-model:value="activeTab" type="line" animated>
          <NTabPane name="account-withdraw" tab="账户提币记录"><NDataTable :columns="accountColumns" :data="accountWithdrawRecords" :pagination="{ pageSize: 10 }" size="small" :bordered="false" /></NTabPane>
          <NTabPane name="transfer" tab="划转记录"><NDataTable :columns="transferColumns" :data="transferRecords" :loading="transferRecordLoading" :pagination="{ pageSize: 10 }" size="small" :bordered="false" /></NTabPane>
          <NTabPane name="address" tab="地址簿">
            <NSpace vertical :size="12">
              <NSpace :size="12" wrap>
                <NSelect v-model:value="addressBookCoin" style="width: 220px" clearable placeholder="币种筛选(可选)" :options="withdrawCoinOptions" :loading="balanceLoading" filterable />
                <NButton :loading="addressLoading" @click="fetchAddressBook()">刷新地址簿</NButton>
                <NCheckbox v-model:checked="whitelistOnly">仅白名单</NCheckbox>
              </NSpace>
              <NDataTable :columns="addressColumns" :data="filteredAddressBookEntries" :loading="addressLoading" :pagination="{ pageSize: 10 }" size="small" :bordered="false" />
            </NSpace>
          </NTabPane>
          <NTabPane name="local-withdraw" tab="本地提币记录"><NDataTable :columns="localColumns" :data="localWithdrawRecords" :pagination="{ pageSize: 10 }" size="small" :bordered="false" /></NTabPane>
          <NTabPane name="deposit" tab="充值地址">
            <NSpace vertical :size="12">
              <NSpace :size="12" align="center" wrap>
                <NSelect v-model:value="depositCoin" style="width: 210px" :options="withdrawCoinOptions" filterable tag placeholder="选择或输入币种" />
                <NSelect v-model:value="depositNetwork" style="width: 300px" :options="depositNetworkOptions" :loading="depositNetworkLoading" placeholder="选择网络" />
                <NButton type="primary" :loading="depositAddressLoading" :disabled="!!supportAlert" @click="queryDepositAddress">查询地址</NButton>
              </NSpace>
              <NText depth="3" style="font-size: 12px">查的是顶部所选账户的充值地址。A 号转 B 号：顶部先选 B 号查地址、复制，再切回 A 号在上面「提币申请」里粘贴，网络选同一个。</NText>
              <NAlert v-if="depositAddresses.length && depositNeedTag" type="warning" :bordered="false">这个网络需要 Memo / Tag：转入时必须同时填写下面的 Memo，否则可能无法到账。</NAlert>
              <div v-for="(d, i) in depositAddresses" :key="i" class="deposit-box">
                <div class="deposit-line"><span class="deposit-label">账户</span><span>{{ depositQueriedFor }}</span></div>
                <div class="deposit-line"><span class="deposit-label">币种 / 网络</span><span>{{ d.coin }} / {{ d.chain }}</span></div>
                <div class="deposit-line">
                  <span class="deposit-label">地址</span>
                  <span class="deposit-value">{{ d.address }}</span>
                  <NButton size="tiny" @click="copyText(d.address, '地址')">复制</NButton>
                </div>
                <div v-if="d.tag" class="deposit-line">
                  <span class="deposit-label">Memo / Tag</span>
                  <span class="deposit-value">{{ d.tag }}</span>
                  <NButton size="tiny" @click="copyText(d.tag, 'Memo')">复制</NButton>
                </div>
              </div>
            </NSpace>
          </NTabPane>
        </NTabs>
      </NSpace>
    </NCard>
  </div>
</template>

<style scoped>
.exchange-wallet-page { max-width: 1400px; }
.form-row { display: flex; flex-wrap: wrap; align-items: center; gap: 12px 16px; margin-bottom: 12px; }
.form-hints { margin: -4px 0 12px; font-size: 12px; line-height: 20px; color: var(--n-text-color-3, #999); }
.deposit-box { border: 1px solid var(--n-border-color, #e0e0e6); border-radius: 4px; padding: 10px 14px; max-width: 820px; }
.deposit-line { display: flex; align-items: center; gap: 10px; line-height: 28px; }
.deposit-label { width: 90px; flex-shrink: 0; color: var(--n-text-color-3, #999); }
.deposit-value { font-family: monospace; font-size: 14px; word-break: break-all; user-select: all; }
</style>
