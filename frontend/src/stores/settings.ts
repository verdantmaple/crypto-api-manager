import { defineStore } from 'pinia'
import { ref } from 'vue'
import { SettingsService } from '@services/index'
import { useTheme } from '@/composables/useTheme'
import type { AppSettings } from '@/types'

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<AppSettings | null>(null)
  const loading = ref(false)
  const initialized = ref(false)
  const { setTheme } = useTheme()

  async function loadSettings(userId: number) {
    loading.value = true
    try {
      const data = await SettingsService.GetSettings(userId)
      if (data) {
        settings.value = data as any
        if (!initialized.value && data.theme) {
          setTheme(data.theme as 'dark' | 'light')
          initialized.value = true
        }
      }
      return data
    } finally {
      loading.value = false
    }
  }

  async function updateSettings(userId: number, updates: Partial<AppSettings>) {
    loading.value = true
    try {
      const data = await SettingsService.UpdateSettings(userId, updates as any)
      if (data) {
        settings.value = data as any
        if (updates.theme) {
          setTheme(updates.theme)
        }
      }
      return data
    } finally {
      loading.value = false
    }
  }

  function getExcludedStablecoins(): string[] {
    if (!settings.value?.excluded_stablecoins) return []
    return settings.value.excluded_stablecoins
      .split(',')
      .map(s => s.trim().toUpperCase())
      .filter(s => s.length > 0)
  }

  return {
    settings,
    loading,
    loadSettings,
    updateSettings,
    getExcludedStablecoins,
  }
})
