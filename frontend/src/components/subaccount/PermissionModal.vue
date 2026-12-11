<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NCheckbox, NCheckboxGroup, NModal, NSpace, NText, useMessage } from 'naive-ui'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { EDITABLE_PERMS, WEB_ONLY_PERMS_NOTE, errText, PERM_LABELS, resultMeta } from '@/components/subaccount/subAccountShared'
import type { SubAccountKeyInfo, SubAccountWriteResult } from '@models'

const props = defineProps<{ show: boolean; master: number; email: string; subName: string; apiKey: SubAccountKeyInfo | null }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const store = useSubAccountApiStore()
const perms = ref<string[]>([])
const saving = ref(false)
const submitError = ref('')
const result = ref<SubAccountWriteResult | null>(null)

const before = computed(() => EDITABLE_PERMS.map((p) => p.value).filter((p) => props.apiKey?.permissions.includes(p)))
const opened = computed(() => perms.value.filter((p) => !before.value.includes(p)))
const closed = computed(() => before.value.filter((p) => !perms.value.includes(p)))
const unrestricted = computed(
  () => !!props.apiKey && store.ips[store.ipKey(props.master, props.email, props.apiKey.ref)]?.data?.restrict === false,
)

watch(
  () => props.show,
  (show) => {
    if (!show) return
    perms.value = [...before.value]
    submitError.value = ''
    result.value = null
  },
)

async function submit() {
  if (!props.apiKey || saving.value) return
  saving.value = true
  submitError.value = ''
  result.value = null
  try {
    const r = await store.updatePermissions(props.master, props.email, props.apiKey, perms.value)
    if (r.status === 'success') {
      message.success(r.message)
      emit('update:show', false)
      return
    }
    result.value = r
  } catch (e: any) {
    submitError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const names = (list: string[]) => list.map((p) => PERM_LABELS[p] || p).join('、')
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 560px"
    :title="`改权限 · ${subName} / ${apiKey?.name || ''}`"
    :mask-closable="false"
    :closable="!saving"
    :close-on-esc="!saving"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NSpace vertical :size="10">
      <NText depth="3">{{ email }} · {{ apiKey?.masked }}</NText>
      <div class="perm-line">
        <NCheckbox :checked="true" disabled label="读取" />
        <NCheckboxGroup v-model:value="perms" :disabled="saving || !!result">
          <NSpace :size="[16, 6]">
            <NCheckbox v-for="p in EDITABLE_PERMS" :key="p.value" :value="p.value" :label="p.label" />
          </NSpace>
        </NCheckboxGroup>
      </div>
      <NText depth="3" style="font-size: 12px">{{ WEB_ONLY_PERMS_NOTE }}</NText>
      <NAlert v-if="opened.length" type="warning" :show-icon="false">将开启:{{ names(opened) }}</NAlert>
      <NAlert v-if="closed.length" type="error" :show-icon="false">将关闭:{{ names(closed) }}。使用这些权限的程序会立即失败。</NAlert>
      <NAlert v-if="unrestricted && opened.length" type="warning" :show-icon="false">这个 Key 不限 IP,币安可能不允许开启权限,建议先绑定 IP。</NAlert>
      <NAlert v-if="submitError" type="error" :show-icon="false">{{ submitError }}</NAlert>
      <NAlert v-if="result" :type="resultMeta(result).type" :show-icon="false">{{ resultMeta(result).label }}:{{ result.message }}</NAlert>
    </NSpace>
    <template #footer>
      <NSpace justify="end">
        <NButton :disabled="saving" @click="emit('update:show', false)">{{ result ? '关闭' : '取消' }}</NButton>
        <NButton type="primary" :loading="saving" :disabled="(!opened.length && !closed.length) || !!result" @click="submit">提交到币安</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.perm-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 14px;
}
</style>
