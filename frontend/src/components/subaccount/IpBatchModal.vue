<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NDataTable, NModal, NRadioButton, NRadioGroup, NSelect, NSpace, NTag, NText, useMessage } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { h } from 'vue'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { errText, isIP, RESULT_META } from '@/components/subaccount/subAccountShared'
import type { SubAccountKeyInfo } from '@models'

export interface BatchItem {
  id: string
  email: string
  subName: string
  apiKey: SubAccountKeyInfo
}

const props = defineProps<{ show: boolean; master: number; items: BatchItem[] }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void; (e: 'finished'): void }>()

const store = useSubAccountApiStore()
const message = useMessage()
const mode = ref<'replace' | 'add' | 'del'>('replace')
const oldIP = ref<string | null>(null)
const newIP = ref<string | null>(null)
const running = ref(false)
const stopping = ref(false)
const ran = ref(false)
const results = ref<Record<string, { status: string; text: string }>>({})

watch(
  () => props.show,
  (show) => {
    if (!show) return
    if (running.value) return
    mode.value = 'replace'
    oldIP.value = null
    newIP.value = null
    results.value = {}
    ran.value = false
  },
)

watch([mode, oldIP, newIP], () => {
  results.value = {}
  ran.value = false
})

function ipOption(ip: string) {
  const name = store.labelByIP.get(ip)
  return { label: name ? `${name}  ${ip}` : ip, value: ip }
}

const oldOptions = computed(() => {
  const all = new Set<string>()
  for (const item of props.items) for (const ip of currentOf(item)?.ip_list || []) all.add(ip)
  return [...all].map(ipOption)
})
const newOptions = computed(() => store.labels.map((l) => ipOption(l.ip)))

function currentOf(item: BatchItem) {
  return store.ips[store.ipKey(props.master, item.email, item.apiKey.ref)]?.data
}

function planOf(item: BatchItem): { skip: string; ips: string[] } {
  const now = currentOf(item)
  const skip = (text: string) => ({ skip: text, ips: [] as string[] })
  if (mode.value !== 'add' && !isIP(oldIP.value || '')) return skip('请选择 IP')
  if (mode.value !== 'del' && !isIP(newIP.value || '')) return skip('请填写有效的新 IP')
  if (!now) return skip('还没有读取 IP')
  if (!now.restrict) return skip('不限 IP')
  let ips = [...now.ip_list]
  if (mode.value !== 'add' && !ips.includes(oldIP.value!)) return skip('没有这个 IP')
  if (mode.value !== 'del' && !ips.includes(newIP.value!)) ips.push(newIP.value!)
  if (mode.value !== 'add' && oldIP.value !== newIP.value) ips = ips.filter((ip) => ip !== oldIP.value)
  if (!ips.length) return skip('会删空白名单')
  if (ips.join() === now.ip_list.join()) return skip('没有变化')
  return { skip: '', ips }
}

const todo = computed(() => props.items.filter((i) => !planOf(i).skip && results.value[i.id]?.status !== 'success'))

async function run() {
  if (running.value) return
  running.value = true
  stopping.value = false
  ran.value = true
  const list = [...todo.value]
  try {
    for (let i = 0; i < list.length; i++) {
      const item = list[i]
      if (stopping.value) {
        markStopped(list.slice(i), '已手动停止')
        break
      }
      const plan = planOf(item)
      if (plan.skip) continue
      results.value[item.id] = { status: 'running', text: '' }
      let limited = false
      try {
        const r = await store.updateIP(props.master, item.email, item.apiKey.ref, true, plan.ips)
        results.value[item.id] = { status: r.status, text: r.message }
        limited = r.limited
      } catch (e: any) {
        results.value[item.id] = { status: 'failed', text: errText(e) }
      }
      if (limited) {
        markStopped(list.slice(i + 1), '被限频,没有执行')
        break
      }
    }
  } finally {
    running.value = false
  }
}

function markStopped(items: BatchItem[], text: string) {
  for (const item of items) results.value[item.id] = { status: 'stopped', text }
}

const summary = computed(() => {
  const list = Object.values(results.value)
  const ok = list.filter((r) => r.status === 'success').length
  return `成功 ${ok},未成功 ${list.filter((r) => r.status !== 'success' && r.status !== 'running').length}`
})

function close() {
  if (running.value) {
    message.info('已停止,正在处理的这个 Key 会在后台做完,结果见操作日志')
  }
  if (ran.value) emit('finished')
  emit('update:show', false)
}

function renderIPs(ips: string[]) {
  return h('div', { class: 'mono' }, ips.map((ip) => h('div', `${ip} ${store.labelByIP.get(ip) || ''}`)))
}

const columns = computed<DataTableColumns<BatchItem>>(() => [
  {
    title: 'Key',
    key: 'key',
    width: 180,
    render: (item) => h('div', [h('div', `${item.subName} / ${item.apiKey.name}`), h(NText, { depth: 3, class: 'mono' }, () => item.apiKey.masked)]),
  },
  {
    title: '现在',
    key: 'now',
    width: 190,
    render: (item) => {
      const now = currentOf(item)
      if (!now) return '未读取'
      return now.restrict ? renderIPs(now.ip_list) : '不限 IP'
    },
  },
  {
    title: '改后',
    key: 'after',
    width: 190,
    render: (item) => {
      if (results.value[item.id]?.status === 'success') return '-'
      const plan = planOf(item)
      return plan.skip ? h(NTag, { size: 'small', type: 'warning', bordered: false }, () => `跳过:${plan.skip}`) : renderIPs(plan.ips)
    },
  },
  {
    title: '结果',
    key: 'result',
    render: (item) => {
      const r = results.value[item.id]
      if (!r) return ''
      if (r.status === 'running') return '执行中…'
      if (r.status === 'stopped') return h(NText, { depth: 3 }, () => r.text)
      const meta = RESULT_META[r.status] || RESULT_META.unknown
      return h('div', [h(NTag, { size: 'small', type: meta.type, bordered: false }, () => meta.label), ' ', r.status === 'success' ? '' : r.text])
    },
  },
])
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 900px"
    :title="`批量改 IP(${items.length} 个 Key)`"
    :mask-closable="false"
    :closable="!running || stopping"
    :close-on-esc="!running || stopping"
    @update:show="(v: boolean) => !v && close()"
  >
    <NSpace vertical :size="10">
      <div class="tools">
        <NRadioGroup v-model:value="mode" size="small" :disabled="running">
          <NRadioButton value="replace">替换</NRadioButton>
          <NRadioButton value="add">添加</NRadioButton>
          <NRadioButton value="del">删除</NRadioButton>
        </NRadioGroup>
        <NSelect
          v-if="mode !== 'add'"
          v-model:value="oldIP"
          size="small"
          filterable
          style="width: 240px"
          :placeholder="mode === 'replace' ? '旧 IP' : '要删除的 IP'"
          :options="oldOptions"
          :disabled="running"
        />
        <NSelect
          v-if="mode !== 'del'"
          v-model:value="newIP"
          size="small"
          filterable
          tag
          style="width: 240px"
          placeholder="新 IP(可直接输入)"
          :options="newOptions"
          :disabled="running"
        />
      </div>
      <NDataTable :columns="columns" :data="items" :row-key="(i: BatchItem) => i.id" size="small" :max-height="420" />
      <NAlert v-if="ran && !running" type="info" :show-icon="false">{{ summary }}。没成功的可以再点一次执行,只处理没成功的。</NAlert>
      <NText depth="3" class="small">逐个执行,每个都先加后删并复查;被币安限频时停止剩余的,已完成的不回退。不会检查本软件出口 IP,请自行确认新 IP。</NText>
    </NSpace>
    <template #footer>
      <div class="tools end">
        <NButton v-if="running && !stopping" @click="stopping = true">停止</NButton>
        <NButton v-else-if="running && stopping" @click="close">关闭(当前这个后台做完)</NButton>
        <NButton v-else @click="close">关闭</NButton>
        <NButton type="primary" :loading="running" :disabled="!todo.length" @click="run">{{ ran ? '重试' : '执行' }}({{ todo.length }} 个)</NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.tools {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.end {
  justify-content: flex-end;
}

.small {
  font-size: 12px;
}

:deep(.mono) {
  font-family: Consolas, monospace;
  font-size: 13px;
}
</style>
