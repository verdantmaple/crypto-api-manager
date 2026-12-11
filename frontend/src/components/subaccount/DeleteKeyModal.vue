<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NInput, NModal, NSpace, NText, useMessage } from 'naive-ui'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { errText, resultMeta } from '@/components/subaccount/subAccountShared'
import type { SubAccountKeyInfo, SubAccountWriteResult } from '@models'

const props = defineProps<{ show: boolean; master: number; email: string; subName: string; apiKey: SubAccountKeyInfo | null }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const store = useSubAccountApiStore()
const tail = ref('')
const password = ref('')
const running = ref(false)
const submitError = ref('')
const result = ref<SubAccountWriteResult | null>(null)
const target = ref<SubAccountKeyInfo | null>(null)

const wantTail = computed(() => target.value?.masked.slice(-4) || '')
const activeLocals = computed(() => target.value?.local_keys || [])

watch(
  () => props.show,
  (show) => {
    if (!show) {
      password.value = ''
      return
    }
    target.value = props.apiKey
    tail.value = ''
    password.value = ''
    submitError.value = ''
    result.value = null
  },
)

async function submit() {
  if (!target.value || running.value) return
  running.value = true
  submitError.value = ''
  result.value = null
  try {
    const r = await store.deleteKey(props.master, props.email, target.value.ref, tail.value.trim(), password.value)
    if (r.status === 'success') {
      message.success(r.message, { duration: 6000 })
      emit('update:show', false)
      return
    }
    result.value = r
  } catch (e: any) {
    submitError.value = errText(e)
  } finally {
    running.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 560px"
    :title="`删除 API Key · ${subName} / ${target?.name || ''}`"
    :mask-closable="false"
    :closable="!running"
    :close-on-esc="!running"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NSpace vertical :size="10">
      <NText depth="3">{{ email }} · {{ target?.masked }}</NText>
      <NAlert type="error" :show-icon="false">
        从币安永久删除,无法恢复。使用它的程序会立即失效,包括本软件以外的程序(本软件不知道别的程序是否在用)。
      </NAlert>
      <NAlert v-if="activeLocals.length" type="warning" :show-icon="false">
        本软件里有记录使用它:{{ activeLocals.map((k) => `${k.account} ${k.mode === 'rest' ? 'REST' : 'WS'}${k.is_active ? '' : '(已停用)'}`).join('、') }}。删除后本软件里使用它的记录会一起删除(2026-12-10 起;改前只停用)。
      </NAlert>
      <NInput v-model:value="tail" :maxlength="4" :disabled="running" :placeholder="`输入 Key 最后 4 位:${wantTail}`" />
      <NInput v-model:value="password" type="password" :disabled="running" placeholder="启动密码" />
      <NAlert v-if="submitError" type="error" :show-icon="false">{{ submitError }}</NAlert>
      <NAlert v-if="result" :type="resultMeta(result).type" :show-icon="false">{{ resultMeta(result).label }}:{{ result.message }}</NAlert>
    </NSpace>
    <template #footer>
      <NSpace justify="end">
        <NButton :disabled="running" @click="emit('update:show', false)">取消</NButton>
        <NButton type="error" :loading="running" :disabled="!wantTail || tail.trim() !== wantTail || !password" @click="submit">永久删除</NButton>
      </NSpace>
    </template>
  </NModal>
</template>
