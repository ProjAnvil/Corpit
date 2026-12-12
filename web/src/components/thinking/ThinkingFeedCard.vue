<script setup lang="ts">
import { computed, ref } from 'vue'
import { Copy, Check } from 'lucide-vue-next'
import type { DecisionRecord } from '@/types'
import { copyText } from '@/utils/clipboard'

const props = defineProps<{ record: DecisionRecord; selected?: boolean; agentName: string; roomName: string }>()

function badgeClass() {
  if (props.record.decision === 'REPLY_NOW') return 'badge-success'
  if (props.record.decision === 'CONSIDER') return 'badge-warning'
  return 'badge-ghost'
}

/** DSN_44: engine badge for decision-engine records — systemone 0.97 / engine error. */
const engineBadge = computed(() => {
  const rec = props.record
  if (!rec.engine) return null
  const p = rec.engine_probability ? rec.engine_probability.toFixed(2) : '?'
  if (rec.engine_mode === 'error') return { text: '引擎错误', cls: 'badge-error' }
  return { text: `${rec.engine} ${p}`, cls: 'badge-secondary' }
})

const copiedKey = ref('')
async function copyId(key: string, value: string) {
  if (!value) return
  await copyText(value)
  copiedKey.value = key
  setTimeout(() => {
    if (copiedKey.value === key) copiedKey.value = ''
  }, 1500)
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
          <span v-if="engineBadge" class="badge badge-sm badge-outline" :class="engineBadge.cls">{{ engineBadge.text }}</span>
        </div>
        <p class="text-xs text-base-content/45 mt-0.5 truncate">{{ roomName }} · {{ new Date(record.created_at).toLocaleString() }}</p>
      </div>
      <div class="text-right shrink-0">
        <div class="text-sm font-semibold">{{ record.composite_score.toFixed(2) }}</div>
        <div class="text-[10px] text-base-content/40">composite</div>
      </div>
    </div>
    <p class="text-sm text-base-content/70 mt-3 line-clamp-2">
      {{ record.thinking_text || record.reasoning || `${record.final_action || 'SILENCE'} · graph ${record.graph_score.toFixed(2)} / semantic ${record.semantic_score.toFixed(2)} / topic ${record.topic_score.toFixed(2)}` }}
    </p>
    <div class="mt-2 flex items-center gap-3 text-[11px] text-base-content/40 min-w-0">
      <div class="flex items-center gap-1 min-w-0">
        <code class="font-mono truncate" :title="record.id">ID {{ record.id }}</code>
        <button class="btn btn-ghost btn-xs btn-circle shrink-0" title="复制决策 ID" @click.stop="copyId('id', record.id)">
          <Check v-if="copiedKey === 'id'" class="w-3 h-3 text-success" />
          <Copy v-else class="w-3 h-3" />
        </button>
      </div>
      <div v-if="record.event_id" class="flex items-center gap-1 min-w-0">
        <code class="font-mono truncate" :title="record.event_id">MSG {{ record.event_id }}</code>
        <button class="btn btn-ghost btn-xs btn-circle shrink-0" title="复制消息 ID" @click.stop="copyId('event_id', record.event_id)">
          <Check v-if="copiedKey === 'event_id'" class="w-3 h-3 text-success" />
          <Copy v-else class="w-3 h-3" />
        </button>
      </div>
    </div>
  </article>
</template>
