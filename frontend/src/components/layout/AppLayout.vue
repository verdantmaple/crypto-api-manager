<script setup lang="ts">
import { ref } from 'vue'
import { NLayout, NLayoutContent, NAlert } from 'naive-ui'
import Sidebar from './Sidebar.vue'
import Header from './Header.vue'
import { useVaultStore } from '@/stores/vault'
import { useLocale } from '@/composables/useLocale'

const { t } = useLocale()

const vault = useVaultStore()

const sidebarCollapsed = ref(false)

const keepAlivePages = ['DataQuery', 'Trading', 'Settings', 'ExchangeWallet']

function toggleSidebar() {
  sidebarCollapsed.value = !sidebarCollapsed.value
}
</script>

<template>
  <NLayout has-sider class="app-layout">
    <Sidebar v-model:collapsed="sidebarCollapsed" />
    <NLayout>
      <Header @toggle-sidebar="toggleSidebar" />
      <NAlert
        v-if="vault.keyMismatch"
        type="error"
        :bordered="false"
:title="t('layout.passwordMismatchTitle')"
        style="border-radius: 0"
      >
        {{ vault.keyCheck.message }}
      </NAlert>
      <NLayoutContent
        class="main-content"
        :native-scrollbar="false"
        content-style="padding: 20px;"
      >
        <router-view v-slot="{ Component }">
          <transition name="slide-fade" mode="out-in">
            <KeepAlive :include="keepAlivePages">
              <component :is="Component" />
            </KeepAlive>
          </transition>
        </router-view>
      </NLayoutContent>
    </NLayout>
  </NLayout>
</template>

<style scoped>
.app-layout {
  height: 100vh;
  width: 100vw;
}

.main-content {
  height: calc(100vh - 60px);
}
</style>
