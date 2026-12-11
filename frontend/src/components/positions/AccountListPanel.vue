<script setup lang="ts">

import { computed, ref, watch } from 'vue'
import { NEmpty, NIcon, NInput, NText, useMessage, useThemeVars } from 'naive-ui'
import { CheckmarkOutline, ChevronForwardOutline } from '@vicons/ionicons5'

export interface AccountListItem {
  key: string
  name: string
  exchange: string
  parentKey: string | null
  posCount: number
  orderCount: number
  pnl: number | null
}

export interface AccountListSummary {
  posCount: number
  orderCount: number
  pnl: number | null
}

const props = defineProps<{
  items: AccountListItem[]
  exchanges: string[]
  selectedExchanges: string[]
  allSummary: AccountListSummary
  modelValue: string
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'update:selectedExchanges', value: string[]): void
}>()

const themeVars = useThemeVars()
const message = useMessage()
const search = ref('')
const hideEmpty = ref(false)

const EXPANDED_STORAGE_KEY = 'positions.accountTree.expanded'

function loadExpanded(): Set<string> {
  try {
    const raw = localStorage.getItem(EXPANDED_STORAGE_KEY)
    const arr = raw ? JSON.parse(raw) : []
    return new Set(Array.isArray(arr) ? arr.filter((x) => typeof x === 'string') : [])
  } catch {
    return new Set()
  }
}

const expanded = ref<Set<string>>(loadExpanded())

watch(expanded, (set) => {
  try {
    localStorage.setItem(EXPANDED_STORAGE_KEY, JSON.stringify(Array.from(set)))
  } catch {
  }
}, { deep: true })

function toggleExpanded(key: string) {
  const next = new Set(expanded.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  expanded.value = next
}

const chips = computed(() => props.exchanges.map((ex) => ({
  exchange: ex,
  label: ex.toUpperCase(),
  count: props.items.filter((item) => item.exchange === ex).length,
  on: props.selectedExchanges.includes(ex),
})))

function toggleExchange(ex: string) {
  const selected = new Set(props.selectedExchanges)
  if (selected.has(ex)) {
    if (selected.size <= 1) {
      message.info('至少保留一个交易所')
      return
    }
    selected.delete(ex)
  } else {
    selected.add(ex)
  }
  emit('update:selectedExchanges', props.exchanges.filter((e) => selected.has(e)))
}

const scopeAccountCount = computed(() => props.items.filter((i) => props.selectedExchanges.includes(i.exchange)).length)

interface SectionRow { type: 'section'; key: string; label: string; count: number }
interface MainRow {
  type: 'main'
  key: string
  item: AccountListItem
  childCount: number
  open: boolean
  childSumText: string
}
interface ChildRow { type: 'child'; key: string; item: AccountListItem }
type Row = SectionRow | MainRow | ChildRow

function isEmptyAccount(item: AccountListItem): boolean {
  return item.posCount === 0 && item.orderCount === 0
}

function statsText(pos: number, orders: number): string {
  return `${pos} 仓 · ${orders} 单`
}

function pnlText(pnl: number | null): string {
  if (pnl === null) return '--'
  return `${pnl >= 0 ? '+' : ''}${pnl.toFixed(2)}`
}

function pnlType(pnl: number | null): 'success' | 'error' | undefined {
  if (pnl === null) return undefined
  return pnl >= 0 ? 'success' : 'error'
}

const rows = computed<Row[]>(() => {
  const q = search.value.trim().toLowerCase()
  const matches = (item: AccountListItem) => !q || item.name.toLowerCase().includes(q)
  const keySet = new Set(props.items.map((i) => i.key))
  const result: Row[] = []

  for (const ex of props.exchanges) {
    if (!props.selectedExchanges.includes(ex)) continue
    const inEx = props.items.filter((i) => i.exchange === ex)
    const mains = inEx.filter((i) => !i.parentKey || !keySet.has(i.parentKey))
    const block: Row[] = []

    for (const main of mains) {
      const allChildren = inEx.filter((i) => i.parentKey === main.key)
      const visibleChildren = allChildren.filter((c) => matches(c) && !(hideEmpty.value && isEmptyAccount(c)))
      const mainVisible = (matches(main) || visibleChildren.length > 0)
        && !(hideEmpty.value && isEmptyAccount(main) && visibleChildren.length === 0)
      if (!mainVisible) continue

      const open = expanded.value.has(main.key) || (q !== '' && visibleChildren.length > 0)
      const childPos = allChildren.reduce((n, c) => n + c.posCount, 0)
      const childOrders = allChildren.reduce((n, c) => n + c.orderCount, 0)
      block.push({
        type: 'main',
        key: main.key,
        item: main,
        childCount: allChildren.length,
        open,
        childSumText: !open && childPos + childOrders > 0 ? `子账户合计 ${statsText(childPos, childOrders)}` : '',
      })
      if (open) {
        for (const child of visibleChildren) {
          block.push({ type: 'child', key: child.key, item: child })
        }
      }
    }

    if (block.length > 0) {
      result.push({ type: 'section', key: `section:${ex}`, label: ex.toUpperCase(), count: inEx.length })
      result.push(...block)
    }
  }
  return result
})

const hasAccountRows = computed(() => rows.value.some((r) => r.type !== 'section'))

function select(key: string) {
  emit('update:modelValue', key)
}

const cssVars = computed(() => ({
  '--acc-primary': themeVars.value.primaryColor,
  '--acc-border': themeVars.value.borderColor,
  '--acc-hover': themeVars.value.hoverColor,
  '--acc-text': themeVars.value.textColor1,
  '--acc-text3': themeVars.value.textColor3,
  '--acc-guide': themeVars.value.dividerColor,
  '--acc-sub-bg': themeVars.value.actionColor,
}))
</script>

<template>
  <div class="account-panel" :style="cssVars">
    <div class="chips" role="group" aria-label="交易所筛选">
      <button
        v-for="chip in chips"
        :key="chip.exchange"
        type="button"
        class="chip"
        :class="{ on: chip.on }"
        :aria-pressed="chip.on"
        :aria-label="`${chip.label},${chip.count} 个账户`"
        @click="toggleExchange(chip.exchange)"
      >
        <NIcon v-if="chip.on" :component="CheckmarkOutline" :size="13" />
        <span>{{ chip.label }}</span>
        <span class="chip-count">{{ chip.count }}</span>
      </button>
    </div>

    <div class="tools">
      <NInput v-model:value="search" size="small" clearable placeholder="搜索账户名" aria-label="搜索账户" />
      <button
        type="button"
        class="chip small"
        :class="{ on: hideEmpty }"
        :aria-pressed="hideEmpty"
        @click="hideEmpty = !hideEmpty"
      >
        隐藏空账户
      </button>
    </div>

    <div class="account-list" aria-label="账户列表">
      <button
        type="button"
        class="row-btn account-item"
        :class="{ active: modelValue === 'all' }"
        :aria-pressed="modelValue === 'all'"
        @click="select('all')"
      >
        <span class="line">
          <span class="name">全部账户</span>
          <NText depth="3" class="small">{{ scopeAccountCount }} 个账户</NText>
        </span>
        <span class="line small">
          <NText depth="3">{{ statsText(allSummary.posCount, allSummary.orderCount) }}</NText>
          <NText strong :type="pnlType(allSummary.pnl)" :depth="allSummary.pnl === null ? 3 : undefined">{{ pnlText(allSummary.pnl) }}</NText>
        </span>
      </button>

      <template v-for="row in rows" :key="row.key">
        <div v-if="row.type === 'section'" class="section">
          <span>{{ row.label }}</span>
          <span class="section-count">{{ row.count }} 个账户</span>
        </div>

        <div
          v-else-if="row.type === 'main'"
          class="account-item main-item"
          :class="{ active: modelValue === row.key }"
        >
          <button
            v-if="row.childCount > 0"
            type="button"
            class="chevron"
            :aria-expanded="row.open"
            :aria-label="row.open ? '收起子账户' : '展开子账户'"
            @click="toggleExpanded(row.key)"
          >
            <NIcon :component="ChevronForwardOutline" :size="14" :class="{ rotated: row.open }" />
          </button>
          <span v-else class="chevron-placeholder" />
          <button type="button" class="row-btn" :aria-pressed="modelValue === row.key" @click="select(row.key)">
            <span class="line">
              <span class="name" :title="row.item.name">{{ row.item.name }}</span>
              <span v-if="row.childCount > 0" class="child-badge">{{ row.childCount }} 个子账户</span>
            </span>
            <span class="line small">
              <NText depth="3">{{ statsText(row.item.posCount, row.item.orderCount) }}</NText>
              <NText strong :type="pnlType(row.item.pnl)" :depth="row.item.pnl === null ? 3 : undefined">{{ pnlText(row.item.pnl) }}</NText>
            </span>
            <span v-if="row.childSumText" class="child-sum">{{ row.childSumText }}</span>
          </button>
        </div>

        <div v-else class="child-wrap">
          <button
            type="button"
            class="row-btn account-item child-item"
            :class="{ active: modelValue === row.key }"
            :aria-pressed="modelValue === row.key"
            @click="select(row.key)"
          >
            <span class="name child-name" :title="row.item.name">{{ row.item.name }}</span>
            <span class="line small">
              <NText depth="3">{{ statsText(row.item.posCount, row.item.orderCount) }}</NText>
              <NText strong :type="pnlType(row.item.pnl)" :depth="row.item.pnl === null ? 3 : undefined">{{ pnlText(row.item.pnl) }}</NText>
            </span>
          </button>
        </div>
      </template>

      <NEmpty v-if="!hasAccountRows" size="small" description="没有符合条件的账户" style="padding: 20px 0" />
    </div>
  </div>
</template>

<style scoped>
.account-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 12px;
  border: 1px solid var(--acc-border);
  border-radius: 999px;
  background: transparent;
  color: var(--acc-text3);
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.3px;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s, border-color 0.15s, color 0.15s;
}

.chip:hover {
  border-color: var(--acc-primary);
}

.chip.on {
  border-color: var(--acc-primary);
  background: color-mix(in srgb, var(--acc-primary) 12%, transparent);
  color: var(--acc-primary);
}

.chip.small {
  font-weight: 400;
  flex: none;
}

.chip-count {
  font-weight: 400;
  opacity: 0.75;
}

.chip:focus-visible,
.row-btn:focus-visible,
.chevron:focus-visible {
  outline: 2px solid var(--acc-primary);
  outline-offset: 1px;
}

.tools {
  display: flex;
  gap: 8px;
  align-items: center;
}

.account-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 640px;
  overflow-y: auto;
}

.section {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 4px 2px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.6px;
  color: var(--acc-text3);
}

.section-count {
  font-weight: 400;
}

.row-btn {
  display: flex;
  flex-direction: column;
  gap: 3px;
  flex: 1;
  min-width: 0;
  padding: 0;
  border: none;
  background: none;
  color: var(--acc-text);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.account-item {
  border: 1px solid var(--acc-border);
  border-radius: 6px;
  box-sizing: border-box;
}

button.account-item {
  width: 100%;
  padding: 8px 10px;
}

.account-item:hover {
  background: var(--acc-hover);
}

.account-item.active {
  border-color: var(--acc-primary);
  background: color-mix(in srgb, var(--acc-primary) 12%, transparent);
}

.main-item {
  display: flex;
  align-items: flex-start;
  gap: 4px;
  padding: 8px 10px 8px 4px;
}

.chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 22px;
  height: 22px;
  padding: 0;
  border: none;
  border-radius: 4px;
  background: none;
  color: var(--acc-text3);
  cursor: pointer;
}

.chevron:hover {
  background: var(--acc-hover);
}

.chevron :deep(.n-icon) {
  transition: transform 0.15s;
}

.chevron :deep(.n-icon.rotated) {
  transform: rotate(90deg);
}

.chevron-placeholder {
  flex: none;
  width: 22px;
}

.child-badge {
  flex: none;
  padding: 0 7px;
  border-radius: 4px;
  font-size: 11px;
  line-height: 18px;
  color: var(--acc-text3);
  background: var(--acc-sub-bg);
}

.child-sum {
  align-self: flex-start;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  color: var(--acc-text3);
  background: var(--acc-sub-bg);
}

.child-wrap {
  display: flex;
  margin-left: 15px;
  padding-left: 10px;
  border-left: 2px solid var(--acc-guide);
}

button.child-item {
  padding: 6px 10px;
}

.line {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.small {
  font-size: 12px;
}

.name {
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.child-name {
  font-size: 13px;
  font-weight: 500;
  max-width: 100%;
}
</style>
