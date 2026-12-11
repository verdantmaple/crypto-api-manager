<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import {
  NLayoutHeader,
  NSpace,
  NButton,
  NIcon,
  NDropdown,
  NAvatar,
  NBadge,
  NTooltip,
  useMessage,
  useDialog,
} from 'naive-ui'
import {
  MenuOutline,
  SunnyOutline,
  MoonOutline,
  NotificationsOutline,
  PersonOutline,
  LogOutOutline,
  SettingsOutline,
  RemoveOutline,
  SquareOutline,
  CloseOutline,
  CopyOutline,
  GlobeOutline,
  LanguageOutline,
} from '@vicons/ionicons5'
import { useTheme } from '@/composables/useTheme'
import { useLocale, LOCALE_OPTIONS, type AppLocale } from '@/composables/useLocale'
import { useAuthStore } from '@/stores/auth'
import { useSettingsStore } from '@/stores/settings'
import { useLogStore } from '@/stores/log'
import { useRouter } from 'vue-router'
import { Window } from '@wailsio/runtime'
import { ProxyService, ExchangeService } from '@services/index'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const settingsStore = useSettingsStore()
const logStore = useLogStore()
const message = useMessage()
const dialog = useDialog()
const { isDark, toggleTheme } = useTheme()
const { t, locale, setLocale } = useLocale()

const languageOptions = computed(() =>
  LOCALE_OPTIONS.map(opt => ({
    label: (opt.value === locale.value ? '✓ ' : '\u3000') + opt.label,
    key: opt.value,
  }))
)

function handleLanguageSelect(key: string) {
  setLocale(key as AppLocale)
}
const isMaximized = ref(false)

const proxyEnabled = computed(() => !!(settingsStore.settings as any)?.proxy_enabled)
const proxyToggling = ref(false)

async function ensureSettingsLoaded() {
  if (!settingsStore.settings && authStore.userId) {
    try {
      await settingsStore.loadSettings(authStore.userId)
    } catch {
    }
  }
}

async function toggleProxy() {
  if (proxyToggling.value) return
  const userId = authStore.userId
  if (!userId) return

  if (!proxyEnabled.value) {
    proxyToggling.value = true
    try {
      const proxies = await ProxyService.List(userId)
      const activeProxies = (proxies || []).filter((p: any) => p.is_active)
      if (activeProxies.length === 0) {
        dialog.warning({
          title: t('header.noProxyTitle'),
          content: t('header.noProxyContent'),
          positiveText: t('header.goAdd'),
          negativeText: t('common.cancel'),
          onPositiveClick: () => {
            router.push('/settings')
          },
        })
        return
      }
      await settingsStore.updateSettings(userId, { proxy_enabled: true } as any)
      await ExchangeService.CloseAll()
      message.success(t('header.proxyEnabledMsg'))
      logStore.success('proxy', '全局代理已启用')
    } catch (e: any) {
      message.error(e?.message || t('header.proxyEnableFailed'))
      logStore.error('proxy', '启用全局代理失败', e?.message)
    } finally {
      proxyToggling.value = false
    }
  } else {
    proxyToggling.value = true
    try {
      await settingsStore.updateSettings(userId, { proxy_enabled: false } as any)
      await ExchangeService.CloseAll()
      message.info(t('header.proxyDisabledMsg'))
      logStore.info('proxy', '全局代理已关闭')
    } catch (e: any) {
      message.error(e?.message || t('header.proxyDisableFailed'))
      logStore.error('proxy', '关闭全局代理失败', e?.message)
    } finally {
      proxyToggling.value = false
    }
  }
}

const emit = defineEmits<{
  (e: 'toggle-sidebar'): void
}>()

const pageTitle = computed(() => {
  const titleKey = route.meta.titleKey as string | undefined
  if (titleKey) {
    return t(titleKey)
  }
  return (route.meta.title as string) || 'Crypto API Manager'
})

const userOptions = computed(() => [
  {
    label: t('menu.settings'),
    key: 'settings',
    icon: () => null,
  },
  {
    type: 'divider' as const,
    key: 'd1',
  },
  {
    label: t('header.lockAndExit'),
    key: 'logout',
    icon: () => null,
  },
])

async function handleUserAction(key: string) {
  if (key === 'logout') {
    authStore.logout()
    const { useVaultStore } = await import('@/stores/vault')
    await useVaultStore().lock()
    router.push('/unlock')
  } else if (key === 'settings') {
    router.push('/settings')
  }
}

async function minimizeWindow() {
  await Window.Minimise()
}

async function toggleMaximize() {
  await Window.ToggleMaximise()
  isMaximized.value = await Window.IsMaximised()
}

async function closeWindow() {
  await Window.Close()
}

function updateMaximizedBodyClass(maximized: boolean) {
  if (maximized) {
    document.body.classList.add('maximized')
  } else {
    document.body.classList.remove('maximized')
  }
}

async function checkMaximized() {
  try {
    const state = await Window.IsMaximised()
    isMaximized.value = state
    updateMaximizedBodyClass(state)
  } catch {
  }
}

let checkInterval: ReturnType<typeof setInterval> | null = null
onMounted(() => {
  checkMaximized()
  checkInterval = setInterval(checkMaximized, 500)
  ensureSettingsLoaded()
})
onUnmounted(() => {
  if (checkInterval) clearInterval(checkInterval)
})
</script>

<template>
  <NLayoutHeader bordered class="header">
    <div class="header-left" style="--wails-draggable: drag">
      <NButton quaternary circle @click="emit('toggle-sidebar')" style="--wails-draggable: no-drag">
        <template #icon>
          <NIcon :component="MenuOutline" />
        </template>
      </NButton>
      <h2 class="page-title">{{ pageTitle }}</h2>
    </div>

    <div class="header-right">
      <NTooltip trigger="hover">
        <template #trigger>
          <NButton
            quaternary
            circle
            :loading="proxyToggling"
            :class="{ 'proxy-on': proxyEnabled }"
            @click="toggleProxy"
          >
            <template #icon>
              <NIcon :component="GlobeOutline" />
            </template>
          </NButton>
        </template>
        {{ proxyEnabled ? t('header.proxyOnTip') : t('header.proxyOffTip') }}
      </NTooltip>

      <NDropdown :options="languageOptions" trigger="click" @select="handleLanguageSelect">
        <span>
          <NTooltip trigger="hover">
            <template #trigger>
              <NButton quaternary circle>
                <template #icon>
                  <NIcon :component="LanguageOutline" />
                </template>
              </NButton>
            </template>
            {{ t('lang.switchTip') }}
          </NTooltip>
        </span>
      </NDropdown>

      <NTooltip trigger="hover">
        <template #trigger>
          <NButton quaternary circle @click="toggleTheme">
            <template #icon>
              <NIcon :component="isDark ? SunnyOutline : MoonOutline" />
            </template>
          </NButton>
        </template>
        {{ isDark ? t('header.toLight') : t('header.toDark') }}
      </NTooltip>

      <NTooltip trigger="hover">
        <template #trigger>
          <NBadge :value="0" :max="99">
            <NButton quaternary circle>
              <template #icon>
                <NIcon :component="NotificationsOutline" />
              </template>
            </NButton>
          </NBadge>
        </template>
        {{ t('header.notifications') }}
      </NTooltip>

      <NDropdown
        :options="userOptions"
        @select="handleUserAction"
        trigger="click"
      >
        <NButton quaternary class="user-btn">
          <NSpace align="center" :size="8">
            <NAvatar :size="28" round style="background: linear-gradient(135deg, #18a058, #2080f0)">
              <NIcon :component="PersonOutline" />
            </NAvatar>
            <span class="username">{{ authStore.user?.nickname || authStore.user?.username || t('common.user') }}</span>
          </NSpace>
        </NButton>
      </NDropdown>

      <div class="window-controls-divider"></div>

      <div class="window-controls">
        <button class="win-btn" @click="minimizeWindow" :title="t('header.minimize')">
          <NIcon :component="RemoveOutline" :size="16" />
        </button>
        <button class="win-btn" @click="toggleMaximize" :title="isMaximized ? t('header.restore') : t('header.maximize')">
          <NIcon :component="isMaximized ? CopyOutline : SquareOutline" :size="14" />
        </button>
        <button class="win-btn win-btn-close" @click="closeWindow" :title="t('common.close')">
          <NIcon :component="CloseOutline" :size="16" />
        </button>
      </div>
    </div>
  </NLayoutHeader>
</template>

<style scoped>
.header {
  height: 48px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 0 0 16px;
  user-select: none;
  --wails-draggable: drag;
}

.header-left {
  display: flex;
  align-items: center;
  gap: 12px;
  flex: 1;
  height: 100%;
}

.page-title {
  font-size: 15px;
  font-weight: 600;
  margin: 0;
  pointer-events: none;
}

.header-right {
  display: flex;
  align-items: center;
  gap: 4px;
  --wails-draggable: no-drag;
}

.user-btn {
  padding: 4px 8px;
}

.proxy-on {
  color: #18a058;
}

.username {
  font-size: 14px;
}

.window-controls-divider {
  width: 1px;
  height: 20px;
  background: var(--n-border-color, rgba(128, 128, 128, 0.3));
  margin: 0 6px;
}

.window-controls {
  display: flex;
  align-items: center;
  height: 48px;
}

.win-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 46px;
  height: 48px;
  border: none;
  background: transparent;
  color: var(--n-text-color, inherit);
  cursor: pointer;
  transition: background-color 0.15s ease;
  outline: none;
}

.win-btn:hover {
  background: rgba(128, 128, 128, 0.15);
}

.win-btn:active {
  background: rgba(128, 128, 128, 0.25);
}

.win-btn-close:hover {
  background: #e81123;
  color: #fff;
}

.win-btn-close:active {
  background: #c50f1f;
  color: #fff;
}
</style>
