<script setup lang="ts">
import { computed, ref, watch, nextTick } from 'vue'
import type { Agent } from '@/types'
import { matchPinyin } from '@/utils/pinyinMatch'

const props = defineProps<{
  agents: Agent[]
  query: string
  visible: boolean
}>()

const emit = defineEmits<{
  select: [agent: Agent]
  close: []
}>()

const activeIndex = ref(0)
const listRef = ref<HTMLElement | null>(null)

const filtered = computed(() => {
  const q = props.query.trim().toLowerCase()
  if (!q) return props.agents
  return props.agents.filter(
    (a) =>
      a.name.toLowerCase().includes(q) ||
      a.role.toLowerCase().includes(q) ||
      matchPinyin(a.name, q),
  )
})

// Reset index when query or visibility changes
watch([() => props.query, () => props.visible], () => {
  activeIndex.value = 0
})

// Scroll active item into view
watch(activeIndex, async () => {
  await nextTick()
  const el = listRef.value?.querySelector('[data-active="true"]') as HTMLElement | null
  el?.scrollIntoView({ block: 'nearest' })
})

function moveUp() {
  if (filtered.value.length === 0) return
  activeIndex.value = (activeIndex.value - 1 + filtered.value.length) % filtered.value.length
}

function moveDown() {
  if (filtered.value.length === 0) return
  activeIndex.value = (activeIndex.value + 1) % filtered.value.length
}

function confirm() {
  const agent = filtered.value[activeIndex.value]
  if (agent) {
    emit('select', agent)
  }
}

defineExpose({ moveUp, moveDown, confirm })
</script>

<template>
  <div
    v-if="visible && filtered.length > 0"
    ref="listRef"
    class="absolute bottom-full left-0 mb-1 w-64 max-h-48 overflow-y-auto bg-base-100 border border-base-300 rounded-lg shadow-lg z-50"
  >
    <div
      v-for="(agent, idx) in filtered"
      :key="agent.id"
      :data-active="idx === activeIndex"
      class="flex items-center gap-2.5 px-3 py-2 cursor-pointer transition-colors text-sm"
      :class="idx === activeIndex ? 'bg-primary/10 text-primary' : 'hover:bg-base-200'"
      @mousedown.prevent="emit('select', agent)"
      @mouseenter="activeIndex = idx"
    >
      <div class="avatar placeholder flex-shrink-0">
        <div class="w-6 rounded-full bg-primary/15 text-primary text-xs">
          {{ agent.name.charAt(0) }}
        </div>
      </div>
      <span class="font-medium truncate flex-1">{{ agent.name }}</span>
      <span class="text-xs text-base-content/40">{{ agent.role }}</span>
    </div>
  </div>
</template>
