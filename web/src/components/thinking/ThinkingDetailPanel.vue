<script setup lang="ts">
import { computed, ref } from 'vue'
import { X, Copy, Check } from 'lucide-vue-next'
import type { DecisionRecordDetail } from '@/types'
import { copyText } from '@/utils/clipboard'
import ThinkingRadarChart from '@/components/thinking/ThinkingRadarChart.vue'

const props = defineProps<{ record: DecisionRecordDetail | null; loading: boolean; agentName: (id: string) => string; roomName: (id: string) => string }>()
const emit = defineEmits<{ close: [] }>()

const copiedKey = ref('')

async function copyId(key: string, value: string) {
  if (!value) return
  await copyText(value)
  copiedKey.value = key
  setTimeout(() => {
    if (copiedKey.value === key) copiedKey.value = ''
  }, 1500)
}

const idRows = computed(() => {
  const rec = props.record
  if (!rec) return []
  return [
    { key: 'id', label: '决策 ID', value: rec.id },
    { key: 'event_id', label: '消息 ID', value: rec.event_id },
    { key: 'trigger_id', label: '触发消息 ID', value: rec.trigger_message?.id ?? '' },
    { key: 'agent_id', label: 'Agent ID', value: rec.agent_id },
    { key: 'room_id', label: '房间 ID', value: rec.room_id },
  ]
})
</script>

<template>
  <aside class="w-95 min-w-95 h-full border-l border-base-300 bg-base-100 flex flex-col">
    <header class="flex items-center gap-3 px-4 py-3 border-b border-base-300">
      <div class="flex-1 min-w-0">
        <h2 class="font-semibold">决策详情</h2>
        <p v-if="record" class="text-xs text-base-content/50 truncate">{{ agentName(record.agent_id) }} · {{ roomName(record.room_id) }}</p>
      </div>
      <button class="btn btn-ghost btn-sm btn-circle" @click="emit('close')">
        <X class="w-4 h-4" />
      </button>
    </header>

    <div v-if="loading" class="flex-1 flex items-center justify-center">
      <span class="loading loading-spinner text-primary"></span>
    </div>

    <div v-else-if="record" class="flex-1 overflow-y-auto p-4 space-y-4">
      <div class="flex items-center justify-between">
        <span class="badge badge-primary">{{ record.decision }}</span>
        <span class="text-xs text-base-content/45">{{ new Date(record.created_at).toLocaleString() }}</span>
      </div>

      <section class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">标识（点击复制）</h3>
        <div class="flex flex-col gap-1.5">
          <div v-for="row in idRows" :key="row.key" class="flex items-center gap-2 min-w-0">
            <span class="text-[11px] text-base-content/40 w-20 shrink-0">{{ row.label }}</span>
            <code class="text-xs font-mono truncate flex-1" :title="row.value">{{ row.value || '—' }}</code>
            <button
              v-if="row.value"
              class="btn btn-ghost btn-xs btn-circle shrink-0"
              :title="`复制 ${row.label}`"
              @click="copyId(row.key, row.value)"
            >
              <Check v-if="copiedKey === row.key" class="w-3 h-3 text-success" />
              <Copy v-else class="w-3 h-3" />
            </button>
          </div>
        </div>
      </section>

      <ThinkingRadarChart
        :graph="record.graph_score"
        :semantic="record.semantic_score"
        :topic="record.topic_score"
        :composite="record.composite_score"
      />

      <div class="grid grid-cols-2 gap-2 text-xs">
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">graph</div><div class="font-semibold mt-1">{{ record.graph_score.toFixed(2) }}</div></div>
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">semantic</div><div class="font-semibold mt-1">{{ record.semantic_score.toFixed(2) }}</div></div>
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">topic</div><div class="font-semibold mt-1">{{ record.topic_score.toFixed(2) }}</div></div>
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">composite</div><div class="font-semibold mt-1">{{ record.composite_score.toFixed(2) }}</div></div>
      </div>

      <section v-if="record.thinking_text" class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">模型思考</h3>
        <p class="text-sm whitespace-pre-wrap">{{ record.thinking_text }}</p>
      </section>

      <section class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">推理</h3>
        <p class="text-sm whitespace-pre-wrap">{{ record.reasoning || '无推理文本' }}</p>
      </section>

      <section class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">行动</h3>
        <div class="text-sm">{{ record.monologue_action || '-' }} → {{ record.final_action || '-' }}</div>
      </section>

      <section v-if="record.trigger_message" class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">触发消息</h3>
        <p class="text-sm whitespace-pre-wrap">{{ record.trigger_message.content }}</p>
      </section>
    </div>

    <div v-else class="flex-1 flex items-center justify-center text-sm text-base-content/40">
      选择一条记录查看详情
    </div>
  </aside>
</template>
