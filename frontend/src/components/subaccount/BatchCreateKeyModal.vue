<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NCheckbox,
  NCheckboxGroup,
  NForm,
  NFormItem,
  NInput,
  NModal,
  NRadio,
  NRadioGroup,
  NSelect,
  NSpace,
  NTag,
  NText,
  useMessage,
} from 'naive-ui'
import { SubAccountAPIService } from '@services/index'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { EDITABLE_PERMS, WEB_ONLY_PERMS_NOTE, errText, isIP, resultMeta } from '@/components/subaccount/subAccountShared'
import type { SubAccountInfo, SubAccountSaveOptions, SubAccountWriteResult } from '@models'

const props = defineProps<{ show: boolean; master: number; subs: SubAccountInfo[]; preset: string[] }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const store = useSubAccountApiStore()

const keyType = ref<'ed25519' | 'hmac'>('hmac')
const name = ref('')
const perms = ref<string[]>([])
const ips = ref<string[]>([])
const conflictPolicy = ref<'skip' | 'spare'>('skip')

const search = ref('')
const selected = ref<string[]>([])

function subName(sub: SubAccountInfo): string {
  return sub.remark || sub.local_name || sub.email
}

function blockReason(sub: SubAccountInfo): string {
  if (sub.is_frozen) return '已冻结'
  if (sub.is_asset_management) return '资管子账户,币安不支持创建 Key'
  return ''
}

const filteredSubs = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return props.subs
  return props.subs.filter((s) => [s.email, s.remark, s.local_name].some((t) => (t || '').toLowerCase().includes(q)))
})

const selectedSubs = computed(() => props.subs.filter((s) => selected.value.includes(s.email) && !blockReason(s)))

function selectAllFiltered() {
  const add = filteredSubs.value.filter((s) => !blockReason(s)).map((s) => s.email)
  selected.value = Array.from(new Set([...selected.value, ...add]))
}

function clearSelected() {
  selected.value = []
}

interface PlanState {
  loading: boolean
  error: string
  options: SubAccountSaveOptions | null
}
const plans = ref<Record<string, PlanState>>({})
let planVersion = 0

function decideMode(options: SubAccountSaveOptions): { mode: 'new' | 'attach' | 'spare' | 'skip'; accountName: string } {
  const modes = options.modes || []
  if (modes.includes('new')) return { mode: 'new', accountName: options.default_name || '' }
  if (modes.includes('attach')) return { mode: 'attach', accountName: '' }
  if (conflictPolicy.value === 'spare' && modes.includes('spare')) return { mode: 'spare', accountName: '' }
  return { mode: 'skip', accountName: '' }
}

function planText(email: string): { text: string; type: 'default' | 'success' | 'info' | 'warning' | 'error' } {
  const p = plans.value[email]
  if (!p || p.loading) return { text: '查询保存方式…', type: 'default' }
  if (p.error) return { text: `查询失败:${p.error}`, type: 'error' }
  if (!p.options) return { text: '—', type: 'default' }
  const d = decideMode(p.options)
  if (d.mode === 'new') return { text: `新建账户「${d.accountName}」并启用`, type: 'success' }
  if (d.mode === 'attach') return { text: `加到「${p.options.local_name}」并启用`, type: 'success' }
  if (d.mode === 'spare') return { text: `已有同类记录,另存为停用的备用账户`, type: 'warning' }
  return { text: `已有同类记录(${p.options.local_name}),跳过`, type: 'warning' }
}

async function loadPlan(sub: SubAccountInfo) {
  const version = planVersion
  plans.value[sub.email] = { loading: true, error: '', options: null }
  try {
    const r = await SubAccountAPIService.GetCreateSaveOptions(props.master, sub.email, sub.remark, keyType.value)
    if (version !== planVersion) return
    plans.value[sub.email] = { loading: false, error: r ? '' : '后端没有返回结果', options: r }
  } catch (e: any) {
    if (version !== planVersion) return
    plans.value[sub.email] = { loading: false, error: errText(e), options: null }
  }
}

function loadMissingPlans() {
  for (const sub of selectedSubs.value) {
    if (!plans.value[sub.email]) void loadPlan(sub)
  }
}

watch(keyType, () => resetPlans())
watch(selected, () => {
  if (props.show) loadMissingPlans()
})

function resetPlans() {
  planVersion++
  plans.value = {}
  if (props.show) loadMissingPlans()
}

interface RunState {
  status: 'waiting' | 'running' | 'skipped' | 'done' | 'error'
  result: SubAccountWriteResult | null
  text: string
}
const runs = ref<Record<string, RunState>>({})
const running = ref(false)
const started = ref(false)
const stopping = ref(false)

watch(
  () => props.show,
  (show) => {
    if (!show) return
    keyType.value = 'hmac'
    name.value = ''
    perms.value = []
    ips.value = []
    conflictPolicy.value = 'skip'
    search.value = ''
    runs.value = {}
    started.value = false
    stopping.value = false
    planVersion++
    plans.value = {}
    selected.value = props.subs.filter((s) => props.preset.includes(s.email) && !blockReason(s)).map((s) => s.email)
    loadMissingPlans()
  },
)

const ipOptions = computed(() => store.labels.map((l) => ({ label: `${l.label}  ${l.ip}`, value: l.ip })))
const badIPs = computed(() => ips.value.filter((ip) => !isIP(ip.trim())))
const exitIP = computed(() => store.checks[String(props.master)]?.data?.exit_ip || '')
const missExit = computed(() => !!exitIP.value && ips.value.length > 0 && !ips.value.includes(exitIP.value))
const willCreateCount = computed(
  () => selectedSubs.value.filter((s) => {
    const p = plans.value[s.email]
    return !p?.options || decideMode(p.options).mode !== 'skip'
  }).length,
)
const canSubmit = computed(
  () =>
    !started.value &&
    selectedSubs.value.length > 0 &&
    !!name.value.trim() &&
    ips.value.length > 0 &&
    badIPs.value.length === 0,
)

async function submit() {
  if (running.value || !canSubmit.value) return
  running.value = true
  started.value = true
  stopping.value = false
  const list = [...selectedSubs.value]
  for (const sub of list) runs.value[sub.email] = { status: 'waiting', result: null, text: '' }
  try {
    for (const sub of list) {
      if (stopping.value) break
      const run = runs.value[sub.email]
      run.status = 'running'
      try {
        const options = await SubAccountAPIService.GetCreateSaveOptions(props.master, sub.email, sub.remark, keyType.value)
        if (!options) throw new Error('查询保存方式失败:后端没有返回结果')
        plans.value[sub.email] = { loading: false, error: '', options }
        const d = decideMode(options)
        if (d.mode === 'skip') {
          run.status = 'skipped'
          run.text = `本软件已有同类记录(${options.local_name}),按设置跳过`
          continue
        }
        run.result = await store.createKey({
          master_key_id: props.master,
          email: sub.email,
          type: keyType.value,
          name: name.value.trim(),
          permissions: perms.value,
          ips: ips.value.map((ip) => ip.trim()),
          save_mode: d.mode,
          account_name: d.accountName,
        })
        run.status = 'done'
      } catch (e: any) {
        run.status = 'error'
        run.text = errText(e)
      }
    }
  } finally {
    running.value = false
  }
  const all = list.map((s) => runs.value[s.email])
  const ok = all.filter((r) => r.status === 'done' && r.result?.status === 'success').length
  const skipped = all.filter((r) => r.status === 'skipped').length
  const notDone = all.filter((r) => r.status === 'waiting').length
  const bad = all.length - ok - skipped - notDone
  const text = `成功 ${ok} 个${skipped ? `,跳过 ${skipped} 个` : ''}${bad ? `,未完全成功 ${bad} 个` : ''}${notDone ? `,已停止,未执行 ${notDone} 个` : ''}`
  if (bad || notDone) message.warning(text, { duration: 8000 })
  else message.success(text, { duration: 6000 })
}

async function retrySave(email: string) {
  const run = runs.value[email]
  if (!run?.result?.pending_id || running.value) return
  running.value = true
  try {
    run.result = await store.retrySave(props.master, email, run.result.pending_id)
  } catch (e: any) {
    run.status = 'error'
    run.text = errText(e)
  } finally {
    running.value = false
  }
}

function continueCreate() {
  if (running.value) return
  runs.value = {}
  started.value = false
  stopping.value = false
  name.value = ''
  resetPlans()
}

function runText(email: string): { text: string; type: 'default' | 'success' | 'info' | 'warning' | 'error' } | null {
  const run = runs.value[email]
  if (!run) return null
  if (run.status === 'waiting') return { text: '等待中', type: 'default' }
  if (run.status === 'running') return { text: '创建中…', type: 'info' }
  if (run.status === 'skipped') return { text: run.text, type: 'warning' }
  if (run.status === 'error') return { text: `失败:${run.text}`, type: 'error' }
  if (run.result) {
    const meta = resultMeta(run.result)
    return { text: `${meta.label}:${run.result.message}`, type: meta.type }
  }
  return { text: '—', type: 'default' }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 780px"
    title="批量创建 API Key"
    :mask-closable="false"
    :closable="!running"
    :close-on-esc="!running"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NForm label-placement="left" label-width="100" :disabled="running || started" size="small">
      <NFormItem label="类型">
        <NRadioGroup v-model:value="keyType">
          <NSpace vertical :size="4">
            <NRadio value="hmac">HMAC:REST 查询,也能收 WS 账户推送;Secret 由币安返回一次</NRadio>
            <NRadio value="ed25519">Ed25519:WebSocket API 下单(ws-fapi 登录),密钥对在本机生成</NRadio>
          </NSpace>
        </NRadioGroup>
      </NFormItem>
      <NFormItem label="名称" required>
        <NInput v-model:value="name" :maxlength="20" placeholder="每个子账户的 Key 都用这个名称,例如 manage" />
      </NFormItem>
      <NFormItem label="权限">
        <div class="perm-line">
          <NCheckbox :checked="true" disabled label="读取" />
          <NCheckboxGroup v-model:value="perms">
            <NSpace :size="[14, 4]">
              <NCheckbox v-for="p in EDITABLE_PERMS" :key="p.value" :value="p.value" :label="p.label" />
            </NSpace>
          </NCheckboxGroup>
        </div>
      </NFormItem>
      <NFormItem label=" " :show-feedback="false" style="margin-top: -14px">
        <NText depth="3" class="small">{{ WEB_ONLY_PERMS_NOTE }}</NText>
      </NFormItem>
      <NFormItem label="IP 白名单" required>
        <NSelect v-model:value="ips" multiple filterable tag :options="ipOptions" placeholder="从名册选,或输入 IP 后回车" />
      </NFormItem>
      <NFormItem label="已有同类记录">
        <NRadioGroup v-model:value="conflictPolicy">
          <NSpace :size="12">
            <NRadio value="skip">跳过这个子账户</NRadio>
            <NRadio value="spare">另存为停用的备用账户</NRadio>
          </NSpace>
        </NRadioGroup>
      </NFormItem>
    </NForm>

    <div class="pick-head">
      <b>子账户</b>
      <NText depth="3" class="small">已选 {{ selectedSubs.length }} 个,预计创建 {{ willCreateCount }} 个</NText>
      <span class="grow" />
      <NInput v-model:value="search" size="tiny" clearable placeholder="搜索邮箱 / 备注 / 账户名" style="width: 200px" :disabled="started" />
      <NButton size="tiny" :disabled="started" @click="selectAllFiltered">全选{{ search ? '搜索结果' : '' }}</NButton>
      <NButton size="tiny" :disabled="started" @click="clearSelected">清空</NButton>
    </div>
    <NCheckboxGroup v-model:value="selected" :disabled="started">
      <div class="pick-list">
        <div v-for="s in filteredSubs" :key="s.email" class="pick-row" :class="{ off: !!blockReason(s) }">
          <NCheckbox :value="s.email" :disabled="!!blockReason(s)" />
          <div class="pick-name">
            <b class="ellipsis">{{ s.remark || s.local_name || '(无备注)' }}</b>
            <span class="small muted ellipsis" :title="s.email">{{ s.email }}</span>
          </div>
          <div class="pick-plan">
            <NText v-if="blockReason(s)" depth="3" class="small">{{ blockReason(s) }}</NText>
            <template v-else-if="runText(s.email)">
              <NText :type="runText(s.email)!.type === 'default' ? undefined : runText(s.email)!.type" class="small">
                {{ runText(s.email)!.text }}
              </NText>
              <NButton
                v-if="runs[s.email]?.result?.pending_id"
                size="tiny"
                type="primary"
                :loading="running"
                style="margin-left: 6px"
                @click="retrySave(s.email)"
              >
                重试保存
              </NButton>
            </template>
            <NTag v-else-if="selected.includes(s.email)" size="small" :bordered="false" :type="planText(s.email).type">
              {{ planText(s.email).text }}
            </NTag>
          </div>
        </div>
        <NText v-if="!filteredSubs.length" depth="3" class="small" style="padding: 12px">没有符合条件的子账户</NText>
      </div>
    </NCheckboxGroup>

    <NSpace vertical :size="8" style="margin-top: 10px">
      <NAlert v-if="badIPs.length" type="error" :show-icon="false">IP 格式不对:{{ badIPs.join('、') }}</NAlert>
      <NAlert v-if="missExit" type="warning" :show-icon="false">
        本软件的出口 IP {{ exitIP }} 不在白名单里,保存后本软件会连不上。
        <NButton size="tiny" :disabled="running || started" @click="ips = [...ips, exitIP]">加入白名单</NButton>
      </NAlert>
      <NAlert v-if="perms.includes('universal_transfer')" type="warning" :show-icon="false">万向划转:这些 Key 可以在账户之间转移资金。</NAlert>
      <NText depth="3" class="small">
        按列表顺序逐个子账户创建,某个失败不影响其它;已创建的不会撤销。保存方式按每个子账户在本软件里的情况自动决定(见上表)。
        名称不能与该子账户现有 Key 重名,重名的会失败。密钥由后端直接加密保存,界面不显示。
      </NText>
    </NSpace>
    <template #footer>
      <NSpace justify="end">
        <NButton v-if="running" :disabled="stopping" @click="stopping = true">{{ stopping ? '正在停止…' : '停止' }}</NButton>
        <NButton :disabled="running" @click="emit('update:show', false)">{{ started ? '关闭' : '取消' }}</NButton>
        <NButton v-if="started && !running" type="primary" @click="continueCreate">继续创建</NButton>
        <NButton v-else type="primary" :loading="running" :disabled="!canSubmit" @click="submit">
          开始创建({{ selectedSubs.length }} 个子账户)
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.small {
  font-size: 12px;
}
.muted {
  opacity: 0.65;
}
.grow {
  flex: 1;
}
.ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.pick-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 4px 0 6px;
}
.pick-list {
  max-height: 280px;
  overflow: auto;
  border: 1px solid var(--n-border-color, rgba(128, 128, 128, 0.25));
  border-radius: 4px;
}
.pick-row {
  display: grid;
  grid-template-columns: 24px 220px minmax(0, 1fr);
  align-items: center;
  gap: 8px;
  padding: 5px 10px;
  border-bottom: 1px solid rgba(128, 128, 128, 0.12);
}
.pick-row.off {
  opacity: 0.55;
}
.pick-name {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.pick-plan {
  display: flex;
  align-items: center;
  min-width: 0;
  word-break: break-all;
}
.perm-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 14px;
}
</style>
