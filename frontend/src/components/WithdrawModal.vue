<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NDivider,
  NForm,
  NFormItem,
  NInput,
  NModal,
  NSpace,
  NSelect,
  NSpin,
  NTag,
  NText,
  useDialog,
  useMessage,
} from 'naive-ui'
import { AssetService } from '@services/index'
import type { APIKey, WithdrawFeeInfo } from '@/types'
import { useLogStore } from '@/stores/log'

const props = defineProps<{
  show: boolean
  apiKeys: APIKey[]
}>()

const emit = defineEmits<{
  (e: 'update:show', value: boolean): void
  (e: 'success', results: any[]): void
}>()

const message = useMessage()
const dialog = useDialog()
const logStore = useLogStore()

const coin = ref('USDT')
const address = ref('')
const amount = ref('')
const network = ref('')
const addressTag = ref('')
const walletType = ref(0)
const withdrawType = ref<'onchain' | 'internal'>('onchain')

const loading = ref(false)
const feeLoading = ref(false)
const feeInfo = ref<WithdrawFeeInfo[]>([])

const isBatch = computed(() => props.apiKeys.length > 1)
const modalTitle = computed(() => {
  if (isBatch.value) return `批量提币 (${props.apiKeys.length} 个 API)`
  const key = props.apiKeys[0]
  return key ? `提币 - ${key.label}` : '提币'
})

const withdrawTypeOptions = [
  { label: '链上提币', value: 'onchain' },
  { label: '内部转账', value: 'internal' },
]

const networkOptions = computed(() => {
  return feeInfo.value
    .filter(item => item.withdraw_allow)
    .map(item => ({
      label: `${item.network_name || item.network} (手续费 ${item.fee}, 最小 ${item.min_amount})`,
      value: item.network,
    }))
})

const selectedFee = computed(() => feeInfo.value.find(item => item.network === network.value))

const addressHint = computed(() => {
  if (withdrawType.value === 'internal') {
    return '内部转账：UID / 邮箱 / 手机号 / 账户名（仅子账户）'
  }
  return '链上：钱包地址（部分币种需 地址:Tag/Memo）'
})

const showNetworkRequired = computed(() => withdrawType.value === 'onchain')

const commonCoinOptions = [
  { label: 'USDT', value: 'USDT' },
  { label: 'USDC', value: 'USDC' },
  { label: 'BTC', value: 'BTC' },
  { label: 'ETH', value: 'ETH' },
  { label: 'BNB', value: 'BNB' },
  { label: 'SOL', value: 'SOL' },
  { label: 'XRP', value: 'XRP' },
  { label: 'DOGE', value: 'DOGE' },
]

watch([() => props.show, coin], async ([show, coinVal]) => {
  if (!show || !coinVal || props.apiKeys.length === 0) return
  await loadFeeInfo(coinVal)
}, { immediate: true })

watch(withdrawType, (value) => {
  if (value === 'internal') {
    network.value = ''
  }
})

async function loadFeeInfo(coinVal: string) {
  const firstKey = props.apiKeys[0]
  if (!firstKey) return

  feeLoading.value = true
  try {
    const fees = await AssetService.GetWithdrawFees(firstKey.id, coinVal)
    feeInfo.value = fees || []
    const available = feeInfo.value.filter(item => item.withdraw_allow)
    if (available.length > 0 && !network.value) {
      network.value = available[0].network
    }
  } catch (err: any) {
    feeInfo.value = []
    message.warning(`获取手续费信息失败: ${err?.message || '未知错误'}`)
  } finally {
    feeLoading.value = false
  }
}

async function confirmSubmit(): Promise<boolean> {
  const apiLabel = isBatch.value ? `批量(${props.apiKeys.length}个)` : (props.apiKeys[0]?.label || '-')
  const modeLabel = withdrawType.value === 'internal' ? '内部转账' : '链上提币'
  const content = [
    `账号: ${apiLabel}`,
    `方式: ${modeLabel}`,
    `币种: ${coin.value}`,
    `网络: ${network.value || '-'}`,
    `数量: ${amount.value}`,
    `地址: ${address.value}`,
    `Tag/Memo: ${addressTag.value || '-'}`,
  ].join('\n')

  return await new Promise((resolve) => {
    dialog.warning({
      title: '确认提币信息',
      content: () => h('pre', { style: 'white-space: pre-wrap; margin:0; font-family: inherit;' }, content),
      positiveText: '确认提币',
      negativeText: '取消',
      onPositiveClick: () => resolve(true),
      onNegativeClick: () => resolve(false),
      onClose: () => resolve(false),
    })
  })
}

async function handleSubmit() {
  if (!coin.value) {
    message.warning('请选择币种')
    return
  }
  if (!address.value) {
    message.warning('请输入提币地址')
    return
  }
  if (!amount.value || parseFloat(amount.value) <= 0) {
    message.warning('请输入有效的提币数量')
    return
  }
  if (showNetworkRequired.value && !network.value) {
    message.warning('请选择网络')
    return
  }

  const confirmed = await confirmSubmit()
  if (!confirmed) return

  loading.value = true
  try {
    logStore.info('wallet', `发起提币申请: ${coin.value} ${amount.value}`)

    if (isBatch.value) {
      const reqs = props.apiKeys.map(key => ({
        api_key_id: key.id,
        coin: coin.value,
        address: address.value,
        amount: amount.value,
        network: network.value,
        address_tag: addressTag.value,
        wallet_type: walletType.value,
        withdraw_type: withdrawType.value,
      }))
      const results = await AssetService.BatchWithdraw(reqs)
      const successCount = results.filter((item: any) => item.success).length
      const failCount = results.length - successCount
      if (failCount === 0) {
        message.success(`全部提币成功 (${successCount}/${results.length})`)
        logStore.success('wallet', `批量提币完成: ${successCount}/${results.length}`)
      } else {
        message.warning(`提币完成: ${successCount} 成功, ${failCount} 失败`)
        logStore.warning('wallet', `批量提币部分失败: 成功 ${successCount}, 失败 ${failCount}`)
      }
      emit('success', results)
    } else {
      const key = props.apiKeys[0]
      const result = await AssetService.Withdraw({
        api_key_id: key.id,
        coin: coin.value,
        address: address.value,
        amount: amount.value,
        network: network.value,
        address_tag: addressTag.value,
        wallet_type: walletType.value,
        withdraw_type: withdrawType.value,
      })
      message.success(`提币成功，ID: ${result?.withdraw_id}`)
      logStore.success('wallet', `提币成功: ${coin.value} ${amount.value}`, result?.withdraw_id || '')
      emit('success', [{ api_key_id: key.id, success: true, message: result?.withdraw_id }])
    }

    handleClose()
  } catch (err: any) {
    message.error(`提币失败: ${err?.message || '未知错误'}`)
    logStore.error('wallet', `提币失败: ${coin.value} ${amount.value}`, err?.message || '未知错误')
  } finally {
    loading.value = false
  }
}

function handleClose() {
  emit('update:show', false)
  coin.value = 'USDT'
  address.value = ''
  amount.value = ''
  network.value = ''
  addressTag.value = ''
  walletType.value = 0
  withdrawType.value = 'onchain'
  feeInfo.value = []
}
</script>

<template>
  <NModal
    :show="props.show"
    :title="modalTitle"
    preset="card"
    style="width: 580px"
    :mask-closable="false"
    @update:show="handleClose"
  >
    <NAlert v-if="isBatch" type="warning" :bordered="false" style="margin-bottom: 16px">
      将对 {{ apiKeys.length }} 个 API 密钥执行相同提币操作，请确认地址和金额准确。
    </NAlert>

    <NForm label-placement="left" label-width="90">
      <NFormItem label="提币方式" required>
        <NSelect v-model:value="withdrawType" :options="withdrawTypeOptions" />
      </NFormItem>

      <NFormItem label="币种" required>
        <NSelect
          v-model:value="coin"
          :options="commonCoinOptions"
          filterable
          tag
          placeholder="选择或输入币种"
        />
      </NFormItem>

      <NFormItem :label="showNetworkRequired ? '网络' : '网络(可选)'" :required="showNetworkRequired">
        <NSpin :show="feeLoading" size="small" style="width: 100%">
          <NSelect
            v-model:value="network"
            :options="networkOptions"
            :placeholder="showNetworkRequired ? '选择网络' : '内部转账可不选'"
            :disabled="networkOptions.length === 0"
          />
        </NSpin>
      </NFormItem>

      <NFormItem label="收款地址" required>
        <NInput
          v-model:value="address"
          placeholder="请输入目标地址/UID/邮箱/手机号"
          type="textarea"
          :rows="2"
        />
      </NFormItem>

      <div class="address-hint">{{ addressHint }}</div>

      <NFormItem label="Tag/Memo">
        <NInput v-model:value="addressTag" placeholder="如需请填写 (XRP/XMR 等)" />
      </NFormItem>

      <NFormItem label="数量" required>
        <NInput v-model:value="amount" placeholder="提币数量">
          <template #suffix>
            <NText depth="3">{{ coin }}</NText>
          </template>
        </NInput>
      </NFormItem>

      <div v-if="selectedFee" class="fee-summary">
        <NDivider style="margin: 8px 0" />
        <NSpace vertical :size="4">
          <NSpace justify="space-between" style="width: 100%">
            <NText depth="3">手续费</NText>
            <NText>{{ selectedFee.fee }} {{ coin }}</NText>
          </NSpace>
          <NSpace justify="space-between" style="width: 100%">
            <NText depth="3">最小提币</NText>
            <NText>{{ selectedFee.min_amount }} {{ coin }}</NText>
          </NSpace>
          <NSpace v-if="selectedFee.max_amount" justify="space-between" style="width: 100%">
            <NText depth="3">最大提币</NText>
            <NText>{{ selectedFee.max_amount }} {{ coin }}</NText>
          </NSpace>
          <NSpace v-if="amount" justify="space-between" style="width: 100%">
            <NText depth="3">预计到账</NText>
            <NTag type="success" size="small">
              {{ Math.max(0, parseFloat(amount || '0') - parseFloat(selectedFee.fee || '0')).toFixed(8) }} {{ coin }}
            </NTag>
          </NSpace>
        </NSpace>
      </div>
    </NForm>

    <template #footer>
      <NSpace justify="end">
        <NButton @click="handleClose">取消</NButton>
        <NButton type="warning" :loading="loading" @click="handleSubmit">
          {{ isBatch ? `提交批量提币 (${apiKeys.length})` : '提交提币申请' }}
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.fee-summary {
  padding: 0 4px;
}

.address-hint {
  margin: -10px 0 10px 90px;
  font-size: 12px;
  color: var(--n-text-color-3);
}
</style>
