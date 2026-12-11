<script setup lang="ts">
import { ref } from 'vue'
import {
  NCard,
  NSpace,
  NTabs,
  NTabPane,
  NButton,
  NIcon,
  NEmpty,
  NDataTable,
  NModal,
  NForm,
  NFormItem,
  NInput,
  NTag,
  NText,
  NAlert,
  NGrid,
  NGi,
  NStatistic,
  NPopconfirm,
  useMessage,
} from 'naive-ui'
import {
  AddOutline,
  WalletOutline,
  EyeOutline,
  EyeOffOutline,
  CopyOutline,
  TrashOutline,
} from '@vicons/ionicons5'

const message = useMessage()

interface Wallet {
  id: number
  label: string
  address: string
  chain: string
  balance: string
  showKey: boolean
}

const wallets = ref<Wallet[]>([])
const showWalletModal = ref(false)
const walletForm = ref({
  label: '',
  address: '',
  private_key: '',
  chain: 'ETH',
})

const chainOptions = [
  { label: 'Ethereum (ETH)', value: 'ETH' },
  { label: 'BNB Chain (BSC)', value: 'BSC' },
  { label: 'Solana (SOL)', value: 'SOL' },
  { label: 'Arbitrum', value: 'ARB' },
  { label: 'Base', value: 'BASE' },
  { label: 'Polygon', value: 'MATIC' },
  { label: 'Avalanche', value: 'AVAX' },
  { label: 'Optimism', value: 'OP' },
]

const walletColumns = [
  { title: '标签', key: 'label', width: 120 },
  {
    title: '链',
    key: 'chain',
    width: 100,
    render: (row: Wallet) => {
      return row.chain
    },
  },
  {
    title: '地址',
    key: 'address',
    width: 300,
    ellipsis: { tooltip: true },
    render: (row: Wallet) => {
      if (!row.address) return '—'
      return `${row.address.slice(0, 8)}...${row.address.slice(-6)}`
    },
  },
  { title: '余额', key: 'balance', width: 150 },
]

function openAddWallet() {
  walletForm.value = { label: '', address: '', private_key: '', chain: 'ETH' }
  showWalletModal.value = true
}

function handleAddWallet() {
  if (!walletForm.value.label) {
    message.warning('请输入钱包标签')
    return
  }
  if (!walletForm.value.address) {
    message.warning('请输入钱包地址')
    return
  }

  wallets.value.push({
    id: Date.now(),
    label: walletForm.value.label,
    address: walletForm.value.address,
    chain: walletForm.value.chain,
    balance: '—',
    showKey: false,
  })
  message.success('钱包添加成功')
  showWalletModal.value = false
}

function removeWallet(id: number) {
  wallets.value = wallets.value.filter(w => w.id !== id)
  message.success('已删除')
}

function copyAddress(address: string) {
  navigator.clipboard.writeText(address)
  message.success('地址已复制')
}

const monitoredTokens = ref<{ address: string; symbol: string; price: string; chain: string }[]>([])

const tokenColumns = [
  { title: '链', key: 'chain', width: 80 },
  { title: '代币', key: 'symbol', width: 100 },
  { title: '合约地址', key: 'address', width: 300, ellipsis: { tooltip: true } },
  { title: '价格', key: 'price', width: 120 },
]
</script>

<template>
  <div class="web3-page">
    <NGrid :cols="3" :x-gap="12" :y-gap="12" style="margin-bottom: 12px">
      <NGi>
        <NCard size="small">
          <NStatistic label="钱包数量">
            {{ wallets.length }}
          </NStatistic>
        </NCard>
      </NGi>
      <NGi>
        <NCard size="small">
          <NStatistic label="监控代币">
            {{ monitoredTokens.length }}
          </NStatistic>
        </NCard>
      </NGi>
      <NGi>
        <NCard size="small">
          <NStatistic label="支持链">
            {{ chainOptions.length }}
          </NStatistic>
        </NCard>
      </NGi>
    </NGrid>

    <NCard>
      <NTabs type="line">
        <NTabPane name="wallets" tab="钱包管理">
          <NSpace justify="space-between" style="margin-bottom: 12px">
            <NText depth="3">管理您的链上钱包地址和私钥</NText>
            <NButton type="primary" size="small" @click="openAddWallet">
              <template #icon>
                <NIcon :component="AddOutline" />
              </template>
              添加钱包
            </NButton>
          </NSpace>

          <NDataTable
            v-if="wallets.length > 0"
            :columns="walletColumns"
            :data="wallets"
            :bordered="false"
            size="small"
          />
          <NEmpty v-else description="暂无钱包">
            <template #extra>
              <NButton size="small" type="primary" @click="openAddWallet">添加钱包</NButton>
            </template>
          </NEmpty>
        </NTabPane>

        <NTabPane name="trading" tab="链上交易">
          <NAlert type="info" :bordered="false">
            <strong>链上交易功能</strong><br>
            此功能正在开发中，将支持：<br>
            - 选择单个或多个钱包对同一代币地址下单<br>
            - DEX 聚合路由 (Uniswap / PancakeSwap / Jupiter 等)<br>
            - 滑点保护和 Gas 估算<br>
            - 交易记录追踪
          </NAlert>
        </NTabPane>

        <NTabPane name="monitor" tab="代币监控">
          <NSpace justify="space-between" style="margin-bottom: 12px">
            <NText depth="3">监控链上代币价格变动</NText>
            <NButton type="primary" size="small" disabled>
              <template #icon>
                <NIcon :component="AddOutline" />
              </template>
              添加代币
            </NButton>
          </NSpace>

          <NDataTable
            v-if="monitoredTokens.length > 0"
            :columns="tokenColumns"
            :data="monitoredTokens"
            :bordered="false"
            size="small"
          />
          <NEmpty v-else description="暂未添加监控代币" />
        </NTabPane>

        <NTabPane name="alerts" tab="预警设置">
          <NAlert type="info" :bordered="false">
            <strong>预警提醒功能</strong><br>
            此功能正在开发中，将支持：<br>
            - 代币价格到达目标时推送通知<br>
            - 大额链上转账监控<br>
            - 新代币上线提醒<br>
            - 与推送设置联动 (Telegram / 钉钉 / 飞书)
          </NAlert>
        </NTabPane>
      </NTabs>
    </NCard>

    <NModal
      v-model:show="showWalletModal"
      title="添加钱包"
      preset="card"
      style="width: 500px"
      :mask-closable="false"
    >
      <NForm label-placement="left" label-width="80">
        <NFormItem label="标签" required>
          <NInput v-model:value="walletForm.label" placeholder="例如: 主钱包" />
        </NFormItem>
        <NFormItem label="链" required>
          <NSelect
            v-model:value="walletForm.chain"
            :options="chainOptions"
          />
        </NFormItem>
        <NFormItem label="地址" required>
          <NInput
            v-model:value="walletForm.address"
            placeholder="0x..."
            type="textarea"
            :rows="2"
          />
        </NFormItem>
        <NFormItem label="私钥">
          <NInput
            v-model:value="walletForm.private_key"
            placeholder="私钥（可选，用于交易签名）"
            type="password"
            show-password-on="click"
          />
        </NFormItem>
        <NAlert type="warning" :bordered="false" style="margin-bottom: 12px">
          私钥将使用 AES-256-GCM 加密存储在本地。请确保您的设备安全。
        </NAlert>
      </NForm>

      <template #footer>
        <NSpace justify="end">
          <NButton @click="showWalletModal = false">取消</NButton>
          <NButton type="primary" @click="handleAddWallet">添加</NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.web3-page {
  max-width: 1400px;
}
</style>
