<script setup lang="ts">
import { ref, onMounted, onUnmounted, computed } from 'vue'
import {
  NGrid,
  NGi,
  NCard,
  NStatistic,
  NSpace,
  NButton,
  NIcon,
  NTag,
  NDataTable,
  NSpin,
  NEmpty,
  NTooltip,
  NText,
} from 'naive-ui'
import {
  RefreshOutline,
  WalletOutline,
  TrendingUpOutline,
  TrendingDownOutline,
  SwapHorizontalOutline,
  TimeOutline,
  SyncOutline,
  PulseOutline,
} from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { usePositionStore } from '@/stores/position'
import { useSettingsStore } from '@/stores/settings'
import { useLogStore } from '@/stores/log'

const authStore = useAuthStore()
const positionStore = usePositionStore()
const settingsStore = useSettingsStore()
const logStore = useLogStore()

const loading = ref(false)
const dataSyncStarted = ref(false)

const syncStatusText = computed(() => {
  const s = positionStore.syncStatus
  if (!s) return '未启动'
  if (s.is_running) return '运行中'
  return '已停止'
})

const lastSyncText = computed(() => {
  if (positionStore.lastUpdated) {
    return positionStore.lastUpdated.toLocaleTimeString('zh-CN', { hour12: false })
  }
  return '暂无'
})

async function startDataSync() {
  if (!authStore.userId || dataSyncStarted.value) return
  try {
    const { DataSyncManager } = await import('@services/index')
    await DataSyncManager.StartSync(authStore.userId)
    dataSyncStarted.value = true
  } catch (e: any) {
    logStore.warning('system', '数据同步服务未就绪，使用手动刷新', e?.message)
    manualLoadData()
  }
}

async function forceRefresh() {
  loading.value = true
  try {
    const { DataSyncManager } = await import('@services/index')
    await DataSyncManager.ForceRefresh()
  } catch {
    await manualLoadData()
  }
  setTimeout(() => { loading.value = false }, 3000)
}

async function manualLoadData() {
  if (!authStore.userId) return
  loading.value = true
  try {
    await Promise.all([
      positionStore.loadPositions(authStore.userId),
      positionStore.loadSpotAssets(authStore.userId),
    ])
  } finally {
    loading.value = false
  }
}

const positionColumns = [
  { title: '交易所', key: 'exchange', width: 100 },
  { title: 'API', key: 'api_key_label', width: 100 },
  { title: '交易对', key: 'symbol', width: 120 },
  { title: '方向', key: 'side', width: 80 },
  { title: '数量', key: 'size', width: 120 },
  { title: '开仓价', key: 'entry_price', width: 120 },
  { title: '标记价', key: 'mark_price', width: 120 },
  { title: '未实现盈亏', key: 'unrealized_pnl', width: 130 },
  { title: '杠杆', key: 'leverage', width: 80 },
]

onMounted(async () => {
  if (authStore.userId) {
    await settingsStore.loadSettings(authStore.userId)

    positionStore.registerEventListeners()

    await startDataSync()
  }
})

onUnmounted(() => {
})
</script>

<template>
  <div class="dashboard">
    <NGrid :cols="4" :x-gap="16" :y-gap="16" responsive="screen" :item-responsive="true">
      <NGi span="4 m:1">
        <NCard class="stat-card">
          <NStatistic label="持仓数量">
            <template #prefix>
              <NIcon :component="WalletOutline" color="#18a058" />
            </template>
            {{ positionStore.positions.length }}
          </NStatistic>
        </NCard>
      </NGi>
      <NGi span="4 m:1">
        <NCard class="stat-card">
          <NStatistic label="未实现盈亏">
            <template #prefix>
              <NIcon
                :component="positionStore.totalUnrealizedPnl >= 0 ? TrendingUpOutline : TrendingDownOutline"
                :color="positionStore.totalUnrealizedPnl >= 0 ? '#18a058' : '#d03050'"
              />
            </template>
            <NText :type="positionStore.totalUnrealizedPnl >= 0 ? 'success' : 'error'">
              {{ positionStore.totalUnrealizedPnl.toFixed(2) }} USDT
            </NText>
          </NStatistic>
        </NCard>
      </NGi>
      <NGi span="4 m:1">
        <NCard class="stat-card">
          <NStatistic label="持仓价值">
            <template #prefix>
              <NIcon :component="SwapHorizontalOutline" color="#2080f0" />
            </template>
            {{ positionStore.totalNotional.toFixed(2) }} USDT
          </NStatistic>
        </NCard>
      </NGi>
      <NGi span="4 m:1">
        <NCard class="stat-card">
          <NStatistic label="现货资产">
            <template #prefix>
              <NIcon :component="WalletOutline" color="#f0a020" />
            </template>
            {{ positionStore.spotAssets.length }} 种
          </NStatistic>
        </NCard>
      </NGi>
    </NGrid>

    <NCard
      title="合约持仓"
      style="margin-top: 16px"
      :segmented="{ content: true }"
    >
      <template #header-extra>
        <NSpace align="center" :size="8">
          <NTooltip>
            <template #trigger>
              <NTag :bordered="false" size="small" :type="dataSyncStarted ? 'success' : 'default'">
                <NIcon :component="PulseOutline" style="margin-right: 4px" />
                {{ syncStatusText }}
              </NTag>
            </template>
            <div>
              数据同步状态: {{ syncStatusText }}<br>
              最后更新: {{ lastSyncText }}<br>
              REST API 轮询间隔: {{ settingsStore.settings?.rest_api_refresh_interval || 10 }}s
            </div>
          </NTooltip>
          <NTag :bordered="false" size="small" type="info">
            <NIcon :component="TimeOutline" style="margin-right: 4px" />
            {{ lastSyncText }}
          </NTag>
          <NButton size="small" :loading="loading" @click="forceRefresh">
            <template #icon>
              <NIcon :component="RefreshOutline" />
            </template>
            刷新
          </NButton>
        </NSpace>
      </template>

      <NSpin :show="loading">
        <NDataTable
          v-if="positionStore.positions.length > 0"
          :columns="positionColumns"
          :data="positionStore.positions"
          :bordered="false"
          :single-line="false"
          size="small"
          :scroll-x="950"
        />
        <NEmpty v-else description="暂无持仓数据" style="padding: 40px 0">
          <template #extra>
            <NButton size="small" @click="forceRefresh">加载数据</NButton>
          </template>
        </NEmpty>
      </NSpin>
    </NCard>
  </div>
</template>

<style scoped>
.dashboard {
  max-width: 1400px;
}

.stat-card {
  height: 100%;
}

.stat-card :deep(.n-statistic .n-statistic-value) {
  font-size: 24px;
}
</style>
