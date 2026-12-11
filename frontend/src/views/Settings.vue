<script setup lang="ts">
import { ref, onMounted, onActivated, computed, h } from 'vue'
import {
  NCard,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSelect,
  NSwitch,
  NButton,
  NSpace,
  NDivider,
  NTag,
  NRadioGroup,
  NRadio,
  NIcon,
  NAlert,
  NDataTable,
  NPopconfirm,
  NModal,
  NTabs,
  NTabPane,
  NEmpty,
  NBadge,
  NText,
  NCheckbox,
  useMessage,
} from 'naive-ui'
import {
  ColorPaletteOutline,
  RefreshOutline,
  ShieldOutline,
  ServerOutline,
  SettingsOutline,
  DocumentTextOutline,
  PeopleOutline,
} from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useSettingsStore } from '@/stores/settings'
import { useLogStore } from '@/stores/log'
import { useTheme } from '@/composables/useTheme'
import { useLocale, LOCALE_OPTIONS, type AppLocale } from '@/composables/useLocale'
import { usePermission } from '@/composables/usePermission'
import { ProxyService, PermissionService, TimeSyncService } from '@services/index'
import { CreateProxyRequest as CreateProxyReq } from '@services/models'
import { PermissionOverrides as BindingPermissionOverrides } from '@models/models'
import type { ProxyConfig, CreateProxyRequest, ProxyType, User, Role, PermissionOverrides } from '@/types'
import { PERMISSION_LABELS, ROLE_OPTIONS } from '@/types'

defineOptions({ name: 'Settings' })

const message = useMessage()
const authStore = useAuthStore()
const settingsStore = useSettingsStore()
const logStore = useLogStore()
const { isDark, toggleTheme, setTheme } = useTheme()
const { t, locale, setLocale } = useLocale()

function onLanguageChange(value: string) {
  setLocale(value as AppLocale)
}
const { can, isAdmin } = usePermission()

const loading = ref(false)

const SETTINGS_TAB_NAMES = ['general', 'proxy', 'security', 'about']
function loadActiveTab(): string {
  const saved = localStorage.getItem('settings_active_tab') || ''
  if (SETTINGS_TAB_NAMES.includes(saved)) return saved
  return 'general'
}
const activeTab = ref(loadActiveTab())
function onTabChange(name: string) {
  activeTab.value = name
  localStorage.setItem('settings_active_tab', name)
}

const settingsForm = ref({
  theme: 'dark' as 'dark' | 'light',
  refresh_interval: 30,
  rest_api_refresh_interval: 10,
})

const proxies = ref<ProxyConfig[]>([])
const showProxyModal = ref(false)
const editingProxy = ref<ProxyConfig | null>(null)
const proxyForm = ref<CreateProxyRequest>({
  user_id: authStore.userId,
  label: '',
  type: 'http' as ProxyType,
  host: '',
  port: 7890,
  username: '',
  password: '',
  ssr_method: '',
  ssr_protocol: '',
  ssr_obfs: '',
  ssr_obfs_param: '',
  ssr_protocol_param: '',
  is_default: false,
})

const passwordForm = ref({
  old_password: '',
  new_password: '',
  confirm_password: '',
})

const proxyTypeOptions = [
  { label: 'HTTP', value: 'http' },
  { label: 'HTTPS', value: 'https' },
  { label: 'SOCKS5', value: 'socks5' },
  { label: 'SSR', value: 'ssr' },
]

const proxyColumns = [
  { title: '标签', key: 'label', width: 120 },
  { title: '类型', key: 'type', width: 80 },
  { title: '地址', key: 'host', width: 150 },
  { title: '端口', key: 'port', width: 80 },
  {
    title: '默认',
    key: 'is_default',
    width: 70,
    render: (row: ProxyConfig) => row.is_default ? '是' : '否',
  },
  {
    title: '操作',
    key: 'actions',
    width: 200,
    render: (row: ProxyConfig) =>
      h(NSpace, { size: 8 }, () => [
        h(
          NButton,
          { size: 'small', loading: testingProxyId.value === row.id, onClick: () => testProxy(row.id) },
          () => '测试'
        ),
        h(NButton, { size: 'small', onClick: () => openProxyEdit(row) }, () => '编辑'),
        h(
          NPopconfirm,
          { onPositiveClick: () => deleteProxy(row.id) },
          {
            trigger: () => h(NButton, { size: 'small', type: 'error' }, () => '删除'),
            default: () => `确定删除代理「${row.label}」吗？`,
          }
        ),
      ]),
  },
]

const testingProxyId = ref<number | null>(null)

async function loadSettings() {
  if (!authStore.userId) return
  const data = await settingsStore.loadSettings(authStore.userId)
  if (data) {
    settingsForm.value.theme = (data as any).theme as 'dark' | 'light'
    settingsForm.value.refresh_interval = (data as any).refresh_interval
    settingsForm.value.rest_api_refresh_interval = (data as any).rest_api_refresh_interval || 10
  }
}

async function saveSettings() {
  loading.value = true
  try {
    await settingsStore.updateSettings(authStore.userId, {
      theme: settingsForm.value.theme,
      refresh_interval: settingsForm.value.refresh_interval,
      rest_api_refresh_interval: settingsForm.value.rest_api_refresh_interval,
    })
    setTheme(settingsForm.value.theme)

    try {
      const { DataSyncManager } = await import('@services/index')
      await DataSyncManager.UpdateRestInterval(settingsForm.value.rest_api_refresh_interval)
    } catch {  }

    message.success('设置已保存')
    logStore.success('settings', '通用设置已保存', `主题: ${settingsForm.value.theme}, REST刷新: ${settingsForm.value.rest_api_refresh_interval}s`)
  } catch (e: any) {
    message.error(e?.message || '保存失败')
    logStore.error('settings', '保存设置失败', e?.message)
  } finally {
    loading.value = false
  }
}

async function loadProxies() {
  try {
    const data = await ProxyService.List(authStore.userId)
    proxies.value = (data || []) as any[]
  } catch (e) {
    console.error('Failed to load proxies:', e)
  }
}

function openProxyCreate() {
  editingProxy.value = null
  proxyForm.value = {
    user_id: authStore.userId,
    label: '',
    type: 'http',
    host: '',
    port: 7890,
    username: '',
    password: '',
    ssr_method: '',
    ssr_protocol: '',
    ssr_obfs: '',
    ssr_obfs_param: '',
    ssr_protocol_param: '',
    is_default: false,
  }
  showProxyModal.value = true
}

function openProxyEdit(proxy: ProxyConfig) {
  editingProxy.value = proxy
  proxyForm.value = {
    user_id: authStore.userId,
    label: proxy.label,
    type: proxy.type,
    host: proxy.host,
    port: proxy.port,
    username: proxy.username,
    password: proxy.password,
    ssr_method: proxy.ssr_method,
    ssr_protocol: proxy.ssr_protocol,
    ssr_obfs: proxy.ssr_obfs,
    ssr_obfs_param: proxy.ssr_obfs_param,
    ssr_protocol_param: proxy.ssr_protocol_param,
    is_default: proxy.is_default,
  }
  showProxyModal.value = true
}

async function saveProxy() {
  if (!proxyForm.value.label || !proxyForm.value.host) {
    message.warning('请填写标签和地址')
    return
  }
  try {
    const req = new CreateProxyReq({
      user_id: proxyForm.value.user_id,
      label: proxyForm.value.label,
      type: proxyForm.value.type as any,
      host: proxyForm.value.host,
      port: proxyForm.value.port,
      username: proxyForm.value.username,
      password: proxyForm.value.password,
      ssr_method: proxyForm.value.ssr_method,
      ssr_protocol: proxyForm.value.ssr_protocol,
      ssr_obfs: proxyForm.value.ssr_obfs,
      ssr_obfs_param: proxyForm.value.ssr_obfs_param,
      ssr_protocol_param: proxyForm.value.ssr_protocol_param,
      is_default: proxyForm.value.is_default,
    })
    if (editingProxy.value) {
      await ProxyService.Update(editingProxy.value.id, req)
      message.success('更新成功')
      logStore.success('proxy', `代理更新成功: ${proxyForm.value.label}`, `${proxyForm.value.type}://${proxyForm.value.host}:${proxyForm.value.port}`)
    } else {
      await ProxyService.Create(req)
      message.success('添加成功')
      logStore.success('proxy', `代理添加成功: ${proxyForm.value.label}`, `${proxyForm.value.type}://${proxyForm.value.host}:${proxyForm.value.port}`)
    }
    showProxyModal.value = false
    loadProxies()
  } catch (e: any) {
    message.error(e?.message || '操作失败')
    logStore.error('proxy', `代理操作失败: ${proxyForm.value.label}`, e?.message)
  }
}

async function deleteProxy(id: number) {
  try {
    const proxyLabel = proxies.value.find(p => p.id === id)?.label || `ID:${id}`
    await ProxyService.Delete(id)
    message.success('删除成功')
    logStore.success('proxy', `代理已删除: ${proxyLabel}`)
    loadProxies()
  } catch (e: any) {
    message.error(e?.message || '删除失败')
    logStore.error('proxy', `代理删除失败: ID ${id}`, e?.message)
  }
}

async function testProxy(id: number) {
  const proxyLabel = proxies.value.find(p => p.id === id)?.label || `ID:${id}`
  logStore.info('proxy', `正在测试代理连接: ${proxyLabel}...`)
  testingProxyId.value = id
  try {
    const [success, msg] = await ProxyService.TestConnection(id)
    if (success) {
      message.success(msg)
      logStore.success('proxy', `代理测试成功: ${proxyLabel}`, msg)
    } else {
      message.warning(msg)
      logStore.warning('proxy', `代理测试失败: ${proxyLabel}`, msg)
    }
  } catch (e: any) {
    message.error(e?.message || '测试失败')
    logStore.error('proxy', `代理测试异常: ${proxyLabel}`, e?.message)
  } finally {
    testingProxyId.value = null
  }
}

const testingProxyForm = ref(false)
async function testProxyForm() {
  if (!proxyForm.value.host || !proxyForm.value.port) {
    message.warning('请先填写代理地址和端口')
    return
  }
  testingProxyForm.value = true
  try {
    const req = new CreateProxyReq({
      user_id: proxyForm.value.user_id,
      label: proxyForm.value.label,
      type: proxyForm.value.type as any,
      host: proxyForm.value.host,
      port: proxyForm.value.port,
      username: proxyForm.value.username,
      password: proxyForm.value.password,
      ssr_method: proxyForm.value.ssr_method,
      ssr_protocol: proxyForm.value.ssr_protocol,
      ssr_obfs: proxyForm.value.ssr_obfs,
      ssr_obfs_param: proxyForm.value.ssr_obfs_param,
      ssr_protocol_param: proxyForm.value.ssr_protocol_param,
      is_default: proxyForm.value.is_default,
    })
    const [success, msg] = await ProxyService.TestConfig(req)
    if (success) {
      message.success(msg)
      logStore.success('proxy', `代理配置测试成功: ${proxyForm.value.host}:${proxyForm.value.port}`, msg)
    } else {
      message.warning(msg)
      logStore.warning('proxy', `代理配置测试失败: ${proxyForm.value.host}:${proxyForm.value.port}`, msg)
    }
  } catch (e: any) {
    message.error(e?.message || '测试失败')
    logStore.error('proxy', `代理配置测试异常`, e?.message)
  } finally {
    testingProxyForm.value = false
  }
}

async function changePassword() {
  if (!passwordForm.value.old_password || !passwordForm.value.new_password) {
    message.warning('请输入旧密码和新密码')
    return
  }
  if (passwordForm.value.new_password !== passwordForm.value.confirm_password) {
    message.error('两次密码输入不一致')
    return
  }
  if (passwordForm.value.new_password.length < 12) {
    message.warning('新密码建议至少 12 位(密码越长,已保存的 API 密钥越不容易被破解)')
  }
  try {
    const { useVaultStore } = await import('@/stores/vault')
    await useVaultStore().changePassword(
      passwordForm.value.old_password,
      passwordForm.value.new_password
    )
    message.success('启动密码修改成功,已加密数据已用新密码重新加密')
    passwordForm.value = { old_password: '', new_password: '', confirm_password: '' }
  } catch (e: any) {
    message.error(e?.message || '修改失败')
  }
}

const users = ref<User[]>([])
const roles = ref<Role[]>([])
const allPermissions = ref<string[]>([])
const userManagementLoading = ref(false)
const showPermissionModal = ref(false)
const editingUser = ref<User | null>(null)
const editingOverrides = ref<PermissionOverrides>({ granted: [], revoked: [] })
const editingRolePerms = ref<string[]>([])

const userColumns = computed(() => [
  { title: 'ID', key: 'id', width: 60 },
  { title: '用户名', key: 'username', width: 100 },
  { title: '昵称', key: 'nickname', width: 100 },
  {
    title: '角色',
    key: 'role',
    width: 140,
    render: (row: User) => {
      if (row.id === authStore.userId) {
        return h(NTag, { type: 'success', size: 'small' }, { default: () => getRoleDisplayName(row.role) })
      }
      return h(NSelect, {
        value: row.role,
        options: ROLE_OPTIONS,
        size: 'small',
        style: 'width: 120px',
        onUpdateValue: (val: string) => updateUserRole(row.id, val),
      })
    },
  },
  {
    title: '状态',
    key: 'is_active',
    width: 80,
    render: (row: User) => {
      if (row.id === authStore.userId) {
        return h(NTag, { type: 'success', size: 'small' }, { default: () => '活跃' })
      }
      return h(NSwitch, {
        value: row.is_active,
        size: 'small',
        onUpdateValue: (val: boolean) => toggleUserActive(row.id, val),
      })
    },
  },
  {
    title: '最后登录',
    key: 'last_login',
    width: 150,
    render: (row: User) => formatTime(row.last_login),
  },
  {
    title: '操作',
    key: 'actions',
    width: 120,
    render: (row: User) => {
      if (row.id === authStore.userId) {
        return h(NText, { depth: 3, style: 'font-size:12px' }, { default: () => '当前用户' })
      }
      return h(NButton, {
        size: 'small',
        quaternary: true,
        type: 'primary',
        onClick: () => openPermissionEdit(row),
      }, { default: () => '权限覆盖' })
    },
  },
])

async function loadUsers() {
  userManagementLoading.value = true
  try {
    const [userData, roleData, permData] = await Promise.all([
      PermissionService.GetAllUsers(),
      PermissionService.GetAllRoles(),
      PermissionService.GetAllPermissions(),
    ])
    users.value = (userData || []).map((u: any) => ({
      id: u.id,
      username: u.username,
      nickname: u.nickname,
      role: u.role,
      permission_overrides: u.permission_overrides || '{}',
      is_active: u.is_active,
      last_login: u.last_login,
      created_at: u.created_at,
      updated_at: u.updated_at,
    }))
    roles.value = (roleData || []) as any[]
    allPermissions.value = permData || []
  } catch (e: any) {
    message.error(`加载用户列表失败: ${e?.message || '未知错误'}`)
  } finally {
    userManagementLoading.value = false
  }
}

async function updateUserRole(targetUserId: number, newRole: string) {
  try {
    await PermissionService.UpdateUserRole(authStore.userId, targetUserId, newRole)
    message.success('角色已更新')
    logStore.success('auth', `更新用户角色: ID ${targetUserId} → ${newRole}`)
    await loadUsers()
  } catch (e: any) {
    message.error(e?.message || '更新角色失败')
    logStore.error('auth', `更新角色失败: ${e?.message}`)
  }
}

async function toggleUserActive(targetUserId: number, isActive: boolean) {
  try {
    await PermissionService.ToggleUserActive(authStore.userId, targetUserId, isActive)
    const status = isActive ? '启用' : '禁用'
    message.success(`用户已${status}`)
    logStore.success('auth', `用户状态变更: ID ${targetUserId} → ${status}`)
    await loadUsers()
  } catch (e: any) {
    message.error(e?.message || '操作失败')
    logStore.error('auth', `用户状态变更失败: ${e?.message}`)
  }
}

function openPermissionEdit(user: User) {
  editingUser.value = user
  try {
    const parsed = JSON.parse(user.permission_overrides || '{}')
    editingOverrides.value = {
      granted: parsed.granted || [],
      revoked: parsed.revoked || [],
    }
  } catch {
    editingOverrides.value = { granted: [], revoked: [] }
  }
  const role = roles.value.find(r => r.name === user.role)
  if (role) {
    try {
      editingRolePerms.value = JSON.parse(role.permissions || '[]')
    } catch {
      editingRolePerms.value = []
    }
  } else {
    editingRolePerms.value = []
  }
  showPermissionModal.value = true
}

function isPermGranted(perm: string): boolean {
  return editingOverrides.value.granted.includes(perm)
}

function isPermRevoked(perm: string): boolean {
  return editingOverrides.value.revoked.includes(perm)
}

function isPermInRole(perm: string): boolean {
  return editingRolePerms.value.includes(perm)
}

function getPermEffective(perm: string): boolean {
  if (isPermRevoked(perm)) return false
  if (isPermGranted(perm)) return true
  return isPermInRole(perm)
}

function togglePermOverride(perm: string) {
  const inRole = isPermInRole(perm)
  const granted = editingOverrides.value.granted
  const revoked = editingOverrides.value.revoked

  if (inRole) {
    if (revoked.includes(perm)) {
      editingOverrides.value.revoked = revoked.filter(p => p !== perm)
    } else {
      editingOverrides.value.revoked = [...revoked, perm]
      editingOverrides.value.granted = granted.filter(p => p !== perm)
    }
  } else {
    if (granted.includes(perm)) {
      editingOverrides.value.granted = granted.filter(p => p !== perm)
    } else {
      editingOverrides.value.granted = [...granted, perm]
      editingOverrides.value.revoked = revoked.filter(p => p !== perm)
    }
  }
}

async function savePermissionOverrides() {
  if (!editingUser.value) return
  try {
    const overrides = new BindingPermissionOverrides({
      granted: editingOverrides.value.granted,
      revoked: editingOverrides.value.revoked,
    })
    await PermissionService.UpdateUserPermissionOverrides(
      authStore.userId,
      editingUser.value.id,
      overrides
    )
    message.success('权限覆盖已保存')
    logStore.success('auth', `更新用户权限覆盖: ${editingUser.value.username}`)
    showPermissionModal.value = false
    await loadUsers()
  } catch (e: any) {
    message.error(e?.message || '保存失败')
    logStore.error('auth', `权限覆盖保存失败: ${e?.message}`)
  }
}

function getRoleDisplayName(roleName: string): string {
  const opt = ROLE_OPTIONS.find(r => r.value === roleName)
  return opt ? opt.label : roleName
}

function formatTime(t: string | null): string {
  if (!t) return '-'
  return new Date(t).toLocaleString('zh-CN')
}

interface TimeSyncResultView {
  success: boolean
  measured: boolean
  offset_ms: number
  rtt_ms: number
  adjusted: boolean
  after_measured: boolean
  after_offset_ms: number
  need_admin: boolean
  message: string
  key_label: string
  auto: boolean
  finished_at: string
}

const timeSyncing = ref(false)
const autoTimeSync = ref(false)
const autoTimeSaving = ref(false)
const autoTimeIntervalMin = ref(30)
const timeSyncResult = ref<TimeSyncResultView | null>(null)

const timeSyncAlertType = computed<'success' | 'info' | 'warning'>(() => {
  const r = timeSyncResult.value
  if (!r) return 'info'
  if (r.success && r.adjusted) return 'success'
  if (r.success) return 'info'
  return 'warning'
})

async function loadTimeSyncStatus() {
  if (!authStore.userId) return
  try {
    const st: any = await TimeSyncService.GetStatus(authStore.userId)
    autoTimeSync.value = !!st?.auto_enabled
    if (st?.interval_min) autoTimeIntervalMin.value = st.interval_min
    if (st?.last) timeSyncResult.value = st.last as TimeSyncResultView
  } catch {  }
}

async function syncBinanceTime() {
  if (!authStore.userId || timeSyncing.value) return
  timeSyncing.value = true
  try {
    const r = (await TimeSyncService.SyncBinanceTime(authStore.userId)) as unknown as TimeSyncResultView
    timeSyncResult.value = r
    if (r.success) {
      message.success(r.adjusted ? '已按币安时间修改系统时间' : '本机时间准确,不需要修改')
    } else {
      message.warning(r.need_admin ? '没有修改成功:需要以管理员身份运行' : (r.message || '同步失败'))
    }
    logStore.info('settings', '同步币安时间', r.message)
  } catch (e: any) {
    message.error(e?.message || '同步失败')
  } finally {
    timeSyncing.value = false
  }
}

async function onAutoTimeSyncChange(checked: boolean) {
  if (!authStore.userId || autoTimeSaving.value) return
  const before = autoTimeSync.value
  autoTimeSync.value = checked
  autoTimeSaving.value = true
  try {
    await TimeSyncService.SetAutoSync(authStore.userId, checked)
    message.success(checked ? `已开启自动同步,每 ${autoTimeIntervalMin.value} 分钟一次` : '已关闭自动同步')
  } catch (e: any) {
    autoTimeSync.value = before
    message.error(e?.message || '保存失败')
  } finally {
    autoTimeSaving.value = false
  }
}

let firstActivation = true

onActivated(async () => {
  if (firstActivation) {
    firstActivation = false
    return
  }
  await loadProxies()
  await loadTimeSyncStatus()
  if (isAdmin.value) {
    await loadUsers()
  }
})

onMounted(async () => {
  await loadSettings()
  await loadTimeSyncStatus()
  await loadProxies()
  if (isAdmin.value) {
    await loadUsers()
  }
})
</script>

<template>
  <div class="settings">
    <NTabs type="line" animated :value="activeTab" @update:value="onTabChange">
      <NTabPane name="general" tab="通用设置">
        <NCard>
          <NForm label-placement="left" label-width="140">
            <NFormItem label="主题模式">
              <NRadioGroup v-model:value="settingsForm.theme">
                <NSpace>
                  <NRadio value="dark">深色模式</NRadio>
                  <NRadio value="light">浅色模式</NRadio>
                </NSpace>
              </NRadioGroup>
            </NFormItem>

            <NFormItem :label="t('lang.label')">
              <NSpace align="center">
                <NRadioGroup :value="locale" @update:value="onLanguageChange">
                  <NSpace>
                    <NRadio v-for="opt in LOCALE_OPTIONS" :key="opt.value" :value="opt.value">{{ opt.label }}</NRadio>
                  </NSpace>
                </NRadioGroup>
                <NText depth="3" style="font-size: 12px">{{ t('settings.languageHint') }}</NText>
              </NSpace>
            </NFormItem>

            <NDivider title-placement="left" style="margin: 12px 0">
              <NText depth="3" style="font-size: 13px">数据刷新</NText>
            </NDivider>

            <NFormItem label="REST API 轮询间隔">
              <NSpace align="center">
                <NInputNumber
                  v-model:value="settingsForm.rest_api_refresh_interval"
                  :min="3"
                  :max="120"
                  :step="1"
                  style="width: 150px"
                />
                <NTag size="small" type="warning">
                  秒 (后端自动轮询所有 REST API 账户)
                </NTag>
              </NSpace>
            </NFormItem>

            <NFormItem label="UI 刷新间隔">
              <NSpace align="center">
                <NInputNumber
                  v-model:value="settingsForm.refresh_interval"
                  :min="0"
                  :max="300"
                  :step="5"
                  style="width: 150px"
                />
                <NTag size="small" type="info">秒 (界面显示刷新, 0 = 关闭)</NTag>
              </NSpace>
            </NFormItem>

            <NAlert type="info" :bordered="false" style="margin-bottom: 16px">
              <b>REST API 账户</b>: 后端按设定间隔自动轮询交易所，获取持仓、挂单、资金等信息<br>
              <b>WebSocket API 账户</b>: 建立长连接后交易所实时推送变动，无需轮询<br>
              <b>仪表盘/持仓总览</b>: 通过后端事件推送实时更新，无需前端手动刷新
            </NAlert>

            <NDivider title-placement="left" style="margin: 12px 0">
              <NText depth="3" style="font-size: 13px">币安时间</NText>
            </NDivider>

            <NFormItem label="同步币安时间">
              <NSpace align="center">
                <NButton :loading="timeSyncing" @click="syncBinanceTime">立即同步</NButton>
                <NCheckbox
                  :checked="autoTimeSync"
                  :disabled="autoTimeSaving"
                  @update:checked="onAutoTimeSyncChange"
                >
                  自动同步(每 {{ autoTimeIntervalMin }} 分钟,登录后自动开始)
                </NCheckbox>
              </NSpace>
            </NFormItem>

            <NAlert v-if="timeSyncResult" :type="timeSyncAlertType" :bordered="false" style="margin-bottom: 12px">
              {{ timeSyncResult.auto ? '[自动] ' : '' }}{{ timeSyncResult.message }}
              <br>
              <NText depth="3" style="font-size: 12px">
                <template v-if="timeSyncResult.measured">网络往返 {{ timeSyncResult.rtt_ms }} 毫秒(估算误差最多一半) · </template>
                <template v-if="timeSyncResult.key_label">经 {{ timeSyncResult.key_label }} 的代理 · </template>
                北京时间 {{ timeSyncResult.finished_at }}
              </NText>
            </NAlert>

            <NAlert type="default" :bordered="false" style="margin-bottom: 16px">
              币安要求签名请求的时间戳和币安服务器时间相差不超过 5 秒(本机慢)或 1 秒(本机快),否则报 -1021。
              同步时连测 5 次币安服务器时间,取网络往返最快的一次、扣掉一半往返时间算偏差;偏差超过 100 毫秒才修改这台电脑的系统时间。
              <b>修改系统时间需要管理员权限</b>:请右键 crypto-manager.exe 选「以管理员身份运行」,否则只能测出偏差、改不了。
            </NAlert>

            <NFormItem>
              <NButton type="primary" :loading="loading" @click="saveSettings">
                保存设置
              </NButton>
            </NFormItem>
          </NForm>
        </NCard>
      </NTabPane>

      <NTabPane name="proxy" tab="代理设置">
        <NCard>
          <template #header>
            <NSpace align="center" justify="space-between" style="width: 100%">
              <span>代理服务器列表</span>
              <NButton type="primary" size="small" @click="openProxyCreate">添加代理</NButton>
            </NSpace>
          </template>

          <NAlert type="info" style="margin-bottom: 16px">
            所在网络无法直接访问交易所 API，或 API Key 绑定了 IP 白名单时，需要配置代理。支持 HTTP、HTTPS、SOCKS5 和 SSR 代理格式。          </NAlert>

          <NDataTable
            :columns="proxyColumns"
            :data="proxies"
            :bordered="false"
            :single-line="false"
            size="small"
          />
        </NCard>
      </NTabPane>

      <NTabPane name="security" tab="安全设置">
        <NCard title="修改启动密码(API 加解密密码)">
          <NText depth="3" style="font-size: 12px; display: block; margin-bottom: 12px">
            打开软件时输入的密码。修改后所有已保存的 API 密钥会用新密码重新加密。
          </NText>
          <NForm label-placement="left" label-width="100" style="max-width: 400px">
            <NFormItem label="旧密码">
              <NInput
                v-model:value="passwordForm.old_password"
                type="password"
                show-password-on="click"
                placeholder="请输入旧密码"
              />
            </NFormItem>
            <NFormItem label="新密码">
              <NInput
                v-model:value="passwordForm.new_password"
                type="password"
                show-password-on="click"
                placeholder="请输入新密码"
              />
            </NFormItem>
            <NFormItem label="确认密码">
              <NInput
                v-model:value="passwordForm.confirm_password"
                type="password"
                show-password-on="click"
                placeholder="请再次输入新密码"
              />
            </NFormItem>
            <NFormItem>
              <NButton type="primary" @click="changePassword">修改密码</NButton>
            </NFormItem>
          </NForm>
        </NCard>
      </NTabPane>

      <NTabPane v-if="false && isAdmin" name="users" tab="用户管理">
        <NCard>
          <template #header>
            <NSpace align="center" justify="space-between" style="width: 100%">
              <NSpace align="center" :size="12">
                <NIcon :component="PeopleOutline" :size="18" />
                <span>用户管理</span>
                <NBadge :value="users.length" type="info" />
              </NSpace>
              <NButton size="small" @click="loadUsers" :loading="userManagementLoading">
                <template #icon><NIcon :component="RefreshOutline" /></template>
                刷新
              </NButton>
            </NSpace>
          </template>

          <NAlert type="info" style="margin-bottom: 16px">
            管理系统用户的角色和权限。第一个注册的用户自动成为管理员，后续注册的用户默认为观察者角色。            点击「权限覆盖」可对单个用户额外授予或撤销权限。          </NAlert>

          <NDataTable
            :columns="userColumns"
            :data="users"
            :bordered="false"
            :single-line="false"
            size="small"
            :loading="userManagementLoading"
          >
            <template #empty>
              <NEmpty description="暂无用户数据" />
            </template>
          </NDataTable>
        </NCard>
      </NTabPane>

      <NTabPane name="about" tab="关于">
        <NCard title="Crypto API Manager">
          <NSpace vertical :size="8">
            <p>版本: 0.1.0</p>
            <p>框架: Wails v3 + Vue 3 + Naive UI</p>
            <p>后端: Go 1.25</p>
            <p>数据库: SQLite</p>
            <NDivider />
            <p>一个用于管理多交易所 API 的桌面工具，支持下单、查询持仓、订单管理等功能。</p>
          </NSpace>
        </NCard>
      </NTabPane>
    </NTabs>

    <NModal
      v-model:show="showProxyModal"
      :title="editingProxy ? '编辑代理' : '添加代理'"
      preset="card"
      style="width: 550px"
      :mask-closable="false"
    >
      <NForm label-placement="left" label-width="100">
        <NFormItem label="标签" required>
          <NInput v-model:value="proxyForm.label" placeholder="例如：HK 代理 1" />
        </NFormItem>
        <NFormItem label="代理类型" required>
          <NSelect v-model:value="proxyForm.type" :options="proxyTypeOptions" />
        </NFormItem>
        <NFormItem label="地址" required>
          <NInput v-model:value="proxyForm.host" placeholder="127.0.0.1 或域名" />
        </NFormItem>
        <NFormItem label="端口" required>
          <NInputNumber v-model:value="proxyForm.port" :min="1" :max="65535" style="width: 200px" />
        </NFormItem>
        <NFormItem label="用户名">
          <NInput v-model:value="proxyForm.username" placeholder="可选" />
        </NFormItem>
        <NFormItem label="密码">
          <NInput v-model:value="proxyForm.password" type="password" show-password-on="click" placeholder="可选" />
        </NFormItem>

        <template v-if="proxyForm.type === 'ssr'">
          <NDivider>SSR 配置</NDivider>
          <NFormItem label="加密方法">
            <NInput v-model:value="proxyForm.ssr_method" placeholder="aes-256-cfb" />
          </NFormItem>
          <NFormItem label="协议">
            <NInput v-model:value="proxyForm.ssr_protocol" placeholder="origin" />
          </NFormItem>
          <NFormItem label="混淆">
            <NInput v-model:value="proxyForm.ssr_obfs" placeholder="plain" />
          </NFormItem>
          <NFormItem label="混淆参数">
            <NInput v-model:value="proxyForm.ssr_obfs_param" placeholder="可选" />
          </NFormItem>
          <NFormItem label="协议参数">
            <NInput v-model:value="proxyForm.ssr_protocol_param" placeholder="可选" />
          </NFormItem>
        </template>

        <NFormItem label="设为默认">
          <NSwitch v-model:value="proxyForm.is_default" />
        </NFormItem>
      </NForm>

      <template #footer>
        <NSpace justify="space-between" style="width: 100%">
          <NButton :loading="testingProxyForm" @click="testProxyForm">测试连接</NButton>
          <NSpace justify="end">
            <NButton @click="showProxyModal = false">取消</NButton>
            <NButton type="primary" @click="saveProxy">
              {{ editingProxy ? '更新' : '添加' }}
            </NButton>
          </NSpace>
        </NSpace>
      </template>
    </NModal>

    <NModal
      v-model:show="showPermissionModal"
      :title="`权限覆盖 — ${editingUser?.username || ''}`"
      preset="card"
      style="width: 650px"
      :mask-closable="false"
    >
      <NAlert type="info" style="margin-bottom: 16px" :bordered="false">
        当前角色: <NTag size="small" type="primary">{{ getRoleDisplayName(editingUser?.role || '') }}</NTag>
        &nbsp;角色自带的权限为默认启用状态。你可以额外「授予」或「撤销」单个权限。      </NAlert>

      <div class="perm-grid">
        <div
          v-for="perm in allPermissions"
          :key="perm"
          class="perm-item"
          :class="{
            'perm-active': getPermEffective(perm),
            'perm-granted': isPermGranted(perm),
            'perm-revoked': isPermRevoked(perm),
          }"
          @click="togglePermOverride(perm)"
        >
          <div class="perm-name">{{ PERMISSION_LABELS[perm] || perm }}</div>
          <div class="perm-key">{{ perm }}</div>
          <div class="perm-status">
            <NTag v-if="isPermGranted(perm)" size="tiny" type="success" :bordered="false">+授予</NTag>
            <NTag v-else-if="isPermRevoked(perm)" size="tiny" type="error" :bordered="false">-撤销</NTag>
            <NTag v-else-if="isPermInRole(perm)" size="tiny" type="info" :bordered="false">角色默认</NTag>
            <NTag v-else size="tiny" :bordered="false">未启用</NTag>
          </div>
        </div>
      </div>

      <template #footer>
        <NSpace justify="end">
          <NButton @click="showPermissionModal = false">取消</NButton>
          <NButton type="primary" @click="savePermissionOverrides">保存权限覆盖</NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.settings {
  max-width: 900px;
}

.perm-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}

.perm-item {
  padding: 10px 12px;
  border-radius: 6px;
  border: 1px solid var(--n-border-color, rgba(255,255,255,0.09));
  cursor: pointer;
  transition: all 0.2s;
  opacity: 0.5;
}

.perm-item:hover {
  border-color: #2080f0;
}

.perm-item.perm-active {
  opacity: 1;
}

.perm-item.perm-granted {
  border-color: #18a058;
  background: rgba(24, 160, 88, 0.06);
  opacity: 1;
}

.perm-item.perm-revoked {
  border-color: #d03050;
  background: rgba(208, 48, 80, 0.06);
  opacity: 1;
}

.perm-name {
  font-size: 13px;
  font-weight: 500;
  margin-bottom: 2px;
}

.perm-key {
  font-size: 11px;
  color: #888;
  font-family: 'Cascadia Code', 'Fira Code', monospace;
  margin-bottom: 4px;
}

.perm-status {
  display: flex;
  align-items: center;
}

</style>

