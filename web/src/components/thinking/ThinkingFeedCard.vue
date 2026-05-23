<script setup lang="ts">
import type { DecisionRecord } from '@/types'

const props = defineProps<{ record: DecisionRecord; selected?: boolean; agentName: string; roomName: string }>()

function badgeClass() {
  if (props.record.decision === 'REPLY_NOW') return 'badge-success'
  if (props.record.decision === 'CONSIDER') return 'badge-warning'
  return 'badge-ghost'
}
</script>

<template>
  <article
    class="rounded-lg border p-4 cursor-pointer transition-colors"
    :class="selected ? 'border-primary bg-primary/5' : 'border-base-300 bg-base-100 hover:bg-base-200'"
  >
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <div class="flex items-center gap-2">
          <span class="text-sm font-semibold truncate">{{ agentName }}</span>
          <span class="badge badge-sm" :class="badgeClass()">{{ record.decision }}</span>
        </div>
        <p class="text-xs text-base-content/45 mt-0.5 truncate">{{ roomName }} · {{ new Date(record.created_at).toLocaleString() }}</p>
      </div>
      <div class="text-right shrink-0">
        <div class="text-sm font-semibold">{{ record.composite_score.toFixed(2) }}</div>
        <div class="text-[10px] text-base-content/40">composite</div>
      </div>
    </div>
    <p class="text-sm text-base-content/70 mt-3 line-clamp-2">
      {{ record.reasoning || `${record.final_action || 'SILENCE'} · graph ${record.graph_score.toFixed(2)} / semantic ${record.semantic_score.toFixed(2)} / topic ${record.topic_score.toFixed(2)}` }}
    </p>
  </article>
</template>