import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { AuthService } from '@services/index'
import { LoginRequest, RegisterRequest } from '@services/models'
import { useLogStore } from '@/stores/log'
import type { User } from '@/types'

export const useAuthStore = defineStore('auth', () => {
  const token = ref<string | null>(localStorage.getItem('token'))
  const user = ref<User | null>(null)
  const permissions = ref<string[]>([])
  const loading = ref(false)
  const log = useLogStore()

  const isLoggedIn = computed(() => !!token.value)
  const isAdmin = computed(() => user.value?.role === 'admin')
  const userId = computed(() => user.value?.id || 0)

  const savedUser = localStorage.getItem('user')
  if (savedUser) {
    try {
      user.value = JSON.parse(savedUser)
    } catch {
      localStorage.removeItem('user')
    }
  }
  const savedPerms = localStorage.getItem('permissions')
  if (savedPerms) {
    try {
      permissions.value = JSON.parse(savedPerms)
    } catch {
      localStorage.removeItem('permissions')
    }
  }

  async function login(req: { username: string; password: string }) {
    loading.value = true
    try {
      const loginReq = new LoginRequest({ username: req.username, password: req.password })
      const response = await AuthService.Login(loginReq)
      if (!response) throw new Error('登录失败')
      token.value = response.token
      user.value = {
        id: response.user.id,
        username: response.user.username,
        nickname: response.user.nickname,
        role: response.user.role,
        permission_overrides: response.user.permission_overrides || '{}',
        is_active: response.user.is_active,
        last_login: response.user.last_login,
        created_at: response.user.created_at,
      }
      permissions.value = response.permissions || []
      localStorage.setItem('token', response.token)
      localStorage.setItem('user', JSON.stringify(user.value))
      localStorage.setItem('permissions', JSON.stringify(permissions.value))
      log.success('auth', `用户 ${req.username} 登录成功`)
      return response
    } catch (e: any) {
      log.error('auth', `登录失败: ${e?.message || '未知错误'}`)
      throw e
    } finally {
      loading.value = false
    }
  }

  async function localLogin() {
    loading.value = true
    try {
      const response = await AuthService.LocalLogin()
      if (!response) throw new Error('本地登录失败')
      token.value = response.token
      user.value = {
        id: response.user.id,
        username: response.user.username,
        nickname: response.user.nickname,
        role: response.user.role,
        permission_overrides: response.user.permission_overrides || '{}',
        is_active: response.user.is_active,
        last_login: response.user.last_login,
        created_at: response.user.created_at,
      }
      permissions.value = response.permissions || []
      localStorage.setItem('token', response.token)
      localStorage.setItem('user', JSON.stringify(user.value))
      localStorage.setItem('permissions', JSON.stringify(permissions.value))
      return response
    } finally {
      loading.value = false
    }
  }

  async function register(username: string, password: string, nickname: string) {
    loading.value = true
    try {
      const req = new RegisterRequest({ username, password, nickname })
      const newUser = await AuthService.Register(req)
      log.success('auth', `注册成功: ${username}`)
      return newUser
    } catch (e: any) {
      log.error('auth', `注册失败: ${e?.message || '未知错误'}`)
      throw e
    } finally {
      loading.value = false
    }
  }

  function logout() {
    const username = user.value?.username || '未知用户'
    token.value = null
    user.value = null
    permissions.value = []
    localStorage.removeItem('token')
    localStorage.removeItem('user')
    localStorage.removeItem('permissions')
    log.info('auth', `用户 ${username} 已退出登录`)
  }

  async function checkNeedSetup(): Promise<boolean> {
    try {
      const hasAdmin = await AuthService.HasAdminUser()
      return !hasAdmin
    } catch {
      return true
    }
  }

  async function changePassword(oldPassword: string, newPassword: string) {
    try {
      await AuthService.ChangePassword(userId.value, oldPassword, newPassword)
      log.success('auth', '密码修改成功')
    } catch (e: any) {
      log.error('auth', `密码修改失败: ${e?.message || '未知错误'}`)
      throw e
    }
  }

  return {
    token,
    user,
    permissions,
    loading,
    isLoggedIn,
    isAdmin,
    userId,
    login,
    localLogin,
    register,
    logout,
    checkNeedSetup,
    changePassword,
  }
})
