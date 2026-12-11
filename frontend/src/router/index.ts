import { createRouter, createWebHashHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'

const ROUTE_PERMISSIONS: Record<string, string> = {
  dashboard: 'dashboard:view',
  'api-management': 'api_key:view',
  'sub-account-api': 'api_key:view',
  'exchange-wallet': 'api_key:view',
  positions: 'position:view',
  trading: 'trade:view',
  orders: 'order:view',
  web3: 'web3:view',
  'cex-wallet': 'web3:view',
  settings: 'settings:view',
  logs: 'log:view',
}

const routes: RouteRecordRaw[] = [
  {
    path: '/unlock',
    name: 'Unlock',
    component: () => import('@/views/Unlock.vue'),
    meta: { requiresAuth: false, requiresVault: false, title: '解锁保险库', titleKey: 'menu.unlock' },
  },
  {
    path: '/login',
    name: 'Login',
    component: () => import('@/views/Login.vue'),
    meta: { requiresAuth: false, title: '登录', titleKey: 'menu.login' },
  },
  {
    path: '/',
    component: () => import('@/components/layout/AppLayout.vue'),
    meta: { requiresAuth: true },
    children: [
      { path: '', redirect: '/dashboard' },
      {
        path: 'dashboard',
        name: 'Dashboard',
        component: () => import('@/views/Dashboard.vue'),
        meta: { title: '仪表盘', titleKey: 'menu.dashboard', permission: 'dashboard:view' },
      },
      {
        path: 'api-management',
        name: 'APIManagement',
        component: () => import('@/views/APIManagement.vue'),
        meta: { title: 'API 管理', titleKey: 'menu.apiManagement', permission: 'api_key:view' },
      },
      {
        path: 'sub-account-api',
        name: 'SubAccountAPI',
        component: () => import('@/views/SubAccountAPI.vue'),
        meta: { title: '子账户 API', titleKey: 'menu.subAccountApi', permission: 'api_key:view' },
      },
      {
        path: 'exchange-wallet',
        name: 'ExchangeWallet',
        component: () => import('@/views/ExchangeWallet.vue'),
        meta: { title: 'DEX钱包', titleKey: 'menu.exchangeWallet', permission: 'api_key:view' },
      },
      {
        path: 'positions',
        name: 'Positions',
        component: () => import('@/views/Positions.vue'),
        meta: { title: '持仓与委托', titleKey: 'menu.positions', permission: 'position:view' },
      },
      {
        path: 'trading',
        name: 'Trading',
        component: () => import('@/views/Trading.vue'),
        meta: { title: '交易', titleKey: 'menu.trading', permission: 'trade:view' },
      },
      {
        path: 'orders',
        name: 'Orders',
        component: () => import('@/views/DataQuery.vue'),
        meta: { title: '订单查询', titleKey: 'menu.orders', permission: 'order:view' },
      },
      {
        path: 'web3',
        name: 'Web3',
        component: () => import('@/views/Web3.vue'),
        meta: { title: 'Web3', titleKey: 'menu.web3', permission: 'web3:view' },
      },
      {
        path: 'cex-wallet',
        name: 'CEXWallet',
        component: () => import('@/views/CEXWallet.vue'),
        meta: { title: 'CEX钱包', titleKey: 'menu.cexWallet', permission: 'web3:view' },
      },
      {
        path: 'settings',
        name: 'Settings',
        component: () => import('@/views/Settings.vue'),
        meta: { title: '设置', titleKey: 'menu.settings', permission: 'settings:view' },
      },
      {
        path: 'logs',
        name: 'Logs',
        component: () => import('@/views/Logs.vue'),
        meta: { title: '日志', titleKey: 'menu.logs', permission: 'log:view' },
      },
    ],
  },
]

const router = createRouter({
  history: createWebHashHistory(),
  routes,
})

let tokenValidated = false

router.beforeEach(async (to, _from, next) => {
  if (to.meta.requiresVault !== false) {
    const { useVaultStore } = await import('@/stores/vault')
    const vault = useVaultStore()
    if (!vault.unlocked) {
      await vault.refresh()
      if (!vault.unlocked) {
        next('/unlock')
        return
      }
    }
  }

  let token = localStorage.getItem('token')

  if (to.path === '/login') {
    next('/dashboard')
    return
  }
  if (!token && to.meta.requiresAuth !== false) {
    try {
      const { useAuthStore } = await import('@/stores/auth')
      await useAuthStore().localLogin()
      token = localStorage.getItem('token')
      tokenValidated = true
    } catch {
      next('/unlock')
      return
    }
  }

  if (token && !tokenValidated) {
    try {
      const { AuthService } = await import('@services/index')
      await AuthService.ValidateToken(token)
      tokenValidated = true
    } catch {
      localStorage.removeItem('token')
      localStorage.removeItem('user')
      localStorage.removeItem('permissions')
      token = null
    }
  }

  if (to.meta.requiresAuth !== false && !token) {
    next('/login')
    return
  }
  if (to.path === '/login' && token) {
    next('/dashboard')
    return
  }

  const requiredPerm = to.meta.permission as string | undefined
  if (requiredPerm && token) {
    let perms: string[] = []
    try {
      const saved = localStorage.getItem('permissions')
      if (saved) perms = JSON.parse(saved)
    } catch {
    }

    if (perms.length > 0 && !perms.includes(requiredPerm)) {
      const firstAccessible = Object.entries(ROUTE_PERMISSIONS).find(([, perm]) => perms.includes(perm))
      next(firstAccessible ? `/${firstAccessible[0]}` : '/dashboard')
      return
    }
  }

  next()
})

export default router
