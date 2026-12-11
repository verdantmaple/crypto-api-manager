import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { VaultService } from '@services/index'

export const useVaultStore = defineStore('vault', () => {
  const initialized = ref<boolean | null>(null)
  const unlocked = ref(false)
  const keyCheck = ref<{ status: string; message: string }>({ status: 'locked', message: '' })
  const keyMismatch = computed(() => keyCheck.value.status === 'mismatch')

  async function runKeyCheck() {
    try {
      const r = await VaultService.KeyCheck()
      keyCheck.value = { status: r.status, message: r.message }
    } catch {
      keyCheck.value = { status: 'locked', message: '' }
    }
    return keyCheck.value
  }

  async function lock() {
    try {
      await VaultService.Lock()
    } catch {
    }
    unlocked.value = false
    keyCheck.value = { status: 'locked', message: '' }
  }

  async function refresh() {
    try {
      initialized.value = await VaultService.IsInitialized()
      unlocked.value = await VaultService.IsUnlocked()
      if (unlocked.value && keyCheck.value.status === 'locked') {
        await runKeyCheck()
      }
    } catch {
      initialized.value = null
      unlocked.value = false
    }
    return unlocked.value
  }

  async function setup(password: string) {
    await VaultService.SetupMasterPassword(password)
    initialized.value = true
    unlocked.value = true
  }

  async function unlock(password: string) {
    await VaultService.Unlock(password)
    unlocked.value = true
  }

  async function changePassword(oldPassword: string, newPassword: string) {
    await VaultService.ChangeMasterPassword(oldPassword, newPassword)
  }

  return { initialized, unlocked, keyCheck, keyMismatch, runKeyCheck, lock, refresh, setup, unlock, changePassword }
})
