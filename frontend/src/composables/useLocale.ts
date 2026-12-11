import { ref, computed } from 'vue'
import { zhCN as naiveZhCN, dateZhCN, enUS as naiveEnUS, dateEnUS } from 'naive-ui'
import zhCNMessages from '@/locales/zh-CN'
import enUSMessages from '@/locales/en-US'
import type { LocaleMessages } from '@/locales/zh-CN'

export type AppLocale = 'zh-CN' | 'en-US'

const STORAGE_KEY = 'ui_locale'

const DEFAULT_LOCALE: AppLocale = 'zh-CN'

const MESSAGES: Record<AppLocale, LocaleMessages> = {
  'zh-CN': zhCNMessages,
  'en-US': enUSMessages,
}

const NAIVE_LOCALES = {
  'zh-CN': { locale: naiveZhCN, dateLocale: dateZhCN },
  'en-US': { locale: naiveEnUS, dateLocale: dateEnUS },
}

export const LOCALE_OPTIONS: { label: string; value: AppLocale }[] = [
  { label: '中文', value: 'zh-CN' },
  { label: 'English', value: 'en-US' },
]

function readSavedLocale(): AppLocale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'zh-CN' || saved === 'en-US') {
      return saved
    }
  } catch {
  }
  return DEFAULT_LOCALE
}

const locale = ref<AppLocale>(readSavedLocale())

function lookup(messages: LocaleMessages, key: string): string | undefined {
  const parts = key.split('.')
  let node: any = messages
  for (const part of parts) {
    if (node === null || node === undefined || typeof node !== 'object') {
      return undefined
    }
    node = node[part]
  }
  if (typeof node === 'string') {
    return node
  }
  return undefined
}

function t(key: string, params?: Record<string, string | number>): string {
  let text = lookup(MESSAGES[locale.value], key)
  if (text === undefined) {
    text = lookup(MESSAGES[DEFAULT_LOCALE], key)
  }
  if (text === undefined) {
    console.warn(`[i18n] missing key: ${key}`)
    return key
  }
  if (params) {
    for (const name of Object.keys(params)) {
      text = text.split(`{${name}}`).join(String(params[name]))
    }
  }
  return text
}

function setLocale(next: AppLocale) {
  if (!MESSAGES[next]) {
    return
  }
  locale.value = next
  try {
    localStorage.setItem(STORAGE_KEY, next)
  } catch {
  }
  document.documentElement.lang = next
}

document.documentElement.lang = locale.value

export function useLocale() {
  const isEnglish = computed(() => locale.value === 'en-US')
  const naiveLocale = computed(() => NAIVE_LOCALES[locale.value].locale)
  const naiveDateLocale = computed(() => NAIVE_LOCALES[locale.value].dateLocale)

  return {
    locale,
    isEnglish,
    t,
    setLocale,
    naiveLocale,
    naiveDateLocale,
  }
}
