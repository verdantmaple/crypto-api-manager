<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NAlert, NButton, NCheckbox, NCheckboxGroup, NForm, NFormItem, NInput, NModal, NRadio, NRadioGroup, NSelect, NSpace, NText, useMessage } from 'naive-ui'
import { SubAccountAPIService } from '@services/index'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { EDITABLE_PERMS, WEB_ONLY_PERMS_NOTE, errText, isIP, resultMeta } from '@/components/subaccount/subAccountShared'
import type { SubAccountInfo, SubAccountSaveOptions, SubAccountWriteResult } from '@models'

const props = defineProps<{ show: boolean; master: number; sub: SubAccountInfo | null }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const store = useSubAccountApiStore()

const keyType = ref<'ed25519' | 'hmac'>('hmac')
const name = ref('')
const perms = ref<string[]>([])
const ips = ref<string[]>([])
const saveMode = ref('')
const accountName = ref('')
const options = ref<SubAccountSaveOptions | null>(null)
const optionsError = ref('')
const exitIP = ref('')
const running = ref(false)
const submitError = ref('')
const result = ref<SubAccountWriteResult | null>(null)

const MODE_TEXT: Record<string, string> = {
  new: '新建账户并启用',
  attach: '加到已有账户并启用',
  spare: '另存为停用的备用账户(不影响现有账户)',
  replace: '替换现有同类记录的密钥(旧密钥另存为停用账户,币安上的旧 Key 不会删除)',
}

watch(
  () => props.show,
  (show) => {
    if (!show) return
    keyType.value = 'hmac'
    name.value = ''
    perms.value = []
    ips.value = []
    submitError.value = ''
    result.value = null
    void loadOptions()
    void loadExitIP()
  },
)
watch(keyType, () => {
  if (props.show) void loadOptions()
})

async function loadOptions() {
  const sub = props.sub
  const type = keyType.value
  if (!sub) return
  options.value = null
  optionsError.value = ''
  saveMode.value = ''
  try {
    const r = await SubAccountAPIService.GetCreateSaveOptions(props.master, sub.email, sub.remark, type)
    if (type !== keyType.value || props.sub !== sub || !r) return
    options.value = r
    saveMode.value = r.modes[0] || ''
    accountName.value = r.default_name
  } catch (e: any) {
    optionsError.value = errText(e)
  }
}

async function loadExitIP() {
  exitIP.value = store.checks[String(props.master)]?.data?.exit_ip || ''
  const sub = props.sub
  const localId = sub?.local_key_ids[0]
  if (!localId) return
  try {
    const ip = await SubAccountAPIService.GetLocalExitIP(localId)
    if (props.sub === sub && ip) exitIP.value = ip
  } catch {
  }
}

const ipOptions = computed(() => store.labels.map((l) => ({ label: `${l.label}  ${l.ip}`, value: l.ip })))
const badIPs = computed(() => ips.value.filter((ip) => !isIP(ip.trim())))
const missExit = computed(() => saveMode.value !== 'spare' && !!exitIP.value && ips.value.length > 0 && !ips.value.includes(exitIP.value))
const canSubmit = computed(
  () =>
    !!name.value.trim() &&
    ips.value.length > 0 &&
    badIPs.value.length === 0 &&
    !!saveMode.value &&
    (saveMode.value !== 'new' || !!accountName.value.trim()),
)

async function submit() {
  if (!props.sub || running.value) return
  running.value = true
  submitError.value = ''
  result.value = null
  try {
    const r = await store.createKey({
      master_key_id: props.master,
      email: props.sub.email,
      type: keyType.value,
      name: name.value.trim(),
      permissions: perms.value,
      ips: ips.value.map((ip) => ip.trim()),
      save_mode: saveMode.value,
      account_name: accountName.value.trim(),
    })
    finish(r)
  } catch (e: any) {
    submitError.value = errText(e)
  } finally {
    running.value = false
  }
}

async function retrySave() {
  if (!props.sub || !result.value?.pending_id || running.value) return
  running.value = true
  try {
    finish(await store.retrySave(props.master, props.sub.email, result.value.pending_id))
  } catch (e: any) {
    submitError.value = errText(e)
  } finally {
    running.value = false
  }
}

function finish(r: SubAccountWriteResult) {
  if (r.status === 'success') {
    message.success(r.message, { duration: 6000 })
    emit('update:show', false)
    return
  }
  result.value = r
}
const finished = computed(() => !!result.value && result.value.status !== 'failed')
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 660px"
    :title="`创建 API Key · ${sub?.remark || sub?.local_name || sub?.email || ''}`"
    :mask-closable="false"
    :closable="!running"
    :close-on-esc="!running"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <NForm label-placement="left" label-width="90" :disabled="running || finished" size="small">
      <NFormItem label="类型">
        <NRadioGroup v-model:value="keyType">
          <NSpace vertical :size="4">
            <NRadio value="hmac">HMAC:REST 查询,也能收 WS 账户推送;Secret 由币安返回一次</NRadio>
            <NRadio value="ed25519">Ed25519:WebSocket API 下单(ws-fapi 登录),密钥对在本机生成</NRadio>
          </NSpace>
        </NRadioGroup>
      </NFormItem>
      <NFormItem label="名称" required>
        <NInput v-model:value="name" :maxlength="20" placeholder="例如 manager-hmac,不能与现有 Key 同名" />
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
      <NFormItem label="保存方式" required>
        <NRadioGroup v-if="options" v-model:value="saveMode">
          <NSpace vertical :size="4">
            <NRadio v-for="m in options.modes" :key="m" :value="m">
              {{ MODE_TEXT[m] || m }}<template v-if="m !== 'new' && options.local_name">:{{ options.local_name }}</template>
            </NRadio>
          </NSpace>
        </NRadioGroup>
        <NText v-else :type="optionsError ? 'error' : undefined">{{ optionsError || '读取中…' }}</NText>
      </NFormItem>
      <NFormItem v-if="saveMode === 'new'" label="新账户名" required>
        <NInput v-model:value="accountName" :maxlength="90" />
      </NFormItem>
    </NForm>

    <NSpace vertical :size="8">
      <NAlert v-if="badIPs.length" type="error" :show-icon="false">IP 格式不对:{{ badIPs.join('、') }}</NAlert>
      <NAlert v-if="missExit" type="warning" :show-icon="false">
        本软件的出口 IP {{ exitIP }} 不在白名单里,保存后本软件会连不上。
        <NButton size="tiny" :disabled="running || finished" @click="ips = [...ips, exitIP]">加入白名单</NButton>
      </NAlert>
      <NAlert v-if="perms.includes('universal_transfer')" type="warning" :show-icon="false">万向划转:这个 Key 可以在账户之间转移资金。</NAlert>
      <NAlert v-if="submitError" type="error" :show-icon="false">{{ submitError }}</NAlert>
      <NAlert v-if="result" :type="resultMeta(result).type" :show-icon="false">
        {{ resultMeta(result).label }}:{{ result.message }}
        <NButton v-if="result.pending_id" size="tiny" type="primary" :loading="running" @click="retrySave">重试保存</NButton>
      </NAlert>
      <NText depth="3" class="small">密钥由后端直接加密保存,界面不显示。币安接口不提供提现权限。</NText>
    </NSpace>
    <template #footer>
      <NSpace justify="end">
        <NButton :disabled="running" @click="emit('update:show', false)">{{ finished ? '关闭' : '取消' }}</NButton>
        <NButton type="primary" :loading="running" :disabled="!canSubmit || finished" @click="submit">创建并保存</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.small {
  font-size: 12px;
}
.perm-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 14px;
}
</style>
