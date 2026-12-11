<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NCheckbox,
  NForm,
  NFormItem,
  NIcon,
  NInput,
  NRadioButton,
  NRadioGroup,
  NSelect,
  NSpace,
  NSpin,
  NTable,
  NTag,
  NText,
  useDialog,
  useMessage,
} from 'naive-ui'
import { RefreshOutline, SwapHorizontalOutline } from '@vicons/ionicons5'
import { AssetService } from '@services/index'
import {
  AccountType as BindingAccountType,
  SubAccountTransferDirection as BindingDirection,
  SubAccountTransferOrderRequest as BindingSubTransferRequest,
} from '@models'
import type {
  APIKey,
  AccountType as UIAccountType,
  SubAccountTransferDirection,
  SubMasterTransferPair,
  SubMasterTransferSkipped,
} from '@/types'
import { ACCOUNT_TYPE_LABELS } from '@/types'
import { useLogStore } from '@/stores/log'

const props = defineProps<{
  pairs: SubMasterTransferPair[]
  skipped: SubMasterTransferSkipped[]
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'success', results: any[]): void
}>()

const message = useMessage()
const dialog = useDialog()
const logStore = useLogStore()

const DECIMAL_SCALE = 18
const SCALE_FACTOR = BigInt('1' + '0'.repeat(DECIMAL_SCALE))

function parseDecimal(text: string | null | undefined): bigint | null {
  const value = (text || '').trim()
  if (!/^\d+(\.\d+)?$/.test(value)) return null
  const [intPart, fracPart = ''] = value.split('.')
  const fracPadded = (fracPart + '0'.repeat(DECIMAL_SCALE)).slice(0, DECIMAL_SCALE)
  return BigInt(intPart) * SCALE_FACTOR + BigInt(fracPadded)
}

function formatDecimal(value: bigint, maxDecimals = 8): string {
  const intPart = value / SCALE_FACTOR
  const fracFull = (value % SCALE_FACTOR).toString().padStart(DECIMAL_SCALE, '0')
  const frac = fracFull.slice(0, maxDecimals).replace(/0+$/, '')
  return frac ? `${intPart}.${frac}` : intPart.toString()
}

const SUB_TRANSFER_ACCOUNTS: UIAccountType[] = ['spot', 'futures']
const accountOptions = SUB_TRANSFER_ACCOUNTS.map((value) => ({
  label: ACCOUNT_TYPE_LABELS[value],
  value,
}))

const coinOptions = [
  { label: 'USDT', value: 'USDT' },
  { label: 'USDC', value: 'USDC' },
  { label: 'BTC', value: 'BTC' },
  { label: 'ETH', value: 'ETH' },
  { label: 'BNB', value: 'BNB' },
]

const direction = ref<SubAccountTransferDirection>('sub_to_master')
const coin = ref('USDT')
const fromAccount = ref<UIAccountType>('spot')
const toAccount = ref<UIAccountType>('spot')
const unifiedAmount = ref('')
const submitting = ref(false)

const isCollect = computed(() => direction.value === 'sub_to_master')
const sourceSideName = computed(() => (isCollect.value ? '子账户' : '主账户'))
const targetSideName = computed(() => (isCollect.value ? '主账户' : '子账户'))

interface PanelRow {
  pair: SubMasterTransferPair
  checked: boolean
  amount: string
  available: string | null
  availableLoading: boolean
  availableError: string
  resultStatus: '' | 'success' | 'error'
  resultMessage: string
}

interface MasterBalance {
  master: APIKey
  available: string | null
  loading: boolean
  error: string
}

const rows = ref<PanelRow[]>([])
const masterBalances = ref<Record<number, MasterBalance>>({})

let balanceRequestSeq = 0

watch(
  () => props.pairs,
  (pairs) => {
    rows.value = pairs.map((pair) => ({
      pair,
      checked: !!pair.sub_email,
      amount: '',
      available: null,
      availableLoading: false,
      availableError: '',
      resultStatus: '',
      resultMessage: '',
    }))
    void refreshBalances()
  },
  { immediate: true },
)

watch([direction, coin, fromAccount], () => {
  for (const row of rows.value) {
    row.resultStatus = ''
    row.resultMessage = ''
  }
  void refreshBalances()
})

async function refreshBalances() {
  const seq = ++balanceRequestSeq
  const queryCoin = (coin.value || '').trim().toUpperCase()
  const account = fromAccount.value as BindingAccountType

  if (!queryCoin) return

  if (isCollect.value) {
    masterBalances.value = {}
    const tasks = rows.value.map(async (row) => {
      row.availableLoading = true
      row.availableError = ''
      try {
        const value = await AssetService.GetTransferableAmount(row.pair.sub.id, queryCoin, account)
        if (seq !== balanceRequestSeq) return
        row.available = value
      } catch (error: any) {
        if (seq !== balanceRequestSeq) return
        row.available = null
        row.availableError = error?.message || '查询失败'
      } finally {
        if (seq === balanceRequestSeq) row.availableLoading = false
      }
    })
    await Promise.all(tasks)
    return
  }

  const balances: Record<number, MasterBalance> = {}
  for (const row of rows.value) {
    row.available = null
    row.availableError = ''
    row.availableLoading = false
    if (!balances[row.pair.master.id]) {
      balances[row.pair.master.id] = { master: row.pair.master, available: null, loading: true, error: '' }
    }
  }
  masterBalances.value = balances

  const tasks = Object.values(masterBalances.value).map(async (item) => {
    try {
      const value = await AssetService.GetTransferableAmount(item.master.id, queryCoin, account)
      if (seq !== balanceRequestSeq) return
      item.available = value
    } catch (error: any) {
      if (seq !== balanceRequestSeq) return
      item.available = null
      item.error = error?.message || '查询失败'
    } finally {
      if (seq === balanceRequestSeq) item.loading = false
    }
  })
  await Promise.all(tasks)
}

const masterSummaries = computed(() => {
  return Object.values(masterBalances.value).map((item) => {
    let total = BigInt(0)
    for (const row of rows.value) {
      if (!row.checked || row.pair.master.id !== item.master.id) continue
      const amount = parseDecimal(row.amount)
      if (amount !== null) total += amount
    }
    const available = parseDecimal(item.available)
    const exceeded = available !== null && total > available
    return { ...item, total, exceeded }
  })
})

function rowProblem(row: PanelRow): string {
  if (!row.checked) return ''
  if (!row.pair.sub_email) return '未填子账户邮箱'
  const amount = parseDecimal(row.amount)
  if (amount === null) return row.amount.trim() ? '数量格式不对' : '未填数量'
  if (amount <= BigInt(0)) return '数量必须大于 0'

  if (isCollect.value) {
    if (row.availableLoading) return '正在查余额'
    const available = parseDecimal(row.available)
    if (available === null) return '余额未知,不能划转'
    if (amount > available) return '超出可用余额'
    return ''
  }

  const summary = masterSummaries.value.find((s) => s.master.id === row.pair.master.id)
  if (!summary || summary.loading) return '正在查主账户余额'
  if (summary.available === null) return '主账户余额未知,不能划转'
  if (summary.exceeded) return '主账户余额不足'
  return ''
}

const checkedRows = computed(() => rows.value.filter((row) => row.checked))
const hasProblem = computed(() => checkedRows.value.some((row) => rowProblem(row) !== ''))

const checkedTotal = computed(() => {
  let total = BigInt(0)
  for (const row of checkedRows.value) {
    const amount = parseDecimal(row.amount)
    if (amount !== null) total += amount
  }
  return total
})

const allChecked = computed(() => {
  const selectable = rows.value.filter((row) => !!row.pair.sub_email)
  return selectable.length > 0 && selectable.every((row) => row.checked)
})

function toggleAll(value: boolean) {
  for (const row of rows.value) {
    if (row.pair.sub_email) row.checked = value
  }
}

function applyUnifiedAmount() {
  const amount = parseDecimal(unifiedAmount.value)
  if (amount === null || amount <= BigInt(0)) {
    message.warning('请输入有效的统一数量')
    return
  }
  for (const row of checkedRows.value) {
    row.amount = unifiedAmount.value.trim()
  }
}

function fillAllAvailable() {
  for (const row of checkedRows.value) {
    const available = parseDecimal(row.available)
    if (available !== null) row.amount = formatDecimal(available)
  }
}

function swapAccounts() {
  const temp = fromAccount.value
  fromAccount.value = toAccount.value
  toAccount.value = temp
}

function handleSubmit() {
  const targets = checkedRows.value
  if (targets.length === 0) {
    message.warning('请至少勾选一个子账户')
    return
  }
  if (hasProblem.value) {
    message.warning('有子账户的数量或余额不满足条件,请先处理标红的行')
    return
  }

  const queryCoin = coin.value.trim().toUpperCase()
  const directionText = isCollect.value ? '子账户 → 主账户(归集)' : '主账户 → 子账户(分发)'
  const routeText = `${sourceSideName.value}${ACCOUNT_TYPE_LABELS[fromAccount.value]} → ${targetSideName.value}${ACCOUNT_TYPE_LABELS[toAccount.value]}`

  dialog.warning({
    title: '确认子母账户划转',
    content: () =>
      h(
        'div',
        { style: 'white-space: pre-line' },
        `${directionText}\n${routeText}\n共 ${targets.length} 笔,合计 ${formatDecimal(checkedTotal.value)} ${queryCoin}`,
      ),
    positiveText: '确认划转',
    negativeText: '取消',
    onPositiveClick: () => {
      void doSubmit(targets, queryCoin)
    },
  })
}

async function doSubmit(targets: PanelRow[], queryCoin: string) {
  submitting.value = true
  try {
    const reqs = targets.map(
      (row) =>
        new BindingSubTransferRequest({
          sub_key_id: row.pair.sub.id,
          direction: direction.value as BindingDirection,
          coin: queryCoin,
          amount: row.amount.trim(),
          from: fromAccount.value as BindingAccountType,
          to: toAccount.value as BindingAccountType,
        }),
    )
    logStore.info('wallet', `发起子母划转: ${queryCoin} ${targets.length} 笔`, `${direction.value} ${fromAccount.value} -> ${toAccount.value}`)

    const results = await AssetService.BatchSubAccountTransfer(reqs)

    let successCount = 0
    targets.forEach((row, index) => {
      const result = results[index]
      if (result?.success) {
        successCount++
        row.resultStatus = 'success'
        row.resultMessage = result.message
        row.checked = false
      } else {
        row.resultStatus = 'error'
        row.resultMessage = result?.message || '未知错误'
      }
    })

    const failCount = targets.length - successCount
    if (failCount === 0) {
      message.success(`子母划转全部成功 (${successCount}/${targets.length})`)
      logStore.success('wallet', `子母划转完成: ${successCount}/${targets.length}`)
    } else {
      message.warning(`子母划转完成: ${successCount} 成功, ${failCount} 失败`)
      logStore.warning('wallet', `子母划转部分失败: 成功 ${successCount}, 失败 ${failCount}`)
    }
    emit('success', results)
  } catch (error: any) {
    message.error(`子母划转失败: ${error?.message || '未知错误'}`)
    logStore.error('wallet', '子母划转失败', error?.message || '未知错误')
  } finally {
    submitting.value = false
    void refreshBalances()
  }
}
</script>

<template>
  <div>
    <NAlert type="info" :bordered="false" style="margin-bottom: 12px">
      由主账户 API 发起(需在币安为主账户 API 开启「允许万向划转」权限)。只能在子账户和它所属的主账户之间划转,不同主账户之间不能互转。
    </NAlert>

    <NAlert v-if="skipped.length" type="warning" :bordered="false" style="margin-bottom: 12px">
      以下 {{ skipped.length }} 个账户不参与子母划转:
      <span v-for="(item, idx) in skipped" :key="idx">
        {{ item.label }}({{ item.reason }}){{ idx < skipped.length - 1 ? '、' : '' }}
      </span>
    </NAlert>

    <NAlert v-if="pairs.length === 0" type="error" :bordered="false">
      当前选择里没有可划转的子母账户。请勾选子账户,或勾选一个下面有子账户的主账户。
    </NAlert>

    <template v-else>
      <NForm label-placement="left" label-width="70" :show-feedback="false">
        <NFormItem label="方向" style="margin-bottom: 12px">
          <NRadioGroup v-model:value="direction" size="small">
            <NRadioButton value="sub_to_master">子账户 → 主账户(归集)</NRadioButton>
            <NRadioButton value="master_to_sub">主账户 → 子账户(分发)</NRadioButton>
          </NRadioGroup>
        </NFormItem>

        <NFormItem label="币种" style="margin-bottom: 12px">
          <NSelect
            v-model:value="coin"
            :options="coinOptions"
            filterable
            tag
            style="width: 160px"
            placeholder="选择或输入币种"
          />
        </NFormItem>

        <NFormItem label="账户" style="margin-bottom: 12px">
          <div class="route-row">
            <NText depth="3">{{ sourceSideName }}</NText>
            <NSelect v-model:value="fromAccount" :options="accountOptions" style="width: 130px" />
            <NButton quaternary circle size="small" title="交换源/目标账户类型" @click="swapAccounts">
              <template #icon>
                <NIcon :component="SwapHorizontalOutline" />
              </template>
            </NButton>
            <NText depth="3">{{ targetSideName }}</NText>
            <NSelect v-model:value="toAccount" :options="accountOptions" style="width: 130px" />
          </div>
        </NFormItem>

        <NFormItem label="数量" style="margin-bottom: 12px">
          <div class="route-row">
            <NInput v-model:value="unifiedAmount" placeholder="统一数量" style="width: 160px">
              <template #suffix>
                <NText depth="3">{{ coin }}</NText>
              </template>
            </NInput>
            <NButton size="small" @click="applyUnifiedAmount">填入已勾选</NButton>
            <NButton v-if="isCollect" size="small" @click="fillAllAvailable">全部可用</NButton>
          </div>
        </NFormItem>
      </NForm>

      <div v-if="!isCollect" class="master-summary">
        <div v-for="item in masterSummaries" :key="item.master.id">
          <NText strong>{{ item.master.label }}</NText>
          <NText depth="3"> · {{ ACCOUNT_TYPE_LABELS[fromAccount] }}可划转:</NText>
          <NSpin v-if="item.loading" :size="12" />
          <NText v-else-if="item.error" type="error">{{ item.error }}</NText>
          <NText v-else>{{ item.available }} {{ coin }}</NText>
          <NText depth="3"> · 本次合计:</NText>
          <NText :type="item.exceeded ? 'error' : 'default'">{{ formatDecimal(item.total) }} {{ coin }}</NText>
          <NText v-if="item.exceeded" type="error">(超出可用)</NText>
        </div>
      </div>

      <NTable size="small" :single-line="false" class="pair-table">
        <thead>
          <tr>
            <th style="width: 36px">
              <NCheckbox :checked="allChecked" @update:checked="toggleAll" />
            </th>
            <th>子账户</th>
            <th>主账户</th>
            <th v-if="isCollect">可划转({{ ACCOUNT_TYPE_LABELS[fromAccount] }})</th>
            <th style="width: 160px">划转数量</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.pair.sub.id">
            <td>
              <NCheckbox v-model:checked="row.checked" :disabled="!row.pair.sub_email" />
            </td>
            <td>
              <div>{{ row.pair.sub.label }}</div>
              <NText depth="3" style="font-size: 12px">{{ row.pair.sub_email || '未填邮箱' }}</NText>
            </td>
            <td>{{ row.pair.master.label }}</td>
            <td v-if="isCollect">
              <NSpin v-if="row.availableLoading" :size="12" />
              <NText v-else-if="row.availableError" type="error" style="font-size: 12px">{{ row.availableError }}</NText>
              <NText v-else>{{ row.available ?? '-' }}</NText>
            </td>
            <td>
              <NInput v-model:value="row.amount" size="small" placeholder="数量" :disabled="!row.checked" />
            </td>
            <td>
              <NTag v-if="row.resultStatus === 'success'" type="success" size="small" :bordered="false">
                {{ row.resultMessage }}
              </NTag>
              <NText v-else-if="row.resultStatus === 'error'" type="error" style="font-size: 12px">
                {{ row.resultMessage }}
              </NText>
              <NText v-else-if="rowProblem(row)" type="warning" style="font-size: 12px">{{ rowProblem(row) }}</NText>
              <NText v-else-if="row.checked" depth="3" style="font-size: 12px">待划转</NText>
            </td>
          </tr>
        </tbody>
      </NTable>
    </template>

    <div class="panel-footer">
      <NText depth="3">
        已勾选 {{ checkedRows.length }} 笔,合计 {{ formatDecimal(checkedTotal) }} {{ coin }}
      </NText>
      <NSpace>
        <NButton @click="emit('close')">关闭</NButton>
        <NButton :disabled="pairs.length === 0" @click="refreshBalances">
          <template #icon>
            <NIcon :component="RefreshOutline" />
          </template>
          刷新余额
        </NButton>
        <NButton
          type="primary"
          :loading="submitting"
          :disabled="pairs.length === 0 || checkedRows.length === 0 || hasProblem"
          @click="handleSubmit"
        >
          确认子母划转 ({{ checkedRows.length }})
        </NButton>
      </NSpace>
    </div>
  </div>
</template>

<style scoped>
.route-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.master-summary {
  margin-bottom: 8px;
  line-height: 1.8;
}

.pair-table {
  margin-bottom: 12px;
}

.panel-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
</style>
