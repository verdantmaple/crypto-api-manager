<script setup lang="ts">
import { NCard, NTabPane, NTabs } from 'naive-ui'
import OperationLogPanel from '@/components/logs/OperationLogPanel.vue'
import RuntimeLogPanel from '@/components/logs/RuntimeLogPanel.vue'
</script>

<template>
  <NCard size="small">
    <NTabs type="line" default-value="runtime">
      <NTabPane name="operation" tab="操作日志">
        <OperationLogPanel />
      </NTabPane>
      <NTabPane name="runtime" tab="运行日志">
        <RuntimeLogPanel />
      </NTabPane>
    </NTabs>
  </NCard>
</template>
