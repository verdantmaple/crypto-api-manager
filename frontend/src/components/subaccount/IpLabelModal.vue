<script setup lang="ts">

import { ref, watch } from 'vue'
import { NButton, NEmpty, NInput, NModal, NPopconfirm, NSpace, NTag, NText, useMessage } from 'naive-ui'
import { useAuthStore } from '@/stores/auth'
import { useLogStore } from '@/stores/log'
import { usePermission } from '@/composables/usePermission'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { PERMISSIONS } from '@/types'
import type { IPLabel } from '@models'

const props = defineProps<{ show: boolean; presetIp: string }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const authStore = useAuthStore()
const logStore = useLogStore()
const store = useSubAccountApiStore()
const { can } = usePermission()

const newIp = ref('')
const newLabel = ref('')
const editingId = ref(0)
const editingLabel = ref('')
const saving = ref(false)

watch(
  () => props.show,
  (show) => {
    if (!show) return
    newIp.value = props.presetIp
    newLabel.value = ''
    editingId.value = 0
  },
)

async function save(id: number, ip: string, label: string) {
  if (saving.value) return
  saving.value = true
  try {
    await store.saveLabel(authStore.userId, id, ip, label)
    logStore.addLog('success', 'api', `IP 名册${id ? '修改' : '新增'}: ${ip.trim()} → ${label.trim()}`)
    if (id) {
      editingId.value = 0
    } else {
      newIp.value = ''
      newLabel.value = ''
    }
  } catch (e: any) {
    message.error(e?.message || String(e))
  } finally {
    saving.value = false
  }
}

async function remove(item: IPLabel) {
  try {
    await store.deleteLabel(authStore.userId, item.id)
    logStore.addLog('success', 'api', `IP 名册删除: ${item.ip}(${item.label})`)
  } catch (e: any) {
    message.error(e?.message || String(e))
  }
}

function startEdit(item: IPLabel) {
  editingId.value = item.id
  editingLabel.value = item.label
}
</script>

<template>
  <NModal
    :show="show"
    title="IP 名册"
    preset="card"
    style="width: 640px"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NSpace vertical :size="10">
      <NText depth="3">给 IP 起名字,只存本机,不会改币安上的设置。</NText>
      <div class="list">
        <div v-for="item in store.labels" :key="item.id" class="row">
          <span class="ip">{{ item.ip }}</span>
          <NInput
            v-if="editingId === item.id"
            v-model:value="editingLabel"
            size="small"
            class="grow"
            :maxlength="50"
            @keyup.enter="save(item.id, item.ip, editingLabel)"
          />
          <span v-else class="grow">{{ item.label }}</span>
          <NTag size="small" :bordered="false">{{ store.keyCountByIP.get(item.ip) || 0 }} 个 Key 在用</NTag>
          <template v-if="can(PERMISSIONS.API_KEY_EDIT)">
            <template v-if="editingId === item.id">
              <NButton size="tiny" type="primary" :loading="saving" @click="save(item.id, item.ip, editingLabel)">保存</NButton>
              <NButton size="tiny" @click="editingId = 0">取消</NButton>
            </template>
            <template v-else>
              <NButton size="tiny" @click="startEdit(item)">改名</NButton>
              <NPopconfirm @positive-click="remove(item)">
                <template #trigger><NButton size="tiny" type="error" ghost>删除</NButton></template>
                只删除本机的名字,不影响币安上的白名单。
              </NPopconfirm>
            </template>
          </template>
        </div>
        <NEmpty v-if="!store.labels.length" size="small" description="还没有登记 IP" style="padding: 16px 0" />
      </div>
      <div v-if="can(PERMISSIONS.API_KEY_EDIT)" class="row">
        <NInput v-model:value="newIp" size="small" style="width: 200px" placeholder="IP" />
        <NInput
          v-model:value="newLabel"
          size="small"
          class="grow"
          placeholder="名字,例如 服务器1"
          :maxlength="50"
          @keyup.enter="save(0, newIp, newLabel)"
        />
        <NButton size="small" type="primary" :loading="saving" :disabled="!newIp.trim() || !newLabel.trim()" @click="save(0, newIp, newLabel)">
          添加
        </NButton>
      </div>
      <NText depth="3" class="small">"在用"只统计当前主账户已读取到的 Key,没读取的不算。</NText>
    </NSpace>
  </NModal>
</template>

<style scoped>
.list {
  max-height: 50vh;
  overflow: auto;
}

.row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 0;
}

.ip {
  width: 200px;
  font-family: Consolas, monospace;
  word-break: break-all;
}

.grow {
  flex: 1;
  min-width: 0;
}

.small {
  font-size: 12px;
}
</style>
