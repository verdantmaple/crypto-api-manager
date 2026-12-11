<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NCheckbox, NCollapse, NCollapseItem, NModal, NProgress, NSpace, NTag, NText } from 'naive-ui'
import { ExchangeService } from '@services/index'
import { formatBeijing } from '@/composables/beijingTime'

const props = defineProps<{ show: boolean; keyId: number; accountName: string }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

interface RateLimitHeader {
  name: string
  value: number
}
interface RateLimitRule {
  rate_limit_type: string
  interval: string
  interval_num: number
  limit: number
  has_count: boolean
  count: number
}
interface RateLimitProbe {
  key: string
  name: string
  path: string
  ok: boolean
  skipped: boolean
  cached: boolean
  error: string
  headers: RateLimitHeader[] | null
  rules: RateLimitRule[] | null
}
interface WeightInfo {
  known: boolean
  used: number
  header: string
  limit_known: boolean
  limit: number
  window: string
}
interface LimitStatus {
  queried_at: number
  gate_blocked: boolean
  gate_reason: string
  gate_until: number
  futures_ip_weight: WeightInfo
  spot_ip_weight: WeightInfo
  sapi_ip_weight: WeightInfo
  sapi_uid_weight: WeightInfo
  futures_order_limits: RateLimitRule[] | null
  spot_order_counts: RateLimitRule[] | null
  probes: RateLimitProbe[] | null
}
interface LimitReport {
  key_id: number
  account_name: string
  supported: boolean
  notice: string
  network: string
  egress_name: string
  egress_label: string
  exit_ip: string
  same_egress_accounts: string[] | null
  status: LimitStatus | null
}

const SAPI_IP_LIMIT_REF = '12000/分钟'
const SAPI_UID_LIMIT_REF = '180000/分钟'

const loading = ref(false)
const includeSpot = ref(false)
const report = ref<LimitReport | null>(null)
const errorText = ref('')

watch(
  () => props.show,
  (show) => {
    if (show) {
      report.value = null
      errorText.value = ''
      includeSpot.value = false
      void load()
    }
  },
)

async function load() {
  if (loading.value || !props.keyId) return
  loading.value = true
  errorText.value = ''
  try {
    const r = await ExchangeService.QueryRateLimitStatus(props.keyId, includeSpot.value)
    report.value = (r as any) || null
  } catch (e: any) {
    errorText.value = e?.message || String(e)
  } finally {
    loading.value = false
  }
}

const status = computed(() => report.value?.status || null)

function windowText(interval: string, num: number): string {
  const unit: Record<string, string> = { SECOND: '秒', MINUTE: '分钟', HOUR: '小时', DAY: '天' }
  return `${num} ${unit[interval] || interval}`
}

function percent(w: WeightInfo): number {
  if (!w.known || !w.limit_known || w.limit <= 0) return 0
  return Math.min(100, Math.round((w.used / w.limit) * 100))
}

function progressStatus(w: WeightInfo): 'success' | 'warning' | 'error' {
  const p = percent(w)
  if (p >= 80) return 'error'
  if (p >= 50) return 'warning'
  return 'success'
}

function usedText(w: WeightInfo, limitRef = ''): string {
  const used = w.known ? String(w.used) : '—'
  if (w.limit_known) return `${used} / ${w.limit}(${w.window})`
  return limitRef ? `${used}(上限币安接口不返回,参考 ${limitRef},未核实)` : used
}

function probeResult(p: RateLimitProbe): { text: string; type: 'success' | 'error' | 'warning' | 'default' } {
  if (p.cached) return { text: '缓存', type: 'default' }
  if (p.ok) return { text: '成功', type: 'success' }
  if (p.skipped) return { text: '跳过', type: 'warning' }
  return { text: '失败', type: 'error' }
}

function headerText(p: RateLimitProbe): string {
  return (p.headers || []).map((h) => `${h.name}=${h.value}`).join(',')
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 680px"
    :title="`限频 · ${accountName || report?.account_name || ''}`"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <template #header-extra>
      <NSpace :size="8" align="center">
        <NCheckbox v-model:checked="includeSpot" size="small" :disabled="loading">含现货下单计数(约 40 权重)</NCheckbox>
        <NButton size="small" :loading="loading" @click="load">刷新</NButton>
      </NSpace>
    </template>

    <NSpace vertical :size="10">
      <NText v-if="loading && !report" depth="3">查询中…</NText>
      <NAlert v-if="errorText" type="error" :show-icon="false">{{ errorText }}</NAlert>

      <template v-if="report">
        <NText depth="3" class="small">
          <template v-if="status">查询时间(北京时间){{ formatBeijing(status.queried_at) }} · </template>
          出口:{{ report.egress_name || report.network || '—' }}<template v-if="report.egress_label && report.egress_label !== report.egress_name">({{ report.egress_label }})</template>
          · 出口 IP:{{ report.exit_ip || '查询失败' }}
        </NText>

        <NAlert v-if="report.notice" type="warning" :show-icon="false">{{ report.notice }}</NAlert>

        <NAlert v-if="status?.gate_blocked" type="error" :show-icon="false">
          本出口正在被币安限频 / 封禁,软件暂停访问,这次没有发查询请求。{{ status.gate_reason }}
        </NAlert>

        <template v-if="status && !status.gate_blocked">
          <div class="block">
            <div class="block-title">这个账户自己的(主账户、每个子账户各自独立)</div>
            <div class="row">
              <span class="name">合约下单上限</span>
              <span v-if="(status.futures_order_limits || []).length">
                <span v-for="(r, i) in status.futures_order_limits || []" :key="i">
                  <span v-if="i > 0">;</span>每 {{ windowText(r.interval, r.interval_num) }} {{ r.limit }} 单
                </span>
              </span>
              <NText v-else depth="3">没查到(见下方明细)</NText>
            </div>
            <div class="row sub">
              合约已下单次数:币安不提供查询(只在下单的响应里返回)。同一账户的所有程序共享这个额度,其它程序下的单本软件看不到。
            </div>
            <div class="row">
              <span class="name">/sapi/ UID 权重</span>
              <span>{{ usedText(status.sapi_uid_weight, SAPI_UID_LIMIT_REF) }}</span>
            </div>
            <div class="row">
              <span class="name">现货下单计数</span>
              <span v-if="(status.spot_order_counts || []).length">
                <span v-for="(r, i) in status.spot_order_counts || []" :key="i">
                  <span v-if="i > 0">;</span>每 {{ windowText(r.interval, r.interval_num) }} {{ r.has_count ? r.count : '—' }} / {{ r.limit }}
                </span>
              </span>
              <NText v-else depth="3">未查询(勾选右上角"含现货下单计数"后刷新)</NText>
            </div>
          </div>

          <div class="block">
            <div class="block-title">这个出口 IP 上所有账户共享的</div>
            <div class="row">
              <span class="name">合约 IP 权重</span>
              <span class="grow">
                {{ usedText(status.futures_ip_weight) }}
                <NProgress
                  v-if="status.futures_ip_weight.limit_known"
                  type="line"
                  :percentage="percent(status.futures_ip_weight)"
                  :status="progressStatus(status.futures_ip_weight)"
                  :show-indicator="false"
                  :height="6"
                />
              </span>
            </div>
            <div class="row">
              <span class="name">现货 IP 权重</span>
              <span class="grow">
                {{ usedText(status.spot_ip_weight) }}
                <NProgress
                  v-if="status.spot_ip_weight.limit_known"
                  type="line"
                  :percentage="percent(status.spot_ip_weight)"
                  :status="progressStatus(status.spot_ip_weight)"
                  :show-indicator="false"
                  :height="6"
                />
              </span>
            </div>
            <div class="row">
              <span class="name">/sapi/ IP 权重</span>
              <span>{{ usedText(status.sapi_ip_weight, SAPI_IP_LIMIT_REF) }}</span>
            </div>
            <div class="row">
              <span class="name">同出口的其它账户</span>
              <span>{{ (report.same_egress_accounts || []).length ? (report.same_egress_accounts || []).join('、') : '无' }}</span>
            </div>
            <div class="row sub">已用权重是币安按出口 IP 统计的本分钟总数,包含这个出口上所有账户、所有程序的请求;每分钟清零。</div>
          </div>

          <NCollapse>
            <NCollapseItem title="请求明细" name="probes">
              <div v-for="p in status.probes || []" :key="p.key" class="probe">
                <NTag size="small" :type="probeResult(p).type" :bordered="false">{{ probeResult(p).text }}</NTag>
                <span class="probe-name">{{ p.name }}</span>
                <NText depth="3" class="small">{{ p.path }}</NText>
                <div v-if="headerText(p)" class="small probe-detail">响应头:{{ headerText(p) }}</div>
                <div v-if="p.error" class="small probe-detail">原因:{{ p.error }}</div>
              </div>
            </NCollapseItem>
          </NCollapse>
        </template>
      </template>
    </NSpace>
  </NModal>
</template>

<style scoped>
.small {
  font-size: 12px;
}
.block {
  border: 1px solid var(--n-border-color, rgba(128, 128, 128, 0.25));
  border-radius: 6px;
  padding: 8px 12px;
}
.block-title {
  font-weight: 600;
  margin-bottom: 6px;
}
.row {
  display: flex;
  gap: 12px;
  align-items: center;
  padding: 3px 0;
  font-size: 13px;
}
.row.sub {
  font-size: 12px;
  opacity: 0.7;
}
.name {
  width: 120px;
  flex-shrink: 0;
  opacity: 0.85;
}
.grow {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.probe {
  padding: 4px 0;
  border-bottom: 1px dashed rgba(128, 128, 128, 0.2);
}
.probe-name {
  margin: 0 8px;
}
.probe-detail {
  margin-top: 2px;
  opacity: 0.8;
  word-break: break-all;
}
</style>
