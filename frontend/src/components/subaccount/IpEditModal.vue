<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NInput, NModal, NRadioButton, NRadioGroup, NSelect, NSpace, NTag, NText, useMessage, useThemeVars } from 'naive-ui'
import { SubAccountAPIService } from '@services/index'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { errText, parseIPs, resultMeta } from '@/components/subaccount/subAccountShared'
import type { SubAccountKeyInfo, SubAccountWriteResult } from '@models'

const props = defineProps<{ show: boolean; master: number; email: string; subName: string; apiKey: SubAccountKeyInfo | null }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const themeVars = useThemeVars()
const store = useSubAccountApiStore()

interface Row {
  ip: string
  state: 'keep' | 'add' | 'del'
}
const rows = ref<Row[]>([])
const restrict = ref(true)
const input = ref('')
const inputError = ref('')
const password = ref('')
const saving = ref(false)
const result = ref<SubAccountWriteResult | null>(null)
const submitError = ref('')
const exitIPs = ref<{ account: string; ip: string }[]>([])

const current = computed(() => (props.apiKey ? store.ips[store.ipKey(props.master, props.email, props.apiKey.ref)]?.data : null))

function reset() {
  restrict.value = true
  rows.value = current.value?.restrict ? current.value.ip_list.map((ip) => ({ ip, state: 'keep' as const })) : []
  input.value = ''
  inputError.value = ''
  password.value = ''
}

watch(
  () => props.show,
  (show) => {
    if (!show) return
    result.value = null
    submitError.value = ''
    reset()
    void loadExitIPs()
  },
)

async function loadExitIPs() {
  exitIPs.value = []
  const key = props.apiKey
  for (const k of key?.local_keys || []) {
    if (!k.is_active) continue
    try {
      const ip = await SubAccountAPIService.GetLocalExitIP(k.key_id)
      if (props.apiKey !== key) return
      if (ip) exitIPs.value.push({ account: `${k.account} ${k.mode === 'rest' ? 'REST' : 'WS'}`, ip })
    } catch {
    }
  }
}

const left = computed(() => rows.value.filter((r) => r.state !== 'del').map((r) => r.ip))
const added = computed(() => rows.value.filter((r) => r.state === 'add').length)
const removed = computed(() => rows.value.filter((r) => r.state === 'del').length)
const empty = computed(() => restrict.value && left.value.length === 0)
const changed = computed(() => restrict.value !== current.value?.restrict || (restrict.value && (added.value > 0 || removed.value > 0)))
const cutOff = computed(() => (restrict.value ? exitIPs.value.filter((e) => !left.value.includes(e.ip)) : []))

const labelOptions = computed(() =>
  store.labels.filter((l) => !left.value.includes(l.ip)).map((l) => ({ label: `${l.label}  ${l.ip}`, value: l.ip })),
)

function addIPs(text: string) {
  const { valid, invalid } = parseIPs(text)
  for (const ip of valid) {
    const row = rows.value.find((r) => r.ip === ip)
    if (!row) rows.value.push({ ip, state: 'add' })
    else if (row.state === 'del') row.state = 'keep'
  }
  inputError.value = invalid.length ? `格式不对:${invalid.join('、')}` : ''
  input.value = invalid.join(',')
}

function flip(index: number) {
  const row = rows.value[index]
  if (row.state === 'add') rows.value.splice(index, 1)
  else row.state = row.state === 'keep' ? 'del' : 'keep'
}

async function submit() {
  if (!props.apiKey || saving.value) return
  saving.value = true
  submitError.value = ''
  result.value = null
  try {
    const r = await store.updateIP(props.master, props.email, props.apiKey.ref, restrict.value, left.value, password.value)
    if (r.status === 'success') {
      message.success(r.message)
      emit('update:show', false)
      return
    }
    result.value = r
    reset()
  } catch (e: any) {
    submitError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const cssVars = computed(() => ({
  '--row-border': themeVars.value.borderColor,
  '--row-add': `color-mix(in srgb, ${themeVars.value.successColor} 14%, transparent)`,
  '--row-del': `color-mix(in srgb, ${themeVars.value.errorColor} 14%, transparent)`,
}))
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 680px"
    :title="`改 IP 白名单 · ${subName} / ${apiKey?.name || ''}`"
    :mask-closable="false"
    :closable="!saving"
    :close-on-esc="!saving"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NSpace vertical :size="10" :style="cssVars">
      <NText depth="3">{{ email }} · {{ apiKey?.masked }} · 现在:{{ current?.restrict ? '仅白名单' : '不限 IP' }}</NText>
      <NRadioGroup v-model:value="restrict" size="small" :disabled="saving">
        <NRadioButton :value="true">仅白名单</NRadioButton>
        <NRadioButton :value="false">不限 IP</NRadioButton>
      </NRadioGroup>

      <template v-if="restrict">
        <div class="list">
          <div v-for="(row, i) in rows" :key="row.ip" class="row" :class="row.state">
            <span class="ip">{{ row.ip }}</span>
            <NText depth="3">{{ store.labelByIP.get(row.ip) || '未登记' }}</NText>
            <span class="grow" />
            <NTag v-if="row.state === 'add'" size="small" type="success" :bordered="false">新增</NTag>
            <NTag v-if="row.state === 'del'" size="small" type="error" :bordered="false">将删除</NTag>
            <NButton size="tiny" :disabled="saving" @click="flip(i)">{{ row.state === 'keep' ? '删除' : '撤销' }}</NButton>
          </div>
        </div>
        <div class="tools">
          <NInput
            v-model:value="input"
            size="small"
            class="grow"
            placeholder="输入 IP,多个用逗号分隔"
            :disabled="saving"
            @keyup.enter="addIPs(input)"
          />
          <NButton size="small" :disabled="saving || !input.trim()" @click="addIPs(input)">添加</NButton>
          <NSelect
            :value="null"
            size="small"
            filterable
            style="width: 210px"
            placeholder="从名册选"
            :options="labelOptions"
            :disabled="saving"
            @update:value="(v: string) => addIPs(v)"
          />
        </div>
        <NAlert v-if="inputError" type="error" :show-icon="false">{{ inputError }}</NAlert>
        <NAlert v-if="empty" type="error" :show-icon="false">白名单不能为空,至少保留一个 IP。</NAlert>
        <NAlert v-for="c in cutOff" :key="c.account" type="warning" :show-icon="false">
          本软件用「{{ c.account }}」访问这个 Key 的出口 IP 是 {{ c.ip }},不在白名单里,提交后本软件会连不上。
          <NButton size="tiny" :disabled="saving" @click="addIPs(c.ip)">加入白名单</NButton>
        </NAlert>
      </template>
      <NAlert v-else type="error" :show-icon="false">
        任何 IP 都能使用这个 Key。确认要改,请输入启动密码:
        <NInput v-model:value="password" type="password" size="small" style="margin-top: 6px" placeholder="启动密码" :disabled="saving" />
      </NAlert>

      <NAlert v-if="submitError" type="error" :show-icon="false">{{ submitError }}</NAlert>
      <NAlert v-if="result" :type="resultMeta(result).type" :show-icon="false">
        {{ resultMeta(result).label }}:{{ result.message }}
      </NAlert>
      <NText depth="3" class="small">先添加并确认生效,再删除旧的,最后复查一次。</NText>
    </NSpace>
    <template #footer>
      <div class="tools">
        <NText depth="3" class="grow small">新增 {{ restrict ? added : 0 }},删除 {{ restrict ? removed : 0 }}</NText>
        <NButton :disabled="saving" @click="emit('update:show', false)">取消</NButton>
        <NButton type="primary" :loading="saving" :disabled="!changed || empty || (!restrict && !password)" @click="submit">提交到币安</NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 40vh;
  overflow: auto;
}

.row,
.tools {
  display: flex;
  align-items: center;
  gap: 8px;
}

.row {
  padding: 5px 10px;
  border: 1px solid var(--row-border);
  border-radius: 4px;
}

.row.add {
  background: var(--row-add);
}

.row.del {
  background: var(--row-del);
}

.row.del .ip {
  text-decoration: line-through;
}

.ip {
  font-family: Consolas, monospace;
}

.grow {
  flex: 1;
}

.small {
  font-size: 12px;
}
</style>
