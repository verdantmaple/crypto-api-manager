import { ref, computed, watch } from 'vue'
import { darkTheme, type GlobalTheme, type GlobalThemeOverrides } from 'naive-ui'

const themeMode = ref<'dark' | 'light'>(
  (localStorage.getItem('theme') as 'dark' | 'light') || 'light'
)

export function useTheme() {
  const isDark = computed(() => themeMode.value === 'dark')

  const naiveTheme = computed<GlobalTheme | null>(() => {
    return isDark.value ? darkTheme : null
  })

  const themeOverrides = computed<GlobalThemeOverrides>(() => ({
    common: {
      primaryColor: '#18a058',
      primaryColorHover: '#36ad6a',
      primaryColorPressed: '#0c7a43',
      primaryColorSuppl: '#36ad6a',
      ...(isDark.value
        ? {
            bodyColor: '#1a1a2e',
            cardColor: '#16213e',
            modalColor: '#16213e',
            popoverColor: '#16213e',
            tableColor: '#16213e',
            inputColor: '#0f3460',
            actionColor: '#16213e',
            borderColor: '#2a3a5c',
          }
        : {}),
    },
    Layout: isDark.value
      ? {
          headerColor: '#16213e',
          headerBorderColor: '#2a3a5c',
          siderColor: '#16213e',
          siderBorderColor: '#2a3a5c',
          color: '#1a1a2e',
        }
      : {
          headerColor: '#ffffff',
          headerBorderColor: '#efeff5',
          siderColor: '#ffffff',
          siderBorderColor: '#efeff5',
          color: '#f5f7fa',
        },
  }))

  function toggleTheme() {
    themeMode.value = isDark.value ? 'light' : 'dark'
    localStorage.setItem('theme', themeMode.value)
    applyThemeToBody()
  }

  function setTheme(mode: 'dark' | 'light') {
    themeMode.value = mode
    localStorage.setItem('theme', mode)
    applyThemeToBody()
  }

  function applyThemeToBody() {
    if (isDark.value) {
      document.body.classList.add('dark')
      document.body.classList.remove('light')
    } else {
      document.body.classList.add('light')
      document.body.classList.remove('dark')
    }
  }

  applyThemeToBody()

  watch(themeMode, () => {
    applyThemeToBody()
  })

  return {
    themeMode,
    isDark,
    naiveTheme,
    themeOverrides,
    toggleTheme,
    setTheme,
  }
}
