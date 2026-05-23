<script setup lang="ts">
import { X } from 'lucide-vue-next'
import type { GraphNode, SocialEdge } from '@/types'
import { departmentLabel, edgeTypeLabel } from '@/utils/relationshipGraphLabels'

defineProps<{ node: GraphNode; edges: SocialEdge[] }>()
const emit = defineEmits<{ close: []; 'select-edge': [edge: SocialEdge] }>()

function formatWeight(edge: SocialEdge): string {
  return `${edge.weight.toFixed(2)} · ${edge.event_count} 次`
}
</script>

<template>
  <aside class="w-90 max-w-full h-full border-l border-base-300 bg-base-100 shadow-xl flex flex-col">
    <header class="flex items-center gap-3 px-4 py-3 border-b border-base-300">
      <div class="avatar placeholder">
        <div class="w-10 rounded-full bg-primary/15 text-primary">
          <span class="text-sm font-semibold">{{ node.name.slice(0, 1) }}</span>
        </div>
      </div>
      <div class="min-w-0 flex-1">
        <h2 class="font-semibold truncate">{{ node.name }}</h2>
        <p class="text-xs text-base-content/50 truncate">{{ node.role }} · {{ departmentLabel(node.department) }}</p>
      </div>
      <button class="btn btn-ghost btn-sm btn-circle" @click="emit('close')">
        <X class="w-4 h-4" />
      </button>
    </header>

    <div class="p-4 grid grid-cols-2 gap-2 text-xs border-b border-base-300">
      <div class="rounded-md bg-base-200 p-2">
        <div class="text-base-content/40">层级</div>
        <div class="font-medium mt-1">{{ node.level || '未知' }}</div>
      </div>
      <div class="rounded-md bg-base-200 p-2">
        <div class="text-base-content/40">状态</div>
        <div class="font-medium mt-1">{{ node.status }}</div>
      </div>
    </div>

    <div class="flex-1 overflow-y-auto p-3">
      <h3 class="text-xs font-semibold text-base-content/50 px-1 mb-2">相关关系</h3>
      <button
        v-for="edge in edges"
        :key="edge.id"
        class="w-full text-left rounded-md p-3 hover:bg-base-200 transition-colors"
        @click="emit('select-edge', edge)"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-semibold">{{ edgeTypeLabel(edge.edge_type) }}</span>
          <span class="text-[11px] text-base-content/40">{{ formatWeight(edge) }}</span>
        </div>
        <div class="text-xs text-base-content/60 mt-1 truncate">
          {{ edge.from_name }} → {{ edge.to_name }}
        </div>
      </button>
      <div v-if="edges.length === 0" class="text-sm text-base-content/40 p-4 text-center">暂无关系边</div>
    </div>
  </aside>
</template>