<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NIcon, NProgress, NSpace, NText, NTooltip, useMessage } from 'naive-ui'
import { RefreshOutline } from '@vicons/ionicons5'
import { FuturesHistoryService } from '@services/index'
import { useAuthStore } from '@/stores/auth'
import { useLogStore } from '@/stores/log'
import { formatBeijingTime } from '@/composables/openOrderFormat'
import { useFuturesHistorySync } from '@/composables/useFuturesHistorySync'
import type { FuturesHistoryState, HistoryAccount } from '@/types'

const props = defineProps<{
  account: HistoryAccount
  lookbackDays: number
  extraSymbols: string[]
}>()

const message = useMessage()
const authStore = useAuthStore()
const log = useLogStore()
const historySync = useFuturesHistorySync()

const state = ref<FuturesHistoryState | null>(null)
const apiKeyId = computed(() => props.account.primaryId)
const syncing = computed(() => historySync.isSyncing(apiKeyId.value))
const progress = computed(() => historySync.progressOf(apiKeyId.value))
const progressPercent = computed(() => {
  const p = progress.value
  if (!p || !p.total) return 0
  return Math.min(100, Math.round((p.done / p.total) * 100))
})

async function loadState() {
  const id = apiKeyId.value
  if (!authStore.userId || !id) return
  try {
    const res = await FuturesHistoryService.GetFuturesHistoryState(authStore.userId, id)
    if (id !== apiKeyId.value) return
    state.value = (res || null) as unknown as FuturesHistoryState | null
  } catch (e) {
    console.warn('load futures history state failed', e)
  }
}

watch(apiKeyId, () => {
  state.value = null
  void loadState()
}, { immediate: true })
watch(() => historySync.doneCountOf(apiKeyId.value), () => { void loadState() })

async function onRefresh() {
  if (!authStore.userId) return
  const account = props.account
  const outcome = await historySync.runSync(authStore.userId, account.primaryId, props.lookbackDays, props.extraSymbols)
  if (outcome.ok) {
    message.success(`刷新完成:${outcome.detail}`)
    log.success('sync', `历史仓位 / 历史委托刷新: BINANCE ${account.name}`, outcome.detail)
  } else {
    message.error(`刷新失败:${outcome.error}`)
    log.error('sync', `历史仓位 / 历史委托刷新失败: BINANCE ${account.name}`, outcome.error)
  }
}

const statusText = computed(() => {
  const s = state.value
  if (!s || !s.synced_until) return '还没有同步过'
  return `数据覆盖 ${formatBeijingTime(s.synced_from)} ~ ${formatBeijingTime(s.synced_until)}(北京时间)`
})
const modeText = computed(() => {
  const m = state.value?.position_mode_hint
  if (m === 'hedge') return '双向持仓'
  if (m === 'oneway') return '单向持仓'
  return ''
})
</script>

<template>
  <div style="margin-bottom: 10px">
    <NSpace align="center" justify="space-between">
      <NSpace align="center" :size="8">
        <slot />
      </NSpace>
      <NSpace align="center" :size="8">
        <NTooltip>
          <template #trigger>
            <NButton size="small" :loading="syncing" @click="onRefresh">
              <template #icon>
                <NIcon :component="RefreshOutline" />
              </template>
              刷新
            </NButton>
          </template>
          从币安拉取成交、资金流水和历史委托,只补上次刷新之后的新数据(回看天数改大时会补更早的数据)。
          币安只能查最近 3 个月;已拉到本地的数据会一直保留。进入页签不会自动刷新。
        </NTooltip>
        <NText depth="3" style="font-size: 12px">
          {{ statusText }}<template v-if="modeText"> · {{ modeText }}</template>
        </NText>
      </NSpace>
    </NSpace>

    <div v-if="syncing" style="margin-top: 8px">
      <NText depth="3" style="font-size: 12px">{{ progress?.message || '正在刷新...' }}</NText>
      <NProgress
        v-if="progress && progress.total > 0"
        type="line"
        :percentage="progressPercent"
        :show-indicator="false"
        :height="4"
        style="margin-top: 4px"
      />
    </div>

    <NAlert v-else-if="state?.last_sync_error" type="warning" :show-icon="false" style="margin-top: 8px">
      最近一次刷新失败:{{ state.last_sync_error }}(下面是之前已拉到本地的数据)
    </NAlert>
  </div>
</template>
