<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NForm,
  NFormItem,
  NIcon,
  NInput,
  NModal,
  NRadioButton,
  NRadioGroup,
  NSpace,
  NSelect,
  NText,
  useDialog,
  useMessage,
} from 'naive-ui'
import { SwapHorizontalOutline } from '@vicons/ionicons5'
import { AssetService } from '@services/index'
import type {
  APIKey,
  AccountType as UIAccountType,
  SubMasterTransferPair,
  SubMasterTransferSkipped,
} from '@/types'
import SubMasterTransferPanel from '@/components/SubMasterTransferPanel.vue'
import { ACCOUNT_TYPE_LABELS } from '@/types'
import { useLogStore } from '@/stores/log'
import { usePositionStore } from '@/stores/position'
import {
  AccountType as BindingAccountType,
  TransferOrderRequest as BindingTransferOrderRequest,
} from '@models'

const props = withDefaults(
  defineProps<{
    show: boolean
    apiKeys: APIKey[]
    subMasterPairs?: SubMasterTransferPair[]
    subMasterSkipped?: SubMasterTransferSkipped[]
    accountKeyIds?: Record<number, number[]>
  }>(),
  {
    subMasterPairs: () => [],
    subMasterSkipped: () => [],
    accountKeyIds: () => ({}),
  },
)

const emit = defineEmits<{
  (e: 'update:show', value: boolean): void
  (e: 'success', results: any[]): void
}>()

const message = useMessage()
const dialog = useDialog()
const logStore = useLogStore()
const positionStore = usePositionStore()

const coin = ref('USDT')
const amount = ref('')
const fromAccount = ref<UIAccountType>('spot')
const toAccount = ref<UIAccountType>('futures')

const loading = ref(false)
const accountTypes = ref<UIAccountType[]>([])

type TransferMode = 'internal' | 'sub_master'
const transferMode = ref<TransferMode>('internal')
const isSubMasterMode = computed(() => transferMode.value === 'sub_master')
const modalStyle = computed(() => (isSubMasterMode.value ? 'width: 820px; max-width: 95vw' : 'width: 500px'))

const isBatch = computed(() => props.apiKeys.length > 1)
const modalTitle = computed(() => {
  if (isSubMasterMode.value) {
    return `子母账户划转 (${props.subMasterPairs.length} 个子账户)`
  }
  if (isBatch.value) {
    return `批量划转 (${props.apiKeys.length} 个 API)`
  }
  const key = props.apiKeys[0]
  return key ? `资金划转 - ${key.label}` : '资金划转'
})

const fromOptions = computed(() => {
  return accountTypes.value
    .filter((accountType) => accountType !== toAccount.value)
    .map((accountType) => ({
      label: ACCOUNT_TYPE_LABELS[accountType] || accountType,
      value: accountType,
    }))
})

const toOptions = computed(() => {
  return accountTypes.value
    .filter((accountType) => accountType !== fromAccount.value)
    .map((accountType) => ({
      label: ACCOUNT_TYPE_LABELS[accountType] || accountType,
      value: accountType,
    }))
})

const commonCoinOptions = [
  { label: 'USDT', value: 'USDT' },
  { label: 'USDC', value: 'USDC' },
  { label: 'BTC', value: 'BTC' },
  { label: 'ETH', value: 'ETH' },
  { label: 'BNB', value: 'BNB' },
  { label: 'SOL', value: 'SOL' },
]

function toBindingAccountType(accountType: UIAccountType): BindingAccountType {
  const map: Record<UIAccountType, BindingAccountType> = {
    spot: BindingAccountType.AccountSpot,
    futures: BindingAccountType.AccountFutures,
    funding: BindingAccountType.AccountFunding,
    margin: BindingAccountType.AccountMargin,
    coin_futures: BindingAccountType.AccountCoin,
  }
  return map[accountType]
}

function toUIAccountType(accountType: BindingAccountType | string): UIAccountType | null {
  const value = String(accountType)
  const allowed: UIAccountType[] = ['spot', 'futures', 'funding', 'margin', 'coin_futures']
  if (allowed.includes(value as UIAccountType)) {
    return value as UIAccountType
  }
  return null
}

interface AvailableInfo {
  key: APIKey
  known: boolean
  available: number
}

function accountIdsOf(key: APIKey): Set<number> {
  const ids = new Set<number>([key.id])
  const siblings = props.accountKeyIds[key.id] || []
  for (const id of siblings) {
    ids.add(id)
  }
  return ids
}

function safeAmount(value: string | undefined | null): number {
  const n = parseFloat(value || '0')
  return Number.isFinite(n) ? n : 0
}

function getAvailable(key: APIKey, accountType: UIAccountType, coinName: string): AvailableInfo {
  const ids = accountIdsOf(key)
  const target = (coinName || '').trim().toUpperCase()
  let available = 0

  if (accountType === 'spot') {
    for (const a of positionStore.spotAssets) {
      if (ids.has(a.api_key_id) && (a.asset || '').toUpperCase() === target) {
        available += safeAmount(a.free)
      }
    }
    return { key, known: true, available }
  }

  if (accountType === 'futures') {
    for (const a of positionStore.futuresAssets) {
      if (ids.has(a.api_key_id) && (a.asset || '').toUpperCase() === target) {
        available += safeAmount(a.available_balance)
      }
    }
    return { key, known: true, available }
  }

  if (accountType === 'funding') {
    for (const a of positionStore.fundingAssets) {
      if (ids.has(a.api_key_id) && (a.asset || '').toUpperCase() === target) {
        available += safeAmount(a.balance)
      }
    }
    return { key, known: true, available }
  }

  return { key, known: false, available: 0 }
}

const availableList = computed<AvailableInfo[]>(() => {
  return props.apiKeys.map((key) => getAvailable(key, fromAccount.value, coin.value))
})

const availableKnown = computed(() => availableList.value.length > 0 && availableList.value[0].known)

function formatAvailable(value: number): string {
  return String(parseFloat(value.toFixed(8)))
}

function fillMaxAmount() {
  if (availableList.value.length !== 1 || !availableKnown.value) return
  const value = availableList.value[0].available
  const truncated = Math.floor(value * 1e8) / 1e8
  amount.value = truncated > 0 ? formatAvailable(truncated) : ''
}

const insufficientList = computed<AvailableInfo[]>(() => {
  const want = safeAmount(amount.value)
  if (want <= 0) return []
  return availableList.value.filter((info) => info.known && info.available < want)
})

function confirmInsufficient(list: AvailableInfo[]): Promise<boolean> {
  const fromLabel = ACCOUNT_TYPE_LABELS[fromAccount.value] || fromAccount.value
  const lines = list
    .slice(0, 10)
    .map((info) => `${info.key.label}:可用 ${formatAvailable(info.available)} ${coin.value}`)
  if (list.length > 10) {
    lines.push(`……另有 ${list.length - 10} 个账户`)
  }
  return new Promise((resolve) => {
    dialog.warning({
      title: '可用余额不足',
      content: `以下账户的${fromLabel}可用余额小于 ${amount.value} ${coin.value}:\n${lines.join('\n')}\n\n` +
        '余额来自本地缓存,可能不是最新。确定仍要提交吗?(以交易所实际结果为准)',
      style: 'white-space: pre-line',
      positiveText: '仍要提交',
      negativeText: '取消',
      onPositiveClick: () => resolve(true),
      onNegativeClick: () => resolve(false),
      onClose: () => resolve(false),
      onMaskClick: () => resolve(false),
    })
  })
}

function buildTransferRequest(apiKeyID: number): BindingTransferOrderRequest {
  return new BindingTransferOrderRequest({
    api_key_id: apiKeyID,
    coin: coin.value,
    amount: amount.value,
    from: toBindingAccountType(fromAccount.value),
    to: toBindingAccountType(toAccount.value),
  })
}

watch(
  () => props.show,
  async (show) => {
    if (!show || props.apiKeys.length === 0) return

    const firstKey = props.apiKeys[0]
    try {
      const types = await AssetService.GetSupportedAccountTypes(firstKey.exchange)
      const normalizedTypes = (types || [])
        .map((accountType) => toUIAccountType(accountType as BindingAccountType | string))
        .filter((accountType): accountType is UIAccountType => !!accountType)

      accountTypes.value = normalizedTypes.length ? normalizedTypes : ['spot', 'futures']
      if (accountTypes.value.length >= 2) {
        fromAccount.value = accountTypes.value[0]
        toAccount.value = accountTypes.value[1]
      }
    } catch {
      accountTypes.value = ['spot', 'futures']
      fromAccount.value = 'spot'
      toAccount.value = 'futures'
    }
  },
  { immediate: true },
)

function swapAccounts() {
  const temp = fromAccount.value
  fromAccount.value = toAccount.value
  toAccount.value = temp
}

async function handleSubmit() {
  if (!coin.value) {
    message.warning('请选择币种')
    return
  }
  if (!amount.value || parseFloat(amount.value) <= 0) {
    message.warning('请输入有效的划转数量')
    return
  }
  if (fromAccount.value === toAccount.value) {
    message.warning('源账户和目标账户不能相同')
    return
  }

  if (insufficientList.value.length > 0) {
    const goOn = await confirmInsufficient(insufficientList.value)
    if (!goOn) return
  }

  loading.value = true
  try {
    logStore.info('wallet', `发起划转: ${coin.value} ${amount.value}`, `${fromAccount.value} -> ${toAccount.value}`)

    if (isBatch.value) {
      const reqs = props.apiKeys.map((key) => buildTransferRequest(key.id))
      const results = await AssetService.BatchTransfer(reqs)
      const successCount = results.filter((result: any) => result.success).length
      const failCount = results.length - successCount

      if (failCount === 0) {
        message.success(`全部划转成功 (${successCount}/${results.length})`)
        logStore.success('wallet', `批量划转完成: ${successCount}/${results.length}`)
      } else {
        message.warning(`划转完成: ${successCount} 成功, ${failCount} 失败`)
        logStore.warning('wallet', `批量划转部分失败: 成功 ${successCount}, 失败 ${failCount}`)
      }

      emit('success', results)
    } else {
      const key = props.apiKeys[0]
      const result = await AssetService.Transfer(buildTransferRequest(key.id))
      message.success(`划转成功，ID: ${result?.transfer_id}`)
      logStore.success('wallet', `划转成功: ${coin.value} ${amount.value}`, result?.transfer_id || '')
      emit('success', [{ api_key_id: key.id, success: true, message: result?.transfer_id }])
    }

    handleClose()
  } catch (error: any) {
    message.error(`划转失败: ${error?.message || '未知错误'}`)
    logStore.error('wallet', `划转失败: ${coin.value} ${amount.value}`, error?.message || '未知错误')
  } finally {
    loading.value = false
  }
}

function handleSubMasterSuccess(results: any[]) {
  emit('success', results)
}

function handleClose() {
  emit('update:show', false)
  transferMode.value = 'internal'
  coin.value = 'USDT'
  amount.value = ''
  fromAccount.value = 'spot'
  toAccount.value = 'futures'
}
</script>

<template>
  <NModal
    :show="props.show"
    :title="modalTitle"
    preset="card"
    :style="modalStyle"
    :mask-closable="false"
    @update:show="handleClose"
  >
    <div class="mode-row">
      <NRadioGroup v-model:value="transferMode" size="small">
        <NRadioButton value="internal">账户内划转</NRadioButton>
        <NRadioButton value="sub_master">子母账户划转</NRadioButton>
      </NRadioGroup>
    </div>

    <SubMasterTransferPanel
      v-if="isSubMasterMode"
      :pairs="subMasterPairs"
      :skipped="subMasterSkipped"
      @close="handleClose"
      @success="handleSubMasterSuccess"
    />

    <NAlert v-if="!isSubMasterMode && isBatch" type="info" :bordered="false" style="margin-bottom: 16px">
      将对 {{ apiKeys.length }} 个 API 密钥执行相同的划转操作。
    </NAlert>

    <NForm v-if="!isSubMasterMode" label-placement="left" label-width="80">
      <NFormItem label="币种" required>
        <NSelect
          v-model:value="coin"
          :options="commonCoinOptions"
          filterable
          tag
          placeholder="选择或输入币种"
        />
      </NFormItem>

      <NFormItem label="从" required>
        <NSelect
          v-model:value="fromAccount"
          :options="fromOptions"
          placeholder="选择源账户"
        />
      </NFormItem>

      <div class="swap-row">
        <NButton quaternary circle size="small" @click="swapAccounts">
          <template #icon>
            <NIcon :component="SwapHorizontalOutline" />
          </template>
        </NButton>
      </div>

      <NFormItem label="到" required>
        <NSelect
          v-model:value="toAccount"
          :options="toOptions"
          placeholder="选择目标账户"
        />
      </NFormItem>

      <NFormItem label="数量" required>
        <NInput v-model:value="amount" placeholder="划转数量">
          <template #suffix>
            <NText depth="3">{{ coin }}</NText>
            <NButton
              v-if="!isBatch && availableKnown"
              text
              type="primary"
              size="small"
              style="margin-left: 8px"
              @click="fillMaxAmount"
            >
              全部
            </NButton>
          </template>
        </NInput>
      </NFormItem>

      <div class="available-row">
        <template v-if="!availableKnown">
          <NText depth="3">该账户类型暂无余额数据,不做余额校验</NText>
        </template>
        <template v-else-if="!isBatch">
          <NText depth="3">可用: </NText>
          <NText :type="insufficientList.length ? 'error' : 'default'">
            {{ formatAvailable(availableList[0]?.available || 0) }} {{ coin }}
          </NText>
          <NText v-if="insufficientList.length" type="error"> (余额不足)</NText>
        </template>
        <template v-else>
          <div v-for="info in availableList" :key="info.key.id" class="available-batch-item">
            <NText depth="3">{{ info.key.label }}: </NText>
            <NText :type="insufficientList.includes(info) ? 'error' : 'default'">
              {{ formatAvailable(info.available) }} {{ coin }}
            </NText>
          </div>
        </template>
      </div>
    </NForm>

    <template v-if="!isSubMasterMode" #footer>
      <NSpace justify="end">
        <NButton @click="handleClose">取消</NButton>
        <NButton type="primary" :loading="loading" @click="handleSubmit">
          {{ isBatch ? `确认批量划转 (${apiKeys.length})` : '确认划转' }}
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.mode-row {
  margin-bottom: 16px;
}

.available-row {
  margin: -12px 0 8px 80px;
  font-size: 12px;
  max-height: 160px;
  overflow-y: auto;
}

.available-batch-item {
  line-height: 1.7;
}

.swap-row {
  display: flex;
  justify-content: center;
  margin: -8px 0;
}
</style>
