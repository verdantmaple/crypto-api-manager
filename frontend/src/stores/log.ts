import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { OperationLogService, RuntimeLogService } from '@services/index'
import { formatBeijing } from '@/composables/beijingTime'

export type LogLevel = 'info' | 'success' | 'warning' | 'error'
export type LogCategory = 'api' | 'trade' | 'order' | 'sync' | 'proxy' | 'auth' | 'settings' | 'system' | 'wallet'

export const operationCategories: LogCategory[] = ['trade', 'order', 'wallet', 'api', 'sync', 'settings', 'proxy', 'auth']
export const logCategoryLabels: Record<LogCategory, string> = {
  trade: '交易',
  order: '委托',
  wallet: '资金',
  api: 'API',
  sync: '刷新',
  settings: '设置',
  proxy: '代理',
  auth: '账户',
  system: '系统',
}

export interface LogEntry {
  id: number
  timestamp: string
  level: LogLevel
  category: LogCategory
  message: string
  detail?: string
}

let nextId = 1

function getCurrentUserID(): number {
  try {
    const raw = localStorage.getItem('user')
    if (!raw) return 0
    const parsed = JSON.parse(raw)
    return Number(parsed?.id) || 0
  } catch {
    return 0
  }
}

function formatTimestamp(input?: string | Date): string {
  return formatBeijing(input || new Date())
}

export const useLogStore = defineStore('log', () => {
  const logs = ref<LogEntry[]>([])
  const maxLogs = 500
  const loaded = ref(false)

  const recentLogs = computed(() => logs.value.slice(0, 100))

  async function loadPersistedLogs(limit = maxLogs) {
    try {
      const rows = await OperationLogService.ListOperations(limit)
      logs.value = (rows || []).map((item: any, index: number) => ({
        id: Number(item.id) || index + 1,
        timestamp: formatTimestamp(item.created_at),
        level: (item.level || 'info') as LogLevel,
        category: (item.category || 'system') as LogCategory,
        message: item.message || '',
        detail: item.detail || '',
      }))
      const maxId = logs.value.reduce((acc, item) => Math.max(acc, item.id), 0)
      nextId = maxId + 1
    } catch {
    } finally {
      loaded.value = true
    }
  }

  function appendLocal(level: LogLevel, category: LogCategory, message: string, detail?: string) {
    const entry: LogEntry = {
      id: nextId++,
      timestamp: formatTimestamp(),
      level,
      category,
      message,
      detail,
    }
    logs.value.unshift(entry)
    if (logs.value.length > maxLogs) {
      logs.value = logs.value.slice(0, maxLogs)
    }
  }

  function addLog(level: LogLevel, category: LogCategory, message: string, detail?: string) {
    if (category === 'system') {
      void RuntimeLogService.AddFromFrontend(level, message, detail || '').catch(() => {
      })
      return
    }
    appendLocal(level, category, message, detail)
    void OperationLogService.Add(getCurrentUserID(), level, category, message, detail || '', 'frontend')
  }

  function info(category: LogCategory, message: string, detail?: string) {
    addLog('info', category, message, detail)
  }

  function success(category: LogCategory, message: string, detail?: string) {
    addLog('success', category, message, detail)
  }

  function warning(category: LogCategory, message: string, detail?: string) {
    addLog('warning', category, message, detail)
  }

  function error(category: LogCategory, message: string, detail?: string) {
    addLog('error', category, message, detail)
  }

  function getLogsByCategory(category: LogCategory) {
    return logs.value.filter(log => log.category === category)
  }

  function clearByCategories(categories: LogCategory[]) {
    logs.value = logs.value.filter(log => !categories.includes(log.category))
    void OperationLogService.ClearByCategories(categories)
  }

  if (!loaded.value) {
    void loadPersistedLogs()
  }

  return {
    logs,
    loaded,
    recentLogs,
    loadPersistedLogs,
    addLog,
    info,
    success,
    warning,
    error,
    clearByCategories,
    getLogsByCategory,
  }
})
