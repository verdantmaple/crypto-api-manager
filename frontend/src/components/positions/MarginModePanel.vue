<script setup lang="ts">

import { computed, h, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NCheckbox,
  NCheckboxGroup,
  NDataTable,
  NEmpty,
  NInput,
  NInputNumber,
  NProgress,
  NRadioButton,
  NRadioGroup,
  NSpace,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import { Events as WailsEvents } from '@wailsio/runtime'
import { MarginModeService } from '@services/index'
import { MarginModeRequest, type MarginModeAccountResult, type MarginModeFailure, type MarginModeJobState } from '@services/models'
import { useAuthStore } from '@/stores/auth'
import { useAPIStore } from '@/stores/api'
import { useAccountGroups } from '@/composables/useAccountGroups'
import { formatBeijing } from '@/composables/beijingTime'

const props = defineProps<{
  selectedAccount: string
  active: boolean
}>()

const authStore = useAuthStore()
const apiStore = useAPIStore()
const dialog = useDialog()
const message = useMessage()
const { groups: accountGroups } = useAccountGroups()

const EVENT_PROGRESS = 'margin-mode:progress'
const STORAGE_KEY = 'marginModePanel.form'

interface MarginAccountOption {
  groupKey: string
  name: string
  primaryId: number
  isSub: boolean
  parentGroupKey: string | null
}

const accountOptions = computed<MarginAccountOption[]>(() => {
  const list: MarginAccountOption[] = []
  for (const g of accountGroups.value) {
    if (String(g.exchange).toLowerCase() !== 'binance' || !g.isActive) continue
    const primary = apiStore.apiKeys.find((k) => k.id === g.primaryId)
    if (!primary) continue
    list.push({ groupKey: g.groupKey, name: g.name, primaryId: g.primaryId, isSub: !!g.parentGroupKey, parentGroupKey: g.parentGroupKey })
  }
  return list
})

const checkedKeys = ref<string[]>([])

function presetChecked() {
  const selected = props.selectedAccount
  if (selected === 'all') {
    checkedKeys.value = accountOptions.value.map((a) => a.groupKey)
    return
  }
  checkedKeys.value = accountOptions.value
    .filter((a) => a.groupKey === selected || a.parentGroupKey === selected)
    .map((a) => a.groupKey)
}

watch(() => props.selectedAccount, () => {
  if (!running.value) presetChecked()
})

let presetDone = false
watch(accountOptions, (list) => {
  if (!presetDone && list.length > 0) {
    presetDone = true
    presetChecked()
    return
  }
  const valid = new Set(list.map((a) => a.groupKey))
  checkedKeys.value = checkedKeys.value.filter((k) => valid.has(k))
}, { immediate: true })

function checkAll() {
  checkedKeys.value = accountOptions.value.map((a) => a.groupKey)
}
function checkNone() {
  checkedKeys.value = []
}

const marginType = ref<'' | 'ISOLATED' | 'CROSSED'>('ISOLATED')
const changeLeverage = ref(true)
const leverage = ref<number | null>(10)
const symbolScope = ref<'all' | 'custom'>('all')
const symbolText = ref('')
const disableMultiAssets = ref(false)
const concurrency = ref<number | null>(1)
const ratePerSecond = ref<number | null>(10)

function loadForm() {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return
    const f = JSON.parse(raw)
    if (f.marginType === '' || f.marginType === 'ISOLATED' || f.marginType === 'CROSSED') marginType.value = f.marginType
    if (typeof f.changeLeverage === 'boolean') changeLeverage.value = f.changeLeverage
    if (typeof f.leverage === 'number' && f.leverage >= 1 && f.leverage <= 125) leverage.value = f.leverage
    if (f.symbolScope === 'all' || f.symbolScope === 'custom') symbolScope.value = f.symbolScope
    if (typeof f.symbolText === 'string') symbolText.value = f.symbolText
    if (typeof f.concurrency === 'number' && f.concurrency >= 1 && f.concurrency <= 20) concurrency.value = f.concurrency
    if (typeof f.ratePerSecond === 'number' && f.ratePerSecond >= 1 && f.ratePerSecond <= 30) ratePerSecond.value = f.ratePerSecond
  } catch {
  }
}
loadForm()

watch([marginType, changeLeverage, leverage, symbolScope, symbolText, concurrency, ratePerSecond], () => {
  localStorage.setItem(STORAGE_KEY, JSON.stringify({
    marginType: marginType.value,
    changeLeverage: changeLeverage.value,
    leverage: leverage.value,
    symbolScope: symbolScope.value,
    symbolText: symbolText.value,
    concurrency: concurrency.value,
    ratePerSecond: ratePerSecond.value,
  }))
})

const marginTypeOptions = [
  { label: '不改', value: '' },
  { label: '逐仓', value: 'ISOLATED' },
  { label: '全仓', value: 'CROSSED' },
]

function parseSymbolText(text: string): string[] {
  return text.split(/[\s,，;；、]+/).map((s) => s.trim()).filter((s) => s !== '')
}

function targetText(mt: string, lev: number, offMulti = false): string {
  let mode = mt === 'ISOLATED' ? '逐仓' : mt === 'CROSSED' ? '全仓' : '模式不改'
  if (offMulti) mode += '(先关闭联合保证金)'
  return lev > 0 ? `${mode} ${lev}x` : `${mode}、倍数不改`
}

function buildRequest(): { req?: MarginModeRequest; error?: string } {
  const idByKey = new Map(accountOptions.value.map((a) => [a.groupKey, a.primaryId]))
  const ids = checkedKeys.value.map((k) => idByKey.get(k)).filter((id): id is number => !!id)
  if (ids.length === 0) return { error: '请至少勾选一个账户' }
  const lev = changeLeverage.value ? Number(leverage.value || 0) : 0
  if (changeLeverage.value && (!Number.isInteger(lev) || lev < 1 || lev > 125)) return { error: '杠杆倍数必须是 1 ~ 125 的整数' }
  if (marginType.value === '' && lev === 0) return { error: '保证金模式和杠杆倍数至少要改一项' }
  let symbols: string[] = []
  if (symbolScope.value === 'custom') {
    symbols = parseSymbolText(symbolText.value)
    if (symbols.length === 0) return { error: '请填写要改的币种' }
  }
  return {
    req: new MarginModeRequest({
      api_key_ids: ids,
      margin_type: marginType.value,
      leverage: lev,
      symbols,
      disable_multi_assets: marginType.value === 'ISOLATED' && disableMultiAssets.value,
      concurrency: Number(concurrency.value || 1),
      rate_per_second: Number(ratePerSecond.value || 10),
    }),
  }
}

const job = ref<MarginModeJobState | null>(null)
const starting = ref(false)
const running = computed(() => !!job.value?.running)

function applyState(state: MarginModeJobState | null) {
  if (!state) return
  if (job.value && state.job_id < job.value.job_id) return
  job.value = state
}

async function start(dryRun: boolean) {
  const built = buildRequest()
  if (!built.req) {
    message.warning(built.error || '参数不对')
    return
  }
  if (!authStore.userId) return
  const req = built.req

  if (dryRun) {
    await submit(req, true)
    return
  }

  const scope = symbolScope.value === 'all' ? '全部 USDT 永续合约' : `指定的 ${req.symbols.length} 个币种`
  dialog.warning({
    title: '确认批量设置',
    content: `将对 ${req.api_key_ids.length} 个账户的${scope}设置为「${targetText(req.margin_type, req.leverage, req.disable_multi_assets)}」。\n`
      + `同时处理 ${req.concurrency} 个账户,每个出口每秒最多 ${req.rate_per_second} 次请求(同一代理的账户合计)。\n`
      + '只改和目标不一样的币;某个币最高倍数低于目标时,自动用它的最高倍数。\n'
      + (req.disable_multi_assets
        ? '⚠ 会先关闭联合保证金:关闭后只有 USDT 算 USDT 合约的保证金,BNB、BTC 等不再计入,有持仓的账户可用保证金会变少。\n'
        : '')
      + '改动立刻生效,会影响正在使用这些账户的其它程序。建议先点「预览」看要改多少。',
    style: 'white-space: pre-line',
    positiveText: '开始执行',
    negativeText: '取消',
    onPositiveClick: () => { submit(req, false) },
  })
}

async function submit(req: MarginModeRequest, dryRun: boolean) {
  starting.value = true
  try {
    await MarginModeService.StartMarginMode(authStore.userId!, req, dryRun)
    applyState(await MarginModeService.GetMarginModeState())
  } catch (e: any) {
    message.error(`启动失败:${e?.message || e}`)
  } finally {
    starting.value = false
  }
}

async function cancel() {
  try {
    await MarginModeService.CancelMarginMode()
    message.info('已请求取消,当前请求结束后停止')
  } catch (e: any) {
    message.error(`取消失败:${e?.message || e}`)
  }
}

const totals = computed(() => {
  let toChange = 0
  let handled = 0
  let changed = 0
  let failed = 0
  for (const a of job.value?.accounts || []) {
    toChange += a.margin_to_change + a.leverage_to_change
    changed += a.margin_changed + a.leverage_changed
    failed += a.margin_failed + a.leverage_failed
  }
  handled = changed + failed
  return { toChange, handled, changed, failed }
})

const progressPercent = computed(() => {
  const accounts = job.value?.accounts || []
  if (accounts.length === 0) return 0
  const finishedAccounts = accounts.filter((a) => a.status === 'done' || a.status === 'failed' || a.status === 'cancelled').length
  return Math.min(100, Math.round((finishedAccounts / accounts.length) * 100))
})

const statusText = computed(() => {
  const j = job.value
  if (!j) return ''
  const kind = j.dry_run ? '预览' : '执行'
  const target = targetText(j.margin_type, j.leverage, j.disable_multi_assets)
  const scope = j.symbol_scope === 'custom' ? '指定币种' : '全部 USDT 永续'
  const speed = `并发 ${j.concurrency || 1} 个账户,每个出口每秒 ${j.rate_per_second || 10} 次`
  if (j.running) return `${kind}中:${target},${scope},${speed};已发 ${j.request_count} 次请求`
  let text = `${kind}完成:${target},${scope};共 ${j.request_count} 次请求`
  if (j.finished_at) text += `,结束于 ${formatBeijing(j.finished_at)}`
  if (j.cancelled) text += ';已取消'
  return text
})

const ACCOUNT_STATUS_TEXT: Record<string, { text: string; type: 'default' | 'info' | 'success' | 'error' | 'warning' }> = {
  waiting: { text: '等待', type: 'default' },
  running: { text: '进行中', type: 'info' },
  done: { text: '完成', type: 'success' },
  failed: { text: '失败', type: 'error' },
  cancelled: { text: '未完成', type: 'warning' },
}

function weightCell(r: MarginModeAccountResult) {
  if (!job.value?.running || r.status !== 'running' || !r.egress) return '—'
  const type = r.used_weight >= 2200 ? 'error' : r.used_weight >= 1800 ? 'warning' : 'default'
  return h(NText, { type, title: `出口:${r.egress}(同一出口的账户共享这个额度)` }, () => `${r.used_weight} / 2400`)
}

function countCell(toChange: number, changed: number, failed: number, dryRun: boolean) {
  if (dryRun) return String(toChange)
  const parts = [h('span', `${changed} / ${toChange}`)]
  if (failed > 0) parts.push(h(NText, { type: 'error', style: 'margin-left: 6px' }, () => `失败 ${failed}`))
  return h('span', parts)
}

const accountColumns = computed<DataTableColumns<MarginModeAccountResult>>(() => {
  const dryRun = !!job.value?.dry_run
  return [
    { title: '账户', key: 'account_name', width: 150, ellipsis: { tooltip: true }, render: (r) => r.account_name || `记录 ${r.api_key_id}` },
    {
      title: '状态', key: 'status', width: 80,
      render: (r) => {
        const s = ACCOUNT_STATUS_TEXT[r.status] || { text: r.status, type: 'default' as const }
        return h(NTag, { size: 'small', type: s.type, bordered: false }, () => s.text)
      },
    },
    { title: '币种数', key: 'symbol_count', width: 80 },
    {
      title: dryRun ? '要改模式' : '改模式 已改/要改', key: 'margin', width: 150,
      render: (r) => countCell(r.margin_to_change, r.margin_changed, r.margin_failed, dryRun),
    },
    {
      title: dryRun ? '要改倍数' : '改倍数 已改/要改', key: 'leverage', width: 150,
      render: (r) => countCell(r.leverage_to_change, r.leverage_changed, r.leverage_failed, dryRun),
    },
    {
      title: '说明', key: 'message', minWidth: 200, ellipsis: { tooltip: true },
      render: (r) => [r.multi_assets_result, r.message].filter((t) => !!t).join(';'),
    },
    { title: '限频(本分钟权重)', key: 'used_weight', width: 140, render: (r) => weightCell(r) },
  ]
})

const ACTION_TEXT: Record<string, string> = { account: '账户', margin: '改模式', leverage: '改倍数', multi_assets: '关闭联合保证金' }

const failureColumns: DataTableColumns<MarginModeFailure> = [
  { title: '账户', key: 'account_name', width: 140 },
  { title: '币种', key: 'symbol', width: 120, render: (r) => r.symbol || '—' },
  { title: '动作', key: 'action', width: 120, render: (r) => ACTION_TEXT[r.action] || r.action },
  { title: '错误码', key: 'code', width: 80, render: (r) => (r.code ? String(r.code) : '—') },
  { title: '原因', key: 'message', minWidth: 260, ellipsis: { tooltip: true } },
]

async function copyFailures() {
  const list = job.value?.failures || []
  if (list.length === 0) return
  const lines = ['账户\t币种\t动作\t错误码\t原因']
  for (const f of list) {
    lines.push([f.account_name, f.symbol || '', ACTION_TEXT[f.action] || f.action, f.code ? String(f.code) : '', f.message].join('\t'))
  }
  try {
    await navigator.clipboard.writeText(lines.join('\n'))
    message.success(`已复制 ${list.length} 条失败明细`)
  } catch {
    message.error('复制失败')
  }
}

let offProgress: (() => void) | null = null

onMounted(async () => {
  offProgress = WailsEvents.On(EVENT_PROGRESS, (event: any) => {
    applyState((event?.data ?? event) as MarginModeJobState)
  })
  try {
    applyState(await MarginModeService.GetMarginModeState())
  } catch {
  }
})

onUnmounted(() => {
  if (offProgress) offProgress()
  offProgress = null
})
</script>

<template>
  <div class="margin-panel">
    <NAlert type="info" :show-icon="false" class="margin-tip">
      只改币安 U 本位 <b>USDT 永续</b>合约;按出口限速(默认每秒 10 次);只改和目标不一样的币,已经符合的不发请求。
      某个币的最高倍数低于目标时,自动用它的最高倍数。有持仓 / 挂单的币不能改保证金模式,失败会列在下面并写进运行日志。
    </NAlert>

    <div class="form-row">
      <span class="form-label">账户</span>
      <NSpace :size="8" align="center">
        <NText depth="3">已选 {{ checkedKeys.length }} / {{ accountOptions.length }}</NText>
        <NButton size="tiny" :disabled="running" @click="checkAll">全选</NButton>
        <NButton size="tiny" :disabled="running" @click="checkNone">全不选</NButton>
      </NSpace>
    </div>
    <div class="account-box">
      <NEmpty v-if="accountOptions.length === 0" size="small" description="没有可用的币安账户(需要启用的币安 API Key)" />
      <NCheckboxGroup v-else v-model:value="checkedKeys" :disabled="running">
        <div class="account-grid">
          <NCheckbox v-for="a in accountOptions" :key="a.groupKey" :value="a.groupKey">
            {{ a.name }}
            <NTag v-if="a.isSub" size="tiny" :bordered="false" class="sub-tag">子账户</NTag>
          </NCheckbox>
        </div>
      </NCheckboxGroup>
    </div>

    <div class="form-row">
      <span class="form-label">保证金模式</span>
      <NRadioGroup v-model:value="marginType" size="small" :disabled="running">
        <NRadioButton v-for="o in marginTypeOptions" :key="o.value" :value="o.value">{{ o.label }}</NRadioButton>
      </NRadioGroup>
      <NCheckbox v-if="marginType === 'ISOLATED'" v-model:checked="disableMultiAssets" :disabled="running">
        执行前关闭联合保证金
      </NCheckbox>

      <span class="form-label gap-left">杠杆倍数</span>
      <NCheckbox v-model:checked="changeLeverage" :disabled="running">改倍数</NCheckbox>
      <NInputNumber
        v-model:value="leverage"
        size="small"
        :min="1"
        :max="125"
        :precision="0"
        :disabled="running || !changeLeverage"
        style="width: 110px"
      >
        <template #suffix>x</template>
      </NInputNumber>
    </div>

    <div class="form-row">
      <span class="form-label">币种范围</span>
      <NRadioGroup v-model:value="symbolScope" size="small" :disabled="running">
        <NRadioButton value="all">全部 USDT 永续</NRadioButton>
        <NRadioButton value="custom">指定币种</NRadioButton>
      </NRadioGroup>
    </div>
    <div v-if="symbolScope === 'custom'" class="form-row">
      <span class="form-label"></span>
      <NInput
        v-model:value="symbolText"
        type="textarea"
        :autosize="{ minRows: 2, maxRows: 5 }"
        :disabled="running"
        placeholder="逗号、空格或换行分隔,可以只写币名,例如:BTC, ETH, SOLUSDT"
        style="max-width: 640px"
      />
    </div>

    <div class="form-row">
      <span class="form-label">并发</span>
      <NInputNumber v-model:value="concurrency" size="small" :min="1" :max="20" :precision="0" :disabled="running" style="width: 90px" />
      <span class="unit-text">个账户</span>
      <span class="form-label gap-left">每个出口</span>
      <NInputNumber v-model:value="ratePerSecond" size="small" :min="1" :max="30" :precision="0" :disabled="running" style="width: 90px" />
      <span class="unit-text">次/秒</span>
      <NText depth="3" style="font-size: 12px">
        币安按出口 IP 限频(每分钟 2400 权重):同一代理的账户共享"每秒次数",并发只对走不同代理的账户提速
      </NText>
    </div>

    <div class="form-row">
      <span class="form-label"></span>
      <NSpace :size="8" align="center">
        <NButton size="small" :loading="starting" :disabled="running" @click="start(true)">预览</NButton>
        <NButton size="small" type="primary" :loading="starting" :disabled="running" @click="start(false)">开始执行</NButton>
        <NButton v-if="running" size="small" type="warning" @click="cancel">取消</NButton>
      </NSpace>
    </div>

    <template v-if="job">
      <div class="status-line">
        <NText>{{ statusText }}</NText>
        <NText v-if="!job.dry_run" depth="3" style="margin-left: 12px">
          修改 成功 {{ totals.changed }}、失败 {{ totals.failed }}、要改 {{ totals.toChange }}
        </NText>
        <NText v-else depth="3" style="margin-left: 12px">共要改 {{ totals.toChange }} 次</NText>
      </div>
      <NProgress v-if="job.running" type="line" :percentage="progressPercent" :show-indicator="false" style="margin: 4px 0 8px" />
      <NAlert v-if="job.stop_reason" type="error" :show-icon="false" class="margin-tip">{{ job.stop_reason }}</NAlert>
      <NAlert v-if="job.invalid_symbols && job.invalid_symbols.length > 0" type="warning" :show-icon="false" class="margin-tip">
        以下币种不是正在交易的 USDT 永续合约,已跳过:{{ job.invalid_symbols.join(', ') }}
      </NAlert>

      <NDataTable
        size="small"
        :columns="accountColumns"
        :data="job.accounts"
        :row-key="(r: MarginModeAccountResult) => r.api_key_id"
        :max-height="320"
      />

      <template v-if="job.failures && job.failures.length > 0">
        <div class="status-line" style="margin-top: 12px">
          <NText type="error">失败明细 {{ job.failures.length }} 条</NText>
          <NButton size="tiny" style="margin-left: 8px" @click="copyFailures">复制</NButton>
        </div>
        <NDataTable
          size="small"
          :columns="failureColumns"
          :data="job.failures"
          :max-height="320"
          virtual-scroll
        />
      </template>
    </template>
  </div>
</template>

<style scoped>
.margin-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.margin-tip {
  font-size: 12px;
}
.form-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
.form-label {
  width: 72px;
  flex-shrink: 0;
  font-size: 13px;
}
.gap-left {
  width: auto;
  margin-left: 16px;
}
.account-box {
  padding-left: 84px;
}
.account-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 18px;
  max-height: 160px;
  overflow-y: auto;
}
.unit-text {
  font-size: 13px;
  margin-left: -4px;
}
.sub-tag {
  margin-left: 4px;
}
.status-line {
  display: flex;
  align-items: center;
  font-size: 13px;
}
</style>
