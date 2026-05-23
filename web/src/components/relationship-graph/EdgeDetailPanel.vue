<script setup lang="ts">
import { X } from 'lucide-vue-next'
import type { SocialEdge } from '@/types'
import { edgeTypeLabel } from '@/utils/relationshipGraphLabels'

defineProps<{ edge: SocialEdge }>()
const emit = defineEmits<{ close: [] }>()

function formatDate(value: string): string {
  if (!value) return '未知'
  return new Date(value).toLocaleString()
}
</script>

<template>
  <aside class="w-90 max-w-full h-full border-l border-base-300 bg-base-100 shadow-xl flex flex-col">
    <header class="flex items-center gap-3 px-4 py-3 border-b border-base-300">
      <div class="flex-1 min-w-0">
        <h2 class="font-semibold truncate">{{ edgeTypeLabel(edge.edge_type) }}</h2>
        <p class="text-xs text-base-content/50 truncate">{{ edge.from_name }} → {{ edge.to_name }}</p>
      </div>
      <button class="btn btn-ghost btn-sm btn-circle" @click="emit('close')">
        <X class="w-4 h-4" />
      </button>
    </header>

    <div class="p-4 space-y-3 text-sm">
      <div class="stats stats-vertical w-full bg-base-200">
        <div class="stat py-3">
          <div class="stat-title text-xs">权重</div>
          <div class="stat-value text-xl">{{ edge.weight.toFixed(2) }}</div>
        </div>
        <div class="stat py-3">
          <div class="stat-title text-xs">归一化</div>
          <div class="stat-value text-xl">{{ edge.normalized_weight.toFixed(2) }}</div>
        </div>
        <div class="stat py-3">
          <div class="stat-title text-xs">事件次数</div>
          <div class="stat-value text-xl">{{ edge.event_count }}</div>
        </div>
      </div>

      <div class="rounded-md bg-base-200 p-3">
        <div class="text-xs text-base-content/40">最后更新</div>
        <div class="mt-1">{{ formatDate(edge.last_update) }}</div>
      </div>
      <div class="rounded-md bg-base-200 p-3">
        <div class="text-xs text-base-content/40">创建时间</div>
        <div class="mt-1">{{ formatDate(edge.created_at) }}</div>
      </div>
    </div>
  </aside>
</template>