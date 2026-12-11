<script setup lang="ts">
import { ref, onMounted, computed } from 'vue'
import { useRouter } from 'vue-router'
import {
  NCard,
  NForm,
  NFormItem,
  NInput,
  NButton,
  NIcon,
  NAlert,
  useMessage,
} from 'naive-ui'
import { LockClosedOutline, CloseOutline } from '@vicons/ionicons5'
import { useVaultStore } from '@/stores/vault'
import { useTheme } from '@/composables/useTheme'
import { useLocale, LOCALE_OPTIONS } from '@/composables/useLocale'
import { Window } from '@wailsio/runtime'

const router = useRouter()
const message = useMessage()
const vault = useVaultStore()
const { isDark } = useTheme()
const { t, locale, setLocale } = useLocale()

const firstTime = ref(false)
const ready = ref(false)
const loading = ref(false)
const password = ref('')

const subtitle = computed(() =>
  firstTime.value ? t('unlock.subtitleFirst') : t('unlock.subtitle')
)

async function closeWindow() {
  await Window.Close()
}

onMounted(async () => {
  await vault.refresh()
  if (vault.unlocked) {
    router.replace('/')
    return
  }
  firstTime.value = vault.initialized === false
  ready.value = true
})

async function handleSubmit() {
  if (!password.value) {
    message.warning(t('unlock.passwordRequired'))
    return
  }
  loading.value = true
  try {
    await vault.unlock(password.value)
    const check = await vault.runKeyCheck()
    if (check.status === 'mismatch') {
      message.warning(check.message, { duration: 8000 })
    }
    router.replace('/')
  } catch (e: any) {
    message.error(e?.message || e || t('unlock.enterFailed'))
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="unlock-container" :class="{ dark: isDark }" style="--wails-draggable: drag">
    <button class="unlock-close-btn" @click="closeWindow" :title="t('common.close')" style="--wails-draggable: no-drag">
      <NIcon :component="CloseOutline" :size="18" />
    </button>

    <div class="unlock-background">
      <div class="bg-shape shape-1"></div>
      <div class="bg-shape shape-2"></div>
    </div>

    <NCard v-if="ready" class="unlock-card" :bordered="false" style="--wails-draggable: no-drag">
      <div class="unlock-header">
        <img class="logo-icon" src="/appicon.png" alt="logo" />
        <h1 class="title">Crypto API Manager</h1>
        <p class="subtitle">{{ subtitle }}</p>
      </div>

      <NAlert v-if="firstTime" type="info" :bordered="false" style="margin-bottom: 16px">
        {{ t('unlock.firstTimeAlert') }}
      </NAlert>
      <NAlert v-else type="warning" :bordered="false" style="margin-bottom: 16px">
        {{ t('unlock.normalAlert') }}
      </NAlert>

      <NForm @submit.prevent="handleSubmit">
        <NFormItem :label="t('unlock.password')" path="password">
          <NInput
            v-model:value="password"
            type="password"
            show-password-on="click"
            :placeholder="t('unlock.passwordPlaceholder')"
            size="large"
            autofocus
          >
            <template #prefix>
              <NIcon :component="LockClosedOutline" />
            </template>
          </NInput>
        </NFormItem>

        <NButton
          type="primary"
          block
          size="large"
          :loading="loading"
          attr-type="submit"
          style="margin-top: 8px"
        >
          {{ firstTime ? t('unlock.submitFirst') : t('unlock.submit') }}
        </NButton>
      </NForm>

      <div class="unlock-lang">
        <template v-for="(opt, index) in LOCALE_OPTIONS" :key="opt.value">
          <span v-if="index > 0" class="unlock-lang-sep">|</span>
          <a
            class="unlock-lang-item"
            :class="{ active: opt.value === locale }"
            @click="setLocale(opt.value)"
          >{{ opt.label }}</a>
        </template>
      </div>
    </NCard>
  </div>
</template>

<style scoped>
.unlock-container {
  height: 100vh;
  width: 100vw;
  display: flex;
  align-items: center;
  justify-content: center;
  position: relative;
  overflow: hidden;
  border-radius: 10px;
}

.unlock-close-btn {
  position: absolute;
  top: 8px;
  right: 8px;
  z-index: 10;
  width: 36px;
  height: 36px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: none;
  background: transparent;
  color: inherit;
  opacity: 0.5;
  cursor: pointer;
  border-radius: 6px;
  transition: all 0.15s ease;
}

.unlock-close-btn:hover {
  opacity: 1;
  background: #e81123;
  color: #fff;
}

.unlock-container.dark {
  background: #1a1a2e;
}

.unlock-container:not(.dark) {
  background: #f0f2f5;
}

.unlock-background {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  overflow: hidden;
  z-index: 0;
}

.bg-shape {
  position: absolute;
  border-radius: 50%;
  opacity: 0.1;
}

.shape-1 {
  width: 600px;
  height: 600px;
  background: linear-gradient(135deg, #18a058, #2080f0);
  top: -200px;
  right: -100px;
}

.shape-2 {
  width: 400px;
  height: 400px;
  background: linear-gradient(135deg, #2080f0, #f0a020);
  bottom: -100px;
  left: -100px;
}

.unlock-card {
  width: 420px;
  z-index: 1;
  border-radius: 12px;
  box-shadow: 0 8px 32px rgba(0, 0, 0, 0.2);
}

.unlock-header {
  text-align: center;
  margin-bottom: 24px;
}

.logo-icon {
  width: 72px;
  height: 72px;
  display: block;
  margin: 0 auto 16px;
}

.title {
  font-size: 24px;
  font-weight: 700;
  margin: 0 0 4px;
}

.subtitle {
  font-size: 14px;
  opacity: 0.6;
  margin: 0;
}

.unlock-lang {
  margin-top: 16px;
  text-align: center;
  font-size: 13px;
  user-select: none;
}

.unlock-lang-sep {
  margin: 0 8px;
  opacity: 0.4;
}

.unlock-lang-item {
  cursor: pointer;
  opacity: 0.6;
}

.unlock-lang-item:hover {
  opacity: 1;
}

.unlock-lang-item.active {
  color: #18a058;
  opacity: 1;
  font-weight: 600;
}
</style>
