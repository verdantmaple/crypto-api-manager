<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import {
  NCard,
  NForm,
  NFormItem,
  NInput,
  NButton,
  NSpace,
  NIcon,
  NDivider,
  useMessage,
} from 'naive-ui'
import { PersonOutline, LockClosedOutline, CloseOutline } from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useTheme } from '@/composables/useTheme'
import { Window } from '@wailsio/runtime'

const router = useRouter()
const message = useMessage()
const authStore = useAuthStore()
const { isDark } = useTheme()

const isSetup = ref(false)
const isRegister = ref(false)
const formData = ref({
  username: '',
  password: '',
  nickname: '',
  confirmPassword: '',
})
const loading = ref(false)

async function closeWindow() {
  await Window.Close()
}

onMounted(async () => {
  isSetup.value = await authStore.checkNeedSetup()
  if (isSetup.value) {
    isRegister.value = true
  }
})

async function handleSubmit() {
  if (!formData.value.username || !formData.value.password) {
    message.warning('请输入用户名和密码')
    return
  }

  loading.value = true
  try {
    if (isRegister.value) {
      if (formData.value.password !== formData.value.confirmPassword) {
        message.error('两次输入的密码不一致')
        return
      }
      await authStore.register(
        formData.value.username,
        formData.value.password,
        formData.value.nickname
      )
      message.success('注册成功，请登录')
      isRegister.value = false
      formData.value.confirmPassword = ''
      formData.value.nickname = ''
    } else {
      await authStore.login({
        username: formData.value.username,
        password: formData.value.password,
      })
      message.success('登录成功')
      router.push('/dashboard')
    }
  } catch (e: any) {
    message.error(e?.message || e || '操作失败')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-container" :class="{ dark: isDark }" style="--wails-draggable: drag">
    <button class="login-close-btn" @click="closeWindow" title="关闭" style="--wails-draggable: no-drag">
      <NIcon :component="CloseOutline" :size="18" />
    </button>

    <div class="login-background">
      <div class="bg-shape shape-1"></div>
      <div class="bg-shape shape-2"></div>
      <div class="bg-shape shape-3"></div>
    </div>

    <NCard class="login-card" :bordered="false" style="--wails-draggable: no-drag">
      <div class="login-header">
        <div class="logo-icon">C</div>
        <h1 class="title">Crypto API Manager</h1>
        <p class="subtitle">{{ isSetup ? '初始化 - 创建管理员账号' : (isRegister ? '注册新账号' : '登录您的账号') }}</p>
      </div>

      <NForm @submit.prevent="handleSubmit">
        <NFormItem label="用户名" path="username">
          <NInput
            v-model:value="formData.username"
            placeholder="请输入用户名"
            size="large"
          >
            <template #prefix>
              <NIcon :component="PersonOutline" />
            </template>
          </NInput>
        </NFormItem>

        <NFormItem v-if="isRegister" label="昵称" path="nickname">
          <NInput
            v-model:value="formData.nickname"
            placeholder="请输入昵称（可选）"
            size="large"
          />
        </NFormItem>

        <NFormItem label="密码" path="password">
          <NInput
            v-model:value="formData.password"
            type="password"
            show-password-on="click"
            placeholder="请输入密码"
            size="large"
          >
            <template #prefix>
              <NIcon :component="LockClosedOutline" />
            </template>
          </NInput>
        </NFormItem>

        <NFormItem v-if="isRegister" label="确认密码" path="confirmPassword">
          <NInput
            v-model:value="formData.confirmPassword"
            type="password"
            show-password-on="click"
            placeholder="请再次输入密码"
            size="large"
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
          {{ isRegister ? '注册' : '登录' }}
        </NButton>
      </NForm>

      <NDivider v-if="!isSetup" />

      <NSpace v-if="!isSetup" justify="center">
        <NButton text @click="isRegister = !isRegister">
          {{ isRegister ? '已有账号？去登录' : '没有账号？去注册' }}
        </NButton>
      </NSpace>
    </NCard>
  </div>
</template>

<style scoped>
.login-container {
  height: 100vh;
  width: 100vw;
  display: flex;
  align-items: center;
  justify-content: center;
  position: relative;
  overflow: hidden;
  border-radius: 10px;
}

.login-close-btn {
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

.login-close-btn:hover {
  opacity: 1;
  background: #e81123;
  color: #fff;
}

.login-container.dark {
  background: #1a1a2e;
}

.login-container:not(.dark) {
  background: #f0f2f5;
}

.login-background {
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

.shape-3 {
  width: 300px;
  height: 300px;
  background: linear-gradient(135deg, #d03050, #18a058);
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
}

.login-card {
  width: 420px;
  z-index: 1;
  border-radius: 12px;
  box-shadow: 0 8px 32px rgba(0, 0, 0, 0.2);
}

.login-header {
  text-align: center;
  margin-bottom: 24px;
}

.logo-icon {
  width: 56px;
  height: 56px;
  border-radius: 16px;
  background: linear-gradient(135deg, #18a058, #2080f0);
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  font-weight: bold;
  font-size: 28px;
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
</style>
