<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NInput, NModal, NSpace, NTag, NText, useMessage } from 'naive-ui'
import { CredentialCopyService } from '@services/index'
import type { APIKey } from '@/types'

const props = defineProps<{
  show: boolean
  keys: APIKey[]
  accountName: string
}>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()

const password = ref('')
const copying = ref('')
const errorText = ref('')

watch(
  () => props.show,
  () => {
    password.value = ''
    copying.value = ''
    errorText.value = ''
  },
)

interface CopyField {
  field: string
  label: string
  masked: string
}
function fieldsOf(key: APIKey): CopyField[] {
  const list: CopyField[] = []
  if (key.api_mode === 'websocket') {
    list.push({ field: 'ws_key', label: 'Ed25519 API Key', masked: key.ws_key })
    list.push({ field: 'ws_private_key', label: 'Ed25519 私钥', masked: key.ws_private_key })
  } else {
    list.push({ field: 'api_key', label: 'API Key', masked: key.api_key })
    list.push({ field: 'secret_key', label: 'Secret Key', masked: key.secret_key })
  }
  list.push({ field: 'passphrase', label: 'Passphrase', masked: key.passphrase })
  return list.filter((f) => !!f.masked)
}

const sortedKeys = computed(() =>
  [...props.keys].sort((a, b) => {
    if (a.is_active !== b.is_active) return a.is_active ? -1 : 1
    return a.id - b.id
  }),
)

function modeText(key: APIKey): string {
  if (key.exchange === 'binance') return key.api_mode === 'websocket' ? 'Ed25519' : 'HMAC'
  return key.api_mode === 'websocket' ? 'WebSocket' : 'REST'
}

async function copyField(key: APIKey, f: CopyField) {
  if (copying.value) return
  const pw = password.value
  if (!pw) {
    errorText.value = '请先输入启动密码,每复制一项都要输入一次'
    return
  }
  copying.value = `${key.id}-${f.field}`
  errorText.value = ''
  password.value = ''
  try {
    const r = await CredentialCopyService.CopyCredential({ key_id: key.id, field: f.field, password: pw })
    if (r) {
      message.success(`已复制 ${r.field_name}(${r.masked}),${r.clear_after_seconds} 秒后自动清空剪贴板`, { duration: 6000 })
    }
  } catch (e: any) {
    errorText.value = e?.message || String(e)
  } finally {
    copying.value = ''
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 640px"
    :title="`复制完整密钥 · ${accountName}`"
    :mask-closable="!copying"
    :closable="!copying"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NSpace vertical :size="12">
      <NAlert type="warning" :show-icon="false">
        每复制一项都要输入一次启动密码。复制后 60 秒自动清空剪贴板;请直接粘贴到要用的地方,不要发到聊天工具里。
        剪贴板历史工具(如 Windows 的 Win+V)可能会留下记录。
      </NAlert>

      <NInput
        v-model:value="password"
        type="password"
        placeholder="启动密码(每次复制前输入)"
        :input-props="{ autocomplete: 'off' }"
        :disabled="!!copying"
      />

      <NAlert v-if="errorText" type="error" :show-icon="false">{{ errorText }}</NAlert>

      <NText v-if="sortedKeys.length === 0" depth="3">这个账户没有记录。</NText>

      <div v-for="key in sortedKeys" :key="key.id" class="record">
        <NSpace :size="6" align="center" class="record-head">
          <NTag size="small" :bordered="false" type="info">{{ modeText(key) }}</NTag>
          <NTag v-if="!key.is_active" size="small" :bordered="false" type="warning">已停用</NTag>
          <NText depth="3" class="small">ID {{ key.id }} · {{ key.label }}</NText>
        </NSpace>
        <div v-if="fieldsOf(key).length === 0" class="small"><NText depth="3">没有已保存的密钥</NText></div>
        <div v-for="f in fieldsOf(key)" :key="f.field" class="field-row">
          <span class="field-name">{{ f.label }}</span>
          <code class="field-mask">{{ f.masked }}</code>
          <NButton
            size="tiny"
            :loading="copying === `${key.id}-${f.field}`"
            :disabled="!!copying && copying !== `${key.id}-${f.field}`"
            @click="copyField(key, f)"
          >
            复制
          </NButton>
        </div>
      </div>
    </NSpace>
    <template #footer>
      <NSpace justify="end">
        <NButton :disabled="!!copying" @click="emit('update:show', false)">关闭</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.record {
  border: 1px solid var(--n-border-color, rgba(128, 128, 128, 0.25));
  border-radius: 6px;
  padding: 8px 10px;
}
.record-head {
  margin-bottom: 6px;
}
.field-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 3px 0;
}
.field-name {
  width: 120px;
  font-size: 13px;
}
.field-mask {
  flex: 1;
  font-size: 12px;
  opacity: 0.8;
}
.small {
  font-size: 12px;
}
</style>
