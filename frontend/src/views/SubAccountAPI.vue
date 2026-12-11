<script setup lang="ts">

import { computed, h, onMounted, ref, watch, type VNode } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NIcon,
  NInput,
  NSelect,
  NSpace,
  NSpin,
  NTag,
  NText,
  useMessage,
  useThemeVars,
} from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { RefreshOutline } from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useAPIStore } from '@/stores/api'
import { useSubAccountApiStore } from '@/stores/subAccountApi'
import { useAccountGroups } from '@/composables/useAccountGroups'
import { formatBeijing } from '@/composables/beijingTime'
import { usePermission } from '@/composables/usePermission'
import { PERMISSIONS } from '@/types'
import IpLabelModal from '@/components/subaccount/IpLabelModal.vue'
import IpEditModal from '@/components/subaccount/IpEditModal.vue'
import IpBatchModal, { type BatchItem } from '@/components/subaccount/IpBatchModal.vue'
import CreateKeyModal from '@/components/subaccount/CreateKeyModal.vue'
import BatchCreateKeyModal from '@/components/subaccount/BatchCreateKeyModal.vue'
import PermissionModal from '@/components/subaccount/PermissionModal.vue'
import DeleteKeyModal from '@/components/subaccount/DeleteKeyModal.vue'
import { PERM_LABELS } from '@/components/subaccount/subAccountShared'
import type { SubAccountInfo, SubAccountKeyInfo } from '@models'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const themeVars = useThemeVars()
const authStore = useAuthStore()
const apiStore = useAPIStore()
const store = useSubAccountApiStore()
const { groups, groupByKeyId } = useAccountGroups()

const search = ref('')
const initializing = ref(true)
const showLabels = ref(false)
const presetIp = ref('')

const { can } = usePermission()
const canEdit = computed(() => can(PERMISSIONS.API_KEY_EDIT))
const canCreate = computed(() => can(PERMISSIONS.API_KEY_CREATE))
const canDelete = computed(() => can(PERMISSIONS.API_KEY_DELETE))

const masterOptions = computed(() =>
  store.masters.map((m) => ({
    label: m.local_sub_count > 0 ? `${m.name}(本软件 ${m.local_sub_count} 个子账户)` : m.name,
    value: m.key_id,
  })),
)
const check = computed(() => (store.masterId === null ? undefined : store.checks[String(store.masterId)]))
const subState = computed(() => (store.masterId === null ? undefined : store.subs[String(store.masterId)]))

const exitIPText = computed(() => {
  const ip = check.value?.data?.exit_ip
  if (!ip) return '查询失败'
  const name = store.labelByIP.get(ip)
  return name ? `${ip}(${name})` : ip
})

const filteredSubs = computed(() => {
  const q = search.value.trim().toLowerCase()
  const list = subState.value?.data || []
  if (!q) return list
  return list.filter((s) => [s.email, s.remark, s.local_name].some((t) => t.toLowerCase().includes(q)))
})

const currentSub = computed<SubAccountInfo | null>(() => {
  if (store.masterId === null) return null
  const email = store.selectedEmail[String(store.masterId)]
  return (subState.value?.data || []).find((s) => s.email === email) || null
})

function keyCount(sub: SubAccountInfo): number | null {
  if (store.masterId === null) return null
  const data = store.keys[store.keysKey(store.masterId, sub.email)]?.data
  return data ? data.length : null
}

function hasUnrestricted(sub: SubAccountInfo): boolean {
  const master = store.masterId
  if (master === null) return false
  const list = store.keys[store.keysKey(master, sub.email)]?.data || []
  return list.some((k) => store.ips[store.ipKey(master, sub.email, k.ref)]?.data?.restrict === false)
}

function selectSub(sub: SubAccountInfo) {
  const master = store.masterId
  if (master === null) return
  store.selectedEmail[String(master)] = sub.email
  const state = store.keys[store.keysKey(master, sub.email)]
  if (!state || (state.data === null && !state.loading)) void store.loadKeys(master, sub.email)
}

const keyState = computed(() => {
  if (store.masterId === null || !currentSub.value) return undefined
  return store.keys[store.keysKey(store.masterId, currentSub.value.email)]
})

function registerIP(ip: string) {
  presetIp.value = ip
  showLabels.value = true
}

function openLabels() {
  presetIp.value = ''
  showLabels.value = true
}

function renderIP(row: SubAccountKeyInfo) {
  const master = store.masterId
  const sub = currentSub.value
  if (master === null || !sub) return ''
  if (!row.complete) return h(NText, { depth: 3 }, () => '币安返回的 Key 不完整,无法查询')

  const state = store.ips[store.ipKey(master, sub.email, row.ref)]
  const parts = []
  if (state?.loading) {
    parts.push(h(NText, { depth: 3 }, () => '查询中…'))
  } else if (state?.error) {
    parts.push(
      h('div', [
        h(NText, { type: 'error' }, () => `查询失败:${state.error}${state.data ? `(下面是 ${state.loadedAt} 的结果)` : ''} `),
        h(NButton, { size: 'tiny', onClick: () => void store.loadIP(master, sub.email, row.ref) }, () => '重试'),
      ]),
    )
  } else if (!state?.data) {
    parts.push(h(NText, { depth: 3 }, () => '未查询'))
  }

  const info = state?.data
  if (info && !info.restrict) {
    parts.push(h(NTag, { size: 'small', type: 'error', bordered: false }, () => '不限 IP'))
  } else if (info && info.ip_list.length === 0) {
    parts.push(h(NTag, { size: 'small', type: 'warning', bordered: false }, () => '已限制,但白名单为空'))
  } else if (info) {
    for (const ip of info.ip_list) {
      const name = store.labelByIP.get(ip)
      parts.push(
        h('div', { class: 'ip-line' }, [
          h('span', { class: 'mono' }, ip),
          name
            ? h(NText, { depth: 3 }, () => name)
            : h(NTag, { size: 'small', type: 'warning', bordered: false, style: 'cursor: pointer', onClick: () => registerIP(ip) }, () => '未登记'),
        ]),
      )
    }
  }
  return h('div', parts)
}

const actionKey = ref<SubAccountKeyInfo | null>(null)
const actionSub = ref<SubAccountInfo | null>(null)
const showIpEdit = ref(false)
const showPerm = ref(false)
const showDelete = ref(false)
const showCreate = ref(false)
const showBatch = ref(false)
const showBatchCreate = ref(false)
const batchCreatePreset = ref<string[]>([])

function subNameOf(sub: SubAccountInfo | null): string {
  return sub ? sub.remark || sub.local_name || sub.email : ''
}

function openAction(kind: 'ip' | 'perm' | 'delete', row: SubAccountKeyInfo) {
  actionKey.value = row
  actionSub.value = currentSub.value
  if (kind === 'ip') showIpEdit.value = true
  else if (kind === 'perm') showPerm.value = true
  else showDelete.value = true
}

function openCreate() {
  actionSub.value = currentSub.value
  showCreate.value = true
}

function openBatchCreate() {
  batchCreatePreset.value = currentSub.value ? [currentSub.value.email] : []
  showBatchCreate.value = true
}

const checkedIds = ref<string[]>([])

function rowId(row: SubAccountKeyInfo): string {
  return `${currentSub.value?.email || ''}|${row.ref}`
}

const checkedItems = computed<BatchItem[]>(() => {
  const master = store.masterId
  if (master === null) return []
  const items: BatchItem[] = []
  for (const sub of subState.value?.data || []) {
    for (const key of store.keys[store.keysKey(master, sub.email)]?.data || []) {
      const id = `${sub.email}|${key.ref}`
      if (checkedIds.value.includes(id)) items.push({ id, email: sub.email, subName: subNameOf(sub), apiKey: key })
    }
  }
  return items
})
const batchItems = ref<BatchItem[]>([])

function openBatch() {
  batchItems.value = [...checkedItems.value]
  showBatch.value = true
}

function updateChecked(keys: (string | number)[]) {
  const prefix = `${currentSub.value?.email || ''}|`
  checkedIds.value = [...checkedIds.value.filter((id) => !id.startsWith(prefix)), ...keys.map(String).filter((id) => id.startsWith(prefix))]
}

function keyTypeOf(row: SubAccountKeyInfo): { text: string; type: 'success' | 'info' | 'default'; title: string } {
  const local = row.local_keys.find((k) => k.is_active) || row.local_keys[0]
  if (local) {
    if (local.mode === 'websocket') {
      return { text: 'Ed25519', type: 'info', title: '本软件里这把 Key 的记录是 Ed25519 类型' }
    }
    return { text: 'HMAC', type: 'success', title: '本软件里这把 Key 的记录是 HMAC 类型' }
  }
  if (row.permissions.includes('fix_trading') || row.permissions.includes('fix_reading')) {
    return { text: 'Ed25519', type: 'info', title: '开了 FIX 权限,币安只允许 Ed25519 Key 开 FIX,所以是 Ed25519' }
  }
  return {
    text: '类型未知',
    type: 'default',
    title: '币安的 Key 列表不返回类型,本软件也没有这把 Key 的记录,判断不了;请到币安网页的 API 管理里查看',
  }
}

function renderActions(row: SubAccountKeyInfo) {
  const busy = store.scan.running
  const buttons: VNode[] = []
  if (canEdit.value) {
    const ipLoaded = store.masterId !== null && !!currentSub.value && !!store.ips[store.ipKey(store.masterId, currentSub.value.email, row.ref)]?.data
    buttons.push(h(NButton, { size: 'tiny', disabled: busy || !row.complete || !ipLoaded, onClick: () => openAction('ip', row) }, () => '改 IP'))
    buttons.push(h(NButton, { size: 'tiny', disabled: busy || !row.complete, onClick: () => openAction('perm', row) }, () => '改权限'))
  }
  if (canDelete.value) {
    buttons.push(h(NButton, { size: 'tiny', type: 'error', ghost: true, disabled: busy || !row.complete, onClick: () => openAction('delete', row) }, () => '删除'))
  }
  return h(NSpace, { size: 4, wrap: false }, () => buttons)
}

const columns = computed<DataTableColumns<SubAccountKeyInfo>>(() => [
  ...(canEdit.value ? [{ type: 'selection' as const, disabled: (row: SubAccountKeyInfo) => !row.complete }] : []),
  {
    title: '名称 / Key',
    key: 'name',
    width: 190,
    render: (row) => {
      const kt = keyTypeOf(row)
      return h(
        'div',
        {
          title: row.update_time ? `币安时间(北京时间):${formatBeijing(row.update_time)}。文档没说明是创建还是修改时间` : '',
        },
        [
          h('div', { style: 'display:flex;align-items:center;gap:6px' }, [
            h('span', { class: 'key-name' }, row.name || '(无名称)'),
            h(NTag, { size: 'small', type: kt.type, bordered: true, title: kt.title }, () => kt.text),
          ]),
          h('div', { class: 'mono muted' }, row.masked),
        ],
      )
    },
  },
  {
    title: '本软件',
    key: 'local',
    width: 140,
    render: (row) =>
      row.local_keys.length
        ? h(NSpace, { vertical: true, size: 4 }, () =>
            row.local_keys.map((k) =>
              h(NTag, { size: 'small', type: k.is_active ? 'success' : 'default', bordered: false }, () =>
                `${k.account} · ${k.mode === 'websocket' ? 'Ed25519' : 'HMAC'}${k.is_active ? ' 在用' : ' 已停用'}`,
              ),
            ),
          )
        : h(NText, { depth: 3 }, () => (row.complete ? '未保存' : '无法判断')),
  },
  {
    title: '权限(读取除外)',
    key: 'permissions',
    width: 150,
    render: (row) =>
      row.permissions.length
        ? h(NSpace, { size: 4 }, () => row.permissions.map((p) => h(NTag, { size: 'small', bordered: false }, () => PERM_LABELS[p] || p)))
        : h(NText, { depth: 3 }, () => '无'),
  },
  { title: 'IP 白名单', key: 'ip', minWidth: 210, render: renderIP },
  ...(canEdit.value || canDelete.value
    ? [{ title: '操作', key: 'actions', width: 168, fixed: 'right' as const, render: renderActions }]
    : []),
])

async function loadMaster(master: number, force: boolean) {
  const tasks: Promise<unknown>[] = []
  if (force || !store.checks[String(master)]?.data) tasks.push(store.loadCheck(master))
  if (force || !store.subs[String(master)]?.data) tasks.push(store.loadSubs(master))
  await Promise.all(tasks)
}

function changeMaster(value: number) {
  store.masterId = value
  search.value = ''
  checkedIds.value = []
  void loadMaster(value, false)
}

async function refresh() {
  const master = store.masterId
  if (master === null) return
  await loadMaster(master, true)
  if (store.masterId === master && currentSub.value) await store.loadKeys(master, currentSub.value.email)
}

async function scanAll() {
  if (store.masterId === null) return
  const r = await store.scanAll(store.masterId)
  if (r.level === 'success') message.success(r.text)
  else message.warning(r.text, { duration: 8000 })
}

async function applyRoute() {
  const accountId = Number(route.query.account || 0)
  let target: number | undefined
  if (accountId) {
    target = store.masters.find((m) => m.key_ids.includes(accountId))?.key_id
    if (target === undefined) {
      const parentKey = groupByKeyId.value.get(accountId)?.parentGroupKey
      const parentId = groups.value.find((g) => g.groupKey === parentKey)?.primaryId
      if (parentId !== undefined) target = store.masters.find((m) => m.key_ids.includes(parentId))?.key_id
    }
    if (target === undefined) message.warning('这个账户没有关联启用中的主账户,请先在 API 管理里填"附属主账户"')
    void router.replace({ path: '/sub-account-api' })
  }
  const master = target ?? store.masterId ?? store.masters[0]?.key_id
  if (master === undefined) return
  if (store.masterId !== master) checkedIds.value = []
  store.masterId = master
  await loadMaster(master, false)
  if (accountId && target !== undefined && store.masterId === master) {
    const sub = (store.subs[String(master)]?.data || []).find((s) => s.local_key_ids.includes(accountId))
    if (sub) selectSub(sub)
  }
}

onMounted(async () => {
  try {
    await Promise.all([
      store.loadMasters(authStore.userId),
      store.loadLabels(authStore.userId),
      apiStore.apiKeys.length ? Promise.resolve() : apiStore.loadAPIKeys(authStore.userId),
    ])
  } catch (e: any) {
    message.error(e?.message || String(e))
  } finally {
    initializing.value = false
  }
  await applyRoute()
})

watch(
  () => route.query.account,
  (value) => {
    if (value && !initializing.value) void applyRoute()
  },
)

const cssVars = computed(() => ({
  '--sub-border': themeVars.value.borderColor,
  '--sub-hover': themeVars.value.hoverColor,
  '--sub-primary': themeVars.value.primaryColor,
  '--sub-muted': themeVars.value.textColor3,
}))
</script>

<template>
  <div class="sub-account-api" :style="cssVars">
    <NCard size="small">
      <template #header>
        <div class="head">
          <span>子账户 API</span>
          <NSelect
            :value="store.masterId"
            :options="masterOptions"
            :disabled="store.scan.running"
            placeholder="选择主账户"
            style="width: 300px"
            size="small"
            @update:value="changeMaster"
          />
          <template v-if="check?.data">
            <NTag size="small" :bordered="false" :type="check.data.spot_margin ? 'success' : 'warning'">
              现货和杠杆交易 {{ check.data.spot_margin ? '已开' : '未开' }}
            </NTag>
            <NTag size="small" :bordered="false" :type="check.data.ip_restrict ? 'success' : 'error'">
              主 Key {{ check.data.ip_restrict ? '已绑 IP' : '未绑 IP' }}
            </NTag>
          </template>
          <NSpin v-else-if="check?.loading" :size="16" />
          <span class="grow" />
          <NButton size="small" @click="openLabels">IP 名册</NButton>
          <NButton v-if="store.scan.running" size="small" :disabled="store.scan.cancel" @click="store.scan.cancel = true">
            {{ store.scan.cancel ? '正在停止' : '停止扫描' }} {{ store.scan.done }}/{{ store.scan.total }}
          </NButton>
          <NButton v-else size="small" :disabled="!subState?.data?.length || subState?.loading" @click="scanAll">扫描全部 IP</NButton>
          <NButton
            size="small"
            :loading="subState?.loading || check?.loading"
            :disabled="store.masterId === null || store.scan.running"
            @click="refresh"
          >
            <template #icon><NIcon :component="RefreshOutline" /></template>
            刷新
          </NButton>
        </div>
      </template>

      <NSpace vertical :size="8">
        <div v-if="check?.data" class="muted small">
          {{ check.data.network }},出口 IP {{ exitIPText }}
          <template v-if="subState?.loadedAt"> · 列表读取于北京时间 {{ subState.loadedAt }}</template>
        </div>
        <NAlert v-if="check?.data && !check.data.ip_restrict" type="error" :show-icon="false">
          主账户 Key 没有绑 IP。主账户 Key 能管理子账户的 Key,请到币安网页给它绑定 IP。
        </NAlert>
        <NAlert v-if="check?.data && !check.data.spot_margin" type="warning" :show-icon="false">
          主账户 Key 没有开"现货和杠杆交易",币安要求开启后才能改子账户的 IP。
        </NAlert>
        <NAlert v-if="check?.error" type="error" :show-icon="false">主账户检查失败:{{ check.error }}</NAlert>
        <NAlert v-if="store.mastersError" type="error" :show-icon="false">{{ store.mastersError }}</NAlert>
      </NSpace>

      <NEmpty
        v-if="!initializing && !store.masters.length && !store.mastersError"
        description="没有可用的币安主账户,请先在 API 管理里添加并启用"
        style="padding: 60px 0"
      />

      <div v-else class="body">
        <aside class="subs">
          <NInput v-model:value="search" size="small" clearable placeholder="搜索邮箱 / 备注 / 账户名" />
          <NAlert v-if="subState?.error" type="error" :show-icon="false" style="margin-top: 8px">{{ subState.error }}</NAlert>
          <div v-if="subState?.loading && !subState.data" class="center"><NSpin size="small" /></div>
          <div class="sub-list">
            <button
              v-for="s in filteredSubs"
              :key="s.email"
              type="button"
              class="sub"
              :class="{ on: currentSub?.email === s.email }"
              :aria-pressed="currentSub?.email === s.email"
              @click="selectSub(s)"
            >
              <span class="line">
                <b class="ellipsis">{{ s.remark || s.local_name || '(无备注)' }}</b>
                <NTag v-if="keyCount(s) !== null" size="small" :bordered="false">{{ keyCount(s) }} 个 Key</NTag>
              </span>
              <span class="small muted ellipsis" :title="s.email">{{ s.email }}</span>
              <span class="tags">
                <NTag v-if="s.local_name" size="small" type="success" :bordered="false">本软件:{{ s.local_name }}</NTag>
                <NTag v-else size="small" :bordered="false">本软件无记录</NTag>
                <NTag v-if="s.is_frozen" size="small" type="error" :bordered="false">已冻结</NTag>
                <NTag v-if="s.is_managed" size="small" type="info" :bordered="false">托管</NTag>
                <NTag v-if="s.is_asset_management" size="small" type="info" :bordered="false">资管</NTag>
                <NTag v-if="hasUnrestricted(s)" size="small" type="error" :bordered="false">有 Key 不限 IP</NTag>
              </span>
            </button>
            <NEmpty
              v-if="subState?.data && !filteredSubs.length"
              size="small"
              :description="subState.data.length ? '没有符合条件的子账户' : '这个账户下没有子账户'"
              style="padding: 24px 0"
            />
          </div>
        </aside>

        <section class="detail">
          <NEmpty v-if="!currentSub" description="点左侧子账户查看它的 API Key" style="padding: 80px 0" />
          <template v-else>
            <div class="detail-head">
              <b>{{ currentSub.remark || currentSub.local_name || '(无备注)' }}</b>
              <span class="muted small">{{ currentSub.email }}</span>
              <span class="grow" />
              <NButton
                size="tiny"
                :loading="keyState?.loading"
                :disabled="store.scan.running || store.masterId === null"
                @click="store.masterId !== null && store.loadKeys(store.masterId, currentSub.email)"
              >
                重新读取
              </NButton>
              <NButton v-if="canEdit" size="tiny" :disabled="!checkedItems.length || store.scan.running" @click="openBatch">
                批量改 IP ({{ checkedItems.length }})
              </NButton>
              <NButton
                v-if="canCreate"
                size="tiny"
                type="primary"
                :disabled="store.scan.running || currentSub.is_frozen || currentSub.is_asset_management"
                :title="currentSub.is_asset_management ? '币安不支持给资管子账户创建 Key' : ''"
                @click="openCreate"
              >
                创建 API Key
              </NButton>
              <NButton
                v-if="canCreate"
                size="tiny"
                :disabled="store.scan.running || !subState?.data?.length"
                title="勾选多个子账户,用同一名称、类型、权限、IP 白名单各创建一把 Key"
                @click="openBatchCreate"
              >
                批量创建 API Key
              </NButton>
            </div>
            <NAlert v-if="keyState?.error" type="error" :show-icon="false" style="margin-bottom: 8px">
              {{ keyState.error }}<template v-if="keyState.data">(下面是上一次的结果)</template>
            </NAlert>
            <NDataTable
              :columns="columns"
              :data="keyState?.data || []"
              :loading="keyState?.loading && !keyState.data"
              :row-key="rowId"
              :checked-row-keys="checkedIds"
              :bordered="false"
              :scroll-x="910"
              size="small"
              @update:checked-row-keys="updateChecked"
            >
              <template #empty>
                <NEmpty size="small" :description="keyState?.data ? '这个子账户没有 API Key' : '还没有读取到数据'" />
              </template>
            </NDataTable>
          </template>
        </section>
      </div>
    </NCard>

    <IpLabelModal v-model:show="showLabels" :preset-ip="presetIp" />
    <template v-if="store.masterId !== null">
      <IpEditModal
        v-model:show="showIpEdit"
        :master="store.masterId"
        :email="actionSub?.email || ''"
        :sub-name="subNameOf(actionSub)"
        :api-key="actionKey"
      />
      <PermissionModal
        v-model:show="showPerm"
        :master="store.masterId"
        :email="actionSub?.email || ''"
        :sub-name="subNameOf(actionSub)"
        :api-key="actionKey"
      />
      <DeleteKeyModal
        v-model:show="showDelete"
        :master="store.masterId"
        :email="actionSub?.email || ''"
        :sub-name="subNameOf(actionSub)"
        :api-key="actionKey"
      />
      <CreateKeyModal v-model:show="showCreate" :master="store.masterId" :sub="actionSub" />
      <BatchCreateKeyModal
        v-model:show="showBatchCreate"
        :master="store.masterId"
        :subs="subState?.data || []"
        :preset="batchCreatePreset"
      />
      <IpBatchModal v-model:show="showBatch" :master="store.masterId" :items="batchItems" @finished="checkedIds = []" />
    </template>
  </div>
</template>

<style scoped>
.head,
.detail-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.detail-head {
  margin-bottom: 10px;
}

.grow {
  flex: 1;
}

.body {
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr);
  margin-top: 12px;
  border-top: 1px solid var(--sub-border);
}

.subs {
  padding: 12px 12px 0 0;
  border-right: 1px solid var(--sub-border);
}

.sub-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-top: 8px;
  max-height: calc(100vh - 290px);
  min-height: 300px;
  overflow: auto;
}

.sub {
  display: flex;
  flex-direction: column;
  gap: 3px;
  flex: none;
  padding: 8px 10px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.sub:hover {
  background: var(--sub-hover);
}

.sub.on {
  background: color-mix(in srgb, var(--sub-primary) 14%, transparent);
}

.sub:focus-visible {
  outline: 2px solid var(--sub-primary);
  outline-offset: -2px;
}

.line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.detail {
  min-width: 0;
  padding: 12px 0 0 14px;
}

.center {
  padding: 30px 0;
  text-align: center;
}

.small {
  font-size: 12px;
}

.muted,
:deep(.muted) {
  color: var(--sub-muted);
}

:deep(.mono) {
  font-family: Consolas, monospace;
  font-size: 13px;
}

:deep(.key-name) {
  font-weight: 600;
}

:deep(.ip-line) {
  display: flex;
  align-items: center;
  gap: 6px;
  line-height: 24px;
}
</style>
