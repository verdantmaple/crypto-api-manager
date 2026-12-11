<script setup lang="ts">
import { computed, h } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { NIcon, NLayoutSider, NMenu } from 'naive-ui'
import type { MenuOption } from 'naive-ui'
import {
  BarChartOutline,
  DocumentTextOutline,
  GlobeOutline,
  KeyOutline,
  PeopleOutline,
  SearchOutline,
  SettingsOutline,
  SpeedometerOutline,
  SwapHorizontalOutline,
  WalletOutline,
} from '@vicons/ionicons5'
import { usePermission } from '@/composables/usePermission'
import { PERMISSIONS } from '@/types'
import { useLocale } from '@/composables/useLocale'

const router = useRouter()
const route = useRoute()
const { can } = usePermission()
const { t } = useLocale()

const collapsed = defineModel<boolean>('collapsed', { default: false })

const SHOW_WEB3_MENU = false

function renderIcon(icon: any) {
  return () => h(NIcon, null, { default: () => h(icon) })
}

const allMenuItems: (MenuOption & { permission?: string; labelKey?: string })[] = [
  {
    labelKey: 'menu.dashboard',
    key: 'dashboard',
    icon: renderIcon(SpeedometerOutline),
    permission: PERMISSIONS.DASHBOARD_VIEW,
  },
  {
    labelKey: 'menu.apiManagement',
    key: 'api-management',
    icon: renderIcon(KeyOutline),
    permission: PERMISSIONS.API_KEY_VIEW,
  },
  {
    labelKey: 'menu.subAccountApi',
    key: 'sub-account-api',
    icon: renderIcon(PeopleOutline),
    permission: PERMISSIONS.API_KEY_VIEW,
  },
  {
    labelKey: 'menu.exchangeWallet',
    key: 'exchange-wallet',
    icon: renderIcon(WalletOutline),
    permission: PERMISSIONS.API_KEY_VIEW,
  },
  {
    labelKey: 'menu.positions',
    key: 'positions',
    icon: renderIcon(BarChartOutline),
    permission: PERMISSIONS.POSITION_VIEW,
  },
  {
    labelKey: 'menu.trading',
    key: 'trading',
    icon: renderIcon(SwapHorizontalOutline),
    permission: PERMISSIONS.TRADE_VIEW,
  },
  {
    labelKey: 'menu.orders',
    key: 'orders',
    icon: renderIcon(SearchOutline),
    permission: PERMISSIONS.ORDER_VIEW,
  },
  ...(SHOW_WEB3_MENU
    ? [
        {
          type: 'divider',
          key: 'divider-web3',
        } as any,
        {
          labelKey: 'menu.web3',
          key: 'web3',
          icon: renderIcon(GlobeOutline),
          permission: PERMISSIONS.WEB3_VIEW,
        },
        {
          labelKey: 'menu.cexWallet',
          key: 'cex-wallet',
          icon: renderIcon(WalletOutline),
          permission: PERMISSIONS.WEB3_VIEW,
        },
      ]
    : []),
  {
    type: 'divider',
    key: 'divider-system',
  } as any,
  {
    labelKey: 'menu.settings',
    key: 'settings',
    icon: renderIcon(SettingsOutline),
    permission: PERMISSIONS.SETTINGS_VIEW,
  },
  {
    labelKey: 'menu.logs',
    key: 'logs',
    icon: renderIcon(DocumentTextOutline),
    permission: PERMISSIONS.LOG_VIEW,
  },
]

const menuOptions = computed<MenuOption[]>(() => {
  return allMenuItems
    .filter(item => {
      if (!item.permission) return true
      return can(item.permission)
    })
    .map(item => {
      if (!item.labelKey) return item
      return { ...item, label: t(item.labelKey) }
    })
})

const activeKey = computed(() => {
  const path = route.path.replace('/', '')
  return path || 'dashboard'
})

function handleMenuUpdate(key: string) {
  router.push(`/${key}`)
}
</script>

<template>
  <NLayoutSider
    bordered
    :collapsed="collapsed"
    collapse-mode="width"
    :collapsed-width="64"
    :width="220"
    :native-scrollbar="false"
    class="sidebar"
  >
    <div class="logo" :class="{ 'logo-collapsed': collapsed }">
      <img class="logo-icon" src="/appicon.png" alt="logo" />
      <transition name="fade">
        <span v-if="!collapsed" class="logo-text">Crypto Manager</span>
      </transition>
    </div>
    <NMenu
      :collapsed="collapsed"
      :collapsed-width="64"
      :collapsed-icon-size="22"
      :options="menuOptions"
      :value="activeKey"
      @update:value="handleMenuUpdate"
    />
  </NLayoutSider>
</template>

<style scoped>
.sidebar {
  height: 100vh;
  user-select: none;
}

.logo {
  display: flex;
  align-items: center;
  padding: 16px;
  gap: 10px;
  height: 60px;
  border-bottom: 1px solid var(--n-border-color);
  overflow: hidden;
  white-space: nowrap;
}

.logo-collapsed {
  justify-content: center;
  padding: 16px 0;
}

.logo-icon {
  width: 32px;
  height: 32px;
  border-radius: 8px;
  flex-shrink: 0;
  display: block;
}

.logo-text {
  font-size: 16px;
  font-weight: 600;
  background: linear-gradient(135deg, #18a058, #2080f0);
  -webkit-background-clip: text;
  -webkit-text-fill-color: transparent;
}
</style>
