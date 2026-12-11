import { computed } from 'vue'
import { useAuthStore } from '@/stores/auth'
import type { Permission } from '@/types'

export function usePermission() {
  const authStore = useAuthStore()

  const permissions = computed(() => new Set(authStore.permissions))

  function can(perm: Permission | string): boolean {
    return permissions.value.has(perm)
  }

  function canAny(perms: (Permission | string)[]): boolean {
    return perms.some(p => permissions.value.has(p))
  }

  function canAll(perms: (Permission | string)[]): boolean {
    return perms.every(p => permissions.value.has(p))
  }

  const isAdmin = computed(() => authStore.user?.role === 'admin')

  return {
    permissions,
    can,
    canAny,
    canAll,
    isAdmin,
  }
}
